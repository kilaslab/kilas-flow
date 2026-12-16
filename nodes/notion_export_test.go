package nodes

import (
	"context"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// NotionWaits records the waits a Notion executor asked for, in place of
// waiting them, so a test of a rate limit runs at once.
type NotionWaits struct {
	mu    sync.Mutex
	waits []time.Duration
}

// All is every wait asked for, in order.
func (recorded *NotionWaits) All() []time.Duration {
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	return append([]time.Duration(nil), recorded.waits...)
}

// NewNotionExecutorAt aims the Notion executor at a stand-in for Notion's API
// and records its rate-limit waits instead of sleeping them.
func NewNotionExecutorAt(policy safehttp.Policy, root string) (*NotionExecutor, *NotionWaits) {
	executor := newNotionExecutor(policy, root)
	recorded := &NotionWaits{}
	executor.sleep = func(ctx context.Context, wait time.Duration) error {
		recorded.mu.Lock()
		defer recorded.mu.Unlock()
		recorded.waits = append(recorded.waits, wait)
		return ctx.Err()
	}
	return executor, recorded
}

// SetBounds lowers the bounds on results one listing reads and on how deep
// nested blocks are followed, so a test of them needs only a few pages.
func (executor *NotionExecutor) SetBounds(maxResults, maxDepth int) {
	executor.maxResults, executor.maxDepth = maxResults, maxDepth
}

// ValidateNotionForTest runs the Notion node's own validation.
func ValidateNotionForTest(n workflow.Node) error { return validateNotion(n) }
