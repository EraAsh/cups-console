package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Preset struct {
	Name      string       `json:"name"`
	Options   PrintRequest `json:"options"`
	UpdatedAt time.Time    `json:"updated_at"`
}

type PaperPreset struct {
	Name      string    `json:"name"`
	Width     float64   `json:"width"`
	Height    float64   `json:"height"`
	Unit      string    `json:"unit"`
	UpdatedAt time.Time `json:"updated_at"`
}

type PresetStore struct {
	path  string
	mu    sync.Mutex
	items map[string]Preset
}

type PaperPresetStore struct {
	path  string
	mu    sync.Mutex
	items map[string]PaperPreset
}

func loadJSONMap[T any](path string, target map[string]T) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	return json.Unmarshal(data, &target)
}

func writeJSONAtomic(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func NewPresetStore(path string) (*PresetStore, error) {
	s := &PresetStore{path: path, items: map[string]Preset{}}
	if err := loadJSONMap(path, s.items); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *PresetStore) List() []Preset {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Preset, 0, len(s.items))
	for _, v := range s.items {
		out = append(out, v)
	}
	return out
}

func (s *PresetStore) Get(name string) (Preset, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[name]
	return v, ok
}

func (s *PresetStore) Put(p Preset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[p.Name] = p
	return writeJSONAtomic(s.path, s.items)
}

func (s *PresetStore) Delete(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, name)
	return writeJSONAtomic(s.path, s.items)
}

func NewPaperPresetStore(path string) (*PaperPresetStore, error) {
	s := &PaperPresetStore{path: path, items: map[string]PaperPreset{}}
	if err := loadJSONMap(path, s.items); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *PaperPresetStore) List() []PaperPreset {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PaperPreset, 0, len(s.items))
	for _, v := range s.items {
		out = append(out, v)
	}
	return out
}

func (s *PaperPresetStore) Get(name string) (PaperPreset, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[name]
	return v, ok
}

func (s *PaperPresetStore) Put(p PaperPreset) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[p.Name] = p
	return writeJSONAtomic(s.path, s.items)
}

func (s *PaperPresetStore) Delete(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, name)
	return writeJSONAtomic(s.path, s.items)
}

func validPresetName(name string) bool {
	if name == "" || len([]rune(name)) > 40 {
		return false
	}
	for _, r := range name {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func presetNameFromPath(path, prefix string) (string, bool) {
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(path, prefix)
	rest = strings.TrimSuffix(rest, "/")
	if rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	decoded, err := url.PathUnescape(rest)
	if err != nil || !validPresetName(decoded) {
		return "", false
	}
	return decoded, true
}

func (s *Server) presets(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"presets": s.presetsStore.List()})
	case r.Method == http.MethodPut || r.Method == http.MethodPost:
		name, ok := presetNameFromPath(r.URL.Path, "/api/v1/presets/")
		if !ok {
			writeError(w, http.StatusBadRequest, errors.New("预设名称无效"))
			return
		}
		var options PrintRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&options); err != nil {
			writeError(w, http.StatusBadRequest, errors.New("预设 JSON 格式错误或包含未知字段"))
			return
		}
		if err := validateOptionSyntax(options); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		preset := Preset{Name: name, Options: options.Options(), UpdatedAt: nowUTC()}
		if err := s.presetsStore.Put(preset); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"preset": preset})
	case r.Method == http.MethodDelete:
		name, ok := presetNameFromPath(r.URL.Path, "/api/v1/presets/")
		if !ok || strings.TrimPrefix(r.URL.Path, "/api/v1/presets/") == "" {
			writeError(w, http.StatusBadRequest, errors.New("预设名称无效"))
			return
		}
		if _, exists := s.presetsStore.Get(name); !exists {
			writeError(w, http.StatusNotFound, errors.New("预设不存在"))
			return
		}
		if err := s.presetsStore.Delete(name); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": name})
	default:
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
	}
}

func (s *Server) paperPresets(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"paper_presets": s.paperPresetsStore.List()})
	case r.Method == http.MethodPut || r.Method == http.MethodPost:
		name, ok := presetNameFromPath(r.URL.Path, "/api/v1/paper-presets/")
		if !ok {
			writeError(w, http.StatusBadRequest, errors.New("纸张预设名称无效"))
			return
		}
		var paper CustomPaper
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&paper); err != nil {
			writeError(w, http.StatusBadRequest, errors.New("纸张预设 JSON 格式错误"))
			return
		}
		if paper.Unit == "" {
			paper.Unit = "mm"
		}
		if _, _, err := CustomPaperSizeMM(paper); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		preset := PaperPreset{Name: name, Width: paper.Width, Height: paper.Height, Unit: paper.Unit, UpdatedAt: nowUTC()}
		if err := s.paperPresetsStore.Put(preset); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"paper_preset": preset})
	case r.Method == http.MethodDelete:
		name, ok := presetNameFromPath(r.URL.Path, "/api/v1/paper-presets/")
		if !ok {
			writeError(w, http.StatusBadRequest, errors.New("纸张预设名称无效"))
			return
		}
		if _, exists := s.paperPresetsStore.Get(name); !exists {
			writeError(w, http.StatusNotFound, errors.New("纸张预设不存在"))
			return
		}
		if err := s.paperPresetsStore.Delete(name); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": name})
	default:
		writeError(w, http.StatusMethodNotAllowed, errors.New("不支持的方法"))
	}
}

// applyPreset merges a stored print preset into a fresh request (explicit fields win).
func applyPreset(req PrintRequest, stored PrintRequest) PrintRequest {
	out := stored
	out.FileID = req.FileID
	out.Printer = req.Printer
	if req.Copies > 0 {
		out.Copies = req.Copies
	}
	if req.Color != "" {
		out.Color = req.Color
	}
	if req.Duplex != "" {
		out.Duplex = req.Duplex
	}
	if req.Paper != "" {
		out.Paper = req.Paper
		out.CustomPaper = nil
	}
	if req.CustomPaper != nil {
		out.CustomPaper = req.CustomPaper
		out.Paper = ""
	}
	if req.PaperType != "" {
		out.PaperType = req.PaperType
	}
	if req.Tray != "" {
		out.Tray = req.Tray
	}
	if req.Orientation != "" {
		out.Orientation = req.Orientation
	}
	if req.Scale != "" {
		out.Scale = req.Scale
	}
	if req.ScalePercent != 0 {
		out.ScalePercent = req.ScalePercent
	}
	if req.PageRanges != "" {
		out.PageRanges = req.PageRanges
	}
	if req.Margins != nil {
		out.Margins = req.Margins
	}
	if req.Watermark != nil {
		out.Watermark = req.Watermark
	}
	return out
}
