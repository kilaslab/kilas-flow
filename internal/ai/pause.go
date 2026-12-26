package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// A tool may not be able to answer at once: a person has to allow the call
// first, or an agent inside the tool is itself waiting for one. Such a tool
// returns a PauseError. The run then ends with a PauseError of its own that
// carries everything needed to go on, and going on is a new Run with
// AgentRequest.Resume. Nothing is kept in memory in between, so the run can go
// on in another process days later, and no model call or finished tool call is
// made a second time.

// PausingTool is a tool that may pause the run it is called in. Its calls are
// made one at a time, whatever Controls.ToolConcurrency says: a run waits for
// one answer.
type PausingTool interface {
	Tool
	// Pauses reports whether this tool can pause at all.
	Pauses() bool
	// Resume continues a call that Invoke, or an earlier Resume, paused. state
	// is the one its PauseError carried, answer what the pause waited for. It
	// may pause again.
	Resume(ctx context.Context, arguments, state, answer json.RawMessage) (string, error)
}

// PauseError is how a tool says its answer comes later, and how a run says it
// has stopped to wait for that.
type PauseError struct {
	// State is what the tool, or the run, needs to go on. It holds the
	// conversation, so it belongs with the run's data and nowhere public.
	State json.RawMessage
	// Cause is what is being waited for, in the caller's own terms. It
	// passes through an agent, and an agent inside a tool, unchanged.
	Cause error
}

func (pause *PauseError) Error() string {
	if pause.Cause == nil {
		return "the agent is waiting for an answer"
	}
	return pause.Cause.Error()
}

func (pause *PauseError) Unwrap() error { return pause.Cause }

// AgentResume continues a paused run.
type AgentResume struct {
	// State is the PauseError's.
	State json.RawMessage
	// Answer is what the run waited for, handed to the tool that paused it.
	Answer json.RawMessage
}

var errPauseTogether = errors.New("a tool that runs beside others cannot wait for an answer")

// loopStateVersion is the encoding below. A run paused by a version this
// binary does not know is refused rather than continued on state it misreads.
const loopStateVersion = 1

// loopState is a paused run of LoopRuntime.
type loopState struct {
	Version   int    `json:"version"`
	Iteration int    `json:"iteration"`
	ParentID  string `json:"parentId,omitempty"`
	// Calls are the calls of the turn that are not answered yet. The first is
	// the one that paused.
	Calls []pausedCall `json:"calls"`
	// Entry is that call's row in the call log and Tool the state its tool
	// asked to be given back.
	Entry *CallEntry      `json:"entry,omitempty"`
	Tool  json.RawMessage `json:"tool,omitempty"`

	Messages []pausedMessage `json:"messages"`
	// Transcript is absent when it is the same as Messages.
	Transcript      []pausedMessage `json:"transcript,omitempty"`
	RequestIndex    int             `json:"requestIndex"`
	Remembered      []pausedMessage `json:"remembered,omitempty"`
	Result          AgentResult     `json:"result"`
	OnFallback      bool            `json:"onFallback,omitempty"`
	ToolsRun        int             `json:"toolsRun,omitempty"`
	Loaded          []string        `json:"loaded,omitempty"`
	Counted         int             `json:"counted,omitempty"`
	CountedTokens   int             `json:"countedTokens,omitempty"`
	SummaryFailures int             `json:"summaryFailures,omitempty"`
	OutputAttempts  int             `json:"outputAttempts,omitempty"`
}

// pausedCall is a ToolCall whose arguments are kept as text: a model may send
// some that are not JSON.
type pausedCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
	// ProviderData is a string for the reason ReasoningBlocks is.
	ProviderData string `json:"providerData,omitempty"`
}

func pauseCalls(calls []ToolCall) []pausedCall {
	paused := make([]pausedCall, len(calls))
	for index, call := range calls {
		paused[index] = pausedCall{ID: call.ID, Name: call.Name, Arguments: string(call.Arguments), ProviderData: string(call.ProviderData)}
	}
	return paused
}

func resumeCalls(paused []pausedCall) []ToolCall {
	if len(paused) == 0 {
		return nil
	}
	calls := make([]ToolCall, len(paused))
	for index, call := range paused {
		calls[index] = ToolCall{ID: call.ID, Name: call.Name}
		if call.Arguments != "" {
			calls[index].Arguments = json.RawMessage(call.Arguments)
		}
		if call.ProviderData != "" {
			calls[index].ProviderData = json.RawMessage(call.ProviderData)
		}
	}
	return calls
}

// pausedMessage is a Message with what its own JSON leaves out and a provider
// needs back: it checks that the thinking which asked for a tool is returned
// with the tool's result, byte for byte.
type pausedMessage struct {
	Message
	Calls          []pausedCall `json:"calls,omitempty"`
	ReasoningField string       `json:"reasoningField,omitempty"`
	// ReasoningBlocks is a string because a JSON value would be compacted,
	// and the provider's signature is over the bytes it sent.
	ReasoningBlocks string `json:"reasoningBlocks,omitempty"`
	// HasImages marks the turn the run's images were sent with. They are read
	// again from the request rather than stored a second time.
	HasImages bool `json:"hasImages,omitempty"`
}

func pauseMessages(messages []Message) []pausedMessage {
	paused := make([]pausedMessage, len(messages))
	for index, message := range messages {
		paused[index] = pausedMessage{
			Message: message, Calls: pauseCalls(message.ToolCalls), ReasoningField: message.ReasoningField,
			ReasoningBlocks: string(message.ReasoningBlocks), HasImages: len(message.Images) > 0,
		}
		paused[index].ToolCalls = nil
	}
	return paused
}

func resumeMessages(paused []pausedMessage, images []string) []Message {
	messages := make([]Message, len(paused))
	for index, turn := range paused {
		message := turn.Message
		message.ToolCalls = resumeCalls(turn.Calls)
		message.ReasoningField = turn.ReasoningField
		if turn.ReasoningBlocks != "" {
			message.ReasoningBlocks = json.RawMessage(turn.ReasoningBlocks)
		}
		if turn.HasImages {
			message.Images = images
		}
		messages[index] = message
	}
	return messages
}

// mayPause reports whether answering a call could pause the run.
func (loop *agentLoop) mayPause(call ToolCall) bool {
	tool, pausing := loop.tools[call.Name].(PausingTool)
	return pausing && tool.Pauses()
}

// pause ends the run on a call that waits. calls are the turn's unanswered
// ones, the waiting call first.
func (loop *agentLoop) pause(iteration int, parentID string, calls []ToolCall, answer toolAnswer, pause *PauseError) (*PauseError, error) {
	// Tokens the tool spent before it paused are spent.
	loop.spend(answer.usage)
	state := loopState{
		Version: loopStateVersion, Iteration: iteration, ParentID: parentID,
		Calls: pauseCalls(calls), Entry: answer.entry, Tool: pause.State,
		Messages: pauseMessages(loop.messages), RequestIndex: loop.requestIndex,
		Remembered: pauseMessages(loop.remembered), Result: loop.result,
		OnFallback: loop.onFallback, ToolsRun: loop.toolsRun, Loaded: loop.loaded,
		Counted: loop.counted, CountedTokens: loop.countedTokens,
		SummaryFailures: loop.summaryFailures, OutputAttempts: loop.outputAttempts,
	}
	state.Result.Messages = nil
	if loop.shortened {
		state.Transcript = pauseMessages(loop.transcript)
	}
	if state.Entry != nil {
		// The start has been logged; the row only has to be found again.
		entry := *state.Entry
		entry.Input = nil
		state.Entry = &entry
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("keep the paused agent: %w", err)
	}
	return &PauseError{State: encoded, Cause: pause.Cause}, nil
}

// resume continues a paused run at the call it paused on.
func (loop *agentLoop) resume(ctx context.Context, resume AgentResume) (AgentResult, error) {
	var state loopState
	if err := json.Unmarshal(resume.State, &state); err != nil {
		return AgentResult{}, fmt.Errorf("read the paused agent: %w", err)
	}
	if state.Version != loopStateVersion {
		return AgentResult{}, fmt.Errorf("the paused agent has version %d, which this server cannot continue", state.Version)
	}
	if len(state.Calls) == 0 || state.RequestIndex < 0 || state.RequestIndex >= len(state.Messages) {
		return AgentResult{}, fmt.Errorf("the paused agent is incomplete")
	}
	if state.OnFallback && loop.request.Controls.Fallback == nil {
		return AgentResult{}, fmt.Errorf("the paused agent was using a fallback model, which is no longer connected")
	}
	loop.messages = resumeMessages(state.Messages, loop.request.Images)
	loop.shortened = state.Transcript != nil
	if loop.shortened {
		loop.transcript = resumeMessages(state.Transcript, loop.request.Images)
	} else {
		loop.transcript = append([]Message(nil), loop.messages...)
	}
	loop.requestIndex = state.RequestIndex
	loop.remembered = resumeMessages(state.Remembered, loop.request.Images)
	loop.result = state.Result
	loop.onFallback, loop.toolsRun, loop.loaded = state.OnFallback, state.ToolsRun, state.Loaded
	loop.counted, loop.countedTokens = state.Counted, state.CountedTokens
	loop.summaryFailures, loop.outputAttempts = state.SummaryFailures, state.OutputAttempts
	loop.request.Calls.ContinueConversation(state.Counted)

	calls := resumeCalls(state.Calls)
	call := calls[0]
	tool, pausing := loop.tools[call.Name].(PausingTool)
	if !pausing {
		return loop.result, fmt.Errorf("tool %q, which the agent was waiting for, is no longer connected", call.Name)
	}
	answer := toolAnswer{call: call, tool: tool, entry: state.Entry}
	pause := answer.take(finishTool(ctx, loop.request.Calls, state.Entry, state.Iteration, call, loop.sink, func(ctx context.Context) (string, error) {
		return tool.Resume(ctx, call.Arguments, state.Tool, resume.Answer)
	}))
	if pause != nil {
		paused, err := loop.pause(state.Iteration, state.ParentID, calls, answer, pause)
		if err != nil {
			return loop.result, err
		}
		return loop.result, paused
	}
	loop.settle(answer)
	if done, result, err := loop.runCalls(ctx, state.Iteration, state.ParentID, calls[1:]); done {
		return result, err
	}
	return loop.drive(ctx, state.Iteration+1)
}
