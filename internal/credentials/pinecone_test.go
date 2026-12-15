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

// A Pinecone key reaches the control plane and the index hosts it hands out,
// all under pinecone.io, and nothing that only looks like them.
func TestAPineconeKeyIsConfinedToPineconeHosts(t *testing.T) {
	t.Parallel()
	record := credentials.Record{Type: "pineconeApi", Fields: map[string]string{"apiKey": "pc-1"}}
	for host, want := range map[string]bool{
		"api.pinecone.io": true,
		"docs-abc123.svc.aped-4627-b74a.pinecone.io": true,
		"pinecone.io.evil.test":                      false,
		"evilpinecone.io":                            false,
		"api.openai.com":                             false,
		"app.pinecone.io.attacker.test":              false,
	} {
		if got := record.AllowsHost(host); got != want {
			t.Errorf("AllowsHost(%q) = %v, want %v", host, got, want)
		}
	}
}

// The key is sent in Api-Key with the API version beside it, never as a
// bearer token, and the probe lists the project's indexes.
func TestAPineconeCredentialSignsWithApiKeyAndProbesTheIndexList(t *testing.T) {
	t.Parallel()
	registered, found := credentials.Default().Get("pineconeApi")
	if !found {
		t.Fatal("pineconeApi is not registered")
	}
	if registered.Test == nil || registered.Test.URL != "https://api.pinecone.io/indexes" {
		t.Fatalf("probe = %#v, want the index list", registered.Test)
	}
	request := httptest.NewRequest(http.MethodGet, "https://api.pinecone.io/indexes", nil)
	if err := credentials.Apply(request, "pineconeApi", map[string]string{"apiKey": "pc-1"}); err != nil {
		t.Fatalf("Apply() = %v", err)
	}
	if request.Header.Get("Api-Key") != "pc-1" || request.Header.Get("X-Pinecone-Api-Version") != "2026-04" || request.Header.Get("Authorization") != "" {
		t.Fatalf("headers = %v, want Api-Key and the API version only", request.Header)
	}

	var mu sync.Mutex
	var seenKey, seenPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenKey, seenPath = r.Header.Get("Api-Key"), r.URL.Path
		mu.Unlock()
		if r.Header.Get("Api-Key") != "pc-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"UNAUTHENTICATED","message":"Invalid API key."},"status":401}`))
			return
		}
		_, _ = w.Write([]byte(`{"indexes":[]}`))
	}))
	t.Cleanup(server.Close)
	probe := registered
	probe.Test = &credentials.TestRequest{URL: server.URL + "/indexes"}
	record := credentials.Record{Type: "pineconeApi", Fields: map[string]string{"apiKey": "pc-1"}, AllowedDomains: []string{strings.Split(endpointOf(t, server.URL), ":")[0]}}
	if _, err := credentials.RunTest(context.Background(), probe, record, record.Fields, endpointPolicy(t, server.URL)); err != nil {
		t.Fatalf("RunTest() = %v (key %q, path %q), want a pass", err, seenKey, seenPath)
	}
	revoked := map[string]string{"apiKey": "revoked"}
	if _, err := credentials.RunTest(context.Background(), probe,
		credentials.Record{Type: "pineconeApi", Fields: revoked, AllowedDomains: record.AllowedDomains}, revoked, endpointPolicy(t, server.URL)); err == nil ||
		!strings.Contains(err.Error(), "401") {
		t.Fatalf("RunTest() with a revoked key = %v, want the 401 reported", err)
	}
}
