package middleware

import (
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
