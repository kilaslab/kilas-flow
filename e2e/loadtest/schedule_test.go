package main

import (
	"math"
	"testing"
	"time"
)

func TestBuildScheduleIsOrderedDeterministicAndNearTheMeanRate(t *testing.T) {
	groups := []TenantGroup{
		{Label: "quiet", Count: 4, Stages: []Stage{{Duration: 50 * time.Second, Rate: 20}}},
		{Label: "noisy", Count: 1, Stages: []Stage{{Duration: 50 * time.Second, Rate: 200}}},
	}
	first := BuildSchedule(groups, 7)
	second := BuildSchedule(groups, 7)
	if len(first) != len(second) {
		t.Fatalf("same seed gave %d then %d arrivals", len(first), len(second))
	}
	perTenant := map[int]int{}
	for i, arrival := range first {
		if arrival != second[i] {
			t.Fatalf("arrival %d differs between two builds with the same seed: %+v vs %+v", i, arrival, second[i])
		}
		if i > 0 && arrival.At < first[i-1].At {
			t.Fatalf("arrival %d at %v precedes arrival %d at %v", i, arrival.At, i-1, first[i-1].At)
		}
		if arrival.At < 0 || arrival.At >= 50*time.Second {
			t.Fatalf("arrival %d at %v is outside the stage", i, arrival.At)
		}
		perTenant[arrival.Tenant]++
	}
	// Poisson count over 50 s: mean 1000 (sd ~32) for a quiet tenant and
	// 10000 (sd 100) for the noisy one; 5 sd is a bound no correct generator
	// crosses by chance in practice.
	for tenant := 0; tenant < 4; tenant++ {
		if got := perTenant[tenant]; math.Abs(float64(got)-1000) > 5*math.Sqrt(1000) {
			t.Errorf("quiet tenant %d got %d arrivals, want about 1000", tenant, got)
		}
	}
	if got := perTenant[4]; math.Abs(float64(got)-10000) > 5*math.Sqrt(10000) {
		t.Errorf("noisy tenant got %d arrivals, want about 10000", got)
	}
	if other := BuildSchedule(groups, 8); len(other) == len(first) && other[0] == first[0] && other[len(other)-1] == first[len(first)-1] {
		t.Errorf("a different seed produced what looks like the same schedule")
	}
}

func TestBuildScheduleRespectsStageBoundariesAndRates(t *testing.T) {
	groups := []TenantGroup{{Label: "ramp", Count: 2, Stages: []Stage{
		{Duration: 10 * time.Second, Rate: 0},
		{Duration: 10 * time.Second, Rate: 50},
		{Duration: 10 * time.Second, Rate: 200},
	}}}
	arrivals := BuildSchedule(groups, 1)
	perStage := map[int]int{}
	for _, arrival := range arrivals {
		lower := time.Duration(arrival.Stage) * 10 * time.Second
		if arrival.At < lower || arrival.At >= lower+10*time.Second {
			t.Fatalf("arrival at %v is tagged stage %d", arrival.At, arrival.Stage)
		}
		perStage[arrival.Stage]++
	}
	if perStage[0] != 0 {
		t.Errorf("a zero-rate stage produced %d arrivals", perStage[0])
	}
	// Two tenants × 10 s: means 1000 and 4000.
	if got := perStage[1]; math.Abs(float64(got)-1000) > 5*math.Sqrt(1000) {
		t.Errorf("stage 1 got %d arrivals, want about 1000", got)
	}
	if got := perStage[2]; math.Abs(float64(got)-4000) > 5*math.Sqrt(4000) {
		t.Errorf("stage 2 got %d arrivals, want about 4000", got)
	}
	bounds := StageBounds(groups)
	if len(bounds) != 3 || bounds[2] != [2]time.Duration{20 * time.Second, 30 * time.Second} {
		t.Errorf("StageBounds = %v", bounds)
	}
	if TotalDuration(groups) != 30*time.Second {
		t.Errorf("TotalDuration = %v, want 30s", TotalDuration(groups))
	}
}

func TestTenantNameIsStableAndZeroPadded(t *testing.T) {
	if got := TenantName(TenantGroup{Label: "quiet"}, 7); got != "quiet-007" {
		t.Errorf("TenantName = %q, want quiet-007", got)
	}
}
