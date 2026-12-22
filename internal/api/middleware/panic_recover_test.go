package middleware

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestPanicRecover(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		panicWith any
		want      int
		wantErr   bool
	}{
		{name: "no panic", want: http.StatusOK},
		{name: "string panic", panicWith: "boom", want: http.StatusInternalServerError},
		{name: "error panic", panicWith: http.ErrBodyNotAllowed, want: http.StatusInternalServerError},
		{name: "abort handler is re-panicked", panicWith: http.ErrAbortHandler, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.panicWith != nil {
					panic(tt.panicWith)
				}

				w.WriteHeader(http.StatusOK)
			})

			rec := httptest.NewRecorder()
			h := PanicRecover(slog.New(slog.DiscardHandler), next)

			var panicked bool

			func() {
				defer func() { panicked = recover() != nil }()

				h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
			}()

			if panicked != tt.wantErr {
				t.Fatalf("panicked = %v, wantErr %v", panicked, tt.wantErr)
			}

			if !tt.wantErr && !reflect.DeepEqual(rec.Code, tt.want) {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}
