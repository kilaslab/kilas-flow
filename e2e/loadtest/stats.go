package main

import (
	"math"
	"sort"
)

// Percentiles summarises a latency sample in milliseconds.
//
// A sample may contain censored values: executions that had not started (or
// finished) when the run was cut off. They are recorded as +Inf, sort last,
// and a percentile that lands on one is reported as null rather than as the
// largest finite value, because "at least the cut-off" is all that is known.
// Dropping them instead would make an overloaded run look faster the more of
// its work it failed to finish.
type Percentiles struct {
	Count    int      `json:"count"`
	Censored int      `json:"censored"`
	Mean     *float64 `json:"meanMs"`
	P50      *float64 `json:"p50Ms"`
	P95      *float64 `json:"p95Ms"`
	P99      *float64 `json:"p99Ms"`
	Max      *float64 `json:"maxMs"`
}

// NearestRank returns the q-quantile (0 < q <= 1) of an ascending sorted
// sample by the nearest-rank method: the smallest value with at least q of the
// sample at or below it. ok is false for an empty sample.
func NearestRank(sorted []float64, q float64) (value float64, ok bool) {
	if len(sorted) == 0 || q <= 0 || q > 1 {
		return 0, false
	}
	rank := int(math.Ceil(q * float64(len(sorted))))
	rank = min(max(rank, 1), len(sorted))
	return sorted[rank-1], true
}

// Summarise computes Percentiles over values in milliseconds; +Inf marks a
// censored value. The input is not modified.
func Summarise(values []float64) Percentiles {
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	summary := Percentiles{Count: len(sorted)}
	var sum float64
	finite := 0
	for _, value := range sorted {
		if math.IsInf(value, 1) {
			summary.Censored++
			continue
		}
		sum += value
		finite++
	}
	finiteOrNil := func(value float64, ok bool) *float64 {
		if !ok || math.IsInf(value, 1) {
			return nil
		}
		rounded := math.Round(value*100) / 100
		return &rounded
	}
	if finite > 0 && summary.Censored == 0 {
		summary.Mean = finiteOrNil(sum/float64(finite), true)
	}
	summary.P50 = finiteOrNil(NearestRank(sorted, 0.50))
	summary.P95 = finiteOrNil(NearestRank(sorted, 0.95))
	summary.P99 = finiteOrNil(NearestRank(sorted, 0.99))
	summary.Max = finiteOrNil(NearestRank(sorted, 1))
	return summary
}

// ShareOf returns each key's fraction of the total count, rounded to four
// places. An empty map yields an empty result.
func ShareOf(counts map[string]int) map[string]float64 {
	total := 0
	for _, count := range counts {
		total += count
	}
	shares := make(map[string]float64, len(counts))
	if total == 0 {
		return shares
	}
	for key, count := range counts {
		shares[key] = math.Round(float64(count)/float64(total)*10000) / 10000
	}
	return shares
}
