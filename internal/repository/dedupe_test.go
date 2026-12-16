package repository_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func saveDedupeWorkflow(t *testing.T, ctx context.Context, db *database.DB, tenant repository.TenantScope) (*repository.GORMWorkflowStore, string) {
	t.Helper()
	workflows := repository.NewWorkflowStore(db.DB)
	saved, err := workflows.SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Dedupes",
		Nodes: []workflow.Node{}, Connections: []workflow.Connection{}, Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	return workflows, saved.ID
}

func claimDedupe(t *testing.T, store *repository.GORMDedupeStore, tenant repository.TenantScope, workflowID, scope string, size int, digests ...string) []bool {
	t.Helper()
	claimed, err := store.ClaimDedupeKeys(context.Background(), tenant, workflowID, scope, digests, size)
	if err != nil {
		t.Fatalf("ClaimDedupeKeys(%v) error = %v", digests, err)
	}
	return claimed
}

// A value is new once per scope, the history keeps only its newest keys, and
// a forgotten key is new again.
func TestDedupeKeysAreNewOnceAndTheOldestAreForgotten(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-dedupe-a"}
		_, workflowID := saveDedupeWorkflow(t, ctx, db, tenant)
		store := repository.NewDedupeStore(db.DB)

		if got := claimDedupe(t, store, tenant, workflowID, "node:n1", 3, "a", "b"); fmt.Sprint(got) != "[true true]" {
			t.Fatalf("first claim = %v, want both new", got)
		}
		if got := claimDedupe(t, store, tenant, workflowID, "node:n1", 3, "b", "c"); fmt.Sprint(got) != "[false true]" {
			t.Fatalf("second claim = %v, want b held and c new", got)
		}
		// The history is a, b, c; d pushes a out.
		if got := claimDedupe(t, store, tenant, workflowID, "node:n1", 3, "d"); fmt.Sprint(got) != "[true]" {
			t.Fatalf("d = %v, want new", got)
		}
		if got := claimDedupe(t, store, tenant, workflowID, "node:n1", 3, "b", "c", "d"); fmt.Sprint(got) != "[false false false]" {
			t.Fatalf("the newest three = %v, want all held", got)
		}
		if got := claimDedupe(t, store, tenant, workflowID, "node:n1", 3, "a"); fmt.Sprint(got) != "[true]" {
			t.Fatalf("a after it was forgotten = %v, want new again", got)
		}
		// Another scope, workflow or tenant has a history of its own.
		if got := claimDedupe(t, store, tenant, workflowID, "workflow", 3, "a"); fmt.Sprint(got) != "[true]" {
			t.Fatalf("a in the workflow scope = %v, want new", got)
		}
		if got := claimDedupe(t, store, repository.TenantScope{ID: "drv-dedupe-b"}, workflowID, "node:n1", 3, "a"); fmt.Sprint(got) != "[true]" {
			t.Fatalf("a for another tenant = %v, want new", got)
		}
		if got := claimDedupe(t, store, tenant, "another-workflow", "node:n1", 3, "a"); fmt.Sprint(got) != "[true]" {
			t.Fatalf("a for another workflow = %v, want new", got)
		}
	})
}

// However many runs claim the same values at once, each value is new to
// exactly one of them.
func TestDedupeKeysRacingRunsClaimEachValueOnce(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-dedupe-race"}
		_, workflowID := saveDedupeWorkflow(t, ctx, db, tenant)
		store := repository.NewDedupeStore(db.DB)
		digests := make([]string, 40)
		for index := range digests {
			digests[index] = fmt.Sprintf("v%02d", index)
		}
		const runs = 6
		results := make([][]bool, runs)
		errs := make([]error, runs)
		var wg sync.WaitGroup
		for run := range runs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[run], errs[run] = store.ClaimDedupeKeys(ctx, tenant, workflowID, "workflow", digests, 1000)
			}()
		}
		wg.Wait()
		wins := make([]int, len(digests))
		for run := range runs {
			if errs[run] != nil {
				t.Fatalf("run %d error = %v", run, errs[run])
			}
			for index, won := range results[run] {
				if won {
					wins[index]++
				}
			}
		}
		for index, count := range wins {
			if count != 1 {
				t.Fatalf("%s was new to %d runs, want exactly 1", digests[index], count)
			}
		}
	})
}

// A mark moves only from the value its writer read, and clearing a scope or
// deleting its workflow forgets its keys and marks.
func TestDedupeMarksMoveOnlyFromWhatWasReadAndGoWithTheirWorkflow(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-dedupe-mark"}
		workflows, workflowID := saveDedupeWorkflow(t, ctx, db, tenant)
		store := repository.NewDedupeStore(db.DB)
		load := func(scope string) string {
			t.Helper()
			value, ok, err := store.LoadDedupeMark(ctx, tenant, workflowID, scope, "incremental")
			if err != nil {
				t.Fatalf("LoadDedupeMark() error = %v", err)
			}
			if !ok {
				return "<none>"
			}
			return value
		}
		swap := func(previous string, had bool, next string) bool {
			t.Helper()
			swapped, err := store.SwapDedupeMark(ctx, tenant, workflowID, "node:n1", "incremental", previous, had, next)
			if err != nil {
				t.Fatalf("SwapDedupeMark() error = %v", err)
			}
			return swapped
		}
		if got := load("node:n1"); got != "<none>" {
			t.Fatalf("mark before any run = %s", got)
		}
		if !swap("", false, "5") {
			t.Fatal("the first mark was refused")
		}
		if swap("", false, "6") {
			t.Fatal("a second writer that read no mark replaced the first one's")
		}
		if swap("4", true, "9") {
			t.Fatal("a writer that read a stale mark moved it")
		}
		if !swap("5", true, "7") {
			t.Fatal("a writer that read the current mark was refused")
		}
		if got := load("node:n1"); got != "7" {
			t.Fatalf("mark = %s, want 7", got)
		}
		claimDedupe(t, store, tenant, workflowID, "node:n1", 10, "a")
		claimDedupe(t, store, tenant, workflowID, "node:n2", 10, "a")

		if err := store.ClearDedupe(ctx, tenant, workflowID, "node:n1"); err != nil {
			t.Fatalf("ClearDedupe() error = %v", err)
		}
		if got := load("node:n1"); got != "<none>" {
			t.Fatalf("mark after clearing = %s", got)
		}
		if got := claimDedupe(t, store, tenant, workflowID, "node:n1", 10, "a"); fmt.Sprint(got) != "[true]" {
			t.Fatalf("a after clearing = %v, want new", got)
		}
		if got := claimDedupe(t, store, tenant, workflowID, "node:n2", 10, "a"); fmt.Sprint(got) != "[false]" {
			t.Fatalf("clearing one scope cleared another: a in node:n2 = %v", got)
		}

		if err := workflows.Delete(ctx, tenant, workflowID); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		if got := claimDedupe(t, store, tenant, workflowID, "node:n2", 10, "a"); fmt.Sprint(got) != "[true]" {
			t.Fatalf("a after the workflow was deleted = %v, want new", got)
		}
	})
}

// A claim with nothing to say about the scope is refused, not written.
func TestDedupeRefusesAMissingWorkflowOrScope(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		store := repository.NewDedupeStore(db.DB)
		tenant := repository.TenantScope{ID: "drv-dedupe-refuse"}
		if _, err := store.ClaimDedupeKeys(context.Background(), tenant, "", "workflow", []string{"a"}, 10); err == nil {
			t.Fatal("a claim with no workflow was accepted")
		}
		if _, err := store.ClaimDedupeKeys(context.Background(), tenant, "wf", "", []string{"a"}, 10); err == nil {
			t.Fatal("a claim with no scope was accepted")
		}
	})
}
