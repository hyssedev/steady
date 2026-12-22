package retention

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"
)

type fakeDeleter struct {
	err       error
	stopAfter int
	cancel    context.CancelFunc
	cutoffs   []time.Time
}

func (f *fakeDeleter) DeleteChecksBefore(_ context.Context, before time.Time) (int64, error) {
	if len(f.cutoffs) == f.stopAfter {
		return 0, context.Canceled
	}

	f.cutoffs = append(f.cutoffs, before)
	if len(f.cutoffs) == f.stopAfter {
		f.cancel()
	}

	return 1, f.err
}

// a missing clean fails fast instead of hanging until the test binary times out
const runTimeout = time.Second

func TestCleanerRun(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.December, 22, 12, 0, 0, 0, time.UTC)
	keep := 90 * 24 * time.Hour
	cutoff := now.Add(-keep)

	tests := []struct {
		name      string
		err       error
		every     time.Duration
		stopAfter int
		want      []time.Time
	}{
		{
			name:      "cleans at startup",
			every:     time.Hour,
			stopAfter: 1,
			want:      []time.Time{cutoff},
		},
		{
			name:      "cleans again on every tick",
			every:     time.Millisecond,
			stopAfter: 3,
			want:      []time.Time{cutoff, cutoff, cutoff},
		},
		{
			name:      "keeps running after an error",
			err:       errors.New("disk full"),
			every:     time.Millisecond,
			stopAfter: 2,
			want:      []time.Time{cutoff, cutoff},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithTimeout(t.Context(), runTimeout)
			defer cancel()

			db := &fakeDeleter{err: tt.err, stopAfter: tt.stopAfter, cancel: cancel}
			c := newCleaner(db, keep, tt.every, func() time.Time { return now }, slog.New(slog.DiscardHandler))

			c.Run(ctx)

			if !reflect.DeepEqual(db.cutoffs, tt.want) {
				t.Errorf("cutoffs = %v, want %v", db.cutoffs, tt.want)
			}
		})
	}
}
