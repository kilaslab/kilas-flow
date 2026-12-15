package main

import (
	"math"
	"testing"
)

func TestNearestRank(t *testing.T) {
	sorted := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for _, tc := range []struct {
		q    float64
		want float64
	}{
		{0.01, 1}, {0.10, 1}, {0.11, 2}, {0.50, 5}, {0.95, 10}, {0.99, 10}, {1, 10},
	} {
		got, ok := NearestRank(sorted, tc.q)
		if !ok || got != tc.want {
			t.Errorf("NearestRank(q=%v) = %v, %v; want %v", tc.q, got, ok, tc.want)
		}
	}
	if _, ok := NearestRank(nil, 0.5); ok {
		t.Error("NearestRank of an empty sample reported ok")
	}
	if _, ok := NearestRank(sorted, 0); ok {
		t.Error("NearestRank(q=0) reported ok")
	}
}

func TestSummariseHundredValues(t *testing.T) {
	values := make([]float64, 100)
	for i := range values {
		values[99-i] = float64(i + 1) // descending, to prove Summarise sorts
	}
	summary := Summarise(values)
	check := func(name string, got *float64, want float64) {
		t.Helper()
		if got == nil || *got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	check("p50", summary.P50, 50)
	check("p95", summary.P95, 95)
	check("p99", summary.P99, 99)
	check("max", summary.Max, 100)
	check("mean", summary.Mean, 50.5)
	if values[0] != 100 {
		t.Error("Summarise modified its input")
	}
}

func TestSummariseReportsCensoredPercentilesAsUnknown(t *testing.T) {
	values := make([]float64, 0, 100)
	for i := 1; i <= 96; i++ {
		values = append(values, float64(i))
	}
	for i := 0; i < 4; i++ {
		values = append(values, math.Inf(1))
	}
	summary := Summarise(values)
	if summary.Censored != 4 || summary.Count != 100 {
		t.Fatalf("count/censored = %d/%d, want 100/4", summary.Count, summary.Censored)
	}
	if summary.P95 == nil || *summary.P95 != 95 {
		t.Errorf("p95 = %v, want 95 (below the censored tail)", summary.P95)
	}
	if summary.P99 != nil || summary.Max != nil {
		t.Errorf("p99/max = %v/%v, want unknown: they land on unfinished runs", summary.P99, summary.Max)
	}
	if summary.Mean != nil {
		t.Errorf("mean = %v, want unknown when any value is censored", *summary.Mean)
	}
}

func TestShareOf(t *testing.T) {
	shares := ShareOf(map[string]int{"a": 1, "b": 3})
	if shares["a"] != 0.25 || shares["b"] != 0.75 {
		t.Errorf("ShareOf = %v", shares)
	}
	if len(ShareOf(map[string]int{})) != 0 {
		t.Error("ShareOf of nothing is not empty")
	}
}
