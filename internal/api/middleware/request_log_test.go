package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type logLine struct {
	Level  string
	Method string
	Path   string
	Status int
	Bytes  int
	Leaked bool
}

func TestRequestLog(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		target  string
		status  int
		late    int
		want    logLine
		wantErr bool
	}{
		{
			name:   "body only is a 200",
			target: "/",
			want:   logLine{Level: "DEBUG", Method: "GET", Path: "/", Status: 200, Bytes: 5},
		},
		{
			name:   "client error stays at debug",
			target: "/missing",
			status: http.StatusNotFound,
			want:   logLine{Level: "DEBUG", Method: "GET", Path: "/missing", Status: 404, Bytes: 5},
		},
		{
			name:   "server error logs at warn",
			target: "/",
			status: http.StatusInternalServerError,
			want:   logLine{Level: "WARN", Method: "GET", Path: "/", Status: 500, Bytes: 5},
		},
		{
			name:   "status after the body does not count",
			target: "/",
			late:   http.StatusInternalServerError,
			want:   logLine{Level: "DEBUG", Method: "GET", Path: "/", Status: 200, Bytes: 5},
		},
		{
			name:   "query string is not logged",
			target: "/?token=secret",
			want:   logLine{Level: "DEBUG", Method: "GET", Path: "/", Status: 200, Bytes: 5},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer

			logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			h := RequestLog(logger, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}

				_, _ = io.WriteString(w, "hello")

				if tt.late != 0 {
					w.WriteHeader(tt.late)
				}
			}))

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.target, nil)
			h.ServeHTTP(httptest.NewRecorder(), req)

			var got logLine

			err := json.Unmarshal(buf.Bytes(), &got)
			if (err != nil) != tt.wantErr {
				t.Fatalf("log line %q: error = %v, wantErr %v", buf.String(), err, tt.wantErr)
			}

			got.Leaked = strings.Contains(buf.String(), "secret")

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("logged %+v, want %+v", got, tt.want)
			}
		})
	}
}
