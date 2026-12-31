package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const miniPrefix = "/api/v1/miniprogram"
const miniUpload int64 = 8 << 20

type miniSession struct {
	access, refresh, password [32]byte
	until, expiry             time.Time
}
type miniState struct {
	mu                  sync.Mutex
	sessions            map[string]miniSession
	window              time.Time
	auth, reads, writes int
}

func (s *Server) miniRoutes(mux *http.ServeMux) {
	state := &miniState{sessions: make(map[string]miniSession)}
	mux.HandleFunc(miniPrefix+"/", func(w http.ResponseWriter, r *http.Request) { s.miniServe(state, w, r) })
}

func miniError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "message": message})
}
func miniHash(v string) [32]byte   { return sha256.Sum256([]byte(v)) }
func miniEqual(a, b [32]byte) bool { return subtle.ConstantTimeCompare(a[:], b[:]) == 1 }
func (st *miniState) allow(bucket string, now time.Time) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if now.Sub(st.window) >= time.Minute {
		st.window = now
		st.auth = 0
		st.reads = 0
		st.writes = 0
		for id, v := range st.sessions {
			if !now.Before(v.expiry) {
				delete(st.sessions, id)
			}
		}
	}
	switch bucket {
	case "auth":
		st.auth++
		return st.auth <= 20
	case "read":
		st.reads++
		return st.reads <= 240
	default:
		st.writes++
		return st.writes <= 30
	}
}
func miniDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	if strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]) != "application/json" {
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}
func miniSplit(token string) (string, [32]byte) {
	id, secret, ok := strings.Cut(token, ".")
	if !ok || !validFileID(id) || !validFileID(secret) {
		return "", [32]byte{}
	}
	return id, miniHash(secret)
}
func (s *Server) miniServe(st *miniState, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	path := strings.TrimPrefix(r.URL.Path, miniPrefix)
	now := nowUTC()
	login, refresh := path == "/auth/login", path == "/auth/refresh"
	if login || refresh {
		if r.Method != http.MethodPost {
			miniError(w, 405, "METHOD_NOT_ALLOWED", "不支持此请求方法")
			return
		}
		if !st.allow("auth", now) {
			w.Header().Set("Retry-After", "60")
			miniError(w, 429, "RATE_LIMITED", "认证请求过多，请稍后重试")
			return
		}
		var body struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Refresh  string `json:"refresh_token"`
		}
		if !miniDecode(w, r, &body) {
			miniError(w, 400, "INVALID_REQUEST", "请检查认证请求格式")
			return
		}
		s.passwordMu.RLock()
		defer s.passwordMu.RUnlock()
		password := miniHash(s.config.AdminPassword)
		if login && (s.config.AdminPassword == "" || s.config.AdminUser == "" || !miniEqual(password, miniHash(body.Password)) || !miniEqual(miniHash(s.config.AdminUser), miniHash(strings.TrimSpace(body.Username)))) {
			miniError(w, 401, "UNAUTHORIZED", "账号或密码错误")
			return
		}
		if s.config.AdminPassword == "admin" {
			miniError(w, 403, "PASSWORD_CHANGE_REQUIRED", "请先在网页控制台修改初始密码")
			return
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		if refresh {
			id, key := miniSplit(body.Refresh)
			old, ok := st.sessions[id]
			if !ok || !miniEqual(old.refresh, key) || !miniEqual(old.password, password) || !now.Before(old.expiry) {
				miniError(w, 401, "UNAUTHORIZED", "会话已过期，请重新登录")
				return
			}
			delete(st.sessions, id)
		}
		if len(st.sessions) >= 128 {
			miniError(w, 503, "SESSION_LIMIT", "会话已达上限，请退出旧会话或稍后重试")
			return
		}
		id, e1 := newID()
		a, e2 := newID()
		b, e3 := newID()
		if e1 != nil || e2 != nil || e3 != nil {
			miniError(w, 500, "INTERNAL_ERROR", "无法建立会话")
			return
		}
		st.sessions[id] = miniSession{miniHash(a), miniHash(b), password, now.Add(15 * time.Minute), now.Add(24 * time.Hour)}
		writeJSON(w, 200, map[string]any{"access_token": id + "." + a, "refresh_token": id + "." + b, "expires_in": 900, "refresh_expires_in": 86400})
		return
	}
	header, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer {
		miniError(w, 401, "UNAUTHORIZED", "请先登录")
		return
	}
	id, key := miniSplit(header)
	s.passwordMu.RLock()
	password := miniHash(s.config.AdminPassword)
	s.passwordMu.RUnlock()
	st.mu.Lock()
	session, ok := st.sessions[id]
	ok = ok && miniEqual(session.access, key) && miniEqual(session.password, password) && now.Before(session.until)
	if ok && path == "/auth/logout" && r.Method == http.MethodPost {
		delete(st.sessions, id)
	}
	st.mu.Unlock()
	if !ok {
		miniError(w, 401, "UNAUTHORIZED", "会话已失效，请重新登录")
		return
	}
	if path == "/auth/logout" && r.Method == http.MethodPost {
		w.WriteHeader(204)
		return
	}
	bucket := "read"
	if r.Method != http.MethodGet {
		bucket = "write"
	}
	if !st.allow(bucket, now) {
		w.Header().Set("Retry-After", "60")
		miniError(w, 429, "RATE_LIMITED", "操作过于频繁，请稍后重试")
		return
	}
	if !miniAllowed(r.Method, path) {
		miniError(w, 404, "NOT_FOUND", "此版本不支持该接口")
		return
	}
	if r.Method == http.MethodPost {
		limit := int64(64 << 10)
		if path == "/files" || strings.HasSuffix(path, "/image") {
			limit = miniUpload + (64 << 10)
		}
		if r.ContentLength > limit {
			miniError(w, 413, "FILE_TOO_LARGE", "请求超过大小限制")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if limit > miniUpload {
			if err := r.ParseMultipartForm(128 << 10); err != nil {
				if strings.Contains(err.Error(), "request body too large") {
					miniError(w, 413, "FILE_TOO_LARGE", "单个文件不得超过 8 MiB")
					return
				}
				miniError(w, 400, "INVALID_UPLOAD", "文件格式不正确或上传超过限制")
				return
			}
			defer r.MultipartForm.RemoveAll()
			f, h, err := r.FormFile("file")
			if err != nil {
				miniError(w, 400, "INVALID_UPLOAD", "请选择文件")
				return
			}
			f.Close()
			if h.Size > miniUpload {
				miniError(w, 413, "FILE_TOO_LARGE", "单个文件不得超过 8 MiB")
				return
			}
		}
	}
	if path == "/devices" {
		printers, err := s.cups.ListPrinters(r.Context())
		if err != nil {
			miniError(w, 503, "DEVICE_UNAVAILABLE", "无法读取打印机，请检查 CUPS 服务")
			return
		}
		list := make([]map[string]string, 0, len(printers))
		for _, p := range printers {
			list = append(list, map[string]string{"name": p.Name, "state": p.State})
		}
		writeJSON(w, 200, map[string]any{"printers": list})
		return
	}
	target := r.Clone(r.Context())
	target.URL.Path = "/api/v1" + path
	target.URL.RawPath = ""
	s.api(&miniResponse{ResponseWriter: w}, target)
}

type miniResponse struct {
	http.ResponseWriter
	failed bool
}

func (w *miniResponse) WriteHeader(status int) {
	if status < 400 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.failed = true
	code, message := "INVALID_REQUEST", "请求未完成，请检查所选参数和设备状态"
	switch status {
	case 404:
		code, message = "NOT_FOUND", "记录不存在或已清理"
	case 409:
		code, message = "SUBMISSION_CONFLICT", "操作发生冲突，请先查询任务"
	case 413:
		code, message = "FILE_TOO_LARGE", "文件超过大小限制"
	default:
		if status >= 500 {
			code, message = "DEVICE_UNAVAILABLE", "设备未能完成请求，请先检查任务状态"
		}
	}
	miniError(w.ResponseWriter, status, code, message)
}
func (w *miniResponse) Write(p []byte) (int, error) {
	if w.failed {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}
func (w *miniResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func miniAllowed(method, path string) bool {
	if method == "GET" {
		switch path {
		case "/devices", "/scanners", "/presets", "/print-jobs", "/scans":
			return true
		}
	}
	if method == "POST" {
		switch path {
		case "/files", "/print-jobs", "/scans", "/idcards":
			return true
		}
	}
	p := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(p) < 2 || !validFileID(p[1]) {
		return false
	}
	switch p[0] {
	case "print-jobs":
		return (len(p) == 2 && method == "GET") || (len(p) == 3 && method == "POST" && (p[2] == "cancel" || p[2] == "retry"))
	case "scans":
		return (len(p) == 2 && method == "GET") || (len(p) == 3 && ((method == "GET" && (p[2] == "page" || p[2] == "download")) || (method == "POST" && (p[2] == "copy" || p[2] == "cancel"))))
	case "idcards":
		return (len(p) == 2 && (method == "GET" || method == "DELETE")) || (len(p) == 3 && ((method == "GET" && p[2] == "layout-preview") || (method == "POST" && (p[2] == "layout" || p[2] == "print")))) || (len(p) == 4 && method == "POST" && (p[2] == "front" || p[2] == "back") && p[3] == "image")
	}
	return false
}
