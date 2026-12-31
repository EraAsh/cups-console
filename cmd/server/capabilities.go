package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type PaperSize struct {
	Name     string   `json:"name"`
	RawName  string   `json:"raw_name"`
	WidthMM  *float64 `json:"width_mm"`
	HeightMM *float64 `json:"height_mm"`
	Unit     string   `json:"unit"`
}

type Resolution struct {
	X    int    `json:"x"`
	Y    int    `json:"y"`
	Unit string `json:"unit"`
}

type ippResolution struct {
	X, Y int
	Unit string
}

type ippRange struct {
	Min, Max int
}

type PrinterCapabilities struct {
	Name                string       `json:"name"`
	DisplayName         string       `json:"display_name"`
	State               string       `json:"state"`
	StateReasons        []string     `json:"state_reasons"`
	DeviceURI           string       `json:"device_uri,omitempty"`
	ColorSupported      *bool        `json:"color_supported"`
	DuplexSupported     *bool        `json:"duplex_supported"`
	DuplexModes         []string     `json:"duplex_modes"`
	PaperSizes          []PaperSize  `json:"paper_sizes"`
	DefaultPaperSize    *PaperSize   `json:"default_paper_size"`
	PaperTypes          []string     `json:"paper_types"`
	InputTrays          []string     `json:"input_trays"`
	Resolutions         []Resolution `json:"resolutions"`
	PrintQualities      []string     `json:"print_qualities"`
	MaxCopies           int          `json:"max_copies"`
	DeviceMaxCopies     int          `json:"device_max_copies"`
	EffectiveMaxCopies  int          `json:"effective_max_copies"`
	BorderlessSupported *bool        `json:"borderless_supported"`
	DocumentFormats     []string     `json:"document_formats"`
	MarkerLevels        []int        `json:"marker_levels"`
	MarkerNames         []string     `json:"marker_names"`
	MarkerTypes         []string     `json:"marker_types"`
	AcceptingJobs       *bool        `json:"accepting_jobs"`
	QueuedJobCount      int          `json:"queued_job_count"`
	Source              string       `json:"source"`
	FallbackReason      string       `json:"fallback_reason,omitempty"`
	UpdatedAt           time.Time    `json:"updated_at"`
}

var printerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func validPrinterName(name string) bool { return printerNamePattern.MatchString(name) }

func (c *CUPSClient) GetPrinterCapabilities(ctx context.Context, printer Printer) (PrinterCapabilities, error) {
	capabilities := basePrinterCapabilities(printer)
	if !validPrinterName(printer.Name) {
		return capabilities, errors.New("打印机名称包含非法字符")
	}
	uri := fmt.Sprintf("ipp://localhost:631/printers/%s", url.PathEscape(printer.Name))
	endpointBase := strings.TrimSuffix(c.ippEndpoint, "/jobs")
	if endpointBase == c.ippEndpoint && strings.Contains(endpointBase, "/ipp/") {
		endpointBase = strings.TrimSuffix(endpointBase, "/ipp/print")
	}
	endpoint := fmt.Sprintf("%s/printers/%s", endpointBase, url.PathEscape(printer.Name))
	ipp, err := (&IPPClient{endpoint: endpoint, httpClient: c.httpClient}).GetPrinterAttributes(ctx, uri)
	if err == nil {
		return capabilitiesFromIPP(capabilities, ipp), nil
	}
	if c.fallbackLogger != nil {
		c.fallbackLogger("IPP 能力查询失败，已回退 cups-cli：printer=%s error=%v", printer.Name, err)
	}
	fallback, fallbackErr := c.capabilitiesFromCLI(ctx, printer, err)
	if fallbackErr != nil {
		capabilities.Source = "unknown"
		capabilities.FallbackReason = err.Error()
		applyCopyLimits(&capabilities)
		return capabilities, fallbackErr
	}
	return fallback, nil
}

func basePrinterCapabilities(printer Printer) PrinterCapabilities {
	return PrinterCapabilities{
		Name: printer.Name, DisplayName: printer.DisplayName, State: printer.State,
		DeviceURI: sanitizeDeviceURI(printer.DeviceURI), StateReasons: []string{}, DuplexModes: []string{},
		PaperSizes: []PaperSize{}, PaperTypes: []string{}, InputTrays: []string{}, Resolutions: []Resolution{},
		PrintQualities: []string{}, DocumentFormats: []string{}, MarkerLevels: []int{}, MarkerNames: []string{},
		MarkerTypes: []string{}, Source: "unknown", UpdatedAt: nowUTC(),
	}
}

func sanitizeDeviceURI(uri string) string {
	if uri == "" {
		return ""
	}
	if i := strings.Index(uri, "?"); i >= 0 {
		return uri[:i]
	}
	return uri
}

func capabilitiesFromIPP(cap PrinterCapabilities, attrs map[string][]any) PrinterCapabilities {
	cap.Source = "ipp"
	cap.State = printerState(firstUint(attrs["printer-state"]))
	cap.StateReasons = stringValues(attrs["printer-state-reasons"])
	if v, ok := firstBool(attrs["printer-is-accepting-jobs"]); ok {
		cap.AcceptingJobs = &v
	}
	cap.QueuedJobCount = firstInt(attrs["queued-job-count"])
	if v, ok := firstBool(attrs["color-supported"]); ok {
		cap.ColorSupported = &v
	}
	cap.DuplexModes = stringValues(attrs["sides-supported"])
	if len(cap.DuplexModes) > 0 {
		v := false
		for _, mode := range cap.DuplexModes {
			if strings.HasPrefix(mode, "two-sided-") {
				v = true
			}
		}
		cap.DuplexSupported = &v
	}
	cap.PaperSizes = paperSizes(attrs["media-supported"])
	markNamedBorderless(&cap)
	if raw := firstString(attrs["media-default"]); raw != "" {
		p := paperSize(raw)
		cap.DefaultPaperSize = &p
	}
	cap.PaperTypes = stringValues(attrs["media-type-supported"])
	cap.InputTrays = stringValues(attrs["media-source-supported"])
	cap.Resolutions = resolutions(attrs["printer-resolution-supported"])
	cap.PrintQualities = stringValues(attrs["print-quality-supported"])
	cap.MaxCopies = maxCopies(attrs["copies-supported"])
	if v, ok := firstBool(attrs["print-color-mode-supported"]); ok && cap.ColorSupported == nil {
		cap.ColorSupported = &v
	}
	cap.DocumentFormats = stringValues(attrs["document-format-supported"])
	cap.MarkerLevels = ints(attrs["marker-levels"])
	cap.MarkerNames = stringValues(attrs["marker-names"])
	cap.MarkerTypes = stringValues(attrs["marker-types"])
	if cap.MaxCopies == 0 {
		cap.MaxCopies = 1
	}
	applyCopyLimits(&cap)
	return cap
}

func (c *CUPSClient) capabilitiesFromCLI(ctx context.Context, printer Printer, reason error) (PrinterCapabilities, error) {
	ctx, cancel := context.WithTimeout(ctx, c.queryTimeout())
	defer cancel()
	output, err := c.runner.Run(ctx, "lpoptions", "-p", printer.Name, "-l")
	cap := basePrinterCapabilities(printer)
	cap.Source = "cups-cli-fallback"
	cap.FallbackReason = reason.Error()
	cap.MaxCopies = 1
	if err != nil {
		return cap, classifyCUPSError("查询打印机能力", output, err, ctx)
	}
	text := string(output)
	if strings.Contains(text, "ColorModel/Color Model") || strings.Contains(text, "ColorModel") {
		v := true
		cap.ColorSupported = &v
	}
	if strings.Contains(text, "Duplex/DuplexNoTumble") || strings.Contains(text, "sides/Two-Sided") {
		v := true
		cap.DuplexSupported = &v
		cap.DuplexModes = []string{"two-sided-long-edge"}
	}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if strings.HasPrefix(fields[0], "PageSize/") {
			for _, item := range strings.Split(strings.Join(fields[1:], " "), " ") {
				if item != "" {
					cap.PaperSizes = append(cap.PaperSizes, paperSize(strings.Trim(item, "*")))
				}
			}
		}
	}
	markNamedBorderless(&cap)
	applyCopyLimits(&cap)
	return cap, nil
}

func printerState(state uint32) string {
	switch state {
	case 3:
		return "idle"
	case 4:
		return "processing"
	case 5:
		return "stopped"
	default:
		return "unknown"
	}
}
func firstUint(v []any) uint32 {
	if len(v) == 0 {
		return 0
	}
	switch n := v[0].(type) {
	case uint32:
		return n
	case int:
		return uint32(n)
	}
	return 0
}
func firstInt(v []any) int {
	if len(v) == 0 {
		return 0
	}
	switch n := v[0].(type) {
	case int:
		return n
	case uint32:
		return int(n)
	}
	return 0
}
func firstBool(v []any) (bool, bool) {
	if len(v) == 0 {
		return false, false
	}
	b, ok := v[0].(bool)
	return b, ok
}
func ints(v []any) []int {
	out := []int{}
	for _, x := range v {
		switch n := x.(type) {
		case int:
			out = append(out, n)
		case uint32:
			out = append(out, int(n))
		}
	}
	return out
}
func resolutions(v []any) []Resolution {
	out := []Resolution{}
	for _, x := range v {
		if r, ok := x.(ippResolution); ok {
			out = append(out, Resolution{X: r.X, Y: r.Y, Unit: r.Unit})
		}
	}
	return out
}

// ProductMaxCopies is the console's own hard cap on copies, independent of the
// device. It exists so a device reporting copies-supported=9999 cannot be used
// to accidentally queue thousands of pages.
const ProductMaxCopies = 99

// applyCopyLimits fills device_max_copies/effective_max_copies and keeps the
// legacy max_copies field equal to the effective (usable) limit.
func applyCopyLimits(cap *PrinterCapabilities) {
	if cap.DeviceMaxCopies <= 0 {
		cap.DeviceMaxCopies = cap.MaxCopies
	}
	if cap.DeviceMaxCopies <= 0 {
		cap.DeviceMaxCopies = 1
	}
	effective := cap.DeviceMaxCopies
	if effective > ProductMaxCopies {
		effective = ProductMaxCopies
	}
	cap.EffectiveMaxCopies = effective
	cap.MaxCopies = effective
}

func maxCopies(v []any) int {
	if len(v) == 0 {
		return 0
	}
	if r, ok := v[0].(ippRange); ok {
		return r.Max
	}
	return firstInt(v)
}

func paperSizes(v []any) []PaperSize {
	out := []PaperSize{}
	for _, x := range v {
		if raw, ok := x.(string); ok {
			out = append(out, paperSize(raw))
		}
	}
	return out
}
func paperSize(raw string) PaperSize {
	sizeName := raw
	if photoBorderlessMedia(raw) {
		sizeName = raw[:strings.LastIndexAny(raw, "._")]
	}
	name, w, h := standardPaper(sizeName)
	p := PaperSize{Name: name, RawName: raw, Unit: "mm"}
	if w > 0 {
		p.WidthMM = &w
		p.HeightMM = &h
	}
	return p
}

func markNamedBorderless(cap *PrinterCapabilities) {
	for _, media := range cap.PaperSizes {
		if photoBorderlessMedia(media.RawName) && media.WidthMM != nil && media.HeightMM != nil {
			yes := true
			cap.BorderlessSupported = &yes
			return
		}
	}
}

type paperDefinition struct {
	Name string
	W, H float64
}

var paperDimPattern = regexp.MustCompile(`(\d+(?:\.\d+)?)x(\d+(?:\.\d+)?)(mm|in|cm)`)

func standardPaper(raw string) (string, float64, float64) {
	r := strings.ToLower(strings.TrimSuffix(raw, "_full"))
	known := map[string]paperDefinition{
		"a4": {"A4", 210, 297}, "a5": {"A5", 148, 210},
		"2x3": {"2x3", 50.8, 76.2}, "3x4": {"3x4", 76.2, 101.6}, "3.5x5": {"3.5x5", 88.9, 127},
		"4x6": {"4x6", 101.6, 152.4}, "5x7": {"5x7", 127, 177.8}, "6x8": {"6x8", 152.4, 203.2},
		"iso_a4_210x297mm": {"A4", 210, 297}, "iso_a5_148x210mm": {"A5", 148, 210},
		"na_letter_8.5x11in": {"Letter", 215.9, 279.4}, "na_legal_8.5x14in": {"Legal", 215.9, 355.6},
		"iso_b5_176x250mm": {"B5", 176, 250}, "na_index-4x6_4x6in": {"4x6", 101.6, 152.4},
		"oe_photo-4x6_4x6in": {"4x6", 101.6, 152.4},
		"iso_a6_105x148mm":   {"A6", 105, 148}, "jis_b5_182x257mm": {"B5", 182, 257},
		"jis_b6_128x182mm": {"B6", 128, 182}, "iso_b6_125x176mm": {"B6", 125, 176},
		"iso_c5_162x229mm": {"C5", 162, 229}, "iso_b4_250x353mm": {"B4", 250, 353},
		"na_monarch_3.875x7.5in": {"Monarch", 98.4, 190.5}, "na_executive_7.25x10.5in": {"Executive", 184.2, 266.7},
		"na_number-10_4.125x9.5in": {"DL", 104.8, 241.3}, "iso_dl_110x220mm": {"DL", 110, 220},
		"oe_envelope-10_4.125x9.5in": {"DL", 104.8, 241.3},
	}
	if v, ok := known[r]; ok {
		return v.Name, v.W, v.H
	}
	if m := paperDimPattern.FindStringSubmatch(r); len(m) == 4 {
		w, _ := strconv.ParseFloat(m[1], 64)
		h, _ := strconv.ParseFloat(m[2], 64)
		switch m[3] {
		case "in":
			w, h = w*25.4, h*25.4
		case "cm":
			w, h = w*10, h*10
		}
		name := strings.TrimSuffix(raw, "_"+m[0])
		return name, math.Round(w*10) / 10, math.Round(h*10) / 10
	}
	return raw, 0, 0
}

func (c *IPPClient) GetPrinterAttributes(ctx context.Context, printerURI string) (map[string][]any, error) {
	body := makeIPPRequest(0x000b, 2, []ippAttribute{{name: "attributes-charset", tag: ippTagCharset, value: "utf-8"}, {name: "attributes-natural-language", tag: ippTagLanguage, value: "en"}, {name: "printer-uri", tag: ippTagURI, value: printerURI}, {name: "requested-attributes", tag: ippTagKeyword, value: "printer-name"}, {name: "requested-attributes", tag: ippTagKeyword, value: "printer-state"}, {name: "requested-attributes", tag: ippTagKeyword, value: "printer-state-reasons"}, {name: "requested-attributes", tag: ippTagKeyword, value: "printer-is-accepting-jobs"}, {name: "requested-attributes", tag: ippTagKeyword, value: "queued-job-count"}, {name: "requested-attributes", tag: ippTagKeyword, value: "color-supported"}, {name: "requested-attributes", tag: ippTagKeyword, value: "sides-supported"}, {name: "requested-attributes", tag: ippTagKeyword, value: "media-supported"}, {name: "requested-attributes", tag: ippTagKeyword, value: "media-default"}, {name: "requested-attributes", tag: ippTagKeyword, value: "media-type-supported"}, {name: "requested-attributes", tag: ippTagKeyword, value: "media-source-supported"}, {name: "requested-attributes", tag: ippTagKeyword, value: "printer-resolution-supported"}, {name: "requested-attributes", tag: ippTagKeyword, value: "print-quality-supported"}, {name: "requested-attributes", tag: ippTagKeyword, value: "copies-supported"}, {name: "requested-attributes", tag: ippTagKeyword, value: "document-format-supported"}, {name: "requested-attributes", tag: ippTagKeyword, value: "marker-levels"}, {name: "requested-attributes", tag: ippTagKeyword, value: "marker-names"}, {name: "requested-attributes", tag: ippTagKeyword, value: "marker-types"}})
	hc := c.httpClient
	if hc == nil {
		hc = &http.Client{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/ipp")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("IPP HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if len(data) >= (1 << 20) {
		return nil, errors.New("IPP response exceeds 1 MiB")
	}
	if len(data) < 8 {
		return nil, errors.New("IPP response too short")
	}
	if binaryVersion := uint16(data[0])<<8 | uint16(data[1]); binaryVersion != 0x0200 {
		return nil, errors.New("unsupported IPP version")
	}
	if binaryStatus := uint16(data[2])<<8 | uint16(data[3]); binaryStatus >= 0x0400 {
		return nil, fmt.Errorf("IPP operation failed: 0x%04x", binaryStatus)
	}
	return parseIPPAttributes(data[8:])
}
