package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// These tests stand alone because the closest existing ones, the loop tests in
// ai_test.go (TestAgentRunsTheToolLoopAndFeedsResultsBack and its neighbours),
// assert on the conversation a fake model was sent; the log's size bounds need
// megabyte inputs and a thousand calls, which would bury what those tests say.

// logOf folds the entries a run's events carried, the way the runner does.
func logOf(events []ai.Event) ai.CallLog {
	var log ai.CallLog
	for _, event := range events {
		if event.Call != nil {
			log.Apply(*event.Call)
		}
		for _, nested := range event.Nested {
			log.Apply(nested)
		}
	}
	return log
}

func TestCallLogRecordsFailuresAndTheCallsAToolMakes(t *testing.T) {
	t.Parallel()

	// A tool that asks a model of its own, the way the Vector Store Tool does.
	inner := &fakeModel{responses: []ai.ModelResponse{answer("from the passages")}}
	asking := toolFunc{name: "ask_docs", invoke: func(ctx context.Context, _ json.RawMessage) (string, error) {
		response, err := ai.CompleteInTool(ctx, inner, ai.ModelRequest{Model: "inner-model", Messages: []ai.Message{{Role: ai.RoleUser, Content: "the question"}}})
		return response.Message.Content, err
	}}
	broken := &fakeTool{name: "broken", err: errors.New("upstream said no")}
	model := &fakeModel{responses: []ai.ModelResponse{
		{Message: ai.Message{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{
			{ID: "call-1", Name: "ask_docs", Arguments: json.RawMessage(`{"q":"x"}`)},
			{ID: "call-2", Name: "broken"},
			{ID: "call-3", Name: "missing"},
		}}},
	}}
	sink, events := collect()

	// The second model turn fails: the fake has run out of responses.
	_, err := ai.NewLoopRuntime().Run(context.Background(), ai.AgentRequest{
		Model: model, ModelName: "outer-model", Input: "go", Tools: []ai.Tool{asking, broken},
		Calls: ai.NewCallRecorder(nil),
	}, sink)
	if err == nil {
		t.Fatal("Run() error = nil, want the second model turn to fail")
	}

	log := logOf(*events)
	byName := map[string]ai.CallEntry{}
	for _, entry := range log.Entries {
		byName[entry.Name+"/"+string(entry.Status)] = entry
	}
	first, ok := byName["outer-model/completed"]
	if !ok {
		t.Fatalf("entries = %+v, want the first model call completed", log.Entries)
	}
	ask := byName["ask_docs/completed"]
	if ask.ParentID != first.ID || ask.Output != "from the passages" {
		t.Errorf("ask_docs = %+v, want it completed under the model call that asked", ask)
	}
	nested := byName["inner-model/completed"]
	if nested.ParentID != ask.ID || nested.Kind != ai.CallModel || len(nested.Messages) != 1 || nested.Response == nil || nested.Usage == nil {
		t.Errorf("nested model call = %+v, want it whole and under the tool call that made it", nested)
	}
	if failed := byName["broken/failed"]; failed.Error != "upstream said no" || failed.ParentID != first.ID || failed.DurationMs == nil {
		t.Errorf("broken = %+v, want the tool's own error and a duration", failed)
	}
	if unknown := byName["missing/failed"]; !strings.Contains(unknown.Error, "not available") {
		t.Errorf("missing = %+v, want what the model was told", unknown)
	}
	if second := byName["outer-model/failed"]; second.Error == "" || second.Response != nil || second.Iteration != 2 {
		t.Errorf("second model call = %+v, want it failed with the model's error", second)
	}
	// Two calls to the same model are two turns of the loop, and say so.
	if first.Purpose != ai.CallStep || first.Iteration != 1 || byName["outer-model/failed"].Purpose != ai.CallStep {
		t.Errorf("the loop's model calls = %+v and %+v, want each a step numbered by its turn", first, byName["outer-model/failed"])
	}
	// A tool's own model call takes its reason from the tool call it is under.
	if nested.Purpose != "" {
		t.Errorf("nested model call purpose = %q, want none", nested.Purpose)
	}
	for _, entry := range log.Entries {
		if entry.Status == ai.CallRunning {
			t.Errorf("entry %+v is still running after the run ended", entry)
		}
	}
}

// TestCallLogSaysWhyAModelCallWasMade: a chain's answer and the repair that
// follows it are two calls to the same model for the same item, and only the
// purpose each half carries tells them apart; a reader that joins late sees
// it on the half that ends the call as well as on the half that starts it.
func TestCallLogSaysWhyAModelCallWasMade(t *testing.T) {
	t.Parallel()

	recorder := ai.NewCallRecorder(nil)
	recorder.BeginItem(0)
	asked := []ai.Message{{Role: ai.RoleSystem, Content: "Answer in JSON."}, {Role: ai.RoleUser, Content: "Budi, 34"}}
	answer := recorder.StartModelFor(ai.CallAnswer, 1, "m", asked)
	answered := recorder.FinishModel(answer, ai.ModelResponse{Message: ai.Message{Content: "Budi"}}, nil)
	repairing := append(asked, ai.Message{Role: ai.RoleAssistant, Content: "Budi"}, ai.Message{Role: ai.RoleUser, Content: "Fix it."})
	repair := recorder.StartModelFor(ai.CallRepair, 2, "m", repairing)
	repaired := recorder.FinishModel(repair, ai.ModelResponse{Message: ai.Message{Content: `{"name":"Budi"}`}}, nil)

	for _, half := range []*ai.CallEntry{answer, answered} {
		if half.Purpose != ai.CallAnswer || half.Iteration != 1 {
			t.Errorf("answer half = %+v, want purpose answer on attempt 1", half)
		}
	}
	for _, half := range []*ai.CallEntry{repair, repaired} {
		if half.Purpose != ai.CallRepair || half.Iteration != 2 {
			t.Errorf("repair half = %+v, want purpose repair on attempt 2", half)
		}
	}
	if answer.ID == repair.ID {
		t.Fatalf("the answer and the repair share id %q", answer.ID)
	}
	// The repair lists what it added, not the conversation the answer showed.
	if repair.PreviousMessages != 3 || len(repair.Messages) != 1 || repair.Messages[0].Content != "Fix it." {
		t.Errorf("repair = %+v, want the ask to fix it after three earlier messages", repair)
	}
	if encoded := string(mustJSON(t, repaired)); !strings.Contains(encoded, `"purpose":"repair"`) {
		t.Errorf("encoded repair = %s, want its purpose under the purpose key", encoded)
	}
	// A tool call has no purpose to state.
	if tool := recorder.StartTool(answer.ID, 1, "fetch", nil); tool.Purpose != "" || strings.Contains(string(mustJSON(t, tool)), "purpose") {
		t.Errorf("tool call = %s, want no purpose", mustJSON(t, tool))
	}
}

// toolFunc is a tool whose Invoke sees the context, which fakeTool drops.
type toolFunc struct {
	name   string
	invoke func(context.Context, json.RawMessage) (string, error)
}

func (tool toolFunc) Definition() ai.ToolDefinition { return ai.ToolDefinition{Name: tool.name} }
func (tool toolFunc) Invoke(ctx context.Context, arguments json.RawMessage) (string, error) {
	return tool.invoke(ctx, arguments)
}

func TestCallLogCutsLongTextAndSaysHowLongItWas(t *testing.T) {
	t.Parallel()

	const secret = "sk-planted-secret"
	// The secret straddles the cut: scrubbing after cutting would keep its
	// first half.
	long := strings.Repeat("a", ai.MaxCallTextBytes-8) + secret + strings.Repeat("é", 4000)
	recorder := ai.NewCallRecorder(func(text string) string { return strings.ReplaceAll(text, secret, "[redacted]") })

	started := recorder.StartModel(1, "m", []ai.Message{
		{Role: ai.RoleUser, Content: long, Images: []string{"data:image/png;base64,AAAA", "data:image/png;base64,BBBB"}},
	})
	message := started.Messages[0]
	if len(message.Content) > ai.MaxCallTextBytes || !json.Valid(mustJSON(t, message)) {
		t.Fatalf("content is %d bytes, want at most %d and still valid text", len(message.Content), ai.MaxCallTextBytes)
	}
	if strings.Contains(message.Content, "sk-pl") {
		t.Errorf("the cut kept part of the secret: …%s", message.Content[len(message.Content)-24:])
	}
	if message.Truncated["content"] <= ai.MaxCallTextBytes {
		t.Errorf("truncated = %v, want the content's original size", message.Truncated)
	}
	// Pictures are a count. Their bytes never enter a log.
	if message.Images != 2 || strings.Contains(string(mustJSON(t, started)), "base64") {
		t.Errorf("message = %s, want two images counted and none inlined", mustJSON(t, started))
	}

	tool := recorder.StartTool(started.ID, 1, "fetch", json.RawMessage(`{"apiKey":"abc123","body":"`+strings.Repeat("b", 2*ai.MaxCallTextBytes)+`"}`))
	var cut string
	if err := json.Unmarshal(tool.Input, &cut); err != nil || len(cut) != ai.MaxCallTextBytes || tool.Truncated["input"] <= 2*ai.MaxCallTextBytes {
		t.Errorf("tool input is %d bytes (%v) with truncated = %v, want it cut to a JSON string and marked", len(cut), err, tool.Truncated)
	}
	// Redacted by key before the cut turned the object into a string.
	if strings.Contains(string(tool.Input), "abc123") {
		t.Errorf("tool input kept a value under a credential key: %.80s", tool.Input)
	}
	// Indentation is not content: arguments that fit without it stay an object.
	indented := recorder.StartTool(started.ID, 1, "fetch", json.RawMessage(`{"apiKey":"abc123",`+strings.Repeat(" \n", ai.MaxCallTextBytes)+`"q":"x"}`))
	if got := string(indented.Input); got != `{"apiKey":"[redacted]","q":"x"}` || indented.Truncated != nil {
		t.Errorf("indented tool input = %.80s with truncated = %v, want it whole", got, indented.Truncated)
	}
	finished := recorder.FinishTool(tool, strings.Repeat("c", 3*ai.MaxCallTextBytes), "")
	if len(finished.Output) != ai.MaxCallTextBytes || finished.Truncated["output"] != 3*ai.MaxCallTextBytes {
		t.Errorf("tool output is %d bytes with truncated = %v", len(finished.Output), finished.Truncated)
	}
}

func TestCallLogKeepsTheNewestMessagesAndTheSystemPrompt(t *testing.T) {
	t.Parallel()

	messages := []ai.Message{{Role: ai.RoleSystem, Content: "instructions"}}
	for index := 0; index < 20; index++ {
		messages = append(messages, ai.Message{Role: ai.RoleUser, Content: strings.Repeat("h", ai.MaxCallTextBytes)})
	}
	messages = append(messages, ai.Message{Role: ai.RoleUser, Content: "the latest turn"})

	started := ai.NewCallRecorder(nil).StartModel(1, "m", messages)
	if started.OmittedMessages == 0 || len(started.Messages)+started.OmittedMessages != len(messages) {
		t.Fatalf("kept %d and omitted %d of %d messages", len(started.Messages), started.OmittedMessages, len(messages))
	}
	if started.Messages[0].Content != "instructions" || started.Messages[len(started.Messages)-1].Content != "the latest turn" {
		t.Errorf("kept %q … %q, want the system prompt and the newest turn", started.Messages[0].Content, started.Messages[len(started.Messages)-1].Content)
	}
	if size := len(mustJSON(t, started)); size > ai.MaxCallEntryBytes/2+ai.MaxCallTextBytes {
		t.Errorf("the entry is %d bytes, want at most %d", size, ai.MaxCallEntryBytes)
	}
}

func TestCallLogStopsKeepingPayloadsAndThenCalls(t *testing.T) {
	t.Parallel()

	recorder := ai.NewCallRecorder(nil)
	var log ai.CallLog
	output := strings.Repeat("o", ai.MaxCallTextBytes)
	calls := ai.MaxCallLogEntries + 25
	for index := 0; index < calls; index++ {
		started := recorder.StartTool("", 1, "big", json.RawMessage(`{}`))
		log.Apply(*started)
		log.Apply(*recorder.FinishTool(started, output, ""))
	}

	if len(log.Entries) != ai.MaxCallLogEntries || log.DroppedEntries != 25 {
		t.Fatalf("log has %d entries and %d dropped, want %d and 25", len(log.Entries), log.DroppedEntries, ai.MaxCallLogEntries)
	}
	payload, bare := 0, 0
	for _, entry := range log.Entries {
		payload += len(entry.Output)
		if entry.Output == "" {
			bare++
			// A call past the budget is still a row: what ran, how it ended,
			// how long it took, and that its payload was left out.
			if entry.Name != "big" || entry.Status != ai.CallCompleted || entry.DurationMs == nil || entry.Truncated["entry"] != len(output) {
				t.Fatalf("a call past the budget = %+v, want its header and the size it lost", entry)
			}
		}
	}
	if payload > ai.MaxCallLogBytes || bare == 0 {
		t.Errorf("the log keeps %d payload bytes over %d bare entries, want at most %d", payload, bare, ai.MaxCallLogBytes)
	}
	encoded := mustJSON(t, log)
	// The whole row: the payload budget plus a header for every call.
	if limit := ai.MaxCallLogBytes + ai.MaxCallLogEntries*512; len(encoded) > limit {
		t.Errorf("the stored log is %d bytes, want at most %d", len(encoded), limit)
	}

	// The log is what gets stored, so it holds its bounds against a publisher
	// that keeps to none.
	var hostile ai.CallLog
	hostile.Apply(ai.CallEntry{ID: "x", Kind: ai.CallTool, Name: "t", Output: strings.Repeat("z", 2*ai.MaxCallEntryBytes)})
	if hostile.Entries[0].Output != "" || hostile.Entries[0].Truncated["entry"] == 0 {
		t.Errorf("an oversized entry was stored whole: %d bytes", len(hostile.Entries[0].Output))
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return encoded
}

// A service that refuses a request often repeats it, and the key with it. Why a
// tool failed goes to the model's provider, and from there perhaps into an answer
// to a stranger, and to everybody who watches the run.
func TestAFailedToolsSecretGoesToNobody(t *testing.T) {
	t.Parallel()

	const secret = "sk-planted-secret"
	broken := &fakeTool{name: "broken", err: fmt.Errorf("refused: Authorization: Bearer %s: %w", secret, context.DeadlineExceeded)}
	model := &fakeModel{responses: []ai.ModelResponse{
		{Message: ai.Message{Role: ai.RoleAssistant, ToolCalls: []ai.ToolCall{{ID: "call-1", Name: "broken"}}}},
		answer("It did not work."),
	}}
	sink, events := collect()
	if _, err := ai.NewLoopRuntime().Run(context.Background(), ai.AgentRequest{
		Model: model, ModelName: "m", Input: "go", Tools: []ai.Tool{broken},
		Calls: ai.NewCallRecorder(func(text string) string { return strings.ReplaceAll(text, secret, "[redacted]") }),
	}, sink); err != nil {
		t.Fatal(err)
	}

	told := string(mustJSON(t, model.requests[1].Messages))
	if strings.Contains(told, secret) || !strings.Contains(told, "tool failed: refused: Authorization: Bearer [redacted]") {
		t.Errorf("the model was told %s, want why the tool failed without the secret", told)
	}
	if shown := string(mustJSON(t, *events)); strings.Contains(shown, secret) {
		t.Errorf("the run's events hold the secret: %s", shown)
	}
}
