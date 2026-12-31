package main

import (
	"errors"
	"math"
	"strings"
)

func (p preparedPhoto) lockRequest(r *PrintRequest) error {
	if r.Preset != "" || r.Paper != "" || r.CustomPaper != nil || r.PaperType != "" || r.Tray != "" || r.Orientation != "" || r.Scale != "" || r.PageRanges != "" || r.Margins != nil || r.Watermark != nil || (r.Duplex != "" && r.Duplex != "none") || (r.Color != "" && r.Color != p.Color) {
		return errors.New("照片打印使用已预览的纸张、颜色和版式；修改选项请重新准备照片")
	}
	r.Color = p.Color
	return nil
}

func resolveFilePrintOptions(r *PrintRequest, f StoredFile, caps PrinterCapabilities) error {
	if p := f.Photo; p != nil {
		if err := p.resolveMedia(r, caps); err != nil {
			return err
		}
		r.preparedPhoto = true
	}
	return validateAgainstCapabilities(*r, caps)
}

func (p preparedPhoto) resolveMedia(r *PrintRequest, caps PrinterCapabilities) error {
	if p.FullBleed && (caps.BorderlessSupported == nil || !*caps.BorderlessSupported) {
		return errors.New("打印机未报告支持无边距照片打印")
	}
	if p.PaperType != "" {
		for _, name := range photoMediaTypeNames(p.PaperType) {
			if v, ok := containsFold(caps.PaperTypes, name); ok {
				r.PaperType = v
				break
			}
		}
		if r.PaperType == "" {
			return errors.New("打印机未报告支持所选照片纸张类型")
		}
	}
	for _, media := range caps.PaperSizes {
		if media.RawName == "" || media.WidthMM == nil || media.HeightMM == nil || p.FullBleed != photoBorderlessMedia(media.RawName) {
			continue
		}
		w, h := *media.WidthMM, *media.HeightMM
		if w > h {
			w, h = h, w
		}
		if math.Abs(w-p.WidthMM) <= 0.15 && math.Abs(h-p.HeightMM) <= 0.15 {
			r.Paper = media.RawName
			return nil
		}
	}
	if p.FullBleed {
		return errors.New("打印机未报告所选尺寸的无边距纸张")
	}
	if p.Paper == "custom" {
		for _, media := range caps.PaperSizes {
			if strings.EqualFold(media.RawName, "Custom") || strings.HasPrefix(strings.ToLower(media.RawName), "custom_min_") {
				r.CustomPaper = &CustomPaper{Width: p.WidthMM, Height: p.HeightMM, Unit: "mm"}
				return nil
			}
		}
	}
	return p.sizeError()
}

func photoMediaTypeNames(kind string) []string {
	switch kind {
	case "plain":
		return []string{"stationery", "plain"}
	case "glossy":
		return []string{"photographic-glossy", "glossy", "gloss", "photo-glossy", "photoglossy"}
	case "matte":
		return []string{"photographic-matte", "matte", "photo-matte", "photomatte"}
	}
	return nil
}

func photoBorderlessMedia(raw string) bool {
	raw = strings.ToLower(raw)
	return strings.HasSuffix(raw, ".borderless") || strings.HasSuffix(raw, "_borderless") || strings.HasSuffix(raw, ".fullbleed") || strings.HasSuffix(raw, "_fullbleed")
}
