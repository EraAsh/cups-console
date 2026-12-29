package main

import (
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveUploadSanitizesFilenameAndUsesPrivateFile(t *testing.T) {
	dir := t.TempDir()
	header := &multipart.FileHeader{Filename: "../../secret.pdf"}
	file := newMultipartTempFile(t, "pdf-data")
	stored, err := saveUpload(dir, header, file, 100)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Filename != "secret.pdf" {
		t.Fatalf("filename = %q", stored.Filename)
	}
	path, _, ok := uploadedPath(dir, stored.ID)
	if !ok {
		t.Fatal("uploaded file not found")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestSaveUploadRejectsUnsupportedTypeAndOversize(t *testing.T) {
	dir := t.TempDir()
	file := newMultipartTempFile(t, "data")
	if _, err := saveUpload(dir, &multipart.FileHeader{Filename: "x.exe"}, file, 100); err == nil {
		t.Fatal("unsupported extension accepted")
	}
	file = newMultipartTempFile(t, "123456")
	if _, err := saveUpload(dir, &multipart.FileHeader{Filename: "x.pdf"}, file, 5); err == nil {
		t.Fatal("oversize upload accepted")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "uploads"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("partial files remain: %d", len(entries))
	}
}

func newMultipartTempFile(t *testing.T, data string) multipart.File {
	t.Helper()
	request := httptest.NewRequest("POST", "/", strings.NewReader(data))
	file, header, err := request.FormFile("missing")
	if err == nil {
		file.Close()
		_ = header
	}
	tmp, err := os.CreateTemp(t.TempDir(), "upload")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.WriteString(data); err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	return tmp
}
