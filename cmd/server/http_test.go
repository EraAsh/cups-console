package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestHealthAndDevicesWithoutCUPS(t *testing.T) {
	dir := t.TempDir()
	jobs, err := NewJobStore(filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := NewFileStore(filepath.Join(dir, "files.json"))
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{config: Config{DataDir: dir, APIToken: "secret", MaxUpload: 100}, jobs: jobs, files: files, cups: &CUPSClient{available: func() bool { return false }}}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	recorder := httptest.NewRecorder()
	server.health(recorder, request)
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" {
		t.Fatalf("body = %#v", body)
	}
}

func TestWriteAPIRequiresToken(t *testing.T) {
	dir := t.TempDir()
	jobs, _ := NewJobStore(filepath.Join(dir, "jobs.json"))
	files, _ := NewFileStore(filepath.Join(dir, "files.json"))
	server := &Server{config: Config{APIToken: "secret"}, jobs: jobs, files: files, cups: &CUPSClient{available: func() bool { return false }}}
	recorder := httptest.NewRecorder()
	server.routes().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/files", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", recorder.Code)
	}
}
