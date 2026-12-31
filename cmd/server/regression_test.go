package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaneModeNames(t *testing.T) {
	cases := map[string]string{
		"color": "24bit Color",
		"gray":  "Gray",
		"bw":    "Black & White",
		"":      "24bit Color",
		"other": "24bit Color",
	}
	for in, want := range cases {
		if got := saneModeName(in); got != want {
			t.Fatalf("saneModeName(%q)=%q want %q", in, got, want)
		}
	}
}

func fakeUSBLPSysfs(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dev := filepath.Join(root, "bus", "usb", "devices")
	iface := filepath.Join(dev, "3-1:1.0")
	if err := os.MkdirAll(iface, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../../../bus/usb/drivers/usblp", filepath.Join(iface, "driver")); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(dev, "3-1")
	if err := os.MkdirAll(parent, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(parent, "idVendor"), []byte("04f9\n"), 0644)
	_ = os.WriteFile(filepath.Join(parent, "idProduct"), []byte("024d\n"), 0644)
	_ = os.WriteFile(filepath.Join(parent, "product"), []byte("Brother MFC-7360\n"), 0644)
	t.Setenv("CUPS_CONSOLE_SYSFS", root)
	return root
}

func doAPI(t *testing.T, s *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	return rec
}

func TestScannersExposesUSBLPClaimWarning(t *testing.T) {
	fakeUSBLPSysfs(t)
	t.Setenv("CUPS_CONSOLE_ESCL_TARGETS", "")
	t.Setenv("PATH", t.TempDir())
	s := newTestServer(t)
	rec := doAPI(t, s, http.MethodGet, "/api/v1/scanners", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Scanners    []ScannerInfo `json:"scanners"`
		USBLPClaims []USBClaim    `json:"usblp_claims"`
		Warnings    []string      `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.USBLPClaims) != 1 || out.USBLPClaims[0].Vendor != "04f9" || out.USBLPClaims[0].Product != "024d" {
		t.Fatalf("claims=%+v", out.USBLPClaims)
	}
	if len(out.Warnings) == 0 || !strings.Contains(out.Warnings[0], "usblp") {
		t.Fatalf("warnings=%v", out.Warnings)
	}
}

func TestCreateScanFailsWithUSBLPHint(t *testing.T) {
	fakeUSBLPSysfs(t)
	t.Setenv("CUPS_CONSOLE_ESCL_TARGETS", "")
	t.Setenv("PATH", t.TempDir())
	s := newTestServer(t)
	rec := doAPI(t, s, http.MethodPost, "/api/v1/scans", `{"scanner":"sane:brother4:bus2;dev1","source":"flatbed","mode":"gray","resolution":300,"paper":"a4","format":"png"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "usblp") {
		t.Fatalf("missing usblp hint: %s", rec.Body.String())
	}
}

func TestScanFailureErrorIncludesUSBLPHint(t *testing.T) {
	fakeUSBLPSysfs(t)
	bin := t.TempDir()
	script := filepath.Join(bin, "scanimage")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Error during device I/O' >&2\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	s := newTestServer(t)
	p := ScanParams{Scanner: "sane:x", Source: "flatbed", Mode: "color", Resolution: 100, Paper: "a4", Format: "png"}
	_ = validateScanParams(&p)
	dir := t.TempDir()
	_, err := s.runSANEScan(context.Background(), "brother4:bus2;dev1", dir, p)
	if err == nil || !strings.Contains(err.Error(), "usblp") {
		t.Fatalf("want usblp hint, got %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("failed scan left temp files: %v", entries)
	}
}

func regressionCaps() PrinterCapabilities {
	no := false
	yes := false
	caps := basePrinterCapabilities(Printer{Name: "MFC-7360"})
	caps.ColorSupported = &no
	caps.DuplexSupported = &yes
	caps.BorderlessSupported = &no
	w, h := 210.0, 297.0
	caps.PaperSizes = []PaperSize{{Name: "A4", RawName: "iso_a4_210x297mm", WidthMM: &w, HeightMM: &h}}
	caps.DefaultPaperSize = &PaperSize{Name: "A4", RawName: "iso_a4_210x297mm", WidthMM: &w, HeightMM: &h}
	caps.MaxCopies = 99
	caps.EffectiveMaxCopies = 99
	caps.Source = "ipp"
	return caps
}

func regressionServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t)
	runner := fakeCommandRunner{outputs: map[string]string{
		"lpstat": "printer MFC-7360 is idle. enabled\nsystem default destination: MFC-7360\ndevice for MFC-7360: usb://Brother/MFC-7360\n",
		"lp":     "request id is MFC-7360-99 (1 file(s))\n",
	}}
	s.cups = &CUPSClient{runner: runner, available: func() bool { return true }, queryWait: time.Second, printWait: time.Second}
	s.capabilities = map[string]capabilityCacheEntry{
		"MFC-7360": {value: regressionCaps(), expiresAt: time.Now().Add(time.Hour)},
	}
	return s
}

func addCompletedScan(t *testing.T, s *Server, id string) {
	t.Helper()
	dir := s.scanDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "page-0001.png"), makeTestPNG(60, 40), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pages.pdf"), []byte("%PDF-1.4\n%%EOF\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s.scanJobs.mu.Lock()
	s.scanJobs.jobs[id] = &ScanJob{
		ID: id, Status: "completed", Progress: 100, Pages: []string{"page-0001.png"},
		Params:    ScanParams{Scanner: "escl:x", Source: "flatbed", Mode: "gray", Resolution: 300, Paper: "a4", Format: "png"},
		CreatedAt: nowUTC(), ExpiresAt: nowUTC().Add(time.Hour),
	}
	s.scanJobs.mu.Unlock()
}

func TestCopyEndpointCreatesPrintJob(t *testing.T) {
	s := regressionServer(t)
	id, _ := newID()
	addCompletedScan(t, s, id)
	rec := doAPI(t, s, http.MethodPost, "/api/v1/scans/"+id+"/copy", `{"printer":"MFC-7360","copies":1,"color":"monochrome","duplex":"none","paper":"iso_a4_210x297mm","orientation":"portrait"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Job Job `json:"job"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Job.Kind != "copy" || out.Job.CUPSJobID != "MFC-7360-99" || out.Job.Status != JobQueued {
		t.Fatalf("job=%+v", out.Job)
	}
}

func TestCopyEndpointRejectsIncompleteScan(t *testing.T) {
	s := regressionServer(t)
	id, _ := newID()
	s.scanJobs.mu.Lock()
	s.scanJobs.jobs[id] = &ScanJob{ID: id, Status: "scanning", ExpiresAt: nowUTC().Add(time.Hour)}
	s.scanJobs.mu.Unlock()
	rec := doAPI(t, s, http.MethodPost, "/api/v1/scans/"+id+"/copy", `{"printer":"MFC-7360","copies":1}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestScanCancelEndpoint(t *testing.T) {
	s := newTestServer(t)
	id, _ := newID()
	ctx, cancel := context.WithCancel(context.Background())
	s.scanJobs.mu.Lock()
	s.scanJobs.jobs[id] = &ScanJob{ID: id, Status: "scanning", cancel: cancel, ExpiresAt: nowUTC().Add(time.Hour)}
	s.scanJobs.mu.Unlock()
	rec := doAPI(t, s, http.MethodPost, "/api/v1/scans/"+id+"/cancel", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ctx.Err() == nil {
		t.Fatal("cancel func was not called")
	}
	s.scanJobs.mu.Lock()
	st := s.scanJobs.jobs[id].Status
	s.scanJobs.mu.Unlock()
	if st != "cancelled" {
		t.Fatalf("status=%s", st)
	}
}

func TestScanOCRManualTrigger(t *testing.T) {
	bin := t.TempDir()
	script := filepath.Join(bin, "tesseract")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'hello ocr'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	s := newTestServer(t)
	id, _ := newID()
	addCompletedScan(t, s, id)
	rec := doAPI(t, s, http.MethodPost, "/api/v1/scans/"+id+"/ocr", `{"lang":"eng"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "hello ocr") {
		t.Fatalf("ocr body=%s", rec.Body.String())
	}
}

func fakeIDCardKit(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "idcard_kit.py")
	body := `import sys, json
args = sys.argv[1:]
out = args[args.index("--output")+1] if "--output" in args else ""
if out: open(out, "wb").write(b"%PDF-1.4\n%%EOF\n")
if "--preview" in args: open(args[args.index("--preview")+1], "wb").write(b"\x89PNG\r\n\x1a\n")
print(json.dumps({"page_w_mm":210,"page_h_mm":297,"card_w_mm":85.6,"card_h_mm":54,"pages":1,"dpi":300}))
`
	if err := os.WriteFile(script, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CUPS_CONSOLE_IDCARD_SCRIPT", script)
}

func TestIDCardFrontBackScanAndPrint(t *testing.T) {
	m := &esclMock{pages: 2}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	t.Setenv("CUPS_CONSOLE_ESCL_TARGETS", srv.URL)
	fakeIDCardKit(t)
	s := regressionServer(t)

	rec := doAPI(t, s, http.MethodPost, "/api/v1/idcards", `{}`)
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("create session status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Session IDCardSession `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	id := created.Session.ID
	list := s.discoverScanners(context.Background())
	scanner := ""
	for _, sc := range list {
		if sc.Connection == "escl" {
			scanner = sc.ID
		}
	}
	if scanner == "" {
		t.Fatalf("no escl scanner: %+v", list)
	}
	body := `{"scanner":"` + scanner + `","resolution":300,"mode":"color"}`
	for _, side := range []string{"front", "back"} {
		rec = doAPI(t, s, http.MethodPost, "/api/v1/idcards/"+id+"/"+side+"/scan", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s scan status=%d body=%s", side, rec.Code, rec.Body.String())
		}
	}
	rec = doAPI(t, s, http.MethodGet, "/api/v1/idcards/"+id, "")
	var got struct {
		Session IDCardSession `json:"session"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Session.Front.Uploaded || !got.Session.Back.Uploaded {
		t.Fatalf("sides not uploaded: %+v", got.Session)
	}

	layout := `{"printer":"MFC-7360","color":"monochrome","layout":{"arrangement":"front-only","margin_mm":10}}`
	rec = doAPI(t, s, http.MethodPost, "/api/v1/idcards/"+id+"/print", layout)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("print status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "MFC-7360-99") {
		t.Fatalf("print body=%s", rec.Body.String())
	}
}

func TestSessionCookieLoginAndAccess(t *testing.T) {
	s := newTestServer(t)
	if _, err := os.Stat(filepath.Join(s.config.DataDir, "admin-password")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected seed file: %v", err)
	}
	t.Setenv("CUPS_CONSOLE_API_TOKEN", "test-token")
	t.Setenv("CUPS_CONSOLE_DATA_DIR", s.config.DataDir)
	if _, err := loadConfig(); err != nil {
		t.Fatal(err)
	}
	seed, err := os.ReadFile(filepath.Join(s.config.DataDir, "admin-password"))
	if err != nil || string(seed) != string([]byte{'a', 'd', 'm', 'i', 'n', 10}) {
		t.Fatalf("admin seed is incorrect: %q %v", seed, err)
	}
	s.config.AdminUser = "admin"
	s.config.AdminPassword = "admin"
	body := bytes.NewBufferString(`{"token":"wrong"}`)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/session", body)
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/session", strings.NewReader(`{"username":"admin","password":"admin"}`))
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin login status=%d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("admin cookies=%+v", cookies)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/session/password", strings.NewReader(`{"current_password":"admin","new_password":"a-long-test-password"}`))
	req.AddCookie(cookies[0])
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("password change status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got, err := os.ReadFile(filepath.Join(s.config.DataDir, "admin-password")); err != nil || strings.TrimSpace(string(got)) != "a-long-test-password" {
		t.Fatalf("password not persisted: %q %v", got, err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/session", strings.NewReader(`{"username":"admin","password":"a-long-test-password"}`))
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("new password login status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/session", strings.NewReader(`{"token":"secret"}`))
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", rec.Code, rec.Body.String())
	}
	cookies = rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("cookies=%+v", cookies)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	req.AddCookie(cookies[0])
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("session status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/devices", nil)
	req.AddCookie(cookies[0])
	s.routes().ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("cookie auth rejected")
	}
}
