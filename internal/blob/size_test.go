package blob

import (
	"math"
	"testing"
)

func TestChunksOfAnySize(t *testing.T) {
	for size, want := range map[int64]int{0: 0, 1: 1, ChunkSize: 1, ChunkSize + 1: 2, MaxSize: MaxSize / ChunkSize, math.MinInt64: 0} {
		if n := Chunks(size); n != want {
			t.Errorf("Chunks(%d) = %d, want %d", size, n, want)
		}
	}
	if n := Chunks(math.MaxInt64); n <= 0 {
		t.Errorf("Chunks of the largest size is %d", n)
	}
}
