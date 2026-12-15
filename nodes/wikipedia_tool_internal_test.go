package nodes

// FEAT-nq1vsx: the Wikipedia tool searches, reads the lead section of the top
// matches, and answers in LangChain's "Page: / Summary:" layout, through the
// deployment's outbound policy.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// fakeWikipedia answers the two MediaWiki calls the tool makes and records
// what it was asked.
type fakeWikipedia struct {
	mu       sync.Mutex
	paths    []string
	searches []string
	titles   []string
	agents   []string
	hits     []string
	extract  string
}

func (fake *fakeWikipedia) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.paths = append(fake.paths, r.URL.Path)
	fake.agents = append(fake.agents, r.Header.Get("User-Agent"))
	query := r.URL.Query()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case query.Get("list") == "search":
		fake.searches = append(fake.searches, query.Get("srsearch"))
		results := make([]map[string]any, 0, len(fake.hits))
		for _, hit := range fake.hits {
			results = append(results, map[string]any{"title": hit})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"search": results}})
	case query.Get("prop") == "extracts":
		fake.titles = append(fake.titles, query.Get("titles"))
		borobudur := "Borobudur is a Mahayana Buddhist temple in Central Java."
		if fake.extract != "" {
			borobudur = fake.extract
		}
		// Title order, not search order, the way MediaWiki answers; one
		// title is missing.
		_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"pages": []map[string]any{
			{"title": "Borobudur", "extract": borobudur},
			{"title": "Gone", "missing": true},
			{"title": "Prambanan", "extract": "Prambanan is a Hindu temple compound."},
		}}})
	default:
		http.Error(w, "unexpected", http.StatusBadRequest)
	}
}

func wikipediaTestPolicy() safehttp.Policy {
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	return policy
}

func newWikipediaTool(t *testing.T, policy safehttp.Policy, endpoint, language string) ai.Tool {
	t.Helper()
	executor := NewAgentExecutor(ai.NewLoopRuntime(), policy, nil, WithWikipediaEndpoint(endpoint))
	tool, err := executor.toolFrom(context.Background(), workflow.IRNode{Name: "AI Agent"}, map[string]any{
		"kind": toolKindWikipedia, "name": "wikipedia", "description": "", "nodeName": "Wikipedia", "language": language,
	}, engineRequest())
	if err != nil {
		t.Fatalf("toolFrom() error = %v", err)
	}
	return tool
}

func TestWikipediaToolAnswersWithTheTopSummariesInSearchOrder(t *testing.T) {
	t.Parallel()

	fake := &fakeWikipedia{hits: []string{"Prambanan", "Gone", "Borobudur"}}
	server := httptest.NewServer(fake)
	defer server.Close()

	tool := newWikipediaTool(t, wikipediaTestPolicy(), server.URL+"/%s/w/api.php", "id")
	definition := tool.Definition()
	if definition.Description != DefaultWikipediaToolDescription {
		t.Errorf("description = %q, want LangChain's default", definition.Description)
	}
	result, err := tool.Invoke(context.Background(), json.RawMessage(`{"query":"candi di Jawa"}`))
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	want := "Page: Prambanan\nSummary: Prambanan is a Hindu temple compound.\n\nPage: Borobudur\nSummary: Borobudur is a Mahayana Buddhist temple in Central Java."
	if result != want {
		t.Fatalf("result =\n%s\nwant\n%s", result, want)
	}
	if fake.searches[0] != "candi di Jawa" || fake.titles[0] != "Prambanan|Gone|Borobudur" {
		t.Errorf("asked search %q and titles %q", fake.searches, fake.titles)
	}
	for index, path := range fake.paths {
		if path != "/id/w/api.php" {
			t.Errorf("request %d went to %q, want the id edition", index, path)
		}
		if !strings.HasPrefix(fake.agents[index], "KilasFlow/") {
			t.Errorf("request %d had User-Agent %q, want KilasFlow's", index, fake.agents[index])
		}
	}
}

func TestWikipediaToolSaysSoWhenNothingMatches(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(&fakeWikipedia{})
	defer server.Close()
	result, err := newWikipediaTool(t, wikipediaTestPolicy(), server.URL+"/%s/w/api.php", "").Invoke(context.Background(), json.RawMessage(`"zzqx"`))
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	if result != "No good Wikipedia Search Result was found" {
		t.Fatalf("result = %q", result)
	}
}

func TestWikipediaToolCutsTheAnswerAt4000Bytes(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(&fakeWikipedia{hits: []string{"Borobudur"}, extract: strings.Repeat("é", 5000)})
	defer server.Close()
	result, err := newWikipediaTool(t, wikipediaTestPolicy(), server.URL+"/%s/w/api.php", "en").Invoke(context.Background(), json.RawMessage(`{"input":"Borobudur"}`))
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	if len(result) > wikipediaMaxContent || !utf8.ValidString(result) || !strings.HasPrefix(result, "Page: Borobudur\n") {
		t.Fatalf("result is %d bytes (valid UTF-8: %v), want at most %d", len(result), utf8.ValidString(result), wikipediaMaxContent)
	}
}

// The deployment's outbound policy applies: with private networks refused,
// a loopback endpoint is never dialled.
func TestWikipediaToolGoesThroughTheOutboundPolicy(t *testing.T) {
	t.Parallel()

	fake := &fakeWikipedia{hits: []string{"Borobudur"}}
	server := httptest.NewServer(fake)
	defer server.Close()
	_, err := newWikipediaTool(t, safehttp.DefaultPolicy(), server.URL+"/%s/w/api.php", "en").Invoke(context.Background(), json.RawMessage(`{"query":"Borobudur"}`))
	if err == nil {
		t.Fatal("Invoke() reached a loopback address under the default policy")
	}
	if len(fake.paths) != 0 {
		t.Fatalf("the server was called %d times, want none", len(fake.paths))
	}
}

func TestWikipediaToolRefusesWhatCannotBeAHostLabel(t *testing.T) {
	t.Parallel()

	executor := NewAgentExecutor(ai.NewLoopRuntime(), wikipediaTestPolicy(), nil)
	for _, language := range []string{"en.evil.example/", "EN", "e", "en_US"} {
		if _, err := executor.toolFrom(context.Background(), workflow.IRNode{Name: "AI Agent"}, map[string]any{
			"kind": toolKindWikipedia, "name": "wikipedia", "language": language,
		}, engineRequest()); err == nil {
			t.Errorf("language %q was accepted", language)
		}
	}
	definition := wikipediaToolNode()
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"toolDescription": "d", "language": "en.evil.example"}}); err == nil {
		t.Error("Validate() accepted a language that is not a code")
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"toolDescription": "d", "language": "zh-yue"}}); err != nil {
		t.Errorf("Validate(zh-yue) = %v", err)
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{}}); err == nil || !strings.Contains(err.Error(), "toolDescription is required") {
		t.Errorf("Validate(bare) = %v, want the missing description named", err)
	}
}

func TestWikipediaToolRefusesAnEmptyQuery(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(&fakeWikipedia{})
	defer server.Close()
	if _, err := newWikipediaTool(t, wikipediaTestPolicy(), server.URL+"/%s/w/api.php", "en").Invoke(context.Background(), json.RawMessage(`{"query":"  "}`)); err == nil {
		t.Fatal("Invoke() accepted an empty query")
	}
}

func engineRequest() engine.Request { return engine.Request{} }
