package database

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

func benchResult(monitorID int64) monitor.CheckResult {
	return monitor.CheckResult{
		MonitorID:  monitorID,
		CheckedAt:  time.Now(),
		Success:    true,
		StatusCode: http.StatusOK,
		LatencyMs:  (12 * time.Millisecond).Milliseconds(),
	}
}

func openBench(b *testing.B) (Database, int64) {
	b.Helper()

	ctx := context.Background()

	database, err := Open(ctx, filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}

	monitors, err := database.SyncMonitors(ctx, []monitor.Monitor{{Name: "Benchmark", URL: "https://example.com"}})
	if err != nil {
		b.Fatal(err)
	}

	return database, monitors[0].ID
}

// BenchmarkSaveChecks reports the cost per stored row, so batch sizes compare directly.
// Batch size 1 is the old one-write-per-result behavior.
func BenchmarkSaveChecks(b *testing.B) {
	for _, size := range []int{1, 10, 100, 1000} {
		b.Run("batch="+strconv.Itoa(size), func(b *testing.B) {
			ctx := context.Background()

			database, id := openBench(b)
			defer database.Close()

			batch := make([]monitor.CheckResult, size)
			for i := range batch {
				batch[i] = benchResult(id)
			}

			b.ReportAllocs()
			b.ResetTimer()

			for range b.N / size {
				if err := database.SaveChecks(ctx, batch); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestConnectForeignKeys(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		path      string
		reconnect bool
		want      int
		wantErr   bool
	}{
		{
			name: "enabled on first connection",
			path: "fk.db",
			want: 1,
		},
		{
			name:      "enabled after reconnect",
			path:      "fk.db",
			reconnect: true,
			want:      1,
		},
		{
			name:    "unwritable path",
			path:    filepath.Join("missing", "dir", "fk.db"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got int

			db, err := connect(t.Context(), filepath.Join(t.TempDir(), tt.path))
			if err == nil {
				defer db.Close()

				if tt.reconnect {
					// no idle connections, so the next query opens a new one
					db.SetMaxIdleConns(0)
				}

				err = db.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&got)
			}

			if (err != nil) != tt.wantErr {
				t.Fatalf("foreign_keys error = %v, wantErr %v", err, tt.wantErr)
			}

			if got != tt.want {
				t.Errorf("foreign_keys = %d, want %d", got, tt.want)
			}
		})
	}
}

type storedCheck struct {
	SuccessType   string
	Success       int64
	StatusCode    sql.NullInt64
	LatencyMs     int64
	Error         sql.NullString
	CheckedAtType string
	CheckedAt     int64
}

func TestSaveChecks(t *testing.T) {
	t.Parallel()

	checkedAt := time.UnixMilli(1_700_000_000_123)

	tests := []struct {
		name     string
		result   monitor.CheckResult
		useMonID bool
		want     storedCheck
		wantErr  bool
	}{
		{
			name:     "success",
			useMonID: true,
			result: monitor.CheckResult{
				CheckedAt:  checkedAt,
				Success:    true,
				StatusCode: http.StatusOK,
				LatencyMs:  12,
			},
			want: storedCheck{
				SuccessType:   "integer",
				Success:       1,
				StatusCode:    sql.NullInt64{Int64: http.StatusOK, Valid: true},
				LatencyMs:     12,
				CheckedAtType: "integer",
				CheckedAt:     1_700_000_000_123,
			},
		},
		{
			name:     "failure without response",
			useMonID: true,
			result: monitor.CheckResult{
				CheckedAt: checkedAt,
				LatencyMs: 5,
				Err:       errors.New("boom"),
			},
			want: storedCheck{
				SuccessType:   "integer",
				LatencyMs:     5,
				Error:         sql.NullString{String: "boom", Valid: true},
				CheckedAtType: "integer",
				CheckedAt:     1_700_000_000_123,
			},
		},
		{
			name:    "unknown monitor",
			result:  monitor.CheckResult{MonitorID: 999, CheckedAt: checkedAt},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, err := Open(t.Context(), filepath.Join(t.TempDir(), "check.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			monitors, err := db.SyncMonitors(t.Context(), []monitor.Monitor{{Name: "Test", URL: "https://example.com"}})
			if err != nil {
				t.Fatal(err)
			}

			if tt.useMonID {
				tt.result.MonitorID = monitors[0].ID
			}

			err = db.SaveChecks(t.Context(), []monitor.CheckResult{tt.result})
			if (err != nil) != tt.wantErr {
				t.Fatalf("SaveChecks() error = %v, wantErr %v", err, tt.wantErr)
			}

			var got storedCheck

			if !tt.wantErr {
				if err := db.db.QueryRowContext(t.Context(), `
					SELECT typeof(success), success, status_code, latency_ms, error, typeof(checked_at), checked_at
					FROM checks`).Scan(
					&got.SuccessType, &got.Success, &got.StatusCode, &got.LatencyMs,
					&got.Error, &got.CheckedAtType, &got.CheckedAt,
				); err != nil {
					t.Fatal(err)
				}
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("stored check = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSyncMonitors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   []monitor.Monitor
		want []monitor.Monitor
	}{
		{
			name: "assigns ids",
			in: []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			},
			want: []monitor.Monitor{
				{ID: 1, Name: "A", URL: "https://a.example.com"},
				{ID: 2, Name: "B", URL: "https://b.example.com"},
			},
		},
		{
			name: "empty",
			in:   []monitor.Monitor{},
			want: []monitor.Monitor{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, err := Open(t.Context(), filepath.Join(t.TempDir(), "sync.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			input := append([]monitor.Monitor{}, tt.in...)

			got, err := db.SyncMonitors(t.Context(), tt.in)
			if err != nil {
				t.Fatal(err)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("SyncMonitors() = %+v, want %+v", got, tt.want)
			}

			if !reflect.DeepEqual(tt.in, input) {
				t.Errorf("SyncMonitors() modified its input: %+v, want %+v", tt.in, input)
			}
		})
	}
}

func TestListStatuses(t *testing.T) {
	t.Parallel()

	older := time.UnixMilli(1_700_000_000_000)
	newer := time.UnixMilli(1_700_000_030_000)

	tests := []struct {
		name    string
		sync    []monitor.Monitor
		checks  []monitor.CheckResult
		closeDB bool
		want    []monitor.Status
		wantErr bool
	}{
		{
			name: "no monitors",
			want: []monitor.Status{},
		},
		{
			name: "never checked",
			sync: []monitor.Monitor{{Name: "A", URL: "https://a.example.com"}},
			want: []monitor.Status{{Monitor: monitor.Monitor{ID: 1, Name: "A", URL: "https://a.example.com"}}},
		},
		{
			name: "latest check wins whatever the insert order",
			sync: []monitor.Monitor{{Name: "A", URL: "https://a.example.com"}},
			checks: []monitor.CheckResult{
				{MonitorID: 1, CheckedAt: newer, Success: true, StatusCode: http.StatusOK, LatencyMs: 20},
				{MonitorID: 1, CheckedAt: older, StatusCode: http.StatusInternalServerError, LatencyMs: 90},
			},
			want: []monitor.Status{{
				Monitor:        monitor.Monitor{ID: 1, Name: "A", URL: "https://a.example.com"},
				LastCheckedAt:  newer,
				LastSuccess:    true,
				LastStatusCode: http.StatusOK,
				LastLatencyMs:  20,
			}},
		},
		{
			name: "failure without response keeps the error",
			sync: []monitor.Monitor{{Name: "A", URL: "https://a.example.com"}},
			checks: []monitor.CheckResult{
				{MonitorID: 1, CheckedAt: older, LatencyMs: 5, Err: errors.New("boom")},
			},
			want: []monitor.Status{{
				Monitor:       monitor.Monitor{ID: 1, Name: "A", URL: "https://a.example.com"},
				LastCheckedAt: older,
				LastLatencyMs: 5,
				LastError:     "boom",
			}},
		},
		{
			name: "checks are not mixed between monitors, ordered by id",
			sync: []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			},
			checks: []monitor.CheckResult{
				{MonitorID: 2, CheckedAt: newer, Success: true, StatusCode: http.StatusOK},
			},
			want: []monitor.Status{
				{Monitor: monitor.Monitor{ID: 1, Name: "A", URL: "https://a.example.com"}},
				{
					Monitor:        monitor.Monitor{ID: 2, Name: "B", URL: "https://b.example.com"},
					LastCheckedAt:  newer,
					LastSuccess:    true,
					LastStatusCode: http.StatusOK,
				},
			},
		},
		{
			name:    "closed database",
			closeDB: true,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, err := Open(t.Context(), filepath.Join(t.TempDir(), "status.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			if _, err := db.SyncMonitors(t.Context(), tt.sync); err != nil {
				t.Fatal(err)
			}

			if err := db.SaveChecks(t.Context(), tt.checks); err != nil {
				t.Fatal(err)
			}

			if tt.closeDB {
				db.db.Close()
			}

			got, err := db.ListStatuses(t.Context())
			if (err != nil) != tt.wantErr {
				t.Fatalf("ListStatuses() error = %v, wantErr %v", err, tt.wantErr)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ListStatuses() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDailyStats(t *testing.T) {
	t.Parallel()

	day0 := time.UnixMilli(1_699_920_000_000).UTC()
	day1 := day0.Add(24 * time.Hour)
	oneMonitor := []monitor.Monitor{{Name: "A", URL: "https://a.example.com"}}

	tests := []struct {
		name    string
		sync    []monitor.Monitor
		checks  []monitor.CheckResult
		since   time.Time
		closeDB bool
		want    []monitor.DayStats
		wantErr bool
	}{
		{
			name:  "no checks",
			sync:  oneMonitor,
			since: day0,
			want:  []monitor.DayStats{},
		},
		{
			name: "counts total and failed per day",
			sync: oneMonitor,
			checks: []monitor.CheckResult{
				{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true},
				{MonitorID: 1, CheckedAt: day0.Add(2 * time.Hour)},
				{MonitorID: 1, CheckedAt: day1.Add(time.Hour), Success: true},
			},
			since: day0,
			want: []monitor.DayStats{
				{MonitorID: 1, Day: day0, Checks: 2, Failed: 1},
				{MonitorID: 1, Day: day1, Checks: 1},
			},
		},
		{
			name: "midnight belongs to the new day",
			sync: oneMonitor,
			checks: []monitor.CheckResult{
				{MonitorID: 1, CheckedAt: day1.Add(-time.Millisecond), Success: true},
				{MonitorID: 1, CheckedAt: day1, Success: true},
			},
			since: day0,
			want: []monitor.DayStats{
				{MonitorID: 1, Day: day0, Checks: 1},
				{MonitorID: 1, Day: day1, Checks: 1},
			},
		},
		{
			name: "monitors are not mixed, ordered by monitor then day",
			sync: []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			},
			checks: []monitor.CheckResult{
				{MonitorID: 2, CheckedAt: day0.Add(time.Hour)},
				{MonitorID: 1, CheckedAt: day1.Add(time.Hour), Success: true},
				{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true},
			},
			since: day0,
			want: []monitor.DayStats{
				{MonitorID: 1, Day: day0, Checks: 1},
				{MonitorID: 1, Day: day1, Checks: 1},
				{MonitorID: 2, Day: day0, Checks: 1, Failed: 1},
			},
		},
		{
			name: "checks before since are left out",
			sync: oneMonitor,
			checks: []monitor.CheckResult{
				{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true},
				{MonitorID: 1, CheckedAt: day1.Add(time.Hour), Success: true},
			},
			since: day1,
			want:  []monitor.DayStats{{MonitorID: 1, Day: day1, Checks: 1}},
		},
		{
			name:    "closed database",
			closeDB: true,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db, err := Open(t.Context(), filepath.Join(t.TempDir(), "daily.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			if _, err := db.SyncMonitors(t.Context(), tt.sync); err != nil {
				t.Fatal(err)
			}

			if err := db.SaveChecks(t.Context(), tt.checks); err != nil {
				t.Fatal(err)
			}

			if tt.closeDB {
				db.db.Close()
			}

			got, err := db.DailyStats(t.Context(), tt.since)
			if (err != nil) != tt.wantErr {
				t.Fatalf("DailyStats() error = %v, wantErr %v", err, tt.wantErr)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("DailyStats() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
