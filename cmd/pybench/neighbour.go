package main

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// neighbour times one tenant's small job while another tenant's code loops or
// fills its memory, again and again.
func neighbour(names []string) {
	s := scenarios()[1]
	for _, name := range names {
		for _, bad := range []struct{ name, python, javascript string }{
			{"nothing", "return []", "return []"},
			{"endless loop", "while True: pass", "for (;;) {}"},
			{"memory", "x=[]\nwhile True: x.append('x'*1000000)", "const x=[]; for (;;) x.push(new Array(100000).fill(1))"},
		} {
			p := pool(name, 2)
			ctx, cancel := context.WithCancel(context.Background())
			source := bad.javascript
			if isPython(name) {
				source = bad.python
			}
			ended := 0
			var group sync.WaitGroup
			group.Go(func() {
				for ctx.Err() == nil {
					_, _ = p.Run(ctx, jsrun.Task{Source: source, Items: rows(1), Tenant: "bad", Limits: jsrun.Limits{Timeout: time.Second}})
					ended++
				}
			})
			failed := 0
			var took []float64
			for began := time.Now(); time.Since(began) < 5*time.Second; {
				at := time.Now()
				task := s.task(name)
				task.Tenant = "good"
				if _, err := p.Run(context.Background(), task); err != nil {
					failed++
				}
				took = append(took, float64(time.Since(at).Microseconds())/1000)
			}
			cancel()
			group.Wait()
			slices.Sort(took)
			emit(map[string]any{"suite": "neighbour", "engine": name, "beside": bad.name, "runs": len(took), "failed": failed, "p50_ms": took[len(took)/2], "p99_ms": took[len(took)*99/100], "bad_runs_ended": ended})
			p.Close()
		}
	}
}
