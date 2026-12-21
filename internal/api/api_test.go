package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestNewHandlerRoutes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method string
		path   string
		want   int
	}{
		{name: "registered route", method: http.MethodGet, path: "/test", want: http.StatusNoContent},
		{name: "second registered route", method: http.MethodGet, path: "/test2", want: http.StatusNoContent},
		{name: "wrong method", method: http.MethodPost, path: "/test", want: http.StatusMethodNotAllowed},
		{name: "unknown path", method: http.MethodGet, path: "/nope", want: http.StatusNotFound},
	}

	handler := NewHandler(slog.New(slog.DiscardHandler))

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil))

			if got := rec.Code; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s %s status = %d, want %d", tt.method, tt.path, got, tt.want)
			}
		})
	}
}
