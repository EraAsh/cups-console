package main

import (
	"archive/zip"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed office.py
var officeScript string
var officeLock = make(chan struct{}, 1)
var officeTypes = map[string]string{"doc": "WordDocument", "xls": "Workbook", "ppt": "PowerPoint Document", "docx": "word/document.xml", "xlsx": "xl/workbook.xml", "pptx": "ppt/presentation.xml"}
var areaSyntax = regexp.MustCompile(`^([A-Z]{1,3})([1-9][0-9]{0,6}):([A-Z]{1,3})([1-9][0-9]{0,6})$`)

type officeOptions struct {
	Area      string
	Direction string
	Fit       bool
}

func validArea(a string) bool {
	if a == "" {
		return true
	}
	m := areaSyntax.FindStringSubmatch(a)
	if m == nil {
		return false
	}
	col := func(x string) int {
		n := 0
		for _, c := range x {
			n = n*26 + int(c-'A'+1)
		}
		return n
	}
	start, _ := strconv.Atoi(m[2])
	end, _ := strconv.Atoi(m[4])
	return col(m[1]) <= col(m[3]) && col(m[3]) <= 16384 && start <= end && end <= 1048576
}
func validOffice(path, ext string) bool {
	if len(ext) == 3 {
		f, e := os.Open(path)
		if e != nil {
			return false
		}
		defer f.Close()
		var h [8]byte
		_, e = io.ReadFull(f, h[:])
		return e == nil && string(h[:]) == "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"
	}
	z, e := zip.OpenReader(path)
	if e != nil {
		return false
	}
	defer z.Close()
	if len(z.File) > 4096 {
		return false
	}
	var total uint64
	main, types := false, false
	for _, x := range z.File {
		if x.UncompressedSize64 > 128<<20 || x.Flags&1 != 0 {
			return false
		}
		total += x.UncompressedSize64
		name := strings.ToLower(x.Name)
		if total > 128<<20 || strings.HasSuffix(name, "vbaproject.bin") || strings.Contains(name, "/externallinks/") {
			return false
		}
		main = main || x.Name == officeTypes[ext]
		types = types || x.Name == "[Content_Types].xml"
	}
	return main && types
}
func runOffice(ctx context.Context, dir, ext string, opt officeOptions) error {
	params, _ := json.Marshal(opt)
	cmd := exec.CommandContext(ctx, "python3", "-P", "-c", officeScript, ext, string(params))
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "SAL_USE_VCLPLUGIN=svp"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
func (s *Server) office(w http.ResponseWriter, r *http.Request, src io.Reader, ext string, size int64) {
	fail := func(n int, msg string) { writeError(w, n, errors.New(msg)) }
	limit := min(s.config.MaxUpload, int64(20<<20))
	if size > limit {
		fail(413, "办公文档最多 20 MB，且不能超过站点限制")
		return
	}
	opt := officeOptions{strings.ToUpper(strings.TrimSpace(r.FormValue("area"))), r.FormValue("direction"), r.FormValue("fit") == "true"}
	if !validArea(opt.Area) || (opt.Direction != "" && opt.Direction != "portrait" && opt.Direction != "landscape") || (!strings.HasPrefix(ext, "xls") && opt != (officeOptions{})) {
		fail(400, "表格打印区域或方向错误，请使用 A1:F30 格式")
		return
	}
	select {
	case officeLock <- struct{}{}:
		defer func() { <-officeLock }()
	default:
		fail(503, "已有文档正在转换，请稍后重试")
		return
	}
	root := filepath.Join(s.config.DataDir, "uploads")
	os.MkdirAll(root, 0700)
	dir, e := os.MkdirTemp(root, ".office-")
	if e != nil {
		fail(500, "临时目录不可用")
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "input."+ext)
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		fail(500, "无法保存文档")
		return
	}
	n, e := io.Copy(f, io.LimitReader(src, limit+1))
	ce := f.Close()
	if n > limit {
		fail(413, "文档超过大小限制")
		return
	}
	if e != nil || ce != nil || !validOffice(path, ext) {
		fail(400, "文档损坏、加密、含宏或格式不匹配，请另存为普通文档")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	if e = runOffice(ctx, dir, ext, opt); e != nil {
		if errors.Is(e, context.DeadlineExceeded) {
			fail(504, "文档转换超时，请拆分后重试")
		} else {
			fail(422, "文档转换失败，请检查文件、打印区域或密码保护")
		}
		return
	}
	pdf := filepath.Join(dir, "output.pdf")
	pages, _, _, _, e := pdfInfo(ctx, pdf)
	if e != nil || pages < 1 {
		fail(422, "无法读取转换后的文档")
		return
	}
	if pages > maxPreviewPages {
		fail(413, "文档超过 200 页，请拆分后上传")
		return
	}
	id, e := newID()
	dest := filepath.Join(root, id+".pdf")
	info, err := os.Stat(pdf)
	if e != nil || err != nil || info.Size() > 64<<20 || os.Chmod(pdf, 0600) != nil || os.Rename(pdf, dest) != nil {
		fail(500, "无法保存转换结果或文件过大")
		return
	}
	now := nowUTC()
	file := StoredFile{ID: id, Path: dest, Filename: "办公文档.pdf", ContentType: "application/pdf", Size: info.Size(), UploadedAt: now, ExpiresAt: now.Add(30 * time.Minute)}
	if s.files.Add(file) != nil {
		os.Remove(dest)
		fail(500, "保存文档索引失败")
		return
	}
	file.Path = ""
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 201, file)
}
