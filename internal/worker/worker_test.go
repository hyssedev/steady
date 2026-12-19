package worker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hyssedev/steady/internal/database"
	"github.com/hyssedev/steady/internal/monitor"
)

func TestWorkerStoresChecks(t *testing.T) {
	tests := []struct {
		name      string
		cancelled bool
		saveOnly  bool
		want      int
	}{
		{
			name: "check stored",
			want: 1,
		},
		{
			name:      "check aborted by shutdown not stored",
			cancelled: true,
			want:      0,
		},
		{
			name:      "finished check stored after shutdown",
			cancelled: true,
			saveOnly:  true,
			want:      1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			db, err := database.NewDatabase(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer db.DB.Close()

			monitors, err := db.SyncMonitors(t.Context(), []monitor.Monitor{{Name: "Test", URL: srv.URL}})
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(t.Context())
			if tt.cancelled {
				cancel()
			}
			defer cancel()

			w := NewWorker(ctx, 1, srv.Client(), nil, db)

			if tt.saveOnly {
				w.save(monitors[0], true, nil, 1, nil)
			} else {
				w.check(monitors[0])
			}

			var got int
			if err := db.DB.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM checks").Scan(&got); err != nil {
				t.Fatal(err)
			}

			if got != tt.want {
				t.Errorf("stored checks = %d, want %d", got, tt.want)
			}
		})
	}
}
