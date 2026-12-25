package engine

import (
	"log/slog"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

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
