package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type StoredFile struct {
	ID          string         `json:"id"`
	Path        string         `json:"path"`
	Filename    string         `json:"filename"`
	Size        int64          `json:"size"`
	ContentType string         `json:"content_type"`
	UploadedAt  time.Time      `json:"uploaded_at"`
	ExpiresAt   time.Time      `json:"expires_at"`
	Photo       *preparedPhoto `json:"photo,omitempty"`
}

type Job struct {
	RelayOwner   string        `json:"relay_owner,omitempty"`
	ID           string        `json:"id"`
	FileID       string        `json:"file_id,omitempty"`
	CUPSJobID    string        `json:"cups_job_id,omitempty"`
	Kind         string        `json:"kind,omitempty"`
	Filename     string        `json:"filename"`
	Printer      string        `json:"printer"`
	Status       string        `json:"status"`
	StatusSource string        `json:"status_source,omitempty"`
	Copies       int           `json:"copies"`
	Color        string        `json:"color"`
	Duplex       string        `json:"duplex"`
	Paper        string        `json:"paper,omitempty"`
	CustomPaper  *CustomPaper  `json:"custom_paper,omitempty"`
	PaperType    string        `json:"paper_type,omitempty"`
	Tray         string        `json:"tray,omitempty"`
	Orientation  string        `json:"orientation,omitempty"`
	Scale        string        `json:"scale,omitempty"`
	ScalePercent int           `json:"scale_percent,omitempty"`
	PageRanges   string        `json:"page_ranges,omitempty"`
	Margins      *Margins      `json:"margins,omitempty"`
	Watermark    *Watermark    `json:"watermark,omitempty"`
	Preset       string        `json:"preset,omitempty"`
	IDCardLayout *IDCardLayout `json:"idcard_layout,omitempty"`
	Error        string        `json:"error,omitempty"`
	CreatedAt    time.Time     `json:"created_at"`
	SubmittedAt  time.Time     `json:"submitted_at,omitempty"`
	UpdatedAt    time.Time     `json:"updated_at"`
}

const (
	JobUploaded   = "uploaded"
	JobSubmitting = "submitting"
	JobQueued     = "queued"
	JobPrinting   = "printing"
	JobPaused     = "paused"
	JobCompleted  = "completed"
	JobCancelled  = "cancelled"
	JobFailed     = "failed"
	JobUnknown    = "unknown"
)

var errUploadTooLarge = errors.New("文件超过 50 MB 限制")

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("生成随机 ID 失败：%w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
func validFileID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
func validJobID(id string) bool { return validFileID(id) }
func nowUTC() time.Time         { return time.Now().UTC() }

// JobStore is a small atomic JSON store used until SQLite is introduced.
type JobStore struct {
	path string
	mu   sync.Mutex
	jobs []Job
}

func NewJobStore(path string) (*JobStore, error) {
	s := &JobStore{path: path, jobs: []Job{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.jobs); err != nil {
		return nil, fmt.Errorf("读取任务记录失败：%w", err)
	}
	for i := range s.jobs {
		s.jobs[i] = normalizeJob(s.jobs[i])
	}
	return s, nil
}
func (s *JobStore) Add(job Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobs = append([]Job{job}, s.jobs...)
	return s.persist()
}
func (s *JobStore) Update(job Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.jobs {
		if s.jobs[i].ID == job.ID {
			s.jobs[i] = job
			return s.persist()
		}
	}
	return errors.New("任务不存在")
}
func (s *JobStore) Get(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.ID == id {
			return j, true
		}
	}
	return Job{}, false
}
func (s *JobStore) List() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Job, len(s.jobs))
	copy(out, s.jobs)
	return out
}
func (s *JobStore) persist() error {
	data, err := json.MarshalIndent(s.jobs, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(s.path, data)
}

func terminalJob(status string) bool {
	return status == JobCompleted || status == JobCancelled || status == JobFailed
}
func activeJob(status string) bool {
	return status == JobQueued || status == JobPrinting || status == JobPaused || status == JobSubmitting || status == JobUnknown
}

func normalizeJob(job Job) Job {
	if job.Copies < 1 {
		job.Copies = 1
	}

	if job.Color == "" {
		job.Color = "color"
	}
	if job.Duplex == "" {
		job.Duplex = "none"
	}
	return job
}

type FileStore struct {
	path  string
	mu    sync.Mutex
	files map[string]StoredFile
}

func NewFileStore(path string) (*FileStore, error) {
	s := &FileStore{path: path, files: map[string]StoredFile{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.files); err != nil {
		return nil, fmt.Errorf("读取文件索引失败：%w", err)
	}
	return s, nil
}
func (s *FileStore) Add(file StoredFile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if file.Photo != nil {
		var count int
		bytes := file.Size
		for _, current := range s.files {
			if current.Photo != nil {
				count++
				bytes += current.Size
			}
		}
		if count >= 64 || bytes > 256<<20 {
			return errPhotoQuota
		}
	}
	s.files[file.ID] = file
	if err := s.persist(); err != nil {
		delete(s.files, file.ID)
		return err
	}
	return nil
}
func (s *FileStore) Get(id string) (StoredFile, bool) {
	if !validFileID(id) {
		return StoredFile{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.files[id]
	return f, ok
}
func (s *FileStore) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, id)
	return s.persist()
}
func (s *FileStore) CleanupExpired(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id, f := range s.files {
		if !f.ExpiresAt.IsZero() && now.After(f.ExpiresAt) {
			_ = os.Remove(f.Path)
			delete(s.files, id)
			changed = true
		}
	}
	if changed {
		return s.persist()
	}
	return nil
}
func (s *FileStore) persist() error {
	data, err := json.MarshalIndent(s.files, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(s.path, data)
}

func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".atomic-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
func copyLimited(dst io.Writer, src io.Reader, limit int64) (int64, error) {
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return n, err
	}
	if n > limit {
		return n, errUploadTooLarge
	}
	return n, nil
}
