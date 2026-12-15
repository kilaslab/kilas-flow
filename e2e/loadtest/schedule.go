package main

import (
	"fmt"
	"math/rand/v2"
	"sort"
	"time"
)

// Stage is a stretch of time during which one tenant offers a constant mean
// rate. A tenant with several stages runs them back to back, which is how the
// ramp scenario raises the offered load step by step.
type Stage struct {
	Duration time.Duration `json:"duration"`
	// Rate is the mean arrivals per second for ONE tenant of the group.
	Rate float64 `json:"ratePerTenant"`
}

// TenantGroup is a set of tenants that share a load shape. Count tenants are
// provisioned for it, named <Label>-000, <Label>-001, …
type TenantGroup struct {
	Label  string  `json:"label"`
	Count  int     `json:"count"`
	Stages []Stage `json:"stages"`
	// MaxConcurrentExecutions, when positive, is written into each tenant's
	// limits.maxConcurrentExecutions quota before the load starts.
	MaxConcurrentExecutions int `json:"maxConcurrentExecutions,omitempty"`
}

// Arrival is one webhook delivery the generator owes at offset At from the
// start of the load.
type Arrival struct {
	At     time.Duration
	Tenant int // index into the flattened tenant list
	Stage  int // index of the stage the arrival falls in
}

// TenantName is the tenant ID provisioned for tenant i of a group.
func TenantName(group TenantGroup, i int) string {
	return fmt.Sprintf("%s-%03d", group.Label, i)
}

// TotalDuration is the length of the longest stage list among the groups.
func TotalDuration(groups []TenantGroup) time.Duration {
	var longest time.Duration
	for _, group := range groups {
		var total time.Duration
		for _, stage := range group.Stages {
			total += stage.Duration
		}
		longest = max(longest, total)
	}
	return longest
}

// BuildSchedule draws an open-loop Poisson arrival schedule for every tenant
// of every group and merges them into one list ordered by time. Open loop is
// deliberate: the generator sends at the scheduled instant whether or not
// earlier deliveries have been answered, so a slow server meets more load,
// not less, and the measurement does not suffer coordinated omission.
//
// The schedule is a pure function of the groups and the seed, so a run can be
// repeated with exactly the same arrivals.
func BuildSchedule(groups []TenantGroup, seed uint64) []Arrival {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	var arrivals []Arrival
	tenant := 0
	for _, group := range groups {
		for i := 0; i < group.Count; i++ {
			var stageStart time.Duration
			for stageIndex, stage := range group.Stages {
				stageEnd := stageStart + stage.Duration
				if stage.Rate > 0 {
					at := stageStart
					for {
						// Exponential inter-arrival gap with mean 1/rate.
						at += time.Duration(rng.ExpFloat64() / stage.Rate * float64(time.Second))
						if at >= stageEnd {
							break
						}
						arrivals = append(arrivals, Arrival{At: at, Tenant: tenant, Stage: stageIndex})
					}
				}
				stageStart = stageEnd
			}
			tenant++
		}
	}
	sort.SliceStable(arrivals, func(a, b int) bool { return arrivals[a].At < arrivals[b].At })
	return arrivals
}

// StageBounds returns the start and end offsets of each stage index, taken
// from the first group that has that many stages. Groups in one scenario are
// expected to share stage boundaries when they have several stages.
func StageBounds(groups []TenantGroup) [][2]time.Duration {
	var bounds [][2]time.Duration
	for _, group := range groups {
		var start time.Duration
		for i, stage := range group.Stages {
			if i >= len(bounds) {
				bounds = append(bounds, [2]time.Duration{start, start + stage.Duration})
			}
			start += stage.Duration
		}
	}
	return bounds
}
