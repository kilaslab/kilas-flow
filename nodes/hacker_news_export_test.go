package nodes

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// NewHackerNewsExecutorAt aims the Hacker News node at a stand-in for the
// search API, leaving everything else as composition builds it.
func NewHackerNewsExecutorAt(policy safehttp.Policy, root string) *HackerNewsExecutor {
	executor := NewHackerNewsExecutor(policy)
	executor.root = strings.TrimRight(root, "/")
	return executor
}
