package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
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
// exactly one execution, however many run at once, and a mark only changes
// from what its writer read. Each claim names who made it, so that a run that
// starts again, or a retry of one that failed, gets back what the attempt
// before it let through and lost (repository.DedupeClaimant).
type DedupeStore interface {
	// ClaimDedupeKeys records digests, which are distinct, and answers for
	// each whether it was new: false means an earlier claim already holds
	// it, and one that by may not take over. Then it keeps only the newest
	// historySize keys of the scope. It is all or nothing: a failure claims
	// none of them.
	ClaimDedupeKeys(ctx context.Context, tenant repository.TenantScope, workflowID, scope string, digests []string, historySize int, by repository.DedupeClaimant) ([]bool, error)
	// LoadDedupeMark reads a scope's mark of one kind, and whether it has one.
	LoadDedupeMark(ctx context.Context, tenant repository.TenantScope, workflowID, scope, kind string) (repository.DedupeMark, bool, error)
	// SwapDedupeMark sets the mark to next only if it still holds previous
	// (or, when hadPrevious is false, still holds nothing), and answers
	// whether it did.
	SwapDedupeMark(ctx context.Context, tenant repository.TenantScope, workflowID, scope, kind string, previous repository.DedupeMark, hadPrevious bool, next repository.DedupeMark) (bool, error)
	// ClearDedupe forgets a scope's keys and marks.
	ClearDedupe(ctx context.Context, tenant repository.TenantScope, workflowID, scope string) error
}

// runClaims is who a run is to its deduplication history, shared by the sub-workflows
// it calls: they start again with it.
type runClaims struct {
	run, attempt string
	// retried reads the executions that the run retries.
	retried func(ctx context.Context) ([]string, error)

	mu     sync.Mutex
	kept   []string
	undone []string
	used   bool
}

// claimsOf is who a run is that begins now, or goes on.
func (service *Service) claimsOf(record execution.Record) *runClaims {
	claims := &runClaims{run: record.ID, attempt: rand.Text()[:12]}
	if record.RetryOf != "" {
		claims.retried = func(ctx context.Context) ([]string, error) { return service.undoneRuns(ctx, record) }
	}
	return claims
}

// undoneRuns are the execution that record retries, those which that one retried in
// turn, and the other retries of any of them: a run that failed is often retried itself
// once more, not its failed retry, and that one has the items by then. One that
// succeeded has done what its items were let through for.
func (service *Service) undoneRuns(ctx context.Context, record execution.Record) (undone []string, err error) {
	for id := record.RetryOf; id != ""; {
		previous, err := service.GetHead(ctx, repository.TenantScope{ID: record.TenantID}, id)
		if errors.Is(err, repository.ErrNotFound) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read the run that this one retries: %w", err)
		}
		if previous.Status == execution.StatusSucceeded {
			break
		}
		undone, id = append(undone, id), previous.RetryOf
	}
	store, ok := service.executions.(interface {
		UndoneRetries(ctx context.Context, tenant repository.TenantScope, workflowID string, executionIDs []string) ([]string, error)
	})
	for of := undone; ok && len(of) > 0; {
		retries, err := store.UndoneRetries(ctx, repository.TenantScope{ID: record.TenantID}, record.WorkflowID, of)
		if err != nil {
			return nil, err
		}
		of = slices.DeleteFunc(retries, func(id string) bool { return slices.Contains(undone, id) })
		undone = append(undone, of...)
	}
	return undone, nil
}

// carried is what the checkpoint of a wait has of the claims: those made so far stand.
func (claims *runClaims) carried() []string {
	if claims == nil {
		return nil
	}
	claims.mu.Lock()
	defer claims.mu.Unlock()
	if !claims.used {
		return claims.kept
	}
	return append(slices.Clone(claims.kept), claims.attempt)
}

// carry gives a run that goes on after a wait the claims made before it.
func (claims *runClaims) carry(kept []string) {
	if claims != nil {
		claims.kept = kept
	}
}

// DedupeClaimant is who lets values through in this run.
func (request *Request) DedupeClaimant(ctx context.Context) (repository.DedupeClaimant, error) {
	claims := request.Execution.claims
	if claims == nil {
		return repository.DedupeClaimant{}, nil
	}
	claims.mu.Lock()
	defer claims.mu.Unlock()
	if claims.retried != nil {
		undone, err := claims.retried(ctx)
		if err != nil {
			return repository.DedupeClaimant{}, err
		}
		claims.undone, claims.retried = undone, nil
	}
	claims.used = true
	return repository.DedupeClaimant{Run: claims.run, Own: request.Execution.ID, Attempt: claims.attempt, Kept: claims.kept, Undone: claims.undone}, nil
}

// MemoryDedupeStore is a DedupeStore that lives as long as the process: for
// tests and for an embedder that keeps no database.
type MemoryDedupeStore struct {
	mu    sync.Mutex
	keys  map[string][]memoryKey
	marks map[string]repository.DedupeMark
}

type memoryKey struct{ digest, by string }

// NewMemoryDedupeStore builds an empty in-memory store.
func NewMemoryDedupeStore() *MemoryDedupeStore {
	return &MemoryDedupeStore{keys: map[string][]memoryKey{}, marks: map[string]repository.DedupeMark{}}
}

func memoryScope(tenant repository.TenantScope, workflowID, scope string) string {
	return fmt.Sprintf("%q/%q/%q", tenant.ID, workflowID, scope)
}

// ClaimDedupeKeys implements DedupeStore.
func (store *MemoryDedupeStore) ClaimDedupeKeys(_ context.Context, tenant repository.TenantScope, workflowID, scope string, digests []string, historySize int, by repository.DedupeClaimant) ([]bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := memoryScope(tenant, workflowID, scope)
	claimed := make([]bool, len(digests))
	history := store.keys[key]
	held := make(map[string]int, len(history))
	for position, one := range history {
		held[one.digest] = position
	}
	for index, digest := range digests {
		if position, seen := held[digest]; !seen {
			held[digest] = len(history)
			history = append(history, memoryKey{digest, by.String()})
		} else if by.MayTake(history[position].by) {
			history[position].by = by.String()
		} else {
			continue
		}
		claimed[index] = true
	}
	if historySize > 0 && len(history) > historySize {
		history = slices.Clone(history[len(history)-historySize:])
	}
	store.keys[key] = history
	return claimed, nil
}

// LoadDedupeMark implements DedupeStore.
func (store *MemoryDedupeStore) LoadDedupeMark(_ context.Context, tenant repository.TenantScope, workflowID, scope, kind string) (repository.DedupeMark, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	value, ok := store.marks[memoryScope(tenant, workflowID, scope)+"/"+kind]
	return value, ok, nil
}

// SwapDedupeMark implements DedupeStore.
func (store *MemoryDedupeStore) SwapDedupeMark(_ context.Context, tenant repository.TenantScope, workflowID, scope, kind string, previous repository.DedupeMark, hadPrevious bool, next repository.DedupeMark) (bool, error) {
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
