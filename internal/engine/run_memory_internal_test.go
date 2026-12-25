package engine

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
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

// An expression has to wait for what it makes, whatever its result is, and a run that
// is small without that is small afterwards.
func TestWhatAnExpressionMakesIsAskedFor(t *testing.T) {
	const mb = 1 << 20
	large := map[string]any{"field": map[string]any{"mode": "expression", "value": "{{ 'x'.repeat(12000000).length }}"}}
	pool := runmemory.New(100*mb, true)
	memory := runMemoryOf(runmemory.With(t.Context(), pool.Account()))
	resolve := func(ctx context.Context) error {
		ctx, step := memory.step(ctx)
		defer step.End()
		_, err := expression.Resolve(large, expression.Context{Memory: memory.expressions(ctx)})
		return err
	}
	if err := resolve(t.Context()); err != nil {
		t.Fatal(err)
	}
	if memory.account.Data() != 0 || memory.large() {
		t.Errorf("it holds %d bytes afterwards, and is large: %v", memory.account.Data(), memory.large())
	}
	pool.Account().Hold(99 * mb)
	short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := resolve(short); !errors.Is(err, runmemory.ErrBusy) {
		t.Errorf("without memory: %v, want %v", err, runmemory.ErrBusy)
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
