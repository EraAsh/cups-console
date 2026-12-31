package main

import (
	"errors"
	"fmt"
	"math"
)

// PhotoOptions describes a single sheet. Crop coordinates are normalized to the
// EXIF-oriented source, before the explicit clockwise rotation. Scale is a
// percentage of the fit/fill result, anchored at the center of each cell.
type PhotoOptions struct {
	Paper        string       `json:"paper"`
	CustomPaper  *CustomPaper `json:"custom_paper,omitempty"`
	NUp          int          `json:"n_up"`
	Crop         *PhotoRect   `json:"crop,omitempty"`
	Rotate       int          `json:"rotate"`
	Fit          string       `json:"fit"`
	ScalePercent int          `json:"scale_percent"`
	Margins      *Margins     `json:"margins,omitempty"`
	FullBleed    bool         `json:"full_bleed"`
	PaperType    string       `json:"paper_type,omitempty"`
	Color        string       `json:"color,omitempty"`
}

// PhotoRect uses a top-left origin; units depend on the caller (fraction or mm).
type PhotoRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type photoSheet struct {
	WidthMM  float64     `json:"width_mm"`
	HeightMM float64     `json:"height_mm"`
	Cells    []PhotoRect `json:"cells"`
}

func photoPaperSize(o PhotoOptions) (float64, float64, error) {
	if o.Paper == "custom" {
		if o.CustomPaper == nil {
			return 0, 0, errors.New("缺少自定义纸张尺寸")
		}
		return CustomPaperSizeMM(*o.CustomPaper)
	}
	if o.CustomPaper != nil {
		return 0, 0, errors.New("自定义尺寸只能用于 custom 纸张")
	}
	// Conventional photo sizes, named by the long edge in inches.
	switch o.Paper {
	case "3":
		return 2 * mmPerInch, 3 * mmPerInch, nil
	case "4":
		return 3 * mmPerInch, 4 * mmPerInch, nil
	case "5":
		return 3.5 * mmPerInch, 5 * mmPerInch, nil
	case "6":
		return 4 * mmPerInch, 6 * mmPerInch, nil
	case "7":
		return 5 * mmPerInch, 7 * mmPerInch, nil
	case "8":
		return 6 * mmPerInch, 8 * mmPerInch, nil
	case "A4":
		return 210, 297, nil
	case "A5":
		return 148, 210, nil
	default:
		return 0, 0, errors.New("照片纸张仅支持 3–8 英寸、A4、A5 或 custom")
	}
}

func planPhotoSheet(o *PhotoOptions, count int) (photoSheet, error) {
	if o.Paper == "" {
		o.Paper = "6"
	}
	w, h, err := photoPaperSize(*o)
	if err != nil {
		return photoSheet{}, err
	}
	if o.NUp == 0 {
		o.NUp = 1
	}
	cols, rows := 1, 1
	switch o.NUp {
	case 1:
	case 2:
		rows = 2
	case 4:
		cols, rows = 2, 2
	case 6:
		cols, rows = 2, 3
	case 9:
		cols, rows = 3, 3
	default:
		return photoSheet{}, errors.New("拼版仅支持 1、2、4、6 或 9 张")
	}
	if count < 1 || (count != 1 && count > o.NUp) {
		return photoSheet{}, errors.New("照片数量必须在 1 到拼版格数之间")
	}
	if o.Fit == "" {
		o.Fit = "fit"
		if o.FullBleed {
			o.Fit = "fill"
		}
	}
	if o.Fit != "fit" && o.Fit != "fill" {
		return photoSheet{}, errors.New("fit 仅支持 fit 或 fill")
	}
	if o.ScalePercent == 0 {
		o.ScalePercent = 100
	}
	if o.ScalePercent < 10 || o.ScalePercent > 400 {
		return photoSheet{}, errors.New("照片缩放必须在 10% 到 400% 之间")
	}
	switch o.Rotate {
	case 0, 90, 180, 270:
	default:
		return photoSheet{}, errors.New("照片旋转仅支持 0、90、180 或 270 度")
	}
	if c := o.Crop; c != nil && (c.X < 0 || c.Y < 0 || c.Width <= 0 || c.Height <= 0 || c.X+c.Width > 1 || c.Y+c.Height > 1) {
		return photoSheet{}, errors.New("裁剪区域必须位于照片内，坐标和尺寸使用 0 到 1 的比例")
	}
	if o.Color == "" {
		o.Color = "monochrome"
	}
	if o.Color != "monochrome" && o.Color != "color" {
		return photoSheet{}, errors.New("照片颜色仅支持 monochrome 或 color")
	}
	if o.PaperType == "gloss" {
		o.PaperType = "glossy"
	}
	switch o.PaperType {
	case "", "plain", "glossy", "matte":
	default:
		return photoSheet{}, errors.New("照片纸张类型仅支持 plain、gloss 或 matte")
	}
	if o.Margins == nil && !o.FullBleed {
		o.Margins = &Margins{Top: 5, Right: 5, Bottom: 5, Left: 5}
	}
	l, t, r, b, err := marginsMM(o.Margins)
	if err != nil {
		return photoSheet{}, err
	}
	if o.FullBleed {
		if !marginsAreZero(l, t, r, b) || o.Fit != "fill" || o.ScalePercent < 100 || (count != 1 && count != o.NUp) {
			return photoSheet{}, errors.New("全出血需要零边距、填满整页、至少 100% 缩放且填满所有拼版格")
		}
	} else if marginsAreZero(l, t, r, b) {
		return photoSheet{}, errors.New("零边距必须启用全出血")
	}
	cw, ch := (w-l-r)/float64(cols), (h-t-b)/float64(rows)
	if cw < 1 || ch < 1 {
		return photoSheet{}, errors.New("边距过大，照片拼版格至少需要 1 mm")
	}
	n := count
	if count == 1 {
		n = o.NUp
	}
	sheet := photoSheet{WidthMM: w, HeightMM: h, Cells: make([]PhotoRect, 0, n)}
	for i := 0; i < n; i++ {
		sheet.Cells = append(sheet.Cells, PhotoRect{X: l + float64(i%cols)*cw, Y: t + float64(i/cols)*ch, Width: cw, Height: ch})
	}
	return sheet, nil
}

func placePhoto(cell PhotoRect, width, height int, opts PhotoOptions) PhotoRect {
	xScale, yScale := cell.Width/float64(width), cell.Height/float64(height)
	scale := math.Min(xScale, yScale)
	if opts.Fit == "fill" {
		scale = math.Max(xScale, yScale)
	}
	w, h := float64(width)*scale*float64(opts.ScalePercent)/100, float64(height)*scale*float64(opts.ScalePercent)/100
	return PhotoRect{X: cell.X + (cell.Width-w)/2, Y: cell.Y + (cell.Height-h)/2, Width: w, Height: h}
}

func (s photoSheet) String() string { return fmt.Sprintf("%.3fx%.3f mm", s.WidthMM, s.HeightMM) }
