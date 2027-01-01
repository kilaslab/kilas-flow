package jsmath

import "math"

// Round is Math.round: a half goes up, also below zero, so -2.5 is -2. Adding a half first
// would round 0.49999999999999994 to 1 and move a whole number beyond 2^52.
func Round(x float64) float64 {
	down := math.Floor(x)
	if x-down >= 0.5 {
		down++
	}
	return down
}

// Hypot is Math.hypot: the numbers are divided by the largest, so that no square
// overflows, and added with what each step loses.
func Hypot(values []float64) float64 {
	largest, missing := 0.0, false
	for _, value := range values {
		missing = missing || math.IsNaN(value)
		largest = max(largest, math.Abs(value))
		if math.IsInf(value, 0) {
			return math.Inf(1)
		}
	}
	if missing {
		return math.NaN()
	}
	if largest == 0 {
		return 0
	}
	sum, lost := 0.0, 0.0
	for _, value := range values {
		part := math.Abs(value) / largest
		square := float64(part*part) - lost
		next := sum + square
		lost = (next - sum) - square
		sum = next
	}
	return math.Sqrt(sum) * largest
}
