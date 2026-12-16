package nodes

import (
	"context"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// APITemplateIoWaits records the waits an APITemplate.io executor asked for,
// in place of waiting them, so a test of a rate limit runs at once.
type APITemplateIoWaits struct {
	mu    sync.Mutex
	waits []time.Duration
}

// All is every wait asked for, in order.
func (recorded *APITemplateIoWaits) All() []time.Duration {
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	return append([]time.Duration(nil), recorded.waits...)
}

// NewAPITemplateIoExecutorAt aims the APITemplate.io executor at a stand-in
// for its API and records its rate-limit waits instead of sleeping them.
func NewAPITemplateIoExecutorAt(policy safehttp.Policy, root string) (*APITemplateIoExecutor, *APITemplateIoWaits) {
	executor := newAPITemplateIoExecutor(policy, root)
	recorded := &APITemplateIoWaits{}
	executor.sleep = func(ctx context.Context, wait time.Duration) error {
		recorded.mu.Lock()
		defer recorded.mu.Unlock()
		recorded.waits = append(recorded.waits, wait)
		return ctx.Err()
	}
	return executor, recorded
}
