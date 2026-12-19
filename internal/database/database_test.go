package database

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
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

func BenchmarkSaveCheck(b *testing.B) {
	ctx := context.Background()

	database, id := openBench(b)
	defer database.Close()

	b.ResetTimer()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := database.SaveCheck(ctx, benchResult(id)); err != nil {
				b.Error(err)
			}
		}
	})

	b.StopTimer()

	stats := database.db.Stats()
	b.Logf(
		"writes/sec=%.0f wait_count=%d wait_duration=%s open=%d in_use=%d idle=%d",
		float64(b.N)/b.Elapsed().Seconds(),
		stats.WaitCount,
		stats.WaitDuration,
		stats.OpenConnections,
		stats.InUse,
		stats.Idle,
	)
}

func BenchmarkSaveCheckSequential(b *testing.B) {
	ctx := context.Background()

	database, id := openBench(b)
	defer database.Close()

	b.ResetTimer()

	for b.Loop() {
		if err := database.SaveCheck(ctx, benchResult(id)); err != nil {
			b.Fatal(err)
		}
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

func TestSaveCheck(t *testing.T) {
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

			err = db.SaveCheck(t.Context(), tt.result)
			if (err != nil) != tt.wantErr {
				t.Fatalf("SaveCheck() error = %v, wantErr %v", err, tt.wantErr)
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
