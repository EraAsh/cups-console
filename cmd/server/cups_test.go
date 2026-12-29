package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestParseLPStatOutputSupportsIdlePrintingDisabledAndDeviceURI(t *testing.T) {
	output := "printer Office is idle. enabled since Tue 29 Dec 2026\n" + "printer Photo is printing Photo-12. enabled since Tue 29 Dec 2026\n" + "printer Old disabled since Tue 29 Dec 2026 - reason\n" + "device for Office: ipp://192.168.1.20/ipp/print\n" + "device for Photo: usb://Brother/HL-7360\n"
	want := []Printer{{Name: "Office", DisplayName: "Office", DeviceURI: "ipp://192.168.1.20/ipp/print", State: "idle"}, {Name: "Photo", DisplayName: "Photo", DeviceURI: "usb://Brother/HL-7360", State: "printing"}, {Name: "Old", DisplayName: "Old", State: "disabled"}}
	if got := parseLPStatOutput(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestParseLPStatOutputSupportsNoPrinters(t *testing.T) {
	if printers := parseLPStatOutput("system default destination: Office\n"); len(printers) != 0 {
		t.Fatalf("got %d printers", len(printers))
	}
}

func TestCUPSClientUsesMockCommands(t *testing.T) {
	client := &CUPSClient{available: func() bool { return true }, queryWait: time.Second, printWait: time.Second, runner: fakeCommandRunner{outputs: map[string]string{"lpstat": "printer Office is idle. enabled\ndevice for Office: ipp://printer.local/ipp\n", "lp": "request id is Office-77 (1 file(s))\n"}}}
	printers, err := client.ListPrinters(context.Background())
	if err != nil || len(printers) != 1 || printers[0].Name != "Office" {
		t.Fatalf("ListPrinters() = %#v, %v", printers, err)
	}
	jobID, err := client.Print(context.Background(), "/tmp/document.pdf", PrintRequest{Printer: "Office", Copies: 2})
	if err != nil || jobID != "Office-77" {
		t.Fatalf("Print() = %q, %v", jobID, err)
	}
}

func TestCUPSClientReturnsCommandFailure(t *testing.T) {
	client := &CUPSClient{available: func() bool { return true }, runner: fakeCommandRunner{err: errors.New("printer offline")}}
	if _, err := client.ListPrinters(context.Background()); err == nil {
		t.Fatal("ListPrinters error = nil")
	}
	if _, err := client.Print(context.Background(), "/tmp/document.pdf", PrintRequest{Printer: "Office"}); err == nil {
		t.Fatal("Print error = nil")
	}
}

func TestFindCUPSJobDistinguishesTerminalStates(t *testing.T) {
	for _, test := range []struct {
		name, line, want string
	}{
		{"completed", "Office-77 user 1 completed", JobCompleted},
		{"cancelled", "Office-77 user 1 cancelled", JobCancelled},
		{"aborted", "Office-77 user 1 aborted", JobFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := findCUPSJob(test.line, "Office-77", "Office")
			if got.Status != test.want {
				t.Fatalf("status=%q want=%q", got.Status, test.want)
			}
		})
	}
}

type fakeCommandRunner struct {
	outputs map[string]string
	err     error
}

func (f fakeCommandRunner) Run(_ context.Context, name string, _ ...string) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	return []byte(f.outputs[name]), nil
}

func TestIPPJobStateMapping(t *testing.T) {
	for _, test := range []struct {
		state   uint16
		reasons []string
		want    string
	}{
		{3, nil, JobQueued},
		{4, nil, JobPaused},
		{5, nil, JobPrinting},
		{6, []string{"job-stopped"}, JobPaused},
		{6, []string{"job-aborted"}, JobFailed},
		{7, nil, JobCancelled},
		{8, nil, JobFailed},
		{9, nil, JobCompleted},
	} {
		if got := mapIPPJobState(test.state, test.reasons); got != test.want {
			t.Fatalf("state=%d reasons=%v got=%q want=%q", test.state, test.reasons, got, test.want)
		}
	}
}

func TestIPPGetJobAttributesMock(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/ipp" {
			t.Fatalf("unexpected request: %s %s %s", r.Method, r.URL, r.Header.Get("Content-Type"))
		}
		w.Header().Set("Content-Type", "application/ipp")
		_, _ = w.Write(makeIPPResponse(9, []ippAttribute{
			{name: "job-state", tag: ippTagEnum, value: uint32(7)},
			{name: "job-state-reasons", tag: ippTagKeyword, value: "job-canceled-by-user"},
			{name: "job-name", tag: ippTagName, value: "demo.pdf"},
		}))
	}))
	defer server.Close()
	client := &IPPClient{endpoint: server.URL, httpClient: server.Client()}
	job, err := client.GetJobAttributes(context.Background(), "ipp://localhost/jobs/42", 42)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != JobCancelled || job.Name != "demo.pdf" {
		t.Fatalf("job=%#v", job)
	}
}

func TestIPPInvalidResponseAndTimeout(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("bad")) }))
	defer bad.Close()
	if _, err := (&IPPClient{endpoint: bad.URL, httpClient: bad.Client()}).GetJobAttributes(context.Background(), "ipp://localhost/jobs/1", 1); err == nil {
		t.Fatal("invalid IPP response accepted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(50 * time.Millisecond) }))
	defer slow.Close()
	if _, err := (&IPPClient{endpoint: slow.URL, httpClient: slow.Client()}).GetJobAttributes(ctx, "ipp://localhost/jobs/1", 1); err == nil {
		t.Fatal("IPP timeout not returned")
	}
}

func TestParseIPPAttributeGroupsWithRepeatedNames(t *testing.T) {
	attrs, err := parseIPPAttributes(makeIPPResponse(0, []ippAttribute{
		{name: "job-state", tag: ippTagEnum, value: uint32(9)},
		{name: "job-name", tag: ippTagName, value: "x"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := attrs["job-name"][0]; got != "x" {
		t.Fatalf("job-name=%v", got)
	}
}

func TestIPPRequestUsesJobsURIAndZeroLengthRepeatedAttributeNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jobs" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(body, []byte("job-id")) {
			t.Fatal("job-id must not be sent with job-uri")
		}
		if !hasZeroLengthRepeatedAttribute(body, "requested-attributes") {
			t.Fatal("requested-attributes are not encoded with zero-length repeated names")
		}
		w.Header().Set("Content-Type", "application/ipp")
		_, _ = w.Write(makeIPPResponse(0, []ippAttribute{{name: "job-state", tag: ippTagEnum, value: uint32(9)}}))
	}))
	defer server.Close()
	_, err := (&IPPClient{endpoint: server.URL + "/jobs", httpClient: server.Client()}).GetJobAttributes(context.Background(), "ipp://localhost/jobs/42", 42)
	if err != nil {
		t.Fatal(err)
	}
}

func hasZeroLengthRepeatedAttribute(data []byte, wanted string) bool {
	attrs, err := parseIPPWireAttributes(data[9:])
	if err != nil {
		return false
	}
	return attrs[wanted] >= 2
}

func parseIPPWireAttributes(data []byte) (map[string]int, error) {
	counts := map[string]int{}
	var name string
	for len(data) > 0 {
		tag := data[0]
		data = data[1:]
		if tag == ippTagEnd {
			return counts, nil
		}
		if len(data) < 2 {
			return nil, errors.New("missing name length")
		}
		nameLen := int(binary.BigEndian.Uint16(data[:2]))
		data = data[2:]
		if len(data) < nameLen+2 {
			return nil, errors.New("truncated attribute")
		}
		if nameLen > 0 {
			name = string(data[:nameLen])
		}
		data = data[nameLen:]
		valueLen := int(binary.BigEndian.Uint16(data[:2]))
		data = data[2:]
		if len(data) < valueLen {
			return nil, errors.New("truncated value")
		}
		data = data[valueLen:]
		if tag >= 0x10 {
			counts[name]++
		}
	}
	return nil, errors.New("missing end tag")
}
