package goja

import (
	"math"
	"testing"
)

// What Node.js 22 gives.
func TestPowersAreExact(t *testing.T) {
	for _, one := range []struct{ x, y, want float64 }{
		{8, 1.0 / 3, 2}, {27, 1.0 / 3, 3}, {64, 1.0 / 3, 3.9999999999999996}, {1000, 1.0 / 3, 9.999999999999998}, {9, 1.5, 27}, {2, 0.5, math.Sqrt2},
		{1.0075, 360, 14.73057612304044}, {1.1, 10, 2.5937424601000023}, {0.5, 0.5, 0.7071067811865476}, {10, -3, 0.001}, {1.5, 2.5, 2.7556759606310752},
		{1e-300, 1.1, 0}, {1e300, 1.1, math.Inf(1)}, {2, -1074, 5e-324}, {2, 1023, 8.98846567431158e307},
		{-8, 1.0 / 3, math.NaN()}, {-2, 3, -8}, {-2, -3, -0.125}, {0, -1, math.Inf(1)}, {math.Copysign(0, -1), -3, math.Inf(-1)},
		{math.Inf(-1), 3, math.Inf(-1)}, {math.Inf(-1), -3, math.Copysign(0, -1)}, {0.5, math.Inf(1), 0}, {2, math.Inf(1), math.Inf(1)},
		{1, math.Inf(1), math.NaN()}, {-1, math.Inf(-1), math.NaN()}, {1, math.NaN(), math.NaN()}, {math.NaN(), 0, 1}, {math.NaN(), 1, math.NaN()},
	} {
		got := FloatPow(one.x, one.y)
		if math.Float64bits(got) != math.Float64bits(one.want) && !(math.IsNaN(got) && math.IsNaN(one.want)) {
			t.Errorf("%v ** %v = %v, want %v", one.x, one.y, got, one.want)
		}
	}
	for n := -307; n <= 308; n++ {
		if got := FloatLog10(math.Pow10(n)); got != float64(n) {
			t.Errorf("log10(1e%d) = %v", n, got)
		}
	}
}
