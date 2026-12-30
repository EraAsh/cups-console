package main

import (
	"strings"
	"testing"
)

func TestCapabilitiesEffectiveMaxCopiesClampedToProductLimit(t *testing.T) {
	no := false
	cap := PrinterCapabilities{ColorSupported: &no, MaxCopies: 9999}
	applyCopyLimits(&cap)
	if cap.DeviceMaxCopies != 9999 {
		t.Fatalf("device max copies = %d, want 9999", cap.DeviceMaxCopies)
	}
	if cap.EffectiveMaxCopies != ProductMaxCopies || cap.MaxCopies != ProductMaxCopies {
		t.Fatalf("effective=%d legacy=%d, want both %d", cap.EffectiveMaxCopies, cap.MaxCopies, ProductMaxCopies)
	}
}

func TestCapabilitiesEffectiveMaxCopiesBelowProductLimit(t *testing.T) {
	cap := PrinterCapabilities{MaxCopies: 10}
	applyCopyLimits(&cap)
	if cap.DeviceMaxCopies != 10 || cap.EffectiveMaxCopies != 10 || cap.MaxCopies != 10 {
		t.Fatalf("unexpected limits: %+v", cap)
	}
}

func TestValidatePrintRequestCopiesProductLimitMessage(t *testing.T) {
	request := PrintRequest{FileID: "abcdef0123456789abcdef0123456789", Printer: "MFC", Copies: ProductMaxCopies + 1}
	err := validatePrintRequest(request)
	if err == nil || !strings.Contains(err.Error(), "1 到 99") {
		t.Fatalf("want product limit error, got %v", err)
	}
}

func TestValidateAgainstCapabilitiesCopyLimits(t *testing.T) {
	no := false
	cases := []struct {
		name    string
		cap     PrinterCapabilities
		copies  int
		wantErr string
	}{
		{"device clamps below product limit", PrinterCapabilities{ColorSupported: &no, DeviceMaxCopies: 10, EffectiveMaxCopies: 10, MaxCopies: 10}, 20, "打印机上限 10"},
		{"within effective limit", PrinterCapabilities{ColorSupported: &no, DeviceMaxCopies: 9999, EffectiveMaxCopies: 99, MaxCopies: 99}, 99, ""},
		{"device higher than product limit", PrinterCapabilities{ColorSupported: &no, DeviceMaxCopies: 9999, EffectiveMaxCopies: 99, MaxCopies: 99}, 100, "控制台上限 99"},
		{"unknown capabilities only one copy", PrinterCapabilities{ColorSupported: &no}, 2, "1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := PrintRequest{FileID: "abcdef0123456789abcdef0123456789", Printer: "MFC", Copies: tc.copies, Color: "monochrome", Duplex: "none"}
			err := validateAgainstCapabilities(request, tc.cap)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}
