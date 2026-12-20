package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

const (
	saveTimeout = 5 * time.Second

	// lets operators recognize and allowlist the checker
	userAgent = "Steady/1.0"

	// bounds how much of a response body is read so an endless one can't hold a worker
	maxBodyDrain = 64 << 10
)

type checkSaver interface {
	SaveCheck(ctx context.Context, r monitor.CheckResult) error
}

type Pool struct {
	workers int
	in      <-chan monitor.Monitor
	db      checkSaver
	client  *http.Client
	log     *slog.Logger
}

func New(
	workers int,
	timeout time.Duration,
	in <-chan monitor.Monitor,
	db checkSaver,
	log *slog.Logger,
) Pool {
	return Pool{
		workers: workers,
		in:      in,
		db:      db,
		client:  newClient(timeout),
		log:     log,
	}
}

// Run blocks until ctx is cancelled or the input channel is closed and every worker has returned
func (p Pool) Run(ctx context.Context) {
	var wg sync.WaitGroup

	for range p.workers {
		wg.Go(func() { p.work(ctx) })
	}

	wg.Wait()
}

func (p Pool) work(ctx context.Context) {
	for {
		select {
		case job, ok := <-p.in:
			if !ok {
				return
			}

			p.check(ctx, job)
		case <-ctx.Done():
			return
		}
	}
}

func (p Pool) check(ctx context.Context, job monitor.Monitor) {
	startedAt := time.Now()
	result := monitor.CheckResult{MonitorID: job.ID, CheckedAt: startedAt}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, job.URL, nil)
	if err != nil {
		p.log.WarnContext(ctx, "creating request failed", "monitor", job.Name, "err", withoutURL(err))

		result.Err = fmt.Errorf("creating request: %w", err)
		p.save(ctx, job.Name, result)

		return
	}

	req.Header.Set("User-Agent", userAgent)

	resp, err := p.client.Do(req)

	// time to response headers, the body drain is not included
	result.LatencyMs = time.Since(startedAt).Milliseconds()

	if err != nil {
		// aborted by shutdown, not a real failure
		if ctx.Err() != nil {
			return
		}

		p.log.WarnContext(ctx, "check failed", "monitor", job.Name, "err", withoutURL(err))

		result.Err = err
		p.save(ctx, job.Name, result)

		return
	}

	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyDrain))
	_ = resp.Body.Close()

	p.log.DebugContext(ctx, "check done", "monitor", job.Name, "status", resp.StatusCode)

	result.StatusCode = resp.StatusCode
	result.Success = resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusBadRequest

	p.save(ctx, job.Name, result)
}

// save ignores cancellation so a finished check is still stored on shutdown
func (p Pool) save(ctx context.Context, name string, result monitor.CheckResult) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()

	if err := p.db.SaveCheck(ctx, result); err != nil {
		p.log.ErrorContext(ctx, "saving check failed", "monitor", name, "err", err)
	}
}

// withoutURL drops the url from request errors
func withoutURL(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return urlErr.Err
	}

	return err
}

func newClient(timeout time.Duration) *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		// a fresh connection per check so latency includes dns, tcp and tls and a stale keep-alive can't fail a check
		DisableKeepAlives: true,
		// the body is discarded, so skip decompressing it
		DisableCompression: true,
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}
}
