package blobnet

import (
	"math"
	"strconv"
	"testing"

	"github.com/apv022/sol/internal/blob"
)

func TestParseSize(t *testing.T) {
	for _, n := range []int64{0, 1, blob.MaxSize} {
		if got, ok := parseSize(strconv.FormatInt(n, 10)); !ok || got != n {
			t.Errorf("%d: %d %v", n, got, ok)
		}
	}
	for _, s := range []string{"", "x", "-1", strconv.FormatInt(blob.MaxSize+1, 10), strconv.FormatInt(math.MaxInt64, 10), "9223372036854775808"} {
		if _, ok := parseSize(s); ok {
			t.Errorf("%q accepted", s)
		}
	}
}
