package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhotoSheetSizesAndGrid(t *testing.T) {
	for i, size := range [][2]float64{{50.8, 76.2}, {76.2, 101.6}, {88.9, 127}, {101.6, 152.4}, {127, 177.8}, {152.4, 203.2}, {210, 297}, {148, 210}} {
		paper := []string{"3", "4", "5", "6", "7", "8", "A4", "A5"}[i]
		w, h, err := photoPaperSize(PhotoOptions{Paper: paper})
		if err != nil || math.Abs(w-size[0]) > 1e-8 || math.Abs(h-size[1]) > 1e-8 {
			t.Fatalf("%s: %v x %v (%v)", paper, w, h, err)
		}
	}
	for _, grid := range [][3]int{{1, 1, 1}, {2, 1, 2}, {4, 2, 2}, {6, 2, 3}, {9, 3, 3}} {
		o := PhotoOptions{Paper: "custom", CustomPaper: &CustomPaper{Width: 4, Height: 6, Unit: "inch"}, NUp: grid[0], Margins: &Margins{Left: 3, Top: 4, Right: 5, Bottom: 6}}
		s, err := planPhotoSheet(&o, 1)
		if err != nil || len(s.Cells) != grid[0] || math.Abs(s.WidthMM-101.6) > 1e-8 {
			t.Fatalf("%+v %v", s, err)
		}
		first, last := s.Cells[0], s.Cells[len(s.Cells)-1]
		if first.X != 3 || first.Y != 4 || math.Abs(first.Width-93.6/float64(grid[1])) > 1e-8 || math.Abs(first.Height-142.4/float64(grid[2])) > 1e-8 || math.Abs(last.X+last.Width-(s.WidthMM-5)) > 1e-8 || math.Abs(last.Y+last.Height-(s.HeightMM-6)) > 1e-8 {
			t.Fatalf("bad grid %+v", s)
		}
	}
	cell := PhotoRect{Width: 100, Height: 100}
	if got := placePhoto(cell, 200, 100, PhotoOptions{Fit: "fit", ScalePercent: 100}); got != (PhotoRect{Y: 25, Width: 100, Height: 50}) {
		t.Fatal(got)
	}
	if got := placePhoto(cell, 200, 100, PhotoOptions{Fit: "fill", ScalePercent: 200}); got != (PhotoRect{X: -150, Y: -50, Width: 400, Height: 200}) {
		t.Fatal(got)
	}
	if _, err := planPhotoSheet(&PhotoOptions{FullBleed: true, ScalePercent: 80}, 1); err == nil {
		t.Fatal("accepted undersized full bleed")
	}
}

func TestPhotoUploadConstraints(t *testing.T) {
	png := makeTestPNG(20, 20)
	for _, tt := range []struct {
		name    string
		data    []byte
		options string
		limit   int64
		want    int
	}{
		{"wrong.jpg", png, "", 1 << 20, 415},
		{"renamed.jpg", []byte("\x00\x00\x00\x14ftypheic\x00\x00\x00\x00mif1"), "", 1 << 20, 415},
		{"large.png", png, "", int64(len(png) - 1), 413},
		{"photo.png", png, `{"unknown":true}`, 1 << 20, 400},
		{"photo.png", png, `{} {}`, 1 << 20, 400},
	} {
		t.Run(tt.name+tt.options, func(t *testing.T) {
			s := newTestServer(t)
			s.config.MaxUpload = tt.limit
			w := httptest.NewRecorder()
			s.api(w, photoUploadRequest(t, tt.name, tt.data, tt.options))
			if w.Code != tt.want {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			es, err := os.ReadDir(filepath.Join(s.config.DataDir, "uploads"))
			if err != nil || len(es) != 0 {
				t.Fatalf("upload leftovers: %v %v", es, err)
			}
		})
	}
}

func TestPreparedPhotoPDFAndPrintCapabilities(t *testing.T) {
	if err := exec.Command("python3", "-P", "-c", "from PIL import Image, ImageOps").Run(); err != nil {
		t.Skip("Pillow unavailable")
	}
	s := regressionServer(t) // Mocked CUPS; no hardware commands run.
	w := httptest.NewRecorder()
	s.api(w, photoUploadRequest(t, "photo.png", makeTestPNG(60, 40), `{"paper":"A4","n_up":4,"crop":{"x":0,"y":0,"width":0.5,"height":1},"rotate":90,"color":"color"}`))
	if w.Code != 201 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var prepared struct {
		FileID     string `json:"file_id"`
		PreviewURL string `json:"preview_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &prepared); err != nil || !validFileID(prepared.FileID) || prepared.PreviewURL != "/api/v1/files/"+prepared.FileID+"/preview" {
		t.Fatalf("%+v %v", prepared, err)
	}
	f, ok := s.files.Get(prepared.FileID)
	if !ok || strings.Contains(w.Body.String(), f.Path) {
		t.Fatal("missing file or internal path disclosed")
	}
	pdf, err := os.ReadFile(f.Path)
	if err != nil || !bytes.Contains(pdf, []byte("/MediaBox [0 0 595.275591 841.889764]")) || !bytes.Contains(pdf, []byte("/Width 40 /Height 30")) || bytes.Count(pdf, []byte("/Im0 Do Q")) != 4 {
		t.Fatalf("incorrect PDF layout: %v", err)
	}
	if info, err := os.Stat(f.Path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("unexpected artifact permissions: %v %v", info, err)
	}
	if _, err := exec.LookPath("pdftoppm"); err == nil {
		preview := doAPI(t, s, "GET", prepared.PreviewURL, "")
		if preview.Code != 200 || !bytes.HasPrefix(preview.Body.Bytes(), []byte("\x89PNG")) {
			t.Fatalf("preview status %d", preview.Code)
		}
	}
	base := fmt.Sprintf(`{"file_id":%q,"printer":"MFC-7360","copies":1`, prepared.FileID)
	for _, test := range []struct{ extra, want string }{{"", "仅允许黑白"}, {`,"scale":"fit"`, "重新准备照片"}} {
		resp := doAPI(t, s, "POST", "/api/v1/print-jobs", base+test.extra+"}")
		if resp.Code != 400 || !strings.Contains(resp.Body.String(), test.want) || len(s.jobs.List()) != 0 {
			t.Fatalf("%d %s", resp.Code, resp.Body)
		}
	}
	caps := regressionCaps()
	yes := true
	caps.ColorSupported = &yes
	s.capabilities["MFC-7360"] = capabilityCacheEntry{value: caps, expiresAt: f.ExpiresAt}
	resp := doAPI(t, s, "POST", "/api/v1/print-jobs", base+"}")
	if resp.Code != 201 {
		t.Fatalf("%d %s", resp.Code, resp.Body)
	}
	if err := s.files.CleanupExpired(f.ExpiresAt.Add(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatalf("artifact not cleaned: %v", err)
	}
}

func TestPhotoMediaCapabilityEvidence(t *testing.T) {
	o := preparedPhoto{Paper: "6", WidthMM: 101.6, HeightMM: 152.4, FullBleed: true, PaperType: "glossy", Color: "color"}
	r := PrintRequest{Color: "color", Copies: 1}
	caps := capabilitiesFromIPP(PrinterCapabilities{}, map[string][]any{"media-supported": {"4x6", "A4.Borderless"}, "media-type-supported": {"photographic-glossy"}, "color-supported": {true}})
	if err := resolveFilePrintOptions(&r, StoredFile{Photo: &o}, caps); err == nil || !strings.Contains(err.Error(), "所选尺寸") {
		t.Fatalf("borderless wrong size: %v", err)
	}
	caps.PaperSizes = append(caps.PaperSizes, paperSize("4x6.Borderless"))
	caps.PaperTypes = nil
	if err := resolveFilePrintOptions(&r, StoredFile{Photo: &o}, caps); err == nil || !strings.Contains(err.Error(), "纸张类型") {
		t.Fatalf("unknown paper type: %v", err)
	}
	caps.PaperTypes = []string{"photographic-glossy"}
	if err := resolveFilePrintOptions(&r, StoredFile{Photo: &o}, caps); err != nil || r.Paper != "4x6.Borderless" || r.PaperType != "photographic-glossy" || !r.preparedPhoto {
		t.Fatalf("resolved: %+v %v", r, err)
	}
}
