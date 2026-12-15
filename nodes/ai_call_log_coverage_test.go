package nodes_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// These tests stand beside TestAnAgentsCallLogIsKeptOnItsNodeRunWithoutTheSecretsItSaw,
// which covers the agent: the five root chains and the provider app node make
// their model calls through other code, and kept no log until FEAT-vdkkjx, so
// usage metering — which counts tokens from the log — never saw them.

// loggedEvents is an event sink that keeps every event, and the call log the
// runner would fold from them.
type loggedEvents struct {
	events []engine.NodeEvent
}

func (logged *loggedEvents) sink(event engine.NodeEvent) {
	logged.events = append(logged.events, event)
}

// log folds the call-log entries the ai.* events carried, as the runner does.
func (logged *loggedEvents) log(t *testing.T) ai.CallLog {
	t.Helper()
	var log ai.CallLog
	for _, event := range logged.events {
		if !strings.HasPrefix(event.Name, "ai.") {
			continue
		}
		var detail struct {
			Call   *ai.CallEntry  `json:"call"`
			Nested []ai.CallEntry `json:"nested"`
		}
		if err := json.Unmarshal(event.Detail, &detail); err != nil {
			t.Fatalf("decode %s event: %v", event.Name, err)
		}
		if detail.Call != nil {
			log.Apply(*detail.Call)
		}
		for _, nested := range detail.Nested {
			log.Apply(nested)
		}
	}
	return log
}

// answerWithUsage is a fake provider that answers every call with one fixed
// content string and the token counts 11 in, 4 out.
func answerWithUsage(t *testing.T, content string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":` + jsonEscape(content) +
			`},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":4,"total_tokens":15}}`))
	}))
	t.Cleanup(server.Close)
	return server
}

// assertAnswerCalls checks a log holds one completed answer call per item, in
// item order, each with its own id and the provider's token counts.
func assertAnswerCalls(t *testing.T, log ai.CallLog, model string, items int) {
	t.Helper()
	if len(log.Entries) != items {
		t.Fatalf("call log has %d entries, want one model call per item (%d): %+v", len(log.Entries), items, log.Entries)
	}
	seen := map[string]bool{}
	for index, entry := range log.Entries {
		if entry.Kind != ai.CallModel || entry.Name != model || entry.Status != ai.CallCompleted || entry.ParentID != "" {
			t.Errorf("entry %d = %+v, want a completed top-level call to %s", index, entry, model)
		}
		if entry.Item != index || entry.Purpose != ai.CallAnswer || entry.Iteration != 1 {
			t.Errorf("entry %d is item %d, purpose %q, iteration %d; want item %d's answer on attempt 1",
				index, entry.Item, entry.Purpose, entry.Iteration, index)
		}
		if entry.Usage == nil || entry.Usage.PromptTokens != 11 || entry.Usage.CompletionTokens != 4 || entry.Usage.TotalTokens != 15 {
			t.Errorf("entry %d usage = %+v, want the provider's counts", index, entry.Usage)
		}
		if len(entry.Messages) == 0 || entry.Response == nil || entry.DurationMs == nil {
			t.Errorf("entry %d = %+v, want its messages, response and duration", index, entry)
		}
		if seen[entry.ID] {
			t.Errorf("entry %d repeats id %q", index, entry.ID)
		}
		seen[entry.ID] = true
	}
}

// TestEveryRootChainKeepsItsModelCallsInTheCallLog is AC1 of FEAT-vdkkjx: each
// of the five chains records the call it makes for each item, with the
// provider's token counts, under the item it was made for.
func TestEveryRootChainKeepsItsModelCallsInTheCallLog(t *testing.T) {
	t.Parallel()

	items := []workflow.Item{
		{JSON: map[string]any{"chatInput": "Budi paid invoice 1001 and loved it.", "ticket": "Where is my refund?"}},
		{JSON: map[string]any{"chatInput": "Sari asked how exports work.", "ticket": "How do exports work?"}},
	}
	for _, chain := range []struct {
		name       string
		nodeType   string
		parameters map[string]any
		answer     string
	}{
		{"information extractor", nodes.InformationExtractorNodeType, map[string]any{
			"attributes": map[string]any{"values": []any{map[string]any{"name": "fullName", "type": "string"}}},
		}, `{"fullName":"Budi"}`},
		{"text classifier", nodes.TextClassifierNodeType, classifierParameters(nil), `{"classification":"question"}`},
		{"summarization, each item", nodes.ChainSummarizationNodeType, map[string]any{
			"operationMode": nodes.SummaryModePerItem,
		}, "Short."},
		{"question and answer", nodes.ChainRetrievalQaNodeType, nil, "From Settings."},
		{"sentiment analysis", nodes.SentimentAnalysisNodeType, nil, `{"sentiment":"positive","score":0.8}`},
	} {
		t.Run(chain.name, func(t *testing.T) {
			t.Parallel()
			provider := answerWithUsage(t, chain.answer)
			var logged loggedEvents
			if _, err := runChainKindWith(t, chain.nodeType, chain.parameters, provider.URL,
				engine.Request{Credentials: bearerResolver(), Events: logged.sink}, items...); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			assertAnswerCalls(t, logged.log(t), "gpt-test", len(items))
		})
	}

	// The batch summary is one call for every item, filed under the first.
	provider := answerWithUsage(t, "Two notes.")
	var logged loggedEvents
	if _, err := runChainKindWith(t, nodes.ChainSummarizationNodeType, map[string]any{"operationMode": nodes.SummaryModeNode},
		provider.URL, engine.Request{Credentials: bearerResolver(), Events: logged.sink}, items...); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	assertAnswerCalls(t, logged.log(t), "gpt-test", 1)
}

// TestAChainsRepairIsLoggedApartFromItsAnswer is AC4 for a chain: the answer
// that broke the schema and the call that repaired it go to the same model for
// the same item, and each says which it was.
func TestAChainsRepairIsLoggedApartFromItsAnswer(t *testing.T) {
	t.Parallel()

	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		content := "Budi, 34"
		if calls > 1 {
			content = `{"fullName":"Budi"}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":` + jsonEscape(content) +
			`},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":23}}`))
	}))
	defer provider.Close()

	var logged loggedEvents
	if _, err := runChainKindWith(t, nodes.InformationExtractorNodeType, map[string]any{
		"text":       "Budi",
		"attributes": map[string]any{"values": []any{map[string]any{"name": "fullName", "type": "string"}}},
	}, provider.URL, engine.Request{Credentials: bearerResolver(), Events: logged.sink}, workflow.Item{JSON: map[string]any{}}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	log := logged.log(t)
	if len(log.Entries) != 2 {
		t.Fatalf("call log has %d entries, want the answer and its repair: %+v", len(log.Entries), log.Entries)
	}
	answer, repair := log.Entries[0], log.Entries[1]
	if answer.Name != repair.Name || answer.Item != repair.Item {
		t.Fatalf("answer %+v and repair %+v, want the same model and item: that is what has to be told apart", answer, repair)
	}
	if answer.Purpose != ai.CallAnswer || answer.Iteration != 1 || repair.Purpose != ai.CallRepair || repair.Iteration != 2 {
		t.Errorf("answer is %q/%d and repair is %q/%d, want answer/1 and repair/2",
			answer.Purpose, answer.Iteration, repair.Purpose, repair.Iteration)
	}
	// The repair lists only the ask to fix the answer: the rejected answer is
	// the answer call's response, shown there.
	if repair.PreviousMessages != len(answer.Messages)+1 || len(repair.Messages) != 1 || repair.Messages[0].Role != ai.RoleUser ||
		!strings.Contains(repair.Messages[0].Content, "did not match the required format") {
		t.Errorf("repair messages = %+v after %d, want the ask to fix the answer after the answer's own turns", repair.Messages, repair.PreviousMessages)
	}
	for _, entry := range log.Entries {
		if entry.Usage == nil || entry.Usage.TotalTokens != 23 {
			t.Errorf("entry %+v, want both calls' tokens kept, the repair's included", entry)
		}
	}
}

// TestTheOpenAINodeKeepsItsModelCallInTheCallLog is AC2 of FEAT-vdkkjx: the
// provider app node records each item's completion — what it sent, what came
// back and the tokens — and nowhere the key it sent them with.
func TestTheOpenAINodeKeepsItsModelCallInTheCallLog(t *testing.T) {
	t.Parallel()

	provider := answerWithUsage(t, "42")
	var logged loggedEvents
	credential := openAICredentialWithURL(provider.URL)
	if _, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"model":   modelLocator("gpt-4o-mini"),
		"baseUrl": provider.URL,
		"messages": map[string]any{"messageValues": []any{
			map[string]any{"role": "user", "content": map[string]any{"mode": "expression", "value": "{{ $json.question }}"}},
		}},
	}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"question": "What is 6x7?"}},
		{JSON: map[string]any{"question": "Again?"}},
	}}, engine.Request{Credentials: credential, Events: logged.sink}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	log := logged.log(t)
	assertAnswerCalls(t, log, "gpt-4o-mini", 2)
	if got := log.Entries[1].Messages; len(got) != 1 || got[0].Content != "Again?" {
		t.Errorf("second call's messages = %+v, want its own item's prompt", got)
	}
	if log.Entries[0].Response.Content != "42" {
		t.Errorf("first call's response = %+v, want the model's answer", log.Entries[0].Response)
	}
	encoded, err := json.Marshal(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), credential.credential.Fields["apiKey"]) {
		t.Fatalf("the call log carries the credential's key: %s", encoded)
	}

	// A failed call is logged too, with the provider's error and no tokens.
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"quota exceeded"}}`, http.StatusTooManyRequests)
	}))
	defer failing.Close()
	var failed loggedEvents
	if _, err := runAppNode(t, nodes.OpenAIAppNodeType, nodes.OpenAICredentialType, map[string]any{
		"model": modelLocator("gpt-4o-mini"), "baseUrl": failing.URL,
		"messages": map[string]any{"messageValues": []any{map[string]any{"role": "user", "content": "hi"}}},
		"options":  map[string]any{"maxRetries": float64(0)},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}},
		engine.Request{Credentials: openAICredentialWithURL(failing.URL), Events: failed.sink}); err == nil {
		t.Fatal("Execute() error = nil, want the provider's refusal")
	}
	if entries := failed.log(t).Entries; len(entries) != 1 || entries[0].Status != ai.CallFailed || entries[0].Error == "" || entries[0].Usage != nil {
		t.Errorf("failed call log = %+v, want one failed call with its error", entries)
	}
}
