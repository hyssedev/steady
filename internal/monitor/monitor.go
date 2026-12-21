package monitor

import "time"

type Monitor struct {
	ID   int64  `yaml:"-"`
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}

type CheckResult struct {
	MonitorID  int64
	CheckedAt  time.Time
	Success    bool
	StatusCode int // 0 when there was no response
	LatencyMs  int64
	Err        error
}

// Status is a monitor with its most recent check, the zero LastCheckedAt means it was never checked.
type Status struct {
	Monitor

	LastCheckedAt  time.Time
	LastSuccess    bool
	LastStatusCode int // 0 when there was no response
	LastLatencyMs  int64
	LastError      string
}

// DayStats counts one monitor's checks in one UTC day.
type DayStats struct {
	MonitorID int64
	Day       time.Time
	Checks    int
	Failed    int
}
