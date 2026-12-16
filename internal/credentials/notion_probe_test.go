package credentials_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// A Notion credential's test reads the integration's own bot user, with the
// key as a bearer token and a Notion-Version Notion requires on every call;
// a key Notion refuses fails the test with Notion's status.
func TestTheNotionCredentialProbesTheBotUser(t *testing.T) {
	t.Parallel()
	notion, _ := credentials.Default().Get("notionApi")
	if notion.Test == nil || notion.Test.URL != "https://api.notion.com/v1/users/me" {
		t.Fatalf("notionApi probe = %#v", notion.Test)
	}
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+r.Header.Get("Notion-Version"))
		mu.Unlock()
		if r.URL.Path != "/v1/users/me" || r.Header.Get("Authorization") != "Bearer ntn_good" || r.Header.Get("Notion-Version") == "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"object":"error","status":401,"code":"unauthorized","message":"API token is invalid."}`))
			return
		}
		_, _ = w.Write([]byte(`{"object":"user","id":"u1","type":"bot","bot":{}}`))
	}))
	t.Cleanup(server.Close)
	probe := notion
	test := *notion.Test
	test.URL = server.URL + "/v1/users/me"
	probe.Test = &test
	host := strings.Split(endpointOf(t, server.URL), ":")[0]

	good := map[string]string{"apiKey": "ntn_good"}
	if _, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "notionApi", Fields: good, AllowedDomains: []string{host}}, good, endpointPolicy(t, server.URL)); err != nil {
		t.Fatalf("RunTest() = %v (requests %q), want the probe to pass", err, seen)
	}
	mu.Lock()
	if len(seen) != 1 || seen[0] != "GET /v1/users/me Bearer ntn_good 2022-02-22" {
		t.Fatalf("requests = %q, want one GET of the bot user with the key and a Notion-Version", seen)
	}
	mu.Unlock()

	revoked := map[string]string{"apiKey": "ntn_revoked"}
	if _, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "notionApi", Fields: revoked, AllowedDomains: []string{host}}, revoked, endpointPolicy(t, server.URL)); err == nil ||
		!strings.Contains(err.Error(), "401") {
		t.Fatalf("RunTest() with a revoked key = %v, want the 401 reported", err)
	}
}
