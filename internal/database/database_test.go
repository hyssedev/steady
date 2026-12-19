package database

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

func BenchmarkSaveCheck(b *testing.B) {
	b.Chdir(b.TempDir())

	ctx := context.Background()

	database, err := NewDatabase(ctx)
	if err != nil {
		b.Fatal(err)
	}
	defer database.Close()

	monitors, err := database.SyncMonitors(ctx, []monitor.Monitor{
		{
			Name: "Benchmark",
			URL:  "https://example.com",
		},
	})
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := database.SaveCheck(
				ctx,
				monitors[0].ID,
				true,
				statusCode(http.StatusOK),
				(12 * time.Millisecond).Milliseconds(),
				nil,
			); err != nil {
				b.Error(err)
			}
		}
	})

	b.StopTimer()

	stats := database.DB.Stats()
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
	b.Chdir(b.TempDir())

	ctx := context.Background()

	database, err := NewDatabase(ctx)
	if err != nil {
		b.Fatal(err)
	}
	defer database.Close()

	monitors, err := database.SyncMonitors(ctx, []monitor.Monitor{
		{
			Name: "Benchmark",
			URL:  "https://example.com",
		},
	})
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for b.Loop() {
		if err := database.SaveCheck(
			ctx,
			monitors[0].ID,
			true,
			statusCode(http.StatusOK),
			(12 * time.Millisecond).Milliseconds(),
			nil,
		); err != nil {
			b.Fatal(err)
		}
	}
}

func statusCode(code int) *int {
	return &code
}

func TestOpenForeignKeys(t *testing.T) {
	tests := []struct {
		name      string
		reconnect bool
		want      int
	}{
		{
			name: "enabled on first connection",
			want: 1,
		},
		{
			name:      "enabled after reconnect",
			reconnect: true,
			want:      1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			db, err := open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			if tt.reconnect {
				// no idle connections, so the next query opens a new one
				db.SetMaxIdleConns(0)
			}

			var got int
			if err := db.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&got); err != nil {
				t.Fatal(err)
			}

			if got != tt.want {
				t.Errorf("foreign_keys = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestSaveCheckStoresUnixMillis(t *testing.T) {
	tests := []struct {
		name    string
		success bool
		err     error
	}{
		{
			name:    "success",
			success: true,
		},
		{
			name: "failure",
			err:  errors.New("boom"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			db, err := NewDatabase(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			monitors, err := db.SyncMonitors(t.Context(), []monitor.Monitor{{Name: "Test", URL: "https://example.com"}})
			if err != nil {
				t.Fatal(err)
			}

			before := time.Now().UnixMilli()

			if err := db.SaveCheck(t.Context(), monitors[0].ID, tt.success, nil, 1, tt.err); err != nil {
				t.Fatal(err)
			}

			after := time.Now().UnixMilli()

			var (
				typ string
				at  int64
			)
			if err := db.DB.QueryRowContext(t.Context(), "SELECT typeof(checked_at), checked_at FROM checks").
				Scan(&typ, &at); err != nil {
				t.Fatal(err)
			}

			if typ != "integer" || at < before || at > after {
				t.Errorf("checked_at = %s %d, want integer in [%d, %d]", typ, at, before, after)
			}
		})
	}
}
