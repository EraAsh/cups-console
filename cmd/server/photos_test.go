package main

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPhotoPrepareRejectsInvalidLayout(t *testing.T) {
	s := &Server{config: Config{DataDir: t.TempDir(), MaxUpload: 1 << 20}}
	w := httptest.NewRecorder()
	s.api(w, photoUploadRequest(t, "photo.png", makeTestPNG(10, 10), `{"paper":"A5","n_up":3}`))
	if w.Code != 400 || !strings.Contains(w.Body.String(), "拼版") {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}

func photoUploadRequest(t *testing.T, name string, data []byte, options string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	if options != "" {
		if err := m.WriteField("options", options); err != nil {
			t.Fatal(err)
		}
	}
	part, err := m.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/v1/photos/prepare", &body)
	r.Header.Set("Content-Type", m.FormDataContentType())
	return r
}

func TestPhotoPrepareRejectsHEIC(t *testing.T) {
	s := &Server{config: Config{DataDir: t.TempDir(), MaxUpload: 1 << 20}}
	w := httptest.NewRecorder()
	s.api(w, photoUploadRequest(t, "photo.HEIC", []byte("not decoded"), ""))
	if w.Code != 415 || !strings.Contains(w.Body.String(), "不支持 HEIC") {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}
