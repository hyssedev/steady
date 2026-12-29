package database

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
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

func openTestDB(tb testing.TB, name string) Database {
	tb.Helper()

	db, err := Open(tb.Context(), filepath.Join(tb.TempDir(), name), slog.New(slog.DiscardHandler))
	if err != nil {
		tb.Fatal(err)
	}

	tb.Cleanup(func() {
		if err := db.Close(); err != nil {
			tb.Error(err)
		}
	})

	return db
}

func openBench(b *testing.B) (Database, int64) {
	b.Helper()

	database := openTestDB(b, "bench.db")

	monitors, err := database.SyncMonitors(
		b.Context(),
		[]monitor.Monitor{{Name: "Benchmark", URL: "https://example.com"}},
	)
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
				t.Cleanup(func() {
					if closeErr := db.Close(); closeErr != nil {
						t.Error(closeErr)
					}
				})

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
	Rows          int64
}

func TestSaveChecks(t *testing.T) {
	t.Parallel()

	checkedAt := time.UnixMilli(1_700_000_000_123)

	tests := []struct {
		name      string
		result    monitor.CheckResult
		useMonID  bool
		duplicate bool
		want      storedCheck
		wantErr   bool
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
				Rows:          1,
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
				Rows:          1,
			},
		},
		{
			name:     "long error is capped",
			useMonID: true,
			result: monitor.CheckResult{
				CheckedAt: checkedAt,
				LatencyMs: 5,
				Err:       errors.New(strings.Repeat("x", maxErrorBytes+50)),
			},
			want: storedCheck{
				SuccessType:   "integer",
				LatencyMs:     5,
				Error:         sql.NullString{String: strings.Repeat("x", maxErrorBytes), Valid: true},
				CheckedAtType: "integer",
				CheckedAt:     1_700_000_000_123,
				Rows:          1,
			},
		},
		{
			name:      "same monitor and millisecond twice keeps one row",
			useMonID:  true,
			duplicate: true,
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
				Rows:          1,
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

			db := openTestDB(t, "check.db")

			monitors, err := db.SyncMonitors(t.Context(), []monitor.Monitor{{Name: "Test", URL: "https://example.com"}})
			if err != nil {
				t.Fatal(err)
			}

			if tt.useMonID {
				tt.result.MonitorID = monitors[0].ID
			}

			batch := []monitor.CheckResult{tt.result}
			if tt.duplicate {
				batch = append(batch, tt.result)
			}

			err = db.SaveChecks(t.Context(), batch)
			if (err != nil) != tt.wantErr {
				t.Fatalf("SaveChecks() error = %v, wantErr %v", err, tt.wantErr)
			}

			var got storedCheck

			if !tt.wantErr {
				if err := db.db.QueryRowContext(t.Context(), `
					SELECT typeof(success), success, status_code, latency_ms, error, typeof(checked_at), checked_at,
						(SELECT COUNT(*) FROM checks)
					FROM checks`).Scan(
					&got.SuccessType, &got.Success, &got.StatusCode, &got.LatencyMs,
					&got.Error, &got.CheckedAtType, &got.CheckedAt, &got.Rows,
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

			db := openTestDB(t, "sync.db")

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

type monitorRow struct {
	ID     int64
	URL    string
	Active bool
}

func TestSyncMonitorsActive(t *testing.T) {
	t.Parallel()

	a := monitor.Monitor{Name: "A", URL: "https://a.example.com"}
	b := monitor.Monitor{Name: "B", URL: "https://b.example.com"}

	tests := []struct {
		name    string
		rounds  [][]monitor.Monitor
		want    []monitorRow
		wantErr bool
	}{
		{
			name:   "synced monitors are active",
			rounds: [][]monitor.Monitor{{a, b}},
			want:   []monitorRow{{1, a.URL, true}, {2, b.URL, true}},
		},
		{
			name:   "removed from the config is inactive",
			rounds: [][]monitor.Monitor{{a, b}, {a}},
			want:   []monitorRow{{1, a.URL, true}, {2, b.URL, false}},
		},
		{
			name:   "added back is active under the same id",
			rounds: [][]monitor.Monitor{{a, b}, {a}, {a, b}},
			want:   []monitorRow{{1, a.URL, true}, {2, b.URL, true}},
		},
		{
			name:   "empty config leaves every monitor inactive",
			rounds: [][]monitor.Monitor{{a, b}, {}},
			want:   []monitorRow{{1, a.URL, false}, {2, b.URL, false}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := openTestDB(t, "active.db")

			var err error
			for _, round := range tt.rounds {
				_, syncErr := db.SyncMonitors(t.Context(), round)
				err = errors.Join(err, syncErr)
			}

			if (err != nil) != tt.wantErr {
				t.Fatalf("SyncMonitors() error = %v, wantErr %v", err, tt.wantErr)
			}

			if got := monitorRows(t, db); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("monitors = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func monitorRows(t *testing.T, db Database) []monitorRow {
	t.Helper()

	rows, err := db.db.QueryContext(t.Context(), "SELECT id, url, active FROM monitors ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	got := []monitorRow{}

	for rows.Next() {
		var r monitorRow
		if err := rows.Scan(&r.ID, &r.URL, &r.Active); err != nil {
			t.Fatal(err)
		}

		got = append(got, r)
	}

	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	return got
}

func TestListStatuses(t *testing.T) {
	t.Parallel()

	older := time.UnixMilli(1_700_000_000_000)
	newer := time.UnixMilli(1_700_000_030_000)

	tests := []struct {
		name    string
		sync    []monitor.Monitor
		checks  []monitor.CheckResult
		resync  []monitor.Monitor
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
			want: []monitor.Status{{ID: 1, Name: "A", URL: "https://a.example.com"}},
		},
		{
			name: "latest check wins whatever the insert order",
			sync: []monitor.Monitor{{Name: "A", URL: "https://a.example.com"}},
			checks: []monitor.CheckResult{
				{MonitorID: 1, CheckedAt: newer, Success: true, StatusCode: http.StatusOK, LatencyMs: 20},
				{MonitorID: 1, CheckedAt: older, StatusCode: http.StatusInternalServerError, LatencyMs: 90},
			},
			want: []monitor.Status{{
				ID: 1, Name: "A", URL: "https://a.example.com",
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
				ID: 1, Name: "A", URL: "https://a.example.com",
				LastCheckedAt: older,
				LastLatencyMs: 5,
				LastError:     "boom",
			}},
		},
		{
			name: "listed in the config order after a reorder",
			sync: []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			},
			resync: []monitor.Monitor{
				{Name: "B", URL: "https://b.example.com"},
				{Name: "C", URL: "https://c.example.com"},
				{Name: "A", URL: "https://a.example.com"},
			},
			want: []monitor.Status{
				{ID: 2, Name: "B", URL: "https://b.example.com"},
				{ID: 3, Name: "C", URL: "https://c.example.com"},
				{ID: 1, Name: "A", URL: "https://a.example.com"},
			},
		},
		{
			name: "checks are not mixed between monitors",
			sync: []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			},
			checks: []monitor.CheckResult{
				{MonitorID: 2, CheckedAt: newer, Success: true, StatusCode: http.StatusOK},
			},
			want: []monitor.Status{
				{ID: 1, Name: "A", URL: "https://a.example.com"},
				{
					ID: 2, Name: "B", URL: "https://b.example.com",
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
		{
			name: "monitors removed from the config are left out",
			sync: []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			},
			checks: []monitor.CheckResult{
				{MonitorID: 1, CheckedAt: older, Success: true, StatusCode: http.StatusOK, LatencyMs: 20},
				{MonitorID: 2, CheckedAt: older, Success: true, StatusCode: http.StatusOK, LatencyMs: 30},
			},
			resync: []monitor.Monitor{{Name: "B", URL: "https://b.example.com"}},
			want: []monitor.Status{{
				ID: 2, Name: "B", URL: "https://b.example.com",
				LastCheckedAt:  older,
				LastSuccess:    true,
				LastStatusCode: http.StatusOK,
				LastLatencyMs:  30,
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := openTestDB(t, "status.db")

			if _, err := db.SyncMonitors(t.Context(), tt.sync); err != nil {
				t.Fatal(err)
			}

			if err := db.SaveChecks(t.Context(), tt.checks); err != nil {
				t.Fatal(err)
			}

			if tt.resync != nil {
				if _, err := db.SyncMonitors(t.Context(), tt.resync); err != nil {
					t.Fatal(err)
				}
			}

			if tt.closeDB {
				if err := db.db.Close(); err != nil {
					t.Fatal(err)
				}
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
		resync  []monitor.Monitor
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
		{
			name: "monitors removed from the config are left out",
			sync: []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			},
			checks: []monitor.CheckResult{
				{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true},
				{MonitorID: 2, CheckedAt: day0.Add(time.Hour)},
			},
			resync: []monitor.Monitor{{Name: "B", URL: "https://b.example.com"}},
			since:  day0,
			want:   []monitor.DayStats{{MonitorID: 2, Day: day0, Checks: 1, Failed: 1}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := openTestDB(t, "daily.db")

			if _, err := db.SyncMonitors(t.Context(), tt.sync); err != nil {
				t.Fatal(err)
			}

			if err := db.SaveChecks(t.Context(), tt.checks); err != nil {
				t.Fatal(err)
			}

			if tt.resync != nil {
				if _, err := db.SyncMonitors(t.Context(), tt.resync); err != nil {
					t.Fatal(err)
				}
			}

			if tt.closeDB {
				if err := db.db.Close(); err != nil {
					t.Fatal(err)
				}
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

func TestDeleteChecksBefore(t *testing.T) {
	t.Parallel()

	cutoff := time.UnixMilli(1_700_000_000_000)
	twoMonitors := []monitor.Monitor{
		{Name: "A", URL: "https://a.example.com"},
		{Name: "B", URL: "https://b.example.com"},
	}
	checksAt := func(monitorID int64, offsets ...time.Duration) []monitor.CheckResult {
		checks := make([]monitor.CheckResult, 0, len(offsets))
		for _, offset := range offsets {
			checks = append(checks, monitor.CheckResult{MonitorID: monitorID, CheckedAt: cutoff.Add(offset)})
		}

		return checks
	}

	type result struct {
		deleted   int64
		remaining []int64
	}

	tests := []struct {
		name      string
		checks    []monitor.CheckResult
		batchSize int64
		closeDB   bool
		want      result
		wantErr   bool
	}{
		{
			name:      "no checks",
			batchSize: deleteBatchSize,
			want:      result{remaining: []int64{}},
		},
		{
			name:      "nothing old enough",
			checks:    checksAt(1, 0, time.Hour),
			batchSize: deleteBatchSize,
			want:      result{remaining: []int64{cutoff.UnixMilli(), cutoff.Add(time.Hour).UnixMilli()}},
		},
		{
			name: "old checks of every monitor are deleted, the cutoff itself is kept",
			checks: append(
				checksAt(1, -2*time.Hour, -time.Millisecond, 0),
				checksAt(2, -time.Hour, time.Hour)...,
			),
			batchSize: deleteBatchSize,
			want: result{
				deleted:   3,
				remaining: []int64{cutoff.UnixMilli(), cutoff.Add(time.Hour).UnixMilli()},
			},
		},
		{
			name:      "more than one batch",
			checks:    checksAt(1, -5*time.Hour, -4*time.Hour, -3*time.Hour, -2*time.Hour, -time.Hour),
			batchSize: 2,
			want:      result{deleted: 5, remaining: []int64{}},
		},
		{
			name:      "exact multiple of the batch size",
			checks:    checksAt(1, -4*time.Hour, -3*time.Hour, -2*time.Hour, -time.Hour, time.Hour),
			batchSize: 2,
			want:      result{deleted: 4, remaining: []int64{cutoff.Add(time.Hour).UnixMilli()}},
		},
		{
			name:      "closed database",
			batchSize: deleteBatchSize,
			closeDB:   true,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := openTestDB(t, "delete.db")

			if _, err := db.SyncMonitors(t.Context(), twoMonitors); err != nil {
				t.Fatal(err)
			}

			if err := db.SaveChecks(t.Context(), tt.checks); err != nil {
				t.Fatal(err)
			}

			if tt.closeDB {
				if err := db.db.Close(); err != nil {
					t.Fatal(err)
				}
			}

			deleted, err := db.deleteChecksBefore(t.Context(), cutoff, tt.batchSize)
			if (err != nil) != tt.wantErr {
				t.Fatalf("deleteChecksBefore() error = %v, wantErr %v", err, tt.wantErr)
			}

			if tt.wantErr {
				return
			}

			got := result{deleted: deleted, remaining: remainingCheckTimes(t, db)}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("deleteChecksBefore() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func remainingCheckTimes(t *testing.T, db Database) []int64 {
	t.Helper()

	rows, err := db.db.QueryContext(t.Context(), "SELECT checked_at FROM checks ORDER BY checked_at")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	times := []int64{}

	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			t.Fatal(err)
		}

		times = append(times, at)
	}

	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	return times
}

func TestTruncate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		n    int
		want string
	}{
		{name: "shorter than the limit", in: "timeout", n: 10, want: "timeout"},
		{name: "exactly the limit", in: "timeout", n: 7, want: "timeout"},
		{name: "cut at the limit", in: "connection refused", n: 10, want: "connection"},
		{name: "never splits a multi-byte rune", in: "aé", n: 2, want: "a"},
		{name: "keeps a whole multi-byte rune", in: "aéb", n: 3, want: "aé"},
		{name: "empty", in: "", n: 5, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := truncate(tt.in, tt.n); got != tt.want {
				t.Errorf("truncate(%q, %d) = %q, want %q", tt.in, tt.n, got, tt.want)
			}
		})
	}
}

type dayRow struct {
	MonitorID int64
	Day       int64
	Checks    int64
	Failed    int64
}

func TestSaveChecksDailyStats(t *testing.T) {
	t.Parallel()

	day0 := time.UnixMilli(1_699_920_000_000).UTC()
	dayNum := day0.UnixMilli() / dayMs

	tests := []struct {
		name    string
		batches [][]monitor.CheckResult
		want    []dayRow
		wantErr bool
	}{
		{
			name: "counts checks and failures per monitor and day",
			batches: [][]monitor.CheckResult{{
				{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true},
				{MonitorID: 1, CheckedAt: day0.Add(2 * time.Hour)},
				{MonitorID: 2, CheckedAt: day0.Add(time.Hour), Success: true},
			}},
			want: []dayRow{
				{MonitorID: 1, Day: dayNum, Checks: 2, Failed: 1},
				{MonitorID: 2, Day: dayNum, Checks: 1},
			},
		},
		{
			name: "midnight starts a new day",
			batches: [][]monitor.CheckResult{{
				{MonitorID: 1, CheckedAt: day0.Add(24*time.Hour - time.Millisecond), Success: true},
				{MonitorID: 1, CheckedAt: day0.Add(24 * time.Hour)},
			}},
			want: []dayRow{
				{MonitorID: 1, Day: dayNum, Checks: 1},
				{MonitorID: 1, Day: dayNum + 1, Checks: 1, Failed: 1},
			},
		},
		{
			name: "adds up across batches",
			batches: [][]monitor.CheckResult{
				{{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true}},
				{{MonitorID: 1, CheckedAt: day0.Add(2 * time.Hour)}},
			},
			want: []dayRow{{MonitorID: 1, Day: dayNum, Checks: 2, Failed: 1}},
		},
		{
			name: "an ignored duplicate is not counted",
			batches: [][]monitor.CheckResult{
				{{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true}},
				{{MonitorID: 1, CheckedAt: day0.Add(time.Hour)}},
			},
			want: []dayRow{{MonitorID: 1, Day: dayNum, Checks: 1}},
		},
		{
			name: "a failed batch counts nothing",
			batches: [][]monitor.CheckResult{{
				{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true},
				{MonitorID: 999, CheckedAt: day0.Add(time.Hour)},
			}},
			want:    []dayRow{},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := openTestDB(t, "daily_stats.db")

			if _, err := db.SyncMonitors(t.Context(), []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			}); err != nil {
				t.Fatal(err)
			}

			var err error
			for _, batch := range tt.batches {
				err = errors.Join(err, db.SaveChecks(t.Context(), batch))
			}

			if (err != nil) != tt.wantErr {
				t.Fatalf("SaveChecks() error = %v, wantErr %v", err, tt.wantErr)
			}

			if got := dailyStatsRows(t, db); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("daily_stats = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func dailyStatsRows(t *testing.T, db Database) []dayRow {
	t.Helper()

	rows, err := db.db.QueryContext(t.Context(),
		"SELECT monitor_id, day, checks, failed FROM daily_stats ORDER BY monitor_id, day")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rows.Close() }()

	got := []dayRow{}

	for rows.Next() {
		var r dayRow
		if err := rows.Scan(&r.MonitorID, &r.Day, &r.Checks, &r.Failed); err != nil {
			t.Fatal(err)
		}

		got = append(got, r)
	}

	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	return got
}

func TestRebuildDailyStatsIfBehind(t *testing.T) {
	t.Parallel()

	day0 := time.UnixMilli(1_699_920_000_000).UTC()
	day1 := day0.Add(24 * time.Hour)
	dayNum := day0.UnixMilli() / dayMs

	tests := []struct {
		name    string
		saved   []monitor.CheckResult
		raw     []monitor.CheckResult
		marker  bool
		want    []dayRow
		wantErr bool
	}{
		{
			name: "empty database stays empty",
			want: []dayRow{},
		},
		{
			name: "checks from before daily stats are counted",
			raw: []monitor.CheckResult{
				{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true},
				{MonitorID: 1, CheckedAt: day0.Add(2 * time.Hour)},
				{MonitorID: 2, CheckedAt: day1.Add(time.Hour), Success: true},
			},
			want: []dayRow{
				{MonitorID: 1, Day: dayNum, Checks: 2, Failed: 1},
				{MonitorID: 2, Day: dayNum + 1, Checks: 1},
			},
		},
		{
			name:   "up to date stats are left alone",
			saved:  []monitor.CheckResult{{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true}},
			marker: true,
			want:   []dayRow{{MonitorID: 1, Day: dayNum, Checks: 99}},
		},
		{
			name:  "stats that start after the oldest check are rebuilt",
			saved: []monitor.CheckResult{{MonitorID: 1, CheckedAt: day1.Add(time.Hour), Success: true}},
			raw:   []monitor.CheckResult{{MonitorID: 1, CheckedAt: day0.Add(time.Hour)}},
			want: []dayRow{
				{MonitorID: 1, Day: dayNum, Checks: 1, Failed: 1},
				{MonitorID: 1, Day: dayNum + 1, Checks: 1},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := openTestDB(t, "rebuild.db")

			if _, err := db.SyncMonitors(t.Context(), []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			}); err != nil {
				t.Fatal(err)
			}

			if err := db.SaveChecks(t.Context(), tt.saved); err != nil {
				t.Fatal(err)
			}

			for _, r := range tt.raw {
				if _, err := db.db.ExecContext(t.Context(),
					"INSERT INTO checks (monitor_id, checked_at, success, latency_ms) VALUES (?, ?, ?, 0)",
					r.MonitorID, r.CheckedAt.UnixMilli(), r.Success,
				); err != nil {
					t.Fatal(err)
				}
			}

			if tt.marker {
				if _, err := db.db.ExecContext(t.Context(), "UPDATE daily_stats SET checks = 99"); err != nil {
					t.Fatal(err)
				}
			}

			err := rebuildDailyStatsIfBehind(t.Context(), db.db)
			if (err != nil) != tt.wantErr {
				t.Fatalf("rebuildDailyStatsIfBehind() error = %v, wantErr %v", err, tt.wantErr)
			}

			if got := dailyStatsRows(t, db); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("daily_stats = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDeleteBefore(t *testing.T) {
	t.Parallel()

	day0 := time.UnixMilli(1_699_920_000_000).UTC()
	dayNum := day0.UnixMilli() / dayMs
	saved := []monitor.CheckResult{
		{MonitorID: 1, CheckedAt: day0.Add(time.Hour), Success: true},
		{MonitorID: 1, CheckedAt: day0.Add(24*time.Hour + time.Hour)},
		{MonitorID: 1, CheckedAt: day0.Add(24*time.Hour + 2*time.Hour), Success: true},
		{MonitorID: 2, CheckedAt: day0.Add(2*24*time.Hour + time.Hour), Success: true},
	}

	type result struct {
		deleted int64
		days    []dayRow
	}

	tests := []struct {
		name    string
		before  time.Time
		closeDB bool
		want    result
		wantErr bool
	}{
		{
			name:   "nothing old enough",
			before: day0,
			want: result{days: []dayRow{
				{MonitorID: 1, Day: dayNum, Checks: 1},
				{MonitorID: 1, Day: dayNum + 1, Checks: 2, Failed: 1},
				{MonitorID: 2, Day: dayNum + 2, Checks: 1},
			}},
		},
		{
			name:   "whole days before the cutoff day go, the cutoff day stays",
			before: day0.Add(24*time.Hour + 90*time.Minute),
			want: result{deleted: 2, days: []dayRow{
				{MonitorID: 1, Day: dayNum + 1, Checks: 2, Failed: 1},
				{MonitorID: 2, Day: dayNum + 2, Checks: 1},
			}},
		},
		{
			name:    "closed database",
			before:  day0,
			closeDB: true,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			db := openTestDB(t, "delete_before.db")

			if _, err := db.SyncMonitors(t.Context(), []monitor.Monitor{
				{Name: "A", URL: "https://a.example.com"},
				{Name: "B", URL: "https://b.example.com"},
			}); err != nil {
				t.Fatal(err)
			}

			if err := db.SaveChecks(t.Context(), saved); err != nil {
				t.Fatal(err)
			}

			if tt.closeDB {
				if err := db.db.Close(); err != nil {
					t.Fatal(err)
				}
			}

			deleted, err := db.DeleteBefore(t.Context(), tt.before)
			if (err != nil) != tt.wantErr {
				t.Fatalf("DeleteBefore() error = %v, wantErr %v", err, tt.wantErr)
			}

			if tt.wantErr {
				return
			}

			got := result{deleted: deleted, days: dailyStatsRows(t, db)}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("DeleteBefore() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
