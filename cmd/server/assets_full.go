//go:build !lite

package main

import (
	"embed"
	"net/http"
)

const lightweight = false

//go:embed all:static
var staticFiles embed.FS

func liteConfig(string, string, string) (Config, error) { panic("lite only") }
func (s *Server) lightRoutes() http.Handler             { panic("lite only") }
