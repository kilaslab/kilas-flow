package nodes

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Runs that are broken off anywhere, start again, wait, fail and are retried let
// through exactly what they would if nothing had ever been broken off. The tests in
// remove_duplicates_history_test.go cannot say which attempt a request belongs to.
func TestRemoveDuplicatesForgetsWhatABrokenOffAttemptDid(t *testing.T) {
	t.Parallel()
	tenant := repository.TenantScope{ID: "tenant-a"}
	for seed := range uint64(3000) {
		random := rand.New(rand.NewPCG(seed, 1))
		store := engine.NewMemoryDedupeStore()
		keys := seed%2 == 0
		ir := workflow.IRNode{Parameters: map[string]any{"value": "{{ $json.id }}", "dedupeValue": "{{ $json.id }}"}}
		// What a history holds that forgets with every attempt: the values, or the mark.
		type history struct {
			seen map[int]bool
			mark int
		}
		clean := history{seen: map[int]bool{}, mark: -1}
		saved := func() history { return history{maps.Clone(clean.seen), clean.mark} }
		var steps []string
		batch := func(by repository.DedupeClaimant, ids []int) {
			input, want := workflow.NodeInput{}, []bool{}
			before := saved()
			for _, id := range ids {
				input["main"] = append(input["main"], workflow.Item{JSON: map[string]any{"id": id}})
				if keys {
					want = append(want, !clean.seen[id])
				} else {
					want = append(want, id > before.mark)
				}
				clean.seen[id], clean.mark = true, max(clean.mark, id)
			}
			var got []bool
			var err error
			if keys {
				got, _, err = dedupeNewKeys(t.Context(), ir, input, engine.Request{}, store, tenant, "wf", "s", by)
			} else {
				got, _, err = dedupeAboveMark(t.Context(), ir, input, engine.Request{}, store, tenant, "wf", "s", by, "incremental", "value", parseDedupeNumber)
			}
			steps = append(steps, fmt.Sprintf("%s %v %v: %v", by, by.Undone, input["main"], got))
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("seed %d: new = %v, %v, want %v, after\n%v", seed, got, err, want, steps)
			}
		}
		attempts := 0
		for run := 0; run < 6; run++ {
			by := repository.DedupeClaimant{Run: fmt.Sprintf("r%d", run)}
			begun := saved()
			parts := make([][][]int, 1+random.IntN(3)) // the batches of a run, between its waits
			for part := range parts {
				parts[part] = make([][]int, random.IntN(4))
				for at := range parts[part] {
					for range 1 + random.IntN(4) {
						parts[part][at] = append(parts[part][at], run*5+random.IntN(20))
					}
				}
			}
			for failures := random.IntN(3); ; failures-- {
				reached := len(parts)
				if failures > 0 {
					reached = random.IntN(len(parts) + 1)
				}
				for _, batches := range parts[:reached] {
					part, kept := saved(), by.Kept
					for broken := random.IntN(3); ; broken-- {
						attempts++
						by.Attempt = fmt.Sprintf("a%d", attempts)
						if broken <= 0 {
							for _, ids := range batches {
								batch(by, ids)
							}
							break
						}
						for _, ids := range batches[:random.IntN(len(batches)+1)] {
							batch(by, ids)
						}
						clean = history{maps.Clone(part.seen), part.mark}
					}
					by.Kept = append(slices.Clone(kept), by.Attempt)
				}
				if failures <= 0 {
					break
				}
				clean = history{maps.Clone(begun.seen), begun.mark}
				by = repository.DedupeClaimant{Run: fmt.Sprintf("%s-again", by.Run), Undone: append(by.Undone, by.Run)}
			}
		}
	}
}

// What other runs let through meanwhile stays theirs, and the steps that a mark
// remembers do not grow without end.
func TestRemoveDuplicatesGivesBackOnlyItsOwnStepsOfAMark(t *testing.T) {
	t.Parallel()
	store := engine.NewMemoryDedupeStore()
	tenant := repository.TenantScope{ID: "tenant-a"}
	ir := workflow.IRNode{Parameters: map[string]any{"value": "{{ $json.id }}"}}
	run := func(run, attempt string, ids ...int) string {
		t.Helper()
		input := workflow.NodeInput{}
		for _, id := range ids {
			input["main"] = append(input["main"], workflow.Item{JSON: map[string]any{"id": id}})
		}
		isNew, _, err := dedupeAboveMark(context.Background(), ir, input, engine.Request{}, store, tenant, "wf", "s",
			repository.DedupeClaimant{Run: run, Attempt: attempt}, "incremental", "value", parseDedupeNumber)
		if err != nil {
			t.Fatal(err)
		}
		kept := []int{}
		for index, id := range ids {
			if isNew[index] {
				kept = append(kept, id)
			}
		}
		return fmt.Sprint(kept)
	}
	run("r1", "1", 1, 5)
	run("r2", "1", 6, 9)
	run("r1", "1", 12)
	if got := run("r1", "2", 2, 5, 7, 9); got != "[2 5]" {
		t.Errorf("the run that starts again has %s", got)
	}
	if got := run("r1", "2", 2, 9, 11, 14); got != "[11 14]" {
		t.Errorf("its second batch has %s", got)
	}
	for id := 20; id < 400; id++ {
		run(fmt.Sprint("r", id), "1", id)
	}
	mark, _, err := store.LoadDedupeMark(context.Background(), tenant, "wf", "s", "incremental")
	if moves, _ := readDedupeMoves(mark.Moves, repository.DedupeClaimant{}, parseDedupeNumber); err != nil || len(moves) != dedupeMovesKept {
		t.Errorf("the mark remembers %d steps, %v", len(moves), err)
	}
}
