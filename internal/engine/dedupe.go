package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// DedupeStore keeps what a Remove Duplicates node has seen in earlier
// executions of its workflow, which is n8n's "remove items seen in previous
// executions". It holds two kinds of history, each under a scope: "workflow"
// for history every such node of the workflow shares, "node:<id>" for one
// node's own.
//
//   - Keys: the digests of values already let through, newest last, of which
//     a scope keeps at most a history size.
//   - Marks: one value per scope and kind ("incremental" or "date"), the
//     highest one let through so far.
//
// Every write is a claim another replica cannot also win: a key is new to
// exactly one execution, however many run at once, and a mark only moves
// from the value its writer read.
type DedupeStore interface {
	// ClaimDedupeKeys records digests, which are distinct, and answers for
	// each whether it was new: false means an earlier claim already holds
	// it. Then it keeps only the newest historySize keys of the scope. It is
	// all or nothing: a failure claims none of them.
	ClaimDedupeKeys(ctx context.Context, tenant repository.TenantScope, workflowID, scope string, digests []string, historySize int) ([]bool, error)
	// LoadDedupeMark reads a scope's mark of one kind, and whether it has one.
	LoadDedupeMark(ctx context.Context, tenant repository.TenantScope, workflowID, scope, kind string) (string, bool, error)
	// SwapDedupeMark sets the mark to next only if it still holds previous
	// (or, when hadPrevious is false, still holds nothing), and answers
	// whether it did.
	SwapDedupeMark(ctx context.Context, tenant repository.TenantScope, workflowID, scope, kind, previous string, hadPrevious bool, next string) (bool, error)
	// ClearDedupe forgets a scope's keys and marks.
	ClearDedupe(ctx context.Context, tenant repository.TenantScope, workflowID, scope string) error
}

// retriedOutput reads Request.RetriedOutput from the trace of the run that record
// retries, or of the one that run retried where it did not get to the node. A run that
// succeeded has done what its items were let through for.
func (service *Service) retriedOutput(record execution.Record) func(ctx context.Context, nodeID string, run int) ([]workflow.Item, error) {
	of := func(ctx context.Context, executionID, nodeID string, run int) (items []workflow.Item, before string, err error) {
		previous, done, err := service.GetDecoded(ctx, repository.TenantScope{ID: record.TenantID}, executionID)
		if errors.Is(err, repository.ErrNotFound) {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", fmt.Errorf("read the run that this one retries: %w", err)
		}
		defer done()
		if previous.WorkflowID != record.WorkflowID || previous.Status == execution.StatusSucceeded {
			return nil, "", nil
		}
		ran := 0
		for _, row := range previous.NodeRuns {
			if row.NodeID != nodeID || row.Status == execution.StatusSkipped || len(row.Output) == 0 {
				continue
			}
			if ran++; ran <= run {
				continue
			}
			var output workflow.NodeOutput
			if err := decodeItems(row.Output, &output); err != nil {
				return nil, "", fmt.Errorf("read the run that this one retries: %w", err)
			}
			if len(output) > 0 {
				items = output[0]
			}
			return items, "", nil
		}
		if ran == 0 {
			before = previous.RetryOf
		}
		return nil, before, nil
	}
	return func(ctx context.Context, nodeID string, run int) (items []workflow.Item, err error) {
		for id := record.RetryOf; id != "" && items == nil && err == nil; {
			items, id, err = of(ctx, id, nodeID, run)
		}
		return items, err
	}
}

// MemoryDedupeStore is a DedupeStore that lives as long as the process: for
// tests and for an embedder that keeps no database.
type MemoryDedupeStore struct {
	mu    sync.Mutex
	keys  map[string][]string
	marks map[string]string
}

// NewMemoryDedupeStore builds an empty in-memory store.
func NewMemoryDedupeStore() *MemoryDedupeStore {
	return &MemoryDedupeStore{keys: map[string][]string{}, marks: map[string]string{}}
}

func memoryScope(tenant repository.TenantScope, workflowID, scope string) string {
	return fmt.Sprintf("%q/%q/%q", tenant.ID, workflowID, scope)
}

// ClaimDedupeKeys implements DedupeStore.
func (store *MemoryDedupeStore) ClaimDedupeKeys(_ context.Context, tenant repository.TenantScope, workflowID, scope string, digests []string, historySize int) ([]bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := memoryScope(tenant, workflowID, scope)
	held := map[string]bool{}
	for _, digest := range store.keys[key] {
		held[digest] = true
	}
	claimed := make([]bool, len(digests))
	history := store.keys[key]
	for index, digest := range digests {
		if held[digest] {
			continue
		}
		held[digest] = true
		claimed[index] = true
		history = append(history, digest)
	}
	if historySize > 0 && len(history) > historySize {
		history = append([]string(nil), history[len(history)-historySize:]...)
	}
	store.keys[key] = history
	return claimed, nil
}

// LoadDedupeMark implements DedupeStore.
func (store *MemoryDedupeStore) LoadDedupeMark(_ context.Context, tenant repository.TenantScope, workflowID, scope, kind string) (string, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	value, ok := store.marks[memoryScope(tenant, workflowID, scope)+"/"+kind]
	return value, ok, nil
}

// SwapDedupeMark implements DedupeStore.
func (store *MemoryDedupeStore) SwapDedupeMark(_ context.Context, tenant repository.TenantScope, workflowID, scope, kind, previous string, hadPrevious bool, next string) (bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := memoryScope(tenant, workflowID, scope) + "/" + kind
	current, ok := store.marks[key]
	if ok != hadPrevious || current != previous {
		return false, nil
	}
	store.marks[key] = next
	return true, nil
}

// ClearDedupe implements DedupeStore.
func (store *MemoryDedupeStore) ClearDedupe(_ context.Context, tenant repository.TenantScope, workflowID, scope string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := memoryScope(tenant, workflowID, scope)
	delete(store.keys, key)
	for _, kind := range []string{"incremental", "date"} {
		delete(store.marks, key+"/"+kind)
	}
	return nil
}
