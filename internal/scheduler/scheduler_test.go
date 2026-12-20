package scheduler

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

func TestRunClosesOutput(t *testing.T) {
	t.Parallel()

	const closeTimeout = 5 * time.Second

	tests := []struct {
		name     string
		monitors []monitor.Monitor
		cancel   bool
		want     bool
	}{
		{name: "no monitors", want: true},
		{name: "cancelled before start", monitors: []monitor.Monitor{{ID: 1}}, cancel: true, want: true},
		{
			name:     "cancelled with nobody receiving",
			monitors: []monitor.Monitor{{ID: 1}, {ID: 2}},
			cancel:   true,
			want:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			if tt.cancel {
				cancel()
			}

			// unbuffered and never read, so a running scheduler would block on the send
			out := make(chan monitor.Monitor)
			done := make(chan struct{})

			go func() {
				defer close(done)
				New(time.Hour, tt.monitors, out).Run(ctx)
			}()

			var got bool

			select {
			case <-done:
				// a closed channel is always ready to receive, an open one with no sender is not
				select {
				case _, open := <-out:
					got = !open
				default:
				}
			case <-time.After(closeTimeout):
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("output closed = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAdvance(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	interval := time.Minute

	tests := []struct {
		name string
		prev time.Time
		now  time.Time
		want time.Time
	}{
		{name: "on time", prev: start, now: start, want: start.Add(interval)},
		{
			name: "slightly late stays on schedule",
			prev: start,
			now:  start.Add(10 * time.Second),
			want: start.Add(interval),
		},
		{name: "exactly at next slot", prev: start, now: start.Add(interval), want: start.Add(interval)},
		{name: "far behind skips missed runs", prev: start, now: start.Add(time.Hour), want: start.Add(time.Hour)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := Scheduler{interval: interval}.advance(tt.prev, tt.now)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("advance() = %v, want %v", got, tt.want)
			}
		})
	}
}
