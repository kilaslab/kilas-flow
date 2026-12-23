package credentials

import (
	"context"
	"net/http"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// RunSupabaseTestForTest is the Test button of a Supabase account over a client
// that reaches a stand-in.
func RunSupabaseTestForTest(ctx context.Context, record Record, fields map[string]string, policy safehttp.Policy, client *http.Client) (string, error) {
	return runSupabaseTest(ctx, NewSupabaseManagement(policy, client), record, fields)
}

// SupabaseRetryAfterForTest is how long a 429 with this Retry-After stands.
var SupabaseRetryAfterForTest = supabaseRetryAfter
