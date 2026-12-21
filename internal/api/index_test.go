package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

func TestIndexPage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		method       string
		path         string
		store        fakeStore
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
		{
			name:         "no monitors",
			method:       http.MethodGet,
			path:         "/",
			wantCode:     http.StatusOK,
			wantContains: "No monitors yet",
		},
		{
			name:   "healthy monitor",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{{
				Monitor:       monitor.Monitor{ID: 1, Name: "Main site", URL: "https://example.com/health"},
				LastCheckedAt: time.UnixMilli(1_700_000_000_000),
				LastSuccess:   true, LastStatusCode: 200, LastLatencyMs: 142,
			}}},
			wantCode:     http.StatusOK,
			wantContains: "142 ms",
		},
		{
			name:   "failing monitor",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{{
				Monitor:        monitor.Monitor{ID: 1, Name: "API", URL: "https://api.example.com"},
				LastCheckedAt:  time.UnixMilli(1_700_000_000_000),
				LastStatusCode: 503,
			}}},
			wantCode:     http.StatusOK,
			wantContains: "HTTP 503",
		},
		{
			name:   "never checked",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{{
				Monitor: monitor.Monitor{ID: 1, Name: "Blog", URL: "https://blog.example.com"},
			}}},
			wantCode:     http.StatusOK,
			wantContains: "No data yet",
		},
		{
			name:     "store failure",
			method:   http.MethodGet,
			path:     "/",
			store:    fakeStore{err: errors.New("boom")},
			wantCode: http.StatusInternalServerError,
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
				tt.store,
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
