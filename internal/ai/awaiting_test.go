package ai_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/awaiting"
)

type countedRun struct{ waits, all atomic.Int64 }

func (run *countedRun) Waits(int64) func() {
	run.waits.Add(1)
	run.all.Add(1)
	return func() { run.waits.Add(-1) }
}

func (*countedRun) Got(int64) {}

func (*countedRun) Kept() {}

// A run only waits while its agent asks the model, and not while a tool works.
func TestAnAgentSaysThatItsRunWaitsForTheModel(t *testing.T) {
	t.Parallel()
	run := &countedRun{}
	server := openaitest.New(t, openaitest.Calls(openaitest.Call{Name: "tool"}), openaitest.Text("done"))
	tool := funcTool{name: "tool", invoke: func(context.Context, string) (string, error) {
		if run.waits.Load() != 0 {
			t.Error("the run waits while a tool works")
		}
		return "", nil
	}}
	ctx, cancel := context.WithTimeout(awaiting.With(t.Context(), run), 10*time.Second)
	defer cancel()
	sink, _ := collect()
	result, err := ai.NewLoopRuntime().Run(ctx, agentOver(server, tool), sink)
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "done" || run.all.Load() != 2 || run.waits.Load() != 0 {
		t.Errorf("the agent said %q after %d waits, and %d go on", result.Output, run.all.Load(), run.waits.Load())
	}
}
