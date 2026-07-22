package controlserver

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed webui/*
var webUI embed.FS

func webUIHandler() http.Handler {
	sub, err := fs.Sub(webUI, "webui")
	if err != nil {
		return http.NotFoundHandler()
	}
	return http.FileServer(http.FS(sub))
}
