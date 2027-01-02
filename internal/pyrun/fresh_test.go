package pyrun

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

func BenchmarkOneJob(b *testing.B) {
	for _, kind := range []string{Fresh, Snapshot} {
		b.Run(kind, func(b *testing.B) {
			runner, err := New(kind, 512<<20)
			if err != nil {
				b.Fatal(err)
			}
			job := jsrun.Job{Source: "return [{'a': 1}]", Mode: jsrun.ModeAllItems, Input: `[{"json":{"a":1}}]`, Limits: jsrun.DefaultLimits()}
			for b.Loop() {
				if _, err := runner.Execute(job); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
