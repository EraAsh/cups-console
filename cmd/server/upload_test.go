package main

import (
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveUploadSanitizesFilenameAndUsesPrivateFile(t *testing.T) {
	dir := t.TempDir()
	file := newMultipartTempFile(t, "%PDF-1.7\n")
	stored, err := saveUpload(dir, &multipart.FileHeader{Filename: "../../secret.pdf"}, file, 100)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Filename != "secret.pdf" || !validFileID(stored.ID) {
		t.Fatalf("stored = %#v", stored)
	}
	info, err := os.Stat(stored.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("permissions = %o", info.Mode().Perm())
	}
}

func TestSaveUploadRejectsUnsupportedTypeForgedExtensionAndOversize(t *testing.T) {
	dir := t.TempDir()
	if _, err := saveUpload(dir, &multipart.FileHeader{Filename: "x.exe"}, newMultipartTempFile(t, "data"), 100); err == nil {
		t.Fatal("unsupported extension accepted")
	}
	if _, err := saveUpload(dir, &multipart.FileHeader{Filename: "x.pdf"}, newMultipartTempFile(t, "plain text"), 100); err == nil {
		t.Fatal("forged PDF accepted")
	}
	if _, err := saveUpload(dir, &multipart.FileHeader{Filename: "x.txt"}, newMultipartTempFile(t, "123456"), 5); err == nil {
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

var _ = strings.NewReader
