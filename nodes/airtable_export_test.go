package nodes

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// AirtableWaits records the waits an Airtable executor asked for, in place of
// waiting them, so a test of a rate limit runs at once.
type AirtableWaits struct {
	mu    sync.Mutex
	waits []time.Duration
}

// All is every wait asked for, in order.
func (recorded *AirtableWaits) All() []time.Duration {
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	return append([]time.Duration(nil), recorded.waits...)
}

// NewAirtableExecutorAt aims the Airtable executor at a stand-in and replaces
// its clock, so pacing and rate-limit waits are recorded rather than slept.
func NewAirtableExecutorAt(policy safehttp.Policy, root string) (*AirtableExecutor, *AirtableWaits) {
	executor := NewAirtableExecutor(policy)
	executor.api.root = strings.TrimRight(root, "/")
	// Each test's executor paces on its own, so parallel tests on the fake's
	// one base do not wait for each other.
	executor.pacer = newAirtablePacer(airtablePacerBases)
	recorded := &AirtableWaits{}
	var clock time.Time
	executor.now = func() time.Time {
		recorded.mu.Lock()
		defer recorded.mu.Unlock()
		return clock
	}
	executor.sleep = func(ctx context.Context, wait time.Duration) error {
		recorded.mu.Lock()
		defer recorded.mu.Unlock()
		recorded.waits = append(recorded.waits, wait)
		clock = clock.Add(wait)
		return ctx.Err()
	}
	return executor, recorded
}

// SetMaxRecords lowers the bound on the records one run reads, so a test of it
// needs only a few pages.
func (executor *AirtableExecutor) SetMaxRecords(limit int) { executor.maxRecords = limit }
