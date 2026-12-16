package nodes

import (
	"context"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// RedditWaits records the waits a Reddit executor asked for, in place of
// waiting them, so a test of a rate limit runs at once.
type RedditWaits struct {
	mu    sync.Mutex
	waits []time.Duration
}

// All is every wait asked for, in order.
func (recorded *RedditWaits) All() []time.Duration {
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	return append([]time.Duration(nil), recorded.waits...)
}

// NewRedditExecutorAt aims the Reddit executor at a stand-in for Reddit's API
// and records its rate-limit waits instead of sleeping them.
func NewRedditExecutorAt(policy safehttp.Policy, root string) (*RedditExecutor, *RedditWaits) {
	executor := newRedditExecutor(policy, root)
	recorded := &RedditWaits{}
	executor.sleep = func(ctx context.Context, wait time.Duration) error {
		recorded.mu.Lock()
		defer recorded.mu.Unlock()
		recorded.waits = append(recorded.waits, wait)
		return ctx.Err()
	}
	return executor, recorded
}

// SetMaxPages lowers the bound on pages one listing reads.
func (executor *RedditExecutor) SetMaxPages(pages int) { executor.maxPages = pages }
