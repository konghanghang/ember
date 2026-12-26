package resourcepoints

import (
	"math"
	"testing"
)

func TestPointArithmetic(t *testing.T) {
	for _, tc := range []struct {
		balance, delta, want int64
		ok                   bool
	}{
		{0, 10, 10, true}, {5, -5, 0, true}, {5, -6, 0, false}, {math.MaxInt64, 1, 0, false}, {0, 0, 0, false},
	} {
		n, err := nextBalance(tc.balance, tc.delta)
		if (err == nil) != tc.ok || n != tc.want {
			t.Fatalf("invalid result %d %v", n, err)
		}
	}
}
