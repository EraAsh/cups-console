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
	ID          string    `json:"id"`
	Path        string    `json:"path"`
	Filename    string    `json:"filename"`
	Size        int64     `json:"size"`
	ContentType string    `json:"content_type"`
	UploadedAt  time.Time `json:"uploaded_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type Job struct {
	ID        string    `json:"id"`
	CUPSJobID string    `json:"cups_job_id,omitempty"`
	Filename  string    `json:"filename"`
	Printer   string    `json:"printer"`
	Status    string    `json:"status"`
	Copies    int       `json:"copies"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

var errUploadTooLarge = errors.New("文件超过 50 MB 限制")
var errInvalidFileID = errors.New("文件 ID 无效")

func newID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", fmt.Errorf("生成随机 ID 失败：%w", err)
	}
	return hex.EncodeToString(bytes[:]), nil
}

func validFileID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, char := range id {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return false
		}
	}
	return true
}

func nowUTC() time.Time { return time.Now().UTC() }

type JobStore struct {
	path string
	mu   sync.Mutex
	jobs []Job
}

func NewJobStore(path string) (*JobStore, error) {
	store := &JobStore{path: path, jobs: []Job{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &store.jobs); err != nil {
		return nil, fmt.Errorf("读取任务记录失败：%w", err)
	}
	return store, nil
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
	for index := range s.jobs {
		if s.jobs[index].ID == job.ID {
			s.jobs[index] = job
			return s.persist()
		}
	}
	return errors.New("任务不存在")
}

func (s *JobStore) Get(id string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range s.jobs {
		if job.ID == id {
			return job, true
		}
	}
	return Job{}, false
}

func (s *JobStore) List() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]Job, len(s.jobs))
	copy(result, s.jobs)
	return result
}

func (s *JobStore) persist() error {
	data, err := json.MarshalIndent(s.jobs, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(s.path, data)
}

type FileStore struct {
	path  string
	mu    sync.Mutex
	files map[string]StoredFile
}

func NewFileStore(path string) (*FileStore, error) {
	store := &FileStore{path: path, files: map[string]StoredFile{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &store.files); err != nil {
		return nil, fmt.Errorf("读取文件索引失败：%w", err)
	}
	return store, nil
}

func (s *FileStore) Add(file StoredFile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[file.ID] = file
	return s.persist()
}

func (s *FileStore) Get(id string) (StoredFile, bool) {
	if !validFileID(id) {
		return StoredFile{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	file, ok := s.files[id]
	return file, ok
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
	for id, file := range s.files {
		if !file.ExpiresAt.IsZero() && now.After(file.ExpiresAt) {
			_ = os.Remove(file.Path)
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
	temporary, err := os.CreateTemp(filepath.Dir(path), ".atomic-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(0600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryName, path)
}

func copyLimited(destination io.Writer, source io.Reader, limit int64) (int64, error) {
	written, err := io.Copy(destination, io.LimitReader(source, limit+1))
	if err != nil {
		return written, err
	}
	if written > limit {
		return written, errUploadTooLarge
	}
	return written, nil
}
