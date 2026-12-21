package api

import (
	"log/slog"
	"net/http"

	"github.com/hyssedev/steady/internal/api/middleware"
)

func NewHandler(logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	mux.Handle("GET /test", mockHandler())
	mux.Handle("GET /test2", mockHandler())

	return middleware.PanicRecover(logger, mux)
}

func mockHandler() http.Handler {
	fn := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}

	return http.HandlerFunc(fn)
}
