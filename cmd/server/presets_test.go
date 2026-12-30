package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type captureRunner struct {
	calls [][]string
	err   error
}

func (c *captureRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	c.calls = append(c.calls, append([]string{name}, args...))
	if c.err != nil {
		return nil, c.err
	}
	if name == "lp" {
		return []byte("request id is MFC-7360-42 (1 file(s))\n"), nil
	}
	return []byte(""), nil
}

func newTestServer(t *testing.T) *Server {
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
	presets, err := NewPresetStore(filepath.Join(dir, "presets.json"))
	if err != nil {
		t.Fatal(err)
	}
	paperPresets, err := NewPaperPresetStore(filepath.Join(dir, "paper-presets.json"))
	if err != nil {
		t.Fatal(err)
	}
	return &Server{
		config:            Config{DataDir: dir, APIToken: "secret", MaxUpload: 1 << 20},
		jobs:              jobs,
		files:             files,
		presetsStore:      presets,
		paperPresetsStore: paperPresets,
		cups:              &CUPSClient{available: func() bool { return true }, queryWait: time.Second, printWait: time.Second, runner: &captureRunner{}},
	}
}

func TestPrintPresetCRUDAndReload(t *testing.T) {
	s := newTestServer(t)
	body := `{"paper":"iso_a4_210x297mm","orientation":"landscape","scale":"custom","scale_percent":80,"page_ranges":"1-3","margins":{"top":10,"bottom":10,"left":12,"right":12,"unit":"mm"},"copies":2,"color":"monochrome","duplex":"none"}`
	rec := httptest.NewRecorder()
	s.presets(rec, httptest.NewRequest(http.MethodPut, "/api/v1/presets/%E6%A0%87%E5%87%86A4", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("put status=%d body=%s", rec.Code, rec.Body.String())
	}
	list := httptest.NewRecorder()
	s.presets(list, httptest.NewRequest(http.MethodGet, "/api/v1/presets", nil))
	var payload struct {
		Presets []Preset `json:"presets"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Presets) != 1 || payload.Presets[0].Name != "标准A4" || payload.Presets[0].Options.ScalePercent != 80 {
		t.Fatalf("presets = %+v", payload.Presets)
	}
	// 重启后从磁盘重新加载
	reloaded, err := NewPresetStore(s.config.DataDir + "/presets.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.Get("标准A4"); !ok {
		t.Fatal("preset not persisted")
	}
	// 修改
	rec = httptest.NewRecorder()
	s.presets(rec, httptest.NewRequest(http.MethodPut, "/api/v1/presets/%E6%A0%87%E5%87%86A4", strings.NewReader(`{"copies":3,"color":"monochrome","duplex":"none"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", rec.Code, rec.Body.String())
	}
	if p, _ := s.presetsStore.Get("标准A4"); p.Options.Copies != 3 {
		t.Fatalf("update not applied: %+v", p.Options)
	}
	// 删除
	rec = httptest.NewRecorder()
	s.presets(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/presets/%E6%A0%87%E5%87%86A4", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d", rec.Code)
	}
	if _, ok := s.presetsStore.Get("标准A4"); ok {
		t.Fatal("preset still present")
	}
	// 非法名称
	rec = httptest.NewRecorder()
	s.presets(rec, httptest.NewRequest(http.MethodPut, "/api/v1/presets/a/b", strings.NewReader(`{"copies":1}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid name status=%d", rec.Code)
	}
}

func TestPaperPresetCRUD(t *testing.T) {
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.paperPresets(rec, httptest.NewRequest(http.MethodPut, "/api/v1/paper-presets/%E5%8D%A1%E7%89%87", strings.NewReader(`{"width":3.5,"height":2,"unit":"inch"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("put status=%d body=%s", rec.Code, rec.Body.String())
	}
	p, ok := s.paperPresetsStore.Get("卡片")
	if !ok || p.Unit != "inch" || p.Width != 3.5 {
		t.Fatalf("paper preset = %+v ok=%v", p, ok)
	}
	// 超限尺寸拒绝
	rec = httptest.NewRecorder()
	s.paperPresets(rec, httptest.NewRequest(http.MethodPut, "/api/v1/paper-presets/bad", strings.NewReader(`{"width":1,"height":1,"unit":"mm"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("tiny paper preset status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	s.paperPresets(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/paper-presets/%E5%8D%A1%E7%89%87", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d", rec.Code)
	}
	if _, ok := s.paperPresetsStore.Get("卡片"); ok {
		t.Fatal("paper preset still present")
	}
}

func TestRetryPreservesPaperOptions(t *testing.T) {
	s := newTestServer(t)
	runner := s.cups.runner.(*captureRunner)
	fileID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	job := Job{
		ID: "0123456789abcdef0123456789abcdef", FileID: fileID,
		Printer: "MFC-7360", Status: JobCancelled, Copies: 2, Color: "monochrome", Duplex: "none",
		Paper: "iso_a5_148x210mm", PaperType: "plain", Tray: "tray-1", Orientation: "landscape",
		Scale: "custom", ScalePercent: 80, PageRanges: "1-3,5",
		Margins: &Margins{Top: 10, Bottom: 10, Left: 12, Right: 12, Unit: "mm"},
	}
	if err := s.jobs.Add(job); err != nil {
		t.Fatal(err)
	}
	// 上传目录里放一个真实文件
	dir := filepath.Join(s.config.DataDir, "uploads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, fileID+".pdf"), []byte("%PDF-1.4 test"), 0600); err != nil {
		t.Fatal(err)
	}
	// 直接调用 applyJobControl 会检查文件存在与路径安全
	stored := StoredFile{ID: fileID, Filename: "doc.pdf", Path: filepath.Join(dir, fileID+".pdf"), ContentType: "application/pdf", ExpiresAt: nowUTC().Add(time.Hour)}
	if err := s.files.Add(stored); err != nil {
		t.Fatal(err)
	}
	loaded, _ := s.jobs.Get(job.ID)
	if err := s.applyJobControl(context.Background(), &loaded, "retry"); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) == 0 {
		t.Fatal("lp was not called")
	}
	args := strings.Join(runner.calls[0], " ")
	for _, want := range []string{"media=iso_a5_148x210mm", "media-type=plain", "InputSlot=Tray1", "orientation-requested=4", "scaling=80", "page-ranges=1-3,5", "-n 2"} {
		if !strings.Contains(args, want) {
			t.Fatalf("retry args missing %q: %s", want, args)
		}
	}
}

func TestLegacyJobLoadsWithSafeDefaults(t *testing.T) {
	job := normalizeJob(Job{})
	if job.Copies != 1 || job.Color == "" || job.Duplex != "none" {
		t.Fatalf("legacy defaults wrong: %+v", job)
	}
	if job.Paper != "" || job.CustomPaper != nil || job.Margins != nil {
		t.Fatalf("new fields should stay empty for legacy jobs: %+v", job)
	}
}

func TestWatermarkValidSyntaxStillBlockedAtPrint(t *testing.T) {
	req := PrintRequest{Watermark: &Watermark{Text: "内部", Angle: 30, Opacity: 0.2, FontSize: 40}}
	if err := validateOptionSyntax(req); err != nil {
		t.Fatal(err)
	}
	// 打印阶段对 watermark 一律 400（仅预览），错误文案由 handlers 保证
	if !strings.Contains(watermarkPrintUnsupportedError().Error(), "watermark") {
		t.Fatalf("unexpected watermark error text: %v", watermarkPrintUnsupportedError())
	}
}
