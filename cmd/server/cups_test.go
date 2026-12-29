package main

import (
	"errors"
	"reflect"
	"testing"
)

func TestParseLPStatOutputSupportsIdlePrintingDisabledAndDeviceURI(t *testing.T) {
	output := "printer Office is idle. enabled since Tue 29 Dec 2026\n" +
		"printer Photo is printing Photo-12. enabled since Tue 29 Dec 2026\n" +
		"printer Old disabled since Tue 29 Dec 2026 - reason\n" +
		"device for Office: ipp://192.168.1.20/ipp/print\n" +
		"device for Photo: usb://Brother/HL-7360\n"

	printers := parseLPStatOutput(output)
	want := []Printer{
		{Name: "Office", DisplayName: "Office", DeviceURI: "ipp://192.168.1.20/ipp/print", State: "idle"},
		{Name: "Photo", DisplayName: "Photo", DeviceURI: "usb://Brother/HL-7360", State: "printing"},
		{Name: "Old", DisplayName: "Old", State: "disabled"},
	}
	if !reflect.DeepEqual(printers, want) {
		t.Fatalf("parseLPStatOutput() = %#v, want %#v", printers, want)
	}
}

func TestParseLPStatOutputSupportsNoPrinters(t *testing.T) {
	if printers := parseLPStatOutput("system default destination: Office\n"); len(printers) != 0 {
		t.Fatalf("got %d printers, want 0", len(printers))
	}
}

func TestCUPSClientUsesMockCommands(t *testing.T) {
	client := &CUPSClient{available: func() bool { return true }, runner: fakeCommandRunner{outputs: map[string]string{
		"lpstat": "printer Office is idle. enabled\ndevice for Office: ipp://printer.local/ipp\n",
		"lp":     "request id is Office-77 (1 file(s))\n",
	}}}
	printers, err := client.ListPrinters()
	if err != nil || len(printers) != 1 || printers[0].Name != "Office" {
		t.Fatalf("ListPrinters() = %#v, %v", printers, err)
	}
	jobID, err := client.Print("/tmp/document.pdf", PrintRequest{Printer: "Office", Copies: 2})
	if err != nil || jobID != "request id is Office-77 (1 file(s))" {
		t.Fatalf("Print() = %q, %v", jobID, err)
	}
}

func TestCUPSClientReturnsCommandFailure(t *testing.T) {
	client := &CUPSClient{runner: fakeCommandRunner{err: errors.New("printer offline")}}
	if _, err := client.ListPrinters(); err == nil {
		t.Fatal("ListPrinters() error = nil, want command error")
	}
	if _, err := client.Print("/tmp/document.pdf", PrintRequest{Printer: "Office"}); err == nil {
		t.Fatal("Print() error = nil, want command error")
	}
}

type fakeCommandRunner struct {
	outputs map[string]string
	err     error
}

func (f fakeCommandRunner) Run(name string, args ...string) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	return []byte(f.outputs[name]), nil
}
