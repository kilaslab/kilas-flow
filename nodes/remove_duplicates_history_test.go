package nodes_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func dedupeRequest(store engine.DedupeStore) engine.Request {
	return engine.Request{
		Dedupe:    store,
		Execution: engine.ExecutionContext{TenantID: "tenant-a", WorkflowID: "wf-1"},
	}
}

func dedupeItems(values ...any) workflow.NodeInput {
	items := make([]workflow.Item, len(values))
	for index, value := range values {
		items[index] = workflow.Item{JSON: map[string]any{"key": value, "at": index}}
	}
	return workflow.NodeInput{"main": items}
}

// runDedupe runs one Remove Duplicates node, with id, against the history
// and answers the keys it kept.
func runDedupe(t *testing.T, store engine.DedupeStore, id string, parameters map[string]any, input workflow.NodeInput) []any {
	t.Helper()
	ir := flowNode(t, nodes.RemoveDuplicatesNodeType, parameters)
	ir.ID = id
	output, err := flowExecutor(t, nodes.RemoveDuplicatesExecutorID).Execute(context.Background(), ir, input, dedupeRequest(store))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	kept := make([]any, len(output[0]))
	for index, item := range output[0] {
		kept[index] = item.JSON["key"]
	}
	return kept
}

func seenKeys(extra map[string]any) map[string]any {
	parameters := map[string]any{
		"operation":   "removeItemsSeenInPreviousExecutions",
		"dedupeValue": "{{ $json.key }}",
	}
	for key, value := range extra {
		parameters[key] = value
	}
	return parameters
}

// A value one run let through is dropped by every later run, and a value
// repeated within one input is kept once.
func TestRemoveDuplicatesDropsWhatEarlierRunsLetThrough(t *testing.T) {
	t.Parallel()
	store := engine.NewMemoryDedupeStore()

	if got := runDedupe(t, store, "n1", seenKeys(nil), dedupeItems(1.0, 2.0, 2.0, 3.0)); fmt.Sprint(got) != "[1 2 3]" {
		t.Fatalf("first run kept %v, want each value once", got)
	}
	// "4" and 4 are one value, as n8n compares them.
	if got := runDedupe(t, store, "n1", seenKeys(nil), dedupeItems(3.0, 4.0, "4", "x")); fmt.Sprint(got) != "[4 x]" {
		t.Fatalf("second run kept %v, want only what is new", got)
	}
	// Another node keeps its own history...
	if got := runDedupe(t, store, "n2", seenKeys(nil), dedupeItems(1.0)); fmt.Sprint(got) != "[1]" {
		t.Fatalf("another node kept %v, want its own history", got)
	}
	// ...unless both share the workflow's.
	shared := seenKeys(map[string]any{"scope": "workflow"})
	runDedupe(t, store, "n3", shared, dedupeItems("w"))
	if got := runDedupe(t, store, "n4", shared, dedupeItems("w", "v")); fmt.Sprint(got) != "[v]" {
		t.Fatalf("a workflow-scoped node kept %v, want what the other one saw dropped", got)
	}
}

// The history keeps only its newest values; one it forgot is new again.
func TestRemoveDuplicatesForgetsPastItsHistorySize(t *testing.T) {
	t.Parallel()
	store := engine.NewMemoryDedupeStore()
	parameters := seenKeys(map[string]any{"historySize": float64(2)})

	runDedupe(t, store, "n1", parameters, dedupeItems("a", "b", "c"))
	if got := runDedupe(t, store, "n1", parameters, dedupeItems("a", "b", "c")); fmt.Sprint(got) != "[a]" {
		t.Fatalf("kept %v, want only the forgotten a", got)
	}
}

// An incremental key keeps only values above the highest one let through.
func TestRemoveDuplicatesKeepsOnlyHigherIncrementalValues(t *testing.T) {
	t.Parallel()
	store := engine.NewMemoryDedupeStore()
	parameters := map[string]any{
		"operation": "removeItemsSeenInPreviousExecutions", "logic": "removeItemsUpToStoredIncrementalKey",
		"incrementalDedupeValue": "{{ $json.key }}",
	}
	if got := runDedupe(t, store, "n1", parameters, dedupeItems(5.0, 3.0, 7.0)); fmt.Sprint(got) != "[5 3 7]" {
		t.Fatalf("first run kept %v, want everything", got)
	}
	if got := runDedupe(t, store, "n1", parameters, dedupeItems(6.0, 7.0, 8.0, "9")); fmt.Sprint(got) != "[8 9]" {
		t.Fatalf("second run kept %v, want what is above 7", got)
	}
	if mark, _, _ := store.LoadDedupeMark(context.Background(), repository.TenantScope{ID: "tenant-a"}, "wf-1", "node:n1", "incremental"); mark.Value != "9" {
		t.Fatalf("mark = %q, want 9", mark)
	}

	ir := flowNode(t, nodes.RemoveDuplicatesNodeType, parameters)
	_, err := flowExecutor(t, nodes.RemoveDuplicatesExecutorID).Execute(context.Background(), ir, dedupeItems(10.0, "ten"), dedupeRequest(store))
	if err == nil || !strings.Contains(err.Error(), "item 2") || !strings.Contains(err.Error(), "not a number") {
		t.Fatalf("Execute() error = %v, want the second item named as not a number", err)
	}
}

// An ID longer than a float64 holds is compared as it is, whether it is a number or
// text. Rounded, it was the same as the ones next to it, and those were dropped.
func TestRemoveDuplicatesTellsLongNumbersApart(t *testing.T) {
	t.Parallel()
	store := engine.NewMemoryDedupeStore()
	parameters := map[string]any{
		"operation": "removeItemsSeenInPreviousExecutions", "logic": "removeItemsUpToStoredIncrementalKey",
		"incrementalDedupeValue": "{{ $json.key }}",
	}
	for _, test := range []struct {
		input workflow.NodeInput
		want  string
	}{
		{dedupeItems("1234567890123456789"), "[1234567890123456789]"},
		{dedupeItems("1234567890123456789", "1234567890123456790"), "[1234567890123456790]"},
		{dedupeItems(int64(1234567890123456790), int64(1234567890123456791)), "[1234567890123456791]"},
		{dedupeItems("1234567890123456791.5", 1e18), "[1234567890123456791.5]"},
		{dedupeItems(2e18), "[2e+18]"},
	} {
		if got := runDedupe(t, store, "n1", parameters, test.input); fmt.Sprint(got) != test.want {
			t.Errorf("kept %v, want %s", got, test.want)
		}
	}
	tenant := repository.TenantScope{ID: "tenant-a"}
	if swapped, err := store.SwapDedupeMark(context.Background(), tenant, "wf-1", "node:old", "incremental", repository.DedupeMark{}, false, repository.DedupeMark{Value: "1.2345678901234568e+18"}); !swapped || err != nil {
		t.Fatalf("SwapDedupeMark() = %v, %v", swapped, err)
	}
	if got := runDedupe(t, store, "old", parameters, dedupeItems(1e18, 3e18)); fmt.Sprint(got) != "[3e+18]" {
		t.Errorf("against a mark as 0.1.0 wrote it, kept %v", got)
	}
}

// A date key keeps only items dated after the latest one let through.
func TestRemoveDuplicatesKeepsOnlyLaterDates(t *testing.T) {
	t.Parallel()
	store := engine.NewMemoryDedupeStore()
	parameters := map[string]any{
		"operation": "removeItemsSeenInPreviousExecutions", "logic": "removeItemsUpToStoredDate",
		"dateDedupeValue": "{{ $json.key }}",
	}
	runDedupe(t, store, "n1", parameters, dedupeItems("2026-12-01T10:00:00Z", "2026-12-02T10:00:00+07:00"))
	got := runDedupe(t, store, "n1", parameters, dedupeItems("2026-12-02T03:00:00Z", "2026-12-02T03:00:01Z"))
	// 10:00+07:00 is 03:00Z: equal is not later.
	if fmt.Sprint(got) != "[2026-12-02T03:00:01Z]" {
		t.Fatalf("kept %v, want only the later instant", got)
	}
}

// movingMarkStore is a history another run writes to between this run's read
// and its write, once.
type movingMarkStore struct {
	*engine.MemoryDedupeStore
	moved bool
}

func (store *movingMarkStore) SwapDedupeMark(ctx context.Context, tenant repository.TenantScope, workflowID, scope, kind string, previous repository.DedupeMark, hadPrevious bool, next repository.DedupeMark) (bool, error) {
	if !store.moved {
		store.moved = true
		current, had, _ := store.LoadDedupeMark(ctx, tenant, workflowID, scope, kind)
		if _, err := store.MemoryDedupeStore.SwapDedupeMark(ctx, tenant, workflowID, scope, kind, current, had, repository.DedupeMark{Value: "10"}); err != nil {
			return false, err
		}
	}
	return store.MemoryDedupeStore.SwapDedupeMark(ctx, tenant, workflowID, scope, kind, previous, hadPrevious, next)
}

// When another run raised the mark first, the items are judged again against
// the new mark rather than let through on the stale one.
func TestRemoveDuplicatesJudgesAgainWhenAnotherRunMovedTheMark(t *testing.T) {
	t.Parallel()
	store := &movingMarkStore{MemoryDedupeStore: engine.NewMemoryDedupeStore()}
	parameters := map[string]any{
		"operation": "removeItemsSeenInPreviousExecutions", "logic": "removeItemsUpToStoredIncrementalKey",
		"incrementalDedupeValue": "{{ $json.key }}",
	}
	if got := runDedupe(t, store, "n1", parameters, dedupeItems(4.0, 11.0, 12.0)); fmt.Sprint(got) != "[11 12]" {
		t.Fatalf("kept %v, want only what is above the other run's 10", got)
	}
	if mark, _, _ := store.LoadDedupeMark(context.Background(), repository.TenantScope{ID: "tenant-a"}, "wf-1", "node:n1", "incremental"); mark.Value != "12" {
		t.Fatalf("mark = %q, want 12", mark)
	}
}

// Clearing passes the items on and lets what was seen through again.
func TestRemoveDuplicatesClearsItsHistory(t *testing.T) {
	t.Parallel()
	store := engine.NewMemoryDedupeStore()
	runDedupe(t, store, "n1", seenKeys(nil), dedupeItems("a"))
	if got := runDedupe(t, store, "n1", map[string]any{"operation": "clearDeduplicationHistory", "mode": "cleanDatabase"}, dedupeItems("p", "q")); fmt.Sprint(got) != "[p q]" {
		t.Fatalf("clearing passed on %v, want its input", got)
	}
	if got := runDedupe(t, store, "n1", seenKeys(nil), dedupeItems("a")); fmt.Sprint(got) != "[a]" {
		t.Fatalf("after clearing kept %v, want a again", got)
	}
}

// What the node needs and does not have, it names.
func TestRemoveDuplicatesNamesWhatItsHistoryNeeds(t *testing.T) {
	t.Parallel()
	run := func(parameters map[string]any, request engine.Request) error {
		_, err := flowExecutor(t, nodes.RemoveDuplicatesExecutorID).Execute(context.Background(),
			flowNode(t, nodes.RemoveDuplicatesNodeType, parameters), dedupeItems("a"), request)
		return err
	}
	if err := run(seenKeys(nil), engine.Request{Execution: engine.ExecutionContext{WorkflowID: "wf-1"}}); err == nil || !strings.Contains(err.Error(), "keeps no deduplication history") {
		t.Fatalf("no store: error = %v", err)
	}
	if err := run(seenKeys(nil), engine.Request{Dedupe: engine.NewMemoryDedupeStore()}); err == nil || !strings.Contains(err.Error(), "save the workflow") {
		t.Fatalf("unsaved workflow: error = %v", err)
	}
	if err := run(map[string]any{"operation": "removeItemsSeenInPreviousExecutions"}, dedupeRequest(engine.NewMemoryDedupeStore())); err == nil || !strings.Contains(err.Error(), "value to dedupe on is required") {
		t.Fatalf("no value: error = %v", err)
	}
	if err := run(seenKeys(map[string]any{"historySize": float64(0)}), dedupeRequest(engine.NewMemoryDedupeStore())); err == nil || !strings.Contains(err.Error(), "history size") {
		t.Fatalf("history size 0: error = %v", err)
	}
	if err := run(seenKeys(map[string]any{"dedupeValue": "{{ $json.missing }}"}), dedupeRequest(engine.NewMemoryDedupeStore())); err == nil || !strings.Contains(err.Error(), "no value to dedupe on") {
		t.Fatalf("empty value: error = %v", err)
	}
}
