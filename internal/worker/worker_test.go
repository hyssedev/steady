package worker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

type fakeSaver struct {
	saved []monitor.CheckResult
}

// SaveCheck fails on a cancelled context, like the real database does.
func (f *fakeSaver) SaveCheck(ctx context.Context, r monitor.CheckResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	f.saved = append(f.saved, r)

	return nil
}

func TestWorkerStoresChecks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		status    int
		cancelled bool
		saveOnly  bool
		want      []monitor.CheckResult
	}{
		{
			name:   "successful check stored",
			status: http.StatusOK,
			want:   []monitor.CheckResult{{MonitorID: 7, Success: true, StatusCode: http.StatusOK}},
		},
		{
			name:   "server error stored as failure",
			status: http.StatusInternalServerError,
			want:   []monitor.CheckResult{{MonitorID: 7, StatusCode: http.StatusInternalServerError}},
		},
		{
			name:      "check aborted by shutdown not stored",
			status:    http.StatusOK,
			cancelled: true,
		},
		{
			name:      "finished check stored after shutdown",
			status:    http.StatusOK,
			cancelled: true,
			saveOnly:  true,
			want:      []monitor.CheckResult{{MonitorID: 7, Success: true, StatusCode: http.StatusOK}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()

			ctx, cancel := context.WithCancel(t.Context())
			if tt.cancelled {
				cancel()
			}
			defer cancel()

			saver := &fakeSaver{}
			w := NewWorker(ctx, 1, srv.Client(), nil, saver)
			job := monitor.Monitor{ID: 7, Name: "Test", URL: srv.URL}

			if tt.saveOnly {
				w.save(job.Name, monitor.CheckResult{MonitorID: job.ID, Success: true, StatusCode: tt.status})
			} else {
				w.check(job)
			}

			// timing fields are not deterministic
			for i := range saver.saved {
				saver.saved[i].CheckedAt = time.Time{}
				saver.saved[i].LatencyMs = 0
			}

			if !reflect.DeepEqual(saver.saved, tt.want) {
				t.Errorf("saved = %+v, want %+v", saver.saved, tt.want)
			}
		})
	}
}
