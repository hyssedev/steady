package worker

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

const (
	saveTimeout = 5 * time.Second

	// bounds how much of a response body is read so an endless one can't hold a worker
	maxBodyDrain = 64 << 10
)

type checkSaver interface {
	SaveCheck(ctx context.Context, r monitor.CheckResult) error
}

type WorkerPool struct {
	ctx     context.Context
	channel chan monitor.Monitor
	db      checkSaver

	client *http.Client
}

func NewWorkerPool(
	ctx context.Context,
	timeout time.Duration,
	channel chan monitor.Monitor,
	db checkSaver,
) WorkerPool {
	return WorkerPool{
		ctx:     ctx,
		channel: channel,
		db:      db,

		client: newClient(timeout),
	}
}

func (wp WorkerPool) Work(wg *sync.WaitGroup) {
	for i := 1; i <= 3; i++ {
		wg.Add(1)

		go func(id int) {
			defer wg.Done()
			NewWorker(wp.ctx, id, wp.client, wp.channel, wp.db).work()
		}(i)
	}
}

type Worker struct {
	ctx     context.Context
	id      int
	client  *http.Client
	channel chan monitor.Monitor

	db checkSaver
}

func NewWorker(
	ctx context.Context,
	id int,
	client *http.Client,
	channel chan monitor.Monitor,
	db checkSaver,
) Worker {
	return Worker{
		ctx:     ctx,
		id:      id,
		client:  client,
		channel: channel,
		db:      db,
	}
}

func (w Worker) work() {
	for {
		select {
		case job, ok := <-w.channel:
			if !ok {
				return
			}

			w.check(job)
		case <-w.ctx.Done():
			return
		}
	}
}

func (w Worker) check(job monitor.Monitor) {
	startedAt := time.Now()
	result := monitor.CheckResult{MonitorID: job.ID, CheckedAt: startedAt}

	req, err := http.NewRequestWithContext(w.ctx, http.MethodGet, job.URL, nil)
	if err != nil {
		fmt.Printf("Error creating request for job %v\n", job.Name)

		result.Err = fmt.Errorf("creating request: %w", err)
		w.save(job.Name, result)

		return
	}

	resp, err := w.client.Do(req)

	// time to response headers, the body drain is not included
	result.LatencyMs = time.Since(startedAt).Milliseconds()

	if err != nil {
		// aborted by shutdown, not a real failure
		if w.ctx.Err() != nil {
			return
		}

		fmt.Printf("Check %v failed, err: %v\n", job.Name, err)

		result.Err = err
		w.save(job.Name, result)

		return
	}

	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBodyDrain))
	_ = resp.Body.Close()

	fmt.Printf("Check done on %v\n", job.Name)

	result.StatusCode = resp.StatusCode
	result.Success = resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusBadRequest

	w.save(job.Name, result)
}

// save ignores cancellation so a finished check is still stored on shutdown
func (w Worker) save(name string, result monitor.CheckResult) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), saveTimeout)
	defer cancel()

	if err := w.db.SaveCheck(ctx, result); err != nil {
		fmt.Printf("Save check %v failed, err: %v\n", name, err)
	}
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
