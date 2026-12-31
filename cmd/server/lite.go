//go:build lite

package main

import (
	"context"
	"embed"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

const lightweight = true

//go:embed lite.html
var staticFiles embed.FS

func liteConfig(addr, dir, token string) (Config, error) {
	host, port, err := net.SplitHostPort(addr)
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || n < 1 || n > 65535 || net.ParseIP(host) == nil || !filepath.IsAbs(dir) || filepath.Clean(dir) == "/" || len(token) < 16 {
		return Config{}, errors.New("检查监听 IP、端口、绝对数据路径及至少 16 位的访问密钥")
	}
	return Config{Addr: addr, DataDir: dir, APIToken: token, MaxUpload: 8 << 20, CUPSQueryWait: 5 * time.Second, CUPSPrintWait: 30 * time.Second, SyncInterval: 15 * time.Second}, nil
}
func liteSANE() bool {
	_, err := exec.LookPath("scanimage")
	return err == nil && os.Getenv("CUPS_LITE_SCAN") != "0"
}
func (s *Server) lightRoutes() http.Handler {
	debug.SetMemoryLimit(40 << 20)
	mux := http.NewServeMux()
	s.espRoutes(mux)
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/readyz", s.ready)
	mux.HandleFunc("POST /api/v1/session", s.sessionCreate)
	mux.Handle("DELETE /api/v1/session", s.authMiddleware(http.HandlerFunc(s.sessionDelete)))
	mux.Handle("/api/v1/", s.authMiddleware(http.HandlerFunc(s.liteAPI)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := staticFiles.ReadFile("lite.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
	})
	return securityHeaders(mux)
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' blob:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

var liteWork = make(chan struct{}, 1)

func (s *Server) liteAPI(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	get := r.Method == "GET"
	post := r.Method == "POST"
	w.Header().Set("Cache-Control", "no-store")
	if post && path == "scan" && liteSANE() && r.Header.Get("X-Requested-With") != "cups-lite" {
		writeError(w, 403, errors.New("请使用轻量控制台扫描"))
		return
	}
	if post && path == "files" {
		select {
		case liteWork <- struct{}{}:
			defer func() { <-liteWork }()
		default:
			writeError(w, 409, errors.New("设备忙"))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, s.config.MaxUpload+(1<<16))
		if err := r.ParseMultipartForm(128 << 10); err != nil {
			writeError(w, 413, errors.New("上传格式无效或超过 8 MiB"))
			return
		}
		defer r.MultipartForm.RemoveAll()
		s.upload(w, r)
		return
	}
	if !get {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	}
	switch {
	case get && path == "profile":
		writeJSON(w, 200, map[string]any{"lite": true, "scan": liteSANE(), "id_layout": true, "office": false, "ocr": false, "opencv": false, "limit": 8, "cups": s.cups.Available()})
	case get && path == "devices":
		s.devices(w, r)
	case get && path == "print-jobs":
		s.listJobs(w, r)
	case post && path == "print-jobs":
		s.createJob(w, r)
	case post && strings.HasPrefix(path, "print-jobs/"):
		s.controlJob(w, r)
	case get && strings.HasPrefix(path, "print-jobs/"):
		s.getJob(w, r)
	case get && strings.HasPrefix(path, "printers/") && strings.HasSuffix(path, "/capabilities"):
		s.printerCapabilities(w, r)
	case path == "presets" || strings.HasPrefix(path, "presets/"):
		s.presets(w, r)
	case liteSANE() && ((get && path == "scanners") || (post && path == "scan")):
		s.liteScan(w, r)
	default:
		writeError(w, 501, errors.New("轻量版不含此功能，扫描需安装并启用 SANE"))
	}
}
func (s *Server) liteScan(w http.ResponseWriter, r *http.Request) {
	select {
	case liteWork <- struct{}{}:
		defer func() { <-liteWork }()
	default:
		writeError(w, 409, errors.New("设备忙"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 65*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "scanimage", "-f", "%d|%v %m%n").Output()
	if err != nil {
		writeError(w, 503, errors.New("无法读取扫描仪"))
		return
	}
	var ids, names []string
	for _, line := range strings.Split(string(raw), "\n") {
		id, name, ok := strings.Cut(line, "|")
		if !ok || id == "" {
			continue
		}
		ids = append(ids, id)
		names = append(names, strings.TrimSpace(name))
	}
	if r.Method == "GET" {
		writeJSON(w, 200, map[string]any{"scanners": names})
		return
	}
	index, e := strconv.Atoi(r.FormValue("index"))
	if e != nil || index < 0 || index >= len(ids) {
		writeError(w, 400, errors.New("请选择扫描仪"))
		return
	}
	file, e := os.CreateTemp("", "lite-scan-*")
	if e != nil {
		writeError(w, 500, errors.New("临时空间不足"))
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	cmd := exec.CommandContext(ctx, "scanimage", "-d", ids[index], "--resolution", "150", "--format=png")
	pipe, e := cmd.StdoutPipe()
	if e != nil || cmd.Start() != nil {
		writeError(w, 503, errors.New("无法开始扫描"))
		return
	}
	n, e := io.Copy(file, io.LimitReader(pipe, (12<<20)+1))
	if e != nil || n > 12<<20 {
		cancel()
	}
	if cmd.Wait() != nil || e != nil || n < 8 || n > 12<<20 {
		writeError(w, 502, errors.New("扫描失败或图像超过 12 MiB"))
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Disposition", "attachment; filename=scan.png")
	http.ServeContent(w, r, "scan.png", time.Time{}, file)
}
