//go:build !lite

package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMiniAccess(t *testing.T) {
	t.Setenv("CUPS_MINIPROGRAM", "1")
	s := newTestServer(t)
	s.config.AdminUser = "fixture"
	s.config.AdminPassword = "test-only-session"
	h := s.routes()
	call := func(method, path, auth, body string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, "https://test.invalid"+miniPrefix+path, strings.NewReader(body))
		r.Header.Set("Authorization", auth)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: expected %d, got %d", path, want, w.Code)
		}
		var result map[string]any
		if w.Code != 204 && json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("invalid JSON for %s", path)
		}
		return result
	}
	call("POST", "/auth/login", "", `{"password":"invalid"}`, 401)
	x := call("POST", "/auth/login", "", `{"username":"fixture","password":"test-only-session"}`, 200)
	token := x["access_token"].(string)
	auth := "Bearer " + token
	call("GET", "/devices", token, "", 401)
	call("GET", "/devices", auth, "", 200)
	call("GET", "/esp32/devices", auth, "", 404)
	call("GET", "/presets", auth, "", 200)
	call("GET", "/print-jobs", auth, "", 200)
	call("POST", "/idcards", auth, "", 201)
	var buf bytes.Buffer
	m := multipart.NewWriter(&buf)
	part, err := m.CreateFormFile("file", "sample.txt")
	if err != nil {
		t.Fatal(err)
	}
	part.Write([]byte("sample\n"))
	m.Close()
	r := httptest.NewRequest("POST", "https://test.invalid"+miniPrefix+"/files", &buf)
	r.Header.Set("Content-Type", m.FormDataContentType())
	r.Header.Set("Authorization", auth)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 201 {
		t.Fatalf("upload %d", w.Code)
	}
	call("POST", "/files", auth, strings.Repeat("a", 9<<20), 413)
	body, _ := json.Marshal(map[string]any{"refresh_token": x["refresh_token"]})
	next := call("POST", "/auth/refresh", "", string(body), 200)
	call("POST", "/auth/refresh", "", string(body), 401)
	call("GET", "/devices", auth, "", 401)
	auth = "Bearer " + next["access_token"].(string)
	call("POST", "/auth/logout", auth, "", 204)
	call("GET", "/devices", auth, "", 401)
}
func TestMiniLimits(t *testing.T) {
	t.Setenv("CUPS_MINIPROGRAM", "1")
	s := newTestServer(t)
	h := s.routes()
	for i := 0; i < 21; i++ {
		r := httptest.NewRequest(http.MethodPost, "https://test.invalid"+miniPrefix+"/auth/login", strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if i < 20 && w.Code != 401 || i == 20 && w.Code != 429 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
}
