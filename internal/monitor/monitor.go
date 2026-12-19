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
