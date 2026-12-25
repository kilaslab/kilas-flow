package engine

import (
	"github.com/kilaslab/kilas-flow/internal/execution"
	"log/slog"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A step gets a copy of its input. One item can be as large as a thousand.
func TestTheCopyOfAStepsInputIsCounted(t *testing.T) {
	rows := make([]any, 10_000)
	for index := range rows {
		rows[index] = map[string]any{"id": float64(index)}
	}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"rows": rows}}}}
	for name, held := range map[string]int64{"a run that is counted": 5 << 20, "one that is not": 1000} {
		account := runmemory.New(64<<20, true).Account()
		if err := account.Take(t.Context(), runmemory.Ask{Data: held}); err != nil {
			t.Fatal(err)
		}
		memory := runMemoryOf(runmemory.With(t.Context(), account))
		ctx, step := memory.step(t.Context())
		if err := memory.input(ctx, input); err != nil {
			t.Fatal(err)
		}
		counted := account.Data() - held
		if large := held > 1<<20; large != (counted > 3<<20) {
			t.Errorf("%s: %d bytes are counted for a copy of 10,000 objects", name, counted)
		}
		step.End()
		if account.Data() != held {
			t.Errorf("%s: it holds %d bytes after the step, want %d", name, account.Data(), held)
		}
		account.Close()
	}
}

// Where there is no memory for a second copy of a run's data, its record goes
// without it. The run itself keeps it: some of its steps may not be stored yet.
func TestARunKeepsTheDataThatItsRecordGoesWithout(t *testing.T) {
	const mb = 1 << 20
	pool := runmemory.New(20*mb, true)
	account := pool.Account()
	defer account.Close()
	if err := account.Take(t.Context(), runmemory.Ask{Data: 15 * mb}); err != nil {
		t.Fatal(err)
	}
	outputs := []workflow.NodeOutput{{{{JSON: map[string]any{"text": string(make([]byte, 6*mb))}}}}}
	result := Result{memory: &runMemory{ctx: t.Context(), account: account}, NodeRuns: []NodeRun{{NodeID: "large", Output: outputs[0]}}}
	service := &Service{log: slog.New(slog.DiscardHandler)}
	outcome := service.outcomeOf(execution.Record{ID: "exec_1"}, fastVersion{}, result, nil, true, true)
	defer outcome.saved()
	if !outcome.unread || outcome.record.Status == execution.StatusSucceeded {
		t.Fatalf("the record has its data: %v, %s", outcome.unread, outcome.record.Status)
	}
	if len(result.NodeRuns[0].Output) == 0 {
		t.Error("the run lost its data")
	}
}
