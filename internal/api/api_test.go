package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

const testInterval = 30 * time.Second

func testNow() time.Time {
	return time.Date(2026, time.December, 21, 12, 51, 39, 0, time.UTC)
}

type fakeStore struct {
	statuses []monitor.Status
	stats    []monitor.DayStats
	err      error
	statsErr error
}

func (f fakeStore) ListStatuses(context.Context) ([]monitor.Status, error) {
	return f.statuses, f.err
}

func (f fakeStore) DailyStats(context.Context, time.Time) ([]monitor.DayStats, error) {
	return f.stats, f.statsErr
}

func newTestHandler(t *testing.T, store monitorStore) http.Handler {
	t.Helper()

	handler, err := newHandler(slog.New(slog.DiscardHandler), store, testInterval, testNow)
	if err != nil {
		t.Fatal(err)
	}

	return handler
}

func TestNewHandlerRoutes(t *testing.T) {
	t.Parallel()

	checkedAt := time.UnixMilli(1_700_000_000_000)

	tests := []struct {
		name     string
		method   string
		path     string
		store    fakeStore
		wantCode int
		want     string
	}{
		{
			name:     "no monitors is an empty array",
			method:   http.MethodGet,
			path:     "/api/monitors",
			store:    fakeStore{statuses: []monitor.Status{}},
			wantCode: http.StatusOK,
			want:     "[]\n",
		},
		{
			name:   "never checked monitor has a null last check",
			method: http.MethodGet,
			path:   "/api/monitors",
			store: fakeStore{statuses: []monitor.Status{
				{Monitor: monitor.Monitor{ID: 1, Name: "A", URL: "https://a.example.com"}},
			}},
			wantCode: http.StatusOK,
			want:     `[{"id":1,"name":"A","url":"https://a.example.com","last_check":null}]` + "\n",
		},
		{
			name:   "successful and failed checks",
			method: http.MethodGet,
			path:   "/api/monitors",
			store: fakeStore{statuses: []monitor.Status{
				{
					Monitor:        monitor.Monitor{ID: 1, Name: "A", URL: "https://a.example.com"},
					LastCheckedAt:  checkedAt,
					LastSuccess:    true,
					LastStatusCode: http.StatusOK,
					LastLatencyMs:  12,
				},
				{
					Monitor:       monitor.Monitor{ID: 2, Name: "B", URL: "https://b.example.com"},
					LastCheckedAt: checkedAt,
					LastLatencyMs: 5,
					LastError:     "boom",
				},
			}},
			wantCode: http.StatusOK,
			want: `[{"id":1,"name":"A","url":"https://a.example.com","last_check":` +
				`{"checked_at":"2023-11-14T22:13:20Z","success":true,"status_code":200,"latency_ms":12}},` +
				`{"id":2,"name":"B","url":"https://b.example.com","last_check":` +
				`{"checked_at":"2023-11-14T22:13:20Z","success":false,"latency_ms":5,"error":"boom"}}]` + "\n",
		},
		{
			name:     "store failure hides the cause",
			method:   http.MethodGet,
			path:     "/api/monitors",
			store:    fakeStore{err: errors.New("disk on fire")},
			wantCode: http.StatusInternalServerError,
			want:     "500 - Internal Server Error\n",
		},
		{
			name:     "wrong method",
			method:   http.MethodPost,
			path:     "/api/monitors",
			wantCode: http.StatusMethodNotAllowed,
			want:     "Method Not Allowed\n",
		},
		{
			name:     "unknown path",
			method:   http.MethodGet,
			path:     "/nope",
			wantCode: http.StatusNotFound,
			want:     "404 page not found\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			handler := newTestHandler(t, tt.store)

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil))

			if rec.Code != tt.wantCode {
				t.Errorf("%s %s status = %d, want %d", tt.method, tt.path, rec.Code, tt.wantCode)
			}

			if got := rec.Body.String(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s %s body = %q, want %q", tt.method, tt.path, got, tt.want)
			}
		})
	}
}
