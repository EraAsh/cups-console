//go:build lite

package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestLiteProfile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CUPS_CONSOLE_DATA_DIR", dir)
	t.Setenv("CUPS_CONSOLE_API_TOKEN", "")
	t.Setenv("CUPS_CONSOLE_ADDR", "127.0.0.1:18767")
	t.Setenv("PATH", dir)
	c, e := loadConfig()
	if e != nil || c.MaxUpload != 8<<20 || c.AdminPassword != "" {
		t.Fatal("lite config")
	}
	s := newTestServer(t)
	s.config = c
	for path, status := range map[string]int{"profile": 200, "scanners": 501, "invoices/prepare": 501, "photos/prepare": 501, "idcards": 501, "scans": 501} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/"+path, nil)
		req.Header.Set("X-API-Token", c.APIToken)
		s.routes().ServeHTTP(w, req)
		if w.Code != status {
			t.Fatal(path, w.Code)
		}
		if path == "profile" {
			var p map[string]any
			json.Unmarshal(w.Body.Bytes(), &p)
			if p["scan"] != false || p["office"] != false || p["id_layout"] != true {
				t.Fatal(p)
			}
		}
	}
	if e = os.WriteFile(dir+"/scanimage", []byte("#!/bin/sh\nexit 0"), 0700); e != nil {
		t.Fatal(e)
	}
	if !liteSANE() {
		t.Fatal("no scan")
	}
	c2, e := loadConfig()
	if e != nil || c2.APIToken != c.APIToken {
		t.Fatal("lost token")
	}
	t.Setenv("CUPS_CONSOLE_API_TOKEN", strings.Repeat("t", 24))
	c3, e := loadConfig()
	if e != nil || c3.APIToken == c.APIToken {
		t.Fatal("override")
	}
	t.Setenv("CUPS_CONSOLE_ADDR", "0.0.0.0:77777")
	if _, e := loadConfig(); e == nil {
		t.Fatal("port")
	}
}
