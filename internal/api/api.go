package api

import (
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/hyssedev/steady/internal/api/middleware"
	"github.com/hyssedev/steady/internal/api/web"
)

func NewHandler(logger *slog.Logger, store monitorLister) (http.Handler, error) {
	tmpl, err := template.ParseFS(web.FS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}

	static, err := fs.Sub(web.FS, "static")
	if err != nil {
		return nil, fmt.Errorf("static files: %w", err)
	}

	h := handlers{log: logger, store: store, tmpl: tmpl}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", h.index)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /api/monitors", h.listMonitors)

	return middleware.PanicRecover(logger, mux), nil
}
