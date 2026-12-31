package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Server struct {
	config            Config
	jobs              *JobStore
	files             *FileStore
	presetsStore      *PresetStore
	paperPresetsStore *PaperPresetStore
	cups              *CUPSClient
	passwordMu        sync.RWMutex
	syncMu            sync.Mutex
	capMu             sync.Mutex
	capabilities      map[string]capabilityCacheEntry
	scanJobs          *scanJobState
	sessOnce          sync.Once
	sessions          *sessionStore
	esp               espRegistry
}

type capabilityCacheEntry struct {
	value     PrinterCapabilities
	expiresAt time.Time
}

type Config struct {
	Addr          string
	DataDir       string
	MaxUpload     int64
	APIToken      string
	AdminUser     string
	AdminPassword string
	CUPSQueryWait time.Duration
	CUPSPrintWait time.Duration
	SyncInterval  time.Duration
}

func main() {
	config, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(config.DataDir, "uploads"), 0700); err != nil {
		log.Fatal(err)
	}
	jobs, err := NewJobStore(filepath.Join(config.DataDir, "jobs.json"))
	if err != nil {
		log.Fatal(err)
	}
	files, err := NewFileStore(filepath.Join(config.DataDir, "files.json"))
	if err != nil {
		log.Fatal(err)
	}
	presetsStore, err := NewPresetStore(filepath.Join(config.DataDir, "presets.json"))
	if err != nil {
		log.Fatal(err)
	}
	paperPresetsStore, err := NewPaperPresetStore(filepath.Join(config.DataDir, "paper-presets.json"))
	if err != nil {
		log.Fatal(err)
	}
	server := &Server{config: config, jobs: jobs, files: files, presetsStore: presetsStore, paperPresetsStore: paperPresetsStore, cups: NewCUPSClient(config.CUPSQueryWait, config.CUPSPrintWait), capabilities: make(map[string]capabilityCacheEntry)}
	if !lightweight {
		server.initScans()
		server.purgeIDCards()
		server.purgeScans()
	}

	httpServer := &http.Server{
		Addr:              config.Addr,
		Handler:           server.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	stopCleanup := make(chan struct{})
	go server.cleanupLoop(stopCleanup)
	go server.syncLoop(stopCleanup)
	stopSignals := make(chan os.Signal, 1)
	signal.Notify(stopSignals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stopSignals
		close(stopCleanup)
		shutdownContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownContext); err != nil {
			log.Printf("HTTP 优雅退出失败：%v", err)
		}
	}()

	log.Printf("cups-console listening on %s", config.Addr)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func loadConfig() (Config, error) {
	addr := os.Getenv("CUPS_CONSOLE_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18767"
	}
	dataDir := os.Getenv("CUPS_CONSOLE_DATA_DIR")
	if dataDir == "" {
		dataDir = "./data"
		if lightweight {
			dataDir = "/etc/cups-console"
		}
	}
	token := os.Getenv("CUPS_CONSOLE_API_TOKEN")
	if token == "" {
		tokenPath := filepath.Join(dataDir, "api-token")
		storedToken, readErr := os.ReadFile(tokenPath)
		if readErr == nil {
			token = strings.TrimSpace(string(storedToken))
		} else if errors.Is(readErr, os.ErrNotExist) {
			var generateErr error
			token, generateErr = newID()
			if generateErr != nil {
				return Config{}, generateErr
			}
			if err := os.MkdirAll(dataDir, 0700); err != nil {
				return Config{}, err
			}
			if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0600); err != nil {
				return Config{}, err
			}
		} else {
			return Config{}, readErr
		}
	}
	if token == "" {
		return Config{}, errors.New("API Token 不能为空")
	}
	if lightweight {
		return liteConfig(addr, dataDir, token)
	}
	adminUser := strings.TrimSpace(os.Getenv("CUPS_CONSOLE_ADMIN_USER"))
	adminPassword := os.Getenv("CUPS_CONSOLE_ADMIN_PASSWORD")
	if adminUser == "" {
		adminUser = "admin"
	}
	passwordPath := filepath.Join(dataDir, "admin-password")
	if adminPassword == "" {
		stored, readErr := os.ReadFile(passwordPath)
		badLiteral := []byte{'a', 'd', 'm', 'i', 'n', 92, 110}
		if readErr == nil && string(bytes.TrimSpace(stored)) == string(badLiteral) {
			if err := os.WriteFile(passwordPath, []byte{'a', 'd', 'm', 'i', 'n', 10}, 0600); err != nil {
				return Config{}, err
			}
			stored = []byte{'a', 'd', 'm', 'i', 'n', 10}
		}
		if readErr == nil {
			adminPassword = strings.TrimSpace(string(stored))
		} else if errors.Is(readErr, os.ErrNotExist) {
			adminPassword = "admin"
			if err := os.MkdirAll(dataDir, 0700); err != nil {
				return Config{}, err
			}
			if err := os.WriteFile(passwordPath, []byte{'a', 'd', 'm', 'i', 'n', 10}, 0600); err != nil {
				return Config{}, err
			}
		} else {
			return Config{}, readErr
		}
	}
	if adminPassword == "" {
		return Config{}, errors.New("管理员密码不能为空")
	}
	return Config{Addr: addr, DataDir: dataDir, MaxUpload: 50 << 20, APIToken: token, AdminUser: adminUser, AdminPassword: adminPassword, CUPSQueryWait: 5 * time.Second, CUPSPrintWait: 30 * time.Second, SyncInterval: 4 * time.Second}, nil
}

func (s *Server) routes() http.Handler {
	if lightweight {
		return s.lightRoutes()
	}
	mux := http.NewServeMux()
	s.espRoutes(mux)
	s.miniRoutes(mux)
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/readyz", s.ready)
	mux.HandleFunc("POST /api/v1/session", s.sessionCreate)
	mux.Handle("GET /api/v1/session", s.authMiddleware(http.HandlerFunc(s.sessionStatus)))
	mux.Handle("POST /api/v1/session/password", s.authMiddleware(http.HandlerFunc(s.sessionPasswordChange)))
	mux.Handle("DELETE /api/v1/session", s.authMiddleware(http.HandlerFunc(s.sessionDelete)))
	mux.Handle("/api/v1/", s.authMiddleware(http.HandlerFunc(s.api)))
	mux.Handle("/static/", http.FileServer(http.FS(staticFiles)))
	mux.HandleFunc("/legacy/idcard", s.idcardPage)
	mux.HandleFunc("/legacy/scan", s.scanPage)
	mux.HandleFunc("/legacy", s.legacyIndex)
	mux.HandleFunc("/photo", s.spa)
	mux.HandleFunc("/invoice", s.spa)
	mux.HandleFunc("/idcard", s.spa)
	mux.HandleFunc("/scan", s.spa)
	mux.HandleFunc("/", s.index)
	return logging(mux)
}

func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/devices":
		s.devices(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/printers/") && strings.HasSuffix(r.URL.Path, "/capabilities"):
		s.printerCapabilities(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/files":
		s.upload(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/invoices/prepare":
		s.prepareInvoices(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/photos/prepare":
		s.preparePhotos(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/print-jobs":
		s.listJobs(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/print-jobs":
		s.createJob(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/print-jobs/"):
		s.getJob(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/print-jobs/"):
		s.controlJob(w, r)
	case r.Method == http.MethodGet && (r.URL.Path == "/api/v1/presets" || strings.HasPrefix(r.URL.Path, "/api/v1/presets/")):
		s.presets(w, r)
	case (r.Method == http.MethodPut || r.Method == http.MethodPost || r.Method == http.MethodDelete) && strings.HasPrefix(r.URL.Path, "/api/v1/presets/"):
		s.presets(w, r)
	case r.Method == http.MethodGet && (r.URL.Path == "/api/v1/paper-presets" || strings.HasPrefix(r.URL.Path, "/api/v1/paper-presets/")):
		s.paperPresets(w, r)
	case (r.Method == http.MethodPut || r.Method == http.MethodPost || r.Method == http.MethodDelete) && strings.HasPrefix(r.URL.Path, "/api/v1/paper-presets/"):
		s.paperPresets(w, r)
	case r.URL.Path == "/api/v1/scanners":
		s.scanners(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/v1/scanners/"):
		s.scannerCapabilities(w, r)
	case r.URL.Path == "/api/v1/scans" || strings.HasPrefix(r.URL.Path, "/api/v1/scans/"):
		s.scans(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/maintenance/cleanup":
		s.maintenanceCleanup(w, r)
	case r.URL.Path == "/api/v1/idcards" || strings.HasPrefix(r.URL.Path, "/api/v1/idcards/"):
		s.idcards(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/files/") && strings.HasSuffix(r.URL.Path, "/preview/info"):
		s.previewInfo(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/files/") && strings.HasSuffix(r.URL.Path, "/preview"):
		s.previewPage(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if token == "" {
			token = r.Header.Get("X-API-Token")
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.config.APIToken)) != 1 && !s.cookieSessionValid(r) {
			writeError(w, http.StatusUnauthorized, errors.New("未授权：需要有效 API Token"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) scanPage(w http.ResponseWriter, r *http.Request) {
	data, err := staticFiles.ReadFile("static/scan.html")
	if err != nil {
		http.Error(w, "前端资源不可用", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) idcardPage(w http.ResponseWriter, r *http.Request) {
	data, err := staticFiles.ReadFile("static/idcard.html")
	if err != nil {
		http.Error(w, "前端资源不可用", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) legacyIndex(w http.ResponseWriter, r *http.Request) {
	data, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "前端资源不可用", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) spa(w http.ResponseWriter, r *http.Request) {
	data, err := staticFiles.ReadFile("static/ui/index.html")
	if err != nil {
		http.Error(w, "前端资源不可用", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	s.spa(w, r)
}

func (s *Server) maintenanceCleanup(w http.ResponseWriter, r *http.Request) {
	now := nowUTC()
	s.cleanupIDCards(now)
	s.cleanupScans(now)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleaned_at": now})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "cups_available": s.cups.Available()})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if !s.cups.Available() {
		writeError(w, http.StatusServiceUnavailable, errors.New("CUPS 客户端未安装：找不到 lpstat"))
		return
	}
	status, err := s.cups.Ready(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

func (s *Server) devices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.cups.ListPrinters(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	for i := range devices {
		devices[i].DeviceURI = sanitizeDeviceURI(devices[i].DeviceURI)
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.config.MaxUpload+1<<20)
	file, header, err := r.FormFile("file")
	if err != nil {
		if errors.Is(err, http.ErrBodyReadAfterClose) || strings.Contains(err.Error(), "request body too large") {
			writeError(w, http.StatusRequestEntityTooLarge, errUploadTooLarge)
			return
		}
		writeError(w, http.StatusBadRequest, errors.New("缺少 file 文件字段"))
		return
	}
	defer file.Close()
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(header.Filename)), ".")
	if _, ok := officeTypes[ext]; ok && !lightweight {
		s.office(w, r, file, ext, header.Size)
		return
	}
	stored, err := saveUpload(s.config.DataDir, header, file, s.config.MaxUpload)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errUploadTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, err)
		return
	}
	stored.ExpiresAt = nowUTC().Add(24 * time.Hour)
	if lightweight {
		stored.ExpiresAt = nowUTC().Add(15 * time.Minute)
	}
	if err := s.files.Add(stored); err != nil {
		_ = os.Remove(stored.Path)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	stored.Path = ""
	writeJSON(w, http.StatusCreated, stored)
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": s.jobs.List()})
}

func (s *Server) createJob(w http.ResponseWriter, r *http.Request) {
	var request PrintRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("请求 JSON 格式错误或包含未知字段"))
		return
	}
	if request.Preset != "" {
		stored, ok := s.presetsStore.Get(request.Preset)
		if !ok {
			writeError(w, http.StatusBadRequest, fmt.Errorf("preset 预设不存在：%s", request.Preset))
			return
		}
		request = applyPreset(request, stored.Options)
	}
	if lightweight && request.Watermark != nil {
		writeError(w, 400, errors.New("轻量版不支持水印"))
		return
	}
	if err := validatePrintRequest(request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	file, ok := s.files.Get(request.FileID)
	if !ok || (!file.ExpiresAt.IsZero() && nowUTC().After(file.ExpiresAt)) || !safeUploadPath(s.config.DataDir, file.Path) {
		writeError(w, http.StatusNotFound, errors.New("文件不存在或已过期"))
		return
	}
	s.submitStoredJob(w, r, request, file, "", "")
}

func (s *Server) submitStoredJob(w http.ResponseWriter, r *http.Request, request PrintRequest, file StoredFile, jobID, owner string) {
	if file.Photo != nil {
		if err := file.Photo.lockRequest(&request); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	request = normalizePrintRequest(request)
	printers, err := s.cups.ListPrinters(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	if !printerExists(printers, request.Printer) {
		writeError(w, http.StatusBadRequest, errors.New("打印机不存在"))
		return
	}
	printer := findPrinter(printers, request.Printer)
	capabilities, capErr := s.cachedCapabilities(r.Context(), printer, r.URL.Query().Get("refresh") == "1")
	if capErr != nil && capabilities.Source == "unknown" {
		writeError(w, http.StatusBadGateway, capErr)
		return
	}
	if err := resolveFilePrintOptions(&request, file, capabilities); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	printPath, cleanupPrint, err := s.preparePrintFile(r.Context(), file.Path, file.Filename, request.Watermark)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	defer cleanupPrint()
	if jobID == "" {
		jobID, err = newID()
		if err != nil {
			writeError(w, 500, err)
			return
		}
	}
	now := nowUTC()
	job := Job{ID: jobID, RelayOwner: owner, FileID: file.ID, Filename: file.Filename, Printer: request.Printer, Status: JobSubmitting, CreatedAt: now, SubmittedAt: now, UpdatedAt: now, Copies: request.Copies, Color: request.Color, Duplex: request.Duplex,
		Paper: request.Paper, CustomPaper: request.CustomPaper, PaperType: request.PaperType, Tray: request.Tray,
		Orientation: request.Orientation, Scale: request.Scale, ScalePercent: request.ScalePercent,
		PageRanges: request.PageRanges, Margins: request.Margins, Watermark: request.Watermark, Preset: request.Preset}
	if file.Photo != nil {
		job.Kind = "photo"
		if file.Filename == "发票.pdf" {
			job.Kind = "invoice"
		}
	}
	if err := s.jobs.Add(job); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	cupsJobID, err := s.cups.Print(r.Context(), printPath, request)
	if err != nil {
		job.Status = JobFailed
		job.Error = err.Error()
		job.UpdatedAt = nowUTC()
		_ = s.jobs.Update(job)
		writeError(w, http.StatusBadGateway, err)
		return
	}
	job.Status = JobQueued
	job.CUPSJobID = cupsJobID
	job.UpdatedAt = nowUTC()
	if err := s.jobs.Update(job); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"job": job})
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	id, err := jobIDFromPath(r.URL.Path, "")
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	job, ok := s.jobs.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("任务不存在"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Server) controlJob(w http.ResponseWriter, r *http.Request) {
	id, action, err := jobIDAndAction(r.URL.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	job, ok := s.jobs.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("任务不存在"))
		return
	}
	if err := s.applyJobControl(r.Context(), &job, action); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Server) applyJobControl(ctx context.Context, job *Job, action string) error {
	if !validJobID(job.ID) {
		return errors.New("任务 ID 无效")
	}
	if action == "retry" {
		*job = normalizeJob(*job)
		if job.Kind == "idcard" {
			return errors.New("证件临时文件已删除，请重新上传证件后再打印")
		}
		if job.Status == JobCompleted {
			return errors.New("已完成任务不能重试")
		}
		if job.Status != JobFailed && job.Status != JobCancelled && job.Status != JobUnknown {
			return errors.New("当前状态不允许重试")
		}
		file, ok := s.files.Get(job.FileID)
		if !ok || (file.Photo != nil && !nowUTC().Before(file.ExpiresAt)) || !safeUploadPath(s.config.DataDir, file.Path) {
			return errors.New("原文件已删除，无法重试")
		}
		job.Status = JobSubmitting
		job.Error = ""
		job.UpdatedAt = nowUTC()
		req := PrintRequest{FileID: file.ID, Printer: job.Printer, Copies: job.Copies, Color: job.Color, Duplex: job.Duplex,
			Paper: job.Paper, CustomPaper: job.CustomPaper, PaperType: job.PaperType, Tray: job.Tray,
			Orientation: job.Orientation, Scale: job.Scale, ScalePercent: job.ScalePercent,
			PageRanges: job.PageRanges, Margins: job.Margins, Watermark: job.Watermark, Preset: job.Preset}
		if file.Photo != nil {
			req = PrintRequest{FileID: file.ID, Printer: job.Printer, Copies: job.Copies, Color: file.Photo.Color, Duplex: "none"}
			printers, err := s.cups.ListPrinters(ctx)
			if err != nil {
				return err
			}
			if !printerExists(printers, req.Printer) {
				return errors.New("打印机不存在")
			}
			caps, err := s.cachedCapabilities(ctx, findPrinter(printers, req.Printer), true)
			if err != nil {
				return err
			}
			if err := resolveFilePrintOptions(&req, file, caps); err != nil {
				return err
			}
		}
		printPath, cleanupPrint, prepErr := s.preparePrintFile(ctx, file.Path, file.Filename, job.Watermark)
		if prepErr != nil {
			job.Status = JobFailed
			job.Error = prepErr.Error()
			job.UpdatedAt = nowUTC()
			_ = s.jobs.Update(*job)
			return prepErr
		}
		defer cleanupPrint()
		cupsJobID, err := s.cups.Print(ctx, printPath, req)
		if err != nil {
			job.Status = JobFailed
			job.Error = err.Error()
			job.UpdatedAt = nowUTC()
			_ = s.jobs.Update(*job)
			return err
		}
		job.CUPSJobID = cupsJobID
		job.SubmittedAt = nowUTC()
		job.Status = JobQueued
		job.UpdatedAt = nowUTC()
		return s.jobs.Update(*job)
	}
	if job.CUPSJobID == "" {
		return errors.New("任务没有 CUPS Job ID")
	}
	allowed := map[string]bool{
		"cancel": (job.Status == JobQueued || job.Status == JobPrinting || job.Status == JobPaused || job.Status == JobUnknown),
		"pause":  (job.Status == JobQueued || job.Status == JobPrinting),
		"resume": job.Status == JobPaused,
	}
	if !allowed[action] {
		return errors.New("当前状态不允许此操作")
	}
	if err := s.cups.ControlJob(ctx, action, job.CUPSJobID); err != nil {
		return err
	}
	if action == "cancel" {
		job.Status = JobCancelled
	}
	if action == "pause" {
		job.Status = JobPaused
	}
	if action == "resume" {
		job.Status = JobQueued
	}
	job.UpdatedAt = nowUTC()
	return s.jobs.Update(*job)
}

func jobIDFromPath(path, suffix string) (string, error) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 4 || parts[0] != "api" || parts[1] != "v1" || parts[2] != "print-jobs" || (suffix != "" && parts[3] != suffix) || !validJobID(parts[3]) {
		return "", errors.New("任务 ID 无效")
	}
	return parts[3], nil
}

func jobIDAndAction(path string) (string, string, error) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 5 || parts[0] != "api" || parts[1] != "v1" || parts[2] != "print-jobs" || !validJobID(parts[3]) {
		return "", "", errors.New("任务路径无效")
	}
	if parts[4] != "cancel" && parts[4] != "pause" && parts[4] != "resume" && parts[4] != "retry" {
		return "", "", errors.New("不支持的任务操作")
	}
	return parts[3], parts[4], nil
}

func validatePrintRequest(request PrintRequest) error {
	if !validFileID(request.FileID) || request.Printer == "" {
		return errors.New("必须提供有效文件 ID 和打印机")
	}
	if request.Copies < 1 || request.Copies > ProductMaxCopies {
		return fmt.Errorf("份数必须在 1 到 %d 之间", ProductMaxCopies)
	}
	if request.Color != "" && request.Color != "color" && request.Color != "monochrome" {
		return errors.New("color 只能是 color 或 monochrome")
	}
	if request.Duplex != "" && request.Duplex != "none" && request.Duplex != "long-edge" && request.Duplex != "short-edge" {
		return errors.New("duplex 参数无效")
	}
	return validateOptionSyntax(request)
}

func normalizePrintRequest(request PrintRequest) PrintRequest {
	if request.Copies < 1 {
		request.Copies = 1
	}
	if request.Color == "" {
		request.Color = "monochrome"
	}
	if request.Duplex == "" {
		request.Duplex = "none"
	}
	return request
}

func findPrinter(printers []Printer, name string) Printer {
	for _, printer := range printers {
		if printer.Name == name {
			return printer
		}
	}
	return Printer{Name: name}
}

func validateAgainstCapabilities(request PrintRequest, cap PrinterCapabilities) error {
	if request.Color == "color" && (cap.ColorSupported == nil || !*cap.ColorSupported) {
		return errors.New("color 参数不受打印机支持：仅允许黑白打印")
	}
	if request.Duplex != "" && request.Duplex != "none" {
		if cap.DuplexSupported == nil || !*cap.DuplexSupported {
			return errors.New("duplex 参数不受打印机支持")
		}
		want := "two-sided-" + request.Duplex
		found := false
		for _, mode := range cap.DuplexModes {
			if mode == want {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("duplex 参数 %s 不受打印机支持", request.Duplex)
		}
	}
	effective := cap.EffectiveMaxCopies
	if effective <= 0 {
		effective = cap.MaxCopies
	}
	if effective <= 0 {
		effective = 1
	}
	if err := validateOptionsAgainstCapabilities(request, cap); err != nil {
		return err
	}
	if request.Copies > effective {
		if cap.DeviceMaxCopies > effective {
			return fmt.Errorf("份数超过本控制台上限 %d（设备支持 %d 份）", effective, cap.DeviceMaxCopies)
		}
		return fmt.Errorf("份数超过打印机上限 %d", effective)
	}
	return nil
}

func (s *Server) cachedCapabilities(ctx context.Context, printer Printer, refresh bool) (PrinterCapabilities, error) {
	const ttl = 30 * time.Second
	s.capMu.Lock()
	defer s.capMu.Unlock()
	if s.capabilities == nil {
		s.capabilities = make(map[string]capabilityCacheEntry)
	}
	if !refresh {
		if entry, ok := s.capabilities[printer.Name]; ok && time.Now().Before(entry.expiresAt) {
			return entry.value, nil
		}
	}
	value, err := s.cups.GetPrinterCapabilities(ctx, printer)
	if err == nil || value.Source == "cups-cli-fallback" {
		s.capabilities[printer.Name] = capabilityCacheEntry{value: value, expiresAt: time.Now().Add(ttl)}
	}
	return value, err
}

func printerExists(printers []Printer, name string) bool {
	for _, printer := range printers {
		if printer.Name == name {
			return true
		}
	}
	return false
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
	contentType, err := sniffUpload(source)
	if err != nil {
		return StoredFile{}, err
	}
	if !allowedUpload(ext, contentType) {
		return StoredFile{}, fmt.Errorf("文件扩展名和内容类型不匹配：%s / %s", ext, contentType)
	}
	id, err := newID()
	if err != nil {
		return StoredFile{}, err
	}
	path := filepath.Join(dataDir, "uploads", id+ext)
	destination, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return StoredFile{}, err
	}
	defer destination.Close()
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		_ = os.Remove(path)
		return StoredFile{}, err
	}
	written, err := copyLimited(destination, source, maxSize)
	if err != nil {
		_ = os.Remove(path)
		return StoredFile{}, err
	}
	return StoredFile{ID: id, Path: path, Filename: filename, Size: written, ContentType: contentType, UploadedAt: nowUTC()}, nil
}

func sniffUpload(source multipart.File) (string, error) {
	buffer := make([]byte, 512)
	n, err := source.Read(buffer)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return http.DetectContentType(buffer[:n]), nil
}

func allowedUpload(ext, contentType string) bool {
	switch ext {
	case ".pdf":
		return contentType == "application/pdf"
	case ".png":
		return contentType == "image/png"
	case ".jpg", ".jpeg":
		return contentType == "image/jpeg"
	case ".webp":
		return contentType == "image/webp"
	case ".bmp":
		return contentType == "image/bmp"
	case ".tif", ".tiff":
		return contentType == "image/tiff"
	case ".txt":
		return strings.HasPrefix(contentType, "text/") || contentType == "application/octet-stream"
	default:
		return false
	}
}

func safeUploadPath(dataDir, path string) bool {
	root, err := filepath.Abs(filepath.Join(dataDir, "uploads"))
	if err != nil {
		return false
	}
	candidate, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(root, candidate)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func (s *Server) cleanupLoop(stop <-chan struct{}) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := s.files.CleanupExpired(nowUTC()); err != nil {
				log.Printf("清理过期文件失败：%v", err)
			}
			if lightweight {
				continue
			}
			s.cleanupIDCards(nowUTC())
			s.cleanupPhotoOrphans(nowUTC())
			if s.scanJobs != nil {
				s.cleanupScans(nowUTC())
			}
		case <-stop:
			return
		}
	}
}

func (s *Server) syncLoop(stop <-chan struct{}) {
	interval := s.config.SyncInterval
	if interval <= 0 {
		interval = 4 * time.Second
	}
	_ = s.syncJobs(context.Background())
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			_ = s.syncJobs(context.Background())
		case <-stop:
			return
		}
	}
}

func (s *Server) syncJobs(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if !s.cups.Available() {
		return errors.New("CUPS 不可用")
	}
	for _, job := range s.jobs.List() {
		if !activeJob(job.Status) || job.CUPSJobID == "" {
			continue
		}
		cupsJob, err := s.cups.QueryJob(ctx, job.CUPSJobID, job.Printer)
		if err != nil {
			job.Status = JobUnknown
			job.Error = err.Error()
			job.StatusSource = "lpstat-fallback"
			job.UpdatedAt = nowUTC()
			_ = s.jobs.Update(job)
			continue
		}
		if cupsJob.Status == JobUnknown {
			if job.Status == JobCancelled {
				continue
			}
			job.Status = JobUnknown
			job.Error = "CUPS 中未找到任务，无法确认最终结果"
		} else if terminalJob(job.Status) {
			continue
		} else {
			job.Status = cupsJob.Status
			job.Error = ""
			job.StatusSource = cupsJob.Source
			if cupsJob.FallbackReason != "" {
				job.Error = "IPP 查询失败，已回退 lpstat：" + cupsJob.FallbackReason
			}
		}
		job.UpdatedAt = nowUTC()
		if err := s.jobs.Update(job); err != nil {
			return err
		}
	}
	return nil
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
		path := r.URL.Path
		if strings.HasPrefix(path, "/api/v1/files/") {
			path = "/api/v1/files/{id}"
		}
		log.Printf("%s %s %s", r.Method, path, time.Since(started).Round(time.Millisecond))
	})
}

func randomTokenBytes() ([]byte, error) { b := make([]byte, 16); _, err := rand.Read(b); return b, err }
