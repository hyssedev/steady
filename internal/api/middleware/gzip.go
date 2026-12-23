package middleware

import (
	"strconv"
	"strings"
)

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
