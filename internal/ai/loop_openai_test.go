package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
)

// These tests run the agent loop over HTTP against a server that speaks the
// OpenAI API and refuses what the API refuses, so they hold the conversation
// the loop builds, not only its own bookkeeping. No key and no provider is
// involved; how a real model behaves is not something they can show.

func overHTTP(server *openaitest.Server) *ai.OpenAICompatible {
	return ai.NewOpenAICompatible(&http.Client{Timeout: 10 * time.Second}, server.BaseURL(), "test-key")
}

func agentOver(server *openaitest.Server, tools ...ai.Tool) ai.AgentRequest {
	return ai.AgentRequest{
		Model: overHTTP(server), ModelName: "test-model", SystemPrompt: "Be brief.", Input: "Do it", Tools: tools,
		Calls: ai.NewCallRecorder(nil),
	}
}

func run(t *testing.T, request ai.AgentRequest) (ai.AgentResult, []ai.Event) {
	t.Helper()
	result, events, err := tryRun(request)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return result, events
}

func tryRun(request ai.AgentRequest) (ai.AgentResult, []ai.Event, error) {
	sink, events := collect()
	result, err := ai.NewLoopRuntime().Run(context.Background(), request, sink)
	return result, *events, err
}

// funcTool is a tool that runs a function.
type funcTool struct {
	name, description string
	parameters        map[string]any
	invoke            func(ctx context.Context, arguments string) (string, error)
}

func (tool funcTool) Definition() ai.ToolDefinition {
	return ai.ToolDefinition{Name: tool.name, Description: tool.description, Parameters: tool.parameters}
}

func (tool funcTool) Invoke(ctx context.Context, arguments json.RawMessage) (string, error) {
	return tool.invoke(ctx, string(arguments))
}

func returns(name, result string) funcTool {
	return funcTool{name: name, invoke: func(context.Context, string) (string, error) { return result, nil }}
}

func callLog(events []ai.Event) ai.CallLog {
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

func TestParallelToolsRunTogetherAndAnswerInOrder(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t,
		openaitest.Calls(
			openaitest.Call{Name: "slow", Arguments: `{"n":1}`},
			openaitest.Call{Name: "quick"},
			openaitest.Call{Name: "broken"},
		),
		openaitest.Text("done"),
	)
	// slow returns only once quick has: run one after another this would wait
	// for ever, so finishing at all shows they overlapped.
	quickDone := make(chan struct{})
	slow := funcTool{name: "slow", invoke: func(ctx context.Context, _ string) (string, error) {
		select {
		case <-quickDone:
			return "from slow", nil
		case <-time.After(5 * time.Second):
			return "", errors.New("quick never ran beside it")
		}
	}}
	quick := funcTool{name: "quick", invoke: func(context.Context, string) (string, error) {
		close(quickDone)
		return "from quick", nil
	}}
	broken := funcTool{name: "broken", invoke: func(context.Context, string) (string, error) { return "", errors.New("no such row") }}

	request := agentOver(server, slow, quick, broken)
	request.Controls.ToolConcurrency = 4
	result, events := run(t, request)

	if result.Output != "done" || result.ToolCalls != 3 {
		t.Errorf("result = %q after %d tool calls, want done after 3", result.Output, result.ToolCalls)
	}
	results := server.Requests()[1].Results()
	if want := []string{"from slow", "from quick", "tool failed: no such row"}; !slices.Equal(results, want) {
		t.Errorf("results = %q, want them in the order the model asked: %q", results, want)
	}
	log := callLog(events)
	if len(log.Entries) != 5 {
		t.Fatalf("logged %d calls, want two model calls and three tool calls", len(log.Entries))
	}
	for _, entry := range log.Entries {
		if entry.Kind == ai.CallTool && entry.ParentID != log.Entries[0].ID {
			t.Errorf("%s is logged under %q, want the model call that asked for it", entry.Name, entry.ParentID)
		}
		if entry.Status == ai.CallRunning {
			t.Errorf("%s is still running in the log", entry.Name)
		}
	}
}

func TestParallelToolsKeepToTheirLimit(t *testing.T) {
	t.Parallel()

	calls := make([]openaitest.Call, 9)
	for index := range calls {
		calls[index] = openaitest.Call{Name: "work", Arguments: fmt.Sprintf(`{"n":%d}`, index)}
	}
	server := openaitest.New(t, openaitest.Calls(calls...), openaitest.Text("done"))
	var active, most atomic.Int32
	work := funcTool{name: "work", invoke: func(_ context.Context, arguments string) (string, error) {
		now := active.Add(1)
		defer active.Add(-1)
		for {
			seen := most.Load()
			if now <= seen || most.CompareAndSwap(seen, now) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		return arguments, nil
	}}
	request := agentOver(server, work)
	request.Controls.ToolConcurrency = 3
	run(t, request)
	if most.Load() != 3 {
		t.Errorf("%d tools ran at once, want exactly the limit of 3", most.Load())
	}
	for index, result := range server.Requests()[1].Results() {
		if want := fmt.Sprintf(`{"n":%d}`, index); result != want {
			t.Errorf("result %d = %s, want %s", index, result, want)
		}
	}
}

func TestToolsRunOneAtATimeUnlessAskedOtherwise(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{Name: "work"}, openaitest.Call{Name: "work"}, openaitest.Call{Name: "work"}),
		openaitest.Text("done"),
	)
	var active atomic.Int32
	work := funcTool{name: "work", invoke: func(context.Context, string) (string, error) {
		if active.Add(1) > 1 {
			t.Error("two tools ran at once with the option off")
		}
		time.Sleep(5 * time.Millisecond)
		active.Add(-1)
		return "ok", nil
	}}
	run(t, agentOver(server, work))
}

func TestAPanicInAParallelToolReachesTheCaller(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t, openaitest.Calls(openaitest.Call{Name: "bad"}, openaitest.Call{Name: "good"}))
	bad := funcTool{name: "bad", invoke: func(context.Context, string) (string, error) { panic("index out of range") }}
	request := agentOver(server, bad, returns("good", "ok"))
	request.Controls.ToolConcurrency = 2
	defer func() {
		if value := recover(); value == nil || !strings.Contains(fmt.Sprint(value), "index out of range") {
			t.Errorf("recovered %v, want the tool's own panic", value)
		}
	}()
	_, _, _ = tryRun(request)
	t.Error("Run returned, want the panic")
}

func TestToolWithNoOutputIsStillAnswered(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t, openaitest.Calls(openaitest.Call{Name: "silent"}), openaitest.Text("done"))
	if result, _ := run(t, agentOver(server, returns("silent", ""))); result.Output != "done" {
		t.Errorf("output = %q, want done", result.Output)
	}
}

func TestFallbackModelTakesOverAndStays(t *testing.T) {
	t.Parallel()

	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("streaming=%t", streaming), func(t *testing.T) {
			t.Parallel()
			main := openaitest.New(t, openaitest.Fail(http.StatusServiceUnavailable, "overloaded"))
			spare := openaitest.New(t, openaitest.Calls(openaitest.Call{Name: "look"}), openaitest.Text("from the spare"))
			request := agentOver(main, returns("look", "42"))
			request.Stream = streaming
			temperature := 0.2
			request.Controls.Fallback = &ai.FallbackModel{Model: overHTTP(spare), Settings: ai.ModelRequest{Model: "spare-model", Temperature: &temperature}}
			result, events := run(t, request)

			if result.Output != "from the spare" || !result.UsedFallback {
				t.Errorf("result = %+v, want the fallback's answer", result)
			}
			if len(main.Requests()) != 1 {
				t.Errorf("the failed model was asked %d times, want once", len(main.Requests()))
			}
			for _, sent := range spare.Requests() {
				if sent.Model != "spare-model" || sent.Temperature == nil || *sent.Temperature != 0.2 {
					t.Errorf("the fallback was called as %q at temperature %v, want its own settings", sent.Model, sent.Temperature)
				}
			}
			log := callLog(events)
			if first := log.Entries[0]; first.Status != ai.CallFailed || !strings.Contains(first.Error, "overloaded") {
				t.Errorf("first call logged as %s %q, want the failure", first.Status, first.Error)
			}
			if second := log.Entries[1]; second.Name != "spare-model" || len(second.Messages) != 2 {
				t.Errorf("second call logged as %s with %d messages, want spare-model with the whole conversation", second.Name, len(second.Messages))
			}
			if contains(eventKinds(events), ai.EventAgentFailed) {
				t.Error("the run was announced as failed although the fallback answered")
			}
		})
	}
}

func TestFallbackAfterACutStreamStartsOnANewLine(t *testing.T) {
	t.Parallel()

	cut := openaitest.Text("a long answer that stops")
	cut.CutStream = true
	main := openaitest.New(t, cut)
	spare := openaitest.New(t, openaitest.Text("the whole answer"))
	request := agentOver(main)
	request.Stream = true
	request.Controls.Fallback = &ai.FallbackModel{Model: overHTTP(spare), Settings: ai.ModelRequest{Model: "spare"}}
	result, events := run(t, request)
	var streamed strings.Builder
	for _, event := range events {
		streamed.WriteString(event.Delta)
	}
	if result.Output != "the whole answer" || !strings.HasSuffix(streamed.String(), "\n\nthe whole answer") {
		t.Errorf("output = %q, streamed %q", result.Output, streamed.String())
	}
}

func TestBothModelsFailingNamesBoth(t *testing.T) {
	t.Parallel()

	main := openaitest.New(t, openaitest.Fail(http.StatusUnauthorized, "bad key"))
	spare := openaitest.New(t, openaitest.Fail(http.StatusInternalServerError, "spare is down"))
	request := agentOver(main)
	request.Controls.Fallback = &ai.FallbackModel{Model: overHTTP(spare), Settings: ai.ModelRequest{Model: "spare"}}
	_, _, err := tryRun(request)
	if err == nil || !strings.Contains(err.Error(), "bad key") || !strings.Contains(err.Error(), "spare is down") {
		t.Errorf("error = %v, want both failures", err)
	}
}

func TestARateLimitIsWaitedOutBeforeTheFallback(t *testing.T) {
	limited := openaitest.Fail(http.StatusTooManyRequests, "slow down")
	limited.RetryAfter = "1"
	main := openaitest.New(t, limited, openaitest.Text("after waiting"))
	spare := openaitest.New(t)
	request := agentOver(main)
	request.MaxRetries = 1
	request.Controls.Fallback = &ai.FallbackModel{Model: overHTTP(spare), Settings: ai.ModelRequest{Model: "spare"}}
	result, _ := run(t, request)
	if result.Output != "after waiting" || result.UsedFallback || len(spare.Requests()) != 0 {
		t.Errorf("result = %+v, want the main model's answer after its retry", result)
	}
	if sent := main.Requests(); sent[1].At.Sub(sent[0].At) < 900*time.Millisecond {
		t.Errorf("retried after %s, want the second the provider asked for", sent[1].At.Sub(sent[0].At))
	}
}

// TestAStreamedAnswerHoldsEveryPart: the visitor of a chat reads the stream
// alone, so it holds the answer a bound gives in the model's place, and each
// turn's words are a paragraph of their own.
func TestAStreamedAnswerHoldsEveryPart(t *testing.T) {
	t.Parallel()

	asks := func() openaitest.Reply {
		reply := openaitest.Calls(openaitest.Call{Name: "look"})
		reply.Text, reply.PromptTokens = "Let me check.", 900
		return reply
	}
	for name, test := range map[string]struct {
		replies  []openaitest.Reply
		change   func(*ai.AgentRequest)
		streamed string
	}{
		"an answer after a tool": {[]openaitest.Reply{asks(), openaitest.Text("It is 4.")}, func(*ai.AgentRequest) {}, "Let me check.\n\nIt is 4."},
		"the last iteration":     {[]openaitest.Reply{asks()}, func(request *ai.AgentRequest) { request.MaxIterations = 1 }, "Let me check.\n\n" + ai.MaxIterationsMessage},
		"a limit": {[]openaitest.Reply{asks()}, func(request *ai.AgentRequest) { request.Controls.Limits.TotalTokens = 500 },
			"Let me check.\n\n" + ai.TokenLimitMessage},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			request := agentOver(openaitest.New(t, test.replies...), returns("look", "4"))
			request.Stream = true
			test.change(&request)
			_, events := run(t, request)
			var streamed strings.Builder
			for _, event := range events {
				streamed.WriteString(event.Delta)
			}
			if streamed.String() != test.streamed {
				t.Errorf("streamed %q, want %q", streamed.String(), test.streamed)
			}
		})
	}
}

func TestLimitsEndARun(t *testing.T) {
	t.Parallel()

	turn := func() openaitest.Reply {
		reply := openaitest.Calls(openaitest.Call{Name: "look"})
		reply.PromptTokens, reply.CompletionTokens = 900, 100
		return reply
	}
	cases := map[string]struct {
		limits  ai.Limits
		turns   int
		reason  ai.StopReason
		message string
		cost    float64
	}{
		"tokens":     {ai.Limits{TotalTokens: 2000}, 2, ai.StoppedByTokens, ai.TokenLimitMessage, 0},
		"cost":       {ai.Limits{Cost: 0.01, InputPrice: 5, OutputPrice: 15}, 2, ai.StoppedByCost, ai.CostLimitMessage, 0.012},
		"input only": {ai.Limits{Cost: 0.0018, InputPrice: 1}, 2, ai.StoppedByCost, ai.CostLimitMessage, 0.0018},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			replies := make([]openaitest.Reply, test.turns)
			for index := range replies {
				replies[index] = turn()
			}
			server := openaitest.New(t, replies...)
			ran := 0
			look := funcTool{name: "look", invoke: func(context.Context, string) (string, error) { ran++; return "more", nil }}
			request := agentOver(server, look)
			request.Controls.Limits = test.limits
			result, events := run(t, request)
			if result.StoppedBy != test.reason || result.Output != test.message {
				t.Errorf("stopped by %q with %q, want %q with %q", result.StoppedBy, result.Output, test.reason, test.message)
			}
			if ran != test.turns-1 {
				t.Errorf("%d tools ran, want none after the limit was reached", ran)
			}
			if difference := result.Cost - test.cost; difference > 1e-9 || difference < -1e-9 {
				t.Errorf("cost = %v, want %v", result.Cost, test.cost)
			}
			if !contains(eventKinds(events), ai.EventAgentCompleted) {
				t.Error("a run ended by its limit was not announced as completed")
			}
		})
	}
}

func TestAnAnswerThatReachesTheLimitIsKept(t *testing.T) {
	t.Parallel()

	reply := openaitest.Text("the answer")
	reply.PromptTokens = 5000
	server := openaitest.New(t, reply)
	request := agentOver(server)
	request.Controls.Limits.TotalTokens = 100
	if result, _ := run(t, request); result.Output != "the answer" || result.StoppedBy != "" {
		t.Errorf("result = %+v, want the answer the tokens were spent on", result)
	}
}

func TestTokensSpentInsideAToolCountTowardsTheLimit(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{Name: "helper"}), openaitest.Calls(openaitest.Call{Name: "helper"}))
	helper := funcTool{name: "helper", invoke: func(ctx context.Context, _ string) (string, error) {
		ai.RecordToolUsage(ctx, ai.Usage{PromptTokens: 9000, CompletionTokens: 1000, TotalTokens: 10000})
		return "ok", nil
	}}
	request := agentOver(server, helper)
	request.Controls.Limits.TotalTokens = 10_000
	if result, _ := run(t, request); result.StoppedBy != ai.StoppedByTokens || result.Usage.TotalTokens < 10_000 {
		t.Errorf("result = %+v, want the tool's own model calls counted", result)
	}
}

func TestToolCallLimitLeavesTheModelToAnswer(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{Name: "look"}, openaitest.Call{Name: "look"}, openaitest.Call{Name: "look"}),
		openaitest.Text("with what I have"),
	)
	ran := 0
	look := funcTool{name: "look", invoke: func(context.Context, string) (string, error) { ran++; return "found", nil }}
	request := agentOver(server, look)
	request.Controls.Limits.ToolCalls = 2
	result, _ := run(t, request)
	if ran != 2 || result.Output != "with what I have" {
		t.Errorf("%d tools ran and the answer was %q, want 2 and an answer", ran, result.Output)
	}
	second := server.Requests()[1]
	if second.Choice() != "none" {
		t.Errorf("tool_choice = %q once the calls are spent, want none", second.Choice())
	}
	if results := second.Results(); !strings.Contains(results[2], "limit of 2 tool calls") {
		t.Errorf("third result = %q, want the refusal", results[2])
	}
}

func TestForcedFirstToolCall(t *testing.T) {
	t.Parallel()

	schema := map[string]any{"type": "object", "properties": map[string]any{"total": map[string]any{"type": "number"}}, "required": []any{"total"}}
	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{Name: "look"}),
		openaitest.Calls(openaitest.Call{Name: ai.FormatFinalJSONResponse, Arguments: `{"total":3}`}),
	)
	request := agentOver(server, returns("look", "3"))
	request.Controls.ForceFirstTool = true
	request.OutputSchema = schema
	result, _ := run(t, request)
	if result.Output != `{"total":3}` {
		t.Errorf("output = %s", result.Output)
	}
	sent := server.Requests()
	if sent[0].Choice() != "required" || slices.Contains(sent[0].ToolNames(), ai.FormatFinalJSONResponse) {
		t.Errorf("first turn sent tool_choice %q and tools %q, want required without the answer tool", sent[0].Choice(), sent[0].ToolNames())
	}
	if len(sent[1].ToolChoice) != 0 || !slices.Contains(sent[1].ToolNames(), ai.FormatFinalJSONResponse) {
		t.Errorf("second turn sent tool_choice %s and tools %q, want the choice left to the model", sent[1].ToolChoice, sent[1].ToolNames())
	}

	// With nothing to call, the option asks for nothing: the API refuses a
	// tool_choice with no tools.
	plain := openaitest.New(t, openaitest.Text("hello"))
	request = agentOver(plain)
	request.Controls.ForceFirstTool = true
	run(t, request)
}

func catalogue(count int) []ai.Tool {
	tools := make([]ai.Tool, 0, count)
	for index := range count - 2 {
		tools = append(tools, funcTool{
			name: fmt.Sprintf("crm_field_%d", index), description: strings.Repeat("Reads one field of a customer record. ", 5),
			invoke: func(context.Context, string) (string, error) { return "field", nil },
		})
	}
	return append(tools,
		funcTool{
			name: "sendInvoiceEmail", description: "Emails an invoice to a customer.",
			parameters: map[string]any{"type": "object", "properties": map[string]any{"invoice": map[string]any{"type": "string"}}},
			invoke:     func(_ context.Context, arguments string) (string, error) { return "sent " + arguments, nil },
		},
		returns("refund_order", "refunded"),
	)
}

func TestToolSearchLoadsOnlyWhatIsAskedFor(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{Name: ai.SearchToolsName, Arguments: `{"query":"email invoices"}`}),
		openaitest.Calls(openaitest.Call{Name: "sendInvoiceEmail", Arguments: `{"invoice":"INV-7"}`}),
		openaitest.Text("sent"),
	)
	request := agentOver(server, catalogue(60)...)
	request.Controls.ToolSearchAbove = 20
	result, _ := run(t, request)
	if result.Output != "sent" {
		t.Errorf("output = %q", result.Output)
	}
	sent := server.Requests()
	if names := sent[0].ToolNames(); !slices.Equal(names, []string{ai.SearchToolsName}) {
		t.Errorf("first turn offered %d tools, want only the search", len(names))
	}
	if !strings.Contains(sent[0].Tools[0].Function.Description, "refund_order") {
		t.Error("the search does not name the tools it can find")
	}
	if names := sent[1].ToolNames(); !slices.Contains(names, "sendInvoiceEmail") || len(names) > 9 {
		t.Errorf("second turn offered %q, want the search and at most 8 matches", names)
	}
	if results := sent[2].Results(); results[0] != `sent {"invoice":"INV-7"}` {
		t.Errorf("tool result = %q", results)
	}
	all := agentOver(openaitest.New(t, openaitest.Text("x")), catalogue(60)...)
	run(t, all)
}

func TestToolSearchStaysOffForAFewTools(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t, openaitest.Text("hi"))
	request := agentOver(server, catalogue(20)...)
	request.Controls.ToolSearchAbove = 20
	run(t, request)
	if names := server.Requests()[0].ToolNames(); len(names) != 20 {
		t.Errorf("offered %d tools, want all 20", len(names))
	}
}

func TestAnUnloadedToolIsShownBeforeItRuns(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{Name: "sendInvoiceEmail", Arguments: `{"guess":true}`}),
		openaitest.Calls(openaitest.Call{Name: "sendInvoiceEmail", Arguments: `{"invoice":"INV-7"}`}),
		openaitest.Text("sent"),
	)
	request := agentOver(server, catalogue(30)...)
	request.Controls.ToolSearchAbove = 5
	run(t, request)
	sent := server.Requests()
	if result := sent[1].Results()[0]; !strings.Contains(result, "did not run") || !strings.Contains(result, `"invoice"`) {
		t.Errorf("first result = %q, want the arguments and no call", result)
	}
	if result := sent[2].Results()[0]; result != `sent {"invoice":"INV-7"}` {
		t.Errorf("second result = %q, want the call made", result)
	}
}

func TestPlanIsKeptAndReturned(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{Name: ai.PlanToolName, Arguments: `{"steps":[{"step":"Look it up","status":"in_progress"},{"step":"Answer","status":"pending"}]}`}),
		openaitest.Calls(
			openaitest.Call{Name: "look"},
			openaitest.Call{Name: ai.PlanToolName, Arguments: `{"steps":[{"step":"Look it up","status":"completed"},{"step":"Answer","status":"in_progress"}]}`},
		),
		openaitest.Calls(openaitest.Call{Name: ai.PlanToolName, Arguments: `{"steps":[{"step":"Answer","status":"nearly"}]}`}),
		openaitest.Text("42"),
	)
	request := agentOver(server, returns("look", "42"))
	request.Controls.Plan = true
	result, _ := run(t, request)
	want := []ai.PlanStep{{Step: "Look it up", Status: "completed"}, {Step: "Answer", Status: "in_progress"}}
	if !slices.Equal(result.Plan, want) {
		t.Errorf("plan = %v, want the last one that could be read: %v", result.Plan, want)
	}
	sent := server.Requests()
	if system := sent[0].Messages[0].Text(); !strings.HasPrefix(system, "Be brief.") || !strings.Contains(system, ai.PlanToolName) {
		t.Errorf("system prompt = %q, want the user's own first and the plan's after it", system)
	}
	if result := sent[1].Results()[0]; !strings.Contains(result, "0 of 2") || !strings.Contains(result, "Look it up") {
		t.Errorf("the plan was answered with %q", result)
	}
	if result := sent[3].Results()[0]; !strings.Contains(result, "nearly") {
		t.Errorf("a bad status was answered with %q", result)
	}
}

func TestReservedToolNamesAreRefusedOnlyWhenInUse(t *testing.T) {
	t.Parallel()

	server := openaitest.New(t, openaitest.Text("ok"))
	request := agentOver(server, returns(ai.PlanToolName, "x"))
	run(t, request)
	request.Controls.Plan = true
	if _, _, err := tryRun(request); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("error = %v, want the clash named", err)
	}
}

func TestLongConversationIsSummarized(t *testing.T) {
	t.Parallel()

	row := strings.Repeat("customer 17 owes 250000 since May. ", 60)
	var mu sync.Mutex
	turns, summaries := 0, 0
	server := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
		mu.Lock()
		defer mu.Unlock()
		if len(request.Tools) == 0 {
			summaries++
			if !strings.Contains(request.Last().Text(), "customer 17") {
				t.Error("the summary was not given the results it summarizes")
			}
			return openaitest.Text("Customer 17 owes 250000.")
		}
		turns++
		if turns <= 8 {
			return openaitest.Calls(openaitest.Call{Name: "read"})
		}
		return openaitest.Text("250000")
	})
	request := agentOver(server, returns("read", row))
	request.MaxIterations = 20
	request.Controls.SummarizeAbove = 2000
	result, events := run(t, request)

	if result.Output != "250000" || summaries == 0 {
		t.Fatalf("output = %q after %d summaries, want an answer and at least one", result.Output, summaries)
	}
	last := server.Requests()[len(server.Requests())-1]
	if last.Messages[0].Text() != "Be brief." || last.Messages[1].Role != "user" || !strings.Contains(last.Messages[1].Text(), "Customer 17 owes 250000.") {
		t.Errorf("the last request opens with %q then %q, want the instructions then the summary", last.Messages[0].Text(), last.Messages[1].Text())
	}
	if last.Messages[2].Text() != "Do it" {
		t.Errorf("the request being answered is %q, want it kept word for word", last.Messages[2].Text())
	}
	if size := len(last.Raw); size > 2000*4+4096 {
		t.Errorf("the last request is %d bytes, want it near the limit", size)
	}
	// What the node returns as its steps is the whole run, not what is left
	// of the conversation after shortening it.
	tools := 0
	for _, message := range result.Messages {
		if message.Role == ai.RoleTool {
			tools++
		}
	}
	if tools != 8 {
		t.Errorf("%d tool results in the result, want all 8", tools)
	}
	logged := 0
	for _, entry := range callLog(events).Entries {
		if entry.Purpose == ai.CallSummary {
			logged++
		}
	}
	if logged != summaries {
		t.Errorf("%d summaries logged, want %d", logged, summaries)
	}
	total := 0
	for _, entry := range callLog(events).Entries {
		if entry.Usage != nil {
			total += entry.Usage.TotalTokens
		}
	}
	if result.Usage.TotalTokens != total {
		t.Errorf("usage = %d, want the summaries' tokens in it: %d", result.Usage.TotalTokens, total)
	}
}

func TestAFailedSummaryDoesNotEndTheRun(t *testing.T) {
	t.Parallel()

	row := strings.Repeat("a long row of data ", 200)
	var mu sync.Mutex
	turns, summaries := 0, 0
	server := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
		mu.Lock()
		defer mu.Unlock()
		if len(request.Tools) == 0 {
			summaries++
			return openaitest.Fail(http.StatusInternalServerError, "no")
		}
		if turns++; turns <= 6 {
			return openaitest.Calls(openaitest.Call{Name: "read"})
		}
		return openaitest.Text("done")
	})
	request := agentOver(server, returns("read", row))
	request.Controls.SummarizeAbove = 1000
	result, _ := run(t, request)
	if result.Output != "done" || summaries != 2 {
		t.Errorf("output = %q after %d attempts to summarize, want done after 2", result.Output, summaries)
	}
}

func TestSummaryKeepsHistoryFromMemory(t *testing.T) {
	t.Parallel()

	memory, err := ai.NewBufferMemory(ai.Retention{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	session := ai.SessionKey{TenantID: "t", WorkflowID: "w", SessionID: "s"}
	for index := range 20 {
		_ = memory.Append(context.Background(), session, []ai.Message{
			{Role: ai.RoleUser, Content: fmt.Sprintf("question %d %s", index, strings.Repeat("x", 200))},
			{Role: ai.RoleAssistant, Content: fmt.Sprintf("answer %d", index)},
		})
	}
	server := openaitest.New(t, openaitest.Text("They asked 20 questions."), openaitest.Text("fine"))
	request := agentOver(server)
	request.Memory, request.Session = memory, session
	request.Controls.SummarizeAbove = 500
	run(t, request)
	sent := server.Requests()
	if asked := sent[0].Last().Text(); !strings.Contains(asked, "question 19") {
		t.Error("the summary was not given the newest history")
	}
	if got := len(sent[1].Messages); got != 3 {
		t.Errorf("the answer was asked for with %d messages, want instructions, summary and question", got)
	}
	stored, _ := memory.Load(context.Background(), session)
	if last := stored[len(stored)-1].Content; last != "fine" || strings.Contains(stored[len(stored)-2].Content, "Summary") {
		t.Errorf("memory ends with %q, want the plain question and answer", last)
	}
}

// Every ability at once, streamed: the server refuses any conversation the
// provider would, so this is the check that they do not break each other's.
func TestAllControlsTogether(t *testing.T) {
	t.Parallel()

	schema := map[string]any{"type": "object", "properties": map[string]any{"answer": map[string]any{"type": "string"}}, "required": []any{"answer"}}
	var mu sync.Mutex
	turn := 0
	main := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
		mu.Lock()
		defer mu.Unlock()
		turn++
		switch turn {
		case 1:
			return openaitest.Calls(
				openaitest.Call{Name: ai.PlanToolName, Arguments: `{"steps":["find the tool","refund"]}`},
				openaitest.Call{Name: ai.SearchToolsName, Arguments: `{"query":"refund"}`},
			)
		case 2:
			return openaitest.Calls(openaitest.Call{Name: "refund_order"}, openaitest.Call{Name: "refund_order"}, openaitest.Call{Name: "nothing_like_it"})
		default:
			return openaitest.Fail(http.StatusBadGateway, "gone")
		}
	})
	spare := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
		if len(request.Tools) == 0 {
			return openaitest.Text("Refunded twice.")
		}
		if request.Last().Role == "tool" {
			return openaitest.Calls(openaitest.Call{Name: ai.FormatFinalJSONResponse, Arguments: `{"answer":"refunded"}`})
		}
		return openaitest.Text("unexpected")
	})
	request := agentOver(main, catalogue(40)...)
	request.Stream = true
	request.OutputSchema = schema
	request.Controls = ai.Controls{
		ToolConcurrency: 4, ForceFirstTool: true, ToolSearchAbove: 10, SummarizeAbove: 300, Plan: true,
		Limits:   ai.Limits{TotalTokens: 1_000_000, ToolCalls: 10, Cost: 5, InputPrice: 1, OutputPrice: 2},
		Fallback: &ai.FallbackModel{Model: overHTTP(spare), Settings: ai.ModelRequest{Model: "spare"}},
	}
	result, _ := run(t, request)
	if result.Output != `{"answer":"refunded"}` || !result.UsedFallback || len(result.Plan) != 2 || result.Cost <= 0 {
		t.Errorf("result = %+v", result)
	}
}
