package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	idcardTTL       = 2 * time.Hour
	idcardMaxUpload = 10 << 20
	idcardMaxDim    = 6000
	idcardSideFront = "front"
	idcardSideBack  = "back"
	layoutDPI       = 300
)

type IDCardWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type IDCardAdjust struct {
	Rotate     int     `json:"rotate"`
	Angle      float64 `json:"angle"`
	Scale      float64 `json:"scale"`
	Brightness float64 `json:"brightness"`
	Contrast   float64 `json:"contrast"`
	Sharpen    float64 `json:"sharpen"`
	Gray       bool    `json:"gray"`
	Crop       string  `json:"crop,omitempty"`
}

type IDCardSide struct {
	Uploaded  bool            `json:"uploaded"`
	Width     int             `json:"width,omitempty"`
	Height    int             `json:"height,omitempty"`
	Auto      bool            `json:"auto"`
	Corners   [][2]float64    `json:"corners,omitempty"`
	Warnings  []IDCardWarning `json:"warnings,omitempty"`
	Adjust    *IDCardAdjust   `json:"adjust,omitempty"`
	UpdatedAt time.Time       `json:"updated_at,omitempty"`
}

type IDCardSession struct {
	ID        string     `json:"id"`
	Front     IDCardSide `json:"front"`
	Back      IDCardSide `json:"back"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
}

type IDCardLayout struct {
	Paper            string     `json:"paper"`
	Orientation      string     `json:"orientation"`
	Arrangement      string     `json:"arrangement"`
	CopiesPerPage    int        `json:"copies_per_page"`
	CardScale        string     `json:"card_scale"`
	CardScalePercent int        `json:"card_scale_percent,omitempty"`
	GapMM            float64    `json:"gap_mm"`
	MarginMM         float64    `json:"margin_mm"`
	Border           bool       `json:"border"`
	Rounded          bool       `json:"rounded"`
	CropMarks        bool       `json:"crop_marks"`
	Labels           bool       `json:"labels"`
	OffsetXMM        float64    `json:"offset_x_mm"`
	OffsetYMM        float64    `json:"offset_y_mm"`
	Watermark        *Watermark `json:"watermark,omitempty"`
}

func (s *Server) idcardRoot() string { return filepath.Join(s.config.DataDir, "idcards") }

func validIDCardID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (s *Server) idcardDir(id string) string { return filepath.Join(s.idcardRoot(), id) }

func (s *Server) cleanupIDCards(now time.Time) {
	root := s.idcardRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !validIDCardID(e.Name()) {
			continue
		}
		dir := filepath.Join(root, e.Name())
		data, err := os.ReadFile(filepath.Join(dir, "meta.json"))
		if err != nil {
			_ = os.RemoveAll(dir)
			continue
		}
		var sess IDCardSession
		if json.Unmarshal(data, &sess) != nil || now.After(sess.ExpiresAt) {
			_ = os.RemoveAll(dir)
		}
	}
}

// purgeIDCards wipes every leftover card image on startup (container restarts).
func (s *Server) purgeIDCards() {
	_ = os.RemoveAll(s.idcardRoot())
	_ = os.MkdirAll(s.idcardRoot(), 0700)
}

func (s *Server) loadIDCard(id string) (IDCardSession, error) {
	if !validIDCardID(id) {
		return IDCardSession{}, errors.New("证件会话 ID 无效")
	}
	data, err := os.ReadFile(filepath.Join(s.idcardDir(id), "meta.json"))
	if err != nil {
		return IDCardSession{}, errors.New("证件会话不存在或已过期")
	}
	var sess IDCardSession
	if err := json.Unmarshal(data, &sess); err != nil {
		return IDCardSession{}, errors.New("证件会话数据损坏")
	}
	if nowUTC().After(sess.ExpiresAt) {
		return IDCardSession{}, errors.New("证件会话已过期，请重新上传")
	}
	return sess, nil
}

func (s *Server) saveIDCard(sess IDCardSession) error {
	dir := s.idcardDir(sess.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "meta.json"), data, 0600)
}

func idcardSideFromPath(path, suffix string) (string, string, bool) {
	trimmed := strings.Trim(strings.TrimPrefix(path, "/api/v1/idcards/"), "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) < 2 || !validIDCardID(parts[0]) {
		return "", "", false
	}
	side := parts[1]
	if side != idcardSideFront && side != idcardSideBack {
		return "", "", false
	}
	if suffix != "" {
		if len(parts) != 3 || parts[2] != suffix {
			return "", "", false
		}
	} else if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], side, true
}

func (s *Server) idcardKit() string {
	if v := os.Getenv("CUPS_CONSOLE_IDCARD_SCRIPT"); v != "" {
		return v
	}
	return "/usr/local/lib/cups-console/idcard_kit.py"
}

func (s *Server) runIDCardKit(parent context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	cmdArgs := append([]string{s.idcardKit()}, args...)
	cmd := exec.CommandContext(ctx, "python3", cmdArgs...)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("证件图片处理超时")
		}
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("证件图片处理失败：%s", msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func (s *Server) idcards(w http.ResponseWriter, r *http.Request) {
	// POST /api/v1/idcards → new session
	if r.URL.Path == "/api/v1/idcards" || r.URL.Path == "/api/v1/idcards/" {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
			return
		}
		id, err := newID()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		now := nowUTC()
		sess := IDCardSession{ID: id, CreatedAt: now, ExpiresAt: now.Add(idcardTTL)}
		if err := s.saveIDCard(sess); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"session": sess})
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/idcards/"), "/")
	parts := strings.Split(rest, "/")
	id := parts[0]
	if !validIDCardID(id) {
		writeError(w, http.StatusBadRequest, errors.New("证件会话 ID 无效"))
		return
	}
	// DELETE /api/v1/idcards/{id}
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			sess, err := s.loadIDCard(id)
			if err != nil {
				writeError(w, http.StatusNotFound, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"session": sess})
		case http.MethodDelete:
			_ = os.RemoveAll(s.idcardDir(id))
			writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
		default:
			writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		}
		return
	}
	if len(parts) < 2 {
		writeError(w, http.StatusBadRequest, errors.New("证件路径无效"))
		return
	}
	if len(parts) == 2 {
		switch parts[1] {
		case "layout":
			s.idcardLayoutPreview(w, r, id)
			return
		case "layout-preview":
			s.idcardLayoutImage(w, r, id)
			return
		case "print":
			s.idcardPrint(w, r, id)
			return
		}
	}
	side := parts[1]
	if side != idcardSideFront && side != idcardSideBack {
		writeError(w, http.StatusBadRequest, errors.New("证件面参数无效（只能是 front 或 back）"))
		return
	}
	action := ""
	if len(parts) == 3 {
		action = parts[2]
	} else if len(parts) > 3 {
		writeError(w, http.StatusBadRequest, errors.New("证件路径无效"))
		return
	}
	switch action {
	case "image":
		s.idcardUpload(w, r, id, side)
	case "detect":
		s.idcardDetect(w, r, id, side)
	case "corners":
		s.idcardCorners(w, r, id, side)
	case "adjust":
		s.idcardAdjust(w, r, id, side)
	case "reset":
		s.idcardReset(w, r, id, side)
	case "scan":
		s.idcardScan(w, r, id, side)
	case "preview":
		s.idcardPreview(w, r, id, side)
	case "layout":
		s.idcardLayoutPreview(w, r, id)
	case "layout-preview":
		s.idcardLayoutImage(w, r, id)
	case "print":
		s.idcardPrint(w, r, id)
	default:
		writeError(w, http.StatusNotFound, errors.New("未知的证件操作"))
	}
}

func (s *Server) idcardUpload(w http.ResponseWriter, r *http.Request, id, side string) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	sess, err := s.loadIDCard(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, idcardMaxUpload+1<<20)
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("缺少 file 文件字段或文件过大"))
		return
	}
	defer file.Close()
	ext := strings.ToLower(filepath.Ext(header.Filename))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		writeError(w, http.StatusBadRequest, errors.New("仅支持 JPG、PNG、WEBP 图片"))
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, idcardMaxUpload+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("读取上传文件失败"))
		return
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("上传文件为空"))
		return
	}
	if len(data) > idcardMaxUpload {
		writeError(w, http.StatusRequestEntityTooLarge, errors.New("证件图片超过 10 MB 限制"))
		return
	}
	dir := s.idcardDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	orig := filepath.Join(dir, side+".orig"+ext)
	if err := os.WriteFile(orig, data, 0600); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// 清理旧的派生文件
	for _, p := range []string{side + ".warp.png", side + ".png"} {
		_ = os.Remove(filepath.Join(dir, p))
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
	if sess.Front.Uploaded && side == idcardSideFront {
		// replace
	}
	setIDCardSide(&sess, side, sideState)
	if err := s.saveIDCard(sess); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"side": side, "state": sideState, "session": sess})
}

type idcardAutoReport struct {
	Auto     bool            `json:"auto"`
	Warped   bool            `json:"warped"`
	Corners  [][2]float64    `json:"corners"`
	Warnings []IDCardWarning `json:"warnings"`
}

func setIDCardSide(sess *IDCardSession, side string, state IDCardSide) {
	if side == idcardSideFront {
		sess.Front = state
	} else {
		sess.Back = state
	}
}

func getIDCardSide(sess IDCardSession, side string) IDCardSide {
	if side == idcardSideFront {
		return sess.Front
	}
	return sess.Back
}

func (s *Server) idcardOriginal(id, side string) (string, error) {
	matches, _ := filepath.Glob(filepath.Join(s.idcardDir(id), side+".orig.*"))
	for _, m := range matches {
		if strings.HasPrefix(filepath.Base(m), side+".orig.") {
			if base := filepath.Base(m); strings.Count(base, ".") >= 2 && !strings.Contains(base, "..") {
				return m, nil
			}
		}
	}
	return "", errors.New("尚未上传该面证件图片")
}

func (s *Server) idcardProcessAuto(ctx context.Context, id, side, orig string) (idcardAutoReport, error) {
	dir := s.idcardDir(id)
	out := filepath.Join(dir, side+".warp.png")
	raw, err := s.runIDCardKit(ctx, "auto", "--input", orig, "--output", out)
	if err != nil {
		return idcardAutoReport{}, err
	}
	var report idcardAutoReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		return idcardAutoReport{}, errors.New("识别结果解析失败")
	}
	if report.Warped {
		if err := copyFile(out, filepath.Join(dir, side+".png")); err != nil {
			return report, err
		}
	} else {
		// 未能识别：先以原图展示，等待手动角点
		_ = copyFile(orig, filepath.Join(dir, side+".png"))
	}
	return report, nil
}

func (s *Server) idcardDetect(w http.ResponseWriter, r *http.Request, id, side string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	sess, err := s.loadIDCard(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	orig, err := s.idcardOriginal(id, side)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	report, derr := s.idcardProcessAuto(r.Context(), id, side, orig)
	state := getIDCardSide(sess, side)
	state.Auto = report.Auto
	state.Corners = report.Corners
	state.Warnings = report.Warnings
	state.Adjust = nil
	if derr != nil {
		writeError(w, http.StatusBadRequest, derr)
		return
	}
	state.UpdatedAt = nowUTC()
	setIDCardSide(&sess, side, state)
	if err := s.saveIDCard(sess); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"side": side, "state": state})
}

func (s *Server) idcardCorners(w http.ResponseWriter, r *http.Request, id, side string) {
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
		Points [][2]float64 `json:"points"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("角点 JSON 格式错误"))
		return
	}
	if len(body.Points) != 4 {
		writeError(w, http.StatusBadRequest, errors.New("必须提供 4 个角点"))
		return
	}
	for _, p := range body.Points {
		if p[0] < 0 || p[1] < 0 || p[0] > 20000 || p[1] > 20000 {
			writeError(w, http.StatusBadRequest, errors.New("角点坐标超出范围"))
			return
		}
	}
	orig, err := s.idcardOriginal(id, side)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	cornersJSON, _ := json.Marshal(body.Points)
	dir := s.idcardDir(id)
	out := filepath.Join(dir, side+".warp.png")
	if _, err := s.runIDCardKit(r.Context(), "warp", "--input", orig, "--corners", string(cornersJSON), "--output", out); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := copyFile(out, filepath.Join(dir, side+".png")); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	state := getIDCardSide(sess, side)
	state.Auto = false
	state.Corners = body.Points
	state.Warnings = nil
	state.Adjust = nil
	state.UpdatedAt = nowUTC()
	setIDCardSide(&sess, side, state)
	if err := s.saveIDCard(sess); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"side": side, "state": state})
}

func normalizeAdjust(a IDCardAdjust) (IDCardAdjust, error) {
	if a.Rotate%90 != 0 {
		return a, errors.New("rotate 只能是 0、90、180、270")
	}
	a.Rotate = ((a.Rotate % 360) + 360) % 360
	if a.Angle < -15 || a.Angle > 15 {
		return a, errors.New("angle 必须在 -15 到 15 度之间")
	}
	if a.Scale == 0 {
		a.Scale = 1
	}
	if a.Scale < 0.8 || a.Scale > 1.2 {
		return a, errors.New("scale 必须在 0.8 到 1.2 之间")
	}
	if a.Brightness == 0 {
		a.Brightness = 1
	}
	if a.Contrast == 0 {
		a.Contrast = 1
	}
	if a.Brightness < 0.5 || a.Brightness > 1.8 {
		return a, errors.New("brightness 必须在 0.5 到 1.8 之间")
	}
	if a.Contrast < 0.5 || a.Contrast > 1.8 {
		return a, errors.New("contrast 必须在 0.5 到 1.8 之间")
	}
	if a.Sharpen < 0 || a.Sharpen > 2 {
		return a, errors.New("sharpen 必须在 0 到 2 之间")
	}
	if a.Crop != "" {
		parts := strings.Split(a.Crop, ",")
		if len(parts) != 4 {
			return a, errors.New("crop 需要 x0,y0,x1,y1 四个 0–1 的小数")
		}
		vals := make([]float64, 4)
		for i, p := range parts {
			v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if err != nil || v < 0 || v > 1 {
				return a, errors.New("crop 坐标必须在 0 到 1 之间")
			}
			vals[i] = v
		}
		if vals[0] >= vals[2] || vals[1] >= vals[3] {
			return a, errors.New("crop 区域无效（x0<x1 且 y0<y1）")
		}
	}
	a.Angle = roundTo(a.Angle, 2)
	a.Scale = roundTo(a.Scale, 3)
	a.Brightness = roundTo(a.Brightness, 3)
	a.Contrast = roundTo(a.Contrast, 3)
	a.Sharpen = roundTo(a.Sharpen, 2)
	return a, nil
}

func roundTo(v float64, places int) float64 {
	p := 1.0
	for i := 0; i < places; i++ {
		p *= 10
	}
	return float64(int(v*p+0.5*sign(v))) / p
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

func (s *Server) idcardAdjust(w http.ResponseWriter, r *http.Request, id, side string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	sess, err := s.loadIDCard(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	var adj IDCardAdjust
	decoder := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&adj); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("调节 JSON 格式错误或包含未知字段"))
		return
	}
	adj, err = normalizeAdjust(adj)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	dir := s.idcardDir(id)
	base := filepath.Join(dir, side+".warp.png")
	if _, statErr := os.Stat(base); statErr != nil {
		writeError(w, http.StatusBadRequest, errors.New("请先上传并识别该面证件图片"))
		return
	}
	out := filepath.Join(dir, side+".png")
	args := []string{
		"adjust", "--input", base, "--output", out,
		"--rotate", strconv.Itoa(adj.Rotate),
		"--angle", fmt.Sprintf("%g", adj.Angle),
		"--scale", fmt.Sprintf("%g", adj.Scale),
		"--brightness", fmt.Sprintf("%g", adj.Brightness),
		"--contrast", fmt.Sprintf("%g", adj.Contrast),
		"--sharpen", fmt.Sprintf("%g", adj.Sharpen),
	}
	if adj.Gray {
		args = append(args, "--gray")
	}
	if adj.Crop != "" {
		args = append(args, "--crop", adj.Crop)
	}
	if _, err := s.runIDCardKit(r.Context(), args...); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	state := getIDCardSide(sess, side)
	state.Adjust = &adj
	state.UpdatedAt = nowUTC()
	setIDCardSide(&sess, side, state)
	if err := s.saveIDCard(sess); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"side": side, "state": state})
}

func (s *Server) idcardReset(w http.ResponseWriter, r *http.Request, id, side string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	sess, err := s.loadIDCard(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	dir := s.idcardDir(id)
	base := filepath.Join(dir, side+".warp.png")
	if _, statErr := os.Stat(base); statErr == nil {
		_ = copyFile(base, filepath.Join(dir, side+".png"))
	}
	state := getIDCardSide(sess, side)
	state.Adjust = nil
	state.UpdatedAt = nowUTC()
	setIDCardSide(&sess, side, state)
	if err := s.saveIDCard(sess); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"side": side, "state": state})
}

func (s *Server) idcardPreview(w http.ResponseWriter, r *http.Request, id, side string) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	if _, err := s.loadIDCard(id); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	p := filepath.Join(s.idcardDir(id), side+".png")
	data, err := os.ReadFile(p)
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("该面尚无可用图片"))
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

// resolveIDCardPage maps a capability paper size to millimetre dimensions.
func resolveIDCardPage(caps PrinterCapabilities, paper string) (float64, float64, error) {
	p, ok := findCapabilityPaper(caps, paper)
	if !ok && paper != "" {
		return 0, 0, fmt.Errorf("paper 参数不受打印机支持：%s", paper)
	}
	if !ok {
		if caps.DefaultPaperSize != nil && caps.DefaultPaperSize.WidthMM != nil && caps.DefaultPaperSize.HeightMM != nil {
			return *caps.DefaultPaperSize.WidthMM, *caps.DefaultPaperSize.HeightMM, nil
		}
		if len(caps.PaperSizes) > 0 && caps.PaperSizes[0].WidthMM != nil && caps.PaperSizes[0].HeightMM != nil {
			return *caps.PaperSizes[0].WidthMM, *caps.PaperSizes[0].HeightMM, nil
		}
		return 210, 297, nil
	}
	if p.WidthMM == nil || p.HeightMM == nil {
		return 0, 0, fmt.Errorf("纸张 %s 缺少尺寸信息，无法排版", paper)
	}
	return *p.WidthMM, *p.HeightMM, nil
}

func normalizeIDCardLayout(l IDCardLayout) (IDCardLayout, error) {
	if l.Arrangement == "" {
		l.Arrangement = "same-page-vertical"
	}
	switch l.Arrangement {
	case "same-page-vertical", "same-page-horizontal", "front-only", "back-only", "separate":
	default:
		return l, fmt.Errorf("arrangement 参数无效：%s", l.Arrangement)
	}
	if l.CopiesPerPage == 0 {
		l.CopiesPerPage = 1
	}
	if l.CopiesPerPage < 1 || l.CopiesPerPage > 6 {
		return l, errors.New("copies_per_page 必须在 1 到 6 之间")
	}
	if l.CardScale == "" {
		l.CardScale = "actual"
	}
	switch l.CardScale {
	case "actual", "110", "120", "fit", "custom":
	default:
		return l, fmt.Errorf("card_scale 参数无效：%s", l.CardScale)
	}
	if l.CardScale == "custom" {
		if l.CardScalePercent < 50 || l.CardScalePercent > 200 {
			return l, errors.New("card_scale_percent 必须在 50 到 200 之间")
		}
	} else if l.CardScalePercent != 0 {
		return l, errors.New("card_scale 不是 custom 时不能设置 card_scale_percent")
	}
	if l.CardScale == "fit" {
		l.CardScalePercent = 100
	}
	if l.GapMM == 0 {
		l.GapMM = 4
	}
	if l.GapMM < 0 || l.GapMM > 50 {
		return l, errors.New("gap_mm 必须在 0 到 50 之间")
	}
	if l.MarginMM < 0 || l.MarginMM > 40 {
		return l, errors.New("margin_mm 必须在 0 到 40 之间")
	}
	if l.OffsetXMM < -20 || l.OffsetXMM > 20 || l.OffsetYMM < -20 || l.OffsetYMM > 20 {
		return l, errors.New("打印机校准偏移必须在 -20 到 20 mm 之间")
	}
	if l.Orientation != "" && l.Orientation != "portrait" && l.Orientation != "landscape" {
		return l, fmt.Errorf("orientation 参数无效：%s", l.Orientation)
	}
	if l.Watermark != nil {
		if err := validateOptionSyntax(PrintRequest{Watermark: l.Watermark}); err != nil {
			return l, err
		}
	}
	return l, nil
}

// layoutOptionsJSON builds the payload consumed by idcard_kit.py layout.
func (s *Server) layoutOptionsJSON(sess IDCardSession, l IDCardLayout, pageW, pageH float64) (string, error) {
	dir := s.idcardDir(sess.ID)
	opt := map[string]any{
		"front_path":      filepath.Join(dir, "front.png"),
		"back_path":       filepath.Join(dir, "back.png"),
		"page_w_mm":       pageW,
		"page_h_mm":       pageH,
		"dpi":             layoutDPI,
		"arrangement":     l.Arrangement,
		"copies_per_page": l.CopiesPerPage,
		"gap_mm":          l.GapMM,
		"margin_mm":       l.MarginMM,
		"offset_x_mm":     l.OffsetXMM,
		"offset_y_mm":     l.OffsetYMM,
		"border":          l.Border,
		"rounded":         l.Rounded,
		"crop_marks":      l.CropMarks,
		"labels":          l.Labels,
		"card_scale":      l.CardScale,
	}
	if l.CardScale == "custom" {
		opt["card_scale_percent"] = l.CardScalePercent
	}
	if l.Orientation == "landscape" {
		opt["orientation"] = "landscape"
	}
	b, err := json.Marshal(opt)
	return string(b), err
}

func (s *Server) renderIDCardLayout(ctx context.Context, sess IDCardSession, l IDCardLayout, pageW, pageH float64, pdfPath, previewPath string) (map[string]any, error) {
	opts, err := s.layoutOptionsJSON(sess, l, pageW, pageH)
	if err != nil {
		return nil, err
	}
	args := []string{"layout", "--options", opts, "--output", pdfPath}
	if previewPath != "" {
		args = append(args, "--preview", previewPath)
	}
	if l.Watermark != nil {
		args = append(args,
			"--wm-text", l.Watermark.Text,
			"--wm-position", defaultWatermarkValue(l.Watermark.Position, "center"),
			"--wm-angle", strconv.Itoa(l.Watermark.Angle),
			"--wm-opacity", fmt.Sprintf("%.2f", l.Watermark.Opacity),
			"--wm-size", strconv.Itoa(l.Watermark.FontSize),
		)
	}
	raw, err := s.runIDCardKit(ctx, args...)
	if err != nil {
		return nil, err
	}
	var info map[string]any
	_ = json.Unmarshal([]byte(raw), &info)
	return info, nil
}

func (s *Server) idcardPrinterCaps(ctx context.Context, name string, refresh bool) (PrinterCapabilities, Printer, error) {
	printers, err := s.cups.ListPrinters(ctx)
	if err != nil {
		return PrinterCapabilities{}, Printer{}, err
	}
	if !printerExists(printers, name) {
		return PrinterCapabilities{}, Printer{}, errors.New("打印机不存在")
	}
	printer := findPrinter(printers, name)
	caps, capErr := s.cachedCapabilities(ctx, printer, refresh)
	if capErr != nil && caps.Source == "unknown" {
		return caps, printer, capErr
	}
	return caps, printer, nil
}

func (s *Server) idcardLayoutPreview(w http.ResponseWriter, r *http.Request, id string) {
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
		Printer string       `json:"printer"`
		Layout  IDCardLayout `json:"layout"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	if err := decoder.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("排版 JSON 格式错误"))
		return
	}
	layout, err := normalizeIDCardLayout(body.Layout)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if body.Printer == "" {
		writeError(w, http.StatusBadRequest, errors.New("必须指定 printer"))
		return
	}
	caps, _, err := s.idcardPrinterCaps(r.Context(), body.Printer, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := validateIDCardLayoutAgainstCaps(layout, caps); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	pageW, pageH, err := resolveIDCardPage(caps, layout.Paper)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	dir := s.idcardDir(id)
	info, err := s.renderIDCardLayout(r.Context(), sess, layout, pageW, pageH, filepath.Join(dir, "layout.pdf"), filepath.Join(dir, "layout.png"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	sess.Front.UpdatedAt = nowUTC()
	_ = s.saveIDCard(sess)
	saved, _ := json.Marshal(layout)
	_ = os.WriteFile(filepath.Join(dir, "layout.json"), saved, 0600)
	writeJSON(w, http.StatusOK, map[string]any{"layout": info})
}

func validateIDCardLayoutAgainstCaps(l IDCardLayout, caps PrinterCapabilities) error {
	if l.Paper != "" {
		if len(caps.PaperSizes) == 0 {
			return errors.New("paper 无法校验：打印机未返回纸张能力")
		}
		if _, ok := findCapabilityPaper(caps, l.Paper); !ok {
			return fmt.Errorf("paper 参数不受打印机支持：%s", l.Paper)
		}
	}
	req := PrintRequest{
		Paper:       l.Paper,
		Orientation: l.Orientation,
		Margins:     &Margins{Top: l.MarginMM, Bottom: l.MarginMM, Left: l.MarginMM, Right: l.MarginMM, Unit: "mm"},
	}
	if l.MarginMM == 0 {
		req.Margins = &Margins{}
	}
	return validateOptionsAgainstCapabilities(req, caps)
}

func (s *Server) idcardLayoutImage(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
		return
	}
	if _, err := s.loadIDCard(id); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	data, err := os.ReadFile(filepath.Join(s.idcardDir(id), "layout.png"))
	if err != nil {
		writeError(w, http.StatusNotFound, errors.New("尚无排版预览"))
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) idcardPrint(w http.ResponseWriter, r *http.Request, id string) {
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
		Printer string       `json:"printer"`
		Color   string       `json:"color"`
		Layout  IDCardLayout `json:"layout"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("打印 JSON 格式错误或包含未知字段"))
		return
	}
	if body.Printer == "" {
		writeError(w, http.StatusBadRequest, errors.New("必须指定 printer"))
		return
	}
	layout, err := normalizeIDCardLayout(body.Layout)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if body.Color == "" {
		body.Color = "monochrome"
	}
	if body.Color != "monochrome" && body.Color != "color" {
		writeError(w, http.StatusBadRequest, errors.New("color 只能是 color 或 monochrome"))
		return
	}
	caps, _, err := s.idcardPrinterCaps(r.Context(), body.Printer, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := validateIDCardLayoutAgainstCaps(layout, caps); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if body.Color == "color" && (caps.ColorSupported == nil || !*caps.ColorSupported) {
		writeError(w, http.StatusBadRequest, errors.New("color 参数不受打印机支持：仅允许黑白打印"))
		return
	}
	pageW, pageH, err := resolveIDCardPage(caps, layout.Paper)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	dir := s.idcardDir(id)
	pdfPath := filepath.Join(dir, "layout.pdf")
	info, err := s.renderIDCardLayout(r.Context(), sess, layout, pageW, pageH, pdfPath, "")
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	jobID, err := newID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	now := nowUTC()
	job := Job{
		ID: jobID, Kind: "idcard", Filename: "证件打印", Printer: body.Printer, Status: JobSubmitting,
		CreatedAt: now, SubmittedAt: now, UpdatedAt: now,
		Copies: 1, Color: body.Color, Duplex: "none",
		Paper: layout.Paper, Orientation: layout.Orientation,
		IDCardLayout: &layout,
	}
	if err := s.jobs.Add(job); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	req := PrintRequest{Printer: body.Printer, Copies: 1, Color: body.Color, Duplex: "none", Paper: layout.Paper, Orientation: layout.Orientation}
	if layout.Orientation == "" {
		req.Orientation = "portrait"
	}
	if layout.MarginMM > 0 {
		req.Margins = &Margins{Top: layout.MarginMM, Bottom: layout.MarginMM, Left: layout.MarginMM, Right: layout.MarginMM, Unit: "mm"}
	}
	cupsJobID, err := s.cups.Print(r.Context(), pdfPath, req)
	if err != nil {
		job.Status = JobFailed
		job.Error = err.Error()
		job.UpdatedAt = nowUTC()
		_ = s.jobs.Update(job)
		_ = os.RemoveAll(dir)
		writeError(w, http.StatusBadGateway, err)
		return
	}
	job.Status = JobQueued
	job.CUPSJobID = cupsJobID
	job.UpdatedAt = nowUTC()
	_ = s.jobs.Update(job)
	// 打印任务已提交：按隐私要求清理临时证件文件
	_ = os.RemoveAll(dir)
	writeJSON(w, http.StatusCreated, map[string]any{"job": job, "layout": info, "temp_deleted": true})
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0600)
}
