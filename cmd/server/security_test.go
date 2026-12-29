package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRandomIDIsOpaqueAndUnique(t *testing.T) {
	first, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	second, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) != 32 || !validFileID(first) || !validFileID(second) {
		t.Fatalf("ids = %q, %q", first, second)
	}
}

func TestFileStoreRejectsPathTraversalAndGlobIDs(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileStore(filepath.Join(dir, "files.json"))
	if err != nil {
		t.Fatal(err)
	}
	stored := StoredFile{ID: "0123456789abcdef0123456789abcdef", Path: filepath.Join(dir, "uploads", "safe.pdf"), Filename: "safe.pdf"}
	if err := store.Add(stored); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"../jobs", "*", "../../etc/passwd", "", "abc", string(make([]byte, 300))} {
		if _, ok := store.Get(id); ok {
			t.Fatalf("unsafe id accepted: %q", id)
		}
	}
	if _, ok := store.Get(stored.ID); !ok {
		t.Fatal("valid id rejected")
	}
}

func TestFileStorePersistsAndCleansExpiredFiles(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "uploads", "file.pdf")
	if err := os.MkdirAll(filepath.Dir(filePath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := NewFileStore(filepath.Join(dir, "files.json"))
	if err != nil {
		t.Fatal(err)
	}
	file := StoredFile{ID: "0123456789abcdef0123456789abcdef", Path: filePath, ExpiresAt: nowUTC().Add(-time.Hour)}
	if err := store.Add(file); err != nil {
		t.Fatal(err)
	}
	if err := store.CleanupExpired(nowUTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file still exists: %v", err)
	}
}

func TestComposeBindsUIPortsToLoopbackOnly(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"127.0.0.1:631:631", "127.0.0.1:18767:18767"} {
		if !strings.Contains(text, want) {
			t.Fatalf("docker-compose.yml missing %q", want)
		}
	}
	if strings.Contains(text, "\"/uploads") {
		t.Fatal("unused /uploads mount remains")
	}
}
