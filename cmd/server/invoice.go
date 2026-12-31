package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed invoice.py
var invoiceEngine string

type invoiceOptions struct {
	Paper     string  `json:"paper"`
	Count     int     `json:"n_up"`
	Margin    float64 `json:"margin"`
	Scale     int     `json:"scale"`
	Landscape bool    `json:"landscape"`
	Center    bool    `json:"center"`
	OCR       bool    `json:"ocr"`
}

func (s *Server) prepareInvoices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, msg string) { writeError(w, status, errors.New(msg)) }
	select {
	case photoSlots <- struct{}{}:
		defer func() { <-photoSlots }()
	default:
		fail(503, "排版繁忙，请稍后再试")
		return
	}
	root := filepath.Join(s.config.DataDir, "uploads")
	os.MkdirAll(root, 0700)
	dir, e := os.MkdirTemp(root, ".photo-work-")
	if e != nil {
		fail(500, "临时目录不可用")
		return
	}
	defer os.RemoveAll(dir)
	lim := min(s.config.MaxUpload, int64(25<<20))
	if lim <= 0 {
		lim = 25 << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, lim+(64<<10))
	mr, e := r.MultipartReader()
	if e != nil {
		fail(400, "请选择文件")
		return
	}
	o := invoiceOptions{Paper: "A4", Count: 1, Scale: 100, Center: true, Margin: 6}
	seen := false
	var files []string
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			fail(400, "上传损坏或过大")
			return
		}
		if p.FormName() == "options" && !seen && p.FileName() == "" {
			seen = true
			b, err := io.ReadAll(io.LimitReader(p, 8193))
			dec := json.NewDecoder(bytes.NewReader(b))
			dec.DisallowUnknownFields()
			if err != nil || len(b) > 8192 || dec.Decode(&o) != nil || dec.Decode(new(any)) != io.EOF {
				fail(400, "排版参数无效")
				return
			}
			continue
		}
		if p.FormName() != "file" || len(files) >= 10 {
			fail(400, "每次最多上传十个发票文件")
			return
		}
		ext := strings.ToLower(filepath.Ext(p.FileName()))
		b, err := io.ReadAll(io.LimitReader(p, lim+1))
		if int64(len(b)) > lim || err != nil {
			fail(413, "发票总大小超限，最多 25 MB")
			return
		}
		lim -= int64(len(b))
		typ := http.DetectContentType(b)
		if !(ext == ".ofd" && bytes.HasPrefix(b, []byte("PK\x03\x04")) || ext == ".pdf" && typ == "application/pdf" || strings.HasPrefix(typ, "image/") && allowedUpload(ext, typ) && typ != "image/gif") {
			fail(415, "仅支持内容匹配的 PDF、OFD、JPG、PNG、WebP")
			return
		}
		name := fmt.Sprintf("source%d%s", len(files), ext)
		if os.WriteFile(filepath.Join(dir, name), b, 0600) != nil {
			fail(500, "保存失败")
			return
		}
		files = append(files, name)
	}
	if len(files) == 0 || !(o.Paper == "A4" && (o.Count == 1 || o.Count == 2) || o.Paper == "A5" && o.Count == 1) || o.Scale < 10 || o.Scale > 100 || o.Margin < 1 || o.Margin > 40 {
		fail(400, "请选择发票并检查纸张、缩放及边距")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
	defer cancel()
	params, _ := json.Marshal(o)
	cmd := exec.CommandContext(ctx, "python3", append([]string{"-P", "-c", invoiceEngine, string(params)}, files...)...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if ctx.Err() != nil {
		fail(504, "排版超时，请拆分文件或关闭文字识别")
		return
	}
	if err != nil {
		fail(422, "解析失败，请检查文件是否加密、超过十页或含不支持的版式。复杂 OFD 请先导出 PDF")
		return
	}
	var result struct {
		Pages int    `json:"pages"`
		Text  string `json:"text"`
	}
	if json.Unmarshal(out, &result) != nil || result.Pages < 1 {
		fail(500, "排版结果无效")
		return
	}
	id, err := newID()
	if err != nil {
		fail(500, "无法生成文件编号")
		return
	}
	path := filepath.Join(root, id+".photo.pdf")
	tmp := filepath.Join(dir, "result.pdf")
	st, err := os.Stat(tmp)
	if err != nil || st.Size() > maxPhotoPDF || os.Chmod(tmp, 0600) != nil || os.Rename(tmp, path) != nil {
		fail(500, "排版文件过大或保存失败")
		return
	}
	now := nowUTC()
	media := &preparedPhoto{Paper: o.Paper, WidthMM: 210, HeightMM: 297, Color: "monochrome"}
	if o.Paper == "A5" {
		media.WidthMM = 148
		media.HeightMM = 210
	}
	if s.files.Add(StoredFile{ID: id, Path: path, Filename: "发票.pdf", Size: st.Size(), ContentType: "application/pdf", UploadedAt: now, ExpiresAt: now.Add(photoTTL), Photo: media}) != nil {
		os.Remove(path)
		fail(429, "临时文件已满，请稍后重试")
		return
	}
	writeJSON(w, 201, map[string]any{"file_id": id, "preview_url": "/api/v1/files/" + id + "/preview", "pages": result.Pages, "ocr_text": result.Text})
}
