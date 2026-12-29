package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed static/*
var staticFiles embed.FS

type Server struct {
	config Config
	store  *JobStore
	cups   *CUPSClient
}

type Config struct {
	Addr      string
	DataDir   string
	MaxUpload int64
}

type APIResponse struct {
	Data any `json:"-"`
}

func main() {
	config := loadConfig()
	if err := os.MkdirAll(filepath.Join(config.DataDir, "uploads"), 0750); err != nil {
		log.Fatal(err)
	}
	store, err := NewJobStore(filepath.Join(config.DataDir, "jobs.json"))
	if err != nil {
		log.Fatal(err)
	}
	server := &Server{config: config, store: store, cups: NewCUPSClient()}
	log.Printf("cups-console listening on %s", config.Addr)
	if err := http.ListenAndServe(config.Addr, server.routes()); err != nil {
		log.Fatal(err)
	}
}

func loadConfig() Config {
	addr := os.Getenv("CUPS_CONSOLE_ADDR")
	if addr == "" {
		addr = ":18767"
	}
	dataDir := os.Getenv("CUPS_CONSOLE_DATA_DIR")
	if dataDir == "" {
		dataDir = "./data"
	}
	return Config{Addr: addr, DataDir: dataDir, MaxUpload: 50 << 20}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/devices", s.devices)
	mux.HandleFunc("POST /api/v1/files", s.upload)
	mux.HandleFunc("GET /api/v1/print-jobs", s.listJobs)
	mux.HandleFunc("POST /api/v1/print-jobs", s.createJob)
	mux.Handle("/static/", http.FileServer(http.FS(staticFiles)))
	mux.HandleFunc("/", s.index)
	return logging(mux)
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "前端资源不可用", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "cups_available": s.cups.Available()})
}

func (s *Server) devices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.cups.ListPrinters()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > s.config.MaxUpload {
		writeError(w, http.StatusRequestEntityTooLarge, errUploadTooLarge)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("缺少 file 文件字段"))
		return
	}
	defer file.Close()
	stored, err := saveUpload(s.config.DataDir, header, file, s.config.MaxUpload)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, stored)
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.store.List()})
}

func (s *Server) createJob(w http.ResponseWriter, r *http.Request) {
	var request PrintRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("请求 JSON 格式错误"))
		return
	}
	if request.FileID == "" || request.Printer == "" {
		writeError(w, http.StatusBadRequest, errors.New("必须选择文件和打印机"))
		return
	}
	filePath, filename, ok := uploadedPath(s.config.DataDir, request.FileID)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("文件不存在或已过期"))
		return
	}
	if request.Copies < 1 {
		request.Copies = 1
	}
	job := Job{ID: newID(), Filename: filename, Printer: request.Printer, Status: "submitting", CreatedAt: time.Now().UTC(), Copies: request.Copies}
	if err := s.store.Add(job); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	cupsJobID, err := s.cups.Print(filePath, request)
	if err != nil {
		job.Status = "failed"
		job.Error = err.Error()
		_ = s.store.Update(job)
		_ = os.Remove(filePath)
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if err := os.Remove(filePath); err != nil {
		job.Status = "failed"
		job.Error = fmt.Sprintf("打印已提交，但清理临时文件失败：%v", err)
		_ = s.store.Update(job)
		writeError(w, http.StatusInternalServerError, errors.New(job.Error))
		return
	}
	job.Status = "submitted"
	job.CUPSJobID = cupsJobID
	if err := s.store.Update(job); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"job": job})
}

func saveUpload(dataDir string, header *multipart.FileHeader, source multipart.File, maxSize int64) (StoredFile, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "uploads"), 0700); err != nil {
		return StoredFile{}, err
	}
	filename := filepath.Base(header.Filename)
	if filename == "." || filename == "" {
		return StoredFile{}, errors.New("文件名无效")
	}
	ext := strings.ToLower(filepath.Ext(filename))
	allowed := map[string]bool{".pdf": true, ".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".bmp": true, ".tif": true, ".tiff": true, ".txt": true}
	if !allowed[ext] {
		return StoredFile{}, fmt.Errorf("暂不支持 %s 文件", ext)
	}
	id := newID()
	path := filepath.Join(dataDir, "uploads", id+ext)
	destination, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return StoredFile{}, err
	}
	defer destination.Close()
	written, err := copyLimited(destination, source, maxSize)
	if err != nil {
		_ = os.Remove(path)
		return StoredFile{}, err
	}
	return StoredFile{ID: id, Filename: filename, Size: written}, nil
}

func uploadedPath(dataDir, id string) (string, string, bool) {
	matches, err := filepath.Glob(filepath.Join(dataDir, "uploads", id+".*"))
	if err != nil || len(matches) != 1 {
		return "", "", false
	}
	return matches[0], filepath.Base(matches[0]), true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(started).Round(time.Millisecond))
	})
}
