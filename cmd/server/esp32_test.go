package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRelayLifecycle(t *testing.T) {
	s := newTestServer(t)
	s.config.MaxUpload = relayLimit
	runner := &capabilityRunner{calls: map[string]int{}, output: []byte("printer Office is idle. enabled since today\n")}
	s.cups.runner = runner
	ipp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/ipp")
		_, _ = w.Write(capabilityIPPResponse())
	}))
	defer ipp.Close()
	s.cups.ippEndpoint = ipp.URL + "/jobs"
	s.cups.httpClient = ipp.Client()
	mux := s.routes()
	reqID := strings.Repeat("1", 32)
	call := func(method, path, token, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, relayAPI+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Request-ID", reqID)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d != %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	register := func() string {
		t.Helper()
		var x struct{ Token string }
		if err := json.Unmarshal(call("POST", "/devices", "secret", `{"name":"Test relay"}`, 201), &x); err != nil || len(x.Token) != 97 {
			t.Fatal("bad registration")
		}
		return x.Token
	}
	call("GET", "/devices", "", "", 401)
	token, other := register(), register()
	id := strings.Split(token, ".")[0]
	call("GET", "/devices", token, "", 401)
	call("GET", "/printers", token, "", 200)
	call("POST", "/heartbeat", token, `{"firmware_version":"test"}`, 200)
	checkOnline := func(want bool) {
		t.Helper()
		var x struct{ Devices []relayDevice }
		if json.Unmarshal(call("GET", "/devices", "secret", "", 200), &x) != nil {
			t.Fatal("invalid list")
		}
		for _, d := range x.Devices {
			if d.ID == id {
				if d.Online != want {
					t.Fatal("unexpected online state")
				}
				return
			}
		}
		t.Fatal("device missing")
	}
	checkOnline(true)
	s.esp.mu.Lock()
	v := s.esp.entries[id]
	v.Seen = nowUTC().Add(-2 * time.Minute)
	s.esp.entries[id] = v
	s.esp.mu.Unlock()
	checkOnline(false)
	call("POST", "/heartbeat", token, `{"firmware_version":"test"}`, 200)
	checkOnline(true)
	const path = "/jobs?printer=Office&format=pdf"
	call("POST", path, token, strings.Repeat("x", relayLimit+1), 413)
	r := httptest.NewRequest("POST", relayAPI+path, strings.NewReader("%PDF-1.4\n"))
	r.ContentLength = 100
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("X-Request-ID", reqID)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 400 || runner.count("lp") != 0 {
		t.Fatal("truncated upload submitted")
	}
	runner.output = []byte("printer Office is idle. enabled since today\nrequest id is Office-42 (1 file(s))\n")
	var x struct{ Job Job }
	if json.Unmarshal(call("POST", path, token, "%PDF-1.4\n"+strings.Repeat("x", relayLimit-9), 201), &x) != nil || x.Job.Status != JobQueued {
		t.Fatal("job not queued")
	}
	call("GET", "/jobs/"+x.Job.ID, other, "", 404)
	call("GET", "/jobs/"+x.Job.ID, token, "", 200)
	call("POST", path, token, "%PDF-1.4\n", 200)
	if runner.count("lp") != 1 {
		t.Fatal("duplicate submit")
	}
	call("DELETE", "/devices?id="+id, "secret", "", 204)
	call("GET", "/printers", token, "", 401)
}
