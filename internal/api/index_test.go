package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

func TestIndexPage(t *testing.T) {
	t.Parallel()

	threeMonitors := []monitor.Status{
		{ID: 1, Name: "a", URL: "https://a.com", LastCheckedAt: time.Unix(1, 0)},
		{ID: 2, Name: "b", URL: "https://b.com", LastCheckedAt: time.Unix(1, 0)},
		{ID: 3, Name: "c", URL: "https://c.com", LastCheckedAt: time.Unix(1, 0)},
	}

	tests := []struct {
		name         string
		method       string
		path         string
		store        fakeStore
		wantCode     int
		wantContains string
		wantAbsent   string
		wantOrder    []string
	}{
		{
			name:         "root serves the page",
			method:       http.MethodGet,
			path:         "/",
			wantCode:     http.StatusOK,
			wantContains: "Steady",
		},
		{
			name:         "no monitors",
			method:       http.MethodGet,
			path:         "/",
			wantCode:     http.StatusOK,
			wantContains: "No monitors yet",
		},
		{
			name:   "healthy monitor",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{{
				ID: 1, Name: "Main site", URL: "https://example.com/health",
				LastCheckedAt: time.UnixMilli(1_700_000_000_000),
				LastSuccess:   true, LastStatusCode: 200, LastLatencyMs: 142,
			}}},
			wantCode:     http.StatusOK,
			wantContains: "142 ms",
		},
		{
			name:   "failing monitor",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{{
				ID: 1, Name: "API", URL: "https://api.example.com",
				LastCheckedAt:  time.UnixMilli(1_700_000_000_000),
				LastStatusCode: 503,
			}}},
			wantCode:     http.StatusOK,
			wantContains: "HTTP 503",
		},
		{
			name:   "never checked",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{{
				ID: 1, Name: "Blog", URL: "https://blog.example.com",
			}}},
			wantCode:     http.StatusOK,
			wantContains: "No data yet",
		},
		{
			name:   "all up",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{{
				ID: 1, Name: "Main site", URL: "https://example.com",
				LastCheckedAt: time.UnixMilli(1), LastSuccess: true,
			}}},
			wantCode:     http.StatusOK,
			wantContains: `>1 monitor</span>`,
		},
		{
			name:   "one down",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{
				{ID: 1, Name: "a", URL: "https://a.com", LastCheckedAt: time.UnixMilli(1)},
			}},
			wantCode:     http.StatusOK,
			wantContains: `>1 monitor &middot; <span class="down">1 down</span></span>`,
		},
		{
			name:   "several down and one not checked yet",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{
				{ID: 1, Name: "a", URL: "https://a.com", LastCheckedAt: time.UnixMilli(1)},
				{ID: 2, Name: "b", URL: "https://b.com", LastCheckedAt: time.UnixMilli(1)},
				{ID: 3, Name: "c", URL: "https://c.com"},
			}},
			wantCode:     http.StatusOK,
			wantContains: `>3 monitors &middot; <span class="down">2 down</span> &middot; 1 not checked yet</span>`,
		},
		{
			name:         "footer shows the check interval",
			method:       http.MethodGet,
			path:         "/",
			wantCode:     http.StatusOK,
			wantContains: "Checks run every 30 s",
		},
		{
			name:   "footer shows when the newest check ran",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{
				{
					ID: 1, Name: "a", URL: "https://a.com",
					LastCheckedAt: testNow().Add(-90 * time.Second),
				},
				{
					ID: 2, Name: "b", URL: "https://b.com",
					LastCheckedAt: testNow().Add(-8 * time.Second),
				},
			}},
			wantCode:     http.StatusOK,
			wantContains: `<time datetime="2026-12-21T12:51:31Z" title="Dec 21, 2026, 12:51:31 UTC">8 s ago</time>`,
		},
		{
			name:   "footer has no updated text before the first check",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{
				statuses: []monitor.Status{{ID: 1, Name: "a", URL: "https://a.com"}},
			},
			wantCode:     http.StatusOK,
			wantContains: "Checks run every 30 s &middot; times in UTC",
		},
		{
			name:         "footer",
			method:       http.MethodGet,
			path:         "/",
			wantCode:     http.StatusOK,
			wantContains: "&copy; 2026 Steady",
		},
		{
			name:         "links the stylesheet and script",
			method:       http.MethodGet,
			path:         "/",
			wantCode:     http.StatusOK,
			wantContains: `<script src="/static/app.js" defer>`,
		},
		{
			name:         "loads the theme before the page renders",
			method:       http.MethodGet,
			path:         "/",
			wantCode:     http.StatusOK,
			wantContains: `<script src="/static/theme.js"></script>`,
		},
		{
			name:         "header has a theme switch",
			method:       http.MethodGet,
			path:         "/",
			wantCode:     http.StatusOK,
			wantContains: `<button class="theme" type="button" aria-label="Switch theme"`,
		},
		{
			name:   "uptime sums the whole window",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{
				statuses: []monitor.Status{{ID: 1, Name: "a", URL: "https://a.com"}},
				stats: []monitor.DayStats{
					{MonitorID: 1, Day: time.UnixMilli(0), Checks: 100},
					{MonitorID: 1, Day: time.UnixMilli(0).AddDate(0, 0, 1), Checks: 100, Failed: 1},
				},
			},
			wantCode:     http.StatusOK,
			wantContains: "99.50%",
		},
		{
			name:   "service row has a bars group",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{
				{ID: 1, Name: "a", URL: "https://a.com"},
			}},
			wantCode:     http.StatusOK,
			wantContains: `aria-label="Daily availability">`,
		},
		{
			name:   "bars group names the uptime window",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{
				statuses: []monitor.Status{{ID: 1, Name: "a", URL: "https://a.com"}},
				stats:    []monitor.DayStats{{MonitorID: 1, Day: time.UnixMilli(0), Checks: 200, Failed: 1}},
			},
			wantCode:     http.StatusOK,
			wantContains: `aria-label="Daily availability, 99.50% uptime over 90 days">`,
		},
		{
			name:   "config order by default",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{
				{
					ID: 1, Name: "healthy", URL: "https://a.com",
					LastCheckedAt: time.Unix(1, 0),
					LastSuccess:   true,
				},
				{ID: 2, Name: "broken", URL: "https://b.com", LastCheckedAt: time.Unix(1, 0)},
			}},
			wantCode:  http.StatusOK,
			wantOrder: []string{`class="name">healthy<`, `class="name">broken<`},
		},
		{
			name:   "status sort lists down monitors first",
			method: http.MethodGet,
			path:   "/?sort=status",
			store: fakeStore{statuses: []monitor.Status{
				{
					ID: 1, Name: "healthy", URL: "https://a.com",
					LastCheckedAt: time.Unix(1, 0),
					LastSuccess:   true,
				},
				{ID: 2, Name: "broken", URL: "https://b.com", LastCheckedAt: time.Unix(1, 0)},
			}},
			wantCode:  http.StatusOK,
			wantOrder: []string{`class="name">broken<`, `class="name">healthy<`},
		},
		{
			name:   "uptime sort uses days beyond this page",
			method: http.MethodGet,
			path:   "/?sort=uptime",
			store: fakeStore{
				statuses: threeMonitors,
				stats: []monitor.DayStats{
					{MonitorID: 1, Day: time.UnixMilli(0), Checks: 10},
					{MonitorID: 2, Day: time.UnixMilli(0), Checks: 10},
					{MonitorID: 3, Day: time.UnixMilli(0), Checks: 10, Failed: 5},
				},
			},
			wantCode:   http.StatusOK,
			wantOrder:  []string{`class="name">c<`, `class="name">a<`},
			wantAbsent: `class="name">b<`,
		},
		{
			name:         "page links keep the sort",
			method:       http.MethodGet,
			path:         "/?sort=name",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusOK,
			wantContains: `<a href="?page=2&sort=name" rel="next">`,
		},
		{
			name:         "sort menu shows the current sort",
			method:       http.MethodGet,
			path:         "/?sort=uptime",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusOK,
			wantContains: `<option value="uptime" selected>`,
		},
		{
			name:         "unknown sort",
			method:       http.MethodGet,
			path:         "/?sort=random",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusBadRequest,
			wantContains: "400",
		},
		{
			name:         "first page holds page size monitors",
			method:       http.MethodGet,
			path:         "/",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusOK,
			wantContains: `class="name">b<`,
			wantAbsent:   `class="name">c<`,
		},
		{
			name:         "second page holds the rest",
			method:       http.MethodGet,
			path:         "/?page=2",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusOK,
			wantContains: `class="name">c<`,
			wantAbsent:   `class="name">a<`,
		},
		{
			name:         "page past the end shows the last page",
			method:       http.MethodGet,
			path:         "/?page=9",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusOK,
			wantContains: `class="name">c<`,
			wantAbsent:   `class="name">a<`,
		},
		{
			name:         "summary counts monitors on every page",
			method:       http.MethodGet,
			path:         "/",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusOK,
			wantContains: `>3 monitors &middot; <span class="down">3 down</span></span>`,
		},
		{
			name:         "first page links only to the next",
			method:       http.MethodGet,
			path:         "/",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusOK,
			wantContains: `<a href="?page=2" rel="next">`,
			wantAbsent:   `rel="prev"`,
		},
		{
			name:         "last page links only to the previous",
			method:       http.MethodGet,
			path:         "/?page=2",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusOK,
			wantContains: `<a href="?page=1" rel="prev">Previous</a>`,
			wantAbsent:   `rel="next"`,
		},
		{
			name:         "no pager when everything fits",
			method:       http.MethodGet,
			path:         "/",
			store:        fakeStore{statuses: threeMonitors[:2]},
			wantCode:     http.StatusOK,
			wantContains: `class="name">b<`,
			wantAbsent:   `class="pager"`,
		},
		{
			name:         "page that is not a number",
			method:       http.MethodGet,
			path:         "/?page=x",
			store:        fakeStore{statuses: threeMonitors},
			wantCode:     http.StatusBadRequest,
			wantContains: "400",
		},
		{
			name:   "only today's bar is in the tab order",
			method: http.MethodGet,
			path:   "/",
			store: fakeStore{statuses: []monitor.Status{
				{ID: 1, Name: "a", URL: "https://a.com"},
			}},
			wantCode:     http.StatusOK,
			wantContains: `aria-label="Dec 20 · No data"></i><i class="none" role="img" aria-label="Dec 21 · No data" tabindex="0"></i>`,
		},
		{
			name:     "stats failure",
			method:   http.MethodGet,
			path:     "/",
			store:    fakeStore{statsErr: errors.New("boom")},
			wantCode: http.StatusInternalServerError,
		},
		{
			name:     "store failure",
			method:   http.MethodGet,
			path:     "/",
			store:    fakeStore{err: errors.New("boom")},
			wantCode: http.StatusInternalServerError,
		},
		{name: "wrong method", method: http.MethodPost, path: "/", wantCode: http.StatusMethodNotAllowed},
		{name: "only the root path", method: http.MethodGet, path: "/missing", wantCode: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			newTestHandler(
				t,
				tt.store,
			).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil))

			if rec.Code != tt.wantCode {
				t.Fatalf("%s %s status = %d, want %d", tt.method, tt.path, rec.Code, tt.wantCode)
			}

			if !strings.Contains(rec.Body.String(), tt.wantContains) {
				t.Errorf("%s %s body does not contain %q", tt.method, tt.path, tt.wantContains)
			}

			if tt.wantAbsent != "" && strings.Contains(rec.Body.String(), tt.wantAbsent) {
				t.Errorf("%s %s body contains %q", tt.method, tt.path, tt.wantAbsent)
			}

			rest := rec.Body.String()
			for _, want := range tt.wantOrder {
				i := strings.Index(rest, want)
				if i < 0 {
					t.Fatalf("%s %s body does not contain %q after the strings before it", tt.method, tt.path, want)
				}

				rest = rest[i+len(want):]
			}
		})
	}
}

func TestStaticFiles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		path         string
		wantCode     int
		wantType     string
		wantContains string
	}{
		{
			name:         "stylesheet",
			path:         "/static/app.css",
			wantCode:     http.StatusOK,
			wantType:     "text/css",
			wantContains: ".services",
		},
		{
			name: "script", path: "/static/app.js", wantCode: http.StatusOK,
			wantType: "text/javascript", wantContains: "setInterval(refresh, refreshMs)",
		},
		{
			name: "theme script", path: "/static/theme.js", wantCode: http.StatusOK,
			wantType: "text/javascript", wantContains: `localStorage.setItem("theme", next)`,
		},
		{name: "missing file", path: "/static/nope.js", wantCode: http.StatusNotFound},
		{name: "no directory listing", path: "/static/", wantCode: http.StatusNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			newTestHandler(t, fakeStore{}).ServeHTTP(
				rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.path, nil))

			if rec.Code != tt.wantCode {
				t.Fatalf("GET %s status = %d, want %d", tt.path, rec.Code, tt.wantCode)
			}

			if !strings.HasPrefix(rec.Header().Get("Content-Type"), tt.wantType) {
				t.Errorf("Content-Type = %q, want prefix %q", rec.Header().Get("Content-Type"), tt.wantType)
			}

			if !strings.Contains(rec.Body.String(), tt.wantContains) {
				t.Errorf("body does not contain %q", tt.wantContains)
			}
		})
	}
}

func TestFormatUptime(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input checkTotals
		want  string
	}{
		{name: "no checks has no figure", input: checkTotals{}, want: ""},
		{name: "no failures", input: checkTotals{checks: 500}, want: "100%"},
		{name: "one failure in a hundred", input: checkTotals{checks: 100, failed: 1}, want: "99.00%"},
		{name: "rounds down, never up to 100", input: checkTotals{checks: 100_000, failed: 1}, want: "99.99%"},
		{name: "two thirds", input: checkTotals{checks: 3, failed: 1}, want: "66.66%"},
		{name: "everything failed", input: checkTotals{checks: 10, failed: 10}, want: "0.00%"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := formatUptime(tt.input); got != tt.want {
				t.Errorf("formatUptime(%+v) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestStatsSince(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input time.Time
		want  time.Time
	}{
		{
			name:  "first day of the window is 89 days back, at midnight",
			input: time.Date(2026, time.December, 21, 15, 30, 0, 0, time.UTC),
			want:  time.Date(2026, time.September, 23, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "uses UTC whatever the local zone",
			input: time.Date(2026, time.December, 21, 23, 30, 0, 0, time.FixedZone("x", -2*60*60)),
			want:  time.Date(2026, time.September, 24, 0, 0, 0, 0, time.UTC),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := statsSince(tt.input); !got.Equal(tt.want) {
				t.Errorf("statsSince(%v) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestBuildBars(t *testing.T) {
	t.Parallel()

	since := time.Date(2026, time.September, 23, 0, 0, 0, 0, time.UTC)
	day := func(offset, checks, failed int) monitor.DayStats {
		return monitor.DayStats{MonitorID: 1, Day: since.AddDate(0, 0, offset), Checks: checks, Failed: failed}
	}

	tests := []struct {
		name  string
		input []monitor.DayStats
		want  map[int]barView
	}{
		{
			name: "no data at all",
			want: map[int]barView{
				0:  {Class: "none", Label: "Sep 23 · No data"},
				89: {Class: "none", Label: "Dec 21 · No data", Tabbable: true},
			},
		},
		{
			name:  "clean day",
			input: []monitor.DayStats{day(0, 100, 0)},
			want: map[int]barView{
				0: {Label: "Sep 23 · 100%"},
				1: {Class: "none", Label: "Sep 24 · No data"},
			},
		},
		{
			name:  "a few failures",
			input: []monitor.DayStats{day(1, 200, 1)},
			want:  map[int]barView{1: {Class: "warn", Label: "Sep 24 · 99.50% · some checks failed"}},
		},
		{
			name:  "just under the outage threshold",
			input: []monitor.DayStats{day(2, 100, 4)},
			want:  map[int]barView{2: {Class: "warn", Label: "Sep 25 · 96.00% · some checks failed"}},
		},
		{
			name:  "at the outage threshold",
			input: []monitor.DayStats{day(2, 100, 5)},
			want:  map[int]barView{2: {Class: "down", Label: "Sep 25 · 95.00% · outage"}},
		},
		{
			name:  "gaps stay no data and days keep their position",
			input: []monitor.DayStats{day(0, 10, 0), day(7, 10, 0)},
			want: map[int]barView{
				0: {Label: "Sep 23 · 100%"},
				6: {Class: "none", Label: "Sep 29 · No data"},
				7: {Label: "Sep 30 · 100%"},
			},
		},
		{
			name:  "days before the window are skipped",
			input: []monitor.DayStats{day(-3, 10, 10), day(0, 10, 0)},
			want:  map[int]barView{0: {Label: "Sep 23 · 100%"}},
		},
		{
			name:  "today is the last bar",
			input: []monitor.DayStats{day(89, 10, 0)},
			want:  map[int]barView{89: {Label: "Dec 21 · 100%", Tabbable: true}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := buildBars(tt.input, since)
			if len(got) != statsDays {
				t.Fatalf("buildBars() returned %d bars, want %d", len(got), statsDays)
			}

			for i, want := range tt.want {
				if got[i] != want {
					t.Errorf("bar %d = %+v, want %+v", i, got[i], want)
				}
			}
		})
	}
}

func TestFormatInterval(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input time.Duration
		want  string
	}{
		{name: "seconds", input: 30 * time.Second, want: "30 s"},
		{name: "whole minutes", input: time.Minute, want: "1 min"},
		{name: "minutes that are not an hour", input: 90 * time.Minute, want: "90 min"},
		{name: "whole hours", input: 2 * time.Hour, want: "2 h"},
		{name: "not a whole minute stays in seconds", input: 90 * time.Second, want: "90 s"},
		{name: "sub second", input: 1500 * time.Millisecond, want: "1.5s"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := formatInterval(tt.input); got != tt.want {
				t.Errorf("formatInterval(%v) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestFormatAgo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input time.Duration
		want  string
	}{
		{name: "negative is clock skew", input: -5 * time.Second, want: "just now"},
		{name: "under a second", input: 400 * time.Millisecond, want: "just now"},
		{name: "seconds", input: 8 * time.Second, want: "8 s ago"},
		{name: "just under a minute", input: 59 * time.Second, want: "59 s ago"},
		{name: "a minute", input: time.Minute, want: "1 min ago"},
		{name: "minutes", input: 12*time.Minute + 30*time.Second, want: "12 min ago"},
		{name: "hours", input: 3*time.Hour + 59*time.Minute, want: "3 h ago"},
		{name: "days", input: 49 * time.Hour, want: "2 d ago"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := formatAgo(tt.input); got != tt.want {
				t.Errorf("formatAgo(%v) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestSortOrder(t *testing.T) {
	t.Parallel()

	services := []serviceView{
		{Name: "c", State: stateNone},
		{Name: "a", State: stateUp, totals: checkTotals{checks: 3, failed: 1}},
		{Name: "B", State: stateDown, totals: checkTotals{checks: 2, failed: 1}},
		{Name: "d", State: stateDown, totals: checkTotals{checks: 4, failed: 2}},
	}

	tests := []struct {
		name    string
		raw     string
		want    []string
		wantErr bool
	}{
		{name: "missing keeps the config order", raw: "", want: []string{"c", "a", "B", "d"}},
		{name: "config", raw: "config", want: []string{"c", "a", "B", "d"}},
		{name: "status, ties in config order", raw: "status", want: []string{"B", "d", "c", "a"}},
		{name: "name ignores case", raw: "name", want: []string{"a", "B", "c", "d"}},
		{name: "uptime lowest first, no checks last", raw: "uptime", want: []string{"B", "d", "a", "c"}},
		{name: "unknown", raw: "random", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			order, ok := sortOrder(tt.raw)
			if ok == tt.wantErr {
				t.Fatalf("sortOrder(%q) ok = %v, wantErr %v", tt.raw, ok, tt.wantErr)
			}

			sorted := slices.Clone(services)
			if order != nil {
				slices.SortStableFunc(sorted, order)
			}

			got := make([]string, len(sorted))
			for i := range sorted {
				got[i] = sorted[i].Name
			}

			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("sortOrder(%q) order = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestPageNumber(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		pages   int
		want    int
		wantErr bool
	}{
		{name: "missing is the first page", raw: "", pages: 3, want: 1},
		{name: "in range", raw: "2", pages: 3, want: 2},
		{name: "past the end is the last page", raw: "7", pages: 3, want: 3},
		{name: "zero", raw: "0", pages: 3, wantErr: true},
		{name: "negative", raw: "-1", pages: 3, wantErr: true},
		{name: "not a number", raw: "two", pages: 3, wantErr: true},
		{name: "too large for an int", raw: "99999999999999999999", pages: 3, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := pageNumber(tt.raw, tt.pages)
			if ok == tt.wantErr {
				t.Fatalf("pageNumber(%q) ok = %v, wantErr %v", tt.raw, ok, tt.wantErr)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("pageNumber(%q) = %d, want %d", tt.raw, got, tt.want)
			}
		})
	}
}
