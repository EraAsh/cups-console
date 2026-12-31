package main

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOfficeUploadFailure(t *testing.T) {
	s := newTestServer(t)
	for _, tc := range []struct {
		ext  string
		size int64
		want int
	}{{"xlsx", 2048, 400}, {"doc", 2048, 400}, {"pptx", 80, 413}} {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		f, _ := m.CreateFormFile("file", "secret."+tc.ext)
		f.Write(bytes.Repeat([]byte("X"), 256))
		m.Close()
		req := httptest.NewRequest("POST", "/api/v1/files", &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		s.config.MaxUpload = tc.size
		w := httptest.NewRecorder()
		s.upload(w, req)
		if w.Code != tc.want || strings.Contains(w.Body.String(), "secret") {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}
func TestOfficeArea(t *testing.T) {
	for _, v := range []string{"A1:B2", "XFD1:XFD1048576", ""} {
		if !validArea(v) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"B3:A1", "A0:B1", "A1:XFE2", "A1:B1048577", "A1;C2"} {
		if validArea(v) {
			t.Fatal(v)
		}
	}
}
func TestOfficeDeadline(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "python3"), []byte("#!/bin/sh\nexec sleep 3\n"), 0700)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if !errors.Is(runOffice(ctx, dir, "docx", officeOptions{}), context.DeadlineExceeded) {
		t.Fatal("timeout")
	}
}
