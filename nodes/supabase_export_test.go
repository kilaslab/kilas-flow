package nodes

import (
	"net/http"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// NewSupabaseExecutorForTest builds the node over a client that reaches a
// stand-in for Supabase's hosts, and a clock its kept keys are aged by.
func NewSupabaseExecutorForTest(policy safehttp.Policy, client *http.Client, now func() time.Time) *SupabaseExecutor {
	executor := newSupabaseExecutor(policy, client)
	if now != nil {
		executor.keys.keys.now, executor.keys.projects.now = now, now
	}
	return executor
}

// SupabaseKeysKeptForTest counts the project keys an executor holds, and all it
// holds of the projects: keys and refusals.
func SupabaseKeysKeptForTest(executor *SupabaseExecutor) (held, all int) {
	memo := executor.keys.keys
	memo.mu.Lock()
	defer memo.mu.Unlock()
	for _, kept := range memo.kept {
		if kept.err == nil {
			held++
		}
	}
	return held, len(memo.kept)
}

// SupabaseMemoLimitForTest is the most of them it may hold.
const SupabaseMemoLimitForTest = supabaseMemoLimit
