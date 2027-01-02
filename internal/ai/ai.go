// Package ai defines KilasFlow's agent contracts: AgentRuntime, requests,
// events, and memory.
//
// These types are the public boundary. Nothing outside an adapter package may
// import a provider or agent-framework module, so the framework stays an
// implementation detail rather than part of the workflow contract. The engine,
// the nodes, and the tests all speak only the types declared here.
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Role names one participant in a conversation.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one conversation turn.
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content,omitempty"`
	// Images are image parts sent beside the text, as data URIs
	// (`data:image/png;base64,…`). They are deliberately absent from JSON:
	// a turn that carries a picture would otherwise put a base64 payload of
	// megabytes into every execution record, every live event, and every
	// memory entry that holds the turn.
	Images []string `json:"-"`
	// ToolCalls are the tools an assistant turn asked to run.
	ToolCalls []ToolCall `json:"toolCalls,omitempty"`
	// ToolCallID ties a tool result back to the call that requested it.
	ToolCallID string `json:"toolCallId,omitempty"`
	// Name is the tool that produced a tool-role message.
	Name string `json:"name,omitempty"`
	// Reasoning is the thinking a reasoning model returned beside an
	// assistant turn. It is kept so a tool-call turn can be replayed with the
	// thinking that produced it: gemma4 replayed without it answered a
	// calculator result wrongly in most runs. It never becomes the answer.
	Reasoning string `json:"reasoning,omitempty"`
	// ReasoningField is the wire field the provider sent Reasoning under —
	// `reasoning` (Ollama, OpenRouter) or `reasoning_content` (DeepSeek,
	// vLLM) — so it goes back exactly as received. Empty means the thinking
	// was recovered from leaked tags in the content, which no provider sent
	// as a field and which is therefore never sent back.
	ReasoningField string `json:"-"`
	// ReasoningBlocks are a provider's own thinking blocks, kept verbatim
	// (Anthropic's signed `thinking` and `redacted_thinking`). Anthropic
	// refuses a tool-result turn whose preceding assistant turn lost the
	// thinking that asked for the tool, and checks its signature, so the
	// blocks go back byte for byte rather than rebuilt from Reasoning. Kept
	// out of JSON for the reason Images are: nothing outside the run needs
	// them, and memory never stores a tool turn.
	ReasoningBlocks json.RawMessage `json:"-"`
}

// OpensATurn reports whether a message can be the first of a conversation
// window. A tool result belongs to the assistant turn that asked for it, and
// an assistant turn asking for tools is only valid once its results follow.
func (message Message) OpensATurn() bool {
	if message.Role == RoleTool {
		return false
	}
	return !(message.Role == RoleAssistant && len(message.ToolCalls) > 0)
}

// ToolCall is one tool invocation a model requested.
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Arguments is the argument text exactly as the model sent it. That is
	// usually a JSON object, but text that does not parse is kept rather than
	// replaced, so the runtime can answer the call with the parse error; code
	// that needs JSON checks it first.
	Arguments json.RawMessage `json:"arguments,omitempty"`
	// ProviderData is what the provider sent beside the call and has to get
	// back with it, kept as received: Gemini's thought signature. Kept out of
	// JSON for the reason ReasoningBlocks are.
	ProviderData json.RawMessage `json:"-"`
}

// ToolDefinition describes a tool to a model.
type ToolDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Parameters is a JSON Schema object describing the tool's arguments.
	Parameters map[string]any `json:"parameters,omitempty"`
}

// Usage is token accounting, populated only where the provider supplies it.
type Usage struct {
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
	TotalTokens      int `json:"totalTokens,omitempty"`
}

// Add accumulates usage across the turns of one agent run.
func (usage *Usage) Add(other Usage) {
	usage.PromptTokens += other.PromptTokens
	usage.CompletionTokens += other.CompletionTokens
	usage.TotalTokens += other.TotalTokens
}

// Since is what was spent after before, an earlier state of the same count.
func (usage Usage) Since(before Usage) Usage {
	return Usage{
		PromptTokens:     usage.PromptTokens - before.PromptTokens,
		CompletionTokens: usage.CompletionTokens - before.CompletionTokens,
		TotalTokens:      usage.TotalTokens - before.TotalTokens,
	}
}

// ResponseSchema is a JSON Schema that the provider holds an answer to.
type ResponseSchema struct {
	Schema map[string]any
	// Strict makes the provider guarantee the shape. It then takes only schemas
	// that require every property and allow no others, and refuses the rest.
	Strict bool
}

// ModelRequest is one completion request.
//
// Every sampling knob is a pointer because absent and zero are different
// instructions. `temperature: 0` is what a user asks for when they want
// deterministic extraction, and a value type would make that indistinguishable
// from "the user never touched this field" — at which point the provider
// silently applies its own default instead.
type ModelRequest struct {
	Model            string
	Messages         []Message
	Tools            []ToolDefinition
	Temperature      *float64
	TopP             *float64
	FrequencyPenalty *float64
	PresencePenalty  *float64
	// MaxTokens stays a value type: it has no meaningful zero to preserve, and
	// a provider that receives `max_tokens: 0` refuses the call outright.
	MaxTokens int
	// MaxRetries bounds how many times a refused or unreachable request is
	// re-sent. Zero means one attempt and no retry.
	MaxRetries int
	// ReasoningEffort is how hard a thinking model may think — "none",
	// "low", "medium", "high" — sent as `reasoning_effort`, which Ollama's
	// OpenAI-compatible API also reads ("none" turns its thinking off).
	// Empty sends nothing and leaves the provider's default.
	ReasoningEffort string
	// ResponseFormat asks the provider for a particular output shape, as the
	// OpenAI API's `response_format.type` spells it — "json_object" being the
	// one a structured answer needs. Empty sends nothing and the model
	// answers in plain text. It is a transport instruction rather than a
	// sampling knob, which is why it is a word rather than a pointer: there
	// is no meaningful zero to preserve.
	ResponseFormat string
	// ResponseSchema, when set, is the JSON Schema the answer has to follow. It
	// goes out as the `json_schema` response format, in place of ResponseFormat.
	// Only the OpenAI-compatible adapter reads it.
	ResponseSchema *ResponseSchema
	// ToolChoice says whether this turn may, must or must not call a tool.
	// Empty sends nothing, which is every provider's "may".
	ToolChoice ToolChoice
	// Timeout bounds one attempt, the way a provider's own timeout option
	// does. It is a transport concern the adapter applies, not a bound on
	// the whole conversation: an agent that takes three tool turns is three
	// requests, and each of them is allowed this long. Zero means the
	// adapter's own default.
	Timeout time.Duration
}

// ToolChoice is how much say a model has over calling a tool on one turn.
type ToolChoice string

const (
	// ToolChoiceRequired makes the model call at least one tool.
	ToolChoiceRequired ToolChoice = "required"
	// ToolChoiceNone makes the model answer without calling one. The tools
	// still travel with the request: a provider refuses a conversation that
	// holds tool calls when the request defines no tools.
	ToolChoiceNone ToolChoice = "none"
)

// ModelResponse is one completion.
type ModelResponse struct {
	Message      Message
	Usage        Usage
	FinishReason string
}

// ChatModel is the local model boundary.
//
// An adapter implements it over a provider's HTTP API or over an agent
// framework; nothing above this interface knows which.
type ChatModel interface {
	// Complete returns one assistant turn.
	Complete(ctx context.Context, request ModelRequest) (ModelResponse, error)
	// Stream emits incremental content and returns the completed turn. An
	// adapter with no streaming support may emit nothing and return the whole
	// response, which is why the contract is "emit zero or more chunks".
	Stream(ctx context.Context, request ModelRequest, onChunk func(string)) (ModelResponse, error)
}

// Tool is one callable the agent may invoke.
type Tool interface {
	Definition() ToolDefinition
	Invoke(ctx context.Context, arguments json.RawMessage) (string, error)
}

// Memory persists conversation history between agent runs.
type Memory interface {
	Load(ctx context.Context, session SessionKey) ([]Message, error)
	Append(ctx context.Context, session SessionKey, messages []Message) error
}

// SessionKey scopes memory. Tenant and workflow are always part of it, so one
// tenant's session can never be addressed from another's workflow even if the
// session ID is guessed.
type SessionKey struct {
	TenantID   string
	WorkflowID string
	SessionID  string
}

// Valid reports whether a key can address a conversation.
func (key SessionKey) Valid() bool {
	return key.TenantID != "" && key.WorkflowID != "" && strings.TrimSpace(key.SessionID) != ""
}

// String is the storage key. Its parts are joined with a separator that cannot
// appear in an ID, so two different keys can never collide into one history.
func (key SessionKey) String() string {
	return key.TenantID + "\x00" + key.WorkflowID + "\x00" + key.SessionID
}

// EventKind names one nested agent event.
type EventKind string

const (
	EventModelStarted   EventKind = "ai.model.started"
	EventModelDelta     EventKind = "ai.model.delta"
	EventModelCompleted EventKind = "ai.model.completed"
	// EventModelFailed is a model request that failed without ending the run:
	// a fallback model answers the turn instead, or a summary was skipped. A
	// failure that does end the run is EventAgentFailed.
	EventModelFailed   EventKind = "ai.model.failed"
	EventToolStarted   EventKind = "ai.tool.started"
	EventToolCompleted EventKind = "ai.tool.completed"
	EventToolFailed    EventKind = "ai.tool.failed"
	// EventToolWaiting is a tool call whose answer has not come yet: the run
	// is paused until it does. The call ends with EventToolCompleted or
	// EventToolFailed once the run has gone on.
	EventToolWaiting EventKind = "ai.tool.waiting"
	// EventToolProgress carries the calls an agent makes while it runs as a
	// tool, as they happen (Event.Nested).
	EventToolProgress   EventKind = "ai.tool.progress"
	EventAgentCompleted EventKind = "ai.agent.completed"
	EventAgentFailed    EventKind = "ai.agent.failed"
)

// Event is one nested occurrence inside an agent run. It feeds the existing
// execution event model rather than a parallel channel.
type Event struct {
	Kind EventKind `json:"kind"`
	// Iteration is the tool-loop turn this event belongs to, so a consumer can
	// reconstruct the nesting without a tree.
	Iteration int    `json:"iteration"`
	Model     string `json:"model,omitempty"`
	Tool      string `json:"tool,omitempty"`
	// Delta carries streamed content for EventModelDelta.
	Delta string `json:"delta,omitempty"`
	// Reasoning carries a thinking model's reasoning for EventModelCompleted.
	// It is billed in the usage and otherwise visible nowhere.
	Reasoning string `json:"reasoning,omitempty"`
	// Detail carries tool arguments or results, already redacted by the caller
	// that publishes it.
	Detail json.RawMessage `json:"detail,omitempty"`
	Usage  *Usage          `json:"usage,omitempty"`
	Error  string          `json:"error,omitempty"`
	At     time.Time       `json:"at"`
	// Call is the half of a call-log entry this event stands for: what went
	// in on a started event, what came out on the event that ends the call.
	// Nil when the caller keeps no log (AgentRequest.Calls).
	Call *CallEntry `json:"call,omitempty"`
	// Nested are calls a tool made while it ran. A tool's own model call is
	// here whole, on the event that ends the tool call; the calls of an agent
	// that is a tool are here in halves, on EventToolProgress.
	Nested []CallEntry `json:"nested,omitempty"`
}

// EventSink receives nested agent events. It must never block the run: an
// implementation that cannot keep up drops rather than stalls.
type EventSink func(Event)

// Emit is a nil-safe helper so callers need not guard every publish.
func (sink EventSink) Emit(event Event) {
	if sink == nil {
		return
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	sink(event)
}

// AgentRequest is one agent invocation.
type AgentRequest struct {
	Model        ChatModel
	ModelName    string
	SystemPrompt string
	// Input is the user turn for this run.
	Input string
	// Images are image parts sent beside the user turn, as data URIs. An
	// agent whose input item carries a picture sends it to the model here
	// rather than dropping it and answering as though the item were text.
	Images []string
	Tools  []Tool
	// Memory and Session are optional; without both, the run is stateless.
	Memory  Memory
	Session SessionKey
	// SessionPolicy carries the retention bounds the calling node declared for
	// this session. Zero means the memory's own defaults. It travels beside
	// the key so a durable implementation receives the bounds rather than
	// re-deriving them from a node it cannot see.
	SessionPolicy Retention
	// MaxIterations bounds the tool loop. A model that keeps asking for tools
	// would otherwise run until the execution timeout.
	MaxIterations int
	// The sampling knobs are pointers for the reason ModelRequest's are: a
	// value the user never set must not be sent at all.
	Temperature      *float64
	TopP             *float64
	FrequencyPenalty *float64
	PresencePenalty  *float64
	MaxTokens        int
	MaxRetries       int
	// ReasoningEffort goes to every model request of the run; empty sends
	// nothing. See ModelRequest.ReasoningEffort.
	ReasoningEffort string
	// RequestTimeout bounds one model request, not the whole run. The
	// runtime passes it to the model adapter, which applies it per attempt.
	RequestTimeout time.Duration
	// Stream requests incremental content where the model supports it.
	Stream bool
	// OutputSchema constrains the final answer when a structured output
	// parser is attached. The loop offers it to the model as a synthetic
	// tool named format_final_json_response whose arguments are the answer,
	// rather than as prompt text the model might paraphrase away. Nil means
	// no parser: the model's plain-text answer is the result, as before.
	OutputSchema map[string]any
	// OutputMaxRetries bounds how many responses that fail schema validation
	// are retried before the run fails. Zero means the default.
	OutputMaxRetries int
	// Calls records every model and tool call of the run for the node's call
	// log, and each ai.* event then carries its entry. Nil keeps no log.
	Calls *CallRecorder
	// Conversation, when set, is the whole opening of the run in place of
	// SystemPrompt and Input: a node that stores its own ordered message
	// list (the OpenAI app node's system, user and assistant rows) sends it
	// as written rather than squeezed into one system and one user turn. It
	// cannot be combined with Memory, whose history would have nowhere
	// defined to go. LoopRuntime reads it; a runtime that runs one input turn
	// refuses a request that carries it.
	Conversation []Message
	// ResponseFormat goes to every model request of the run; see
	// ModelRequest.ResponseFormat. Empty sends nothing.
	ResponseFormat string
	// ResponseSchema goes to every model request of the run; see
	// ModelRequest.ResponseSchema. Nil sends nothing.
	ResponseSchema *ResponseSchema
	// Controls are the loop's opt-in abilities. The zero value is the loop
	// without any of them.
	Controls Controls
	// AnswerAtBound changes what reaching MaxIterations means. Off, the last
	// turn's tool calls still run and the run answers with
	// MaxIterationsMessage, as an agent does. On, the run ends on the last
	// turn the bound allows with that turn's own answer, and the tools it
	// asked for are not run: MaxIterations then counts model calls, and at
	// most MaxIterations-1 rounds of tools run, which is how n8n's OpenAI
	// node counts its tool iterations.
	AnswerAtBound bool
	// Resume continues a run a tool paused (PauseError) instead of starting
	// one. The rest of the request is what the paused run was given; the
	// conversation comes from the pause, so Memory is not read again.
	Resume *AgentResume
}

// AgentResult is one completed agent run.
type AgentResult struct {
	Output   string    `json:"output"`
	Messages []Message `json:"messages"`
	Usage    Usage     `json:"usage"`
	// MaxIterationsReached says Output is the stated fallback rather than a
	// model's answer. A caller that reads Output as something more specific —
	// the JSON a structured output parser validated — has to tell the two
	// apart, and matching the fallback text to find out would break the moment
	// the wording changed.
	MaxIterationsReached bool `json:"maxIterationsReached"`
	// StoppedBy names the limit in Controls.Limits that ended the run, in
	// which case Output is that limit's stated message, as it is when
	// MaxIterationsReached. Empty when the model answered.
	StoppedBy StopReason `json:"stoppedBy,omitempty"`
	// Cost is what the run's tokens cost at Controls.Limits' prices, and zero
	// when no price was given.
	Cost float64 `json:"cost,omitempty"`
	// Plan is the agent's own plan as it last wrote it; see Controls.Plan.
	Plan []PlanStep `json:"plan,omitempty"`
	// UsedFallback says the fallback model answered at least one turn.
	UsedFallback bool `json:"usedFallback,omitempty"`
	Iterations   int  `json:"iterations"`
	ToolCalls    int  `json:"toolCalls"`
	// FinishReason is the provider's reason for ending the last model call
	// of the run, as it reported it.
	FinishReason string `json:"finishReason,omitempty"`
}

// AgentRuntime runs the tool loop.
//
// The engine depends on this interface and never on a provider or framework
// type, so the runtime behind it is replaceable without touching workflow
// JSON, the registry, or the engine.
type AgentRuntime interface {
	Run(ctx context.Context, request AgentRequest, sink EventSink) (AgentResult, error)
}

// DefaultMaxIterations bounds a tool loop that never converges.
const DefaultMaxIterations = 10

// Validate reports whether a request can be run at all.
func (request AgentRequest) Validate() error {
	if request.Model == nil {
		return fmt.Errorf("an agent needs a language model")
	}
	if err := request.Controls.validate(); err != nil {
		return err
	}
	if len(request.Conversation) > 0 {
		if request.Memory != nil {
			return fmt.Errorf("a run that opens with its own conversation cannot also load memory")
		}
		return nil
	}
	// A picture on its own is a question too: it is what a chat sends when its
	// visitor attaches one and writes nothing.
	if strings.TrimSpace(request.Input) == "" && len(request.Images) == 0 {
		return fmt.Errorf("an agent needs input")
	}
	if request.Memory != nil && !request.Session.Valid() {
		return fmt.Errorf("memory needs a tenant, workflow, and session")
	}
	return nil
}
