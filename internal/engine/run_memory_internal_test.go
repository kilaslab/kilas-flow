package engine

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"slices"
	"strings"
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

// A run asks for the memory to save a step before the step's items get their
// origins, so it has to know about how long those will be.
func TestTheOriginsThatItemsWillGetAreAskedFor(t *testing.T) {
	const many = 1000
	hook := &workflow.PairedItem{SourceNodeID: "hook", From: []workflow.ItemRef{{NodeID: "hook", Port: "main"}}}
	one := workflow.NodeInput{"main": {{Paired: hook}}}
	each := workflow.NodeInput{"main": make([]workflow.Item, many)}
	for index := range each["main"] {
		each["main"][index].Paired = &workflow.PairedItem{SourceNodeID: "rows", SourcePort: "main", ItemIndex: index, Parent: hook,
			From: []workflow.ItemRef{{NodeID: "rows", Port: "main", Index: index}}}
	}
	step := workflow.IRNode{ID: "step"}
	from := []workflow.IREdge{{Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "before", Port: "main"}, Target: workflow.Endpoint{NodeID: "step", Port: "main"}}}
	for name, test := range map[string]struct {
		input workflow.NodeInput
		named bool
	}{
		"many of one": {one, false}, "many of one that say so": {one, true}, "one of each": {each, false},
	} {
		output := workflow.NodeOutput{make([]workflow.Item, many)}
		if test.named {
			for index := range output[0] {
				inherited := *hook
				output[0][index].Paired = &inherited
			}
		}
		asked := originsText(output) + addedOrigins(test.input, output)
		state := &runState{runs: map[string][]workflow.NodeOutput{}}
		state.stampProvenance(step, from, test.input, output)
		anchorFanOuts(step, output, 0)
		if is := originsText(output); asked < is*80/100 || asked > is*250/100 {
			t.Errorf("%s: %d bytes are asked for, and the origins take %d", name, asked, is)
		}
	}
}

// What a run holds while it waits is saved whole, and its items name where they
// come from in every step that has them.
func TestTheLengthOfAPausedRunWithManySmallItemsIsKnown(t *testing.T) {
	hook := &workflow.PairedItem{SourceNodeID: "hook", From: []workflow.ItemRef{{NodeID: "hook", Port: "main"}}}
	rows := make([]workflow.Item, 12_000)
	for index := range rows {
		rows[index] = workflow.Item{
			JSON: map[string]any{"id": float64(index), "text": strings.Repeat("x", 100)},
			Paired: &workflow.PairedItem{SourceNodeID: "rows", SourcePort: "main", ItemIndex: index, Parent: hook,
				From: []workflow.ItemRef{{NodeID: "rows", Port: "main", Index: index}}},
		}
	}
	output := workflow.NodeOutput{rows}
	checkpoint := Checkpoint{
		Input:     workflow.NodeInput{"main": slices.Clone(rows)},
		Completed: map[string]workflow.NodeOutput{"a": {slices.Clone(rows)}, "b": {slices.Clone(rows)}},
		Runs:      map[string][]workflow.NodeOutput{"a": {output}, "b": {{slices.Clone(rows)}}},
	}
	counted := checkpoint.text()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	raw, err := marshalShared(checkpoint)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	length := int64(len(raw))
	if counted < length*90/100 || counted > length*150/100 {
		t.Errorf("%d bytes are counted for a checkpoint of %d", counted, length)
	}
	// Only the text itself is counted, so there is little beside it.
	if took := int64(after.TotalAlloc - before.TotalAlloc); took > 2*length+8<<20 {
		t.Errorf("writing a checkpoint of %d bytes took %d", length, took)
	}
}
