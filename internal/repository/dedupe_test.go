package repository_test

import (
	"context"
	"fmt"
	"math/rand/v2"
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
	claimed, err := store.ClaimDedupeKeys(context.Background(), tenant, workflowID, scope, digests, size, repository.DedupeClaimant{})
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

// What a claim of several forgets is the first of them, however they compare.
func TestDedupeKeysOfOneClaimAreForgottenInItsOrder(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-dedupe-order"}
		_, workflowID := saveDedupeWorkflow(t, ctx, db, tenant)
		store := repository.NewDedupeStore(db.DB)
		claimDedupe(t, store, tenant, workflowID, "workflow", 3, "d", "c", "a", "b")
		if got := claimDedupe(t, store, tenant, workflowID, "workflow", 100, "a", "b", "c", "d"); fmt.Sprint(got) != "[false false false true]" {
			t.Fatalf("after d, c, a and b in a history of three, new = %v, want only d", got)
		}
	})
}

// Runs that claim the same values at once in another order do not wait for each other:
// PostgreSQL ended one of two that did, and the run with it.
func TestDedupeKeysRacingInAnyOrderDoNotFail(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-dedupe-any-order"}
		_, workflowID := saveDedupeWorkflow(t, ctx, db, tenant)
		store := repository.NewDedupeStore(db.DB)
		var wg sync.WaitGroup
		for worker := range 8 {
			wg.Go(func() {
				draw := rand.New(rand.NewPCG(uint64(worker), 1))
				for round := range 30 {
					var digests []string
					for _, at := range draw.Perm(60)[:1+draw.IntN(40)] {
						digests = append(digests, fmt.Sprintf("v%02d", at))
					}
					// Some take over what the others hold, and the history is always full.
					by := repository.DedupeClaimant{Run: fmt.Sprint("r", draw.IntN(3)), Attempt: fmt.Sprint(worker, "-", round), Undone: []string{"r0"}}
					if _, err := store.ClaimDedupeKeys(ctx, tenant, workflowID, "workflow", digests, 30, by); err != nil {
						t.Errorf("ClaimDedupeKeys() error = %v", err)
						return
					}
				}
			})
		}
		wg.Wait()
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
				results[run], errs[run] = store.ClaimDedupeKeys(ctx, tenant, workflowID, "workflow", digests, 1000, repository.DedupeClaimant{})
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

// What a run claimed is new to it again once it starts again or is retried, and to
// nobody else. Two retries at once share it out, and the one that has it keeps it.
func TestDedupeKeysGoBackToTheRunThatClaimedThem(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-dedupe-again"}
		_, workflowID := saveDedupeWorkflow(t, ctx, db, tenant)
		store := repository.NewDedupeStore(db.DB)
		claim := func(by repository.DedupeClaimant, digests ...string) string {
			t.Helper()
			claimed, err := store.ClaimDedupeKeys(ctx, tenant, workflowID, "workflow", digests, 1000, by)
			if err != nil {
				t.Fatalf("ClaimDedupeKeys() error = %v", err)
			}
			return fmt.Sprint(claimed)
		}
		claimDedupe(t, store, tenant, workflowID, "workflow", 1000, "old")
		first := repository.DedupeClaimant{Run: "r1", Own: "r1", Attempt: "1"}
		for _, step := range []struct {
			what string
			by   repository.DedupeClaimant
			want string
		}{
			{"the first attempt", first, "[false true true]"},
			{"the same attempt", first, "[false false false]"},
			{"another run", repository.DedupeClaimant{Run: "r2", Own: "r2", Attempt: "1"}, "[false false false]"},
			{"the run after a wait", repository.DedupeClaimant{Run: "r1", Own: "r1", Attempt: "2", Kept: []string{"1"}}, "[false false false]"},
			{"the run from its start", repository.DedupeClaimant{Run: "r1", Own: "r1", Attempt: "3"}, "[false true true]"},
			{"a sub-workflow of a retry", repository.DedupeClaimant{Run: "r3", Own: "s3", Attempt: "1", Undone: []string{"r1"}}, "[false true true]"},
			{"the run again", repository.DedupeClaimant{Run: "r1", Own: "r1", Attempt: "4"}, "[false false false]"},
			{"a retry of the sub-workflow alone", repository.DedupeClaimant{Run: "r5", Own: "r5", Attempt: "1", Undone: []string{"s3"}}, "[false true true]"},
			{"nobody in particular", repository.DedupeClaimant{}, "[false false false]"},
		} {
			if got := claim(step.by, "old", "a", "b"); got != step.want {
				t.Errorf("%s: new = %s, want %s", step.what, got, step.want)
			}
		}

		digests := make([]string, 40)
		for index := range digests {
			digests[index] = fmt.Sprintf("d%d", index)
		}
		claim(repository.DedupeClaimant{Run: "failed", Own: "failed", Attempt: "1"}, digests...)
		var group sync.WaitGroup
		results := make([][]bool, 4)
		for retry := range results {
			group.Go(func() {
				id := fmt.Sprintf("retry%d", retry)
				claimed, err := store.ClaimDedupeKeys(ctx, tenant, workflowID, "workflow", digests, 1000,
					repository.DedupeClaimant{Run: id, Own: id, Attempt: "1", Undone: []string{"failed"}})
				if err != nil {
					t.Errorf("ClaimDedupeKeys() error = %v", err)
					claimed = make([]bool, len(digests))
				}
				results[retry] = claimed
			})
		}
		group.Wait()
		for index, digest := range digests {
			wins := 0
			for _, claimed := range results {
				if claimed[index] {
					wins++
				}
			}
			if wins != 1 {
				t.Errorf("%s was new to %d retries at once, want 1", digest, wins)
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
			return value.Value + value.Moves
		}
		swap := func(previous string, had bool, next string) bool {
			t.Helper()
			swapped, err := store.SwapDedupeMark(ctx, tenant, workflowID, "node:n1", "incremental",
				repository.DedupeMark{Value: previous, Moves: "moves to " + previous}, had, repository.DedupeMark{Value: next, Moves: "moves to " + next})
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
		if swapped, err := store.SwapDedupeMark(ctx, tenant, workflowID, "node:n1", "incremental",
			repository.DedupeMark{Value: "7"}, true, repository.DedupeMark{Value: "7"}); swapped || err != nil {
			t.Fatalf("a writer that read other moves changed them: %v, %v", swapped, err)
		}
		if got := load("node:n1"); got != "7moves to 7" {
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
		if _, err := store.ClaimDedupeKeys(context.Background(), tenant, "", "workflow", []string{"a"}, 10, repository.DedupeClaimant{}); err == nil {
			t.Fatal("a claim with no workflow was accepted")
		}
		if _, err := store.ClaimDedupeKeys(context.Background(), tenant, "wf", "", []string{"a"}, 10, repository.DedupeClaimant{}); err == nil {
			t.Fatal("a claim with no scope was accepted")
		}
	})
}
