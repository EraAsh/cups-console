package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CustomPaper / Margins / Watermark are part of the print request contract.
type CustomPaper struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Unit   string  `json:"unit"`
}

type Margins struct {
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Left   float64 `json:"left"`
	Right  float64 `json:"right"`
	Unit   string  `json:"unit,omitempty"`
}

type Watermark struct {
	Text     string  `json:"text"`
	Position string  `json:"position,omitempty"`
	Angle    int     `json:"angle,omitempty"`
	Opacity  float64 `json:"opacity,omitempty"`
	FontSize int     `json:"font_size,omitempty"`
}

const (
	mmPerInch     = 25.4
	ptPerMM       = 72.0 / 25.4
	minPaperMM    = 50.0
	maxPaperMM    = 1200.0
	maxMarginMM   = 100.0
	watermarkText = 40
)

func unitFactor(unit string) (float64, error) {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "", "mm":
		return 1, nil
	case "inch", "in":
		return mmPerInch, nil
	}
	return 0, fmt.Errorf("不支持的纸张单位 %q（只支持 mm 或 inch）", unit)
}

// sizeMM converts a length to millimetres.
func sizeMM(value float64, unit string) (float64, error) {
	f, err := unitFactor(unit)
	if err != nil {
		return 0, err
	}
	return value * f, nil
}

// CustomPaperSizeMM validates a custom paper and returns width/height in millimetres.
func CustomPaperSizeMM(p CustomPaper) (float64, float64, error) {
	if p.Width <= 0 || p.Height <= 0 {
		return 0, 0, errors.New("自定义纸张必须填写正数的宽度和高度")
	}
	w, err := sizeMM(p.Width, p.Unit)
	if err != nil {
		return 0, 0, err
	}
	h, err := sizeMM(p.Height, p.Unit)
	if err != nil {
		return 0, 0, err
	}
	if w > h {
		w, h = h, w
	}
	if w < minPaperMM || h < minPaperMM {
		return 0, 0, fmt.Errorf("自定义纸张太小：最小值 %.0f×%.0f mm", minPaperMM, minPaperMM)
	}
	if w > maxPaperMM || h > maxPaperMM {
		return 0, 0, fmt.Errorf("自定义纸张太大：最大值 %.0f×%.0f mm", maxPaperMM, maxPaperMM)
	}
	return w, h, nil
}

// marginsMM validates margins and converts the four sides to millimetres.
func marginsMM(m *Margins) (left, top, right, bottom float64, err error) {
	if m == nil {
		return 0, 0, 0, 0, nil
	}
	f, err := unitFactor(m.Unit)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	vals := []float64{m.Left, m.Top, m.Right, m.Bottom}
	for _, v := range vals {
		if v < 0 || v*f > maxMarginMM {
			return 0, 0, 0, 0, fmt.Errorf("边距超出范围：每边 0–%.0f mm", maxMarginMM)
		}
	}
	return m.Left * f, m.Top * f, m.Right * f, m.Bottom * f, nil
}

func marginsAreZero(l, t, r, b float64) bool {
	return l == 0 && t == 0 && r == 0 && b == 0
}

// parsePageRanges validates a page range spec such as "all", "odd", "even", "3", "1-3,5".
func parsePageRanges(spec string) (string, string, error) {
	s := strings.ToLower(strings.TrimSpace(spec))
	switch s {
	case "", "all":
		return "", "", nil
	case "odd":
		return "", "odd", nil
	case "even":
		return "", "even", nil
	}
	if len(s) > 200 {
		return "", "", errors.New("page_ranges 过长")
	}
	parts := strings.Split(s, ",")
	if len(parts) > 50 {
		return "", "", errors.New("page_ranges 最多 50 段")
	}
	norm := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return "", "", fmt.Errorf("page_ranges 格式错误：%q", spec)
		}
		bounds := strings.Split(part, "-")
		if len(bounds) > 2 {
			return "", "", fmt.Errorf("page_ranges 格式错误：%q", part)
		}
		start, err := strconv.Atoi(strings.TrimSpace(bounds[0]))
		if err != nil || start < 1 {
			return "", "", fmt.Errorf("page_ranges 页码无效：%q", part)
		}
		end := start
		if len(bounds) == 2 {
			end, err = strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err != nil || end < 1 {
				return "", "", fmt.Errorf("page_ranges 页码无效：%q", part)
			}
			if end < start {
				return "", "", fmt.Errorf("page_ranges 范围起止颠倒：%q", part)
			}
			if end-start > 5000 {
				return "", "", fmt.Errorf("page_ranges 范围过大：%q", part)
			}
		}
		if len(bounds) == 2 {
			norm = append(norm, fmt.Sprintf("%d-%d", start, end))
		} else {
			norm = append(norm, strconv.Itoa(start))
		}
	}
	return strings.Join(norm, ","), "", nil
}

// validateOptionSyntax checks option shapes without consulting printer capabilities.
func validateOptionSyntax(r PrintRequest) error {
	if r.Paper != "" && len(r.Paper) > 64 {
		return errors.New("paper 参数过长")
	}
	if r.Paper != "" && r.CustomPaper != nil {
		return errors.New("paper 与 custom_paper 不能同时指定")
	}
	if r.CustomPaper != nil {
		if _, _, err := CustomPaperSizeMM(*r.CustomPaper); err != nil {
			return err
		}
	}
	if len(r.PaperType) > 64 {
		return errors.New("paper_type 参数过长")
	}
	if len(r.Tray) > 64 {
		return errors.New("tray 参数过长")
	}
	switch r.Orientation {
	case "", "portrait", "landscape", "auto":
	default:
		return fmt.Errorf("orientation 参数无效：%q（只支持 portrait、landscape、auto）", r.Orientation)
	}
	switch r.Scale {
	case "", "actual", "fit", "custom":
	default:
		return fmt.Errorf("scale 参数无效：%q（只支持 actual、fit、custom）", r.Scale)
	}
	if r.Scale == "custom" {
		if r.ScalePercent < 10 || r.ScalePercent > 400 {
			return errors.New("scale_percent 必须在 10 到 400 之间")
		}
	} else if r.ScalePercent != 0 {
		return errors.New("scale 不是 custom 时不能设置 scale_percent")
	}
	if _, _, err := parsePageRanges(r.PageRanges); err != nil {
		return err
	}
	if _, _, _, _, err := marginsMM(r.Margins); err != nil {
		return err
	}
	if r.Watermark != nil {
		wm := r.Watermark
		text := strings.TrimSpace(wm.Text)
		if text == "" {
			return errors.New("水印文字不能为空")
		}
		if utf8.RuneCountInString(text) > watermarkText {
			return fmt.Errorf("水印文字最长 %d 个字符", watermarkText)
		}
		switch wm.Position {
		case "", "center", "outside", "top-left", "top-right", "bottom-left", "bottom-right":
		default:
			return fmt.Errorf("水印位置无效：%q", wm.Position)
		}
		if wm.Angle < -90 || wm.Angle > 90 {
			return errors.New("水印角度必须在 -90 到 90 之间")
		}
		if wm.Opacity == 0 {
			wm.Opacity = 0.15
		}
		if wm.Opacity < 0.05 || wm.Opacity > 0.6 {
			return errors.New("水印透明度必须在 0.05 到 0.6 之间")
		}
		if wm.FontSize == 0 {
			wm.FontSize = 48
		}
		if wm.FontSize < 8 || wm.FontSize > 96 {
			return errors.New("水印字号必须在 8 到 96 之间")
		}
	}
	if r.Preset != "" && len(r.Preset) > 64 {
		return errors.New("preset 参数过长")
	}
	return nil
}

func watermarkPrintUnsupportedError() error {
	return errors.New("watermark 暂不支持打印，仅支持预览；请清除水印后重试")
}

func normalizePaperName(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func findCapabilityPaper(cap PrinterCapabilities, name string) (PaperSize, bool) {
	want := normalizePaperName(name)
	for _, p := range cap.PaperSizes {
		if normalizePaperName(p.Name) == want || normalizePaperName(p.RawName) == want {
			return p, true
		}
	}
	return PaperSize{}, false
}

func containsFold(list []string, value string) (string, bool) {
	want := normalizePaperName(value)
	for _, item := range list {
		if normalizePaperName(item) == want {
			return item, true
		}
	}
	return "", false
}

// trayValue maps capability tray tokens to CUPS PPD option values.
func trayValue(tray string) string {
	switch normalizePaperName(tray) {
	case "auto":
		return "Auto"
	case "tray-1", "tray1":
		return "Tray1"
	case "tray-2", "tray2":
		return "Tray2"
	case "tray-3", "tray3":
		return "Tray3"
	case "by-pass-tray", "bypass-tray", "mptray":
		return "MPTray"
	case "manual":
		return "Manual"
	}
	return tray
}

// validateOptionsAgainstCapabilities rejects paper-related options the device does not support.
func validateOptionsAgainstCapabilities(r PrintRequest, cap PrinterCapabilities) error {
	knownPaper := false
	var minW, minH, maxW, maxH float64
	for _, p := range cap.PaperSizes {
		if p.WidthMM != nil && p.HeightMM != nil {
			knownPaper = true
			w, h := *p.WidthMM, *p.HeightMM
			if w > h {
				w, h = h, w
			}
			if minW == 0 || w < minW {
				minW = w
			}
			if minH == 0 || h < minH {
				minH = h
			}
			if w > maxW {
				maxW = w
			}
			if h > maxH {
				maxH = h
			}
		}
	}
	switch {
	case r.CustomPaper != nil:
		if len(cap.PaperSizes) == 0 {
			return errors.New("custom_paper 无法校验：打印机未返回纸张能力")
		}
		if !knownPaper {
			return errors.New("custom_paper 无法校验：打印机纸张尺寸信息不完整")
		}
		w, h, err := CustomPaperSizeMM(*r.CustomPaper)
		if err != nil {
			return err
		}
		tol := 0.05
		if w < minW*(1-tol) || h < minH*(1-tol) || w > maxW*(1+tol) || h > maxH*(1+tol) {
			return fmt.Errorf("custom_paper 超出打印机进纸能力：支持范围约 %.0f×%.0f 到 %.0f×%.0f mm",
				math.Round(minW), math.Round(minH), math.Round(maxW), math.Round(maxH))
		}
	case r.Paper != "":
		if len(cap.PaperSizes) == 0 {
			return errors.New("paper 无法校验：打印机未返回纸张能力")
		}
		if _, ok := findCapabilityPaper(cap, r.Paper); !ok {
			return fmt.Errorf("paper 参数不受打印机支持：%s", r.Paper)
		}
	}
	if r.PaperType != "" {
		if len(cap.PaperTypes) == 0 {
			return fmt.Errorf("paper_type 无法校验：打印机未返回纸张类型（%s）", r.PaperType)
		}
		if _, ok := containsFold(cap.PaperTypes, r.PaperType); !ok {
			return fmt.Errorf("paper_type 参数不受打印机支持：%s", r.PaperType)
		}
	}
	if r.Tray != "" {
		if len(cap.InputTrays) == 0 {
			return fmt.Errorf("tray 无法校验：打印机未返回纸盒信息（%s）", r.Tray)
		}
		if _, ok := containsFold(cap.InputTrays, r.Tray); !ok {
			return fmt.Errorf("tray 参数不受打印机支持：%s", r.Tray)
		}
	}
	if r.Margins != nil {
		l, t, ri, b, err := marginsMM(r.Margins)
		if err != nil {
			return err
		}
		if marginsAreZero(l, t, ri, b) {
			if cap.BorderlessSupported == nil || !*cap.BorderlessSupported {
				return errors.New("无边距不受打印机支持")
			}
		}
	}
	return nil
}

// printOptionArgs renders validated options as lp -o arguments.
func printOptionArgs(r PrintRequest) []string {
	var args []string
	add := func(kv string) { args = append(args, "-o", kv) }

	if r.CustomPaper != nil {
		if w, h, err := CustomPaperSizeMM(*r.CustomPaper); err == nil {
			if r.preparedPhoto {
				add(fmt.Sprintf("media=Custom.%.4fx%.4fmm", w, h))
			} else {
				add(fmt.Sprintf("media=Custom.%.0fx%.0fmm", math.Round(w), math.Round(h)))
			}
		}
	} else if r.Paper != "" {
		add("media=" + r.Paper)
	}
	if r.PaperType != "" {
		add("media-type=" + r.PaperType)
	}
	if r.Tray != "" {
		add("InputSlot=" + trayValue(r.Tray))
	}
	switch r.Orientation {
	case "landscape":
		add("orientation-requested=4")
	case "auto":
		add("orientation-requested=5")
	}
	switch r.Scale {
	case "actual":
		add("scaling=100")
	case "fit":
		add("fit-to-page")
	case "custom":
		add(fmt.Sprintf("scaling=%d", r.ScalePercent))
	}
	rangeSpec, pageSet, err := parsePageRanges(r.PageRanges)
	if err == nil {
		if rangeSpec != "" {
			add("page-ranges=" + rangeSpec)
		}
		if pageSet != "" {
			add("page-set=" + pageSet)
		}
	}
	if r.Margins != nil {
		l, t, ri, b, err := marginsMM(r.Margins)
		if err == nil && !marginsAreZero(l, t, ri, b) {
			add(fmt.Sprintf("page-left=%.0f", l*ptPerMM))
			add(fmt.Sprintf("page-right=%.0f", ri*ptPerMM))
			add(fmt.Sprintf("page-top=%.0f", t*ptPerMM))
			add(fmt.Sprintf("page-bottom=%.0f", b*ptPerMM))
		}
	}
	return args
}
