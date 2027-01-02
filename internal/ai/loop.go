package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/kilaslab/kilas-flow/internal/panics"
)

// LoopRuntime is the built-in AgentRuntime: a deterministic tool loop.
//
// It lives behind AgentRuntime like any other implementation, so replacing it
// with a framework-backed runtime is a composition change rather than an
// engine change.
type LoopRuntime struct{}

var _ AgentRuntime = LoopRuntime{}

// NewLoopRuntime constructs the built-in runtime.
func NewLoopRuntime() LoopRuntime { return LoopRuntime{} }

// Run drives model turns and tool calls until the model answers without asking
// for another tool, or the iteration bound is reached.
func (LoopRuntime) Run(ctx context.Context, request AgentRequest, sink EventSink) (AgentResult, error) {
	run, err := newAgentLoop(ctx, request, sink)
	if err != nil {
		return AgentResult{}, err
	}
	if request.Resume != nil {
		return run.resume(ctx, *request.Resume)
	}
	return run.drive(ctx, 1)
}

// agentLoop is one run of LoopRuntime.
type agentLoop struct {
	request       AgentRequest
	sink          EventSink
	maxIterations int

	// tools are the attached tools by name and attached their definitions, in
	// the order they were connected.
	tools       map[string]Tool
	attached    []ToolDefinition
	definitions map[string]ToolDefinition
	// searching is on when the model finds its tools by searching for them,
	// and loaded are the ones it has found, in the order it found them.
	searching bool
	loaded    []string

	outputSchema  map[string]any
	outputRetries int
	// outputAttempts counts parser answers that failed schema validation,
	// across both format-tool calls and plain-text fallbacks.
	outputAttempts int

	// messages is the conversation as the model is sent it.
	messages []Message
	// transcript is the whole conversation. It is the same as messages until
	// a summary replaces part of those.
	transcript []Message
	// shortened says a summary has replaced part of messages.
	shortened bool
	// requestIndex is where in messages the turn this run answers stands.
	requestIndex int
	// remembered is what this run contributes to the conversation: the human
	// turn and the final answer, with the tool steps and repair prompts left
	// out. Saving those is what produced histories a provider refuses — an
	// assistant turn asking for the format tool with no result answering it,
	// and a window whose first message was a tool result.
	remembered []Message

	result AgentResult
	// onFallback is set once the main model has failed: the rest of the run
	// stays with the fallback, so a provider that is down is not waited for
	// again on every turn.
	onFallback bool
	// toolsRun counts the attached tools that ran, for Limits.ToolCalls; the
	// loop's own tools (the plan, the search, the format) are not counted.
	toolsRun int
	// counted is how many of messages the last model call was sent, and
	// countedTokens what the provider said they and its answer came to.
	counted, countedTokens int
	summaryFailures        int
	// spokeIn is the last iteration that streamed text, 0 before any did.
	spokeIn int
	// cutCall is the ID of the call the token limit cut on the last turn.
	cutCall string
}

func newAgentLoop(ctx context.Context, request AgentRequest, sink EventSink) (*agentLoop, error) {
	if err := request.Validate(); err != nil {
		return nil, err
	}
	loop := &agentLoop{
		request: request, sink: sink, maxIterations: request.MaxIterations,
		tools:       make(map[string]Tool, len(request.Tools)),
		definitions: make(map[string]ToolDefinition, len(request.Tools)),
	}
	if loop.maxIterations <= 0 {
		loop.maxIterations = DefaultMaxIterations
	}
	for _, tool := range request.Tools {
		definition := tool.Definition()
		if definition.Name == "" {
			return nil, fmt.Errorf("every tool needs a name")
		}
		if _, duplicate := loop.tools[definition.Name]; duplicate {
			// Two tools with one name make the model's choice ambiguous, and
			// silently picking one would be worse than refusing.
			return nil, fmt.Errorf("tool %q is attached more than once", definition.Name)
		}
		loop.tools[definition.Name] = tool
		loop.definitions[definition.Name] = definition
		loop.attached = append(loop.attached, definition)
	}
	if err := request.Controls.checkReserved(loop.tools); err != nil {
		return nil, err
	}
	loop.searching = request.Controls.searches(len(loop.attached))
	// A parser changes only the stop condition: the synthetic tool is defined
	// to the model but never enters the invocable tool map, so answering
	// through it ends the run instead of starting another tool turn.
	loop.outputSchema = request.OutputSchema
	loop.outputRetries = request.OutputMaxRetries
	if loop.outputSchema != nil {
		if loop.outputRetries <= 0 {
			loop.outputRetries = DefaultOutputMaxRetries
		}
		if _, clash := loop.tools[FormatFinalJSONResponse]; clash {
			return nil, fmt.Errorf("tool %q is reserved for the output parser", FormatFinalJSONResponse)
		}
	}
	if request.Resume != nil {
		// The conversation comes back with the paused run, its history included.
		return loop, nil
	}
	if err := loop.open(ctx); err != nil {
		return nil, err
	}
	return loop, nil
}

// open builds the conversation the run starts from.
func (loop *agentLoop) open(ctx context.Context) error {
	request := loop.request
	messages := make([]Message, 0, 8)
	if len(request.Conversation) > 0 {
		// The caller's own message list, copied so the turns this run adds
		// never write into the caller's slice. Validate has refused memory
		// beside it, so nothing is remembered.
		if request.Controls.Plan {
			messages = append(messages, Message{Role: RoleSystem, Content: planInstructions})
		}
		messages = append(messages, request.Conversation...)
		loop.requestIndex = len(messages) - 1
		for index := len(messages) - 1; index >= 0; index-- {
			if messages[index].Role == RoleUser {
				loop.requestIndex = index
				break
			}
		}
	} else {
		prompt := strings.TrimSpace(request.SystemPrompt)
		if request.Controls.Plan {
			prompt = strings.TrimSpace(prompt + "\n\n" + planInstructions)
		}
		if prompt != "" {
			messages = append(messages, Message{Role: RoleSystem, Content: prompt})
		}
		// History is loaded after the system prompt so a stored conversation
		// cannot displace the instructions this run was configured with.
		if request.Memory != nil {
			history, err := loadSessionMemory(ctx, request)
			if err != nil {
				return fmt.Errorf("load memory: %w", err)
			}
			messages = append(messages, history...)
		}
		userTurn := Message{Role: RoleUser, Content: request.Input, Images: request.Images}
		messages = append(messages, userTurn)
		loop.remembered = []Message{userTurn}
		loop.requestIndex = len(messages) - 1
	}
	loop.messages = messages
	loop.transcript = append([]Message(nil), messages...)
	return nil
}

// add appends a turn to the conversation.
func (loop *agentLoop) add(message Message) {
	loop.messages = append(loop.messages, message)
	loop.transcript = append(loop.transcript, message)
}

// drive takes the run from its turn first to its end.
func (loop *agentLoop) drive(ctx context.Context, first int) (AgentResult, error) {
	for iteration := first; iteration <= loop.maxIterations; iteration++ {
		if err := ctx.Err(); err != nil {
			loop.sink.Emit(Event{Kind: EventAgentFailed, Iteration: iteration, Error: err.Error()})
			return loop.result, err
		}
		loop.result.Iterations = iteration
		loop.summarize(ctx, iteration)

		response, modelCall, err := loop.turn(ctx, iteration)
		if err != nil {
			return loop.result, err
		}
		assistant := response.Message
		assistant.Role = RoleAssistant
		loop.add(assistant)
		if loop.cutAgain(assistant.ToolCalls) {
			return loop.failCut(iteration)
		}

		// A caller counting its bound in model calls ends on the last call the
		// bound allows, with that call's own answer: the tools it asked for
		// would run with no model call left to read what they return.
		boundAnswer := loop.request.AnswerAtBound && iteration == loop.maxIterations && len(assistant.ToolCalls) > 0 && loop.outputSchema == nil
		if len(assistant.ToolCalls) == 0 || boundAnswer {
			if loop.outputSchema == nil {
				loop.result.MaxIterationsReached = boundAnswer
				// The answer is remembered without the tool calls no result
				// will ever answer, which a provider would refuse next time.
				reply := assistant
				reply.ToolCalls = nil
				return loop.finish(ctx, iteration, assistant.Content, reply)
			}
			// A smaller model answered in plain text without calling the
			// format tool. Validating the text is the first retry step: it
			// costs nothing when the model merely forgot the wrapper and
			// saves a whole extra model call.
			value, validationErr := ParseAndValidateOutput(loop.outputSchema, assistant.Content)
			if validationErr == nil {
				return loop.finishStructured(ctx, iteration, value)
			}
			if CutAtTokenLimit(response.FinishReason) {
				return loop.failCut(iteration)
			}
			loop.outputAttempts++
			if loop.outputAttempts > loop.outputRetries {
				return loop.failStructured(iteration, validationErr)
			}
			if stopped, result, err := loop.stopAtLimit(ctx, iteration); stopped {
				return result, err
			}
			loop.add(Message{Role: RoleUser, Content: "That response did not match the required format: " + validationErr.Error() + ". Reply by calling " + FormatFinalJSONResponse + " with the corrected arguments."})
			continue
		}

		// A structured answer is a tool call too, and is kept like any answer:
		// a limit reached by the turn that gave it does not throw it away.
		if !loop.asksForFormat(assistant.ToolCalls) {
			if stopped, result, err := loop.stopAtLimit(ctx, iteration); stopped {
				return result, err
			}
		}
		// A tool call belongs to the model call that asked for it.
		parentID := ""
		if modelCall != nil {
			parentID = modelCall.ID
		}
		if done, result, err := loop.runCalls(ctx, iteration, parentID, assistant.ToolCalls); done {
			return result, err
		}
	}

	// Reaching the bound is a real outcome, not a crash: a model that keeps
	// asking for tools is answered the way n8n answers it, so the workflow
	// continues with a stated fallback instead of failing and taking the chat
	// reply with it. The partial conversation is still returned for an
	// inspector.
	//
	// The flag travels with the fallback: only the runtime knows the bound was
	// reached, and the caller must not have to recognise the sentence.
	loop.result.MaxIterationsReached = true
	loop.sayInstead(loop.maxIterations, MaxIterationsMessage)
	return loop.finish(ctx, loop.maxIterations, MaxIterationsMessage, Message{Role: RoleAssistant, Content: MaxIterationsMessage})
}

// finish ends the run with an answer and remembers it.
func (loop *agentLoop) finish(ctx context.Context, iteration int, output string, reply Message) (AgentResult, error) {
	loop.result.Output = output
	loop.result.Messages = loop.transcript
	loop.remembered = append(loop.remembered, reply)
	if err := appendSessionMemory(ctx, loop.request, loop.remembered); err != nil {
		return loop.result, err
	}
	loop.sink.Emit(Event{Kind: EventAgentCompleted, Iteration: iteration, Model: loop.settings().Model, Usage: &loop.result.Usage})
	return loop.result, nil
}

// finishStructured ends a parser run with the validated answer. Output is
// the canonical JSON of the arguments, so the node reading the result
// carries the parsed object rather than a JSON string.
//
// What is remembered is the human turn and this answer, never the assistant
// turn that called the format tool: that call has no result answering it, and
// a provider that enforces message order rejects the history it would produce
// the next time the session is used.
func (loop *agentLoop) finishStructured(ctx context.Context, iteration int, value any) (AgentResult, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return loop.result, err
	}
	return loop.finish(ctx, iteration, string(encoded), Message{Role: RoleAssistant, Content: string(encoded)})
}

// failStructured fails a parser run that exhausted its retries, carrying
// both the validation error and the raw text so the failure is diagnosable.
func (loop *agentLoop) failStructured(iteration int, validationErr error) (AgentResult, error) {
	err := fmt.Errorf("output did not match the required format: %w", validationErr)
	loop.sink.Emit(Event{Kind: EventAgentFailed, Iteration: iteration, Error: err.Error()})
	loop.result.Messages = loop.transcript
	return loop.result, err
}

// failCut fails a run whose answer the token limit cut: a repair would be
// asked for with the same limit, paid for, and cut again.
func (loop *agentLoop) failCut(iteration int) (AgentResult, error) {
	err := TokenLimitError(loop.settings().MaxTokens)
	loop.sink.Emit(Event{Kind: EventAgentFailed, Iteration: iteration, Model: loop.settings().Model, Error: err.Error()})
	loop.result.Messages = loop.transcript
	return loop.result, err
}

// cutAgain notes the tool call the token limit cut, which is the turn's last
// and is refused rather than run with what had arrived. It reports whether the
// turn before was cut in a call too.
func (loop *agentLoop) cutAgain(calls []ToolCall) bool {
	before := loop.cutCall
	loop.cutCall = ""
	if !CutAtTokenLimit(loop.result.FinishReason) || len(calls) == 0 {
		return false
	}
	last := calls[len(calls)-1]
	if json.Valid(last.Arguments) || (loop.outputSchema != nil && last.Name == FormatFinalJSONResponse) {
		return false
	}
	loop.cutCall = last.ID
	return before != ""
}

// spend adds usage to the run's.
func (loop *agentLoop) spend(usage Usage) {
	loop.result.Usage.Add(usage)
	loop.result.Cost = loop.request.Controls.Limits.cost(loop.result.Usage)
}

// stopAtLimit ends the run when what it has spent has reached a limit.
func (loop *agentLoop) stopAtLimit(ctx context.Context, iteration int) (bool, AgentResult, error) {
	reason, message := loop.request.Controls.Limits.reached(loop.result.Usage)
	if reason == "" {
		return false, AgentResult{}, nil
	}
	loop.result.StoppedBy = reason
	loop.sayInstead(iteration, message)
	result, err := loop.finish(ctx, iteration, message, Message{Role: RoleAssistant, Content: message})
	return true, result, err
}

// say adds text to a streamed answer. What an earlier turn wrote before it
// called a tool is a paragraph of its own.
func (loop *agentLoop) say(iteration int, text string) {
	if loop.spokeIn != 0 && loop.spokeIn != iteration {
		text = "\n\n" + text
	}
	loop.spokeIn = iteration
	loop.sink.Emit(Event{Kind: EventModelDelta, Iteration: iteration, Model: loop.settings().Model, Delta: text})
}

// sayInstead streams the answer a bound gives in the model's place, which
// whoever reads the stream would otherwise never see.
func (loop *agentLoop) sayInstead(iteration int, answer string) {
	if !loop.request.Stream {
		return
	}
	if loop.spokeIn == iteration {
		answer = "\n\n" + answer
	}
	loop.say(iteration, answer)
}

// settings are the active model's name, knobs and bounds.
func (loop *agentLoop) settings() ModelRequest {
	if loop.onFallback {
		return loop.request.Controls.Fallback.Settings
	}
	request := loop.request
	return ModelRequest{
		Model: request.ModelName, Temperature: request.Temperature, TopP: request.TopP,
		FrequencyPenalty: request.FrequencyPenalty, PresencePenalty: request.PresencePenalty,
		MaxTokens: request.MaxTokens, MaxRetries: request.MaxRetries,
		ReasoningEffort: request.ReasoningEffort,
		ResponseFormat:  request.ResponseFormat,
		ResponseSchema:  request.ResponseSchema,
		Timeout:         request.RequestTimeout,
	}
}

func (loop *agentLoop) model() ChatModel {
	if loop.onFallback {
		return loop.request.Controls.Fallback.Model
	}
	return loop.request.Model
}

// offered is what the model may call on this turn and how free it is to.
func (loop *agentLoop) offered(iteration int) ([]ToolDefinition, ToolChoice) {
	controls := loop.request.Controls
	formatTool := func(definitions []ToolDefinition) []ToolDefinition {
		if loop.outputSchema == nil {
			return definitions
		}
		return append(definitions, ToolDefinition{
			Name:        FormatFinalJSONResponse,
			Description: "Respond with the final answer in the requested format.",
			Parameters:  formatToolParameters(loop.outputSchema),
		})
	}
	// With its tool calls spent the model is left only the way to answer.
	spent := controls.Limits.ToolCalls > 0 && loop.toolsRun >= controls.Limits.ToolCalls
	if spent && loop.outputSchema != nil {
		return formatTool(nil), ""
	}
	definitions := make([]ToolDefinition, 0, len(loop.attached)+3)
	if controls.Plan {
		definitions = append(definitions, planDefinition())
	}
	if loop.searching {
		names := make([]string, 0, len(loop.attached))
		for _, definition := range loop.attached {
			names = append(names, definition.Name)
		}
		definitions = append(definitions, searchDefinition(names))
		for _, name := range loop.loaded {
			definitions = append(definitions, loop.definitions[name])
		}
	} else {
		definitions = append(definitions, loop.attached...)
	}
	if spent {
		return definitions, ToolChoiceNone
	}
	if controls.ForceFirstTool && iteration == 1 && len(loop.attached) > 0 {
		// The format tool stays out: calling it would be answering, which is
		// what the first turn is being kept from.
		return definitions, ToolChoiceRequired
	}
	return formatTool(definitions), ""
}

// turn makes one model call, handing it to the fallback model when the main
// one fails.
func (loop *agentLoop) turn(ctx context.Context, iteration int) (ModelResponse, *CallEntry, error) {
	var mainErr error
	mainName := loop.settings().Model
	for {
		settings := loop.settings()
		request := settings
		request.Messages = loop.messages
		request.Tools, request.ToolChoice = loop.offered(iteration)
		call := loop.request.Calls.StartModel(iteration, settings.Model, loop.messages)
		loop.sink.Emit(Event{Kind: EventModelStarted, Iteration: iteration, Model: settings.Model, Call: call})

		var response ModelResponse
		var err error
		streamed := false
		if loop.request.Stream {
			response, err = loop.model().Stream(ctx, request, func(delta string) {
				if delta == "" {
					return
				}
				streamed = true
				loop.say(iteration, delta)
			})
		} else {
			response, err = loop.model().Complete(ctx, request)
		}
		if err == nil {
			loop.spend(response.Usage)
			loop.result.FinishReason = response.FinishReason
			loop.counted = len(loop.messages)
			loop.countedTokens = response.Usage.PromptTokens + response.Usage.CompletionTokens
			usage := response.Usage
			loop.sink.Emit(Event{
				Kind: EventModelCompleted, Iteration: iteration, Model: settings.Model,
				Usage: &usage, Reasoning: response.Message.Reasoning,
				Call: loop.request.Calls.FinishModel(call, response, nil),
			})
			return response, call, nil
		}

		failed := loop.request.Calls.FinishModel(call, ModelResponse{}, err)
		// A cancelled or timed-out run is not the model's failure, and the
		// fallback would be cancelled with it.
		if loop.onFallback || loop.request.Controls.Fallback == nil || ctx.Err() != nil {
			loop.sink.Emit(Event{Kind: EventAgentFailed, Iteration: iteration, Model: settings.Model, Error: err.Error(), Call: failed})
			if mainErr != nil {
				return ModelResponse{}, nil, fmt.Errorf("model turn %d: %s failed: %w; the fallback model %s failed too: %w", iteration, mainName, mainErr, settings.Model, err)
			}
			return ModelResponse{}, nil, fmt.Errorf("model turn %d: %w", iteration, err)
		}
		loop.sink.Emit(Event{Kind: EventModelFailed, Iteration: iteration, Model: settings.Model, Error: err.Error(), Call: failed})
		mainErr = err
		loop.onFallback, loop.result.UsedFallback = true, true
		loop.request.Calls.RestartConversation()
		if streamed {
			// Whoever reads the stream has half an answer that will not be
			// finished; the fallback's own starts on a new line.
			loop.say(iteration, "\n\n")
		}
	}
}

// contextTokens is what the next request will hold: what the provider counted
// on the last one, and an estimate of what was added since.
func (loop *agentLoop) contextTokens() int {
	if loop.countedTokens == 0 {
		return estimateTokens(loop.messages)
	}
	// The answer is counted already and is the first message added.
	added := loop.counted + 1
	if added > len(loop.messages) {
		added = len(loop.messages)
	}
	return loop.countedTokens + estimateTokens(loop.messages[added:])
}

// summarize shortens the conversation when the next request would be over the
// size the agent was given. A summary that fails costs the run nothing but
// its attempt: the whole conversation is sent as it would have been.
func (loop *agentLoop) summarize(ctx context.Context, iteration int) {
	limit := loop.request.Controls.SummarizeAbove
	if limit <= 0 || loop.summaryFailures >= maxSummaryFailures || loop.contextTokens() <= limit {
		return
	}
	instructions, replaced, turn, rest := splitForSummary(loop.messages, loop.requestIndex, limit/4)
	// Shortening a few lines, or a summary alone, would cost a call and save
	// nothing.
	if len(replaced) < 2 || estimateTokens(replaced) <= limit/10 {
		return
	}
	settings := loop.settings()
	request := settings
	request.ResponseFormat, request.ResponseSchema = "", nil
	request.Messages = []Message{
		{Role: RoleSystem, Content: summaryInstructions},
		{Role: RoleUser, Content: "The conversation to summarize:\n\n" + summaryTranscript(replaced, limit*bytesPerToken)},
	}
	call := loop.request.Calls.StartSummary(iteration, settings.Model, request.Messages)
	loop.sink.Emit(Event{Kind: EventModelStarted, Iteration: iteration, Model: settings.Model, Call: call})
	response, err := loop.model().Complete(ctx, request)
	if err == nil && strings.TrimSpace(response.Message.Content) == "" {
		err = errors.New("the model returned an empty summary")
	}
	if err != nil {
		loop.summaryFailures++
		loop.sink.Emit(Event{
			Kind: EventModelFailed, Iteration: iteration, Model: settings.Model, Error: err.Error(),
			Call: loop.request.Calls.FinishModel(call, ModelResponse{}, err),
		})
		return
	}
	loop.spend(response.Usage)
	usage := response.Usage
	loop.sink.Emit(Event{
		Kind: EventModelCompleted, Iteration: iteration, Model: settings.Model, Usage: &usage,
		Call: loop.request.Calls.FinishModel(call, response, nil),
	})
	shortened := make([]Message, 0, len(instructions)+len(rest)+2)
	shortened = append(shortened, instructions...)
	// A user turn rather than instructions: what it retells came from users
	// and tools, and must not gain the system prompt's authority.
	shortened = append(shortened, Message{Role: RoleUser, Content: summaryPrefix + strings.TrimSpace(response.Message.Content)}, turn)
	loop.requestIndex = len(shortened) - 1
	loop.messages = append(shortened, rest...)
	loop.shortened = true
	loop.counted, loop.countedTokens = 0, 0
	loop.request.Calls.RestartConversation()
}

func (loop *agentLoop) asksForFormat(calls []ToolCall) bool {
	if loop.outputSchema == nil {
		return false
	}
	for _, call := range calls {
		if call.Name == FormatFinalJSONResponse {
			return true
		}
	}
	return false
}

// runCalls answers every tool call of one turn. done says the run has ended:
// with a structured answer, or because it could not go on.
func (loop *agentLoop) runCalls(ctx context.Context, iteration int, parentID string, calls []ToolCall) (done bool, result AgentResult, err error) {
	concurrency := min(loop.request.Controls.ToolConcurrency, MaxToolConcurrency)
	for index := 0; index < len(calls); index++ {
		if err := ctx.Err(); err != nil {
			loop.sink.Emit(Event{Kind: EventAgentFailed, Iteration: iteration, Error: err.Error()})
			return true, loop.result, err
		}
		// The format tool is defined to the model but never invocable
		// through the tool map: calling it is the final answer, not
		// another turn.
		if loop.outputSchema != nil && calls[index].Name == FormatFinalJSONResponse {
			if done, result, err := loop.answerFormat(ctx, iteration, parentID, calls[index]); done {
				return true, result, err
			}
			continue
		}
		if concurrency > 1 {
			// The calls up to the next format call run together; what comes
			// after an answer never runs, as it would not one at a time. A
			// call that may pause the run is made alone, after the ones
			// before it have ended.
			end := index
			for end < len(calls) && !(loop.outputSchema != nil && calls[end].Name == FormatFinalJSONResponse) && !loop.mayPause(calls[end]) {
				end++
			}
			if end > index {
				loop.runTogether(ctx, iteration, parentID, calls[index:end], concurrency)
				index = end - 1
				continue
			}
		}
		answer := loop.prepare(calls[index])
		if pause := loop.answer(ctx, iteration, parentID, &answer, loop.sink); pause != nil {
			paused, err := loop.pause(iteration, parentID, calls[index:], answer, pause)
			if err != nil {
				loop.sink.Emit(Event{Kind: EventAgentFailed, Iteration: iteration, Error: err.Error()})
				return true, loop.result, err
			}
			return true, loop.result, paused
		}
		loop.settle(answer)
	}
	return false, AgentResult{}, nil
}

// answerFormat handles a call to the format tool.
func (loop *agentLoop) answerFormat(ctx context.Context, iteration int, parentID string, call ToolCall) (bool, AgentResult, error) {
	loop.result.ToolCalls++
	entry := loop.announce(iteration, parentID, call, loop.sink)
	value, validationErr := parseFormatArguments(loop.outputSchema, call.Arguments)
	if validationErr == nil {
		loop.sink.Emit(Event{
			Kind: EventToolCompleted, Iteration: iteration, Tool: call.Name, Detail: call.Arguments,
			Call: loop.request.Calls.FinishTool(entry, string(call.Arguments), ""),
		})
		result, err := loop.finishStructured(ctx, iteration, value)
		return true, result, err
	}
	loop.sink.Emit(Event{Kind: EventToolFailed, Iteration: iteration, Tool: call.Name, Error: validationErr.Error(), Call: loop.request.Calls.FinishTool(entry, "", validationErr.Error())})
	if CutAtTokenLimit(loop.result.FinishReason) {
		result, err := loop.failCut(iteration)
		return true, result, err
	}
	loop.outputAttempts++
	if loop.outputAttempts > loop.outputRetries {
		result, err := loop.failStructured(iteration, validationErr)
		return true, result, err
	}
	if stopped, result, err := loop.stopAtLimit(ctx, iteration); stopped {
		return true, result, err
	}
	loop.add(Message{Role: RoleTool, ToolCallID: call.ID, Name: call.Name, Content: "Those arguments did not match the required format: " + validationErr.Error() + ". Call " + FormatFinalJSONResponse + " again with corrected arguments."})
	return false, AgentResult{}, nil
}

// toolAnswer is one tool call on its way to becoming a tool turn.
type toolAnswer struct {
	call ToolCall
	// tool is the attached tool to run. When it is nil the call is answered
	// with text, or refused with refusal, without running anything.
	tool    Tool
	text    string
	refusal string
	usage   Usage
	// entry is the call's row in the call log.
	entry *CallEntry
}

// prepare decides what a call gets, before anything runs. It is where every
// change a call makes to the loop's own state happens, so that running the
// calls together touches none of it.
func (loop *agentLoop) prepare(call ToolCall) toolAnswer {
	loop.result.ToolCalls++
	answer := toolAnswer{call: call}
	controls := loop.request.Controls
	own := (controls.Plan && call.Name == PlanToolName) || (loop.searching && call.Name == SearchToolsName)
	tool, found := loop.tools[call.Name]
	if !found && !own {
		// Telling the model beats failing the run: a model that invents
		// a tool name can usually recover when told the name is wrong.
		// Told only that, it tends to answer from its own guess, so the
		// names it can call go with the message.
		definitions, _ := loop.offered(0)
		answer.refusal = unknownToolMessage(call.Name, definitions)
		return answer
	}
	if loop.cutCall != "" && call.ID == loop.cutCall {
		answer.refusal = fmt.Sprintf("your answer reached the token limit before this call was complete, so %s did not run; call it again with shorter arguments", call.Name)
		return answer
	}
	// Arguments that do not parse are the model's mistake to correct.
	// Invoking the tool anyway would run it with input the model never
	// gave — an HTTP tool would send its request regardless — so the
	// call is answered with the parse error instead.
	if parseErr := argumentsError(call.Arguments); parseErr != nil {
		answer.refusal = fmt.Sprintf("arguments were not valid JSON: %s (%v); call %s again with a valid JSON object", call.Arguments, parseErr, call.Name)
		return answer
	}
	switch {
	case own && call.Name == PlanToolName:
		plan, err := readPlan(call.Arguments)
		if err != nil {
			answer.refusal = err.Error()
			return answer
		}
		loop.result.Plan = plan
		answer.text = planSummary(plan)
	case own:
		query, err := searchQuery(call.Arguments)
		if err != nil {
			answer.refusal = err.Error()
			return answer
		}
		names := matchTools(loop.attached, query)
		loop.load(names...)
		answer.text = searchObservation(query, names, loop.definitions)
	case loop.searching && !loop.isLoaded(call.Name):
		// The model guessed at arguments it was never shown. Running a tool on
		// a guess could send or change the wrong thing, so it is shown them.
		loop.load(call.Name)
		schema, _ := json.Marshal(loop.definitions[call.Name].Parameters)
		answer.refusal = fmt.Sprintf("tool %q was not loaded and did not run. It is loaded now; its arguments are %s. Call it again.", call.Name, schema)
	case controls.Limits.ToolCalls > 0 && loop.toolsRun >= controls.Limits.ToolCalls:
		answer.refusal = fmt.Sprintf("the limit of %d tool calls is reached, so %s did not run. Answer with what you have and say what is missing.", controls.Limits.ToolCalls, call.Name)
	default:
		loop.toolsRun++
		answer.tool = tool
	}
	return answer
}

func (loop *agentLoop) isLoaded(name string) bool {
	for _, loaded := range loop.loaded {
		if loaded == name {
			return true
		}
	}
	return false
}

func (loop *agentLoop) load(names ...string) {
	for _, name := range names {
		if !loop.isLoaded(name) {
			loop.loaded = append(loop.loaded, name)
		}
	}
}

func (loop *agentLoop) announce(iteration int, parentID string, call ToolCall, sink EventSink) *CallEntry {
	entry := loop.request.Calls.StartTool(parentID, iteration, call.Name, call.Arguments)
	sink.Emit(Event{Kind: EventToolStarted, Iteration: iteration, Tool: call.Name, Detail: argumentsDetail(call.Arguments), Call: entry})
	return entry
}

// answer runs one prepared call and announces it. It reads the loop and never
// writes to it. It returns the pause of a tool that cannot answer yet.
func (loop *agentLoop) answer(ctx context.Context, iteration int, parentID string, answer *toolAnswer, sink EventSink) *PauseError {
	call := answer.call
	entry := loop.announce(iteration, parentID, call, sink)
	answer.entry = entry
	switch {
	case answer.refusal != "":
		answer.text = answer.refusal
		sink.Emit(Event{Kind: EventToolFailed, Iteration: iteration, Tool: call.Name, Error: answer.refusal, Call: loop.request.Calls.FinishTool(entry, "", answer.refusal)})
	case answer.tool == nil:
		sink.Emit(Event{Kind: EventToolCompleted, Iteration: iteration, Tool: call.Name, Detail: jsonString(answer.text), Call: loop.request.Calls.FinishTool(entry, answer.text, "")})
	default:
		return answer.take(invokeTool(ctx, loop.request.Calls, entry, iteration, answer.tool, call, sink))
	}
	return nil
}

// take keeps what a tool returned: its output, its failure as the model is
// told it, or the pause it asks for.
func (answer *toolAnswer) take(output string, usage Usage, err error) *PauseError {
	answer.usage = usage
	if err != nil {
		var pause *PauseError
		if errors.As(err, &pause) {
			return pause
		}
		output = "tool failed: " + err.Error()
	}
	answer.text = output
	return nil
}

// settle adds an answered call to the conversation.
func (loop *agentLoop) settle(answer toolAnswer) {
	loop.spend(answer.usage)
	loop.add(Message{Role: RoleTool, ToolCallID: answer.call.ID, Name: answer.call.Name, Content: answer.text})
}

// runTogether answers calls at the same time, at most concurrency of them, and
// adds their results in the order the model asked, whichever finished first.
func (loop *agentLoop) runTogether(ctx context.Context, iteration int, parentID string, calls []ToolCall, concurrency int) {
	answers := make([]toolAnswer, len(calls))
	for index, call := range calls {
		answers[index] = loop.prepare(call)
	}
	// A sink is written for one caller at a time; it stays that way.
	var emitting sync.Mutex
	sink := EventSink(func(event Event) {
		emitting.Lock()
		defer emitting.Unlock()
		loop.sink.Emit(event)
	})
	var running sync.WaitGroup
	var panicked sync.Once
	var failure *panics.Carried
	slots := make(chan struct{}, concurrency)
	for index := range answers {
		slots <- struct{}{}
		running.Add(1)
		go func() {
			defer running.Done()
			defer func() { <-slots }()
			defer func() {
				if value := recover(); value != nil {
					panicked.Do(func() { failure = panics.Carry(value) })
				}
			}()
			if loop.answer(ctx, iteration, parentID, &answers[index], sink) != nil {
				// Only a PausingTool may pause, and those are not run here.
				answers[index].text = "tool failed: " + errPauseTogether.Error()
			}
		}()
	}
	running.Wait()
	if failure != nil {
		// Raised again where the caller can recover it: a panic in a goroutine
		// of its own would end the process, not the node.
		panic(failure)
	}
	for _, answer := range answers {
		loop.settle(answer)
	}
}
