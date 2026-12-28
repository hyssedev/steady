package api

import (
	"bytes"
	"cmp"
	"context"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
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
	pageSize int
	now      func() time.Time
}

const (
	stateUp   = "up"
	stateDown = "down"
	stateNone = "none"
)

type serviceView struct {
	id     int64
	totals checkTotals

	Name  string
	Host  string
	State string
	Label string
	Meta  string

	Uptime string
	Bars   []barView
}

type barView struct {
	Class    string
	Label    string
	Tabbable bool
}

type pageView struct {
	StatusState string
	StatusText  string
	Services    []serviceView
	Year        int
	Interval    string
	Updated     *updatedView
	Pager       *pagerView
	Sort        string
	Sorts       []sortOption
}

type sortOption struct {
	Value    string
	Label    string
	Selected bool
}

func toSortOptions(selected string) []sortOption {
	options := []sortOption{
		{Value: sortConfig, Label: "Config order"},
		{Value: sortStatus, Label: "Status"},
		{Value: sortName, Label: "Name"},
		{Value: sortUptime, Label: "Lowest uptime"},
	}

	for i := range options {
		options[i].Selected = options[i].Value == selected
	}

	return options
}

type pagerView struct {
	Page  int
	Pages int
	Prev  int
	Next  int
}

// nil when everything fits on one page; Prev and Next are 0 at the ends
func toPagerView(page, pages int) *pagerView {
	if pages <= 1 {
		return nil
	}

	v := &pagerView{Page: page, Pages: pages}
	if page > 1 {
		v.Prev = page - 1
	}

	if page < pages {
		v.Next = page + 1
	}

	return v
}

type updatedView struct {
	ISO   string
	Title string
	Ago   string
}

// the summary counts every monitor, the list shows only this page
func toPageView(all, shown []serviceView, now time.Time, interval time.Duration, latest time.Time) pageView {
	state, text := overallStatus(all)

	return pageView{
		StatusState: state,
		StatusText:  text,
		Services:    shown,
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

	bars[len(bars)-1].Tabbable = true

	return bars
}

func toBarView(date time.Time, d monitor.DayStats) barView {
	label := date.Format("Jan 2") + " · " + formatUptime(checkTotals{checks: d.Checks, failed: d.Failed})

	switch {
	case d.Failed == 0:
		// no class: a bar is green unless styled otherwise, and healthy days are most of the page
		return barView{Label: label}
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
	v := serviceView{id: s.ID, Name: s.Name, Host: s.URL, State: stateNone, Label: "No data yet"}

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

const (
	sortConfig = "config"
	sortStatus = "status"
	sortName   = "name"
	sortUptime = "uptime"
)

// sortOrder reads ?sort; nil keeps the config order the rows come in, and a stable sort keeps it for ties
func sortOrder(raw string) (func(a, b serviceView) int, bool) {
	switch raw {
	case "", sortConfig:
		return nil, true
	case sortStatus:
		return byStatus, true
	case sortName:
		return byName, true
	case sortUptime:
		return byUptime, true
	default:
		return nil, false
	}
}

func byName(a, b serviceView) int {
	return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
}

// lowest uptime first, monitors without checks last; compared as fractions to stay exact
func byUptime(a, b serviceView) int {
	x, y := a.totals, b.totals

	switch {
	case x.checks == 0 && y.checks == 0:
		return 0
	case x.checks == 0:
		return 1
	case y.checks == 0:
		return -1
	}

	return cmp.Compare((x.checks-x.failed)*y.checks, (y.checks-y.failed)*x.checks)
}

// down first, then not yet checked, then up
func byStatus(a, b serviceView) int {
	return stateRank(a.State) - stateRank(b.State)
}

const (
	rankDown = iota
	rankNone
	rankUp
)

func stateRank(state string) int {
	switch state {
	case stateDown:
		return rankDown
	case stateNone:
		return rankNone
	default:
		return rankUp
	}
}

// pageNumber reads ?page; a page past the end shows the last one, so a refresh after monitors were removed still works
func pageNumber(raw string, pages int) (int, bool) {
	if raw == "" {
		return 1, true
	}

	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, false
	}

	return min(n, pages), true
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

	// every monitor's totals, since sorting by uptime looks past this page
	days := groupDays(stats)
	services := make([]serviceView, len(statuses))

	for i := range statuses {
		services[i] = toServiceView(&statuses[i])
		services[i].totals = totalsOf(days[statuses[i].ID])
	}

	sort := r.URL.Query().Get("sort")

	order, ok := sortOrder(sort)
	if !ok {
		http.Error(w, "400 - Bad Request", http.StatusBadRequest)

		return
	}

	if order != nil {
		slices.SortStableFunc(services, order)
	}

	pages := max(1, (len(services)+h.pageSize-1)/h.pageSize)

	page, ok := pageNumber(r.URL.Query().Get("page"), pages)
	if !ok {
		http.Error(w, "400 - Bad Request", http.StatusBadRequest)

		return
	}

	// bars are only built for the rows on this page
	shown := services[(page-1)*h.pageSize : min(page*h.pageSize, len(services))]

	for i := range shown {
		shown[i].Uptime = formatUptime(shown[i].totals)
		shown[i].Bars = buildBars(days[shown[i].id], since)
	}

	view := toPageView(services, shown, now, h.interval, latestCheck(statuses))
	view.Pager = toPagerView(page, pages)
	view.Sort = sort
	view.Sorts = toSortOptions(sort)

	// rendered to a buffer first so a template error can still become a clean 500
	var buf bytes.Buffer

	if err = h.tmpl.ExecuteTemplate(
		&buf,
		"index.html",
		view,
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
