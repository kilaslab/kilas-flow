package nodes_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// runSentimentV2 runs version 2 of the analyser the way the engine does: the
// ports resolved from the node's own parameters first, then its executor.
func runSentimentV2(t *testing.T, parameters map[string]any, providerURL string, items ...workflow.Item) (workflow.NodeOutput, error) {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	definition, found := aiRegistry(t).Lookup(nodes.SentimentAnalysisNodeType, nodes.SentimentAnalysisV2Version)
	if !found || definition.Version != nodes.SentimentAnalysisV2Version {
		t.Fatalf("sentiment analysis v2 is not registered (found %v)", definition.Version)
	}
	definition.Inputs, definition.Outputs = definition.PortsFor(parameters, nodes.SentimentAnalysisV2Version)
	executor, found := executors.Lookup(definition.ExecutorID)
	if !found {
		t.Fatalf("executor %q is not registered", definition.ExecutorID)
	}
	return executor.Execute(context.Background(), workflow.IRNode{
		ID: "sentiment", Name: "Sentiment", Type: nodes.SentimentAnalysisNodeType, TypeVersion: nodes.SentimentAnalysisV2Version,
		Parameters: parameters, Definition: definition,
	}, workflow.NodeInput{"main": items, "model": {chainModelDescriptor(t, providerURL)}}, engine.Request{Credentials: bearerResolver()})
}

// sentimentProvider answers each call by the first keyword its last user turn
// contains, so one run can send items to different outputs.
type sentimentProvider struct {
	server *httptest.Server
	mu     sync.Mutex
	bodies []map[string]any
}

func startSentimentProvider(t *testing.T, answers [][2]string) *sentimentProvider {
	t.Helper()
	provider := &sentimentProvider{}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		decoded := map[string]any{}
		_ = json.Unmarshal(body, &decoded)
		provider.mu.Lock()
		provider.bodies = append(provider.bodies, decoded)
		provider.mu.Unlock()
		messages, _ := decoded["messages"].([]any)
		last, _ := messages[len(messages)-1].(map[string]any)
		content, _ := last["content"].(string)
		answer := `{"sentiment":"nothing matched"}`
		for _, pair := range answers {
			if strings.Contains(content, pair[0]) {
				answer = pair[1]
				break
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":` + jsonEscape(answer) + `},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(provider.server.Close)
	return provider
}

func (provider *sentimentProvider) calls() []map[string]any {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	return append([]map[string]any(nil), provider.bodies...)
}

func sentimentOptions(options map[string]any) map[string]any {
	return map[string]any{"inputText": map[string]any{"mode": "expression", "value": "{{ $json.body }}"}, "options": options}
}

func portSummary(ports []workflow.Port) string {
	parts := make([]string, 0, len(ports))
	for _, port := range ports {
		parts = append(parts, port.Name+"="+port.DisplayName)
	}
	return strings.Join(parts, ",")
}

// The outputs are the categories, by position and label: the default three
// when Options names none, the author's own otherwise. A list the node refuses
// resolves to one placeholder and fails validation with the reason.
func TestSentimentAnalysisV2HasOneOutputPerCategory(t *testing.T) {
	t.Parallel()

	definition, found := aiRegistry(t).Lookup(nodes.SentimentAnalysisNodeType, nodes.SentimentAnalysisV2Version)
	if !found || definition.PortsFor == nil || definition.Validate == nil {
		t.Fatalf("v2 definition = %#v, want PortsFor and Validate", definition)
	}
	if got := portSummary(definition.Outputs); got != "0=Positive,1=Neutral,2=Negative" {
		t.Fatalf("static outputs = %s, want the default categories", got)
	}
	names := make([]string, 0, nodes.MaxSentimentCategories)
	for index := range nodes.MaxSentimentCategories {
		names = append(names, "mood "+string(rune('a'+index)))
	}
	sixteen := strings.Join(names, ",")
	valid := []struct {
		name       string
		parameters map[string]any
		want       string
	}{
		{"no parameters", nil, "0=Positive,1=Neutral,2=Negative"},
		{"no options", map[string]any{"inputText": "x"}, "0=Positive,1=Neutral,2=Negative"},
		{"options without categories", sentimentOptions(map[string]any{"includeDetailedResults": true}), "0=Positive,1=Neutral,2=Negative"},
		{"null categories", sentimentOptions(map[string]any{"categories": nil}), "0=Positive,1=Neutral,2=Negative"},
		{"options not an object", map[string]any{"options": "x"}, "0=Positive,1=Neutral,2=Negative"},
		{"custom, trimmed", sentimentOptions(map[string]any{"categories": "  Happy ,Sad,   Angry  "}), "0=Happy,1=Sad,2=Angry"},
		{"one category", sentimentOptions(map[string]any{"categories": "Urgent"}), "0=Urgent"},
		{"the ceiling", sentimentOptions(map[string]any{"categories": sixteen}), ""},
	}
	for _, test := range valid {
		_, outputs := definition.PortsFor(test.parameters, nodes.SentimentAnalysisV2Version)
		if test.want != "" && portSummary(outputs) != test.want {
			t.Errorf("%s: outputs = %s, want %s", test.name, portSummary(outputs), test.want)
		}
		if test.want == "" && len(outputs) != nodes.MaxSentimentCategories {
			t.Errorf("%s: %d outputs, want %d", test.name, len(outputs), nodes.MaxSentimentCategories)
		}
		if err := definition.Validate(workflow.Node{Parameters: test.parameters}); err != nil {
			t.Errorf("%s: Validate() = %v, want it accepted", test.name, err)
		}
	}

	invalid := []struct {
		name       string
		categories any
		wantNeedle string
	}{
		{"empty text", "", "names no category"},
		{"blank text", "   ", "names no category"},
		{"a blank entry", "Happy,,Sad", "category 2 is blank"},
		{"a trailing comma", "Happy, Sad,", "category 3 is blank"},
		{"a repeat", "Happy, Sad, Happy", `category 3 ("Happy") repeats category 1`},
		{"a repeat in another case", "Happy, sad, SAD", `category 3 ("SAD") repeats category 2`},
		{"over the ceiling", sixteen + ",one more", "at most 16"},
		{"an expression", map[string]any{"mode": "expression", "value": "{{ $json.list }}"}, "fixed text"},
		{"a number", float64(3), "must be text"},
		{"a list", []any{"Happy", "Sad"}, "must be text"},
	}
	for _, test := range invalid {
		parameters := sentimentOptions(map[string]any{"categories": test.categories})
		err := definition.Validate(workflow.Node{Parameters: parameters})
		if err == nil || !strings.Contains(err.Error(), test.wantNeedle) {
			t.Errorf("%s: Validate() = %v, want an error naming %q", test.name, err, test.wantNeedle)
		}
		inputs, outputs := definition.PortsFor(parameters, nodes.SentimentAnalysisV2Version)
		if portSummary(outputs) != "0=Category 1" || len(inputs) != 2 {
			t.Errorf("%s: ports = %v / %s, want the model inputs and one placeholder output", test.name, inputs, portSummary(outputs))
		}
	}
}

// Version 1 is left exactly as saved workflows know it: one `main` output,
// no ports computed from parameters, the answer under `output`. A node that
// names no version resolves to version 2, which is what a new node gets.
func TestSentimentAnalysisV1KeepsItsSingleOutput(t *testing.T) {
	t.Parallel()

	registry := aiRegistry(t)
	v1, found := registry.Get(nodes.SentimentAnalysisNodeType, workflow.V(1))
	if !found {
		t.Fatal("version 1 is no longer registered")
	}
	if v1.PortsFor != nil || portSummary(v1.Outputs) != "main=" {
		t.Fatalf("v1 outputs = %s (PortsFor set: %v), want the one main output", portSummary(v1.Outputs), v1.PortsFor != nil)
	}
	if v1.ExecutorID == "" || v1.ExecutorID == nodes.SentimentAnalysisV2ExecutorID {
		t.Fatalf("v1 executor = %q, want its own", v1.ExecutorID)
	}
	latest, found := registry.Resolve(nodes.SentimentAnalysisNodeType, workflow.TypeVersion{})
	if !found || latest.Version != nodes.SentimentAnalysisV2Version {
		t.Fatalf("latest = v%v, want version 2 for a new node", latest.Version)
	}
	// A workflow saved at 1 ignores a categories option it happens to carry.
	run := startChainRun(t, `{"sentiment":"negative","score":-0.7}`)
	output, err := runChainKind(t, nodes.SentimentAnalysisNodeType, map[string]any{
		"inputText": "dreadful", "options": map[string]any{"categories": "Happy, Sad"},
	}, run.provider.URL, workflow.Item{JSON: map[string]any{}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || output[0][0].JSON["output"].(map[string]any)["sentiment"] != "negative" {
		t.Fatalf("v1 output = %#v, want one stream with the answer under output", output)
	}
}

// Each item goes to the output its category names, carrying its own fields
// and a sentimentAnalysis object; outputs nothing landed on are empty streams.
func TestSentimentAnalysisV2RoutesEachItemToItsCategory(t *testing.T) {
	t.Parallel()

	provider := startSentimentProvider(t, [][2]string{
		{"love", `{"sentiment":"Positive"}`},
		{"fine", `{"sentiment":"Neutral"}`},
		{"awful", `{"sentiment":"Negative"}`},
	})
	output, err := runSentimentV2(t, sentimentOptions(nil), provider.server.URL,
		workflow.Item{JSON: map[string]any{"id": "m1", "body": "I love the new release"}},
		workflow.Item{JSON: map[string]any{"id": "m2", "body": "awful support, again"}},
		workflow.Item{JSON: map[string]any{"id": "m3", "body": "I love it too"}},
	)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 3 || len(output[0]) != 2 || len(output[1]) != 0 || len(output[2]) != 1 {
		t.Fatalf("routing = %#v, want 2 positive, 0 neutral, 1 negative", output)
	}
	if output[1] == nil {
		t.Fatal("the neutral stream is nil, want an empty stream")
	}
	first := output[0][0]
	if first.JSON["id"] != "m1" || first.JSON["body"] != "I love the new release" {
		t.Fatalf("routed item = %#v, want the incoming fields kept", first.JSON)
	}
	result, _ := first.JSON["sentimentAnalysis"].(map[string]any)
	if len(result) != 1 || result["category"] != "Positive" {
		t.Fatalf("sentimentAnalysis = %#v, want only the category", first.JSON["sentimentAnalysis"])
	}
	if first.Paired == nil || first.Paired.ItemIndex != 0 || output[0][1].Paired.ItemIndex != 2 || output[2][0].Paired.ItemIndex != 1 {
		t.Fatalf("paired items = %v %v %v, want each routed item paired to its input", first.Paired, output[0][1].Paired, output[2][0].Paired)
	}
	if output[2][0].JSON["id"] != "m2" || output[2][0].JSON["sentimentAnalysis"].(map[string]any)["category"] != "Negative" {
		t.Fatalf("negative item = %#v", output[2][0].JSON)
	}
	calls := provider.calls()
	if len(calls) != 3 {
		t.Fatalf("model calls = %d, want one per item", len(calls))
	}
	turns := promptContents(t, calls[0])
	system, _ := turns[0]["content"].(string)
	if !strings.Contains(system, "Positive, Neutral, Negative") || strings.Contains(system, "{categories}") {
		t.Fatalf("system turn = %q, want the categories filled in", system)
	}
}

// Custom categories route by position; Include Detailed Results asks for the
// two estimates, holds them to 0..1, and carries them on the result.
func TestSentimentAnalysisV2CustomCategoriesWithDetailedResults(t *testing.T) {
	t.Parallel()

	provider := startSentimentProvider(t, [][2]string{
		{"refund", `{"sentiment":"Furious","strength":0.8,"confidence":0.95}`},
	})
	parameters := sentimentOptions(map[string]any{
		"categories": "Delighted, Furious, Confused", "includeDetailedResults": true,
		"systemPromptTemplate": "Sort the mood into {categories}. Again: {categories}.",
	})
	output, err := runSentimentV2(t, parameters, provider.server.URL,
		workflow.Item{JSON: map[string]any{"body": "I want a refund now"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 3 || len(output[1]) != 1 || len(output[0])+len(output[2]) != 0 {
		t.Fatalf("routing = %#v, want the item on Furious alone", output)
	}
	result, _ := output[1][0].JSON["sentimentAnalysis"].(map[string]any)
	if result["category"] != "Furious" || result["strength"] != 0.8 || result["confidence"] != 0.95 {
		t.Fatalf("sentimentAnalysis = %#v, want the category and both estimates", result)
	}
	turns := promptContents(t, provider.calls()[0])
	system, _ := turns[0]["content"].(string)
	if !strings.HasPrefix(system, "Sort the mood into Delighted, Furious, Confused. Again: Delighted, Furious, Confused.") {
		t.Fatalf("system turn = %q, want every {categories} filled", system)
	}
	if format := turns[len(turns)-1]["content"].(string); !strings.Contains(format, "strength") || !strings.Contains(format, "confidence") {
		t.Fatalf("last turn = %q, want the format to ask for both estimates", format)
	}

	// An estimate outside 0..1 does not fit, and with auto-fixing off the item
	// fails after one call.
	outside := startSentimentProvider(t, [][2]string{{"refund", `{"sentiment":"Furious","strength":3,"confidence":0.5}`}})
	parameters["options"].(map[string]any)["enableAutoFixing"] = false
	_, err = runSentimentV2(t, parameters, outside.server.URL, workflow.Item{JSON: map[string]any{"body": "refund"}})
	if err == nil || len(outside.calls()) != 1 {
		t.Fatalf("Execute() = %v after %d calls, want a failure after one", err, len(outside.calls()))
	}

	// Without detail the estimates are neither asked for nor carried.
	plain := startSentimentProvider(t, [][2]string{{"refund", `{"sentiment":"Furious","strength":0.8,"confidence":0.95}`}})
	output, err = runSentimentV2(t, sentimentOptions(map[string]any{"categories": "Delighted, Furious"}), plain.server.URL,
		workflow.Item{JSON: map[string]any{"body": "refund"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result := output[1][0].JSON["sentimentAnalysis"].(map[string]any); len(result) != 1 {
		t.Fatalf("sentimentAnalysis = %#v, want the category alone", result)
	}
	for _, turn := range promptContents(t, plain.calls()[0]) {
		if content, _ := turn["content"].(string); strings.Contains(content, "strength") {
			t.Fatalf("turn = %q, want no estimate asked for", content)
		}
	}
}

// An answer outside the categories is repaired by default; with auto-fixing
// off it fails the item on the first call.
func TestSentimentAnalysisV2AutoFixing(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name      string
		options   map[string]any
		wantCalls int
	}{
		{"on by default", nil, 1 + ai.DefaultOutputMaxRetries},
		{"on when set", map[string]any{"enableAutoFixing": true}, 1 + ai.DefaultOutputMaxRetries},
		{"off", map[string]any{"enableAutoFixing": false}, 1},
	} {
		provider := startSentimentProvider(t, [][2]string{{"meh", `{"sentiment":"Ecstatic"}`}})
		_, err := runSentimentV2(t, sentimentOptions(test.options), provider.server.URL, workflow.Item{JSON: map[string]any{"body": "meh"}})
		if err == nil || !strings.Contains(err.Error(), "did not match the required format") {
			t.Errorf("%s: Execute() = %v, want the unfit answer named", test.name, err)
		}
		if got := len(provider.calls()); got != test.wantCalls {
			t.Errorf("%s: model calls = %d, want %d", test.name, got, test.wantCalls)
		}
	}

	// A repair that lands on a category routes the item.
	var mu sync.Mutex
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		answer := `{"sentiment":"Ecstatic"}`
		if calls > 1 {
			answer = `{"sentiment":"Positive"}`
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":` + jsonEscape(answer) + `},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	output, err := runSentimentV2(t, sentimentOptions(nil), server.URL, workflow.Item{JSON: map[string]any{"body": "great"}})
	if err != nil || len(output[0]) != 1 || calls != 2 {
		t.Fatalf("Execute() = %v after %d calls, output %#v; want the repaired answer routed to Positive", err, calls, output)
	}
}

// The executor refuses a run whose ports were built for another list, and
// refuses an invalid list by name rather than routing anywhere.
func TestSentimentAnalysisV2RefusesWhatItCannotRoute(t *testing.T) {
	t.Parallel()

	provider := startSentimentProvider(t, nil)
	_, err := runSentimentV2(t, sentimentOptions(map[string]any{"categories": "A, a"}), provider.server.URL,
		workflow.Item{JSON: map[string]any{"body": "x"}})
	if err == nil || !strings.Contains(err.Error(), "repeats") {
		t.Fatalf("Execute() = %v, want the repeated category named", err)
	}
	if len(provider.calls()) != 0 {
		t.Fatalf("model calls = %d, want none before the list is valid", len(provider.calls()))
	}
	_, err = runSentimentV2(t, sentimentOptions(nil), provider.server.URL)
	if err != nil {
		t.Fatalf("Execute() with no items = %v, want an empty run", err)
	}
}
