package safehttp_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// countingServer answers 200 and counts how often it was reached.
func countingServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	return server, &hits
}

// reachablePolicy lets the dial guard through to server and to nothing else,
// so the only gate left for a request to it is the host allowlist. Without
// that, a loopback test server would be refused at dial time and a test of the
// allowlist would pass for the wrong reason.
func reachablePolicy(t *testing.T, server *httptest.Server, allowed ...string) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{endpointOf(t, server.URL)}
	policy.AllowedHosts = allowed
	return policy
}

// TestTheClientHoldsTheFirstRequestToTheHostAllowlist is the gap the outbound
// audit found: the allowlist was applied to redirect hops only, so a caller
// that built a request without calling CheckURL first reached any host the
// dial guard admitted.
func TestTheClientHoldsTheFirstRequestToTheHostAllowlist(t *testing.T) {
	t.Parallel()
	server, hits := countingServer(t)
	client := safehttp.NewClient(reachablePolicy(t, server, "api.allowed.test", "*.allowed.test"))

	response, err := client.Get(server.URL + "/anything")
	if response != nil {
		response.Body.Close()
	}
	if !errors.Is(err, safehttp.ErrBlocked) {
		t.Fatalf("Get(host outside allowed_hosts) error = %v, want ErrBlocked", err)
	}
	if !strings.Contains(err.Error(), "not in the allowed list") {
		t.Errorf("the refusal does not say why: %v", err)
	}
	if got := hits.Load(); got != 0 {
		t.Errorf("the server was reached %d time(s); the refusal must come before the connection", got)
	}
}

func TestTheClientStillReachesAHostTheAllowlistNames(t *testing.T) {
	t.Parallel()
	server, hits := countingServer(t)

	for name, allowed := range map[string][]string{
		"named exactly":       {"api.allowed.test", "127.0.0.1"},
		"named alone":         {"127.0.0.1"},
		"no allowlist at all": nil,
	} {
		client := safehttp.NewClient(reachablePolicy(t, server, allowed...))
		before := hits.Load()
		response, err := client.Get(server.URL + "/ok")
		if err != nil {
			t.Errorf("%s: Get() error = %v, want the request to go through", name, err)
			continue
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK || hits.Load() != before+1 {
			t.Errorf("%s: status %d, hits %d -> %d; want one request answered 200", name, response.StatusCode, before, hits.Load())
		}
	}
}

// recordingBody notes whether it was closed. A RoundTripper owns the request
// body from the moment it is called, refusal included; leaving it open leaks
// whatever the caller streamed into it (a file, a pipe).
type recordingBody struct {
	io.Reader
	closed atomic.Bool
}

func (body *recordingBody) Close() error {
	body.closed.Store(true)
	return nil
}

func TestARefusedRequestClosesItsBody(t *testing.T) {
	t.Parallel()
	server, hits := countingServer(t)
	client := safehttp.NewClient(reachablePolicy(t, server, "api.allowed.test"))

	body := &recordingBody{Reader: strings.NewReader(`{"secret":"payload"}`)}
	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, server.URL+"/upload", body)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if response != nil {
		response.Body.Close()
	}
	if !errors.Is(err, safehttp.ErrBlocked) {
		t.Fatalf("Do() error = %v, want ErrBlocked", err)
	}
	if !body.closed.Load() {
		t.Error("the refused request's body was left open")
	}
	if hits.Load() != 0 {
		t.Errorf("the server was reached %d time(s)", hits.Load())
	}
}

// A client someone copies and changes (a no-redirect variant, a per-call
// timeout) keeps the check: it lives in the transport, which the copy shares,
// not in CheckRedirect, which the copy may replace.
func TestACopiedClientWithItsOwnRedirectRuleKeepsTheAllowlist(t *testing.T) {
	t.Parallel()
	server, hits := countingServer(t)
	copied := *safehttp.NewClient(reachablePolicy(t, server, "api.allowed.test"))
	copied.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	response, err := copied.Get(server.URL)
	if response != nil {
		response.Body.Close()
	}
	if !errors.Is(err, safehttp.ErrBlocked) || hits.Load() != 0 {
		t.Errorf("copied client: error = %v, hits = %d; want ErrBlocked before any connection", err, hits.Load())
	}
}

// The redirect path keeps working as before: an allowed first host that
// points outside the list is stopped at the hop.
func TestAnAllowedHostCannotRedirectOutsideTheAllowlist(t *testing.T) {
	t.Parallel()
	outside, outsideHits := countingServer(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(outside.URL, "127.0.0.1", "localhost", 1)+"/next", http.StatusFound)
	}))
	t.Cleanup(origin.Close)

	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{endpointOf(t, origin.URL), "localhost:" + strings.Split(endpointOf(t, outside.URL), ":")[1]}
	policy.AllowedHosts = []string{"127.0.0.1"}
	response, err := safehttp.NewClient(policy).Get(origin.URL)
	if response != nil {
		response.Body.Close()
	}
	if !errors.Is(err, safehttp.ErrBlocked) || outsideHits.Load() != 0 {
		t.Errorf("redirect outside the list: error = %v, hits = %d; want ErrBlocked and no request", err, outsideHits.Load())
	}
}

func TestCloseIdleConnectionsStillReachesThePool(t *testing.T) {
	t.Parallel()
	// http.Client.CloseIdleConnections is a no-op unless the transport offers
	// it; a wrapper that hid it would leak keep-alive sockets per client.
	client := safehttp.NewClient(safehttp.DefaultPolicy())
	if _, ok := client.Transport.(interface{ CloseIdleConnections() }); !ok {
		t.Fatal("the client's transport no longer offers CloseIdleConnections")
	}
	client.CloseIdleConnections()
}
