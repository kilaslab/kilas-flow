package credentials_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// The credential test expands its URL from fields the tenant typed (a base
// URL), so it is outbound traffic a tenant aims. It did not apply the host
// allowlist before sending; the private-address guard was its only bound.
func TestACredentialTestIsHeldToTheHostAllowlist(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	probe := credentials.Type{ID: "allowlistProbe", Test: &credentials.TestRequest{URL: "{{ baseUrl }}/ping"}}
	fields := map[string]string{"baseUrl": server.URL}

	outside := endpointPolicy(t, server.URL)
	outside.AllowedHosts = []string{"api.allowed.test"}
	message, err := credentials.RunTest(context.Background(), probe, credentials.Record{}, fields, outside)
	if hits.Load() != 0 {
		t.Fatalf("the test reached a host outside allowed_hosts (message %q, err %v)", message, err)
	}
	if !errors.Is(err, safehttp.ErrBlocked) {
		t.Errorf("RunTest() = (%q, %v), want the allowlist's refusal", message, err)
	}

	inside := endpointPolicy(t, server.URL)
	inside.AllowedHosts = []string{"api.allowed.test", "127.0.0.1"}
	if _, err := credentials.RunTest(context.Background(), probe, credentials.Record{}, fields, inside); err != nil {
		t.Fatalf("RunTest() against an allowed host error = %v", err)
	}
	if hits.Load() != 1 {
		t.Errorf("an allowed host was reached %d time(s), want 1", hits.Load())
	}
}
