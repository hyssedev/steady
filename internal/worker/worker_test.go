package worker

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

// resultsBuffer holds every result a test pool can produce without a reader.
const resultsBuffer = 64

func newTestPool(client *http.Client, in <-chan monitor.Monitor, workers int) (Pool, chan monitor.CheckResult) {
	out := make(chan monitor.CheckResult, resultsBuffer)

	return Pool{workers: workers, in: in, out: out, client: client, log: slog.New(slog.DiscardHandler)}, out
}

// drain returns the buffered results without closing the channel.
func drain(out chan monitor.CheckResult) []monitor.CheckResult {
	var got []monitor.CheckResult

	for len(out) > 0 {
		got = append(got, <-out)
	}

	return got
}

func TestWorkerStoresChecks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		status    int
		url       string
		cancelled bool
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

			p, out := newTestPool(srv.Client(), nil, 1)
			job := monitor.Monitor{ID: 7, Name: "Test", URL: srv.URL}
			if tt.url != "" {
				job.URL = tt.url
			}

			p.check(ctx, job)

			saved := drain(out)

			// timing fields are not deterministic and error text is not under test
			var gotErr bool

			for i := range saved {
				saved[i].CheckedAt = time.Time{}
				saved[i].LatencyMs = 0
				gotErr = gotErr || saved[i].Err != nil
				saved[i].Err = nil
			}

			if gotErr != tt.wantErr {
				t.Errorf("stored error = %v, want %v", gotErr, tt.wantErr)
			}

			if !reflect.DeepEqual(saved, tt.want) {
				t.Errorf("saved = %+v, want %+v", saved, tt.want)
			}
		})
	}
}

func TestRunReturns(t *testing.T) {
	t.Parallel()

	const exitTimeout = 5 * time.Second

	tests := []struct {
		name      string
		closeChan bool
		hungCheck bool
		want      bool
	}{
		{name: "channel closed", closeChan: true, want: true},
		{name: "context cancelled", want: true},
		{name: "context cancelled during a hung check", hungCheck: true, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			ch := make(chan monitor.Monitor)

			switch {
			case tt.closeChan:
				close(ch)
			case !tt.hungCheck:
				cancel()
			}

			p, _ := newTestPool(&http.Client{}, ch, 2)
			done := make(chan struct{})

			go func() {
				defer close(done)
				p.Run(ctx)
			}()

			if tt.hungCheck {
				startHungCheck(t, ch)
				cancel()
			}

			var got bool

			select {
			case <-done:
				got = true
			case <-time.After(exitTimeout):
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("run returned = %v, want %v", got, tt.want)
			}
		})
	}
}

func startHungCheck(t *testing.T, ch chan<- monitor.Monitor) {
	t.Helper()

	started, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)

		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	// cleanups run last in first out: release the handler, or closing the server waits on it forever
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	ch <- monitor.Monitor{ID: 1, Name: "hung", URL: srv.URL}
	<-started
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

			p, _ := newTestPool(client, nil, 1)
			p.check(t.Context(), monitor.Monitor{ID: 7, Name: "Test", URL: "http://example.invalid"})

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

			p, _ := newTestPool(newClient(clientTimeout), nil, 1)
			for range tt.checks {
				p.check(t.Context(), monitor.Monitor{ID: 7, Name: "Test", URL: srv.URL})
			}

			if got := conns.Load(); got != tt.want {
				t.Errorf("connections = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRunProcessesJobs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		workers int
		jobs    int
		want    []int64
	}{
		{name: "no jobs", workers: 3},
		{name: "one worker", workers: 1, jobs: 4, want: []int64{1, 2, 3, 4}},
		{name: "more workers than jobs", workers: 5, jobs: 2, want: []int64{1, 2}},
		{name: "many jobs across workers", workers: 3, jobs: 20, want: seq(20)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			// closing a buffered channel lets Run drain the queued jobs and return without sleeping
			in := make(chan monitor.Monitor, tt.jobs)
			for i := range tt.jobs {
				in <- monitor.Monitor{ID: int64(i + 1), Name: "Test", URL: srv.URL}
			}

			close(in)

			p, out := newTestPool(srv.Client(), in, tt.workers)
			p.Run(t.Context())

			var got []int64
			for r := range out {
				got = append(got, r.MonitorID)
			}

			slices.Sort(got)

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("checked monitors = %v, want %v", got, tt.want)
			}
		})
	}
}

func seq(n int) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = int64(i + 1)
	}

	return out
}

func TestRunWorkersConcurrent(t *testing.T) {
	t.Parallel()

	const releaseTimeout = 2 * time.Second

	tests := []struct {
		name    string
		workers int
		want    int32
	}{
		{name: "one worker", workers: 1, want: 1},
		{name: "three workers", workers: 3, want: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var inFlight, peak atomic.Int32

			release := make(chan struct{})

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				n := inFlight.Add(1)
				defer inFlight.Add(-1)

				for {
					old := peak.Load()
					if n <= old || peak.CompareAndSwap(old, n) {
						break
					}
				}

				// hold requests until every worker is busy, or give up if the pool is not concurrent
				if n == tt.want {
					close(release)
				}

				select {
				case <-release:
				case <-time.After(releaseTimeout):
				}

				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			in := make(chan monitor.Monitor, tt.workers)
			for i := range tt.workers {
				in <- monitor.Monitor{ID: int64(i + 1), Name: "Test", URL: srv.URL}
			}

			close(in)

			p, _ := newTestPool(srv.Client(), in, tt.workers)
			p.Run(t.Context())

			if got := peak.Load(); got != tt.want {
				t.Errorf("peak concurrent checks = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestCheckSendsUserAgent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want string
	}{
		{name: "identifies the checker", want: userAgent},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got atomic.Value

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got.Store(r.UserAgent())
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			p, _ := newTestPool(srv.Client(), nil, 1)
			p.check(t.Context(), monitor.Monitor{ID: 7, Name: "Test", URL: srv.URL})

			if !reflect.DeepEqual(got.Load(), tt.want) {
				t.Errorf("user agent = %v, want %q", got.Load(), tt.want)
			}
		})
	}
}
