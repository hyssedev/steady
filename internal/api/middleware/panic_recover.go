package middleware

import (
	"log/slog"
	"net/http"
	"runtime/debug"
)

func PanicRecover(logger *slog.Logger, next http.Handler) http.Handler {
	fn := func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}

			// net/http uses this to abort a response on purpose
			if rec == http.ErrAbortHandler { //nolint:errorlint // sentinel panic value, not an error chain
				panic(rec)
			}

			logger.ErrorContext(r.Context(), "handler panicked", "panic", rec, "stack", string(debug.Stack()))
			http.Error(w, "500 - Internal Server Error", http.StatusInternalServerError)
		}()

		next.ServeHTTP(w, r)
	}

	return http.HandlerFunc(fn)
}
