// Package eino implements internal/ai.AgentRuntime on top of CloudWeGo Eino's
// Agent Development Kit (github.com/cloudwego/eino, Apache-2.0).
//
// It is a trial: the only package that imports that module, wired nowhere.
// The model and the tools stay KilasFlow's own, handed to Eino behind its
// interfaces, so every outgoing call still goes through safehttp and Eino never
// opens a connection or sees a credential.
package eino

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"

	"github.com/kilaslab/kilas-flow/internal/ai"
)

// Runtime runs the tool loop through adk.ChatModelAgent.
type Runtime struct {
	// Parallel runs the tool calls of one model turn at the same time.
	Parallel bool
}

var _ ai.AgentRuntime = Runtime{}

// New builds the trial runtime.
func New() Runtime { return Runtime{} }

const originalKey = "kilasflow_message"

// run is the state of one agent run. Eino calls the model and the tools from
// its own graph, so what KilasFlow's events, call log and result need is
// collected here, where those calls actually happen.
type run struct {
	request   ai.AgentRequest
	sink      ai.EventSink
	max       int
	mu        sync.Mutex
	result    ai.AgentResult
	iteration int
	call      *ai.CallEntry
	defs      []ai.ToolDefinition
	tools     map[string]ai.Tool
	messages  []ai.Message
	attempts  int
	retries   int
	final     *string
	bound     bool
	fatal     error
}

func (runtime Runtime) Run(ctx context.Context, request ai.AgentRequest, sink ai.EventSink) (ai.AgentResult, error) {
	if err := request.Validate(); err != nil {
		return ai.AgentResult{}, err
	}
	state := &run{request: request, sink: sink, max: request.MaxIterations, tools: map[string]ai.Tool{}, retries: request.OutputMaxRetries}
	if state.max <= 0 {
		state.max = ai.DefaultMaxIterations
	}
	if state.retries <= 0 {
		state.retries = ai.DefaultOutputMaxRetries
	}
	tools := make([]tool.BaseTool, 0, len(request.Tools)+1)
	for _, item := range request.Tools {
		definition := item.Definition()
		if definition.Name == "" {
			return ai.AgentResult{}, fmt.Errorf("every tool needs a name")
		}
		if _, duplicate := state.tools[definition.Name]; duplicate {
			return ai.AgentResult{}, fmt.Errorf("tool %q is attached more than once", definition.Name)
		}
		state.tools[definition.Name] = item
		state.defs = append(state.defs, definition)
		tools = append(tools, &toolAdapter{state: state, definition: definition, tool: item})
	}
	if request.OutputSchema != nil {
		if _, clash := state.tools[ai.FormatFinalJSONResponse]; clash {
			return ai.AgentResult{}, fmt.Errorf("tool %q is reserved for the output parser", ai.FormatFinalJSONResponse)
		}
		definition := ai.ToolDefinition{Name: ai.FormatFinalJSONResponse, Description: "Respond with the final answer in the requested format.", Parameters: request.OutputSchema}
		state.defs = append(state.defs, definition)
		tools = append(tools, &toolAdapter{state: state, definition: definition})
	}

	var opening, remembered []ai.Message
	if len(request.Conversation) > 0 {
		opening = append(opening, request.Conversation...)
	} else {
		if prompt := strings.TrimSpace(request.SystemPrompt); prompt != "" {
			opening = append(opening, ai.Message{Role: ai.RoleSystem, Content: prompt})
		}
		if request.Memory != nil {
			history, err := ai.LoadMemory(ctx, request.Memory, request.Session, request.SessionPolicy)
			if err != nil {
				return ai.AgentResult{}, fmt.Errorf("load memory: %w", err)
			}
			opening = append(opening, history...)
		}
		turn := ai.Message{Role: ai.RoleUser, Content: request.Input, Images: request.Images}
		opening = append(opening, turn)
		remembered = []ai.Message{turn}
	}

	for {
		answer, err := runtime.once(ctx, state, tools, opening)
		if state.fatal != nil {
			err = state.fatal
		}
		result := &state.result
		result.Messages = state.messages
		if err != nil && errors.Is(err, adk.ErrExceedMaxIterations) || state.bound {
			result.Output, result.MaxIterationsReached = ai.MaxIterationsMessage, true
			if state.bound {
				result.Output = answer.Content
			}
			return state.finish(ctx, append(remembered, ai.Message{Role: ai.RoleAssistant, Content: result.Output}))
		}
		if err != nil {
			sink.Emit(ai.Event{Kind: ai.EventAgentFailed, Iteration: max(state.iteration, 1), Error: err.Error()})
			return *result, err
		}
		if request.OutputSchema == nil {
			result.Output = answer.Content
			answer.ToolCalls = nil
			return state.finish(ctx, append(remembered, answer))
		}
		if state.final != nil {
			result.Output = *state.final
			return state.finish(ctx, append(remembered, ai.Message{Role: ai.RoleAssistant, Content: result.Output}))
		}
		// Eino's loop ends on a plain answer, whatever it says, so asking for a
		// correction is a second run over the conversation so far.
		value, invalid := ai.ParseAndValidateOutput(request.OutputSchema, answer.Content)
		if invalid == nil {
			encoded, err := json.Marshal(value)
			if err != nil {
				return *result, err
			}
			result.Output = string(encoded)
			return state.finish(ctx, append(remembered, ai.Message{Role: ai.RoleAssistant, Content: result.Output}))
		}
		state.attempts++
		if state.attempts > state.retries {
			err := fmt.Errorf("output did not match the required format: %w", invalid)
			sink.Emit(ai.Event{Kind: ai.EventAgentFailed, Iteration: state.iteration, Error: err.Error()})
			return *result, err
		}
		if state.iteration >= state.max {
			result.Output, result.MaxIterationsReached = ai.MaxIterationsMessage, true
			return state.finish(ctx, append(remembered, ai.Message{Role: ai.RoleAssistant, Content: result.Output}))
		}
		opening = append(state.messages, ai.Message{Role: ai.RoleUser, Content: "That response did not match the required format: " + invalid.Error() + ". Reply by calling " + ai.FormatFinalJSONResponse + " with the corrected arguments."})
	}
}

func (state *run) finish(ctx context.Context, remembered []ai.Message) (ai.AgentResult, error) {
	if state.request.Memory != nil {
		if err := ai.AppendMemory(ctx, state.request.Memory, state.request.Session, state.request.SessionPolicy, remembered...); err != nil {
			return state.result, err
		}
	}
	state.sink.Emit(ai.Event{Kind: ai.EventAgentCompleted, Iteration: state.iteration, Model: state.request.ModelName, Usage: &state.result.Usage})
	return state.result, nil
}

func (runtime Runtime) once(ctx context.Context, state *run, tools []tool.BaseTool, opening []ai.Message) (ai.Message, error) {
	if err := ctx.Err(); err != nil {
		return ai.Message{}, err
	}
	agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name: "kilasflow", Description: "KilasFlow AI Agent",
		Model:         &modelAdapter{state: state},
		MaxIterations: state.max - state.iteration,
		GenModelInput: func(_ context.Context, _ string, input *adk.AgentInput) ([]*schema.Message, error) {
			return input.Messages, nil
		},
		ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{
			Tools: tools, ExecuteSequentially: !runtime.Parallel,
			UnknownToolsHandler: state.unknownTool,
		}},
	})
	if err != nil {
		return ai.Message{}, err
	}
	input := make([]*schema.Message, 0, len(opening))
	for _, message := range opening {
		input = append(input, toEino(message))
	}
	events := adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, EnableStreaming: state.request.Stream}).Run(ctx, input)
	var failure error
	for {
		event, more := events.Next()
		if !more {
			break
		}
		if event.Err != nil && failure == nil {
			failure = event.Err
		}
		if event.Output != nil && event.Output.MessageOutput != nil && event.Output.MessageOutput.MessageStream != nil {
			event.Output.MessageOutput.MessageStream.Close()
		}
	}
	last := ai.Message{}
	if len(state.messages) > 0 {
		last = state.messages[len(state.messages)-1]
	}
	return last, failure
}

type modelAdapter struct{ state *run }

func (adapter *modelAdapter) Generate(ctx context.Context, input []*schema.Message, options ...model.Option) (*schema.Message, error) {
	return adapter.call(ctx, input, false)
}

func (adapter *modelAdapter) Stream(ctx context.Context, input []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	answer, err := adapter.call(ctx, input, true)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{answer}), nil
}

func (adapter *modelAdapter) call(ctx context.Context, input []*schema.Message, stream bool) (*schema.Message, error) {
	state, request := adapter.state, adapter.state.request
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	messages := make([]ai.Message, 0, len(input))
	for _, message := range input {
		messages = append(messages, fromEino(message))
	}
	state.iteration++
	iteration := state.iteration
	state.result.Iterations = iteration
	state.call = request.Calls.StartModel(iteration, request.ModelName, messages)
	state.sink.Emit(ai.Event{Kind: ai.EventModelStarted, Iteration: iteration, Model: request.ModelName, Call: state.call})
	wire := ai.ModelRequest{
		Model: request.ModelName, Messages: messages, Tools: state.defs,
		Temperature: request.Temperature, TopP: request.TopP,
		FrequencyPenalty: request.FrequencyPenalty, PresencePenalty: request.PresencePenalty,
		MaxTokens: request.MaxTokens, MaxRetries: request.MaxRetries, ReasoningEffort: request.ReasoningEffort,
		ResponseFormat: request.ResponseFormat, Timeout: request.RequestTimeout,
	}
	var response ai.ModelResponse
	var err error
	if stream {
		response, err = request.Model.Stream(ctx, wire, func(delta string) {
			if delta != "" {
				state.sink.Emit(ai.Event{Kind: ai.EventModelDelta, Iteration: iteration, Model: request.ModelName, Delta: delta})
			}
		})
	} else {
		response, err = request.Model.Complete(ctx, wire)
	}
	if err != nil {
		state.sink.Emit(ai.Event{Kind: ai.EventAgentFailed, Iteration: iteration, Model: request.ModelName, Error: err.Error(), Call: request.Calls.FinishModel(state.call, ai.ModelResponse{}, err)})
		state.fatal = fmt.Errorf("model turn %d: %w", iteration, err)
		return nil, state.fatal
	}
	state.result.Usage.Add(response.Usage)
	state.result.FinishReason = response.FinishReason
	usage := response.Usage
	state.sink.Emit(ai.Event{Kind: ai.EventModelCompleted, Iteration: iteration, Model: request.ModelName, Usage: &usage, Reasoning: response.Message.Reasoning, Call: request.Calls.FinishModel(state.call, response, nil)})
	answer := response.Message
	answer.Role = ai.RoleAssistant
	state.messages = append(messages, answer)
	sent := toEino(answer)
	if request.AnswerAtBound && iteration == state.max && len(answer.ToolCalls) > 0 && request.OutputSchema == nil {
		state.bound = true
		sent.ToolCalls = nil
	}
	return sent, nil
}

type toolAdapter struct {
	state      *run
	definition ai.ToolDefinition
	tool       ai.Tool
}

func (adapter *toolAdapter) Info(context.Context) (*schema.ToolInfo, error) {
	info := &schema.ToolInfo{Name: adapter.definition.Name, Desc: adapter.definition.Description}
	if len(adapter.definition.Parameters) > 0 {
		encoded, err := json.Marshal(adapter.definition.Parameters)
		if err != nil {
			return nil, err
		}
		parameters := &jsonschema.Schema{}
		if err := json.Unmarshal(encoded, parameters); err != nil {
			return nil, fmt.Errorf("tool %q: %w", adapter.definition.Name, err)
		}
		info.ParamsOneOf = schema.NewParamsOneOfByJSONSchema(parameters)
	}
	return info, nil
}

func (adapter *toolAdapter) InvokableRun(ctx context.Context, arguments string, _ ...tool.Option) (string, error) {
	state := adapter.state
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name, raw := adapter.definition.Name, json.RawMessage(arguments)
	if adapter.tool == nil {
		return adapter.answer(ctx, raw)
	}
	if len(strings.TrimSpace(arguments)) > 0 && !json.Valid(raw) {
		var value any
		message := fmt.Sprintf("arguments were not valid JSON: %s (%v); call %s again with a valid JSON object", arguments, json.Unmarshal(raw, &value), name)
		return state.refuse(name, raw, message), nil
	}
	state.mu.Lock()
	state.result.ToolCalls++
	state.mu.Unlock()
	output, usage, err := ai.InvokeToolUnder(ctx, state.request.Calls, state.call, state.iteration, adapter.tool, raw, state.sink)
	state.mu.Lock()
	state.result.Usage.Add(usage)
	state.mu.Unlock()
	if err != nil {
		output = "tool failed: " + err.Error()
	}
	return output, nil
}

func (adapter *toolAdapter) answer(ctx context.Context, arguments json.RawMessage) (string, error) {
	state := adapter.state
	state.result.ToolCalls++
	call := state.request.Calls.StartTool(parentOf(state.call), state.iteration, adapter.definition.Name, arguments)
	state.sink.Emit(ai.Event{Kind: ai.EventToolStarted, Iteration: state.iteration, Tool: adapter.definition.Name, Call: call})
	value, err := ai.ParseAndValidateOutput(state.request.OutputSchema, string(arguments))
	if err == nil {
		encoded, marshalErr := json.Marshal(value)
		if marshalErr != nil {
			return "", marshalErr
		}
		final := string(encoded)
		state.final = &final
		state.sink.Emit(ai.Event{Kind: ai.EventToolCompleted, Iteration: state.iteration, Tool: adapter.definition.Name, Detail: arguments, Call: state.request.Calls.FinishTool(call, final, "")})
		return final, adk.SetToolReturnDirectly(ctx)
	}
	state.sink.Emit(ai.Event{Kind: ai.EventToolFailed, Iteration: state.iteration, Tool: adapter.definition.Name, Error: err.Error(), Call: state.request.Calls.FinishTool(call, "", err.Error())})
	state.attempts++
	if state.attempts > state.retries {
		state.fatal = fmt.Errorf("output did not match the required format: %w", err)
		return "", state.fatal
	}
	return "Those arguments did not match the required format: " + err.Error() + ". Call " + ai.FormatFinalJSONResponse + " again with corrected arguments.", nil
}

func (state *run) unknownTool(_ context.Context, name, arguments string) (string, error) {
	names := make([]string, 0, len(state.defs))
	for _, definition := range state.defs {
		names = append(names, definition.Name)
	}
	message := fmt.Sprintf("tool %q is not available; available tools: %s", name, strings.Join(names, ", "))
	if len(names) == 0 {
		message = fmt.Sprintf("tool %q is not available; this agent has no tools", name)
	}
	return state.refuse(name, json.RawMessage(arguments), message), nil
}

func (state *run) refuse(name string, arguments json.RawMessage, message string) string {
	state.mu.Lock()
	state.result.ToolCalls++
	state.mu.Unlock()
	detail := arguments
	if !json.Valid(arguments) {
		detail, _ = json.Marshal(string(arguments))
	}
	call := state.request.Calls.StartTool(parentOf(state.call), state.iteration, name, arguments)
	state.sink.Emit(ai.Event{Kind: ai.EventToolStarted, Iteration: state.iteration, Tool: name, Detail: detail, Call: call})
	state.sink.Emit(ai.Event{Kind: ai.EventToolFailed, Iteration: state.iteration, Tool: name, Error: message, Call: state.request.Calls.FinishTool(call, "", message)})
	return message
}

func parentOf(call *ai.CallEntry) string {
	if call == nil {
		return ""
	}
	return call.ID
}

func toEino(message ai.Message) *schema.Message {
	converted := &schema.Message{
		Role: schema.RoleType(message.Role), Content: message.Content, Name: message.Name,
		ToolCallID: message.ToolCallID, ReasoningContent: message.Reasoning,
		// What Eino's message has no field for (images as data URIs, a
		// provider's signed thinking blocks) travels beside it.
		Extra: map[string]any{originalKey: message},
	}
	for _, call := range message.ToolCalls {
		converted.ToolCalls = append(converted.ToolCalls, schema.ToolCall{ID: call.ID, Type: "function", Function: schema.FunctionCall{Name: call.Name, Arguments: string(call.Arguments)}})
	}
	return converted
}

func fromEino(message *schema.Message) ai.Message {
	if original, ok := message.Extra[originalKey].(ai.Message); ok {
		return original
	}
	return ai.Message{Role: ai.Role(message.Role), Content: message.Content, Name: message.ToolName, ToolCallID: message.ToolCallID}
}
