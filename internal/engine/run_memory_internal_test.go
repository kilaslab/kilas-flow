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

// What stands in for thousands of failed items is asked for before it is made.
func TestWhatFailedItemsTurnIntoIsAskedForFirst(t *testing.T) {
	const many = 30_000
	node := workflow.IRNode{ID: "a", Name: "Read the picture", Definition: workflow.NodeDefinition{Outputs: []workflow.Port{{Name: "main"}, {Name: "error"}}}}
	input := workflow.NodeInput{mainPortName: make([]workflow.Item, many)}
	outcomes := make(ItemOutcomes, many)
	for index := range outcomes {
		input[mainPortName][index].JSON = map[string]any{"id": float64(index)}
		outcomes[index].Err = errors.New("no picture")
	}
	heap := func() int64 {
		runtime.GC()
		var now runtime.MemStats
		runtime.ReadMemStats(&now)
		return int64(now.HeapAlloc)
	}
	state := &runState{}
	for _, mode := range []errorMode{errorRegular, errorBranch} {
		for name, made := range map[string]struct {
			size int64
			make func() workflow.NodeOutput
		}{
			"each failed": {outcomes.size(node, input[mainPortName], mode).data, func() workflow.NodeOutput { return state.assembleOutcomes(node, nil, input, outcomes, mode) }},
			"all failed": {failedItems(node, input[mainPortName], outcomes[0].Err, mode == errorBranch).data, func() workflow.NodeOutput {
				return toleratedOutput(node, input, outcomes[0].Err, mode, true)
			}},
		} {
			before := heap()
			output := made.make()
			took := heap() - before
			if size := float64(made.size); float64(took) > 1.1*size || float64(took) < 0.4*size {
				t.Errorf("%s, %d: %d KB were asked for what takes %d KB", name, mode, made.size>>10, took>>10)
			}
			runtime.KeepAlive(output)
		}
	}

	pool := runmemory.New(8<<20, true).In(40 << 20)
	account := pool.Account()
	defer account.Close()
	memory := &runMemory{ctx: t.Context(), account: account}
	_, err := memory.keepFailed(t.Context(), input, nil, func(withInput bool) madeSize {
		return failedItems(node, input[mainPortName], outcomes[0].Err, withInput)
	},
		func(bool) workflow.NodeOutput {
			t.Error("they were made without room for them")
			return nil
		})
	if !runmemory.Refused(err) || errors.Is(err, runmemory.ErrBusy) || account.Data() != 0 {
		t.Errorf("%v with %d bytes held, want too much data", err, account.Data())
	}
}

// A full run goes on past failed items as long as the server has room for what stands in
// for them, and where it has none either, past a few.
func TestAFullRunGoesOnPastFailuresThatTheServerHasRoomFor(t *testing.T) {
	failing := workflow.IRNode{ID: "a", Name: "Read the picture", Definition: workflow.NodeDefinition{Outputs: []workflow.Port{{Name: "main"}}}}
	input := workflow.NodeInput{mainPortName: {{JSON: map[string]any{"id": 1.0}}}}
	for name, test := range map[string]struct {
		container     int64
		least, atMost int
	}{
		"a server that is full as well": {30 << 20, 100, 2000},
		"one with 16 MB more":           {50 << 20, 8000, 20_000},
		"one that nothing ends":         {0, 50_000, 50_000},
	} {
		t.Run(name, func(t *testing.T) {
			account := runmemory.New(8<<20, true).In(test.container).Account()
			defer account.Close()
			account.Hold(8 << 20)
			memory := &runMemory{ctx: t.Context(), account: account}
			past, err := 0, error(nil)
			for ; err == nil && past < 50_000; past++ {
				_, err = memory.keepFailed(t.Context(), input, nil, func(withInput bool) madeSize {
					return failedItems(failing, input[mainPortName], errors.New("no picture"), withInput)
				},
					func(withInput bool) workflow.NodeOutput {
						return toleratedOutput(failing, input, errors.New("no picture"), errorRegular, withInput)
					})
			}
			if past < test.least || past > test.atMost || (err == nil) != (test.container == 0) || err != nil && (!runmemory.Refused(err) || errors.Is(err, runmemory.ErrBusy)) {
				t.Errorf("it went on past %d failures and ended with %v", past, err)
			}
		})
	}
}
