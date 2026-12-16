package engine

import (
	"context"
	"fmt"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// CustomDataStore keeps what a workflow says about its own run: the key/value
// pairs an Execution Data node saves on the execution, which the execution
// history returns and filters by (n8n's "custom execution data").
//
// A node writes straight through it while the run is going rather than
// handing the pairs to the service at the end, so the data survives a run
// that suspends on a Wait and resumes in another process, and a run that
// fails after saving it: "which order was this failed run for?" is the
// question the data most often answers.
type CustomDataStore interface {
	// MergeCustomData saves values beside what the execution already carries
	// (a key it has takes the new value) and answers the whole of it. It
	// refuses an invalid key, and a write that would leave the execution with
	// more than execution.MaxCustomDataEntries keys
	// (execution.ErrCustomDataLimit), saving nothing of it.
	MergeCustomData(ctx context.Context, tenant repository.TenantScope, executionID string, values map[string]string) (map[string]string, error)
}

var _ CustomDataStore = (*repository.GORMExecutionStore)(nil)

// MemoryCustomDataStore is a CustomDataStore that lives as long as the
// process: for tests and for an embedder that keeps no database. It holds the
// store's limits, but not its redaction, which is the database boundary's.
type MemoryCustomDataStore struct {
	mu   sync.Mutex
	data map[string]map[string]string
}

// NewMemoryCustomDataStore builds an empty in-memory store.
func NewMemoryCustomDataStore() *MemoryCustomDataStore {
	return &MemoryCustomDataStore{data: map[string]map[string]string{}}
}

// MergeCustomData implements CustomDataStore.
func (store *MemoryCustomDataStore) MergeCustomData(_ context.Context, tenant repository.TenantScope, executionID string, values map[string]string) (map[string]string, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	key := fmt.Sprintf("%q/%q", tenant.ID, executionID)
	merged := map[string]string{}
	for name, value := range store.data[key] {
		merged[name] = value
	}
	for name, value := range values {
		if problem := execution.CustomDataKeyProblem(name); problem != "" {
			return nil, fmt.Errorf("%s", problem)
		}
		merged[name] = execution.TruncateCustomDataValue(value)
	}
	if len(merged) > execution.MaxCustomDataEntries {
		return nil, fmt.Errorf("%w: %d keys, at most %d", execution.ErrCustomDataLimit, len(merged), execution.MaxCustomDataEntries)
	}
	store.data[key] = merged
	answer := make(map[string]string, len(merged))
	for name, value := range merged {
		answer[name] = value
	}
	return answer, nil
}

// CustomData reads what an execution carries, for a test's assertion.
func (store *MemoryCustomDataStore) CustomData(tenantID, executionID string) map[string]string {
	store.mu.Lock()
	defer store.mu.Unlock()
	answer := map[string]string{}
	for name, value := range store.data[fmt.Sprintf("%q/%q", tenantID, executionID)] {
		answer[name] = value
	}
	return answer
}
