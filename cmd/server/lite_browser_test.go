//go:build lite

package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLitePageAndHeaders(t *testing.T) {
	s := newTestServer(t)
	h, _ := os.CreateTemp(t.TempDir(), "*")
	h.Close()
	d := filepath.Dir(h.Name())
	os.WriteFile(filepath.Join(d, "scanimage"), []byte("#!/bin/sh\nprintf 'one|Demo Scanner\\n'\n"), 0700)
	t.Setenv("PATH", d)
	s.config.DataDir = t.TempDir()
	for _, c := range []struct {
		path   string
		status int
	}{{"/", 200}, {"/api/v1/profile", 200}, {"/api/v1/scanners", 200}, {"/api/v1/print-jobs", 200}, {"/api/v1/presets", 200}, {"/api/v1/files", 501}, {"/api/v1/office/x", 501}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", c.path, nil)
		r.Header.Set("X-API-Token", s.config.APIToken)
		s.routes().ServeHTTP(w, r)
		if w.Code != c.status {
			t.Fatalf("%s %d", c.path, w.Code)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("headers")
		}
	}
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	body := w.Body.String()
	for _, want := range []string{"不支持办公文档", "需安装 SANE", "身份证排版", "system print"} {
		if want == "system print" {
			want = "window.print"
		}
		if !strings.Contains(body, want) {
			t.Fatal(want)
		}
	}
	w = httptest.NewRecorder()
	s.routes().ServeHTTP(w, httptest.NewRequest("DELETE", "/api/v1/session", nil))
	if w.Code != 401 {
		t.Fatal("logout unauth")
	}
}
