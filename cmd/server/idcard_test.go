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

func TestIDCardRequiresAuthAndValidID(t *testing.T) {
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/idcards/0123456789abcdef0123456789abcdef/front/preview", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("preview without token status=%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/idcards/../../preview", nil)
	req.Header.Set("Authorization", "Bearer secret")
	s.routes().ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("path traversal must not succeed, got %d", rec.Code)
	}
	if validIDCardID("../etc") || validIDCardID("abc") || !validIDCardID("0123456789abcdef0123456789abcdef") {
		t.Fatal("id validation wrong")
	}
}

func TestIDCardLayoutNormalization(t *testing.T) {
	l, err := normalizeIDCardLayout(IDCardLayout{Paper: "iso_a4_210x297mm"})
	if err != nil {
		t.Fatal(err)
	}
	if l.Arrangement != "same-page-vertical" || l.CopiesPerPage != 1 || l.CardScale != "actual" || l.GapMM != 4 {
		t.Fatalf("defaults not applied: %+v", l)
	}
	bad := []IDCardLayout{
		{Arrangement: "diagonal"},
		{CopiesPerPage: 9},
		{CardScale: "150"},
		{CardScale: "custom", CardScalePercent: 20},
		{CardScale: "custom", CardScalePercent: 250},
		{CardScale: "actual", CardScalePercent: 120},
		{GapMM: 99},
		{MarginMM: 99},
		{OffsetXMM: 50},
		{Watermark: &Watermark{Text: "", Opacity: 0.2}},
	}
	for _, b := range bad {
		if _, err := normalizeIDCardLayout(b); err == nil {
			t.Fatalf("expected validation error for %+v", b)
		}
	}
	good, err := normalizeIDCardLayout(IDCardLayout{Arrangement: "same-page-horizontal", CopiesPerPage: 2, CardScale: "custom", CardScalePercent: 120, GapMM: 6, MarginMM: 10, Watermark: &Watermark{Text: "仅供身份验证使用", Angle: 45, Opacity: 0.2, FontSize: 40}})
	if err != nil {
		t.Fatal(err)
	}
	if good.CopiesPerPage != 2 || good.CardScalePercent != 120 {
		t.Fatalf("good layout wrong: %+v", good)
	}
}

func TestIDCardLayoutCapabilityChecks(t *testing.T) {
	caps := sampleCaps()
	if err := validateIDCardLayoutAgainstCaps(IDCardLayout{Paper: "iso_a4_210x297mm", MarginMM: 8}, caps); err != nil {
		t.Fatal(err)
	}
	if err := validateIDCardLayoutAgainstCaps(IDCardLayout{Paper: "Legal", MarginMM: 8}, caps); err == nil || !strings.Contains(err.Error(), "paper") {
		t.Fatalf("unsupported paper should fail: %v", err)
	}
	if err := validateIDCardLayoutAgainstCaps(IDCardLayout{Paper: "iso_a4_210x297mm", MarginMM: 0}, caps); err == nil {
		// margins=0 视为无边距，样例打印机不支持无边距
		t.Fatal("zero margin should require borderless capability")
	}
	if err := validateIDCardLayoutAgainstCaps(IDCardLayout{Paper: "iso_a4_210x297mm", MarginMM: 8}, PrinterCapabilities{}); err == nil {
		t.Fatal("unknown paper capability must reject explicit paper")
	}
}

func TestIDCardPageResolution(t *testing.T) {
	caps := sampleCaps()
	w, h, err := resolveIDCardPage(caps, "iso_a4_210x297mm")
	if err != nil || w != 210 || h != 297 {
		t.Fatalf("resolve got %v x %v err=%v", w, h, err)
	}
	if _, _, err := resolveIDCardPage(caps, "Unknown"); err == nil {
		t.Fatal("unknown paper should fail")
	}
}

func TestIDCardRetryRejectedAfterTempCleanup(t *testing.T) {
	s := newTestServer(t)
	job := Job{ID: "0123456789abcdef0123456789abcdef", Kind: "idcard", Printer: "MFC-7360", Status: JobCancelled, Copies: 1, Color: "monochrome", Duplex: "none"}
	if err := s.jobs.Add(job); err != nil {
		t.Fatal(err)
	}
	loaded, _ := s.jobs.Get(job.ID)
	err := s.applyJobControl(context.Background(), &loaded, "retry")
	if err == nil || !strings.Contains(err.Error(), "重新上传") {
		t.Fatalf("idcard retry should fail with explicit message, got %v", err)
	}
}

func TestIDCardJobRecordHasNoImageData(t *testing.T) {
	job := Job{
		ID: "0123456789abcdef0123456789abcdef", Kind: "idcard", Filename: "证件打印", Printer: "MFC-7360",
		Status: JobCompleted, Copies: 1, Color: "monochrome", Duplex: "none",
		Paper: "iso_a4_210x297mm", Orientation: "portrait",
		IDCardLayout: &IDCardLayout{Arrangement: "same-page-vertical", CopiesPerPage: 1, CardScale: "actual"},
	}
	data, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "file_id") && strings.Contains(text, `"file_id":"`) {
		t.Fatalf("idcard job must not reference uploaded files: %s", text)
	}
	for _, forbidden := range []string{"base64", ".png", "front_path", "back_path"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("idcard job leaked image data (%s): %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "same-page-vertical") {
		t.Fatalf("layout params missing: %s", text)
	}
}

func TestIDCardScratchCleanupAndPurge(t *testing.T) {
	s := newTestServer(t)
	if err := os.MkdirAll(s.idcardRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	id, _ := newID()
	dir := s.idcardDir(id)
	_ = os.MkdirAll(dir, 0700)
	_ = os.WriteFile(filepath.Join(dir, "front.png"), []byte("img"), 0600)
	sess := IDCardSession{ID: id, CreatedAt: nowUTC(), ExpiresAt: nowUTC().Add(-time.Minute)}
	_ = s.saveIDCard(sess)
	s.cleanupIDCards(nowUTC())
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("expired idcard dir not removed: %v", err)
	}
	id2, _ := newID()
	_ = s.saveIDCard(IDCardSession{ID: id2, ExpiresAt: nowUTC().Add(time.Hour)})
	s.purgeIDCards()
	if _, err := os.Stat(s.idcardRoot()); err != nil {
		t.Fatalf("purge should recreate empty root: %v", err)
	}
	entries, _ := os.ReadDir(s.idcardRoot())
	if len(entries) != 0 {
		t.Fatalf("purge left %d entries", len(entries))
	}
}

func TestIDCardBuildLayoutOptionsJSON(t *testing.T) {
	s := newTestServer(t)
	sess := IDCardSession{ID: "0123456789abcdef0123456789abcdef"}
	raw, err := s.layoutOptionsJSON(sess, IDCardLayout{Arrangement: "separate", CopiesPerPage: 2, CardScale: "custom", CardScalePercent: 110, GapMM: 5, MarginMM: 9, Border: true, Labels: true}, 210, 297)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	if m["arrangement"] != "separate" || m["card_scale_percent"] != float64(110) || m["dpi"] != float64(layoutDPI) {
		t.Fatalf("options json wrong: %v", m)
	}
	if !strings.HasSuffix(m["front_path"].(string), "front.png") {
		t.Fatalf("front path wrong: %v", m["front_path"])
	}
}
