package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDevicesRedactsDeviceURISerial(t *testing.T) {
	dir := t.TempDir()
	jobs, _ := NewJobStore(filepath.Join(dir, "jobs.json"))
	files, _ := NewFileStore(filepath.Join(dir, "files.json"))
	server := &Server{
		config: Config{DataDir: dir, APIToken: "secret", MaxUpload: 100},
		jobs:   jobs,
		files:  files,
		cups: &CUPSClient{
			available: func() bool { return true },
			queryWait: time.Second,
			runner: fakeCommandRunner{outputs: map[string]string{
				"lpstat": "printer MFC-7360 is idle. enabled since Tue 29 Dec 2026\ndevice for MFC-7360: usb://Brother/MFC-7360?serial=SECRET123\n",
			}},
		},
	}
	recorder := httptest.NewRecorder()
	server.devices(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/devices", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Devices []Printer `json:"devices"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Devices) != 1 {
		t.Fatalf("devices = %#v", body.Devices)
	}
	if strings.Contains(body.Devices[0].DeviceURI, "SECRET") || body.Devices[0].DeviceURI != "usb://Brother/MFC-7360" {
		t.Fatalf("device URI leaked serial: %q", body.Devices[0].DeviceURI)
	}
}
