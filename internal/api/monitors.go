package api

import (
	"bytes"
	"context"
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

const (
	statsDays = 90
	day       = 24 * time.Hour

	fullUptime = 10_000 // hundredths of a percent

	// a day with at least this share of failed checks counts as an outage
	outagePercent = 5
)

type monitorStore interface {
	ListStatuses(ctx context.Context) ([]monitor.Status, error)
	DailyStats(ctx context.Context, since time.Time) ([]monitor.DayStats, error)
}

type handlers struct {
	log   *slog.Logger
	store monitorStore
	tmpl  *template.Template

	interval time.Duration
	now      func() time.Time
}

type monitorJSON struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	URL       string     `json:"url"`
	LastCheck *checkJSON `json:"last_check"`
}

type checkJSON struct {
	CheckedAt  time.Time `json:"checked_at"`
	Success    bool      `json:"success"`
	StatusCode int       `json:"status_code,omitempty"`
	LatencyMs  int64     `json:"latency_ms"`
	Error      string    `json:"error,omitempty"`
}

func (h handlers) listMonitors(w http.ResponseWriter, r *http.Request) {
	statuses, err := h.store.ListStatuses(r.Context())
	if err != nil {
		h.log.ErrorContext(r.Context(), "listing monitors failed", "err", err)
		http.Error(w, "500 - Internal Server Error", http.StatusInternalServerError)

		return
	}

	out := make([]monitorJSON, len(statuses))
	for i := range statuses {
		out[i] = toMonitorJSON(&statuses[i])
	}

	w.Header().Set("Content-Type", "application/json")

	if err = json.NewEncoder(w).Encode(out); err != nil {
		h.log.ErrorContext(r.Context(), "writing monitors failed", "err", err)
	}
}

func toMonitorJSON(s *monitor.Status) monitorJSON {
	m := monitorJSON{ID: s.ID, Name: s.Name, URL: s.URL}

	if s.LastCheckedAt.IsZero() {
		return m
	}

	m.LastCheck = &checkJSON{
		CheckedAt:  s.LastCheckedAt.UTC(),
		Success:    s.LastSuccess,
		StatusCode: s.LastStatusCode,
		LatencyMs:  s.LastLatencyMs,
		Error:      s.LastError,
	}

	return m
}

const (
	stateUp   = "up"
	stateDown = "down"
	stateNone = "none"
)

type serviceView struct {
	Name  string
	Host  string
	State string
	Label string
	Meta  string

	Uptime string
	Bars   []barView
}

type barView struct {
	Class string
	Label string
}

type pageView struct {
	StatusState string
	StatusText  string
	Services    []serviceView
	Year        int
	Interval    string
	Updated     *updatedView
}

type updatedView struct {
	ISO   string
	Title string
	Ago   string
}

func toPageView(services []serviceView, now time.Time, interval time.Duration, latest time.Time) pageView {
	state, text := overallStatus(services)

	return pageView{
		StatusState: state,
		StatusText:  text,
		Services:    services,
		Year:        now.Year(),
		Interval:    formatInterval(interval),
		Updated:     toUpdatedView(latest, now),
	}
}

func toUpdatedView(latest, now time.Time) *updatedView {
	if latest.IsZero() {
		return nil
	}

	return &updatedView{
		ISO:   latest.UTC().Format(time.RFC3339),
		Title: latest.UTC().Format("Jan 2, 2006, 15:04:05") + " UTC",
		Ago:   formatAgo(now.Sub(latest)),
	}
}

func latestCheck(statuses []monitor.Status) time.Time {
	var latest time.Time

	for i := range statuses {
		if statuses[i].LastCheckedAt.After(latest) {
			latest = statuses[i].LastCheckedAt
		}
	}

	return latest
}

func formatAgo(d time.Duration) string {
	switch {
	case d < time.Second:
		return "just now"
	case d < time.Minute:
		return strconv.FormatInt(int64(d/time.Second), 10) + " s ago"
	case d < time.Hour:
		return strconv.FormatInt(int64(d/time.Minute), 10) + " min ago"
	case d < day:
		return strconv.FormatInt(int64(d/time.Hour), 10) + " h ago"
	default:
		return strconv.FormatInt(int64(d/day), 10) + " d ago"
	}
}

func formatInterval(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + " h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + " min"
	case d%time.Second == 0:
		return strconv.FormatInt(int64(d/time.Second), 10) + " s"
	default:
		return d.String()
	}
}

func overallStatus(services []serviceView) (string, string) {
	if len(services) == 0 {
		return "", ""
	}

	down := 0

	for i := range services {
		if services[i].State == stateDown {
			down++
		}
	}

	switch down {
	case 0:
		return stateUp, "All systems operational"
	case 1:
		return stateDown, "1 service down"
	default:
		return stateDown, strconv.Itoa(down) + " services down"
	}
}

type checkTotals struct {
	checks int
	failed int
}

func groupDays(stats []monitor.DayStats) map[int64][]monitor.DayStats {
	days := make(map[int64][]monitor.DayStats)

	for i := range stats {
		days[stats[i].MonitorID] = append(days[stats[i].MonitorID], stats[i])
	}

	return days
}

func totalsOf(days []monitor.DayStats) checkTotals {
	var t checkTotals

	for i := range days {
		t.checks += days[i].Checks
		t.failed += days[i].Failed
	}

	return t
}

// days must be sorted, as DailyStats returns them
func buildBars(days []monitor.DayStats, since time.Time) []barView {
	bars := make([]barView, statsDays)
	next := 0

	for i := range bars {
		date := since.AddDate(0, 0, i)

		for next < len(days) && days[next].Day.Before(date) {
			next++
		}

		if next < len(days) && days[next].Day.Equal(date) {
			bars[i] = toBarView(date, days[next])
			next++

			continue
		}

		bars[i] = barView{Class: stateNone, Label: date.Format("Jan 2") + " · No data"}
	}

	return bars
}

func toBarView(date time.Time, d monitor.DayStats) barView {
	label := date.Format("Jan 2") + " · " + formatUptime(checkTotals{checks: d.Checks, failed: d.Failed})

	switch {
	case d.Failed == 0:
		return barView{Class: "ok", Label: label}
	case d.Failed*100 >= d.Checks*outagePercent:
		return barView{Class: stateDown, Label: label + " · outage"}
	default:
		return barView{Class: "warn", Label: label + " · some checks failed"}
	}
}

// rounded down, so an outage never reads as a clean 100%
func formatUptime(t checkTotals) string {
	if t.checks == 0 {
		return ""
	}

	hundredths := (t.checks - t.failed) * fullUptime / t.checks
	if hundredths == fullUptime {
		return "100%"
	}

	return strconv.FormatFloat(float64(hundredths)/100, 'f', 2, 64) + "%"
}

func statsSince(now time.Time) time.Time {
	today := now.UTC().Truncate(day)

	return today.AddDate(0, 0, 1-statsDays)
}

func toServiceView(s *monitor.Status) serviceView {
	v := serviceView{Name: s.Name, Host: s.URL, State: stateNone, Label: "No data yet"}

	if u, err := url.Parse(s.URL); err == nil && u.Host != "" {
		v.Host = u.Host
	}

	switch {
	case s.LastCheckedAt.IsZero():
	case s.LastSuccess:
		v.State, v.Label, v.Meta = stateUp, "Operational", strconv.FormatInt(s.LastLatencyMs, 10)+" ms"
	case s.LastStatusCode != 0:
		v.State, v.Label, v.Meta = stateDown, "Down", "HTTP "+strconv.Itoa(s.LastStatusCode)
	default:
		v.State, v.Label, v.Meta = stateDown, "Down", "Unreachable"
	}

	return v
}

func (h handlers) index(w http.ResponseWriter, r *http.Request) {
	statuses, err := h.store.ListStatuses(r.Context())
	if err != nil {
		h.log.ErrorContext(r.Context(), "listing monitors failed", "err", err)
		http.Error(w, "500 - Internal Server Error", http.StatusInternalServerError)

		return
	}

	now := h.now()
	since := statsSince(now)

	stats, err := h.store.DailyStats(r.Context(), since)
	if err != nil {
		h.log.ErrorContext(r.Context(), "loading daily stats failed", "err", err)
		http.Error(w, "500 - Internal Server Error", http.StatusInternalServerError)

		return
	}

	days := groupDays(stats)

	services := make([]serviceView, len(statuses))
	for i := range statuses {
		services[i] = toServiceView(&statuses[i])
		services[i].Uptime = formatUptime(totalsOf(days[statuses[i].ID]))
		services[i].Bars = buildBars(days[statuses[i].ID], since)
	}

	// rendered to a buffer first so a template error can still become a clean 500
	var buf bytes.Buffer

	if err = h.tmpl.ExecuteTemplate(
		&buf,
		"index.html",
		toPageView(services, now, h.interval, latestCheck(statuses)),
	); err != nil {
		h.log.ErrorContext(r.Context(), "rendering index failed", "err", err)
		http.Error(w, "500 - Internal Server Error", http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if _, err = buf.WriteTo(w); err != nil {
		h.log.ErrorContext(r.Context(), "writing index failed", "err", err)
	}
}
