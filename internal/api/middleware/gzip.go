package middleware

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

func Gzip(next http.Handler) http.Handler {
	// a new gzip writer allocates about 1 MB, so they are reused across requests
	pool := &sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Accept-Encoding")

		if !acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)

			return
		}

		gw := &gzipResponseWriter{ResponseWriter: w, pool: pool}
		defer gw.close()

		next.ServeHTTP(gw, r)
	})
}

func acceptsGzip(header string) bool {
	for part := range strings.SplitSeq(header, ",") {
		coding, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}

		q, ok := strings.CutPrefix(strings.TrimSpace(params), "q=")
		if !ok {
			return true
		}

		weight, err := strconv.ParseFloat(q, 64)

		return err == nil && weight > 0
	}

	return false
}

type gzipResponseWriter struct {
	http.ResponseWriter

	pool        *sync.Pool
	gz          *gzip.Writer
	wroteHeader bool
}

// only a full 200 is compressed: a 304 has no body and a 206 is a byte range of the uncompressed file
func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}

	g.wroteHeader = true

	h := g.Header()
	if code == http.StatusOK && h.Get("Content-Encoding") == "" {
		gz, ok := g.pool.Get().(*gzip.Writer)
		if ok {
			h.Del("Content-Length")
			h.Set("Content-Encoding", "gzip")
			gz.Reset(g.ResponseWriter)
			g.gz = gz
		}
	}

	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		// net/http would sniff the compressed bytes, so sniff the plain ones here
		h := g.Header()
		if h.Get("Content-Type") == "" && h.Get("Content-Encoding") == "" {
			h.Set("Content-Type", http.DetectContentType(p))
		}

		g.WriteHeader(http.StatusOK)
	}

	var out io.Writer = g.ResponseWriter
	if g.gz != nil {
		out = g.gz
	}

	n, err := out.Write(p)
	if err != nil {
		return n, fmt.Errorf("write response: %w", err)
	}

	return n, nil
}

func (g *gzipResponseWriter) close() {
	if g.gz == nil {
		return
	}

	// a failed close means the client went away, there is no one left to tell
	_ = g.gz.Close()

	g.gz.Reset(io.Discard)
	g.pool.Put(g.gz)
}
