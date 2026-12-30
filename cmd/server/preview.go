package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxPreviewPages = 200
	previewTimeout  = 8 * time.Second
	previewMaxWidth = 1000
)

type PreviewInfo struct {
	Kind       string        `json:"kind"`
	Pages      int           `json:"pages"`
	PageWidth  float64       `json:"page_width_mm,omitempty"`
	PageHeight float64       `json:"page_height_mm,omitempty"`
	WidthPX    int           `json:"width_px,omitempty"`
	HeightPX   int           `json:"height_px,omitempty"`
	PreviewMax int           `json:"max_preview_pages"`
	PagesList  []PreviewPage `json:"page_sizes,omitempty"`
}

type PreviewPage struct {
	WidthMM  float64 `json:"width_mm"`
	HeightMM float64 `json:"height_mm"`
}

func fileFromPreviewPath(path string) (string, string, bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 5 || parts[0] != "api" || parts[1] != "v1" || parts[2] != "files" {
		return "", "", false
	}
	if !validFileID(parts[3]) || parts[4] != "preview" {
		return "", "", false
	}
	rest := ""
	if len(parts) == 6 {
		rest = parts[5]
	}
	if len(parts) > 6 {
		return "", "", false
	}
	return parts[3], rest, true
}

func (s *Server) previewFile(w http.ResponseWriter, r *http.Request) (StoredFile, bool) {
	id, _, ok := fileFromPreviewPath(r.URL.Path)
	if !ok {
		writeError(w, http.StatusBadRequest, errors.New("预览路径无效"))
		return StoredFile{}, false
	}
	file, exists := s.files.Get(id)
	if !exists || (!file.ExpiresAt.IsZero() && nowUTC().After(file.ExpiresAt)) || !safeUploadPath(s.config.DataDir, file.Path) {
		writeError(w, http.StatusNotFound, errors.New("文件不存在或已过期"))
		return StoredFile{}, false
	}
	if _, err := os.Stat(file.Path); err != nil {
		writeError(w, http.StatusNotFound, errors.New("文件已清理"))
		return StoredFile{}, false
	}
	return file, true
}

func isPDF(file StoredFile) bool {
	return strings.EqualFold(filepath.Ext(file.Filename), ".pdf") || strings.Contains(file.ContentType, "pdf")
}

func pdfInfo(ctx context.Context, path string) (pages int, widthMM, heightMM float64, pageSizes []PreviewPage, err error) {
	ctx, cancel := context.WithTimeout(ctx, previewTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pdfinfo", "-f", "1", "-l", strconv.Itoa(maxPreviewPages), path).Output()
	if err != nil {
		return 0, 0, 0, nil, errors.New("PDF 解析失败或超时")
	}
	text := string(out)
	pagesRe := regexp.MustCompile(`(?m)^Pages:\s+(\d+)`)
	if m := pagesRe.FindStringSubmatch(text); len(m) == 2 {
		pages, _ = strconv.Atoi(m[1])
	}
	if pages == 0 {
		return 0, 0, 0, nil, errors.New("PDF 没有页面")
	}
	sizeRe := regexp.MustCompile(`(?m)^Page\s+(\d+)\s+size:\s+([0-9.]+)\s+x\s+([0-9.]+)\s+pts`)
	for _, m := range sizeRe.FindAllStringSubmatch(text, -1) {
		w, _ := strconv.ParseFloat(m[2], 64)
		h, _ := strconv.ParseFloat(m[3], 64)
		wmm := w * 25.4 / 72
		hmm := h * 25.4 / 72
		if len(pageSizes) < maxPreviewPages {
			pageSizes = append(pageSizes, PreviewPage{WidthMM: round1(wmm), HeightMM: round1(hmm)})
		}
	}
	if len(pageSizes) > 0 {
		widthMM = pageSizes[0].WidthMM
		heightMM = pageSizes[0].HeightMM
	}
	return pages, widthMM, heightMM, pageSizes, nil
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

func imageDimensions(path string) (int, int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func (s *Server) previewInfo(w http.ResponseWriter, r *http.Request) {
	file, ok := s.previewFile(w, r)
	if !ok {
		return
	}
	info := PreviewInfo{PreviewMax: maxPreviewPages}
	if isPDF(file) {
		pages, pageW, pageH, sizes, err := pdfInfo(r.Context(), file.Path)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if pages > maxPreviewPages {
			pages = maxPreviewPages
		}
		info.Kind = "pdf"
		info.Pages = pages
		info.PageWidth = pageW
		info.PageHeight = pageH
		info.PagesList = sizes
	} else {
		wpx, hpx := imageDimensions(file.Path)
		info.Kind = "image"
		info.Pages = 1
		info.WidthPX = wpx
		info.HeightPX = hpx
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": map[string]any{"id": file.ID, "filename": file.Filename, "content_type": file.ContentType, "size": file.Size}, "preview": info})
}

func (s *Server) previewPage(w http.ResponseWriter, r *http.Request) {
	file, ok := s.previewFile(w, r)
	if !ok {
		return
	}
	if !isPDF(file) {
		data, err := os.ReadFile(file.Path)
		if err != nil {
			writeError(w, http.StatusNotFound, errors.New("文件已清理"))
			return
		}
		w.Header().Set("Content-Type", file.ContentType)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	if page > maxPreviewPages {
		writeError(w, http.StatusBadRequest, fmt.Errorf("页码超出预览上限 %d", maxPreviewPages))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
	defer cancel()
	tmpRoot := filepath.Join(s.config.DataDir, "tmp")
	if err := os.MkdirAll(tmpRoot, 0700); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	dir, err := os.MkdirTemp(tmpRoot, "pv-")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	defer os.RemoveAll(dir)
	prefix := filepath.Join(dir, "page")
	cmd := exec.CommandContext(ctx, "pdftoppm", "-f", strconv.Itoa(page), "-l", strconv.Itoa(page), "-scale-to", strconv.Itoa(previewMaxWidth), "-png", "-singlefile", file.Path, prefix)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			writeError(w, http.StatusGatewayTimeout, errors.New("预览渲染超时"))
			return
		}
		writeError(w, http.StatusBadGateway, errors.New("预览渲染失败"))
		return
	}
	data, err := os.ReadFile(prefix + ".png")
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("预览渲染结果缺失"))
		return
	}
	for _, leftover := range []string{prefix + ".png"} {
		_ = os.Remove(leftover)
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
