package nodes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// summaryProvider is a fake chat endpoint that answers its calls in order
// from a script ("" past the end of it) and keeps the one user prompt each
// call carried.
type summaryProvider struct {
	server  *httptest.Server
	mu      sync.Mutex
	prompts []string
	roles   [][]string
}

func startSummaryProvider(t *testing.T, answers ...string) *summaryProvider {
	t.Helper()
	provider := &summaryProvider{}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &decoded)
		provider.mu.Lock()
		roles := make([]string, 0, len(decoded.Messages))
		for _, message := range decoded.Messages {
			roles = append(roles, message.Role)
		}
		provider.roles = append(provider.roles, roles)
		prompt := ""
		if len(decoded.Messages) > 0 {
			prompt = decoded.Messages[len(decoded.Messages)-1].Content
		}
		provider.prompts = append(provider.prompts, prompt)
		answer := ""
		if call := len(provider.prompts) - 1; call < len(answers) {
			answer = answers[call]
		}
		provider.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":` + jsonEscape(answer) +
			`},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":4,"total_tokens":15}}`))
	}))
	t.Cleanup(provider.server.Close)
	return provider
}

func (provider *summaryProvider) calls() []string {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	return append([]string(nil), provider.prompts...)
}

// runSummaryV2 runs version 2 of the chain the way the engine would: ports
// resolved from the parameters, the model on its port, and whatever else the
// test puts on main, document or splitter.
func runSummaryV2(t *testing.T, parameters map[string]any, providerURL string, request engine.Request, input workflow.NodeInput) (workflow.NodeOutput, error) {
	t.Helper()
	return runSummaryV2In(t, context.Background(), parameters, providerURL, request, input)
}

func runSummaryV2In(t *testing.T, ctx context.Context, parameters map[string]any, providerURL string, request engine.Request, input workflow.NodeInput) (workflow.NodeOutput, error) {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	definition, found := aiRegistry(t).Lookup(nodes.ChainSummarizationNodeType, nodes.ChainSummarizationV2Version)
	if !found || definition.Version != nodes.ChainSummarizationV2Version {
		t.Fatalf("version 2 of the summarization chain is not registered: %#v", definition.Version)
	}
	definition.Inputs, definition.Outputs = definition.PortsFor(parameters, nodes.ChainSummarizationV2Version)
	ir := workflow.IRNode{
		ID: "chain", Name: "Chain", Type: nodes.ChainSummarizationNodeType, TypeVersion: nodes.ChainSummarizationV2Version,
		Parameters: parameters, Definition: definition,
	}
	if input == nil {
		input = workflow.NodeInput{}
	}
	input["model"] = []workflow.Item{chainModelDescriptor(t, providerURL)}
	if request.Credentials == nil {
		request.Credentials = bearerResolver()
	}
	executor, found := executors.Lookup(definition.ExecutorID)
	if !found {
		t.Fatalf("executor %q is not registered", definition.ExecutorID)
	}
	return executor.Execute(ctx, ir, input, request)
}

// paragraph is n words of one letter, as one paragraph: n tokens by the
// estimate the chain counts with, and 6n-1 characters.
func paragraph(word string, n int) string {
	return strings.TrimSpace(strings.Repeat(word+" ", n))
}

func summaryOf(t *testing.T, item workflow.Item, key string) string {
	t.Helper()
	wrapper, isObject := item.JSON[key].(map[string]any)
	if !isObject {
		t.Fatalf("item = %#v, want the summary under %q", item.JSON, key)
	}
	// Both fields, one value: n8n templates read `text` after stuff and
	// map-reduce and `output_text` after refine. Beside them only the
	// provider's finish reason, which the fake providers give as stop.
	outputText, hasOutputText := wrapper["output_text"].(string)
	text, hasText := wrapper["text"].(string)
	if !hasOutputText || !hasText || text != outputText || wrapper["finishReason"] != "stop" || len(wrapper) != 3 {
		t.Fatalf("%s = %#v, want the summary as both text and output_text and the finish reason, and nothing else", key, wrapper)
	}
	return outputText
}

// Stuff puts every chunk in one prompt, a blank line apart, and the summary
// lands where n8n's version 2 puts it.
func TestSummarizationV2StuffSendsEveryChunkInOnePrompt(t *testing.T) {
	t.Parallel()

	first, second, third := paragraph("alpha", 100), paragraph("bravo", 100), paragraph("charlie", 100)
	provider := startSummaryProvider(t, "  All three.  ")
	output, err := runSummaryV2(t, map[string]any{
		"summarizationMethod": nodes.SummaryMethodStuff,
		"stuffPrompt":         "Summarize:\n{text}\nEND",
		"chunkSize":           float64(1000), "chunkOverlap": float64(0),
	}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"body": first + "\n\n" + second + "\n\n" + third}},
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := provider.calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want one for stuff", len(calls))
	}
	if want := "Summarize:\n" + first + "\n\n" + second + "\n\n" + third + "\nEND"; calls[0] != want {
		t.Fatalf("prompt = %q, want the three chunks filled into the author's prompt", calls[0])
	}
	if roles := provider.roles[0]; len(roles) != 1 || roles[0] != "user" {
		t.Fatalf("roles = %v, want the prompt alone as one user turn", roles)
	}
	if len(output[0]) != 1 || summaryOf(t, output[0][0], nodes.SummaryOutputResponse) != "All three." {
		t.Fatalf("output = %#v, want response.output_text", output[0])
	}
}

// Refine summarizes the first chunk, then hands each answer back with the
// next chunk: one call per chunk, the last answer the summary.
func TestSummarizationV2RefineCarriesTheRollingSummary(t *testing.T) {
	t.Parallel()

	first, second, third := paragraph("alpha", 100), paragraph("bravo", 100), paragraph("charlie", 100)
	provider := startSummaryProvider(t, "S1", "S2", "S3")
	output, err := runSummaryV2(t, map[string]any{
		"summarizationMethod": nodes.SummaryMethodRefine,
		"initialPrompt":       "Start from: {text}",
		"refinePrompt":        "Had: {existing_answer} | Next: {text}",
		"outputKey":           nodes.SummaryOutputOutput,
		"chunkSize":           float64(1000), "chunkOverlap": float64(0),
	}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"body": first + "\n\n" + second + "\n\n" + third}},
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := []string{
		"Start from: " + first,
		"Had: S1 | Next: " + second,
		"Had: S2 | Next: " + third,
	}
	calls := provider.calls()
	if len(calls) != len(want) {
		t.Fatalf("calls = %d, want one per chunk (%d)", len(calls), len(want))
	}
	for index := range want {
		if calls[index] != want[index] {
			t.Errorf("call %d = %q, want %q", index+1, calls[index], want[index])
		}
	}
	if summaryOf(t, output[0][0], nodes.SummaryOutputOutput) != "S3" {
		t.Fatalf("output = %#v, want the last refinement under output.output_text", output[0][0].JSON)
	}
}

// A summary made from one that the token limit cut says so, though its own call
// finished. Beside the test above, whose provider always says stop.
func TestSummarizationV2ReportsACutPartialSummary(t *testing.T) {
	t.Parallel()

	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reason := "stop"
		if calls++; calls == 1 {
			reason = "length"
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"S"},"finish_reason":"` + reason + `"}]}`))
	}))
	defer provider.Close()
	output, err := runSummaryV2(t, map[string]any{
		"summarizationMethod": nodes.SummaryMethodRefine, "outputKey": nodes.SummaryOutputOutput,
		"chunkSize": float64(1000), "chunkOverlap": float64(0),
	}, provider.URL, engine.Request{}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"body": paragraph("alpha", 100) + "\n\n" + paragraph("bravo", 100)}},
	}})
	if err != nil || calls != 2 {
		t.Fatalf("Execute() = %v after %d calls", err, calls)
	}
	if summary := output[0][0].JSON[nodes.SummaryOutputOutput].(map[string]any); summary["finishReason"] != "length" {
		t.Errorf("summary = %v, want the cut of its first part told", summary)
	}
}

// Map-reduce combines the chunks in one call when they fit the budget, and
// otherwise summarizes each chunk first and combines the summaries.
func TestSummarizationV2MapReduceMapsOnlyWhatDoesNotFit(t *testing.T) {
	t.Parallel()

	parameters := map[string]any{
		"mapPrompt":     "MAP {text}",
		"combinePrompt": "COMBINE {text}",
		"chunkSize":     float64(4000), "chunkOverlap": float64(0),
	}

	t.Run("short text is combined in one call", func(t *testing.T) {
		t.Parallel()
		first, second := paragraph("alpha", 400), paragraph("bravo", 400)
		provider := startSummaryProvider(t, "Short.")
		output, err := runSummaryV2(t, parameters, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
			{JSON: map[string]any{"body": first + "\n\n" + second}},
		}})
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		calls := provider.calls()
		if len(calls) != 1 || calls[0] != "COMBINE "+first+"\n\n"+second {
			t.Fatalf("calls = %q, want the two chunks combined in one call", calls)
		}
		if summaryOf(t, output[0][0], nodes.SummaryOutputResponse) != "Short." {
			t.Fatalf("output = %#v", output[0][0].JSON)
		}
	})

	t.Run("long text is mapped, then combined", func(t *testing.T) {
		t.Parallel()
		// Eight chunks of 500 one-token words: 4000 tokens, over the budget.
		words := []string{"alpha", "bravo", "delta", "gamma", "kappa", "omega", "sigma", "theta"}
		parts := make([]string, 0, len(words))
		for _, word := range words {
			parts = append(parts, paragraph(word, 500))
		}
		answers := []string{"M1", "M2", "M3", "M4", "M5", "M6", "M7", "M8", "FINAL"}
		provider := startSummaryProvider(t, answers...)
		output, err := runSummaryV2(t, parameters, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
			{JSON: map[string]any{"body": strings.Join(parts, "\n\n")}},
		}})
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		calls := provider.calls()
		if len(calls) != 9 {
			t.Fatalf("calls = %d, want eight map calls and one combine", len(calls))
		}
		for index, part := range parts {
			if calls[index] != "MAP "+part {
				t.Errorf("map call %d = %.40q…, want chunk %d alone", index+1, calls[index], index+1)
			}
		}
		if calls[8] != "COMBINE M1\n\nM2\n\nM3\n\nM4\n\nM5\n\nM6\n\nM7\n\nM8" {
			t.Errorf("combine call = %q, want the eight summaries a blank line apart", calls[8])
		}
		if summaryOf(t, output[0][0], nodes.SummaryOutputResponse) != "FINAL" {
			t.Fatalf("output = %#v", output[0][0].JSON)
		}
	})
}

// Map-reduce collapses summaries that still do not fit: it packs consecutive
// summaries into groups that fit the combine budget and combines each group in
// one call, round after round, until the rest fits one combine.
func TestSummarizationV2MapReduceCollapsesInGroups(t *testing.T) {
	t.Parallel()

	// Eight chunks of 500 tokens (4000, over the 3000 budget) and a model
	// that answers every call with 1000 tokens of a word of its own: two
	// summaries fit one combine prompt, three do not.
	words := []string{"alpha", "bravo", "delta", "gamma", "kappa", "omega", "sigma", "theta"}
	chunks := make([]string, 0, len(words))
	for _, word := range words {
		chunks = append(chunks, paragraph(word, 500))
	}
	answers := make([]string, 15)
	for index := range answers {
		answers[index] = paragraph("s"+string(rune('a'+index)), 1000)
	}
	provider := startSummaryProvider(t, answers...)
	output, err := runSummaryV2(t, map[string]any{
		"mapPrompt": "MAP {text}", "combinePrompt": "COMBINE {text}",
		"chunkSize": float64(4000), "chunkOverlap": float64(0),
	}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"body": strings.Join(chunks, "\n\n")}},
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := provider.calls()
	// 8 map calls, a first collapse of 8 summaries into 4 groups, a second
	// of 4 into 2, and the combine of the last 2.
	if len(calls) != 8+4+2+1 {
		t.Fatalf("calls = %d, want 8 map calls, two collapse rounds of 4 and 2 calls, and one combine", len(calls))
	}
	for index, chunk := range chunks {
		if calls[index] != "MAP "+chunk {
			t.Errorf("map call %d = %.40q…, want chunk %d alone", index+1, calls[index], index+1)
		}
	}
	pair := func(first, second int) string { return "COMBINE " + answers[first] + "\n\n" + answers[second] }
	want := map[int]string{
		8: pair(0, 1), 9: pair(2, 3), 10: pair(4, 5), 11: pair(6, 7), // first round: the map summaries in pairs
		12: pair(8, 9), 13: pair(10, 11), // second round: the first round's summaries in pairs
		14: pair(12, 13), // the combine
	}
	for index, prompt := range want {
		if calls[index] != prompt {
			t.Errorf("call %d = %.60q…, want %.60q…", index+1, calls[index], prompt)
		}
	}
	if summaryOf(t, output[0][0], nodes.SummaryOutputResponse) != answers[14] {
		t.Fatalf("output = %.60q…, want the combine's answer", fmt.Sprint(output[0][0].JSON))
	}
}

// When no grouping would leave fewer parts (every summary too long to share a
// combine prompt), map-reduce stops collapsing and sends the combine as it is,
// rather than summarizing the same parts again.
func TestSummarizationV2MapReduceStopsWhenNothingShrinks(t *testing.T) {
	t.Parallel()

	// Two chunks of 2000 tokens, and a model that answers every map call
	// with the chunk itself: two summaries never fit one combine prompt.
	chunk := paragraph("alpha", 2000)
	provider := startSummaryProvider(t, chunk, chunk, "done")
	output, err := runSummaryV2(t, map[string]any{
		"mapPrompt": "MAP {text}", "combinePrompt": "COMBINE {text}",
		"chunkSize": float64(12000), "chunkOverlap": float64(0),
	}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"body": chunk + "\n\n" + chunk}},
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := provider.calls()
	if len(calls) != 2+1 {
		t.Fatalf("calls = %d, want two map calls and the combine, with no collapse round", len(calls))
	}
	if calls[2] != "COMBINE "+chunk+"\n\n"+chunk {
		t.Errorf("combine call = %.60q…, want both summaries", calls[2])
	}
	if summaryOf(t, output[0][0], nodes.SummaryOutputResponse) != "done" {
		t.Fatalf("output = %#v", output[0][0].JSON)
	}
}

// An item that splits into more chunks than the bound fails before any call,
// and says what to change.
func TestSummarizationV2RefusesMoreChunksThanItsBound(t *testing.T) {
	t.Parallel()

	provider := startSummaryProvider(t)
	text := paragraph("alpha", 100) + "\n\n" + paragraph("bravo", 100) + "\n\n" + paragraph("charlie", 100)
	_, err := runSummaryV2(t, map[string]any{
		"chunkSize": float64(1000), "chunkOverlap": float64(0),
		"options": map[string]any{"maxChunks": float64(2)},
	}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"body": "short"}},
		{JSON: map[string]any{"body": text}},
	}})
	if err == nil || !strings.Contains(err.Error(), "item 2 splits into 3 chunks, more than the 2") ||
		!strings.Contains(err.Error(), "Max chunks") {
		t.Fatalf("Execute() = %v, want the second item's chunk count refused", err)
	}
	// The first item ran (one combine); the second made no call at all.
	if calls := provider.calls(); len(calls) != 1 {
		t.Fatalf("calls = %d, want only the first item's", len(calls))
	}
}

// No items means no summaries and no calls; an item with no text is refused.
func TestSummarizationV2EmptyInput(t *testing.T) {
	t.Parallel()

	provider := startSummaryProvider(t)
	output, err := runSummaryV2(t, map[string]any{}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output) != 1 || len(output[0]) != 0 || len(provider.calls()) != 0 {
		t.Fatalf("output = %#v, calls = %d, want nothing", output, len(provider.calls()))
	}
	_, err = runSummaryV2(t, map[string]any{}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"count": float64(3), "flag": true, "blank": "   "}},
	}})
	if err == nil || !strings.Contains(err.Error(), "item 1 has no text to summarize") {
		t.Fatalf("Execute() = %v, want the empty item refused", err)
	}
	if len(provider.calls()) != 0 {
		t.Fatalf("calls = %d, want none", len(provider.calls()))
	}
	// A document port with nothing on it is no items either, as no items on
	// main is: the loader had nothing to read (the runner hands the chain an
	// empty port when the loader's upstream delivered no items).
	output, err = runSummaryV2(t, map[string]any{"operationMode": nodes.SummaryInputDocuments}, provider.server.URL,
		engine.Request{}, workflow.NodeInput{"document": {}})
	if err != nil || len(output[0]) != 0 || len(provider.calls()) != 0 {
		t.Fatalf("documents: output = %#v, err = %v, calls = %d, want nothing", output, err, len(provider.calls()))
	}
}

// With no text named, every text value of the item is a document of its own,
// in key order; a named text replaces them. Each item is its own summary.
func TestSummarizationV2ReadsTheWholeItemOrTheNamedText(t *testing.T) {
	t.Parallel()

	provider := startSummaryProvider(t, "one", "two", "three")
	items := []workflow.Item{
		{JSON: map[string]any{"b": "second", "a": "first", "n": float64(3), "nested": map[string]any{"c": []any{"third", "fourth"}}}},
		{JSON: map[string]any{"a": "fifth", "title": "only this"}},
	}
	output, err := runSummaryV2(t, map[string]any{
		"summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": "[{text}]",
	}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": items})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := provider.calls()
	if len(calls) != 2 || calls[0] != "[first\n\nsecond\n\nthird\n\nfourth]" || calls[1] != "[fifth\n\nonly this]" {
		t.Fatalf("calls = %q, want each item's text values in key order", calls)
	}
	if len(output[0]) != 2 || summaryOf(t, output[0][1], nodes.SummaryOutputResponse) != "two" {
		t.Fatalf("output = %#v, want one summary per item", output[0])
	}

	named := startSummaryProvider(t, "x")
	_, err = runSummaryV2(t, map[string]any{
		"summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": "[{text}]",
		"textToSummarize": map[string]any{"mode": "expression", "value": "{{ $json.title }}"},
	}, named.server.URL, engine.Request{}, workflow.NodeInput{"main": items[1:]})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := named.calls(); len(calls) != 1 || calls[0] != "[only this]" {
		t.Fatalf("calls = %q, want the named text alone", calls)
	}

	// A named text that resolves to nothing is refused by name. Reading the
	// whole item in its place sent the model every string the item held —
	// ids and email addresses included — and the run succeeded. Run one item
	// at a time under continue-on-error, as here with the third, the item is
	// named by its place in the whole input (Request.ItemOffset).
	for name, value := range map[string]any{"missing": "{{ $json.body }}", "blank": "{{ '   ' }}"} {
		blank := startSummaryProvider(t, "never")
		_, err = runSummaryV2(t, map[string]any{
			"summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": "[{text}]",
			"textToSummarize": map[string]any{"mode": "expression", "value": value},
		}, blank.server.URL, engine.Request{ItemOffset: 2}, workflow.NodeInput{"main": {
			{JSON: map[string]any{"id": "cus_81", "email": "budi@example.com"}},
		}})
		if err == nil || !strings.Contains(err.Error(), "item 3") || !strings.Contains(err.Error(), "textToSummarize is set but resolved to no text") {
			t.Errorf("%s: Execute() = %v, want the set but empty textToSummarize named", name, err)
		}
		if calls := blank.calls(); len(calls) != 0 {
			t.Errorf("%s: calls = %q, want none: the item's other fields are not the text", name, calls)
		}
	}
}

// Advanced chunking splits with the Text Splitter on the port, and with none
// connected leaves each text whole.
func TestSummarizationV2SplitsWithTheConnectedSplitter(t *testing.T) {
	t.Parallel()

	parameters := map[string]any{
		"chunkingMode": nodes.SummaryChunkingAdvanced, "summarizationMethod": nodes.SummaryMethodRefine,
		"initialPrompt": "<{text}>", "refinePrompt": "{existing_answer}+<{text}>",
	}
	splitter := workflow.Item{JSON: map[string]any{"$ai": map[string]any{
		"kind": "textSplitter", "strategy": "character", "separator": "|", "chunkSize": 5, "chunkOverlap": 0,
	}}}
	provider := startSummaryProvider(t, "A", "AB", "ABC")
	_, err := runSummaryV2(t, parameters, provider.server.URL, engine.Request{}, workflow.NodeInput{
		"main":     {{JSON: map[string]any{"body": "aaaa|bbbb|cccc"}}},
		"splitter": {splitter},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := provider.calls(); len(calls) != 3 || calls[0] != "<aaaa>" || calls[1] != "A+<bbbb>" || calls[2] != "AB+<cccc>" {
		t.Fatalf("calls = %q, want the splitter's three chunks refined in order", calls)
	}

	unsplit := startSummaryProvider(t, "whole")
	long := paragraph("alpha", 500)
	_, err = runSummaryV2(t, parameters, unsplit.server.URL, engine.Request{}, workflow.NodeInput{
		"main": {{JSON: map[string]any{"body": long}}},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := unsplit.calls(); len(calls) != 1 || calls[0] != "<"+long+">" {
		t.Fatalf("calls = %d, want the text whole with no splitter connected", len(calls))
	}
}

// In document-loader mode the loader's documents are summarized per item they
// came from, and each summary keeps that item's lineage.
func TestSummarizationV2SummarizesTheLoadersDocumentsPerItem(t *testing.T) {
	t.Parallel()

	origin := func(index int) *workflow.PairedItem {
		return &workflow.PairedItem{SourceNodeID: "upstream", SourcePort: "main", ItemIndex: index,
			From: []workflow.ItemRef{{NodeID: "upstream", Port: "main", Index: index}}}
	}
	document := func(text string, from int) workflow.Item {
		return workflow.Item{JSON: map[string]any{"pageContent": text, "text": text, "metadata": map[string]any{}}, Paired: origin(from)}
	}
	provider := startSummaryProvider(t, "first item", "second item")
	output, err := runSummaryV2(t, map[string]any{
		"operationMode": nodes.SummaryInputDocuments, "summarizationMethod": nodes.SummaryMethodStuff,
		"stuffPrompt": "{text}", "outputKey": nodes.SummaryOutputOutput,
	}, provider.server.URL, engine.Request{}, workflow.NodeInput{"document": {
		document("chunk one", 0), document("chunk two", 0), document("other", 1),
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := provider.calls(); len(calls) != 2 || calls[0] != "chunk one\n\nchunk two" || calls[1] != "other" {
		t.Fatalf("calls = %q, want one summary per source item", calls)
	}
	if len(output[0]) != 2 || summaryOf(t, output[0][1], nodes.SummaryOutputOutput) != "second item" {
		t.Fatalf("output = %#v, want two summaries under output.output_text", output[0])
	}
	if paired := output[0][1].Paired; paired == nil || paired.ItemIndex != 1 || len(paired.From) != 1 || paired.From[0].Index != 1 {
		t.Fatalf("second summary lineage = %#v, want the item its documents came from", paired)
	}
}

// Each summary's calls are filed under its own item in the call log.
func TestSummarizationV2FilesItsCallsUnderEachItem(t *testing.T) {
	t.Parallel()

	provider := startSummaryProvider(t, "a", "b")
	var logged loggedEvents
	_, err := runSummaryV2(t, map[string]any{"summarizationMethod": nodes.SummaryMethodStuff}, provider.server.URL,
		engine.Request{Events: logged.sink}, workflow.NodeInput{"main": {
			{JSON: map[string]any{"body": "Budi paid invoice 1001."}},
			{JSON: map[string]any{"body": "Sari asked about exports."}},
		}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	assertAnswerCalls(t, logged.log(t), "gpt-test", 2)
	calls := provider.calls()
	if want := strings.Replace(nodes.DefaultSummaryPrompt, "{text}", "Budi paid invoice 1001.", 1); calls[0] != want {
		t.Fatalf("prompt = %q, want the default prompt filled", calls[0])
	}
}

// Placeholders are filled once: a doubled brace is a literal brace, and text
// that itself reads "{text}" is sent as written.
func TestSummarizationV2FillsPlaceholdersOnce(t *testing.T) {
	t.Parallel()

	provider := startSummaryProvider(t, "ok")
	_, err := runSummaryV2(t, map[string]any{
		"summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": `{{"json": true}} {{text}} {text} {unknown}`,
	}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"body": "literal {text} and {existing_answer}"}},
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := provider.calls(); calls[0] != `{"json": true} {text} literal {text} and {existing_answer} {unknown}` {
		t.Fatalf("prompt = %q", calls[0])
	}
}

// The definition refuses settings that would not run, and declares the ports
// each mode reads.
func TestSummarizationV2ValidatesAndDeclaresItsPorts(t *testing.T) {
	t.Parallel()

	definition, found := aiRegistry(t).Lookup(nodes.ChainSummarizationNodeType, nodes.ChainSummarizationV2Version)
	if !found {
		t.Fatal("version 2 is not registered")
	}
	refused := []struct {
		parameters map[string]any
		needle     string
	}{
		{map[string]any{"summarizationMethod": "telepathic"}, "summarizationMethod"},
		{map[string]any{"operationMode": "nodeInputMarkdown"}, "operationMode"},
		{map[string]any{"outputKey": "text"}, "outputKey"},
		{map[string]any{"chunkSize": float64(100), "chunkOverlap": float64(100)}, "smaller than chunkSize"},
		{map[string]any{"chunkSize": float64(0)}, "chunkSize"},
		{map[string]any{"options": map[string]any{"maxChunks": float64(5000)}}, "maxChunks"},
		{map[string]any{"mapPrompt": "Summarize this."}, "{text}"},
		{map[string]any{"refinePrompt": "Refine {text}."}, "{existing_answer}"},
		{map[string]any{"stuffPrompt": "Escaped {{text}} only."}, "{text}"},
	}
	for _, test := range refused {
		err := definition.Validate(workflow.Node{Parameters: test.parameters})
		if err == nil || !strings.Contains(err.Error(), test.needle) {
			t.Errorf("Validate(%v) = %v, want it refused naming %q", test.parameters, err, test.needle)
		}
	}
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{
		"mapPrompt":    map[string]any{"mode": "expression", "value": "{{ $json.prompt }}"},
		"refinePrompt": "", "chunkSize": float64(500), "chunkOverlap": float64(50),
	}}); err != nil {
		t.Errorf("Validate() = %v, want an expression and an empty prompt accepted", err)
	}

	names := func(ports []workflow.Port) string {
		list := make([]string, 0, len(ports))
		for _, port := range ports {
			list = append(list, fmt.Sprintf("%s:%s:%t", port.Name, port.Kind, port.Required))
		}
		return strings.Join(list, ",")
	}
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{}, "main:main:false,model:ai_languageModel:true"},
		{map[string]any{"chunkingMode": "advanced"}, "main:main:false,model:ai_languageModel:true,splitter:ai_textSplitter:false"},
		{map[string]any{"operationMode": "documentLoader"}, "model:ai_languageModel:true,document:ai_document:true"},
		{map[string]any{"operationMode": "nodeInputBinary"}, "main:main:false,model:ai_languageModel:true"},
		{map[string]any{"operationMode": "nodeInputBinary", "chunkingMode": "advanced"}, "main:main:false,model:ai_languageModel:true,splitter:ai_textSplitter:false"},
	} {
		inputs, _ := definition.PortsFor(test.parameters, nodes.ChainSummarizationV2Version)
		if got := names(inputs); got != test.want {
			t.Errorf("ports for %v = %s, want %s", test.parameters, got, test.want)
		}
	}
}

// The document-loader shape through the runner: two items go into the
// loader, its splitter cuts each into chunks, and the chain writes one
// summary per item from that item's chunks alone.
func TestSummarizationV2SummarizesEachLoadedItemThroughTheRunner(t *testing.T) {
	t.Parallel()

	provider := startSummaryProvider(t, "first", "second")
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_summary", Name: "wf_summary", Settings: map[string]any{},
		Nodes: []workflow.Node{
			{ID: "trigger", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "split", Name: "Split Out", Type: nodes.SplitOutNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"fieldToSplitOut": "notes"}},
			{ID: "loader", Name: "Default Data Loader", Type: nodes.DocumentLoaderNodeType, TypeVersion: workflow.V(1)},
			{ID: "splitter", Name: "Character Splitter", Type: nodes.CharacterTextSplitterNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"separator": "|", "chunkSize": float64(5), "chunkOverlap": float64(0)}},
			{ID: "model", Name: "Chat Model", Type: nodes.ChatModelNodeType, TypeVersion: workflow.V(1),
				Parameters:  map[string]any{"model": "gpt-test", "baseUrl": provider.server.URL, "stream": false},
				Credentials: map[string]string{"httpBearerAuth": "cred-key"}},
			{ID: "chain", Name: "Summarize", Type: nodes.ChainSummarizationNodeType, TypeVersion: nodes.ChainSummarizationV2Version,
				Parameters: map[string]any{
					"operationMode": nodes.SummaryInputDocuments, "summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": "{text}",
				}},
		},
		Connections: []workflow.Connection{
			ragEdge("c1", workflow.ConnectionMain, "trigger", "main", "split", "main"),
			ragEdge("c2", workflow.ConnectionMain, "split", "main", "loader", "main"),
			ragEdge("c3", workflow.ConnectionTextSplitter, "splitter", "splitter", "loader", "splitter"),
			ragEdge("c4", workflow.ConnectionDocument, "loader", "document", "chain", "document"),
			ragEdge("c5", workflow.ConnectionLanguageModel, "model", "model", "chain", "model"),
		},
	}
	ir, err := workflow.Compile(document, aiRegistry(t))
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, answerToolPolicy(t, provider.server.URL), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{"notes": []any{
			map[string]any{"text": "aaaa|bbbb"},
			map[string]any{"text": "cccc|dddd|eeee"},
		}}},
		Credentials: answerToolCredentials(),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if calls := provider.calls(); len(calls) != 2 || calls[0] != "aaaa\n\nbbbb" || calls[1] != "cccc\n\ndddd\n\neeee" {
		t.Fatalf("calls = %q, want one summary per loaded item, from its own chunks", calls)
	}
	output := result.Output["chain"]
	if len(output) != 1 || len(output[0]) != 2 || summaryOf(t, output[0][1], nodes.SummaryOutputResponse) != "second" {
		t.Fatalf("chain output = %#v, want two summaries", output)
	}
}

// Every method writes the summary twice under the output key, as `text` and as
// `output_text`: LangChain's stuff and map-reduce chains answer `text` and its
// refine chain `output_text`, and n8n templates downstream read whichever the
// method they were built with answered.
func TestSummarizationV2WritesTextAndOutputText(t *testing.T) {
	t.Parallel()

	for _, method := range []string{nodes.SummaryMethodMapReduce, nodes.SummaryMethodRefine, nodes.SummaryMethodStuff} {
		for _, key := range []string{nodes.SummaryOutputResponse, nodes.SummaryOutputOutput} {
			provider := startSummaryProvider(t, "The gist.")
			output, err := runSummaryV2(t, map[string]any{"summarizationMethod": method, "outputKey": key},
				provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {
					{JSON: map[string]any{"body": "Budi paid invoice 1001 on Monday."}},
				}})
			if err != nil {
				t.Fatalf("%s/%s: Execute() error = %v", method, key, err)
			}
			want := map[string]any{key: map[string]any{"text": "The gist.", "output_text": "The gist.", "finishReason": "stop"}}
			if got := output[0][0].JSON; fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("%s/%s: output = %#v, want %#v", method, key, got, want)
			}
		}
	}
}

// In document-loader mode an item whose documents are all blank is refused,
// as an item with no text is on main, rather than dropped from the output.
func TestSummarizationV2RefusesALoadedItemWithNoText(t *testing.T) {
	t.Parallel()

	origin := func(index int) *workflow.PairedItem {
		return &workflow.PairedItem{SourceNodeID: "upstream", SourcePort: "main", ItemIndex: index}
	}
	document := func(text string, from int) workflow.Item {
		return workflow.Item{JSON: map[string]any{"pageContent": text, "text": text, "metadata": map[string]any{}}, Paired: origin(from)}
	}
	parameters := map[string]any{"operationMode": nodes.SummaryInputDocuments, "summarizationMethod": nodes.SummaryMethodStuff}

	provider := startSummaryProvider(t, "first")
	_, err := runSummaryV2(t, parameters, provider.server.URL, engine.Request{}, workflow.NodeInput{"document": {
		document("chunk one", 0), document("   ", 1), document("", 1),
	}})
	if err == nil || !strings.Contains(err.Error(), "item 2 has no text to summarize") ||
		!strings.Contains(err.Error(), "loader") {
		t.Fatalf("Execute() = %v, want the second loaded item refused for having no text", err)
	}
	if calls := provider.calls(); len(calls) != 1 {
		t.Fatalf("calls = %d, want only the first item's", len(calls))
	}

	// A blank chunk beside text is no reason to refuse: the text is summarized.
	mixed := startSummaryProvider(t, "ok")
	output, err := runSummaryV2(t, parameters, mixed.server.URL, engine.Request{}, workflow.NodeInput{"document": {
		document("chunk one", 0), document("  ", 0),
	}})
	if err != nil || len(output[0]) != 1 {
		t.Fatalf("Execute() = %#v, %v, want one summary", output, err)
	}
}

// Binary input summarizes the file each item carries: a PDF's text layer, a
// text file as it is, from the binary property Options names or the item's
// only file, split by the chain's own sizes. One summary per item.
func TestSummarizationV2SummarizesEachItemsFile(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	pdfRef, err := store.Put("report.pdf", "application/pdf", bytes.NewReader(minimalPDF("QuarterlyRevenueGrew")))
	if err != nil {
		t.Fatalf("Put pdf = %v", err)
	}
	notes, err := store.Put("notes.md", "", strings.NewReader("first paragraph\n\nsecond paragraph"))
	if err != nil {
		t.Fatalf("Put notes = %v", err)
	}
	provider := startSummaryProvider(t, "pdf summary")
	output, err := runSummaryV2(t, map[string]any{
		"operationMode": nodes.SummaryInputBinary, "summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": "[{text}]",
		"options": map[string]any{"binaryDataKey": "file"},
		// A JSON-mode field left behind is neither read nor resolved.
		"textToSummarize": map[string]any{"mode": "expression", "value": "{{ $json.missing.deeper }}"},
	}, provider.server.URL, engine.Request{Binaries: store}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"ignored": "json text"}, Binary: map[string]workflow.BinaryRef{"file": pdfRef, "other": notes}},
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := provider.calls(); len(calls) != 1 || !strings.Contains(calls[0], "QuarterlyRevenueGrew") || strings.Contains(calls[0], "json text") {
		t.Fatalf("calls = %q, want the PDF's text, not the item's JSON", calls)
	}
	if len(output[0]) != 1 || summaryOf(t, output[0][0], nodes.SummaryOutputResponse) != "pdf summary" {
		t.Fatalf("output = %#v, want the PDF's summary", output[0])
	}

	// Left at data, an item with no file there and one file elsewhere is
	// read from that file; a file that came with no media type is read by
	// its name, or as a PDF by its first bytes; and a media type wins over
	// a name.
	untypedPDF, err := store.Put("", "", bytes.NewReader(minimalPDF("SniffedByItsHeader")))
	if err != nil {
		t.Fatalf("Put untyped pdf = %v", err)
	}
	mislabelled, err := store.Put("readme.pdf", "text/plain", strings.NewReader("plain words despite the name"))
	if err != nil {
		t.Fatalf("Put mislabelled = %v", err)
	}
	fallback := startSummaryProvider(t, "a", "b", "c")
	output, err = runSummaryV2(t, map[string]any{
		"operationMode": nodes.SummaryInputBinary, "summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": "[{text}]",
	}, fallback.server.URL, engine.Request{Binaries: store}, workflow.NodeInput{"main": {
		{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"attachment": notes}},
		{Binary: map[string]workflow.BinaryRef{"data": untypedPDF}},
		{Binary: map[string]workflow.BinaryRef{"data": mislabelled}},
	}})
	if err != nil {
		t.Fatalf("Execute(fallback) error = %v", err)
	}
	calls := fallback.calls()
	if len(calls) != 3 || calls[0] != "[first paragraph\n\nsecond paragraph]" || !strings.Contains(calls[1], "SniffedByItsHeader") ||
		calls[2] != "[plain words despite the name]" {
		t.Fatalf("calls = %q, want the Markdown file, the sniffed PDF and the text file", calls)
	}
	if len(output[0]) != 3 {
		t.Fatalf("output = %#v, want one summary per item", output[0])
	}
}

// A file is only read once there is memory for it. While the model answers, which may
// take long, only its text is there and counted, and that is given back as well.
func TestSummarizationV2AsksForTheFilesItReads(t *testing.T) {
	const size = 1 << 19
	store := binaryStore(t)
	model := drain(t, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	words := strings.Repeat("some text ", size/10+1)[:size]
	for name, test := range map[string]struct {
		contents, mediaType string
		waiting             int64
	}{
		"text": {words, "text/plain", 2 * size},
		"pdf":  {string(paddedPDF(words[:1000], size)), "application/pdf", 2 * 1000},
	} {
		reference, err := store.Put("file", test.mediaType, strings.NewReader(test.contents))
		if err != nil {
			t.Fatal(err)
		}
		item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
		for room, refused := range map[int64]bool{3*reference.Size - 1: true, 5 * reference.Size: false} {
			account := runmemory.New(room, false).Account()
			ctx, _ := runmemory.Begin(t.Context(), account)
			var waiting []int64
			look := func() { waiting = append(waiting, account.Data()) }
			whileWaiting.Store(&look)
			_, err := runSummaryV2In(t, ctx, map[string]any{
				"operationMode": nodes.SummaryInputBinary, "summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": "[{text}]",
				"chunkSize": float64(100_000), "chunkOverlap": float64(0),
			}, model.URL, engine.Request{Binaries: store}, workflow.NodeInput{"main": {item, item, item}})
			whileWaiting.Store(nil)
			if runmemory.Refused(err) != refused || !refused && err != nil || account.Data() != 0 {
				t.Errorf("%s, with room for %d: %v, and %d bytes are not given back", name, room, err, account.Data())
			}
			if !refused && (len(waiting) != 3 || slices.Max(waiting) > test.waiting+100 || slices.Min(waiting) < test.waiting-100) {
				t.Errorf("%s: %d bytes are held while the model answers, want %d for each of three files", name, waiting, test.waiting)
			}
			account.Close()
		}
	}
}

// A small PDF may hold much text. That is asked for as it is read, and while the model
// answers it is counted twice, for the text and its parts.
func TestSummarizationV2AsksForTheTextOfASmallPDF(t *testing.T) {
	const letters = 2 << 20
	store := binaryStore(t)
	model := drain(t, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	reference, err := store.Put("file", "application/pdf",
		bytes.NewReader(nodes.PackedPDF("BT /F 1 Tf "+strings.Repeat("(some text of 16.) Tj ", letters/16))))
	if err != nil {
		t.Fatal(err)
	}
	if reference.Size > letters/100 {
		t.Fatalf("the PDF is %d bytes long", reference.Size)
	}
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}
	for room, refused := range map[int64]bool{letters: true, 8 * letters: false} {
		account := runmemory.New(room, false).Account()
		ctx, _ := runmemory.Begin(t.Context(), account)
		var waiting []int64
		look := func() { waiting = append(waiting, account.Data()) }
		whileWaiting.Store(&look)
		_, err := runSummaryV2In(t, ctx, map[string]any{
			"operationMode": nodes.SummaryInputBinary, "summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": "[{text}]",
			"chunkSize": float64(100_000), "chunkOverlap": float64(0),
		}, model.URL, engine.Request{Binaries: store}, workflow.NodeInput{"main": {item, item, item}})
		whileWaiting.Store(nil)
		if runmemory.Refused(err) != refused || !refused && err != nil || account.Data() != 0 {
			t.Errorf("with room for %d: %v, and %d bytes are not given back", room, err, account.Data())
		}
		if !refused && !slices.Equal(waiting, []int64{2 * letters, 2 * letters, 2 * letters}) {
			t.Errorf("%d bytes are held while the model answers, want %d for each of three files", waiting, 2*letters)
		}
		account.Close()
	}
}

// What binary input cannot read is refused by name before any model call: an
// item with no file where the option points, a file with no text, a file of a
// kind it has no text reader for, and a file that is not text.
func TestSummarizationV2RefusesAFileItCannotRead(t *testing.T) {
	t.Parallel()

	store := binaryStore(t)
	image, err := store.Put("photo.png", "image/png", bytes.NewReader([]byte{0x89, 'P', 'N', 'G'}))
	if err != nil {
		t.Fatalf("Put png = %v", err)
	}
	broken, err := store.Put("data.csv", "text/csv", bytes.NewReader([]byte{0xff, 0xfe, 0xfd}))
	if err != nil {
		t.Fatalf("Put csv = %v", err)
	}
	blank, err := store.Put("empty.txt", "text/plain", strings.NewReader(" \n\t "))
	if err != nil {
		t.Fatalf("Put blank = %v", err)
	}
	named, err := store.Put("notes.txt", "text/plain", strings.NewReader("words"))
	if err != nil {
		t.Fatalf("Put named = %v", err)
	}
	for name, test := range map[string]struct {
		item    workflow.Item
		needle  string
		options map[string]any
	}{
		// A property someone named is not guessed at, even when the item
		// has one file elsewhere.
		"a named property the item lacks": {workflow.Item{Binary: map[string]workflow.BinaryRef{"attachment": named}},
			`binary property "report"`, map[string]any{"binaryDataKey": "report"}},
		"no file in the property": {workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"a": image, "b": broken}}, `binary property "data"`, nil},
		// A file with no text is refused, not replaced by the item's JSON.
		"a blank file beside JSON text": {workflow.Item{JSON: map[string]any{"fileName": "empty.txt", "secret": "json text"},
			Binary: map[string]workflow.BinaryRef{"data": blank}}, "holds none", nil},
		"no file at all":           {workflow.Item{JSON: map[string]any{"text": "plain"}}, `binary property "data"`, nil},
		"an image":                 {workflow.Item{Binary: map[string]workflow.BinaryRef{"data": image}}, "image/png", nil},
		"bytes that are not UTF-8": {workflow.Item{Binary: map[string]workflow.BinaryRef{"data": broken}}, "not valid UTF-8", nil},
	} {
		provider := startSummaryProvider(t, "never")
		_, err := runSummaryV2(t, map[string]any{"operationMode": nodes.SummaryInputBinary, "options": test.options},
			provider.server.URL, engine.Request{Binaries: store}, workflow.NodeInput{"main": {test.item}})
		if err == nil || !strings.Contains(err.Error(), test.needle) {
			t.Errorf("%s: err = %v, want it to name %q", name, err, test.needle)
		}
		if calls := provider.calls(); len(calls) != 0 {
			t.Errorf("%s: %d model calls, want none", name, len(calls))
		}
	}
}

// A prompt made by an expression can hold the text itself, and n8n sends it as
// it is. The step failed for want of {text}.
func TestSummarizationV2SendsAPromptThatHoldsTheText(t *testing.T) {
	t.Parallel()

	provider := startSummaryProvider(t, "one")
	_, err := runSummaryV2(t, map[string]any{
		"summarizationMethod": nodes.SummaryMethodStuff, "stuffPrompt": map[string]any{"mode": "expression", "value": "Sum up: {{ $json.mail }}"},
	}, provider.server.URL, engine.Request{}, workflow.NodeInput{"main": {{JSON: map[string]any{"mail": "hello"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if calls := provider.calls(); len(calls) != 1 || calls[0] != "Sum up: hello" {
		t.Errorf("calls = %q", calls)
	}
}
