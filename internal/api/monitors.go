package api

import (
	"bytes"
	"context"
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"github.com/hyssedev/steady/internal/monitor"
)

type monitorLister interface {
	ListStatuses(ctx context.Context) ([]monitor.Status, error)
}

type handlers struct {
	log   *slog.Logger
	store monitorLister
	tmpl  *template.Template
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

func (h handlers) index(w http.ResponseWriter, r *http.Request) {
	// rendered to a buffer first so a template error can still become a clean 500
	var buf bytes.Buffer

	if err := h.tmpl.ExecuteTemplate(&buf, "index.html", nil); err != nil {
		h.log.ErrorContext(r.Context(), "rendering index failed", "err", err)
		http.Error(w, "500 - Internal Server Error", http.StatusInternalServerError)

		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if _, err := buf.WriteTo(w); err != nil {
		h.log.ErrorContext(r.Context(), "writing index failed", "err", err)
	}
}
