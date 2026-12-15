package metrics

import "testing"

func TestLiquidityImbalance(t *testing.T) {
	cases := []struct {
		name         string
		above, below float64
		want         float64
		ok           bool
	}{
		{"сверху втрое больше", 3, 1, 0.5, true},
		{"поровну", 5, 5, 0, true},
		{"только сверху", 7, 0, 1, true},
		{"только снизу", 0, 4, -1, true},
		{"пусто", 0, 0, 0, false},
	}
	for _, c := range cases {
		got, ok := LiquidityImbalance(c.above, c.below)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got %v ok=%v, want %v ok=%v", c.name, got, ok, c.want, c.ok)
		}
	}
}
