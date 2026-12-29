package main

import (
	"errors"
	"net/http"
	"strings"
)

func (s *Server) printerCapabilities(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 5 || parts[0] != "api" || parts[1] != "v1" || parts[2] != "printers" || parts[4] != "capabilities" || !validPrinterName(parts[3]) {
		writeError(w, http.StatusBadRequest, errors.New("打印机名称无效"))
		return
	}
	printers, err := s.cups.ListPrinters(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	var printer Printer
	found := false
	for _, item := range printers {
		if item.Name == parts[3] {
			printer, found = item, true
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, errors.New("打印机不存在"))
		return
	}
	capabilities, err := s.cachedCapabilities(r.Context(), printer, r.URL.Query().Get("refresh") == "1")
	if err != nil && capabilities.Source == "unknown" {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"capabilities": capabilities})
}
