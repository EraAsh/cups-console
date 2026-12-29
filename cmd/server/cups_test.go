package main

import (
	"context"
	"errors"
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
