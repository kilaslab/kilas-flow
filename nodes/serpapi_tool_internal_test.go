package nodes

// FEAT-nq1vsx: the SerpAPI tool searches Google through serpapi.com with the
// key from a serpApi credential, sends n8n's options, answers the way
// LangChain's SerpAPI tool does, and never lets the key out of the request.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

type serpCredentials struct {
	credential engine.Credential
	err        error
}

func (resolver serpCredentials) ResolveCredential(context.Context, string) (engine.Credential, error) {
	return resolver.credential, resolver.err
}

type fakeSerpAPI struct {
	mu      sync.Mutex
	queries []url.Values
	status  int
	answer  map[string]any
}

func (fake *fakeSerpAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.queries = append(fake.queries, r.URL.Query())
	w.Header().Set("Content-Type", "application/json")
	if fake.status != 0 {
		w.WriteHeader(fake.status)
	}
	_ = json.NewEncoder(w).Encode(fake.answer)
}

func serpKey() engine.Credential {
	return engine.Credential{ID: "cred-1", Name: "SerpAPI", Type: SerpAPICredentialType, Fields: map[string]string{"apiKey": "sk-serp-secret"}, AllowedDomains: []string{"127.0.0.1"}}
}

func newSerpAPITool(t *testing.T, policy safehttp.Policy, endpoint string, options map[string]any, credentials engine.CredentialResolver) ai.Tool {
	t.Helper()
	executor := NewAgentExecutor(ai.NewLoopRuntime(), policy, nil, WithSerpAPIEndpoint(endpoint))
	tool, err := executor.toolFrom(context.Background(), workflow.IRNode{Name: "AI Agent"}, map[string]any{
		"kind": toolKindSerpAPI, "name": "serpapi", "description": "", "nodeName": "SerpAPI",
		"options": options, "credentialId": "cred-1",
	}, engine.Request{Credentials: credentials})
	if err != nil {
		t.Fatalf("toolFrom() error = %v", err)
	}
	return tool
}

func TestSerpAPIToolSendsTheKeyAndOptionsAndReturnsTheAnswerBox(t *testing.T) {
	t.Parallel()

	fake := &fakeSerpAPI{answer: map[string]any{
		"answer_box":      map[string]any{"answer": "Jakarta"},
		"organic_results": []any{map[string]any{"snippet": "not this"}},
	}}
	server := httptest.NewServer(fake)
	defer server.Close()

	tool := newSerpAPITool(t, wikipediaTestPolicy(), server.URL+"/search",
		map[string]any{"gl": "id", "hl": "id", "device": "mobile", "no_cache": true, "google_domain": ""},
		serpCredentials{credential: serpKey()})
	if tool.Definition().Description != DefaultSerpAPIToolDescription {
		t.Errorf("description = %q, want LangChain's default", tool.Definition().Description)
	}
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"ibu kota Indonesia"}`))
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	if result != "Jakarta" {
		t.Fatalf("result = %q, want the answer box", result)
	}
	asked := fake.queries[0]
	for key, want := range map[string]string{"q": "ibu kota Indonesia", "engine": "google", "api_key": "sk-serp-secret", "gl": "id", "hl": "id", "device": "mobile", "no_cache": "true"} {
		if asked.Get(key) != want {
			t.Errorf("%s = %q, want %q", key, asked.Get(key), want)
		}
	}
	if asked.Has("google_domain") {
		t.Errorf("an empty option was sent: %v", asked)
	}
}

func TestSerpAPIAnswerFollowsLangChainsOrder(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		result map[string]any
		want   string
	}{
		{"answer box snippet", map[string]any{"answer_box": map[string]any{"snippet": "S"}}, "S"},
		{"highlighted words", map[string]any{"answer_box": map[string]any{"snippet_highlighted_words": []any{"a", "b"}}}, "a,b"},
		{"answer box scalars", map[string]any{"answer_box": map[string]any{"title": "T", "link": "https://x", "list": []any{1}}}, `{"title":"T"}`},
		{"sports", map[string]any{"sports_results": map[string]any{"title": "Persija"}}, `{"title":"Persija"}`},
		{"jobs", map[string]any{"jobs_results": map[string]any{"jobs": []any{"dev"}}}, `["dev"]`},
		{"knowledge graph and organic", map[string]any{
			"knowledge_graph": map[string]any{"title": "Borobudur", "description": "A temple.", "type": "Temple", "website": "https://x"},
			"organic_results": []any{map[string]any{"snippet": "Built in the 9th century."}},
		}, `["A temple.","Borobudur type: Temple","Built in the 9th century."]`},
		{"organic link only", map[string]any{"organic_results": []any{map[string]any{"link": "https://example.com"}}}, `["https://example.com"]`},
		{"nothing", map[string]any{"search_metadata": map[string]any{}}, "No good search result found"},
	}
	for _, test := range cases {
		if got := SerpAPIAnswer(test.result); got != test.want {
			t.Errorf("%s: got %s, want %s", test.name, got, test.want)
		}
	}
}

// SerpAPI reports a bad key in the body; the error reaches the model, the key
// does not.
func TestSerpAPIToolReportsSerpAPIsErrorWithoutTheKey(t *testing.T) {
	t.Parallel()

	fake := &fakeSerpAPI{status: http.StatusUnauthorized, answer: map[string]any{"error": "Invalid API key sk-serp-secret."}}
	server := httptest.NewServer(fake)
	defer server.Close()
	_, err := newSerpAPITool(t, wikipediaTestPolicy(), server.URL+"/search", nil, serpCredentials{credential: serpKey()}).
		Invoke(context.Background(), json.RawMessage(`{"query":"x"}`))
	if err == nil || !strings.Contains(err.Error(), "Invalid API key") {
		t.Fatalf("Invoke() error = %v, want SerpAPI's message", err)
	}
	if strings.Contains(err.Error(), "sk-serp-secret") {
		t.Fatalf("the key leaked into the error: %v", err)
	}
}

func TestSerpAPIToolRefusesAWrongOrMissingCredential(t *testing.T) {
	t.Parallel()

	fake := &fakeSerpAPI{answer: map[string]any{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	other := serpKey()
	other.Type = "openAiApi"
	empty := serpKey()
	empty.Fields = map[string]string{}
	scoped := serpKey()
	scoped.AllowedDomains = []string{"serpapi.com"}
	// A credential that names no domains is held to serpapi.com, the type's
	// default scope, so it is not sent to the test server either.
	unscoped := serpKey()
	unscoped.AllowedDomains = nil
	for name, resolver := range map[string]engine.CredentialResolver{
		"another type":     serpCredentials{credential: other},
		"no key":           serpCredentials{credential: empty},
		"resolver error":   serpCredentials{err: errors.New("credential not found")},
		"no runtime":       nil,
		"scoped elsewhere": serpCredentials{credential: scoped},
		"default scope":    serpCredentials{credential: unscoped},
	} {
		if _, err := newSerpAPITool(t, wikipediaTestPolicy(), server.URL+"/search", nil, resolver).
			Invoke(context.Background(), json.RawMessage(`{"query":"x"}`)); err == nil {
			t.Errorf("%s: Invoke() succeeded", name)
		}
	}
	if len(fake.queries) != 0 {
		t.Fatalf("SerpAPI was called %d times with an unusable credential", len(fake.queries))
	}
}

func TestSerpAPIToolGoesThroughTheOutboundPolicy(t *testing.T) {
	t.Parallel()

	fake := &fakeSerpAPI{answer: map[string]any{}}
	server := httptest.NewServer(fake)
	defer server.Close()
	if _, err := newSerpAPITool(t, safehttp.DefaultPolicy(), server.URL+"/search", nil, serpCredentials{credential: serpKey()}).
		Invoke(context.Background(), json.RawMessage(`{"query":"x"}`)); err == nil {
		t.Fatal("Invoke() reached a loopback address under the default policy")
	}
	if len(fake.queries) != 0 {
		t.Fatal("the loopback server was dialled")
	}
}

func TestSerpAPIToolDescriptorCarriesTheCredentialReferenceNotTheKey(t *testing.T) {
	t.Parallel()

	output, err := executeSerpAPITool(context.Background(), workflow.IRNode{
		Name: "SerpAPI", Parameters: map[string]any{"toolDescription": "Search", "options": map[string]any{"gl": "id", "bogus": "x"}},
		Credentials: map[string]string{SerpAPICredentialType: "cred-1"},
	}, nil, engine.Request{})
	if err != nil {
		t.Fatalf("execute error = %v", err)
	}
	descriptor := output[0][0].JSON[descriptorKey].(map[string]any)
	if descriptor["credentialId"] != "cred-1" || descriptor["kind"] != toolKindSerpAPI {
		t.Fatalf("descriptor = %#v", descriptor)
	}
	if options := descriptor["options"].(map[string]any); options["gl"] != "id" || options["bogus"] != nil {
		t.Fatalf("options = %#v, want only the known ones", options)
	}
}

func TestSerpAPIToolValidatesTheDevice(t *testing.T) {
	t.Parallel()

	base := workflow.Node{Name: "SerpAPI", Parameters: map[string]any{"toolDescription": "Search"}}
	if err := validateSerpAPIToolConfiguration(base); err != nil {
		t.Fatalf("bare node refused: %v", err)
	}
	base.Parameters["options"] = map[string]any{"device": "watch"}
	if err := validateSerpAPIToolConfiguration(base); err == nil {
		t.Fatal("an unknown device was accepted")
	}
}
