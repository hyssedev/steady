package scheduler

import (
	"container/heap"
	"context"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

type Scheduler struct {
	interval time.Duration
	monitors []monitor.Monitor
	out      chan<- monitor.Monitor
}

func New(interval time.Duration, monitors []monitor.Monitor, out chan<- monitor.Monitor) Scheduler {
	return Scheduler{
		interval: interval,
		monitors: monitors,
		out:      out,
	}
}

type scheduledMonitor struct {
	monitor   monitor.Monitor
	nextCheck time.Time
}

// Run blocks until ctx is cancelled and then closes the output channel, so receivers can drain and stop
func (s Scheduler) Run(ctx context.Context) {
	defer close(s.out)

	if len(s.monitors) == 0 {
		return
	}

	mh := s.newHeap(time.Now())

	timer := time.NewTimer(0)
	defer timer.Stop()

	for {
		next := mh[0]
		timer.Reset(time.Until(next.nextCheck))

		select {
		case <-timer.C:
		case <-ctx.Done():
			return
		}

		select {
		case s.out <- next.monitor:
		case <-ctx.Done():
			return
		}

		next.nextCheck = s.advance(next.nextCheck, time.Now())
		heap.Fix(&mh, 0)
	}
}

// newHeap spreads first runs across one interval so checks don't fire in a burst
func (s Scheduler) newHeap(start time.Time) monitorHeap {
	mh := make(monitorHeap, len(s.monitors))

	for i := range s.monitors {
		mh[i] = &scheduledMonitor{
			monitor:   s.monitors[i],
			nextCheck: start.Add(s.interval * time.Duration(i) / time.Duration(len(s.monitors))),
		}
	}

	heap.Init(&mh)

	return mh
}

// advance anchors to the schedule so a blocked send doesn't drift it, and skips missed runs
func (s Scheduler) advance(prev, now time.Time) time.Time {
	next := prev.Add(s.interval)
	if next.Before(now) {
		return now
	}

	return next
}
