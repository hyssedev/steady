package worker

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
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
		url       string
		cancelled bool
		saveOnly  bool
		want      []monitor.CheckResult
		wantErr   bool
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
			name:    "request creation error stored as failure",
			status:  http.StatusOK,
			url:     "http://[::1",
			want:    []monitor.CheckResult{{MonitorID: 7}},
			wantErr: true,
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
			if tt.url != "" {
				job.URL = tt.url
			}

			if tt.saveOnly {
				w.save(job.Name, monitor.CheckResult{MonitorID: job.ID, Success: true, StatusCode: tt.status})
			} else {
				w.check(job)
			}

			// timing fields are not deterministic and error text is not under test
			var gotErr bool

			for i := range saver.saved {
				saver.saved[i].CheckedAt = time.Time{}
				saver.saved[i].LatencyMs = 0
				gotErr = gotErr || saver.saved[i].Err != nil
				saver.saved[i].Err = nil
			}

			if gotErr != tt.wantErr {
				t.Errorf("stored error = %v, want %v", gotErr, tt.wantErr)
			}

			if !reflect.DeepEqual(saver.saved, tt.want) {
				t.Errorf("saved = %+v, want %+v", saver.saved, tt.want)
			}
		})
	}
}

func TestWorkReturns(t *testing.T) {
	t.Parallel()

	const exitTimeout = 5 * time.Second

	tests := []struct {
		name      string
		closeChan bool
		want      bool
	}{
		{name: "channel closed", closeChan: true, want: true},
		{name: "context cancelled", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			ch := make(chan monitor.Monitor)
			if tt.closeChan {
				close(ch)
			} else {
				cancel()
			}

			w := NewWorker(ctx, 1, &http.Client{}, ch, &fakeSaver{})
			done := make(chan struct{})

			go func() {
				defer close(done)
				w.work()
			}()

			var got bool

			select {
			case <-done:
				got = true
			case <-time.After(exitTimeout):
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("work returned = %v, want %v", got, tt.want)
			}
		})
	}
}

// countingBody reads size zero bytes, or a lot more than the cap when size is negative.
type countingBody struct {
	size   int
	read   int
	closed bool
}

func (b *countingBody) Read(p []byte) (int, error) {
	// hard stop so an unbounded drain fails the test instead of hanging it
	if b.size < 0 && b.read >= 4*maxBodyDrain {
		return 0, io.ErrUnexpectedEOF
	}

	if b.size >= 0 {
		remaining := b.size - b.read
		if remaining == 0 {
			return 0, io.EOF
		}

		p = p[:min(len(p), remaining)]
	}

	b.read += len(p)

	return len(p), nil
}

func (b *countingBody) Close() error {
	b.closed = true

	return nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCheckBoundsBodyDrain(t *testing.T) {
	t.Parallel()

	type drained struct {
		Read   int
		Closed bool
	}

	tests := []struct {
		name     string
		bodySize int
		want     drained
	}{
		{name: "empty body", bodySize: 0, want: drained{Read: 0, Closed: true}},
		{name: "small body fully read", bodySize: 1024, want: drained{Read: 1024, Closed: true}},
		{name: "body at the cap", bodySize: maxBodyDrain, want: drained{Read: maxBodyDrain, Closed: true}},
		{name: "endless body capped", bodySize: -1, want: drained{Read: maxBodyDrain, Closed: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			body := &countingBody{size: tt.bodySize}
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
			})}

			w := NewWorker(t.Context(), 1, client, nil, &fakeSaver{})
			w.check(monitor.Monitor{ID: 7, Name: "Test", URL: "http://example.invalid"})

			got := drained{Read: body.read, Closed: body.closed}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("drained = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCheckOpensNewConnection(t *testing.T) {
	t.Parallel()

	const clientTimeout = 5 * time.Second

	tests := []struct {
		name   string
		checks int
		want   int32
	}{
		{name: "single check", checks: 1, want: 1},
		{name: "every check dials again", checks: 3, want: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var conns atomic.Int32

			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateNew {
					conns.Add(1)
				}
			}

			srv.Start()
			defer srv.Close()

			w := NewWorker(t.Context(), 1, newClient(clientTimeout), nil, &fakeSaver{})
			for range tt.checks {
				w.check(monitor.Monitor{ID: 7, Name: "Test", URL: srv.URL})
			}

			if got := conns.Load(); got != tt.want {
				t.Errorf("connections = %d, want %d", got, tt.want)
			}
		})
	}
}
