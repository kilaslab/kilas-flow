package loadoptions

import "net/http"

// RegisterSupabaseForTest installs the Supabase loader over a client that
// reaches a stand-in.
func RegisterSupabaseForTest(resolver *Resolver, client *http.Client) error {
	return registerSupabase(resolver, client)
}
