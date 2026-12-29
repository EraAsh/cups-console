package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type sequenceRunner struct {
	outputs map[string][]string
	calls   map[string]int
	err     error
	args    map[string][]string
}

func (r *sequenceRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	if r.args != nil {
		r.args[name] = append([]string(nil), args...)
	}
	if r.err != nil {
		return nil, r.err
	}
	index := r.calls[name]
	r.calls[name]++
	values := r.outputs[name]
	if index >= len(values) {
		return []byte(""), nil
	}
	return []byte(values[index]), nil
}

func testServerWithRunner(t *testing.T, runner commandRunner, available bool) (*Server, *JobStore, *FileStore) {
	t.Helper()
	dir := t.TempDir()
	jobs, err := NewJobStore(filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := NewFileStore(filepath.Join(dir, "files.json"))
	if err != nil {
		t.Fatal(err)
	}
	cups := &CUPSClient{runner: runner, available: func() bool { return available }, queryWait: time.Second, printWait: time.Second}
	return &Server{config: Config{DataDir: dir, APIToken: "secret", SyncInterval: time.Millisecond}, jobs: jobs, files: files, cups: cups}, jobs, files
}

func TestTaskStateQueuedPrintingCompleted(t *testing.T) {
	runner := &sequenceRunner{calls: map[string]int{}, outputs: map[string][]string{"lpstat": {"Office-77 user 1  Tue\n", ""}}}
	server, jobs, _ := testServerWithRunner(t, runner, true)
	job := Job{ID: "0123456789abcdef0123456789abcdef", CUPSJobID: "Office-77", Printer: "Office", Status: JobQueued, UpdatedAt: nowUTC()}
	_ = jobs.Add(job)
	if err := server.syncJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	current, _ := jobs.Get(job.ID)
	if current.Status != JobQueued {
		t.Fatalf("status=%s", current.Status)
	}
	runner.outputs["lpstat"] = []string{"Office-77 user 1 printing\n", ""}
	runner.calls["lpstat"] = 0
	if err := server.syncJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	current, _ = jobs.Get(job.ID)
	if current.Status != JobPrinting {
		t.Fatalf("status=%s", current.Status)
	}
	runner.outputs["lpstat"] = []string{"", "Office-77 user 1 completed\n"}
	runner.calls["lpstat"] = 0
	if err := server.syncJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	current, _ = jobs.Get(job.ID)
	if current.Status != JobCompleted {
		t.Fatalf("status=%s", current.Status)
	}
}

func TestTaskStatePausedAndUnknown(t *testing.T) {
	runner := &sequenceRunner{calls: map[string]int{}, outputs: map[string][]string{"lpstat": {"Office-77 user 1 paused\n", ""}}}
	server, jobs, _ := testServerWithRunner(t, runner, true)
	job := Job{ID: "0123456789abcdef0123456789abcdef", CUPSJobID: "Office-77", Printer: "Office", Status: JobQueued}
	_ = jobs.Add(job)
	_ = server.syncJobs(context.Background())
	current, _ := jobs.Get(job.ID)
	if current.Status != JobPaused {
		t.Fatalf("status=%s", current.Status)
	}
	runner.outputs["lpstat"] = []string{"", ""}
	_ = server.syncJobs(context.Background())
	current, _ = jobs.Get(job.ID)
	if current.Status != JobUnknown {
		t.Fatalf("status=%s", current.Status)
	}
}

func TestTaskControlsAndCompletedRetryRejected(t *testing.T) {
	runner := &sequenceRunner{calls: map[string]int{}, outputs: map[string][]string{"cancel": {"cancelled\n"}, "lp": {""}}}
	server, jobs, _ := testServerWithRunner(t, runner, true)
	job := Job{ID: "0123456789abcdef0123456789abcdef", CUPSJobID: "Office-77", Printer: "Office", Status: JobPrinting}
	_ = jobs.Add(job)
	if err := server.applyJobControl(context.Background(), &job, "cancel"); err != nil {
		t.Fatal(err)
	}
	if job.Status != JobCancelled {
		t.Fatalf("status=%s", job.Status)
	}
	job.Status = JobCompleted
	if err := server.applyJobControl(context.Background(), &job, "retry"); err == nil {
		t.Fatal("completed retry accepted")
	}
}

func TestTaskControlsRejectInvalidStateAndMissingTask(t *testing.T) {
	runner := &sequenceRunner{calls: map[string]int{}, outputs: map[string][]string{}}
	server, jobs, _ := testServerWithRunner(t, runner, true)
	job := Job{ID: "0123456789abcdef0123456789abcdef", CUPSJobID: "Office-77", Status: JobCompleted}
	_ = jobs.Add(job)
	if err := server.applyJobControl(context.Background(), &job, "pause"); err == nil {
		t.Fatal("completed pause accepted")
	}
	recorder := httptest.NewRecorder()
	server.routes().ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/print-jobs/not-a-job/cancel", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status=%d", recorder.Code)
	}
}

func TestReadyzStates(t *testing.T) {
	server, _, _ := testServerWithRunner(t, &sequenceRunner{calls: map[string]int{}}, false)
	rr := httptest.NewRecorder()
	server.ready(rr, httptest.NewRequest(http.MethodGet, "/api/v1/readyz", nil))
	if rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), "客户端未安装") {
		t.Fatalf("missing cups: %d %s", rr.Code, rr.Body.String())
	}
	server, _, _ = testServerWithRunner(t, &sequenceRunner{calls: map[string]int{}, err: errors.New("connection refused")}, true)
	rr = httptest.NewRecorder()
	server.ready(rr, httptest.NewRequest(http.MethodGet, "/api/v1/readyz", nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("cups down: %d", rr.Code)
	}
	server, _, _ = testServerWithRunner(t, &sequenceRunner{calls: map[string]int{}, outputs: map[string][]string{"lpstat": {"system default destination: none\n"}}}, true)
	rr = httptest.NewRecorder()
	server.ready(rr, httptest.NewRequest(http.MethodGet, "/api/v1/readyz", nil))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "no_printers") {
		t.Fatalf("no printers: %d %s", rr.Code, rr.Body.String())
	}
	server, _, _ = testServerWithRunner(t, &sequenceRunner{calls: map[string]int{}, outputs: map[string][]string{"lpstat": {"printer Office is idle. enabled\n"}}}, true)
	rr = httptest.NewRecorder()
	server.ready(rr, httptest.NewRequest(http.MethodGet, "/api/v1/readyz", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("ready: %d %s", rr.Code, rr.Body.String())
	}
}

func TestJobStoreRestoresUnfinishedTask(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "jobs.json")
	first, err := NewJobStore(path)
	if err != nil {
		t.Fatal(err)
	}
	job := Job{ID: "0123456789abcdef0123456789abcdef", CUPSJobID: "Office-77", Status: JobPrinting, UpdatedAt: nowUTC()}
	if err := first.Add(job); err != nil {
		t.Fatal(err)
	}
	second, err := NewJobStore(path)
	if err != nil {
		t.Fatal(err)
	}
	restored, ok := second.Get(job.ID)
	if !ok || restored.Status != JobPrinting {
		t.Fatalf("restored=%#v ok=%v", restored, ok)
	}
}

func TestRetryPreservesPrintOptions(t *testing.T) {
	runner := &sequenceRunner{calls: map[string]int{}, outputs: map[string][]string{"lp": {"request id is Office-88 (1 file(s))\n"}}, args: map[string][]string{}}
	server, jobs, files := testServerWithRunner(t, runner, true)
	uploads := filepath.Join(server.config.DataDir, "uploads")
	if err := os.MkdirAll(uploads, 0700); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(uploads, "0123456789abcdef0123456789abcdef.txt")
	if err := os.WriteFile(filePath, []byte("test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := StoredFile{ID: "0123456789abcdef0123456789abcdef", Path: filePath, Filename: "test.txt"}
	if err := files.Add(file); err != nil {
		t.Fatal(err)
	}
	job := Job{ID: "abcdef0123456789abcdef0123456789", FileID: file.ID, CUPSJobID: "Office-77", Printer: "Office", Status: JobFailed, Copies: 3, Color: "monochrome", Duplex: "long-edge"}
	if err := jobs.Add(job); err != nil {
		t.Fatal(err)
	}
	if err := server.applyJobControl(context.Background(), &job, "retry"); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(runner.args["lp"], " ")
	for _, want := range []string{"-n 3", "ColorModel=Gray", "sides=two-sided-long-edge"} {
		if !strings.Contains(args, want) {
			t.Fatalf("lp args %q missing %q", args, want)
		}
	}
}
