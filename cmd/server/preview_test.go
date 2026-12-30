package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPreviewRequiresAuth(t *testing.T) {
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/files/0123456789abcdef0123456789abcdef/preview/info", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("preview without token status=%d", rec.Code)
	}
}

func TestPreviewPathValidation(t *testing.T) {
	for _, path := range []string{
		"/api/v1/files/bad/preview",
		"/api/v1/files/0123456789abcdef0123456789abcdef/other",
		"/api/v1/files/../preview",
	} {
		if _, _, ok := fileFromPreviewPath(path); ok {
			t.Fatalf("path should be rejected: %s", path)
		}
	}
	if id, rest, ok := fileFromPreviewPath("/api/v1/files/0123456789abcdef0123456789abcdef/preview/info"); !ok || id == "" || rest != "info" {
		t.Fatalf("unexpected parse: %s %s %v", id, rest, ok)
	}
}

func TestPreviewPDFInfoAndThumbnail(t *testing.T) {
	for _, bin := range []string{"pdfinfo", "pdftoppm"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed in test environment", bin)
		}
	}
	s := newTestServer(t)
	dir := filepath.Join(s.config.DataDir, "uploads")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// 最小两页 PDF（无压缩文本对象，足以让 poppler 解析）
	pdf := buildTestPDF(2)
	id := "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(dir, id+".pdf"), pdf, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.files.Add(StoredFile{ID: id, Filename: "test.pdf", Path: filepath.Join(dir, id+".pdf"), ContentType: "application/pdf", ExpiresAt: nowUTC().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/"+id+"/preview/info", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("info status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"pages":2`) || !strings.Contains(rec.Body.String(), "page_width_mm") {
		t.Fatalf("info body=%s", rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/files/"+id+"/preview?page=2", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/png") {
		t.Fatalf("page render status=%d type=%s body=%.80s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	// 临时目录应在请求结束后清空
	entries, _ := os.ReadDir(filepath.Join(s.config.DataDir, "tmp"))
	if len(entries) != 0 {
		t.Fatalf("preview temp dirs left behind: %d", len(entries))
	}
}

func buildTestPDF(pages int) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, pages+2)
	addObj := func(body string) {
		offsets = append(offsets, b.Len())
		b.WriteString(body)
	}
	kids := ""
	for i := 1; i <= pages; i++ {
		kids += sprintf("%d 0 R ", 3+i)
	}
	addObj("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	addObj(sprintf("2 0 obj\n<< /Type /Pages /Kids [%s] /Count %d >>\nendobj\n", strings.TrimSpace(kids), pages))
	contentObjNum := 3 + pages
	addObj(sprintf("3 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n"))
	for i := 1; i <= pages; i++ {
		addObj(sprintf("%d 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>\nendobj\n", 3+i, contentObjNum+i))
	}
	for i := 1; i <= pages; i++ {
		stream := sprintf("BT /F1 24 Tf 72 760 Td (Page %d) Tj ET", i)
		addObj(sprintf("%d 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", contentObjNum+i, len(stream), stream))
	}
	xref := b.Len()
	total := len(offsets) + 1
	b.WriteString(sprintf("xref\n0 %d\n0000000000 65535 f \n", total))
	for _, off := range offsets {
		b.WriteString(sprintf("%010d 00000 n \n", off))
	}
	b.WriteString(sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", total, xref))
	return []byte(b.String())
}

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }
