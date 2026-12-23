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
		executor.keys.now = now
	}
	return executor
}

// SupabaseKeysKeptForTest counts the project keys an executor holds.
func SupabaseKeysKeptForTest(executor *SupabaseExecutor) int {
	executor.keys.mu.Lock()
	defer executor.keys.mu.Unlock()
	return len(executor.keys.entries)
}

// SupabaseKeyLimitForTest is the most of them it may hold.
const SupabaseKeyLimitForTest = supabaseKeyLimit
