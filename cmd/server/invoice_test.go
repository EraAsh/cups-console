package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestInvoicePrepare(t *testing.T) {
	s := newTestServer(t)
	var pic bytes.Buffer
	im := image.NewGray(image.Rect(0, 0, 120, 120))
	for i := range im.Pix {
		im.Pix[i] = 255
	}
	for x := 20; x < 100; x++ {
		im.SetGray(x, 60, color.Gray{Y: 0})
	}
	png.Encode(&pic, im)
	for _, tc := range []struct {
		ext, data string
		size      int64
		want      int
	}{{"pdf", "wrong", 1024, 415}, {"png", strings.Repeat("p", 2048), 128, 413}, {"png", pic.String(), 4096, 201}} {
		if tc.want == 201 {
			if exec.Command("python3", "-c", "import PIL").Run() != nil {
				t.Skip("Pillow missing")
			}
		}
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		m.WriteField("options", `{"paper":"A4","n_up":2,"margin":6,"scale":95,"center":true}`)
		f, _ := m.CreateFormFile("file", "private."+tc.ext)
		f.Write([]byte(tc.data))
		m.Close()
		req := httptest.NewRequest("POST", "/api/v1/invoices/prepare", &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		s.config.MaxUpload = tc.size
		w := httptest.NewRecorder()
		s.prepareInvoices(w, req)
		if w.Code != tc.want || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Code, w.Body.String())
		}
		if tc.want == 201 {
			var v struct {
				ID string `json:"file_id"`
			}
			json.Unmarshal(w.Body.Bytes(), &v)
			if _, ok := s.files.Get(v.ID); !ok {
				t.Fatal("missing draft")
			}
		}
	}
}
