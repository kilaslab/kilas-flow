package webhook_test

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// lifecyclePolicy narrows listContext's policy to one that only the allowlist
// can refuse: the private-address guard stays on, with the stub as the one
// endpoint it lets through, as a public host would be.
func lifecyclePolicy(t *testing.T, serverURL string, allowed ...string) safehttp.Policy {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{parsed.Host}
	policy.AllowedHosts = allowed
	return policy
}

// The lifecycle calls (register, check, remove a webhook at the tenant's own
// service) read their base URL from the tenant's credential and did not apply
// the allowlist before sending, so allowed_hosts did not bound them.
func TestALifecycleCallToAHostOutsideTheAllowlistIsNeverSent(t *testing.T) {
	stub, server := newListStub(t, listSession)
	lifecycleContext := listContext(server.URL, "abc123", nil)
	lifecycleContext.HTTP = lifecyclePolicy(t, server.URL, "waha.allowed.test")

	err := listLifecycle().Create(context.Background(), lifecycleContext)
	if !errors.Is(err, safehttp.ErrBlocked) {
		t.Errorf("Create() error = %v, want ErrBlocked", err)
	}
	if calls := stub.recorded(); len(calls) != 0 {
		t.Fatalf("Create() sent %d request(s) to a host outside allowed_hosts: %#v", len(calls), calls)
	}

	if err := listLifecycle().Delete(context.Background(), lifecycleContext); err == nil {
		t.Error("Delete() succeeded against a host outside allowed_hosts")
	}
	if calls := stub.recorded(); len(calls) != 0 {
		t.Fatalf("Delete() sent %d request(s) to a host outside allowed_hosts", len(calls))
	}
}

func TestALifecycleCallToAnAllowedHostStillRegisters(t *testing.T) {
	stub, server := newListStub(t, listSession)
	lifecycleContext := listContext(server.URL, "abc123", nil)
	lifecycleContext.HTTP = lifecyclePolicy(t, server.URL, "waha.allowed.test", "127.0.0.1")

	if err := listLifecycle().Create(context.Background(), lifecycleContext); err != nil {
		t.Fatalf("Create() error = %v, want the allowed host to be called", err)
	}
	if calls := stub.recorded(); len(calls) == 0 {
		t.Fatal("Create() sent nothing to an allowed host")
	}
}
