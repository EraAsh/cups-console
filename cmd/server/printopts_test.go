package main

import (
	"strings"
	"testing"
)

func ptrFloat(v float64) *float64 { return &v }

func sampleCaps() PrinterCapabilities {
	yes := true
	no := false
	return PrinterCapabilities{
		ColorSupported:      &no,
		DuplexSupported:     &no,
		BorderlessSupported: &no,
		PaperSizes: []PaperSize{
			{Name: "A4", RawName: "iso_a4_210x297mm", WidthMM: ptrFloat(210), HeightMM: ptrFloat(297), Unit: "mm"},
			{Name: "A5", RawName: "iso_a5_148x210mm", WidthMM: ptrFloat(148), HeightMM: ptrFloat(210), Unit: "mm"},
			{Name: "A6", RawName: "iso_a6_105x148mm", WidthMM: ptrFloat(105), HeightMM: ptrFloat(148), Unit: "mm"},
		},
		PaperTypes:         []string{"plain", "thick"},
		InputTrays:         []string{"auto", "tray-1", "by-pass-tray"},
		MaxCopies:          99,
		DeviceMaxCopies:    9999,
		EffectiveMaxCopies: 99,
		AcceptingJobs:      &yes,
	}
}

func TestCustomPaperUnitConversion(t *testing.T) {
	w, h, err := CustomPaperSizeMM(CustomPaper{Width: 8.5, Height: 11, Unit: "inch"})
	if err != nil {
		t.Fatal(err)
	}
	if round1(w) != 215.9 || round1(h) != 279.4 {
		t.Fatalf("inch → mm = %v x %v", w, h)
	}
	if _, _, err := CustomPaperSizeMM(CustomPaper{Width: 210, Height: 297, Unit: "mm"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := CustomPaperSizeMM(CustomPaper{Width: 10, Height: 10, Unit: "mm"}); err == nil {
		t.Fatal("tiny paper should be rejected")
	}
	if _, _, err := CustomPaperSizeMM(CustomPaper{Width: 2000, Height: 2000, Unit: "mm"}); err == nil {
		t.Fatal("oversized paper should be rejected")
	}
	if _, _, err := CustomPaperSizeMM(CustomPaper{Width: 210, Height: 297, Unit: "cm"}); err == nil {
		t.Fatal("unknown unit should be rejected")
	}
}

func TestCustomPaperBeyondDeviceRangeRejected(t *testing.T) {
	req := PrintRequest{Paper: "", CustomPaper: &CustomPaper{Width: 300, Height: 400, Unit: "mm"}}
	if err := validateOptionsAgainstCapabilities(req, sampleCaps()); err == nil || !strings.Contains(err.Error(), "custom_paper") {
		t.Fatalf("want custom_paper rejection, got %v", err)
	}
	ok := PrintRequest{CustomPaper: &CustomPaper{Width: 148, Height: 210, Unit: "mm"}}
	if err := validateOptionsAgainstCapabilities(ok, sampleCaps()); err != nil {
		t.Fatalf("A5-sized custom paper should pass: %v", err)
	}
	unknown := PrintRequest{CustomPaper: &CustomPaper{Width: 148, Height: 210, Unit: "mm"}}
	if err := validateOptionsAgainstCapabilities(unknown, PrinterCapabilities{}); err == nil {
		t.Fatal("custom paper with unknown capabilities must be rejected")
	}
}

func TestPaperTypeAndTrayValidation(t *testing.T) {
	caps := sampleCaps()
	if err := validateOptionsAgainstCapabilities(PrintRequest{PaperType: "plain"}, caps); err != nil {
		t.Fatal(err)
	}
	if err := validateOptionsAgainstCapabilities(PrintRequest{PaperType: "glossy"}, caps); err == nil {
		t.Fatal("unsupported paper_type should fail")
	}
	if err := validateOptionsAgainstCapabilities(PrintRequest{Tray: "tray-1"}, caps); err != nil {
		t.Fatal(err)
	}
	if err := validateOptionsAgainstCapabilities(PrintRequest{Tray: "tray-9"}, caps); err == nil {
		t.Fatal("unsupported tray should fail")
	}
	if err := validateOptionsAgainstCapabilities(PrintRequest{Tray: "tray-1"}, PrinterCapabilities{}); err == nil {
		t.Fatal("tray with unknown capabilities should fail")
	}
}

func TestPaperValidation(t *testing.T) {
	caps := sampleCaps()
	if err := validateOptionsAgainstCapabilities(PrintRequest{Paper: "iso_a5_148x210mm"}, caps); err != nil {
		t.Fatal(err)
	}
	if err := validateOptionsAgainstCapabilities(PrintRequest{Paper: "Legal"}, caps); err == nil || !strings.Contains(err.Error(), "paper") {
		t.Fatalf("want paper rejection, got %v", err)
	}
	if err := validateOptionsAgainstCapabilities(PrintRequest{Paper: "A4"}, PrinterCapabilities{}); err == nil {
		t.Fatal("paper with unknown capabilities should fail")
	}
}

func TestOrientationScalePageRangesMarginsSyntax(t *testing.T) {
	bad := []PrintRequest{
		{Orientation: "sideways"},
		{Scale: "zoom"},
		{Scale: "custom"},
		{Scale: "custom", ScalePercent: 5},
		{Scale: "custom", ScalePercent: 500},
		{Scale: "fit", ScalePercent: 80},
		{PageRanges: "0"},
		{PageRanges: "5-2"},
		{PageRanges: "abc"},
		{Margins: &Margins{Top: -1, Unit: "mm"}},
		{Margins: &Margins{Top: 500, Unit: "mm"}},
		{Margins: &Margins{Top: 1, Unit: "cm"}},
	}
	for _, req := range bad {
		if err := validateOptionSyntax(req); err == nil {
			t.Fatalf("expected syntax error for %+v", req)
		}
	}
	if err := validateOptionSyntax(PrintRequest{Orientation: "auto", Scale: "fit", PageRanges: "1-3,5,odd"}); err == nil {
		t.Fatal("mixed numeric and odd spec should fail")
	}
	if err := validateOptionSyntax(PrintRequest{Orientation: "auto", Scale: "custom", ScalePercent: 80, PageRanges: "1-3,5", Margins: &Margins{Top: 10, Bottom: 10, Left: 15, Right: 15, Unit: "mm"}}); err != nil {
		t.Fatal(err)
	}
	spec, set, err := parsePageRanges("1-3, 5")
	if err != nil || spec != "1-3,5" || set != "" {
		t.Fatalf("parse got %q %q %v", spec, set, err)
	}
	if _, set, err := parsePageRanges("odd"); err != nil || set != "odd" {
		t.Fatalf("odd parse got %q %v", set, err)
	}
}

func TestMarginsBorderlessRequiresCapability(t *testing.T) {
	zero := &Margins{}
	if err := validateOptionsAgainstCapabilities(PrintRequest{Margins: zero}, sampleCaps()); err == nil || !strings.Contains(err.Error(), "无边距") {
		t.Fatalf("borderless without capability should fail, got %v", err)
	}
	yes := true
	caps := sampleCaps()
	caps.BorderlessSupported = &yes
	if err := validateOptionsAgainstCapabilities(PrintRequest{Margins: zero}, caps); err != nil {
		t.Fatal(err)
	}
	if err := validateOptionsAgainstCapabilities(PrintRequest{Margins: &Margins{Top: 10, Unit: "mm"}}, sampleCaps()); err != nil {
		t.Fatal(err)
	}
}

func TestWatermarkValidation(t *testing.T) {
	good := &Watermark{Text: "内部资料", Position: "center", Angle: 45, Opacity: 0.2, FontSize: 48}
	if err := validateOptionSyntax(PrintRequest{Watermark: good}); err != nil {
		t.Fatal(err)
	}
	defaults := &Watermark{Text: "DRAFT"}
	if err := validateOptionSyntax(PrintRequest{Watermark: defaults}); err != nil {
		t.Fatal(err)
	}
	bad := []*Watermark{
		{Text: ""},
		{Text: strings.Repeat("字", 41)},
		{Text: "x", Position: "middle"},
		{Text: "x", Angle: 120},
		{Text: "x", Opacity: 0.9},
		{Text: "x", FontSize: 200},
	}
	for _, wm := range bad {
		if err := validateOptionSyntax(PrintRequest{Watermark: wm}); err == nil {
			t.Fatalf("expected watermark error for %+v", wm)
		}
	}
}

func TestPrintOptionArgs(t *testing.T) {
	req := PrintRequest{
		Paper:        "iso_a5_148x210mm",
		PaperType:    "plain",
		Tray:         "by-pass-tray",
		Orientation:  "landscape",
		Scale:        "custom",
		ScalePercent: 80,
		PageRanges:   "1-3,5",
		Margins:      &Margins{Top: 10, Bottom: 10, Left: 15, Right: 15, Unit: "mm"},
	}
	args := strings.Join(printOptionArgs(req), " ")
	for _, want := range []string{"media=iso_a5_148x210mm", "media-type=plain", "InputSlot=MPTray", "orientation-requested=4", "scaling=80", "page-ranges=1-3,5", "page-left=", "page-top="} {
		if !strings.Contains(args, want) {
			t.Fatalf("args missing %q: %s", want, args)
		}
	}
	fit := strings.Join(printOptionArgs(PrintRequest{Scale: "fit", PageRanges: "odd", Orientation: "auto"}), " ")
	if !strings.Contains(fit, "fit-to-page") || !strings.Contains(fit, "page-set=odd") || !strings.Contains(fit, "orientation-requested=5") {
		t.Fatalf("fit args = %s", fit)
	}
	custom := strings.Join(printOptionArgs(PrintRequest{CustomPaper: &CustomPaper{Width: 100, Height: 150, Unit: "mm"}}), " ")
	if !strings.Contains(custom, "media=Custom.100x150mm") {
		t.Fatalf("custom media args = %s", custom)
	}
	zeroMargins := strings.Join(printOptionArgs(PrintRequest{Margins: &Margins{}}), " ")
	if strings.Contains(zeroMargins, "page-left") {
		t.Fatalf("zero margins should not emit page-left: %s", zeroMargins)
	}
}

func TestPaperSizeParsesDimensionFromRawName(t *testing.T) {
	cases := map[string][2]float64{
		"iso_a6_105x148mm":       {105, 148},
		"jis_b5_182x257mm":       {182, 257},
		"na_monarch_3.875x7.5in": {98.4, 190.5},
		"iso_dl_110x220mm":       {110, 220},
		"custom_200x300mm":       {200, 300},
	}
	for raw, want := range cases {
		p := paperSize(raw)
		if p.WidthMM == nil || p.HeightMM == nil {
			t.Fatalf("%s missing dimensions", raw)
		}
		if round1(*p.WidthMM) != want[0] || round1(*p.HeightMM) != want[1] {
			t.Fatalf("%s = %v x %v, want %v", raw, *p.WidthMM, *p.HeightMM, want)
		}
	}
	if p := paperSize("unknown_media"); p.WidthMM != nil {
		t.Fatalf("unknown media must not invent dimensions: %+v", p)
	}
}
