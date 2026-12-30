package main

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func watermarkToolsAvailable(t *testing.T) {
	t.Helper()
	for _, bin := range []string{"python3", "pdftoppm", "pdfinfo"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed in this environment", bin)
		}
	}
	out, err := exec.Command("python3", "-c", "import PIL; print(PIL.__version__)").CombinedOutput()
	if err != nil {
		t.Skipf("Pillow not installed: %s", strings.TrimSpace(string(out)))
	}
}

func watermarkScriptForTest(t *testing.T) string {
	t.Helper()
	script, err := filepath.Abs("../../watermark.py")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("CUPS_CONSOLE_WATERMARK_SCRIPT") == "" {
		t.Setenv("CUPS_CONSOLE_WATERMARK_SCRIPT", script)
	}
	out, err := exec.Command("python3", "-c",
		"import os,sys; sys.exit(0 if any(os.path.exists(p) for p in ['/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc','/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc']) else 1)").CombinedOutput()
	if err != nil {
		t.Skipf("no CJK font installed: %s", strings.TrimSpace(string(out)))
	}
	return script
}

func TestPrepareWatermarkedMultipagePDF(t *testing.T) {
	watermarkToolsAvailable(t)
	watermarkScriptForTest(t)
	s := newTestServer(t)
	dir := filepath.Join(s.config.DataDir, "uploads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "doc.pdf")
	if err := os.WriteFile(src, buildTestPDF(2), 0600); err != nil {
		t.Fatal(err)
	}
	wm := &Watermark{Text: "内部资料", Position: "center", Angle: 45, Opacity: 0.2, FontSize: 40}
	out, cleanup, err := s.preparePrintFile(context.Background(), src, "doc.pdf", wm)
	if err != nil {
		t.Fatal(err)
	}
	if out == src {
		t.Fatal("watermark must produce a new file, never overwrite the upload")
	}
	pages, _, _, _, err := pdfInfo(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if pages != 2 {
		t.Fatalf("watermarked pages = %d, want 2 (no page duplication)", pages)
	}
	tmpDir := filepath.Dir(out)
	cleanup()
	if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
		t.Fatalf("temporary watermark dir not cleaned: %v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("original upload must remain: %v", err)
	}
}

func TestPrepareWatermarkedImage(t *testing.T) {
	watermarkToolsAvailable(t)
	watermarkScriptForTest(t)
	s := newTestServer(t)
	dir := filepath.Join(s.config.DataDir, "uploads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "photo.png")
	img := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for x := 0; x < 320; x++ {
		for y := 0; y < 240; y++ {
			img.Set(x, y, color.RGBA{200, 220, 240, 255})
		}
	}
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
	out, cleanup, err := s.preparePrintFile(context.Background(), src, "photo.png", &Watermark{Text: "样例", Opacity: 0.2, FontSize: 24})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	w, h := imageDimensions(out)
	if w != 320 || h != 240 {
		t.Fatalf("watermarked image size = %dx%d", w, h)
	}
}

func TestPrepareWatermarkFailureCleansTemp(t *testing.T) {
	s := newTestServer(t)
	dir := filepath.Join(s.config.DataDir, "uploads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "doc.pdf")
	if err := os.WriteFile(src, []byte("%PDF-1.4 broken"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CUPS_CONSOLE_WATERMARK_SCRIPT", "/nonexistent/watermark.py")
	_, _, err := s.preparePrintFile(context.Background(), src, "doc.pdf", &Watermark{Text: "x", Opacity: 0.2})
	if err == nil || !strings.Contains(err.Error(), "水印处理失败") {
		t.Fatalf("want watermark failure, got %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(s.config.DataDir, "tmp"))
	if len(entries) != 0 {
		t.Fatalf("temp dirs leaked after failure: %d", len(entries))
	}
}
