package repository_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The gates in front of the API and the webhooks answer ErrUnavailable with
// "try again" and every other error with a refusal, so each lookup they rest
// on has to say which one it is.
func TestTheLookupsBehindTheGatesTellAMissingRecordFromAMissingDatabase(t *testing.T) {
	db := openClaimDB(t, "unavailable.db")
	ctx := context.Background()
	users, workflows := repository.NewAuthStore(db.DB), repository.NewWorkflowStore(db.DB)
	key, err := auth.MintKey()
	if err != nil {
		t.Fatalf("MintKey() error = %v", err)
	}
	lookups := map[string]struct {
		missing error
		run     func(route string) error
	}{
		"an API key":       {auth.ErrUnauthenticated, func(string) error { _, err := users.AuthenticateAPIKey(ctx, key.Token); return err }},
		"a session's user": {repository.ErrNotFound, func(string) error { _, err := users.FindUserForLogin(ctx, "ada@example.test"); return err }},
		"a webhook":        {repository.ErrNotFound, func(route string) error { _, err := workflows.Resolve(ctx, "POST", route); return err }},
		"a webhook's page": {repository.ErrNotFound, func(route string) error { _, err := workflows.ResolveRoute(ctx, route); return err }},
		"an API's handle":  {repository.ErrNotFound, func(handle string) error { _, err := workflows.TenantForEndpointHandle(ctx, handle); return err }},
	}
	const route = "0123456789abcdef"
	for name, lookup := range lookups {
		if err := lookup.run(route); !errors.Is(err, lookup.missing) || errors.Is(err, repository.ErrUnavailable) {
			t.Errorf("%s nobody stored: %v, want %v", name, err, lookup.missing)
		}
	}
	connection, err := db.DB.DB()
	if err != nil {
		t.Fatalf("DB() error = %v", err)
	}
	if err := connection.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	for name, lookup := range lookups {
		if err := lookup.run(route); !errors.Is(err, repository.ErrUnavailable) || errors.Is(err, lookup.missing) {
			t.Errorf("%s with the database away: %v, want ErrUnavailable", name, err)
		}
	}
	// PostgreSQL refuses these in a query. They can never have been stored,
	// so the answer does not wait for a database either.
	for _, address := range []string{"\x00", "abc\x00def", "\xff\xfe"} {
		for _, name := range []string{"a webhook", "a webhook's page", "an API's handle"} {
			if err := lookups[name].run(address); !errors.Is(err, repository.ErrNotFound) {
				t.Errorf("%s at %q: %v, want ErrNotFound", name, address, err)
			}
		}
	}
}
