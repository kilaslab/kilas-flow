package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
)

var errNeedsAnswer = errors.New("a person has to say yes")

// askingTool waits for an answer and then returns it. asks is how many
// answers one call needs.
type askingTool struct {
	funcTool
	asks    int
	resumed *[]string
}

func (tool askingTool) Pauses() bool { return true }

func (tool askingTool) Invoke(context.Context, json.RawMessage) (string, error) {
	return "", &ai.PauseError{State: json.RawMessage(`1`), Cause: errNeedsAnswer}
}

func (tool askingTool) Resume(ctx context.Context, arguments, state, answer json.RawMessage) (string, error) {
	*tool.resumed = append(*tool.resumed, string(arguments)+" "+string(answer))
	var asked int
	if err := json.Unmarshal(state, &asked); err != nil {
		return "", err
	}
	if asked < tool.asks {
		return "", &ai.PauseError{State: json.RawMessage(fmt.Sprint(asked + 1)), Cause: errNeedsAnswer}
	}
	return tool.invoke(ctx, string(arguments))
}

func asks(name, result string, resumed *[]string) askingTool {
	return askingTool{funcTool: returns(name, result), asks: 1, resumed: resumed}
}

// runThroughPauses runs a request to its end, answering each pause. Every leg
// starts from nothing but the request and the state, the way another process
// would.
func runThroughPauses(t *testing.T, request ai.AgentRequest) (ai.AgentResult, []ai.Event, int) {
	t.Helper()
	var events []ai.Event
	for legs := 0; ; legs++ {
		request.Calls = ai.NewCallRecorder(nil)
		result, leg, err := tryRun(request)
		events = append(events, leg...)
		var pause *ai.PauseError
		if err == nil {
			return result, events, legs
		}
		if !errors.As(err, &pause) {
			t.Fatalf("Run() error = %v", err)
		}
		if !errors.Is(err, errNeedsAnswer) {
			t.Fatalf("the pause does not say what is waited for: %v", err)
		}
		if legs > 5 {
			t.Fatal("the run never ends")
		}
		request.Resume = &ai.AgentResume{State: slices.Clone(pause.State), Answer: json.RawMessage(fmt.Sprintf(`"yes %d"`, legs))}
	}
}

func bodies(server *openaitest.Server) []string {
	var sent []string
	for _, request := range server.Requests() {
		encoded, _ := json.Marshal(request.Messages)
		sent = append(sent, string(encoded))
	}
	return sent
}

// A run that paused sends the model exactly what a run that did not would
// have, and ends the same.
func TestAPausedRunGoesOnAsIfItNeverStopped(t *testing.T) {
	script := func() []openaitest.Reply {
		first := openaitest.Calls(openaitest.Call{ID: "a", Name: "read"}, openaitest.Call{ID: "b", Name: "refund", Arguments: `{"amount":5}`},
			openaitest.Call{ID: "c", Name: "read"}, openaitest.Call{ID: "d", Name: "refund", Arguments: `{"amount":`})
		return []openaitest.Reply{first, openaitest.Calls(openaitest.Call{ID: "e", Name: "refund", Arguments: `{"amount":7}`}), openaitest.Text("Done")}
	}
	for _, concurrency := range []int{0, 4} {
		t.Run(fmt.Sprint(concurrency), func(t *testing.T) {
			var resumed []string
			paused := openaitest.New(t, script()...)
			request := agentOver(paused, returns("read", "41"), asks("refund", "refunded", &resumed))
			request.Images = []string{"data:image/png;base64,aGk="}
			request.Controls = ai.Controls{ToolConcurrency: concurrency, Plan: true, Limits: ai.Limits{TotalTokens: 1 << 20, InputPrice: 1, OutputPrice: 2}}
			got, events, legs := runThroughPauses(t, request)

			plain := openaitest.New(t, script()...)
			request.Model, request.Tools = overHTTP(plain), []ai.Tool{returns("read", "41"), returns("refund", "refunded")}
			want, plainEvents := run(t, request)

			if legs != 2 {
				t.Errorf("paused %d times, want 2", legs)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("result = %+v\nwant     %+v", got, want)
			}
			if sent, expected := bodies(paused), bodies(plain); !reflect.DeepEqual(sent, expected) {
				t.Errorf("the model was sent\n%s\nwant\n%s", strings.Join(sent, "\n"), strings.Join(expected, "\n"))
			}
			if want := []string{`{"amount":5} "yes 0"`, `{"amount":7} "yes 1"`}; !slices.Equal(resumed, want) {
				t.Errorf("resumed %v, want %v", resumed, want)
			}
			// The two legs are one log, and it lists what the plain one does.
			log, plainLog := callLog(events), callLog(plainEvents)
			if len(log.Entries) != len(plainLog.Entries) {
				t.Fatalf("%d logged calls, want %d", len(log.Entries), len(plainLog.Entries))
			}
			for index, entry := range log.Entries {
				if concurrency > 0 {
					break // Calls made together are logged as they start.
				}
				expected := plainLog.Entries[index]
				if entry.Name != expected.Name || entry.Status != expected.Status || string(entry.Input) != string(expected.Input) ||
					entry.Output != expected.Output || entry.Iteration != expected.Iteration ||
					len(entry.Messages) != len(expected.Messages) || entry.PreviousMessages != expected.PreviousMessages {
					t.Errorf("entry %d = %+v\nwant %+v", index, entry, expected)
				}
			}
		})
	}
}

func TestAPausedCallIsShownAsWaiting(t *testing.T) {
	server := openaitest.New(t, openaitest.Calls(openaitest.Call{ID: "a", Name: "refund", Arguments: `{"amount":5}`}))
	_, events, err := tryRun(agentOver(server, asks("refund", "", new([]string))))
	if !errors.Is(err, errNeedsAnswer) {
		t.Fatalf("error = %v", err)
	}
	last := events[len(events)-1]
	if last.Kind != ai.EventToolWaiting || last.Tool != "refund" {
		t.Errorf("last event = %+v", last)
	}
	entries := callLog(events).Entries
	if entry := entries[len(entries)-1]; entry.Status != ai.CallWaiting || string(entry.Input) != `{"amount":5}` {
		t.Errorf("entry = %+v", entry)
	}
}

func TestACallMayPauseMoreThanOnce(t *testing.T) {
	server := openaitest.New(t, openaitest.Calls(openaitest.Call{ID: "a", Name: "refund"}), openaitest.Text("Done"))
	var resumed []string
	tool := asks("refund", "refunded", &resumed)
	tool.asks = 3
	result, _, legs := runThroughPauses(t, agentOver(server, tool))
	if legs != 3 || len(resumed) != 3 || result.Output != "Done" || result.ToolCalls != 1 {
		t.Errorf("legs = %d, resumed = %v, result = %+v", legs, resumed, result)
	}
}

// What a run had done before it paused still counts: its limits, its fallback,
// its parser attempts, its shortened conversation, its memory.
func TestAPausedRunKeepsWhatItHasSpent(t *testing.T) {
	t.Run("fallback and tool limit", func(t *testing.T) {
		broken := openaitest.New(t, openaitest.Fail(400, "down"))
		fallback := openaitest.New(t, openaitest.Calls(openaitest.Call{ID: "a", Name: "refund"}),
			openaitest.Calls(openaitest.Call{ID: "b", Name: "refund"}), openaitest.Text("Done"))
		request := agentOver(broken, asks("refund", "refunded", new([]string)))
		request.Controls = ai.Controls{
			Fallback: &ai.FallbackModel{Model: overHTTP(fallback), Settings: ai.ModelRequest{Model: "backup"}},
			Limits:   ai.Limits{ToolCalls: 1},
		}
		result, _, legs := runThroughPauses(t, request)
		if legs != 1 || !result.UsedFallback || len(broken.Requests()) != 1 {
			t.Errorf("legs = %d, fallback = %v, the broken model was asked %d times", legs, result.UsedFallback, len(broken.Requests()))
		}
	})
	t.Run("token limit", func(t *testing.T) {
		server := openaitest.New(t, openaitest.Calls(openaitest.Call{ID: "a", Name: "refund"}), openaitest.Calls(openaitest.Call{ID: "b", Name: "refund"}))
		request := agentOver(server, asks("refund", "refunded", new([]string)))
		first := openaitest.New(t, openaitest.Text("x"))
		probe, _ := run(t, agentOver(first))
		request.Controls = ai.Controls{Limits: ai.Limits{TotalTokens: probe.Usage.TotalTokens * 2}}
		result, _, _ := runThroughPauses(t, request)
		if result.StoppedBy != ai.StoppedByTokens {
			t.Errorf("result = %+v", result)
		}
	})
	t.Run("iterations", func(t *testing.T) {
		call := openaitest.Calls(openaitest.Call{ID: "a", Name: "refund"})
		server := openaitest.New(t, call, call)
		request := agentOver(server, asks("refund", "refunded", new([]string)))
		request.MaxIterations = 2
		result, _, _ := runThroughPauses(t, request)
		if !result.MaxIterationsReached || result.Iterations != 2 {
			t.Errorf("result = %+v", result)
		}
	})
	t.Run("memory", func(t *testing.T) {
		server := openaitest.New(t, openaitest.Calls(openaitest.Call{ID: "a", Name: "refund"}), openaitest.Text("Done"))
		memory := &countingMemory{history: []ai.Message{{Role: ai.RoleUser, Content: "Hi"}, {Role: ai.RoleAssistant, Content: "Hello"}}}
		request := agentOver(server, asks("refund", "refunded", new([]string)))
		request.Memory, request.Session = memory, ai.SessionKey{TenantID: "t", WorkflowID: "w", SessionID: "s"}
		runThroughPauses(t, request)
		if memory.loads != 1 {
			t.Errorf("memory was read %d times, want once", memory.loads)
		}
		if len(memory.added) != 2 || memory.added[0].Content != "Do it" || memory.added[1].Content != "Done" {
			t.Errorf("remembered %+v", memory.added)
		}
	})
	t.Run("parser", func(t *testing.T) {
		schema := map[string]any{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "number"}}, "required": []any{"n"}}
		wrong := openaitest.Calls(openaitest.Call{ID: "f", Name: ai.FormatFinalJSONResponse, Arguments: `{}`})
		server := openaitest.New(t, wrong, openaitest.Calls(openaitest.Call{ID: "a", Name: "refund"}), wrong)
		request := agentOver(server, asks("refund", "refunded", new([]string)))
		request.OutputSchema, request.OutputMaxRetries = schema, 1
		_, _, err := tryRun(request)
		var pause *ai.PauseError
		if !errors.As(err, &pause) {
			t.Fatalf("error = %v", err)
		}
		request.Resume = &ai.AgentResume{State: pause.State, Answer: json.RawMessage(`true`)}
		if _, _, err = tryRun(request); err == nil || !strings.Contains(err.Error(), "did not match the required format") {
			t.Errorf("error = %v: the attempt before the pause was forgotten", err)
		}
	})
}

type countingMemory struct {
	history, added []ai.Message
	loads          int
}

func (memory *countingMemory) Load(context.Context, ai.SessionKey) ([]ai.Message, error) {
	memory.loads++
	return memory.history, nil
}

func (memory *countingMemory) Append(_ context.Context, _ ai.SessionKey, messages []ai.Message) error {
	memory.added = append(memory.added, messages...)
	return nil
}

func TestAPausedLongConversationStaysShort(t *testing.T) {
	long := strings.Repeat("word ", 400)
	server := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
		last := request.Last()
		switch {
		case strings.HasPrefix(last.Text(), "The conversation to summarize"):
			return openaitest.Text("They talked.")
		case len(request.Results()) < 1:
			return openaitest.Calls(openaitest.Call{ID: "a", Name: "read"})
		case slices.Contains(request.Results(), "refunded"):
			return openaitest.Text("Done")
		default:
			return openaitest.Calls(openaitest.Call{ID: "b", Name: "refund"})
		}
	})
	request := agentOver(server, returns("read", long), asks("refund", "refunded", new([]string)))
	history := []ai.Message{}
	for range 6 {
		history = append(history, ai.Message{Role: ai.RoleUser, Content: long}, ai.Message{Role: ai.RoleAssistant, Content: long})
	}
	request.Memory, request.Session = &countingMemory{history: history}, ai.SessionKey{TenantID: "t", WorkflowID: "w", SessionID: "s"}
	request.Controls = ai.Controls{SummarizeAbove: 2000}
	result, _, legs := runThroughPauses(t, request)
	if legs != 1 || result.Output != "Done" {
		t.Fatalf("legs = %d, result = %+v", legs, result.Output)
	}
	sent := server.Requests()
	if last := sent[len(sent)-1]; !strings.Contains(last.Messages[1].Text(), "They talked.") {
		t.Errorf("the summary was lost: %+v", last.Messages[1])
	}
	// The steps an inspector is given are the whole conversation all the same.
	if len(result.Messages) < len(history)+5 {
		t.Errorf("%d messages returned, want the whole conversation", len(result.Messages))
	}
}

// Anthropic checks that its thinking comes back byte for byte, so the pause
// must not touch it.
func TestThinkingSurvivesAPause(t *testing.T) {
	blocks := json.RawMessage(`[ {"type":"thinking","thinking":"a  <b>","signature":"s=="} ]`)
	var sent [][]ai.Message
	model := scriptedChat(func(request ai.ModelRequest) ai.ModelResponse {
		sent = append(sent, slices.Clone(request.Messages))
		if len(sent) > 1 {
			return ai.ModelResponse{Message: ai.Message{Content: "Done"}}
		}
		return ai.ModelResponse{Message: ai.Message{
			Reasoning: "a", ReasoningField: "reasoning_content", ReasoningBlocks: blocks,
			ToolCalls: []ai.ToolCall{{ID: "a", Name: "refund", Arguments: json.RawMessage(`{"a": 1}`)}},
		}}
	})
	request := ai.AgentRequest{Model: model, Input: "Do it", Tools: []ai.Tool{asks("refund", "refunded", new([]string))}}
	runThroughPauses(t, request)
	turn := sent[1][1]
	if string(turn.ReasoningBlocks) != string(blocks) || turn.ReasoningField != "reasoning_content" || string(turn.ToolCalls[0].Arguments) != `{"a": 1}` {
		t.Errorf("the turn came back as %+v", turn)
	}
}

type scriptedChat func(ai.ModelRequest) ai.ModelResponse

func (model scriptedChat) Complete(_ context.Context, request ai.ModelRequest) (ai.ModelResponse, error) {
	return model(request), nil
}

func (model scriptedChat) Stream(ctx context.Context, request ai.ModelRequest, _ func(string)) (ai.ModelResponse, error) {
	return model.Complete(ctx, request)
}

func TestAPausedRunThatCannotGoOnSaysWhy(t *testing.T) {
	server := openaitest.New(t, openaitest.Calls(openaitest.Call{ID: "a", Name: "refund"}))
	request := agentOver(server, asks("refund", "refunded", new([]string)))
	_, _, err := tryRun(request)
	var pause *ai.PauseError
	if !errors.As(err, &pause) {
		t.Fatalf("error = %v", err)
	}
	for name, attempt := range map[string]struct {
		change func(*ai.AgentRequest)
		want   string
	}{
		"tool gone":     {func(r *ai.AgentRequest) { r.Tools = nil }, "no longer connected"},
		"tool replaced": {func(r *ai.AgentRequest) { r.Tools = []ai.Tool{returns("refund", "")} }, "no longer connected"},
		"newer state":   {func(r *ai.AgentRequest) { r.Resume.State = json.RawMessage(`{"version":9}`) }, "version 9"},
		"broken state":  {func(r *ai.AgentRequest) { r.Resume.State = json.RawMessage(`{`) }, "read the paused agent"},
		"empty state":   {func(r *ai.AgentRequest) { r.Resume.State = json.RawMessage(`{"version":1}`) }, "incomplete"},
	} {
		t.Run(name, func(t *testing.T) {
			again := request
			again.Resume = &ai.AgentResume{State: pause.State, Answer: json.RawMessage(`true`)}
			attempt.change(&again)
			if _, _, err := tryRun(again); err == nil || !strings.Contains(err.Error(), attempt.want) {
				t.Errorf("error = %v, want %q", err, attempt.want)
			}
		})
	}
}

func TestAWaitTakesItsTime(t *testing.T) {
	// The row covers the wait: that is how long the call took.
	server := openaitest.New(t, openaitest.Calls(openaitest.Call{ID: "a", Name: "refund"}), openaitest.Text("Done"))
	request := agentOver(server, asks("refund", "refunded", new([]string)))
	_, first, err := tryRun(request)
	var pause *ai.PauseError
	if !errors.As(err, &pause) {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	request.Resume = &ai.AgentResume{State: pause.State, Answer: json.RawMessage(`true`)}
	_, second := run(t, request)
	for _, entry := range callLog(append(first, second...)).Entries {
		if entry.Kind == ai.CallTool && (entry.DurationMs == nil || *entry.DurationMs < 30) {
			t.Errorf("entry = %+v", entry)
		}
	}
}
