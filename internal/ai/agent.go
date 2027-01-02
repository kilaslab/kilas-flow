package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// invokeTool runs a tool call whose start is already announced, and announces
// how it ended.
func invokeTool(ctx context.Context, calls *CallRecorder, started *CallEntry, iteration int, tool Tool, call ToolCall, sink EventSink) (string, Usage, error) {
	return finishTool(ctx, calls, started, iteration, call, sink, func(ctx context.Context) (string, error) {
		return tool.Invoke(ctx, call.Arguments)
	})
}

// finishTool runs the work of an announced tool call and announces how it
// ended, or that it waits.
func finishTool(ctx context.Context, calls *CallRecorder, started *CallEntry, iteration int, call ToolCall, sink EventSink, work func(context.Context) (string, error)) (string, Usage, error) {
	ctx, spent := withToolUsage(ctx)
	ctx, scope := withCallScope(ctx, calls, started, func(made []CallEntry) {
		sink.Emit(Event{Kind: EventToolProgress, Iteration: iteration, Tool: call.Name, Nested: made})
	})
	output, err := work(ctx)
	var pause *PauseError
	if errors.As(err, &pause) {
		sink.Emit(Event{
			Kind: EventToolWaiting, Iteration: iteration, Tool: call.Name,
			Call: calls.WaitTool(started), Nested: scope.calls(),
		})
		return "", spent.total(), err
	}
	if err != nil {
		// The model is told why a tool failed, and a service that repeats the
		// request it refused repeats the key it was sent. Withheld here, before
		// the text goes to a model provider, an answer or a live event.
		err = calls.withhold(err)
		sink.Emit(Event{
			Kind: EventToolFailed, Iteration: iteration, Tool: call.Name, Error: err.Error(),
			Call: calls.FinishTool(started, "", err.Error()), Nested: scope.calls(),
		})
		return "", spent.total(), err
	}
	sink.Emit(Event{
		Kind: EventToolCompleted, Iteration: iteration, Tool: call.Name,
		Detail: jsonString(output),
		Call:   calls.FinishTool(started, output, ""), Nested: scope.calls(),
	})
	return output, spent.total(), nil
}

// InvokeTool runs one tool for an agent whose loop is not LoopRuntime's, logged
// and announced the way that one's calls are. iteration counts the calls.
func InvokeTool(ctx context.Context, calls *CallRecorder, iteration int, tool Tool, arguments json.RawMessage, sink EventSink) (string, error) {
	if len(bytes.TrimSpace(arguments)) == 0 {
		arguments = json.RawMessage("{}")
	}
	if err := argumentsError(arguments); err != nil {
		return "", fmt.Errorf("arguments were not valid JSON: %w", err)
	}
	call := ToolCall{Name: tool.Definition().Name, Arguments: arguments}
	started := calls.StartTool("", iteration, call.Name, arguments)
	sink.Emit(Event{Kind: EventToolStarted, Iteration: iteration, Tool: call.Name, Detail: arguments, Call: started})
	output, _, err := invokeTool(ctx, calls, started, iteration, tool, call, sink)
	return output, err
}

// FinishToolCall is InvokeTool for a caller that has announced the start itself,
// because it checks something between the two.
func FinishToolCall(ctx context.Context, calls *CallRecorder, started *CallEntry, tool Tool, arguments json.RawMessage, sink EventSink) (string, error) {
	output, _, err := invokeTool(ctx, calls, started, 0, tool, ToolCall{Name: tool.Definition().Name, Arguments: arguments}, sink)
	return output, err
}

// LoadMemory reads a conversation under a memory node's bounds, starting at a
// turn a conversation can start with.
func LoadMemory(ctx context.Context, memory Memory, session SessionKey, policy Retention) ([]Message, error) {
	return loadSessionMemory(ctx, AgentRequest{Memory: memory, Session: session, SessionPolicy: policy})
}

// AppendMemory adds turns to a conversation under a memory node's bounds.
func AppendMemory(ctx context.Context, memory Memory, session SessionKey, policy Retention, turns ...Message) error {
	return appendSessionMemory(ctx, AgentRequest{Memory: memory, Session: session, SessionPolicy: policy}, turns)
}

// MaxIterationsMessage is what an agent that cannot converge answers with, in
// n8n's own words, so a workflow reading the output sees the same string it
// would see there.
const MaxIterationsMessage = "Agent stopped due to max iterations."

// parseFormatArguments decodes one format-tool call's arguments and
// validates them against the schema.
func parseFormatArguments(schema map[string]any, arguments json.RawMessage) (any, error) {
	raw := strings.TrimSpace(string(arguments))
	if raw == "" {
		return nil, fmt.Errorf("output is empty; raw output: %s", string(arguments))
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return nil, fmt.Errorf("output is not valid JSON: %w; raw output: %s", err, string(arguments))
	}
	if inner, wrapped := wrappedOutput(schema, value); wrapped {
		return inner, nil
	}
	value, err := validOutput(schema, value)
	if err != nil {
		return nil, fmt.Errorf("%w; raw output: %s", err, string(arguments))
	}
	return value, nil
}

// PolicyMemory is a Memory that enforces per-session retention bounds handed
// to it with each call. A store implementing only Memory keeps its own
// constructor bounds; the loop prefers the policy form when it is there so
// two memory nodes with different bounds retain different amounts.
type PolicyMemory interface {
	Memory
	LoadWithPolicy(ctx context.Context, session SessionKey, retention Retention) ([]Message, error)
	AppendWithPolicy(ctx context.Context, session SessionKey, messages []Message, retention Retention) error
}

func loadSessionMemory(ctx context.Context, request AgentRequest) ([]Message, error) {
	var (
		history []Message
		err     error
	)
	if policy, ok := request.Memory.(PolicyMemory); ok {
		history, err = policy.LoadWithPolicy(ctx, request.Session, request.SessionPolicy)
	} else {
		history, err = request.Memory.Load(ctx, request.Session)
	}
	if err != nil {
		return nil, err
	}
	// Whatever the store kept, a window that opens with a tool result or with
	// an assistant turn asking for tools is not a conversation. Dropping those
	// leading turns is the difference between a history the provider accepts
	// and a 400 the user cannot explain.
	for index, message := range history {
		if message.OpensATurn() {
			// An odd number of messages to keep cuts a question off and leaves its
			// answer, which some models refuse at the start of a conversation.
			if kept := request.SessionPolicy.MaxMessages; kept > 1 && len(history) >= kept &&
				message.Role == RoleAssistant && index+1 < len(history) && history[index+1].Role == RoleUser {
				index++
			}
			return history[index:], nil
		}
	}
	return nil, nil
}

func appendSessionMemory(ctx context.Context, request AgentRequest, turns []Message) error {
	if request.Memory == nil {
		return nil
	}
	// Only turns that can be replayed are stored. A tool result or an
	// assistant turn asking for tools is meaningful only beside the message
	// that introduced it, and a stored picture would be re-sent with every
	// later turn of the conversation. Thinking is sent back only within the
	// run whose tool turn it produced, so it is not stored either.
	remembered := make([]Message, 0, len(turns))
	for _, turn := range turns {
		if turn.Role != RoleUser && turn.Role != RoleAssistant {
			continue
		}
		if turn.Role == RoleAssistant && len(turn.ToolCalls) > 0 {
			continue
		}
		if turn.Role == RoleUser && strings.TrimSpace(turn.Content) == "" && len(turn.Images) > 0 {
			// Without its pictures nothing would be left of the turn, and an
			// API refuses a message with no content, so the conversation
			// would fail from then on.
			turn.Content = fmt.Sprintf("[%d picture(s)]", len(turn.Images))
		}
		turn.Images = nil
		turn.Reasoning, turn.ReasoningField, turn.ReasoningBlocks = "", "", nil
		remembered = append(remembered, turn)
	}
	if len(remembered) == 0 {
		return nil
	}
	if policy, ok := request.Memory.(PolicyMemory); ok {
		if err := policy.AppendWithPolicy(ctx, request.Session, remembered, request.SessionPolicy); err != nil {
			return fmt.Errorf("append memory: %w", err)
		}
		return nil
	}
	if err := request.Memory.Append(ctx, request.Session, remembered); err != nil {
		return fmt.Errorf("append memory: %w", err)
	}
	return nil
}

// unknownToolMessage answers a call to a name no attached tool has, listing
// the names the model was offered so it can retry with one of them.
func unknownToolMessage(name string, definitions []ToolDefinition) string {
	if len(definitions) == 0 {
		return fmt.Sprintf("tool %q is not available; this agent has no tools", name)
	}
	names := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		names = append(names, definition.Name)
	}
	return fmt.Sprintf("tool %q is not available; available tools: %s", name, strings.Join(names, ", "))
}

// CutAtTokenLimit reports a finish reason that says the token limit ended the
// answer: "length" from an OpenAI-compatible provider, "max_tokens" from
// Anthropic.
func CutAtTokenLimit(finishReason string) bool {
	return finishReason == "length" || finishReason == "max_tokens"
}

// TokenLimitError is an answer the token limit cut before it was complete.
// limit is the bound the request sent; zero sent none, so the provider's own
// default was the limit.
func TokenLimitError(limit int) error {
	bound := "the provider's default limit"
	if limit > 0 {
		bound = fmt.Sprintf("maxTokens %d", limit)
	}
	return fmt.Errorf("the model stopped at the token limit (%s) before finishing its answer; "+
		"raise the model node's Maximum number of tokens option", bound)
}

// argumentsError reports why a tool call's argument text is not JSON. No text
// at all is not an error: it is how a parameterless tool is called.
func argumentsError(arguments json.RawMessage) error {
	if len(bytes.TrimSpace(arguments)) == 0 || json.Valid(arguments) {
		return nil
	}
	var value any
	return json.Unmarshal(arguments, &value)
}

// argumentsDetail is a call's arguments as event detail. Detail must be JSON,
// so text that does not parse travels as a JSON string rather than taking the
// event that carries it down with it.
func argumentsDetail(arguments json.RawMessage) json.RawMessage {
	if argumentsError(arguments) != nil {
		return jsonString(string(arguments))
	}
	return arguments
}

func jsonString(value string) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return encoded
}
