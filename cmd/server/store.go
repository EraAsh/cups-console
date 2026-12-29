package main

import (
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
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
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
	temporary, err := os.CreateTemp(filepath.Dir(s.path), ".jobs-*.json")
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
	return os.Rename(temporaryName, s.path)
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

func newID() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
