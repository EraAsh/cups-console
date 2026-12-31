package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"os/exec"
	"strconv"
)

//go:embed photo_decode.py
var photoDecoder string

var errPhotoDecode = errors.New("照片损坏、不是静态图片或像素尺寸超过限制（最大 2400 万像素，单边 10000 像素）")

type photoImage struct {
	JPEG          []byte
	Width, Height int
}

func decodePhoto(ctx context.Context, python, path, format string, o PhotoOptions) (photoImage, error) {
	c := PhotoRect{Width: 1, Height: 1}
	if o.Crop != nil {
		c = *o.Crop
	}
	args := []string{"-P", "-c", photoDecoder, path, format, strconv.Itoa(o.Rotate), o.Color}
	for _, v := range []float64{c.X, c.Y, c.X + c.Width, c.Y + c.Height} {
		args = append(args, strconv.FormatFloat(v, 'g', -1, 64))
	}
	cmd := exec.CommandContext(ctx, python, args...)
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return photoImage{}, ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 2 {
			return photoImage{}, errPhotoDecode
		}
		return photoImage{}, errors.New("照片解码服务不可用")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || len(data) > maxPhotoJPEG {
		return photoImage{}, errPhotoDecode
	}
	return photoImage{JPEG: data, Width: cfg.Width, Height: cfg.Height}, nil
}

// writePhotoPDF emits one page. JPEGs are normalized ahead of time; only
// fixed PDF syntax, numeric geometry and the JPEG byte streams enter the PDF.
func writePhotoPDF(w io.Writer, sheet photoSheet, imgs []photoImage, o PhotoOptions) error {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offsets := []int{0}
	object := func(body string, stream []byte) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n", len(offsets)-1)
		b.WriteString(body)
		if stream != nil {
			b.WriteString("\nstream\n")
			b.Write(stream)
			b.WriteString("\nendstream")
		}
		b.WriteString("\nendobj\n")
	}
	object("<< /Type /Catalog /Pages 2 0 R /ViewerPreferences << /PrintScaling /None >> >>", nil)
	object("<< /Type /Pages /Count 1 /Kids [3 0 R] >>", nil)
	var refs, draw bytes.Buffer
	for i := range imgs {
		fmt.Fprintf(&refs, " /Im%d %d 0 R", i, i+5)
	}
	object(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.6f %.6f] /Resources << /XObject <<%s >> >> /Contents 4 0 R >>", sheet.WidthMM*ptPerMM, sheet.HeightMM*ptPerMM, refs.String()), nil)
	for i, cell := range sheet.Cells {
		idx := i
		if len(imgs) == 1 {
			idx = 0
		}
		img := imgs[idx]
		p := placePhoto(cell, img.Width, img.Height, o)
		fmt.Fprintf(&draw, "q %.6f %.6f %.6f %.6f re W n %.6f 0 0 %.6f %.6f %.6f cm /Im%d Do Q\n",
			cell.X*ptPerMM, (sheet.HeightMM-cell.Y-cell.Height)*ptPerMM, cell.Width*ptPerMM, cell.Height*ptPerMM,
			p.Width*ptPerMM, p.Height*ptPerMM, p.X*ptPerMM, (sheet.HeightMM-p.Y-p.Height)*ptPerMM, idx)
	}
	object(fmt.Sprintf("<< /Length %d >>", draw.Len()), draw.Bytes())
	for _, img := range imgs {
		object(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>", img.Width, img.Height, len(img.JPEG)), img.JPEG)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	_, err := b.WriteTo(w)
	return err
}
