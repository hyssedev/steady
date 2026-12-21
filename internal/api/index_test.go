package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIndexPage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		method       string
		path         string
		wantCode     int
		wantContains string
	}{
		{
			name:         "root serves the page",
			method:       http.MethodGet,
			path:         "/",
			wantCode:     http.StatusOK,
			wantContains: "Steady",
		},
		{name: "wrong method", method: http.MethodPost, path: "/", wantCode: http.StatusMethodNotAllowed},
		{name: "only the root path", method: http.MethodGet, path: "/missing", wantCode: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			newTestHandler(
				t,
				fakeStore{},
			).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil))

			if rec.Code != tt.wantCode {
				t.Fatalf("%s %s status = %d, want %d", tt.method, tt.path, rec.Code, tt.wantCode)
			}

			if !strings.Contains(rec.Body.String(), tt.wantContains) {
				t.Errorf("%s %s body does not contain %q", tt.method, tt.path, tt.wantContains)
			}
		})
	}
}
