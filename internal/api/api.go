package api

import (
	"log/slog"
	"net/http"

	"github.com/hyssedev/steady/internal/api/middleware"
)

func NewHandler(logger *slog.Logger, store monitorLister) http.Handler {
	mux := http.NewServeMux()

	h := handlers{log: logger, store: store}
	mux.HandleFunc("GET /api/monitors", h.listMonitors)

	return middleware.PanicRecover(logger, mux)
}
