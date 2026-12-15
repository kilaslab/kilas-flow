package main

import (
	"fmt"
	"sort"
	"time"
)

// unlimitedWebhooks is the deployment webhook allowance the throughput
// scenarios run under, so that what they measure is the queue and not the
// ingress rate limiter. The rate-limit scenario runs with the default.
const unlimitedWebhooks = 1_000_000

func steady(label string, count int, ratePerTenant float64, duration time.Duration) TenantGroup {
	return TenantGroup{Label: label, Count: count, Stages: []Stage{{Duration: duration, Rate: ratePerTenant}}}
}

func base(name, description, workflow string, maxConcurrent int, groups ...TenantGroup) Scenario {
	return Scenario{
		Name: name, Description: description, Workflow: workflow,
		MaxConcurrent: maxConcurrent, WebhookPerMinute: unlimitedWebhooks,
		Groups: groups, Warmup: 10 * time.Second, Drain: 90 * time.Second,
		Seed: 20261215, MaxInFlight: 1024,
	}
}

// rampSteps is the offered load, executions per second across all tenants,
// of the throughput ramps: 15 s each, from well under the light workflow's
// capacity on the reference machine to about twice it.
var rampSteps = []float64{50, 100, 150, 200, 300, 400}

func rampScenario(name, description, workflow string, maxConcurrent, tenants int) Scenario {
	scenario := base(name, description, workflow, maxConcurrent, ramp("t", tenants, 15*time.Second, rampSteps...))
	scenario.Warmup = 0
	scenario.Drain = 60 * time.Second
	return scenario
}

func fairness(name, description string, noisyRate float64, noisyQuota int) Scenario {
	groups := []TenantGroup{steady("quiet", 20, 2, 40*time.Second)}
	if noisyRate > 0 {
		noisy := steady("noisy", 1, noisyRate, 40*time.Second)
		noisy.MaxConcurrentExecutions = noisyQuota
		groups = append(groups, noisy)
	}
	scenario := base(name, description, "light", 10, groups...)
	scenario.Drain = 60 * time.Second
	return scenario
}

func throughputScenarios() []Scenario {
	return []Scenario{
		rampScenario("ramp-light-t1-w10", "1 tenant, light workflow, 10 workers, ramp 50→400/s", "light", 10, 1),
		rampScenario("ramp-light-t10-w10", "10 tenants, light workflow, 10 workers, ramp 50→400/s", "light", 10, 10),
		rampScenario("ramp-light-t100-w10", "100 tenants, light workflow, 10 workers, ramp 50→400/s", "light", 10, 100),
		rampScenario("ramp-light-t10-w4", "10 tenants, light workflow, 4 workers, ramp 50→400/s", "light", 4, 10),
		rampScenario("ramp-light-t10-w32", "10 tenants, light workflow, 32 workers, ramp 50→400/s", "light", 32, 10),
		rampScenario("ramp-http50-t10-w10", "10 tenants, 50 ms HTTP call, 10 workers, ramp 50→400/s", "http50", 10, 10),
		rampScenario("ramp-http50-t10-w32", "10 tenants, 50 ms HTTP call, 32 workers, ramp 50→400/s", "http50", 32, 10),
	}
}

func fairnessScenarios() []Scenario {
	return []Scenario{
		fairness("fair-quiet-only", "20 quiet tenants at 2/s each, no noisy neighbour", 0, 0),
		fairness("fair-noisy", "20 quiet tenants at 2/s each + 1 noisy tenant at 300/s", 300, 0),
		fairness("fair-noisy-quota", "as fair-noisy, the noisy tenant capped by maxConcurrentExecutions=2", 300, 2),
	}
}

func rateLimitScenario() Scenario {
	scenario := base("ratelimit-default", "default webhook allowance (600/min): one tenant at 40/s, one at 5/s, 30 s", "light", 10,
		steady("flood", 1, 40, 30*time.Second), steady("calm", 1, 5, 30*time.Second))
	scenario.WebhookPerMinute = 600
	scenario.Warmup = 0
	return scenario
}

func breakingPointScenario() Scenario {
	scenario := base("breaking-point", "10 tenants, light, 10 workers: 100, 200, 400, 800/s for 15 s each, then up to 60 s with no arrivals to drain", "light", 10,
		ramp("t", 10, 15*time.Second, 100, 200, 400, 800))
	scenario.Warmup = 0
	// The drain is the recovery half of the test: with no arrivals, how fast
	// does the backlog go? Long enough to see it, short enough to cut off a
	// queue that is not recovering.
	scenario.Drain = 60 * time.Second
	return scenario
}

// queueBoundScenario floods one tenant far past the queue's capacity with a
// per-tenant queue bound of 1,000, beside a tenant at a steady 5/s: the
// flood's queue should stop near the bound with the excess answered 429,
// and the calm tenant should be neither refused nor delayed by it.
func queueBoundScenario() Scenario {
	scenario := base("queue-bound", "execution.max_queued_per_tenant=1000: one tenant at 600/s for 20 s, one at 5/s, light, 10 workers", "light", 10,
		steady("flood", 1, 600, 20*time.Second), steady("calm", 1, 5, 20*time.Second))
	scenario.MaxQueuedPerTenant = 1000
	scenario.Warmup = 0
	scenario.Drain = 60 * time.Second
	return scenario
}

var suites = map[string]func() []Scenario{
	// smoke proves the harness end to end in about two minutes.
	"smoke": func() []Scenario {
		scenario := base("smoke", "2 tenants, 20/s total, light workflow, 10 workers", "light", 10,
			steady("t", 2, 10, 15*time.Second))
		scenario.Warmup = 5 * time.Second
		http := base("smoke-http50", "2 tenants, 20/s total, 50 ms HTTP workflow, 10 workers", "http50", 10,
			steady("t", 2, 10, 15*time.Second))
		http.Warmup = 5 * time.Second
		return []Scenario{scenario, http}
	},
	"throughput":     throughputScenarios,
	"fairness":       fairnessScenarios,
	"ratelimit":      func() []Scenario { return []Scenario{rateLimitScenario()} },
	"breaking-point": func() []Scenario { return []Scenario{breakingPointScenario()} },
	"queue-bound":    func() []Scenario { return []Scenario{queueBoundScenario()} },
	// full is everything above but smoke: about half an hour.
	"full": func() []Scenario {
		all := throughputScenarios()
		all = append(all, fairnessScenarios()...)
		all = append(all, rateLimitScenario(), breakingPointScenario(), queueBoundScenario())
		return all
	},
}

func ramp(label string, count int, duration time.Duration, totalRates ...float64) TenantGroup {
	group := TenantGroup{Label: label, Count: count}
	for _, total := range totalRates {
		group.Stages = append(group.Stages, Stage{Duration: duration, Rate: total / float64(count)})
	}
	return group
}

func suiteNames() []string {
	names := make([]string, 0, len(suites))
	for name := range suites {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Suite returns the scenarios of a named suite.
func Suite(name string) ([]Scenario, error) {
	build, ok := suites[name]
	if !ok {
		return nil, fmt.Errorf("unknown suite %q (have %v)", name, suiteNames())
	}
	return build(), nil
}
