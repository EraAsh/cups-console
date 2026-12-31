package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const esclCapsXML = `<?xml version="1.0"?>
<ScanCapabilities xmlns="http://schemas.hp.com/imaging/escl/2011/05/03">
 <ScannerCapabilities>
  <MakeAndModel>Mock eSCL Scanner</MakeAndModel>
  <Platen><InputSource>Platen</InputSource><ColorMode>RGB24</ColorMode><XResolution>300</XResolution><MaxWidth>2550</MaxWidth><MaxHeight>3508</MaxHeight></Platen>
  <Adf><InputSource>Feeder</InputSource><Duplex>true</Duplex><ColorMode>Grayscale8</ColorMode><XResolution>200</XResolution><MaxWidth>2550</MaxWidth><MaxHeight>4200</MaxHeight></Adf>
  <ColorMode>RGB24</ColorMode><XResolution>300</XResolution><XResolution>200</XResolution>
 </ScannerCapabilities>
</ScanCapabilities>`

type esclMock struct {
	pages       int
	failCreate  bool
	cancelAfter bool
	served      int
}

func (m *esclMock) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/eSCL/ScannerCapabilities", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(esclCapsXML))
	})
	mux.HandleFunc("/eSCL/ScanJobs", func(w http.ResponseWriter, r *http.Request) {
		if m.failCreate {
			http.Error(w, "scanner busy", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Location", "/eSCL/ScanJobs/1")
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/eSCL/ScanJobs/1/NextDocument", func(w http.ResponseWriter, r *http.Request) {
		if m.served >= m.pages {
			http.NotFound(w, r)
			return
		}
		m.served++
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(makeTestPNG(40, 30))
	})
	return mux
}

func makeTestPNG(w, h int) []byte {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			im.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, im)
	return buf.Bytes()
}

func TestESCLCapabilitiesParsing(t *testing.T) {
	caps := parseESCLCapabilities(esclCapsXML)
	if caps.Unknown {
		t.Fatal("capabilities should not be unknown")
	}
	if caps.Flatbed == nil || !*caps.Flatbed || caps.ADF == nil || !*caps.ADF {
		t.Fatalf("flatbed/adf not parsed: %+v", caps)
	}
	if caps.Duplex == nil || !*caps.Duplex {
		t.Fatalf("duplex not parsed: %+v", caps)
	}
	if len(caps.Resolutions) != 2 || caps.MaxWidthMM < 200 {
		t.Fatalf("resolutions/max size wrong: %+v", caps)
	}
	empty := parseESCLCapabilities("<ScanCapabilities></ScanCapabilities>")
	if !empty.Unknown {
		t.Fatalf("empty capabilities must stay unknown: %+v", empty)
	}
}

func TestDiscoverESCLScanner(t *testing.T) {
	m := &esclMock{pages: 1}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	t.Setenv("CUPS_CONSOLE_ESCL_TARGETS", srv.URL)
	s := newTestServer(t)
	list := s.discoverScanners(context.Background())
	found := false
	for _, info := range list {
		if info.Connection == "escl" && info.Online {
			found = true
			if info.Model != "Mock eSCL Scanner" || info.Capabilities.Source != "escl" {
				t.Fatalf("unexpected scanner: %+v", info)
			}
		}
	}
	if !found {
		t.Fatalf("escl scanner not discovered: %+v", list)
	}
}

func TestValidateScanParams(t *testing.T) {
	good := ScanParams{Scanner: "escl:x"}
	if err := validateScanParams(&good); err != nil {
		t.Fatal(err)
	}
	if good.Source != "flatbed" || good.Mode != "color" || good.Resolution != 300 || good.Format != "pdf" {
		t.Fatalf("defaults wrong: %+v", good)
	}
	bad := []ScanParams{
		{Source: "roller"},
		{Source: "flatbed", Mode: "sepia"},
		{Source: "flatbed", Resolution: 20},
		{Source: "flatbed", Paper: "letter"},
		{Source: "flatbed", Paper: "custom"},
		{Source: "flatbed", Format: "gif"},
		{Source: "flatbed", Duplex: true},
		{Source: "flatbed", Paper: "custom", Region: &ScanRegion{WidthMM: 2, HeightMM: 2}},
	}
	for i, p := range bad {
		pp := p
		if err := validateScanParams(&pp); err == nil {
			t.Fatalf("case %d should fail: %+v", i, p)
		}
	}
}

func TestScanSinglePageESCLCompletes(t *testing.T) {
	m := &esclMock{pages: 1}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	t.Setenv("CUPS_CONSOLE_ESCL_TARGETS", srv.URL)
	s := newTestServer(t)
	list := s.discoverScanners(context.Background())
	if len(list) == 0 {
		t.Fatal("no scanner")
	}
	p := ScanParams{Scanner: list[0].ID, Source: "flatbed", Mode: "color", Resolution: 200, Paper: "a4", Format: "png"}
	if err := validateScanParams(&p); err != nil {
		t.Fatal(err)
	}
	job, err := s.startScanJob(context.Background(), p, list[0])
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		s.scanJobs.mu.Lock()
		cur := *s.scanJobs.jobs[job.ID]
		s.scanJobs.mu.Unlock()
		if cur.Status == "completed" || cur.Status == "failed" {
			if cur.Status != "completed" {
				t.Fatalf("scan failed: %s", cur.Error)
			}
			if len(cur.Pages) != 1 {
				t.Fatalf("pages = %v", cur.Pages)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("scan did not finish in time")
}

func TestScanADFMultipageAndOfflineFailure(t *testing.T) {
	m := &esclMock{pages: 3}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	t.Setenv("CUPS_CONSOLE_ESCL_TARGETS", srv.URL)
	s := newTestServer(t)
	list := s.discoverScanners(context.Background())
	p := ScanParams{Scanner: list[0].ID, Source: "adf", Mode: "gray", Resolution: 200, Paper: "a4", Format: "png"}
	if err := validateScanParams(&p); err != nil {
		t.Fatal(err)
	}
	job, _ := s.startScanJob(context.Background(), p, list[0])
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		s.scanJobs.mu.Lock()
		cur := *s.scanJobs.jobs[job.ID]
		s.scanJobs.mu.Unlock()
		if cur.Status == "completed" {
			if len(cur.Pages) != 3 {
				t.Fatalf("ADF pages = %d want 3", len(cur.Pages))
			}
			break
		}
		if cur.Status == "failed" {
			t.Fatalf("ADF failed: %s", cur.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// 离线：关闭 mock 后找不到在线设备
	srv.Close()
	if _, err := s.findScanner(context.Background(), p.Scanner); err == nil {
		t.Fatal("offline scanner should not resolve")
	}
}

func TestScanJobCancelledAndErrorDistinguished(t *testing.T) {
	m := &esclMock{failCreate: true}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	t.Setenv("CUPS_CONSOLE_ESCL_TARGETS", srv.URL)
	s := newTestServer(t)
	list := s.discoverScanners(context.Background())
	p := ScanParams{Scanner: list[0].ID, Source: "flatbed", Mode: "color", Resolution: 200, Paper: "a4", Format: "png"}
	_ = validateScanParams(&p)
	job, _ := s.startScanJob(context.Background(), p, list[0])
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.scanJobs.mu.Lock()
		cur := *s.scanJobs.jobs[job.ID]
		s.scanJobs.mu.Unlock()
		if cur.Status == "failed" {
			if !strings.Contains(cur.Error, "eSCL") {
				t.Fatalf("expected escl error, got %s", cur.Error)
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("expected scan failure")
}

func TestScanRequiresAuthAndRejectsTraversal(t *testing.T) {
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/scanners", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("scanners without token status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/scans/../../../etc/passwd", nil)
	req.Header.Set("Authorization", "Bearer secret")
	s.routes().ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("traversal should fail, got %d", rec.Code)
	}
}

func TestScanCleanupKeepsLiveJob(t *testing.T) {
	s := newTestServer(t)
	id, _ := newID()
	if err := os.MkdirAll(s.scanDir(id), 0700); err != nil {
		t.Fatal(err)
	}
	s.scanJobs.jobs[id] = &ScanJob{ID: id, ExpiresAt: nowUTC().Add(time.Hour)}
	done := make(chan struct{})
	go func() { s.cleanupScans(nowUTC()); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleanup deadlocked with unexpired scan")
	}
	if _, err := os.Stat(s.scanDir(id)); err != nil || s.scanJobs.jobs[id] == nil {
		t.Fatal("live scan removed")
	}
}

func TestScanCleanupExpired(t *testing.T) {
	s := newTestServer(t)
	if err := os.MkdirAll(s.scanRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	id, _ := newID()
	dir := s.scanDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/page-0001.png", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	s.scanJobs.mu.Lock()
	s.scanJobs.jobs[id] = &ScanJob{ID: id, ExpiresAt: nowUTC().Add(-time.Minute)}
	s.scanJobs.mu.Unlock()
	s.cleanupScans(nowUTC())
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("expired scan dir not removed: %v", err)
	}
	s.purgeScans()
	if entries, _ := os.ReadDir(s.scanRoot()); len(entries) != 0 {
		t.Fatalf("purge left %d entries", len(entries))
	}
}

func TestIDCardScanIntakeViaESCL(t *testing.T) {
	m := &esclMock{pages: 1}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	t.Setenv("CUPS_CONSOLE_ESCL_TARGETS", srv.URL)
	s := newTestServer(t)
	list := s.discoverScanners(context.Background())
	id, _ := newID()
	sess := IDCardSession{ID: id, CreatedAt: nowUTC(), ExpiresAt: nowUTC().Add(time.Hour)}
	if err := s.saveIDCard(sess); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"scanner": list[0].ID, "resolution": 300, "mode": "color"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/idcards/"+id+"/front/scan", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("idcard scan status=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(s.idcardDir(id) + "/front.orig.png"); err != nil {
		t.Fatalf("scanned original missing: %v", err)
	}
	_ = os.RemoveAll(s.idcardDir(id))
}
