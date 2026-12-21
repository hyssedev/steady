package api

import (
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/hyssedev/steady/internal/api/middleware"
	"github.com/hyssedev/steady/internal/api/web"
)

func NewHandler(logger *slog.Logger, store monitorStore, interval time.Duration) (http.Handler, error) {
	return newHandler(logger, store, interval, time.Now)
}

func newHandler(
	logger *slog.Logger,
	store monitorStore,
	interval time.Duration,
	now func() time.Time,
) (http.Handler, error) {
	tmpl, err := template.ParseFS(web.FS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}

	static, err := fs.Sub(web.FS, "static")
	if err != nil {
		return nil, fmt.Errorf("static files: %w", err)
	}

	h := handlers{log: logger, store: store, tmpl: tmpl, interval: interval, now: now}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", h.index)
	mux.Handle("GET /static/", http.StripPrefix("/static/", noDirListing(http.FileServerFS(static))))
	mux.HandleFunc("GET /api/monitors", h.listMonitors)

	return middleware.PanicRecover(logger, mux), nil
}

func noDirListing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)

			return
		}

		next.ServeHTTP(w, r)
	})
}
