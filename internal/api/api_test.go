package api

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

const (
	testInterval = 30 * time.Second
	testPageSize = 2
)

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

	handler, err := newHandler(slog.New(slog.DiscardHandler), store, testInterval, testPageSize, testNow)
	if err != nil {
		t.Fatal(err)
	}

	return handler
}
