package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// Anthropic's Messages API, spoken natively.
//
// Anthropic's OpenAI-compatible endpoint exists, and Anthropic documents it as
// a way to evaluate rather than to run in production: tool use and thinking
// both lose detail through it. So this adapter speaks POST /v1/messages
// itself, over the same safe HTTP client and the same attempt rules as the
// OpenAI-compatible one (sendModelRequest), and maps the agent's tool loop
// onto tool_use and tool_result content blocks.
const (
	// DefaultAnthropicBaseURL is where an anthropicApi credential sends its
	// key when it names no address of its own.
	DefaultAnthropicBaseURL = "https://api.anthropic.com"
	// AnthropicAPIVersion is the `anthropic-version` header every call
	// carries, the version n8n's credential sends.
	AnthropicAPIVersion = "2023-06-01"
	// DefaultAnthropicMaxTokens is the completion budget a node that sets
	// none gets. The Messages API refuses a request without max_tokens, and
	// this is n8n's own default for its Anthropic model, so an imported node
	// runs with the budget it had there.
	DefaultAnthropicMaxTokens = 4096
)

// AnthropicOptions are the settings only Anthropic's API has, fixed when the
// adapter is built rather than carried on every ModelRequest.
type AnthropicOptions struct {
	// TopK samples from the K likeliest tokens. Nil sends nothing.
	TopK *int
	// Thinking turns extended thinking on.
	Thinking bool
	// ThinkingBudget is the thinking token budget, sent as
	// `{type: "enabled", budget_tokens}`. Zero sends `{type: "adaptive"}`
	// instead, which the newest models require and which refuse a budget.
	ThinkingBudget int
}

// Anthropic is a ChatModel over Anthropic's Messages API.
type Anthropic struct {
	client  *http.Client
	baseURL string
	apiKey  string
	options AnthropicOptions
	// scope is the credential's redirect bound; see
	// OpenAICompatible.WithCredentialScope. Nil for a call with no credential.
	scope *safehttp.CredentialScope
}

var _ ChatModel = (*Anthropic)(nil)

// NewAnthropic builds the adapter. The client is supplied so the
// deployment's outbound policy applies, as it does to every model call.
func NewAnthropic(client *http.Client, baseURL, apiKey string, options AnthropicOptions) *Anthropic {
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultAnthropicBaseURL
	}
	return &Anthropic{client: client, baseURL: baseURL, apiKey: apiKey, options: options}
}

// WithCredentialScope binds the key's credential scope to every request.
func (model *Anthropic) WithCredentialScope(scope safehttp.CredentialScope) *Anthropic {
	model.scope = &scope
	return model
}

// messagesURL is the Messages endpoint under the base URL. A base that
// already ends in /v1 — the shape an OpenAI-style address takes — is not
// given a second one.
func (model *Anthropic) messagesURL() string {
	if strings.HasSuffix(model.baseURL, "/v1") {
		return model.baseURL + "/messages"
	}
	return model.baseURL + "/v1/messages"
}

// Complete returns one assistant turn.
func (model *Anthropic) Complete(ctx context.Context, request ModelRequest) (ModelResponse, error) {
	response, err := model.post(ctx, request, false)
	if err != nil {
		return ModelResponse{}, err
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		return ModelResponse{}, modelStatusError(response, model.apiKey)
	}
	var buffer bytes.Buffer
	if _, err := buffer.ReadFrom(response.Body); err != nil {
		return ModelResponse{}, fmt.Errorf("read model response: %w", err)
	}
	var payload anthropicResponse
	if err := json.Unmarshal(buffer.Bytes(), &payload); err != nil {
		return ModelResponse{}, fmt.Errorf("decode model response: %w", err)
	}
	if payload.Type == "error" && payload.Error != nil {
		return ModelResponse{}, fmt.Errorf("model request failed: %s: %s", payload.Error.Type, payload.Error.Message)
	}
	message, err := anthropicTurn(payload.Content)
	if err != nil {
		return ModelResponse{}, err
	}
	if err := anthropicStopError(payload.StopReason, payload.StopDetails, message); err != nil {
		return ModelResponse{}, err
	}
	return ModelResponse{Message: message, Usage: payload.Usage.toUsage(), FinishReason: payload.StopReason}, nil
}

// ErrDeclined is a model that was asked and would not answer, or whose provider
// stopped the text.
var ErrDeclined = errors.New("the model declined to answer")

// anthropicStopError turns the two stop reasons whose turn must not be used
// as it stands into errors.
//
// A refusal is HTTP 200 with whatever the model wrote before a safety
// classifier stopped it, often nothing: returned as an answer, it reached the
// next node as an empty or half-written reply. And a turn cut off by
// max_tokens while it was writing a tool call carries that call's input cut
// off too, which the agent would otherwise run, and one cut off before any
// text carries no answer at all. A text answer cut off by max_tokens is still
// returned, as the OpenAI-compatible adapter returns a "length" one: the text
// is usable, and its finish reason says it is partial.
func anthropicStopError(stopReason string, details *anthropicStopDetails, message Message) error {
	switch stopReason {
	case "refusal":
		if details != nil && strings.TrimSpace(details.Category) != "" {
			return fmt.Errorf("%w (stop reason refusal, category %s)", ErrDeclined, details.Category)
		}
		return fmt.Errorf("%w (stop reason refusal)", ErrDeclined)
	case "max_tokens":
		if len(message.ToolCalls) > 0 {
			return fmt.Errorf("the model reached its token limit while writing a tool call, so the call's input is incomplete " +
				"(raise the model node's Maximum number of tokens option)")
		}
		// Thinking counts against max_tokens, and the current models always
		// think: a limit spent entirely on thinking leaves no answer at all,
		// which is not a short answer but a missing one.
		if strings.TrimSpace(message.Content) == "" {
			return fmt.Errorf("the model reached its token limit before it began to answer, thinking included " +
				"(raise the model node's Maximum number of tokens option)")
		}
	}
	return nil
}

// Stream emits incremental text and returns the completed turn.
func (model *Anthropic) Stream(ctx context.Context, request ModelRequest, onChunk func(string)) (ModelResponse, error) {
	response, err := model.post(ctx, request, true)
	if err != nil {
		return ModelResponse{}, err
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		return ModelResponse{}, modelStatusError(response, model.apiKey)
	}

	// Blocks arrive opened, filled by deltas and closed, each under its index.
	type openBlock struct {
		start     map[string]any
		text      strings.Builder
		input     strings.Builder
		thinking  strings.Builder
		signature strings.Builder
	}
	blocks := map[int]*openBlock{}
	var usage anthropicUsage
	stopReason := ""
	var stopDetails *anthropicStopDetails
	// A stream that ends without saying why it stopped was cut off: the
	// connection closed cleanly mid-answer. Its blocks are whatever had
	// arrived, a tool call's input among them, so it is an error rather than
	// an answer.
	finished := false

	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var event anthropicStreamEvent
		if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &event); err != nil {
			// A malformed frame is not worth failing an otherwise live answer.
			continue
		}
		switch event.Type {
		case "message_start":
			if event.Message != nil {
				usage = event.Message.Usage
			}
		case "content_block_start":
			block := &openBlock{start: map[string]any{}}
			_ = json.Unmarshal(event.ContentBlock, &block.start)
			blocks[event.Index] = block
		case "content_block_delta":
			block, found := blocks[event.Index]
			if !found {
				block = &openBlock{start: map[string]any{}}
				blocks[event.Index] = block
			}
			switch event.Delta.Type {
			case "text_delta":
				block.text.WriteString(event.Delta.Text)
				if onChunk != nil && event.Delta.Text != "" {
					onChunk(event.Delta.Text)
				}
			case "input_json_delta":
				block.input.WriteString(event.Delta.PartialJSON)
			case "thinking_delta":
				block.thinking.WriteString(event.Delta.Thinking)
			case "signature_delta":
				block.signature.WriteString(event.Delta.Signature)
			}
		case "message_delta":
			if event.Delta.StopReason != "" {
				stopReason = event.Delta.StopReason
				finished = true
			}
			if event.Delta.StopDetails != nil {
				stopDetails = event.Delta.StopDetails
			}
			// The output count on message_delta is the running total, so it
			// replaces rather than adds; an input count there, sent by some
			// gateways, does the same.
			if event.Usage != nil {
				if event.Usage.OutputTokens > 0 {
					usage.OutputTokens = event.Usage.OutputTokens
				}
				if event.Usage.InputTokens > 0 {
					usage.InputTokens = event.Usage.InputTokens
				}
			}
		case "message_stop":
			finished = true
		case "error":
			if event.Error != nil {
				return ModelResponse{}, fmt.Errorf("model stream failed: %s: %s", event.Error.Type, event.Error.Message)
			}
			return ModelResponse{}, fmt.Errorf("model stream failed")
		}
	}
	if err := streamEndError(ctx, scanner.Err(), finished); err != nil {
		return ModelResponse{}, err
	}

	indexes := make([]int, 0, len(blocks))
	for index := range blocks {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	content := make([]json.RawMessage, 0, len(indexes))
	for _, index := range indexes {
		block := blocks[index]
		kind, _ := block.start["type"].(string)
		switch kind {
		case "text":
			block.start["text"] = textOrStart(block.text.String(), block.start["text"])
		case "tool_use":
			if arguments := block.input.String(); strings.TrimSpace(arguments) != "" {
				block.start["input"] = json.RawMessage(arguments)
			}
		case "thinking":
			block.start["thinking"] = textOrStart(block.thinking.String(), block.start["thinking"])
			if signature := block.signature.String(); signature != "" {
				block.start["signature"] = signature
			}
		}
		encoded, err := json.Marshal(block.start)
		if err != nil {
			// A tool_use block whose streamed input is not JSON cannot be
			// re-encoded as one; keep the call so the runtime can answer it
			// with the parse error, as it does for any provider.
			if kind == "tool_use" {
				block.start["input"] = block.input.String()
				encoded, _ = json.Marshal(block.start)
			}
		}
		content = append(content, encoded)
	}
	message, err := anthropicTurn(content)
	if err != nil {
		return ModelResponse{}, err
	}
	if err := anthropicStopError(stopReason, stopDetails, message); err != nil {
		return ModelResponse{}, err
	}
	return ModelResponse{Message: message, Usage: usage.toUsage(), FinishReason: stopReason}, nil
}

func textOrStart(streamed string, start any) string {
	if streamed != "" {
		return streamed
	}
	text, _ := start.(string)
	return text
}

func (model *Anthropic) post(ctx context.Context, request ModelRequest, stream bool) (*http.Response, error) {
	payload, err := model.requestBody(request, stream)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode model request: %w", err)
	}
	return sendModelRequest(ctx, model.client, model.scope, request, stream, model.messagesURL(), encoded, model.apiKey, func(httpRequest *http.Request) {
		httpRequest.Header.Set("anthropic-version", AnthropicAPIVersion)
		if model.apiKey != "" {
			httpRequest.Header.Set("x-api-key", model.apiKey)
		}
	})
}

// requestBody translates the shared request into the Messages API's.
//
// System turns become the top-level system field. A tool result becomes a
// tool_result block on a user turn, and consecutive turns of one role are
// merged: an agent that called two tools answers with both results in one
// user message, which is what the API expects of parallel tool use.
func (model *Anthropic) requestBody(request ModelRequest, stream bool) (anthropicRequest, error) {
	payload := anthropicRequest{Model: request.Model, Stream: stream, MaxTokens: request.MaxTokens}
	if payload.MaxTokens <= 0 {
		payload.MaxTokens = DefaultAnthropicMaxTokens
	}
	if model.options.Thinking && request.ToolChoice != ToolChoiceRequired &&
		!(model.options.ThinkingBudget > 0 && unsignedToolTurn(request.Messages)) {
		// Thinking refuses the sampling knobs, so they are not sent at all
		// rather than sent and refused.
		if budget := model.options.ThinkingBudget; budget > 0 {
			payload.Thinking = map[string]any{"type": "enabled", "budget_tokens": budget}
			// The budget is part of max_tokens, and the API refuses a
			// request whose budget is not below it.
			if payload.MaxTokens <= budget {
				payload.MaxTokens = budget + DefaultAnthropicMaxTokens
			}
		} else {
			payload.Thinking = map[string]any{"type": "adaptive"}
		}
	} else {
		payload.Temperature, payload.TopP, payload.TopK = request.Temperature, request.TopP, model.options.TopK
	}

	var system []string
	for _, message := range request.Messages {
		switch message.Role {
		case RoleSystem:
			if text := strings.TrimSpace(message.Content); text != "" {
				system = append(system, message.Content)
			}
			continue
		case RoleTool:
			block := map[string]any{"type": "tool_result", "tool_use_id": message.ToolCallID}
			if message.Content != "" {
				block["content"] = message.Content
			}
			payload.appendBlocks("user", mustBlock(block))
		case RoleAssistant:
			var blocks []json.RawMessage
			if len(message.ReasoningBlocks) > 0 {
				var thinking []json.RawMessage
				if err := json.Unmarshal(message.ReasoningBlocks, &thinking); err == nil {
					blocks = append(blocks, thinking...)
				}
			}
			if strings.TrimSpace(message.Content) != "" {
				blocks = append(blocks, mustBlock(map[string]any{"type": "text", "text": message.Content}))
			}
			for _, call := range message.ToolCalls {
				blocks = append(blocks, mustBlock(map[string]any{
					"type": "tool_use", "id": call.ID, "name": call.Name, "input": toolUseInput(call.Arguments),
				}))
			}
			// An assistant turn with nothing in it is refused by the API,
			// and dropping it loses nothing.
			if len(blocks) > 0 {
				payload.appendBlocks("assistant", blocks...)
			}
		default:
			var blocks []json.RawMessage
			if message.Content != "" {
				blocks = append(blocks, mustBlock(map[string]any{"type": "text", "text": message.Content}))
			}
			for _, image := range message.Images {
				blocks = append(blocks, mustBlock(anthropicImage(image)))
			}
			if len(blocks) > 0 {
				payload.appendBlocks("user", blocks...)
			}
		}
	}
	payload.System = strings.Join(system, "\n\n")
	if len(payload.Messages) == 0 {
		return anthropicRequest{}, fmt.Errorf("the model request has no message to send")
	}

	for _, tool := range request.Tools {
		schema := tool.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		payload.Tools = append(payload.Tools, anthropicTool{
			Name: tool.Name, Description: tool.Description, InputSchema: schema,
		})
	}
	if len(payload.Tools) > 0 {
		switch request.ToolChoice {
		case ToolChoiceRequired:
			payload.ToolChoice = map[string]any{"type": "any"}
		case ToolChoiceNone:
			payload.ToolChoice = map[string]any{"type": "none"}
		}
	}
	return payload, nil
}

// unsignedToolTurn reports whether the conversation is waiting on the results
// of tools that were asked for without thinking.
//
// The API refuses a thinking budget on such a request: the turn that asked must
// open with its own signed thinking. (Adaptive thinking has no such rule.) It is what another provider's model leaves
// behind when this one takes over as the fallback, and what a turn made to
// call a tool leaves, since that turn cannot think either. The request goes
// out without thinking instead of being refused.
func unsignedToolTurn(messages []Message) bool {
	for index := len(messages) - 1; index >= 0; index-- {
		switch message := messages[index]; {
		case message.Role == RoleTool:
			continue
		case message.Role == RoleAssistant && len(message.ToolCalls) > 0:
			return len(message.ReasoningBlocks) == 0
		default:
			return false
		}
	}
	return false
}

// appendBlocks adds content to the conversation, merging into the previous
// turn when it has the same role.
func (payload *anthropicRequest) appendBlocks(role string, blocks ...json.RawMessage) {
	if last := len(payload.Messages) - 1; last >= 0 && payload.Messages[last].Role == role {
		payload.Messages[last].Content = append(payload.Messages[last].Content, blocks...)
		return
	}
	payload.Messages = append(payload.Messages, anthropicMessage{Role: role, Content: blocks})
}

// mustBlock encodes a content block built from plain values, which cannot
// fail to encode.
func mustBlock(block map[string]any) json.RawMessage {
	encoded, _ := json.Marshal(block)
	return encoded
}

// toolUseInput is a tool call's arguments as the object a tool_use block
// carries. Arguments that never parsed, or that are not an object, are
// replayed as {}: the tool result answering the call already quotes them.
func toolUseInput(arguments json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(arguments)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return json.RawMessage(`{}`)
	}
	return trimmed
}

// anthropicImage is an image part as the Messages API takes it: a data URI
// becomes a base64 source, anything else is passed as a URL source.
func anthropicImage(image string) map[string]any {
	if rest, isData := strings.CutPrefix(image, "data:"); isData {
		if header, data, found := strings.Cut(rest, ","); found && strings.HasSuffix(header, ";base64") {
			return map[string]any{"type": "image", "source": map[string]any{
				"type": "base64", "media_type": strings.TrimSuffix(header, ";base64"), "data": data,
			}}
		}
	}
	return map[string]any{"type": "image", "source": map[string]any{"type": "url", "url": image}}
}

// anthropicTurn reads an assistant turn out of its content blocks: the text
// blocks joined as its content, the tool_use blocks as its calls, and the
// thinking blocks kept whole to be sent back with it.
func anthropicTurn(content []json.RawMessage) (Message, error) {
	message := Message{Role: RoleAssistant}
	var text, reasoning strings.Builder
	var thinking []json.RawMessage
	for _, raw := range content {
		var block anthropicBlock
		if err := json.Unmarshal(raw, &block); err != nil {
			return Message{}, fmt.Errorf("decode model response: %w", err)
		}
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "tool_use":
			arguments := json.RawMessage(`{}`)
			if trimmed := bytes.TrimSpace(block.Input); len(trimmed) > 0 && string(trimmed) != "null" {
				arguments = trimmed
				// Input that arrived as a string is the raw text of a
				// stream that did not parse: hand it on as the text the
				// model sent, so the runtime answers it with the error.
				var unparsed string
				if json.Unmarshal(trimmed, &unparsed) == nil {
					arguments = toolCallArguments(unparsed)
				}
			}
			message.ToolCalls = append(message.ToolCalls, ToolCall{ID: block.ID, Name: block.Name, Arguments: arguments})
		case "thinking":
			if block.Thinking != "" {
				if reasoning.Len() > 0 {
					reasoning.WriteString("\n\n")
				}
				reasoning.WriteString(block.Thinking)
			}
			thinking = append(thinking, raw)
		case "redacted_thinking":
			thinking = append(thinking, raw)
		}
	}
	message.Content = text.String()
	message.Reasoning = reasoning.String()
	if len(thinking) > 0 {
		encoded, err := json.Marshal(thinking)
		if err != nil {
			return Message{}, fmt.Errorf("keep model thinking: %w", err)
		}
		message.ReasoningBlocks = encoded
	}
	return message, nil
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	MaxTokens   int                `json:"max_tokens"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
	ToolChoice  map[string]any     `json:"tool_choice,omitempty"`
	Temperature *float64           `json:"temperature,omitempty"`
	TopP        *float64           `json:"top_p,omitempty"`
	TopK        *int               `json:"top_k,omitempty"`
	Thinking    map[string]any     `json:"thinking,omitempty"`
	Stream      bool               `json:"stream,omitempty"`
}

type anthropicMessage struct {
	Role string `json:"role"`
	// Content is kept as raw blocks so a thinking block goes back exactly as
	// it came, signature included.
	Content []json.RawMessage `json:"content"`
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type anthropicBlock struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	Thinking string          `json:"thinking"`
}

type anthropicError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type anthropicResponse struct {
	Type        string                `json:"type"`
	Content     []json.RawMessage     `json:"content"`
	StopReason  string                `json:"stop_reason"`
	StopDetails *anthropicStopDetails `json:"stop_details"`
	Usage       anthropicUsage        `json:"usage"`
	Error       *anthropicError       `json:"error"`
}

// anthropicStopDetails explains a refusal: which classifier category declined.
type anthropicStopDetails struct {
	Category string `json:"category"`
}

type anthropicStreamEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage anthropicUsage `json:"usage"`
	} `json:"message"`
	ContentBlock json.RawMessage `json:"content_block"`
	Delta        struct {
		Type        string                `json:"type"`
		Text        string                `json:"text"`
		PartialJSON string                `json:"partial_json"`
		Thinking    string                `json:"thinking"`
		Signature   string                `json:"signature"`
		StopReason  string                `json:"stop_reason"`
		StopDetails *anthropicStopDetails `json:"stop_details"`
	} `json:"delta"`
	Usage *anthropicUsage `json:"usage"`
	Error *anthropicError `json:"error"`
}

type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

// toUsage counts every input token the call was billed for as a prompt
// token, cached ones included, which is what OpenAI's prompt_tokens counts
// too, so metering reads the two providers alike.
func (usage anthropicUsage) toUsage() Usage {
	prompt := usage.InputTokens + usage.CacheCreationInputTokens + usage.CacheReadInputTokens
	return Usage{
		PromptTokens: prompt, CompletionTokens: usage.OutputTokens,
		TotalTokens: prompt + usage.OutputTokens,
	}
}
