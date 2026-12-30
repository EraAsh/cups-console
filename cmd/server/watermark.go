package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const defaultWatermarkScript = "/usr/local/lib/cups-console/watermark.py"

func imageExtension(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".bmp", ".webp", ".tif", ".tiff":
		return true
	}
	return false
}

func (s *Server) watermarkScript() string {
	if v := os.Getenv("CUPS_CONSOLE_WATERMARK_SCRIPT"); v != "" {
		return v
	}
	return defaultWatermarkScript
}

// preparePrintFile returns the file to hand to CUPS. Without a watermark the
// original upload is used; with one, a stamped copy is produced in a random
// temporary directory and removed after printing.
func (s *Server) preparePrintFile(parent context.Context, srcPath, filename string, wm *Watermark) (string, func(), error) {
	if wm == nil {
		return srcPath, func() {}, nil
	}
	ext := strings.ToLower(filepath.Ext(filename))
	if ext != ".pdf" && !imageExtension(ext) {
		return "", nil, fmt.Errorf("watermark 不支持 %s 文件，请先转为 PDF 或图片", strings.TrimSuffix(ext, "."))
	}
	tmpRoot := filepath.Join(s.config.DataDir, "tmp")
	if err := os.MkdirAll(tmpRoot, 0700); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(tmpRoot, "wm-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	outExt := ".pdf"
	if ext != ".pdf" {
		outExt = ".png"
	}
	outPath := filepath.Join(dir, "stamped"+outExt)
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	args := []string{
		s.watermarkScript(),
		"--input", srcPath,
		"--output", outPath,
		"--text", wm.Text,
		"--position", defaultWatermarkValue(wm.Position, "center"),
		"--angle", fmt.Sprintf("%d", wm.Angle),
		"--opacity", fmt.Sprintf("%.2f", wm.Opacity),
		"--size", fmt.Sprintf("%d", wm.FontSize),
	}
	cmd := exec.CommandContext(ctx, "python3", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		cleanup()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", nil, errors.New("水印处理超时，请缩小文件或稍后重试")
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", nil, fmt.Errorf("水印处理失败：%s", msg)
	}
	info, statErr := os.Stat(outPath)
	if statErr != nil || info.Size() == 0 {
		cleanup()
		return "", nil, errors.New("水印处理失败：未生成输出文件")
	}
	return outPath, cleanup, nil
}

func defaultWatermarkValue(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
