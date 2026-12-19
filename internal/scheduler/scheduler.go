package scheduler

import (
	"container/heap"
	"context"
	"fmt"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

type Scheduler struct {
	ctx        context.Context
	interval   time.Duration
	monitors   []monitor.Monitor
	workerChan chan monitor.Monitor
}

func NewScheduler(
	ctx context.Context,
	interval time.Duration,
	monitors []monitor.Monitor,
	workerChan chan monitor.Monitor,
) Scheduler {
	return Scheduler{
		ctx:        ctx,
		interval:   interval,
		monitors:   monitors,
		workerChan: workerChan,
	}
}

type scheduledMonitor struct {
	monitor   monitor.Monitor
	nextCheck time.Time
}

func (s Scheduler) Run() {
	if len(s.monitors) == 0 {
		return
	}

	mh := make(MonitorHeap, len(s.monitors))
	start := time.Now()

	// spread first runs across one interval so checks don't fire in a burst
	for i := range s.monitors {
		mh[i] = &scheduledMonitor{
			monitor:   s.monitors[i],
			nextCheck: start.Add(s.interval * time.Duration(i) / time.Duration(len(s.monitors))),
		}
	}

	heap.Init(&mh)

	for {
		scheduled := heap.Pop(&mh).(*scheduledMonitor)

		wait := time.Until(scheduled.nextCheck)

		fmt.Printf("wait %v\n", wait)

		timer := time.NewTimer(wait)

		select {
		case <-timer.C:
			select {
			case s.workerChan <- scheduled.monitor:
				// anchor to the schedule so a blocked send doesn't drift it; skip missed runs
				scheduled.nextCheck = scheduled.nextCheck.Add(s.interval)
				if now := time.Now(); scheduled.nextCheck.Before(now) {
					scheduled.nextCheck = now
				}
				heap.Push(&mh, scheduled)

			case <-s.ctx.Done():
				return
			}
		case <-s.ctx.Done():
			timer.Stop()
			return
		}
	}
}
