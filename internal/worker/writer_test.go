package worker

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

type fakeSaver struct {
	mu        sync.Mutex
	saved     []monitor.CheckResult
	failFirst bool
	seen      chan int
}

func (f *fakeSaver) SaveChecks(_ context.Context, results []monitor.CheckResult) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.seen <- len(results)

	if f.failFirst {
		f.failFirst = false

		return errors.New("disk full")
	}

	f.saved = append(f.saved, results...)

	return nil
}

func TestWriterRun(t *testing.T) {
	t.Parallel()

	const waitTimeout = 5 * time.Second

	tests := []struct {
		name      string
		results   int
		batchSize int
		interval  time.Duration
		failFirst bool
		wait      bool
		want      []int64
	}{
		{name: "no results", batchSize: 100, interval: time.Hour},
		{name: "leftovers flushed on close", results: 3, batchSize: 100, interval: time.Hour, want: []int64{1, 2, 3}},
		{
			name:      "full batches flushed",
			results:   4,
			batchSize: 2,
			interval:  time.Hour,
			wait:      true,
			want:      []int64{1, 2, 3, 4},
		},
		{
			name:      "interval flushes partial batch",
			results:   3,
			batchSize: 100,
			interval:  time.Millisecond,
			wait:      true,
			want:      []int64{1, 2, 3},
		},
		{
			name:      "failed batch dropped, writer continues",
			results:   4,
			batchSize: 2,
			interval:  time.Hour,
			failFirst: true,
			wait:      true,
			want:      []int64{3, 4},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			in := make(chan monitor.CheckResult, tt.results)
			saver := &fakeSaver{failFirst: tt.failFirst, seen: make(chan int, tt.results+1)}
			w := NewWriter(tt.batchSize, tt.interval, in, saver, slog.New(slog.DiscardHandler))

			done := make(chan struct{})

			go func() {
				defer close(done)
				w.Run()
			}()

			for i := range tt.results {
				in <- monitor.CheckResult{MonitorID: int64(i + 1)}
			}

			// without waiting, only closing the channel can flush the rest
			if tt.wait {
				timeout := time.After(waitTimeout)

				for total := 0; total < tt.results; {
					select {
					case n := <-saver.seen:
						total += n
					case <-timeout:
						t.Fatal("timed out waiting for flush")
					}
				}
			}

			close(in)

			select {
			case <-done:
			case <-time.After(waitTimeout):
				t.Fatal("run did not return after close")
			}

			var got []int64
			for _, r := range saver.saved {
				got = append(got, r.MonitorID)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("saved monitors = %v, want %v", got, tt.want)
			}
		})
	}
}
