package middleware

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestAcceptsGzip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		header string
		want   bool
	}{
		{name: "empty", header: "", want: false},
		{name: "browser default", header: "gzip, deflate, br, zstd", want: true},
		{name: "other codings only", header: "deflate, br", want: false},
		{name: "case does not matter", header: "GZIP", want: true},
		{name: "weighted", header: "br;q=1.0, gzip;q=0.5", want: true},
		{name: "refused", header: "gzip;q=0, br", want: false},
		{name: "bad weight", header: "gzip;q=x", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := acceptsGzip(tt.header); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("acceptsGzip(%q) = %v, want %v", tt.header, got, tt.want)
			}
		})
	}
}

type gzipResult struct {
	Encoding      string
	ContentType   string
	ContentLength string
	Vary          string
	Body          string
}

func TestGzip(t *testing.T) {
	t.Parallel()

	const page = "<!DOCTYPE html><title>steady</title>"

	tests := []struct {
		name           string
		acceptEncoding string
		status         int
		encoding       string
		want           gzipResult
		wantErr        bool
	}{
		{
			name:           "compressed when accepted",
			acceptEncoding: "gzip",
			want: gzipResult{
				Encoding:    "gzip",
				Vary:        "Accept-Encoding",
				ContentType: "text/html; charset=utf-8",
				Body:        page,
			},
		},
		{
			name: "plain otherwise",
			want: gzipResult{
				ContentLength: "36",
				Vary:          "Accept-Encoding",
				ContentType:   "text/html; charset=utf-8",
				Body:          page,
			},
		},
		{
			name:           "not modified is left alone",
			acceptEncoding: "gzip",
			status:         http.StatusNotModified,
			want: gzipResult{
				ContentLength: "36",
				Vary:          "Accept-Encoding",
				Body:          page,
			},
		},
		{
			name:           "byte range is left alone",
			acceptEncoding: "gzip",
			status:         http.StatusPartialContent,
			want: gzipResult{
				ContentLength: "36",
				Vary:          "Accept-Encoding",
				Body:          page,
			},
		},
		{
			name:           "already encoded is left alone",
			acceptEncoding: "gzip",
			encoding:       "br",
			want: gzipResult{
				Encoding:      "br",
				ContentLength: "36",
				Vary:          "Accept-Encoding",
				Body:          page,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := Gzip(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", "36")

				if tt.encoding != "" {
					w.Header().Set("Content-Encoding", tt.encoding)
				}

				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}

				_, _ = io.WriteString(w, page)
			}))

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.Header.Set("Accept-Encoding", tt.acceptEncoding)

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			got, err := readGzipResult(rec.Result())
			if (err != nil) != tt.wantErr {
				t.Fatalf("readGzipResult() error = %v, wantErr %v", err, tt.wantErr)
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Gzip() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func readGzipResult(res *http.Response) (gzipResult, error) {
	defer func() { _ = res.Body.Close() }()

	body := io.Reader(res.Body)

	if res.Header.Get("Content-Encoding") == "gzip" {
		gz, err := gzip.NewReader(res.Body)
		if err != nil {
			return gzipResult{}, err
		}

		body = gz
	}

	b, err := io.ReadAll(body)

	return gzipResult{
		Encoding:      res.Header.Get("Content-Encoding"),
		ContentType:   res.Header.Get("Content-Type"),
		ContentLength: res.Header.Get("Content-Length"),
		Vary:          res.Header.Get("Vary"),
		Body:          string(b),
	}, err
}
