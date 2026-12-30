package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type capabilityRunner struct {
	mu     sync.Mutex
	calls  map[string]int
	output []byte
	err    error
}

func (r *capabilityRunner) Run(_ context.Context, name string, _ ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[name]++
	return r.output, r.err
}
func (r *capabilityRunner) count(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[name]
}

func capabilityIPPResponse() []byte {
	return makeIPPResponse(0, []ippAttribute{
		{name: "printer-name", tag: ippTagName, value: "Office"},
		{name: "printer-state", tag: ippTagEnum, value: uint32(3)},
		{name: "printer-state-reasons", tag: ippTagKeyword, value: "none"},
		{name: "printer-state-reasons", tag: ippTagKeyword, value: "paused"},
		{name: "printer-is-accepting-jobs", tag: ippTagBoolean, value: true},
		{name: "queued-job-count", tag: ippTagInteger, value: 2},
		{name: "color-supported", tag: ippTagBoolean, value: false},
		{name: "sides-supported", tag: ippTagKeyword, value: "one-sided"},
		{name: "sides-supported", tag: ippTagKeyword, value: "two-sided-long-edge"},
		{name: "media-supported", tag: ippTagKeyword, value: "iso_a4_210x297mm"},
		{name: "media-supported", tag: ippTagKeyword, value: "na_letter_8.5x11in"},
		{name: "media-default", tag: ippTagKeyword, value: "iso_a4_210x297mm"},
		{name: "printer-resolution-supported", tag: ippTagResolution, value: ippResolution{X: 600, Y: 600, Unit: "dpi"}},
		{name: "copies-supported", tag: ippTagRange, value: ippRange{Min: 1, Max: 10}},
		{name: "document-format-supported", tag: ippTagMime, value: "application/pdf"},
	})
}

func TestPrinterAttributesIPPParsingAndSource(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/ipp")
		_, _ = w.Write(capabilityIPPResponse())
	}))
	defer server.Close()
	client := &CUPSClient{ippEndpoint: server.URL + "/jobs", httpClient: server.Client()}
	got, err := client.GetPrinterCapabilities(context.Background(), Printer{Name: "Office", DisplayName: "Office", DeviceURI: "usb://Brother/MFC?serial=SECRET"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "ipp" || got.ColorSupported == nil || *got.ColorSupported || got.MaxCopies != 10 {
		t.Fatalf("capabilities=%#v", got)
	}
	if len(got.StateReasons) != 2 || len(got.PaperSizes) != 2 || len(got.Resolutions) != 1 {
		t.Fatalf("multi values lost: %#v", got)
	}
	if strings.Contains(got.DeviceURI, "SECRET") {
		t.Fatal("device URI leaked serial")
	}
}

func TestIPPTypesCollectionAndInvalidResponses(t *testing.T) {
	attrs, err := parseIPPAttributes(makeIPPResponse(0, []ippAttribute{{name: "x", tag: ippTagBoolean, value: true}, {name: "x", tag: ippTagBoolean, value: false}, {name: "r", tag: ippTagResolution, value: ippResolution{X: 300, Y: 600, Unit: "dpi"}}, {name: "range", tag: ippTagRange, value: ippRange{Min: 1, Max: 9}}, {name: "collection", tag: ippTagCollection, value: []byte("member")}, {name: "", tag: ippTagEndCollection, value: []byte{}}}))
	if err != nil || len(attrs["x"]) != 2 {
		t.Fatalf("attrs=%#v err=%v", attrs, err)
	}
	if _, ok := attrs["r"][0].(ippResolution); !ok {
		t.Fatalf("resolution=%T", attrs["r"][0])
	}
	if _, ok := attrs["range"][0].(ippRange); !ok {
		t.Fatalf("range=%T", attrs["range"][0])
	}
	if _, ok := attrs["collection"][0].([]byte); !ok {
		t.Fatalf("collection=%T", attrs["collection"][0])
	}
	for _, data := range [][]byte{[]byte{0x21, 0, 4, 1}, makeIPPResponse(0, nil)[:len(makeIPPResponse(0, nil))-1], bytesRepeat(0xaa, 1<<20+1)} {
		if _, err := parseIPPAttributes(data); err == nil {
			t.Fatalf("invalid response accepted: %d bytes", len(data))
		}
	}
}
func bytesRepeat(v byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = v
	}
	return b
}

type ippMimeValue string

const ippTagMime byte = 0x49

func TestCapabilitiesFallbackAndUnknownSource(t *testing.T) {
	fallback := &capabilityRunner{calls: map[string]int{}, output: []byte("ColorModel/Color Model: Gray\nDuplex/DuplexNoTumble *False\nPageSize/Page Size: A4* Letter\n")}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "bad", 500) }))
	defer server.Close()
	c := &CUPSClient{ippEndpoint: server.URL + "/jobs", httpClient: server.Client(), runner: fallback, available: func() bool { return true }}
	got, err := c.GetPrinterCapabilities(context.Background(), Printer{Name: "Office"})
	if err != nil || got.Source != "cups-cli-fallback" || got.FallbackReason == "" {
		t.Fatalf("fallback=%#v err=%v", got, err)
	}
	fallback.err = errors.New("lpoptions failed")
	got, err = c.GetPrinterCapabilities(context.Background(), Printer{Name: "Office"})
	if err == nil || got.Source != "unknown" {
		t.Fatalf("unknown=%#v err=%v", got, err)
	}
}

func TestCapabilitiesRouteAuthNotFoundAndInvalidName(t *testing.T) {
	runner := &capabilityRunner{calls: map[string]int{}, output: []byte("printer Office is idle. enabled\n")}
	s, _, _ := testServerWithRunner(t, runner, true)
	s.cups.ippEndpoint = "http://127.0.0.1:1/jobs"
	for _, tc := range []struct {
		path   string
		status int
		token  bool
	}{{"/api/v1/printers/Office/capabilities", http.StatusUnauthorized, false}, {"/api/v1/printers/Missing/capabilities", http.StatusNotFound, true}, {"/api/v1/printers/../capabilities", http.StatusBadRequest, true}, {"/api/v1/printers/a%2Fb/capabilities", http.StatusBadRequest, true}} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.token {
			r.Header.Set("Authorization", "Bearer secret")
		}
		w := httptest.NewRecorder()
		if strings.Contains(tc.path, "..") || strings.Contains(tc.path, "%2F") {
			s.printerCapabilities(w, r)
		} else {
			s.routes().ServeHTTP(w, r)
		}
		if w.Code != tc.status {
			t.Fatalf("%s got %d want %d body=%s", tc.path, w.Code, tc.status, w.Body.String())
		}
	}
}

func TestCapabilitiesCacheRefreshExpiryAndConcurrent(t *testing.T) {
	var ippCalls atomic.Int32
	ipp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ippCalls.Add(1)
		w.Header().Set("Content-Type", "application/ipp")
		_, _ = w.Write(capabilityIPPResponse())
	}))
	defer ipp.Close()
	runner := &capabilityRunner{calls: map[string]int{}, output: []byte("printer Office is idle. enabled\n")}
	s, _, _ := testServerWithRunner(t, runner, true)
	s.cups.ippEndpoint = ipp.URL + "/jobs"
	s.cups.httpClient = ipp.Client()
	p := Printer{Name: "Office"}
	if _, err := s.cachedCapabilities(context.Background(), p, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.cachedCapabilities(context.Background(), p, false); err != nil {
		t.Fatal(err)
	}
	if ippCalls.Load() != 1 {
		t.Fatalf("cache calls=%d", ippCalls.Load())
	}
	if _, err := s.cachedCapabilities(context.Background(), p, true); err != nil {
		t.Fatal(err)
	}
	if ippCalls.Load() != 2 {
		t.Fatalf("refresh calls=%d", ippCalls.Load())
	}
	s.capabilities["Office"] = capabilityCacheEntry{value: PrinterCapabilities{Name: "Office"}, expiresAt: time.Now().Add(-time.Second)}
	if _, err := s.cachedCapabilities(context.Background(), p, false); err != nil {
		t.Fatal(err)
	}
	if ippCalls.Load() != 3 {
		t.Fatalf("expiry calls=%d", ippCalls.Load())
	}
	s.capMu.Lock()
	delete(s.capabilities, "Office")
	s.capMu.Unlock()
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = s.cachedCapabilities(context.Background(), p, false) }()
	}
	wg.Wait()
	if ippCalls.Load() != 4 {
		t.Fatalf("concurrent calls=%d", ippCalls.Load())
	}
}

func TestValidateAgainstCapabilities(t *testing.T) {
	noColor := false
	duplex := true
	cap := PrinterCapabilities{ColorSupported: &noColor, DuplexSupported: &duplex, DuplexModes: []string{"two-sided-long-edge"}, MaxCopies: 2}
	cases := []PrintRequest{{Color: "color"}, {Duplex: "short-edge"}, {Copies: 3}}
	for _, req := range cases {
		if err := validateAgainstCapabilities(req, cap); err == nil {
			t.Fatalf("accepted %#v", req)
		}
	}
	unknown := PrinterCapabilities{}
	for _, req := range []PrintRequest{{Color: "color"}, {Duplex: "long-edge"}, {Copies: 2}} {
		if err := validateAgainstCapabilities(req, unknown); err == nil {
			t.Fatalf("unknown accepted %#v", req)
		}
	}
	if err := validateAgainstCapabilities(PrintRequest{Color: "monochrome", Duplex: "none", Copies: 1}, unknown); err != nil {
		t.Fatal(err)
	}
}
