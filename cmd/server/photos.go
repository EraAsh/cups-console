package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	maxPhotoBytes   = 12 << 20
	maxPhotoBody    = 36 << 20
	maxPhotoOptions = 8 << 10
	maxPhotoJPEG    = 16 << 20
	maxPhotoPDF     = 32 << 20
	photoTTL        = 30 * time.Minute
)

var (
	photoSlots      = make(chan struct{}, 2)
	errPhotoHEIC    = errors.New("暂不支持 HEIC/HEIF，请转换为 JPG、PNG 或 WebP 后上传")
	errPhotoFormat  = errors.New("仅支持扩展名和内容匹配的 JPG、PNG 或 WebP 照片")
	errPhotoSize    = errors.New("照片上传超限：每张最多 12 MB、请求最多 36 MB，并受站点上传上限限制")
	errPhotoStorage = errors.New("无法保存照片临时文件")
	errPhotoQuota   = errors.New("待打印照片文件已达存储上限，请稍后再试")
)

type preparedPhoto struct {
	Paper     string  `json:"paper"`
	WidthMM   float64 `json:"width_mm"`
	HeightMM  float64 `json:"height_mm"`
	FullBleed bool    `json:"full_bleed"`
	PaperType string  `json:"paper_type,omitempty"`
	Color     string  `json:"color"`
}

type photoSource struct{ path, format string }

func (s *Server) preparePhotos(w http.ResponseWriter, r *http.Request) {
	select {
	case photoSlots <- struct{}{}:
		defer func() { <-photoSlots }()
	default:
		writeError(w, 503, errors.New("照片处理繁忙，请稍后再试"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	root := filepath.Join(s.config.DataDir, "uploads")
	if err := os.MkdirAll(root, 0700); err != nil {
		writeError(w, 500, errPhotoStorage)
		return
	}
	dir, err := os.MkdirTemp(root, ".photo-work-")
	if err != nil {
		writeError(w, 500, errPhotoStorage)
		return
	}
	defer os.RemoveAll(dir)
	limit := min(s.config.MaxUpload, maxPhotoBody)
	if limit <= 0 {
		limit = maxPhotoBody
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit+(64<<10))
	sources, options, err := readPhotoUpload(r, dir, limit)
	if err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case errors.As(err, &maxErr), errors.Is(err, errPhotoSize):
			writeError(w, 413, errPhotoSize)
		case errors.Is(err, errPhotoHEIC), errors.Is(err, errPhotoFormat):
			writeError(w, 415, err)
		case errors.Is(err, errPhotoStorage):
			writeError(w, 500, err)
		default:
			writeError(w, 400, err)
		}
		return
	}
	sheet, err := planPhotoSheet(&options, len(sources))
	if err != nil {
		writeError(w, 400, err)
		return
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		writeError(w, 503, errors.New("照片解码服务不可用"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	images := make([]photoImage, 0, len(sources))
	total := 0
	for _, src := range sources {
		img, err := decodePhoto(ctx, python, src.path, src.format, options)
		if err != nil {
			switch {
			case ctx.Err() != nil:
				writeError(w, 504, errors.New("照片处理超时"))
			case errors.Is(err, errPhotoDecode):
				writeError(w, 400, err)
			default:
				writeError(w, 503, err)
			}
			return
		}
		total += len(img.JPEG)
		if total > maxPhotoPDF {
			writeError(w, 413, errors.New("照片生成的 PDF 超过 32 MB 限制"))
			return
		}
		images = append(images, img)
	}
	id, err := newID()
	if err != nil {
		writeError(w, 500, errPhotoStorage)
		return
	}
	path := filepath.Join(root, id+".photo.pdf")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		writeError(w, 500, errPhotoStorage)
		return
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()
	renderErr := writePhotoPDF(f, sheet, images, options)
	info, statErr := f.Stat()
	closeErr := f.Close()
	if renderErr != nil || statErr != nil || closeErr != nil {
		writeError(w, 500, errPhotoStorage)
		return
	}
	now := nowUTC()
	photo := &preparedPhoto{options.Paper, sheet.WidthMM, sheet.HeightMM, options.FullBleed, options.PaperType, options.Color}
	stored := StoredFile{ID: id, Path: path, Filename: "照片.pdf", Size: info.Size(), ContentType: "application/pdf", UploadedAt: now, ExpiresAt: now.Add(photoTTL), Photo: photo}
	if err := s.files.Add(stored); err != nil {
		if errors.Is(err, errPhotoQuota) {
			writeError(w, 429, err)
			return
		}
		writeError(w, 500, errPhotoStorage)
		return
	}
	keep = true
	preview := "/api/v1/files/" + id + "/preview"
	writeJSON(w, 201, map[string]any{"file_id": id, "expires_at": stored.ExpiresAt, "preview_url": preview, "preview_info_url": preview + "/info", "layout": sheet, "print_options": photo})
}

func readPhotoUpload(r *http.Request, dir string, limit int64) ([]photoSource, PhotoOptions, error) {
	var options PhotoOptions
	var sources []photoSource
	hasOptions := false
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, options, errors.New("照片上传必须使用 multipart/form-data")
	}
	var used int64
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return nil, options, err
			}
			return nil, options, errors.New("照片上传表单损坏")
		}
		switch part.FormName() {
		case "options":
			if hasOptions || part.FileName() != "" {
				return nil, options, errors.New("options 必须是单个 JSON 字段")
			}
			hasOptions = true
			data, err := io.ReadAll(io.LimitReader(part, maxPhotoOptions+1))
			if err != nil {
				return nil, options, err
			}
			d := json.NewDecoder(bytes.NewReader(data))
			d.DisallowUnknownFields()
			var parsed *PhotoOptions
			if len(data) > maxPhotoOptions || d.Decode(&parsed) != nil || parsed == nil || d.Decode(new(any)) != io.EOF {
				return nil, options, errors.New("照片 options JSON 格式错误或包含未知字段")
			}
			options = *parsed
		case "file":
			if len(sources) == 9 {
				return nil, options, errors.New("每次最多上传 9 张照片")
			}
			path := filepath.Join(dir, strconv.Itoa(len(sources)))
			format, n, err := savePhotoSource(part, path, min(limit-used, maxPhotoBytes))
			if err != nil {
				return nil, options, err
			}
			used += n
			sources = append(sources, photoSource{path, format})
		default:
			return nil, options, errors.New("照片上传仅支持 file 和 options 字段")
		}
	}
	return sources, options, nil
}

func savePhotoSource(part *multipart.Part, path string, limit int64) (string, int64, error) {
	ext := strings.ToLower(filepath.Ext(part.FileName()))
	if ext == ".heic" || ext == ".heif" || ext == ".heics" || ext == ".heifs" {
		return "", 0, errPhotoHEIC
	}
	if limit <= 0 {
		return "", 0, errPhotoSize
	}
	head, err := io.ReadAll(io.LimitReader(part, min(512, limit+1)))
	if err != nil {
		return "", 0, err
	}
	if int64(len(head)) > limit {
		return "", 0, errPhotoSize
	}
	if isHEIC(head) {
		return "", 0, errPhotoHEIC
	}
	kind := http.DetectContentType(head)
	formats := map[string]string{"image/png": "PNG", "image/jpeg": "JPEG", "image/webp": "WEBP"}
	format := formats[kind]
	if format == "" || !allowedUpload(ext, kind) {
		return "", 0, errPhotoFormat
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", 0, errPhotoStorage
	}
	n, err := copyLimited(f, io.MultiReader(bytes.NewReader(head), part), limit)
	closeErr := f.Close()
	if errors.Is(err, errUploadTooLarge) {
		return "", 0, errPhotoSize
	}
	if err != nil {
		return "", 0, err
	}
	if closeErr != nil {
		return "", 0, errPhotoStorage
	}
	return format, n, nil
}

func isHEIC(head []byte) bool {
	if len(head) < 12 || string(head[4:8]) != "ftyp" {
		return false
	}
	for i := 8; i+4 <= len(head); i += 4 {
		if i == 12 {
			continue
		}
		switch string(head[i : i+4]) {
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs", "mif1", "msf1":
			return true
		}
	}
	return false
}

// Files in a work directory are never indexed. Reap only stale work directories
// left by an interrupted request, and unindexed output files left by a crash.
func (s *Server) cleanupPhotoOrphans(now time.Time) {
	root := filepath.Join(s.config.DataDir, "uploads")
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		name := entry.Name()
		orphanDir := entry.IsDir() && strings.HasPrefix(name, ".photo-work-")
		id := strings.TrimSuffix(name, ".photo.pdf")
		if !orphanDir && (entry.IsDir() || id == name || !validFileID(id)) {
			continue
		}
		if i, err := entry.Info(); err != nil || now.Sub(i.ModTime()) < time.Hour {
			continue
		}
		if orphanDir {
			_ = os.RemoveAll(filepath.Join(root, name))
			continue
		}
		if _, ok := s.files.Get(id); !ok {
			_ = os.Remove(filepath.Join(root, name))
		}
	}
}

func (p preparedPhoto) sizeError() error {
	return fmt.Errorf("打印机未报告支持 %.2f × %.2f mm 的照片纸张", p.WidthMM, p.HeightMM)
}
