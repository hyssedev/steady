package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

const (
	// one transaction per batch amortizes the commit cost, a full batch is flushed immediately
	DefaultBatchSize = 100

	// bounds how long a result waits in memory before it is stored
	DefaultFlushInterval = time.Second

	flushTimeout = 5 * time.Second
)

type checkSaver interface {
	SaveChecks(ctx context.Context, results []monitor.CheckResult) error
}

type Writer struct {
	in            <-chan monitor.CheckResult
	db            checkSaver
	batchSize     int
	flushInterval time.Duration
	log           *slog.Logger
}

func NewWriter(
	batchSize int,
	flushInterval time.Duration,
	in <-chan monitor.CheckResult,
	db checkSaver,
	log *slog.Logger,
) Writer {
	return Writer{in: in, db: db, batchSize: batchSize, flushInterval: flushInterval, log: log}
}

// Run stores results in batches until the input channel is closed, then flushes what is left.
// It ignores cancellation on purpose: finished checks are still stored on shutdown.
func (w Writer) Run() {
	batch := make([]monitor.CheckResult, 0, w.batchSize)

	ticker := time.NewTicker(w.flushInterval)
	defer ticker.Stop()

	for {
		select {
		case r, ok := <-w.in:
			if !ok {
				w.flush(batch)

				return
			}

			batch = append(batch, r)
			if len(batch) >= w.batchSize {
				w.flush(batch)
				batch = batch[:0]
			}
		case <-ticker.C:
			w.flush(batch)
			batch = batch[:0]
		}
	}
}

func (w Writer) flush(batch []monitor.CheckResult) {
	if len(batch) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
	defer cancel()

	if err := w.db.SaveChecks(ctx, batch); err != nil {
		w.log.ErrorContext(ctx, "saving checks failed", "count", len(batch), "err", err)
	}
}
