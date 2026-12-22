package retention

import (
	"context"
	"log/slog"
	"time"
)

const cleanInterval = time.Hour

type checkDeleter interface {
	DeleteChecksBefore(ctx context.Context, before time.Time) (int64, error)
}

type Cleaner struct {
	db    checkDeleter
	keep  time.Duration
	every time.Duration
	now   func() time.Time
	log   *slog.Logger
}

func New(db checkDeleter, keep time.Duration, log *slog.Logger) Cleaner {
	return newCleaner(db, keep, cleanInterval, time.Now, log)
}

func newCleaner(
	db checkDeleter,
	keep, every time.Duration,
	now func() time.Time,
	log *slog.Logger,
) Cleaner {
	return Cleaner{db: db, keep: keep, every: every, now: now, log: log}
}

// Run cleans once at startup, so a long downtime does not leave old checks until the first tick
func (c Cleaner) Run(ctx context.Context) {
	ticker := time.NewTicker(c.every)
	defer ticker.Stop()

	for {
		c.clean(ctx)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c Cleaner) clean(ctx context.Context) {
	start := c.now()
	before := start.Add(-c.keep)

	deleted, err := c.db.DeleteChecksBefore(ctx, before)
	if err != nil {
		if ctx.Err() == nil {
			c.log.ErrorContext(ctx, "delete old checks", "err", err)
		}

		return
	}

	if deleted > 0 {
		c.log.InfoContext(ctx, "deleted old checks", "rows", deleted, "before", before, "took", c.now().Sub(start))
	}
}
