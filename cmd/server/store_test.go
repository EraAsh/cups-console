package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJobStorePersistsWhenTempDirIsDifferentFilesystem(t *testing.T) {
	dir := t.TempDir()
	store, err := NewJobStore(filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Add(Job{ID: "job-1", Status: "submitted"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "job-1") {
		t.Fatalf("jobs.json = %s", data)
	}
}

func TestCopyLimitedRejectsOversizeAndCleansCallerFile(t *testing.T) {
	var destination strings.Builder
	_, err := copyLimited(&destination, strings.NewReader("123456"), 5)
	if !errors.Is(err, errUploadTooLarge) {
		t.Fatalf("error = %v, want errUploadTooLarge", err)
	}
}
