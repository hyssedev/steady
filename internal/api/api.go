package api

import (
	"log/slog"
	"net/http"

	"github.com/hyssedev/steady/internal/api/middleware"
)

var routes = map[string]http.Handler{
	"/test":  mockHandler(),
	"/test2": mockHandler(),
}

func NewHandler(logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	addRoutes(mux)

	var handler http.Handler = mux

	handler = middleware.PanicRecover(logger, handler)

	return handler
}

func addRoutes(mux *http.ServeMux) {
	for k, v := range routes {
		mux.Handle(k, v)
	}
}

func mockHandler() http.Handler {
	fn := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}

	return http.HandlerFunc(fn)
}
