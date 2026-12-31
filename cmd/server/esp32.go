package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const relayAPI = "/api/v1/esp32"
const relayLimit = 8 << 20
const relayTTL = 90 * time.Second

type relayDevice struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Firmware string    `json:"firmware_version,omitempty"`
	Seen     time.Time `json:"last_seen"`
	Online   bool      `json:"online"`
}
type relayRecord struct {
	relayDevice
	Digest [32]byte `json:"digest"`
}
type espRegistry struct {
	mu      sync.Mutex
	entries map[string]relayRecord
	submit  sync.Mutex
}

func (s *Server) espRoutes(mux *http.ServeMux) {
	mux.Handle(relayAPI+"/devices", s.authMiddleware(http.HandlerFunc(s.relayAdmin)))
	mux.HandleFunc(relayAPI+"/", s.relayAPI)
}
func (s *Server) relayRegistry() error {
	if s.esp.entries != nil {
		return nil
	}
	entries := make(map[string]relayRecord)
	data, err := os.ReadFile(filepath.Join(s.config.DataDir, "esp32-devices.json"))
	if err == nil {
		if err = json.Unmarshal(data, &entries); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if entries == nil {
		entries = make(map[string]relayRecord)
	}
	s.esp.entries = entries
	return nil
}
func relayError(w http.ResponseWriter, n int, msg string) { writeError(w, n, errors.New(msg)) }
func relayDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	d.DisallowUnknownFields()
	if d.Decode(v) == nil && d.Decode(new(any)) == io.EOF {
		return true
	}
	relayError(w, 400, "无效的设备信息")
	return false
}
func (s *Server) relayAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "GET" && r.Method != "POST" && r.Method != "DELETE" {
		w.Header().Set("Allow", "GET, POST, DELETE")
		relayError(w, 405, "方法不支持")
		return
	}
	s.esp.mu.Lock()
	defer s.esp.mu.Unlock()
	if s.relayRegistry() != nil {
		relayError(w, 503, "设备注册表不可用")
		return
	}
	if r.Method == "GET" {
		list := make([]relayDevice, 0, len(s.esp.entries))
		now := nowUTC()
		for _, e := range s.esp.entries {
			v := e.relayDevice
			v.Online = !v.Seen.IsZero() && now.Sub(v.Seen) < relayTTL
			list = append(list, v)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		writeJSON(w, 200, map[string]any{"devices": list})
		return
	}
	if r.Method == "DELETE" {
		id := r.URL.Query().Get("id")
		old, ok := s.esp.entries[id]
		if !ok {
			relayError(w, 404, "设备不存在")
			return
		}
		delete(s.esp.entries, id)
		if s.relayPersist() != nil {
			s.esp.entries[id] = old
			relayError(w, 500, "无法撤销设备")
			return
		}
		w.WriteHeader(204)
		return
	}
	if media := strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]); media != "application/json" {
		relayError(w, 415, "注册需要 JSON 请求")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !relayDecode(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || utf8.RuneCountInString(req.Name) > 64 {
		relayError(w, 400, "设备名需为 1 至 64 字")
		return
	}
	if len(s.esp.entries) >= 64 {
		relayError(w, 409, "设备数量已达上限")
		return
	}
	id, e1 := newID()
	secret, e2 := newID()
	extra, e3 := newID()
	if e1 != nil || e2 != nil || e3 != nil {
		relayError(w, 500, "无法生成设备令牌")
		return
	}
	token := id + "." + secret + extra
	entry := relayRecord{relayDevice: relayDevice{ID: id, Name: req.Name}, Digest: sha256.Sum256([]byte(token))}
	s.esp.entries[id] = entry
	if s.relayPersist() != nil {
		delete(s.esp.entries, id)
		relayError(w, 500, "无法保存设备")
		return
	}
	writeJSON(w, 201, map[string]any{"device": entry.relayDevice, "token": token})
}
func (s *Server) relayPersist() error {
	// Heartbeats are intentionally not written to flash; after reboot devices reconnect.
	saved := make(map[string]relayRecord, len(s.esp.entries))
	for id, v := range s.esp.entries {
		v.Seen = time.Time{}
		v.Firmware = ""
		saved[id] = v
	}
	return writeJSONAtomic(filepath.Join(s.config.DataDir, "esp32-devices.json"), saved)
}
func (s *Server) relayAuth(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) != 97 {
		return ""
	}
	id, _, ok := strings.Cut(token, ".")
	if !ok || !validFileID(id) {
		return ""
	}
	digest := sha256.Sum256([]byte(token))
	s.esp.mu.Lock()
	defer s.esp.mu.Unlock()
	if s.relayRegistry() != nil {
		return ""
	}
	entry, found := s.esp.entries[id]
	if subtle.ConstantTimeCompare(digest[:], entry.Digest[:]) != 1 || !found {
		return ""
	}
	return id
}
func (s *Server) relayAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := s.relayAuth(r)
	if id == "" {
		relayError(w, 401, "需要有效的设备令牌")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, relayAPI)
	switch {
	case r.Method == "POST" && path == "/heartbeat":
		var req struct {
			Firmware string `json:"firmware_version"`
			IP       string `json:"ip"`
		}
		if !relayDecode(w, r, &req) {
			return
		}
		if len(req.Firmware) > 64 {
			relayError(w, 400, "固件版本过长")
			return
		}
		s.esp.mu.Lock()
		v, ok := s.esp.entries[id]
		if ok {
			v.Seen = nowUTC()
			v.Firmware = req.Firmware
			s.esp.entries[id] = v
		}
		s.esp.mu.Unlock()
		if !ok {
			relayError(w, 401, "设备已撤销")
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	case r.Method == "GET" && path == "/printers":
		printers, err := s.cups.ListPrinters(r.Context())
		if err != nil {
			relayError(w, 503, "无法读取打印队列")
			return
		}
		out := make([]map[string]string, 0, len(printers))
		for _, p := range printers {
			out = append(out, map[string]string{"name": p.Name, "status": p.State})
		}
		writeJSON(w, 200, map[string]any{"printers": out})
	case r.Method == "POST" && path == "/jobs":
		s.relayJob(w, r, id)
	case r.Method == "GET" && strings.HasPrefix(path, "/jobs/"):
		jobID := strings.TrimPrefix(path, "/jobs/")
		if validJobID(jobID) {
			if job, ok := s.jobs.Get(jobID); ok && job.RelayOwner == id {
				writeRelayJob(w, 200, job)
				return
			}
		}
		relayError(w, 404, "设备任务不存在")
	default:
		http.NotFound(w, r)
	}
}
func writeRelayJob(w http.ResponseWriter, status int, job Job) {
	writeJSON(w, status, map[string]any{"job": map[string]string{"id": job.ID, "status": job.Status, "printer": job.Printer}})
}
func (s *Server) relayJob(w http.ResponseWriter, r *http.Request, id string) {
	requestID := r.Header.Get("X-Request-ID")
	if !validJobID(requestID) {
		relayError(w, 400, "缺少有效的请求编号")
		return
	}
	hash := sha256.Sum256([]byte(id + ":" + requestID))
	jobID := hex.EncodeToString(hash[:16])
	existing := func() bool {
		job, ok := s.jobs.Get(jobID)
		if ok {
			if job.RelayOwner != id {
				relayError(w, 409, "请求编号冲突")
			} else {
				writeRelayJob(w, 200, job)
			}
		}
		return ok
	}
	if existing() {
		return
	}
	if !s.esp.submit.TryLock() {
		relayError(w, 429, "另一中继提交正在处理，请先查询任务")
		return
	}
	defer s.esp.submit.Unlock()
	if existing() {
		return
	}
	format := r.URL.Query().Get("format")
	switch format {
	case "pdf", "png", "jpg", "txt":
	default:
		relayError(w, 400, "不支持此文件格式")
		return
	}
	limit := min(int64(relayLimit), s.config.MaxUpload)
	if r.ContentLength <= 0 {
		relayError(w, 411, "上传需要有效的文件长度")
		return
	}
	if r.ContentLength > limit {
		relayError(w, 413, "文件超过中继限制")
		return
	}
	req := PrintRequest{Printer: r.URL.Query().Get("printer"), Copies: 1}
	if req.Printer == "" || len(req.Printer) > 127 {
		relayError(w, 400, "打印队列无效")
		return
	}
	f, err := os.CreateTemp(s.config.DataDir, "relay-*")
	if err != nil {
		relayError(w, 500, "无法暂存文件")
		return
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, limit))
	if err != nil || n != r.ContentLength {
		relayError(w, 400, "上传未完整接收，未提交打印")
		return
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		relayError(w, 500, "文件无法读取")
		return
	}
	file, err := saveUpload(s.config.DataDir, &multipart.FileHeader{Filename: "ESP32." + format}, f, limit)
	if err != nil {
		relayError(w, 400, "文件格式无效或无法保存")
		return
	}
	file.ExpiresAt = nowUTC().Add(15 * time.Minute)
	req.FileID = file.ID
	if err = validatePrintRequest(req); err != nil {
		os.Remove(file.Path)
		relayError(w, 400, "打印参数无效")
		return
	}
	if err = s.files.Add(file); err != nil {
		os.Remove(file.Path)
		relayError(w, 500, "文件索引无法保存")
		return
	}
	s.submitStoredJob(w, r, req, file, jobID, id)
}
