package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	scanTTL       = 2 * time.Hour
	scanMaxPages  = 50
	scanMaxBytes  = 80 << 20
	esclNamespace = "http://schemas.hp.com/imaging/escl/2011/05/03"
	pwgNamespace  = "http://www.pwg.org/schemas/2010/12/sm"
)

type ScannerCapabilities struct {
	Source        string   `json:"source"`
	Flatbed       *bool    `json:"flatbed,omitempty"`
	ADF           *bool    `json:"adf,omitempty"`
	Duplex        *bool    `json:"duplex,omitempty"`
	ColorModes    []string `json:"color_modes,omitempty"`
	Resolutions   []int    `json:"resolutions,omitempty"`
	MaxWidthMM    float64  `json:"max_width_mm,omitempty"`
	MaxHeightMM   float64  `json:"max_height_mm,omitempty"`
	PaperSizes    []string `json:"paper_sizes,omitempty"`
	OutputFormats []string `json:"output_formats,omitempty"`
	Unknown       bool     `json:"unknown,omitempty"`
	Note          string   `json:"note,omitempty"`
}

type ScannerInfo struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Model        string              `json:"model"`
	Connection   string              `json:"connection"`
	Online       bool                `json:"online"`
	Capabilities ScannerCapabilities `json:"capabilities"`
	Error        string              `json:"error,omitempty"`
}

type ScanParams struct {
	Scanner          string      `json:"scanner"`
	Source           string      `json:"source"`
	Mode             string      `json:"mode"`
	Resolution       int         `json:"resolution"`
	Paper            string      `json:"paper"`
	Format           string      `json:"format"`
	Duplex           bool        `json:"duplex"`
	BlankPageRemoval bool        `json:"blank_page_removal"`
	AutoCrop         bool        `json:"auto_crop"`
	AutoRotate       bool        `json:"auto_rotate"`
	Enhance          bool        `json:"enhance"`
	Region           *ScanRegion `json:"region,omitempty"`
}

type ScanRegion struct {
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	WidthMM  float64 `json:"width_mm"`
	HeightMM float64 `json:"height_mm"`
}

type ScanJob struct {
	ID        string     `json:"id"`
	Scanner   string     `json:"scanner"`
	Params    ScanParams `json:"params"`
	Status    string     `json:"status"`
	Progress  int        `json:"progress"`
	Pages     []string   `json:"pages,omitempty"`
	PDFReady  bool       `json:"pdf_ready"`
	Error     string     `json:"error,omitempty"`
	OCRText   string     `json:"ocr_text,omitempty"`
	OCRReady  bool       `json:"ocr_ready"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	ExpiresAt time.Time  `json:"expires_at"`

	cancel context.CancelFunc `json:"-"`
}

type scanJobState struct {
	mu   sync.Mutex
	jobs map[string]*ScanJob
	dir  string
}

func (s *Server) scanRoot() string { return filepath.Join(s.config.DataDir, "scans") }

func (s *Server) scanDir(id string) string { return filepath.Join(s.scanRoot(), id) }

func (s *Server) initScans() {
	s.scanJobs = &scanJobState{jobs: map[string]*ScanJob{}, dir: s.scanRoot()}
}

func (s *Server) purgeScans() {
	_ = os.RemoveAll(s.scanRoot())
	_ = os.MkdirAll(s.scanRoot(), 0700)
}

func (s *Server) cleanupScans(now time.Time) {
	s.scanJobs.mu.Lock()
	defer s.scanJobs.mu.Unlock()
	for id, job := range s.scanJobs.jobs {
		if now.After(job.ExpiresAt) {
			_ = os.RemoveAll(s.scanDir(id))
			delete(s.scanJobs.jobs, id)
		}
	}
	if entries, err := os.ReadDir(s.scanRoot()); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			s.scanJobs.mu.Lock()
			_, known := s.scanJobs.jobs[e.Name()]
			s.scanJobs.mu.Unlock()
			if !known {
				_ = os.RemoveAll(filepath.Join(s.scanRoot(), e.Name()))
			}
		}
	}
}

func (s *Server) scanKit() string {
	if v := os.Getenv("CUPS_CONSOLE_SCANKIT"); v != "" {
		return v
	}
	return "/usr/local/lib/cups-console/scan_kit.py"
}

func (s *Server) runScanKit(parent context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", append([]string{s.scanKit()}, args...)...)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("扫描后处理失败：%s", msg)
	}
	return strings.TrimSpace(out.String()), nil
}

// ---------- eSCL discovery and protocol ----------

func esclTargets() []string {
	var out []string
	for _, raw := range strings.Split(os.Getenv("CUPS_CONSOLE_ESCL_TARGETS"), ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
			raw = "http://" + raw
		}
		out = append(out, strings.TrimSuffix(raw, "/"))
	}
	return out
}

func fetchESCLCapabilities(ctx context.Context, base string) (ScannerCapabilities, string, error) {
	client := &http.Client{Timeout: 6 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/eSCL/ScannerCapabilities", nil)
	if err != nil {
		return ScannerCapabilities{}, "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return ScannerCapabilities{}, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ScannerCapabilities{}, "", fmt.Errorf("eSCL 返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ScannerCapabilities{}, "", err
	}
	caps := parseESCLCapabilities(string(body))
	caps.Source = "escl"
	caps.OutputFormats = []string{"jpg", "png", "pdf"}
	model := firstXMLText(string(body), "MakeAndModel")
	return caps, model, nil
}

func firstXMLText(xml, tag string) string {
	re := regexp.MustCompile(`(?s)<(?:[a-zA-Z0-9]+:)?` + tag + `[^>]*>(.*?)</(?:[a-zA-Z0-9]+:)?` + tag + `>`)
	m := re.FindStringSubmatch(xml)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(stripTags(m[1]))
}

func stripTags(s string) string {
	re := regexp.MustCompile(`<[^>]*>`)
	return re.ReplaceAllString(s, "")
}

func parseESCLCapabilities(xml string) ScannerCapabilities {
	caps := ScannerCapabilities{Unknown: true}
	boolOf := func(tag string) *bool {
		if v := firstXMLText(xml, tag); v != "" {
			b := strings.EqualFold(v, "true")
			return &b
		}
		return nil
	}
	platen := regexp.MustCompile(`(?i)<[^>]*>?\s*Platen\b`).MatchString(xml) || strings.Contains(xml, "Platen")
	adf := regexp.MustCompile(`(?is)<(?:[a-zA-Z0-9]+:)?Adf[^>]*>`).MatchString(xml)
	if platen || adf {
		f, a := platen, adf
		caps.Flatbed, caps.ADF = &f, &a
		caps.Unknown = false
	}
	if d := boolOf("Duplex"); d != nil {
		caps.Duplex = d
	} else if adf {
		no := false
		caps.Duplex = &no
	}
	if m := regexp.MustCompile(`(?i)<(?:[a-zA-Z0-9]+:)?ColorMode[^>]*>([^<]+)<`).FindAllStringSubmatch(xml, -1); len(m) > 0 {
		seen := map[string]bool{}
		for _, x := range m {
			v := strings.TrimSpace(x[1])
			if v != "" && !seen[v] {
				seen[v] = true
				caps.ColorModes = append(caps.ColorModes, v)
			}
		}
	}
	if m := regexp.MustCompile(`(?i)<(?:[a-zA-Z0-9]+:)?XResolution[^>]*>(\d+)<`).FindAllStringSubmatch(xml, -1); len(m) > 0 {
		seen := map[int]bool{}
		for _, x := range m {
			v, _ := strconv.Atoi(x[1])
			if v > 0 && !seen[v] {
				seen[v] = true
				caps.Resolutions = append(caps.Resolutions, v)
			}
		}
	}
	if w := firstXMLText(xml, "MaxWidth"); w != "" {
		if v, err := strconv.ParseFloat(w, 64); err == nil {
			caps.MaxWidthMM = roundTo(v*25.4/300, 1) // eSCL: 1/300 inch units
		}
	}
	if h := firstXMLText(xml, "MaxHeight"); h != "" {
		if v, err := strconv.ParseFloat(h, 64); err == nil {
			caps.MaxHeightMM = roundTo(v*25.4/300, 1)
		}
	}
	if len(caps.Resolutions) > 0 || len(caps.ColorModes) > 0 {
		caps.Unknown = false
	}
	return caps
}

func (s *Server) discoverScanners(ctx context.Context) []ScannerInfo {
	results := []ScannerInfo{}
	seen := map[string]bool{}
	for _, target := range esclTargets() {
		caps, model, err := fetchESCLCapabilities(ctx, target)
		id := "escl:" + strings.TrimPrefix(strings.TrimPrefix(target, "http://"), "https://")
		info := ScannerInfo{ID: id, Connection: "escl", Online: err == nil}
		if err == nil {
			name := model
			if name == "" {
				name = target
			}
			info.Name = name
			info.Model = model
			info.Capabilities = caps
		} else {
			info.Name = target
			info.Error = err.Error()
		}
		seen[id] = true
		results = append(results, info)
	}
	// SANE: scanimage -L
	if path, err := exec.LookPath("scanimage"); err == nil {
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		out, _ := exec.CommandContext(cctx, "scanimage", "-L").Output()
		cancel()
		devRe := regexp.MustCompile("device `([^']+)' is a (.*)$")
		for _, line := range strings.Split(string(out), "\n") {
			m := devRe.FindStringSubmatch(strings.TrimSpace(line))
			if len(m) != 3 {
				continue
			}
			id := "sane:" + m[1]
			if seen[id] {
				continue
			}
			conn := "sane"
			if strings.HasPrefix(m[1], "escl:") {
				conn = "escl"
			} else if strings.HasPrefix(m[1], "airscan:") {
				conn = "airscan"
			}
			info := ScannerInfo{ID: id, Name: m[2], Model: m[2], Connection: conn, Online: true}
			info.Capabilities = saneCapabilities(ctx, m[1], path)
			seen[id] = true
			results = append(results, info)
		}
	}
	return results
}

func saneCapabilities(parent context.Context, device, bin string) ScannerCapabilities {
	caps := ScannerCapabilities{Source: "sane", Unknown: true}
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-d", device, "--help").CombinedOutput()
	if err != nil && len(out) == 0 {
		return caps
	}
	text := string(out)
	// 也尝试 -A 的选项列表（以 --source 的可能值等形式出现）
	if !strings.Contains(text, "--resolution") {
		if outA, errA := exec.CommandContext(ctx, bin, "-d", device, "-A").CombinedOutput(); errA == nil {
			text += "\n" + string(outA)
		}
	}
	if m := regexp.MustCompile(`--resolution[^\n]*`).FindString(text); m != "" {
		for _, f := range regexp.MustCompile(`\d+`).FindAllString(m, -1) {
			if v, err := strconv.Atoi(f); err == nil && v >= 50 && v <= 2400 {
				caps.Resolutions = append(caps.Resolutions, v)
			}
		}
	}
	if m := regexp.MustCompile(`(?i)--mode[^\n]*\|[^\n]*`).FindString(text); m != "" {
		for _, part := range strings.FieldsFunc(m, func(r rune) bool { return r == '|' || r == ' ' || r == '(' || r == ')' || r == ',' }) {
			switch {
			case strings.EqualFold(part, "Color"):
				caps.ColorModes = append(caps.ColorModes, "Color")
			case strings.EqualFold(part, "Gray"), strings.EqualFold(part, "GrayScale"):
				caps.ColorModes = append(caps.ColorModes, "Gray")
			case strings.EqualFold(part, "Lineart"), strings.EqualFold(part, "Binary"):
				caps.ColorModes = append(caps.ColorModes, "Lineart")
			}
		}
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "--source") {
		if strings.Contains(lower, "flatbed") {
			yes := true
			caps.Flatbed = &yes
		}
		if strings.Contains(lower, "adf") || strings.Contains(lower, "document feeder") {
			yes := true
			caps.ADF = &yes
			no := strings.Contains(lower, "duplex") == false && false
			caps.Duplex = &no
			if strings.Contains(lower, "duplex") {
				yes := true
				caps.Duplex = &yes
			}
		}
	}
	if len(caps.Resolutions) > 0 || caps.Flatbed != nil || caps.ADF != nil {
		caps.Unknown = false
	} else {
		caps.Note = "设备未返回可解析的能力"
	}
	return caps
}

func (s *Server) findScanner(ctx context.Context, id string) (ScannerInfo, error) {
	for _, info := range s.discoverScanners(ctx) {
		if info.ID == id {
			if !info.Online {
				return info, fmt.Errorf("扫描仪离线：%s", info.Error)
			}
			return info, nil
		}
	}
	return ScannerInfo{}, errors.New("扫描仪不存在或已离线")
}

// runESCLScan runs an eSCL scan job and returns page image bytes.
func (s *Server) runESCLScan(ctx context.Context, base string, p ScanParams) ([][]byte, error) {
	client := &http.Client{Timeout: 60 * time.Second}
	format := "image/jpeg"
	if p.Format == "png" {
		format = "image/png"
	}
	mode := "RGB24"
	switch p.Mode {
	case "gray":
		mode = "Grayscale8"
	case "bw":
		mode = "BlackAndWhite1"
	}
	source := "Platen"
	if p.Source == "adf" {
		source = "Feeder"
	}
	width, height := 210*300/25.4, 297*300/25.4 // A4 in 1/300 inch
	if p.Paper != "" {
		if p.Paper == "a5" {
			width, height = 148*300/25.4, 210*300/25.4
		}
	}
	if p.Region != nil && p.Region.WidthMM > 0 && p.Region.HeightMM > 0 {
		width, height = p.Region.WidthMM*300/25.4, p.Region.HeightMM*300/25.4
	}
	settings := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<scan:ScanSettings xmlns:scan="%s" xmlns:pwg="%s">
<scan:Version>2.0</scan:Version>
<scan:Intent>Document</scan:Intent>
<pwg:ScanRegions><pwg:ScanRegion><pwg:XOffset>0</pwg:XOffset><pwg:YOffset>0</pwg:YOffset><pwg:Width>%.0f</pwg:Width><pwg:Height>%.0f</pwg:Height><pwg:ContentRegionUnits>escl:ThreeHundredthsOfInches</pwg:ContentRegionUnits></pwg:ScanRegion></pwg:ScanRegions>
<pwg:DocumentFormat>%s</pwg:DocumentFormat>
<pwg:ColorMode>%s</pwg:ColorMode>
<pwg:XResolution>%d</pwg:XResolution><pwg:YResolution>%d</pwg:YResolution>
<scan:InputSource>%s</scan:InputSource>
<pwg:Duplex>%t</pwg:Duplex>
</scan:ScanSettings>`, esclNamespace, pwgNamespace, width, height, format, mode, p.Resolution, p.Resolution, source, p.Duplex && p.Source == "adf")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/eSCL/ScanJobs", strings.NewReader(settings))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("eSCL 扫描请求失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("eSCL 启动扫描失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	location := resp.Header.Get("Location")
	if location == "" {
		return nil, errors.New("eSCL 未返回扫描任务地址")
	}
	if !strings.HasPrefix(location, "http") {
		location = base + location
	}
	// 双面模式每张纸返回前后两页，按 4x 上限保护
	maxPages := 1
	if p.Source == "adf" {
		maxPages = scanMaxPages
		if p.Duplex {
			maxPages *= 2
		}
	}
	pages := [][]byte{}
	for i := 0; i < maxPages; i++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, location+"/NextDocument", nil)
		if err != nil {
			return pages, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return pages, fmt.Errorf("获取扫描页失败：%w", err)
		}
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent {
			resp.Body.Close()
			break
		}
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			resp.Body.Close()
			return pages, fmt.Errorf("获取扫描页失败（HTTP %d）：%s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, scanMaxBytes))
		resp.Body.Close()
		if err != nil {
			return pages, err
		}
		if len(data) > 0 {
			pages = append(pages, data)
		}
	}
	if len(pages) == 0 {
		return nil, errors.New("扫描仪没有返回任何页面（可能是平板无纸或 ADF 无纸/卡纸）")
	}
	return pages, nil
}

// runSANEScan uses scanimage; writes pages into dir and returns filenames.
func (s *Server) runSANEScan(ctx context.Context, device, dir string, p ScanParams) ([]string, error) {
	bin, err := exec.LookPath("scanimage")
	if err != nil {
		return nil, errors.New("系统未安装 SANE（scanimage），无法使用 SANE 扫描仪")
	}
	mode := saneModeName(p.Mode)
	source := "Flatbed"
	if p.Source == "adf" {
		source = "ADF"
	}
	args := []string{"-d", device, "--format=png", "--resolution", strconv.Itoa(p.Resolution), "--mode", mode, "--source", source}
	if p.Source == "adf" {
		args = append(args, "--batch="+filepath.Join(dir, "page-%04d.png"))
	} else {
		args = append(args, "-o", filepath.Join(dir, "page-0001.png"))
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if ctx.Err() != nil {
			return nil, errors.New("扫描已取消")
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, withUSBLPHint(fmt.Errorf("SANE 扫描失败：%s", msg))
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "page-*.png"))
	if len(matches) == 0 {
		return nil, withUSBLPHint(errors.New("SANE 未生成扫描页面（可能无纸、卡纸或盖板未关）"))
	}
	return matches, nil
}

// saneModeName maps console mode names to brscan4 native --mode strings.
func saneModeName(mode string) string {
	switch mode {
	case "gray":
		return "Gray"
	case "bw":
		return "Black & White"
	default:
		return "24bit Color"
	}
}

// ---------- scan job lifecycle ----------

func validateScanParams(p *ScanParams) error {
	if p.Source == "" {
		p.Source = "flatbed"
	}
	if p.Source != "flatbed" && p.Source != "adf" {
		return errors.New("source 只能是 flatbed 或 adf")
	}
	if p.Mode == "" {
		p.Mode = "color"
	}
	switch p.Mode {
	case "color", "gray", "bw":
	default:
		return errors.New("mode 只能是 color、gray 或 bw")
	}
	if p.Resolution == 0 {
		p.Resolution = 300
	}
	if p.Resolution < 75 || p.Resolution > 1200 {
		return fmt.Errorf("resolution 必须在 75 到 1200 dpi 之间")
	}
	if p.Paper == "" {
		p.Paper = "a4"
	}
	switch p.Paper {
	case "a4", "a5", "idcard", "custom":
	default:
		return errors.New("paper 只能是 a4、a5、idcard 或 custom")
	}
	if p.Paper == "custom" && (p.Region == nil || p.Region.WidthMM <= 0 || p.Region.HeightMM <= 0) {
		return errors.New("paper=custom 时必须提供 region.width_mm 与 region.height_mm")
	}
	if p.Region != nil && (p.Region.WidthMM < 10 || p.Region.HeightMM < 10 || p.Region.WidthMM > 400 || p.Region.HeightMM > 600) {
		return errors.New("region 尺寸必须在 10–400 mm × 10–600 mm 之间")
	}
	if p.Format == "" {
		p.Format = "pdf"
	}
	switch p.Format {
	case "pdf", "jpg", "png":
	default:
		return errors.New("format 只能是 pdf、jpg 或 png")
	}
	if p.Duplex && p.Source != "adf" {
		return errors.New("duplex 仅支持 ADF 来源")
	}
	return nil
}

func (s *Server) startScanJob(parent context.Context, p ScanParams, info ScannerInfo) (*ScanJob, error) {
	id, err := newID()
	if err != nil {
		return nil, err
	}
	now := nowUTC()
	job := &ScanJob{ID: id, Scanner: p.Scanner, Params: p, Status: "queued", CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(scanTTL)}
	dir := s.scanDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	job.cancel = cancel
	s.scanJobs.mu.Lock()
	s.scanJobs.jobs[id] = job
	s.scanJobs.mu.Unlock()
	go s.runScanJob(ctx, job, info, dir)
	return job, nil
}

func (s *Server) updateScanJob(id string, fn func(*ScanJob)) {
	s.scanJobs.mu.Lock()
	defer s.scanJobs.mu.Unlock()
	if job, ok := s.scanJobs.jobs[id]; ok {
		fn(job)
		job.UpdatedAt = nowUTC()
	}
}

func (s *Server) runScanJob(ctx context.Context, job *ScanJob, info ScannerInfo, dir string) {
	fail := func(err error) {
		s.updateScanJob(job.ID, func(j *ScanJob) {
			j.Status = "failed"
			j.Error = err.Error()
		})
	}
	s.updateScanJob(job.ID, func(j *ScanJob) { j.Status = "scanning"; j.Progress = 10 })
	var pages [][]byte
	var err error
	device := strings.TrimPrefix(info.ID, "sane:")
	switch info.Connection {
	case "escl", "airscan":
		base := info.ID
		if info.Connection == "airscan" {
			base = "http://" + strings.TrimPrefix(device, "escl:http://")
		} else {
			base = strings.TrimPrefix(strings.TrimPrefix(info.ID, "escl:"), "sane:")
			if !strings.HasPrefix(base, "http") {
				base = "http://" + base
			}
		}
		pages, err = s.runESCLScan(ctx, base, job.Params)
		if err == nil {
			ext := ".jpg"
			if job.Params.Format == "png" {
				ext = ".png"
			}
			for i, data := range pages {
				name := fmt.Sprintf("page-%04d%s", i+1, ext)
				if werr := os.WriteFile(filepath.Join(dir, name), data, 0600); werr != nil {
					fail(werr)
					return
				}
			}
		}
	default:
		var files []string
		files, err = s.runSANEScan(ctx, device, dir, job.Params)
		if err == nil {
			for _, f := range files {
				data, rerr := os.ReadFile(f)
				if rerr != nil {
					fail(rerr)
					return
				}
				pages = append(pages, data)
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			s.updateScanJob(job.ID, func(j *ScanJob) { j.Status = "cancelled"; j.Error = "扫描已取消" })
			return
		}
		fail(err)
		return
	}
	s.updateScanJob(job.ID, func(j *ScanJob) { j.Status = "processing"; j.Progress = 70 })
	names, perr := s.postProcessScans(ctx, dir, job.Params)
	if perr != nil {
		fail(perr)
		return
	}
	if job.Params.Format == "pdf" {
		if _, err := s.runScanKit(ctx, "merge", "--dir", dir, "--output", filepath.Join(dir, "pages.pdf"), "--pages", strings.Join(names, ",")); err != nil {
			fail(err)
			return
		}
	}
	s.updateScanJob(job.ID, func(j *ScanJob) {
		j.Pages = names
		j.PDFReady = j.Params.Format == "pdf"
		j.Status = "completed"
		j.Progress = 100
	})
}

// postProcessScans applies optional blank-page removal, crop, rotate and enhancement.
// It returns the final page filenames in order.
func (s *Server) postProcessScans(ctx context.Context, dir string, p ScanParams) ([]string, error) {
	matches, _ := filepath.Glob(filepath.Join(dir, "page-*.*"))
	names := []string{}
	for _, m := range matches {
		base := filepath.Base(m)
		if base == "pages.pdf" || strings.HasPrefix(base, "proc-") {
			continue
		}
		names = append(names, base)
	}
	if len(names) == 0 {
		return nil, errors.New("扫描没有产生任何页面")
	}
	// 稳定排序
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	kept := []string{}
	for _, name := range names {
		src := filepath.Join(dir, name)
		if !p.BlankPageRemoval && !p.AutoCrop && !p.AutoRotate && !p.Enhance {
			kept = append(kept, src)
			continue
		}
		dst := filepath.Join(dir, "proc-"+name+".png")
		args := []string{"process", "--input", src, "--output", dst, "--check-blank"}
		if p.BlankPageRemoval {
			args = append(args, "--drop-blank")
		}
		if p.AutoCrop {
			args = append(args, "--autocrop")
		}
		if p.AutoRotate {
			args = append(args, "--autorotate")
		}
		if p.Enhance {
			args = append(args, "--enhance")
		}
		out, err := s.runScanKit(ctx, args...)
		if err != nil {
			return nil, err
		}
		var res struct {
			Blank bool `json:"blank"`
		}
		_ = json.Unmarshal([]byte(out), &res)
		if p.BlankPageRemoval && res.Blank {
			_ = os.Remove(dst)
			continue
		}
		kept = append(kept, dst)
	}
	if len(kept) == 0 {
		return nil, errors.New("所有页面都被判定为空白页")
	}
	// 生成紧凑编号名称 proc-*.png 列表（相对名）
	final := make([]string, len(kept))
	for i, pth := range kept {
		final[i] = filepath.Base(pth)
	}
	return final, nil
}

// ---------- HTTP handlers ----------

func (s *Server) scanners(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	list := s.discoverScanners(r.Context())
	claims := usblpClaims()
	warnings := []string{}
	online := 0
	for _, sc := range list {
		if sc.Online {
			online++
		}
	}
	if online == 0 && len(claims) > 0 {
		warnings = append(warnings, usblpHint())
	}
	writeJSON(w, http.StatusOK, map[string]any{"scanners": list, "usblp_claims": claims, "warnings": warnings})
}

func (s *Server) scannerCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	raw := strings.TrimPrefix(r.URL.Path, "/api/v1/scanners/")
	raw = strings.TrimSuffix(raw, "/capabilities")
	raw = strings.Trim(raw, "/")
	id, err := url.PathUnescape(raw)
	if err != nil || id == "" || strings.Contains(id, "/") && !strings.HasPrefix(id, "sane:escl:") {
		writeError(w, http.StatusBadRequest, errors.New("扫描仪 ID 无效"))
		return
	}
	info, err := s.findScanner(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scanner": info})
}

func (s *Server) scans(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/v1/scans" || r.URL.Path == "/api/v1/scans/" {
		switch r.Method {
		case http.MethodGet:
			s.scanJobs.mu.Lock()
			list := make([]*ScanJob, 0, len(s.scanJobs.jobs))
			for _, j := range s.scanJobs.jobs {
				cp := *j
				cp.cancel = nil
				list = append(list, &cp)
			}
			s.scanJobs.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"scans": list})
		case http.MethodPost:
			s.createScan(w, r)
		default:
			writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		}
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/scans/"), "/")
	parts := strings.Split(rest, "/")
	id := parts[0]
	if !validIDCardID(id) {
		writeError(w, http.StatusBadRequest, errors.New("扫描任务 ID 无效"))
		return
	}
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}
	if len(parts) > 2 {
		writeError(w, http.StatusBadRequest, errors.New("扫描路径无效"))
		return
	}
	s.scanJobs.mu.Lock()
	job, ok := s.scanJobs.jobs[id]
	var snapshot ScanJob
	if ok {
		snapshot = *job
	}
	s.scanJobs.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("扫描任务不存在或已清理"))
		return
	}
	switch action {
	case "":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"scan": snapshot})
	case "cancel":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
			return
		}
		s.scanJobs.mu.Lock()
		if j, exists := s.scanJobs.jobs[id]; exists && j.cancel != nil {
			j.cancel()
			if j.Status == "queued" || j.Status == "scanning" {
				j.Status = "cancelled"
				j.Error = "扫描已取消"
			}
		}
		s.scanJobs.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"scan": snapshot})
	case "page":
		s.scanPageImage(w, r, id, snapshot)
	case "download":
		s.scanDownload(w, r, id, snapshot)
	case "ocr":
		s.scanOCR(w, r, id)
	case "copy":
		s.scanCopy(w, r, id)
	default:
		writeError(w, http.StatusNotFound, errors.New("未知的扫描操作"))
	}
}

func (s *Server) createScan(w http.ResponseWriter, r *http.Request) {
	var p ScanParams
	decoder := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("扫描请求 JSON 格式错误或包含未知字段"))
		return
	}
	if p.Scanner == "" {
		writeError(w, http.StatusBadRequest, errors.New("必须选择扫描仪"))
		return
	}
	if err := validateScanParams(&p); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	info, err := s.findScanner(r.Context(), p.Scanner)
	if err != nil {
		writeError(w, http.StatusBadRequest, withUSBLPHint(err))
		return
	}
	checkScanAgainstCapabilities(&p, info.Capabilities)
	job, err := s.startScanJob(r.Context(), p, info)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	snapshot := *job
	snapshot.cancel = nil
	writeJSON(w, http.StatusCreated, map[string]any{"scan": snapshot})
}

func checkScanAgainstCapabilities(p *ScanParams, caps ScannerCapabilities) {
	if caps.Unknown {
		return
	}
	if p.Source == "adf" && caps.ADF != nil && !*caps.ADF {
		p.Source = "flatbed"
	}
	if p.Source == "flatbed" && caps.Flatbed != nil && !*caps.Flatbed && caps.ADF != nil && *caps.ADF {
		p.Source = "adf"
	}
	if p.Duplex && caps.Duplex != nil && !*caps.Duplex {
		p.Duplex = false
	}
}

func (s *Server) scanPageImage(w http.ResponseWriter, r *http.Request, id string, job ScanJob) {
	page, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if page < 1 {
		page = 1
	}
	if page > len(job.Pages) {
		writeError(w, http.StatusNotFound, errors.New("页码超出范围"))
		return
	}
	p := filepath.Join(s.scanDir(id), filepath.Base(job.Pages[page-1]))
	data, err := os.ReadFile(p)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("扫描页不存在"))
		return
	}
	ctype := "image/png"
	if strings.HasSuffix(strings.ToLower(p), ".jpg") || strings.HasSuffix(strings.ToLower(p), ".jpeg") {
		ctype = "image/jpeg"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) scanDownload(w http.ResponseWriter, r *http.Request, id string, job ScanJob) {
	if job.Status != "completed" {
		writeError(w, http.StatusConflict, errors.New("扫描尚未完成"))
		return
	}
	want := r.URL.Query().Get("format")
	if want == "" {
		want = job.Params.Format
	}
	dir := s.scanDir(id)
	switch want {
	case "pdf":
		p := filepath.Join(dir, "pages.pdf")
		if _, err := os.Stat(p); err != nil {
			writeError(w, http.StatusNotFound, errors.New("PDF 尚未生成（扫描时 format=pdf 才会合并）"))
			return
		}
		data, _ := os.ReadFile(p)
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="scan-`+id[:8]+`.pdf"`)
		_, _ = w.Write(data)
	case "jpg", "jpeg", "png":
		if len(job.Pages) == 0 {
			writeError(w, http.StatusNotFound, errors.New("没有扫描页"))
			return
		}
		page := 1
		if v, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && v > 0 {
			page = v
		}
		if page > len(job.Pages) {
			writeError(w, http.StatusNotFound, errors.New("页码超出范围"))
			return
		}
		p := filepath.Join(dir, filepath.Base(job.Pages[page-1]))
		data, err := os.ReadFile(p)
		if err != nil {
			writeError(w, http.StatusNotFound, errors.New("扫描页不存在"))
			return
		}
		ext := filepath.Ext(p)
		name := fmt.Sprintf("scan-%s-p%d%s", id[:8], page, ext)
		w.Header().Set("Content-Type", "image/png")
		if ext == ".jpg" || ext == ".jpeg" {
			w.Header().Set("Content-Type", "image/jpeg")
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		_, _ = w.Write(data)
	case "txt":
		p := filepath.Join(dir, "ocr.txt")
		data, err := os.ReadFile(p)
		if err != nil {
			writeError(w, http.StatusNotFound, errors.New("尚未识别文字"))
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="scan-`+id[:8]+`.txt"`)
		_, _ = w.Write(data)
	default:
		writeError(w, http.StatusBadRequest, errors.New("format 只能是 pdf、jpg、png 或 txt"))
	}
}

func (s *Server) scanOCR(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	s.scanJobs.mu.Lock()
	job, ok := s.scanJobs.jobs[id]
	var snap ScanJob
	if ok {
		snap = *job
	}
	s.scanJobs.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("扫描任务不存在或已清理"))
		return
	}
	if snap.Status != "completed" {
		writeError(w, http.StatusConflict, errors.New("扫描尚未完成，无法 OCR"))
		return
	}
	var body struct {
		Lang string `json:"lang"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body)
	lang := body.Lang
	if lang == "" {
		lang = "chi_sim+eng"
	}
	switch lang {
	case "chi_sim+eng", "chi_sim", "eng":
	default:
		writeError(w, http.StatusBadRequest, errors.New("lang 只能是 chi_sim+eng、chi_sim 或 eng"))
		return
	}
	if _, err := exec.LookPath("tesseract"); err != nil {
		writeError(w, http.StatusNotImplemented, errors.New("系统未安装 tesseract OCR"))
		return
	}
	dir := s.scanDir(id)
	var text strings.Builder
	for i, page := range snap.Pages {
		src := filepath.Join(dir, filepath.Base(page))
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		cmd := exec.CommandContext(ctx, "tesseract", src, "stdout", "-l", lang)
		out, err := cmd.Output()
		cancel()
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("第 %d 页 OCR 失败：%v", i+1, err))
			return
		}
		text.Write(out)
		text.WriteString("\n")
	}
	ocrText := strings.TrimSpace(text.String())
	_ = os.WriteFile(filepath.Join(dir, "ocr.txt"), []byte(ocrText), 0600)
	s.updateScanJob(id, func(j *ScanJob) { j.OCRText = ocrText; j.OCRReady = true })
	writeJSON(w, http.StatusOK, map[string]any{"text": ocrText, "pages": len(snap.Pages), "lang": lang})
}

type copyRequest struct {
	Printer      string   `json:"printer"`
	Copies       int      `json:"copies"`
	Color        string   `json:"color"`
	Duplex       string   `json:"duplex"`
	Paper        string   `json:"paper"`
	Orientation  string   `json:"orientation"`
	Scale        string   `json:"scale"`
	ScalePercent int      `json:"scale_percent"`
	Margins      *Margins `json:"margins"`
}

func (s *Server) scanCopy(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	s.scanJobs.mu.Lock()
	job, ok := s.scanJobs.jobs[id]
	var snap ScanJob
	if ok {
		snap = *job
	}
	s.scanJobs.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("扫描任务不存在或已清理"))
		return
	}
	if snap.Status != "completed" {
		writeError(w, http.StatusConflict, errors.New("扫描尚未完成，无法复印"))
		return
	}
	var body copyRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("复印请求 JSON 格式错误或包含未知字段"))
		return
	}
	if body.Printer == "" {
		writeError(w, http.StatusBadRequest, errors.New("必须选择打印机"))
		return
	}
	req := PrintRequest{FileID: id, Printer: body.Printer, Copies: body.Copies, Color: body.Color, Duplex: body.Duplex, Paper: body.Paper, Orientation: body.Orientation, Scale: body.Scale, ScalePercent: body.ScalePercent, Margins: body.Margins}
	req = normalizePrintRequest(req)
	if err := validatePrintRequest(req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	printers, err := s.cups.ListPrinters(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, fmt.Errorf("打印失败（扫描已完成）：%v", err))
		return
	}
	if !printerExists(printers, body.Printer) {
		writeError(w, http.StatusBadRequest, errors.New("打印机不存在"))
		return
	}
	printer := findPrinter(printers, body.Printer)
	caps, capErr := s.cachedCapabilities(r.Context(), printer, false)
	if capErr != nil && caps.Source == "unknown" {
		writeError(w, http.StatusBadGateway, fmt.Errorf("打印失败（扫描已完成）：%v", capErr))
		return
	}
	if err := validateAgainstCapabilities(req, caps); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("打印参数不被支持：%v", err))
		return
	}
	dir := s.scanDir(id)
	pdfPath := filepath.Join(dir, "pages.pdf")
	if _, err := os.Stat(pdfPath); err != nil {
		pdfPath = filepath.Join(dir, "copy.pdf")
		if _, err := s.runScanKit(r.Context(), "merge", "--dir", dir, "--output", pdfPath, "--pages", strings.Join(snap.Pages, ",")); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("扫描文件合并失败：%v", err))
			return
		}
	}
	jobID, err := newID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	now := nowUTC()
	printJob := Job{ID: jobID, Kind: "copy", Filename: "复印 " + id[:8], Printer: body.Printer, Status: JobSubmitting, CreatedAt: now, SubmittedAt: now, UpdatedAt: now, Copies: req.Copies, Color: req.Color, Duplex: req.Duplex, Paper: req.Paper, Orientation: req.Orientation}
	if err := s.jobs.Add(printJob); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	cupsJobID, err := s.cups.Print(r.Context(), pdfPath, req)
	if err != nil {
		printJob.Status = JobFailed
		printJob.Error = err.Error()
		printJob.UpdatedAt = nowUTC()
		_ = s.jobs.Update(printJob)
		writeError(w, http.StatusBadGateway, fmt.Errorf("打印失败（扫描已完成）：%v", err))
		return
	}
	printJob.Status = JobQueued
	printJob.CUPSJobID = cupsJobID
	printJob.UpdatedAt = nowUTC()
	_ = s.jobs.Update(printJob)
	writeJSON(w, http.StatusCreated, map[string]any{"job": printJob})
}

// ---------- ID card scan intake ----------

func (s *Server) idcardScan(w http.ResponseWriter, r *http.Request, id, side string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	sess, err := s.loadIDCard(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	var body struct {
		Scanner    string `json:"scanner"`
		Resolution int    `json:"resolution"`
		Mode       string `json:"mode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("扫描请求 JSON 格式错误"))
		return
	}
	if body.Scanner == "" {
		writeError(w, http.StatusBadRequest, errors.New("必须选择扫描仪"))
		return
	}
	if body.Resolution == 0 {
		body.Resolution = 300
	}
	if body.Mode == "" {
		body.Mode = "color"
	}
	info, err := s.findScanner(r.Context(), body.Scanner)
	if err != nil {
		writeError(w, http.StatusBadRequest, withUSBLPHint(err))
		return
	}
	p := ScanParams{Scanner: body.Scanner, Source: "flatbed", Mode: body.Mode, Resolution: body.Resolution, Paper: "idcard", Format: "png"}
	if err := validateScanParams(&p); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	dir := s.idcardDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var pages [][]byte
	switch info.Connection {
	case "escl", "airscan":
		base := strings.TrimPrefix(strings.TrimPrefix(info.ID, "escl:"), "sane:")
		if !strings.HasPrefix(base, "http") {
			base = "http://" + base
		}
		pages, err = s.runESCLScan(r.Context(), base, p)
	default:
		tmp, merr := os.MkdirTemp(s.scanRoot(), "idscan-")
		if merr != nil {
			writeError(w, http.StatusInternalServerError, merr)
			return
		}
		defer os.RemoveAll(tmp)
		files, serr := s.runSANEScan(r.Context(), strings.TrimPrefix(info.ID, "sane:"), tmp, p)
		if serr != nil {
			err = serr
		} else {
			for _, f := range files {
				data, rerr := os.ReadFile(f)
				if rerr != nil {
					err = rerr
					break
				}
				pages = append(pages, data)
			}
		}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(pages) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("扫描仪没有返回页面"))
		return
	}
	orig := filepath.Join(dir, side+".orig.png")
	if err := os.WriteFile(orig, pages[0], 0600); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	sideState := IDCardSide{Uploaded: true, UpdatedAt: nowUTC()}
	report, derr := s.idcardProcessAuto(r.Context(), id, side, orig)
	if derr == nil {
		sideState.Auto = report.Auto
		sideState.Corners = report.Corners
		sideState.Warnings = report.Warnings
	} else {
		sideState.Warnings = []IDCardWarning{{Code: "detect_failed", Message: derr.Error()}}
	}
	setIDCardSide(&sess, side, sideState)
	if err := s.saveIDCard(sess); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"side": side, "state": sideState, "session": sess})
}

// helper for pages list from disk (used by preview/merge endpoints)
func (s *Server) scanPagesFromDir(dir string) []string {
	matches, _ := filepath.Glob(filepath.Join(dir, "page-*.*"))
	out := []string{}
	for _, m := range matches {
		out = append(out, filepath.Base(m))
	}
	return out
}

var _ = json.Marshal
