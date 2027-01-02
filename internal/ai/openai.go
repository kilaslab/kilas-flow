package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// OpenAICompatible is a ChatModel over the OpenAI chat-completions API shape.
//
// It is an adapter: nothing above ChatModel knows this type exists, so a
// framework-backed runtime can replace it without touching the engine, the
// registry, or workflow JSON.
type OpenAICompatible struct {
	client  *http.Client
	baseURL string
	apiKey  string
	// scope is the credential's redirect bound, carried on every request's
	// context. Nil for a model called with no credential.
	scope *safehttp.CredentialScope
	// completionsURL replaces baseURL + "/chat/completions" for an endpoint
	// that addresses the model in its path rather than in the body: Azure
	// OpenAI's /openai/deployments/{deployment}/chat/completions?api-version=…
	completionsURL string
	// keyHeader, when set, carries the key in that header as it is instead
	// of in an Authorization bearer header: Azure OpenAI reads `api-key`.
	keyHeader string
}

var _ ChatModel = (*OpenAICompatible)(nil)

// NewOpenAICompatible builds the adapter.
//
// The HTTP client is supplied rather than constructed so the deployment's
// outbound policy — including the SSRF guard — applies to model calls exactly
// as it does to an HTTP Request node.
func NewOpenAICompatible(client *http.Client, baseURL, apiKey string) *OpenAICompatible {
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	return &OpenAICompatible{client: client, baseURL: baseURL, apiKey: apiKey}
}

// DefaultAzureOpenAIAPIVersion is the api-version an Azure OpenAI call sends
// when its credential names none: n8n's own default for the credential.
const DefaultAzureOpenAIAPIVersion = "2025-03-01-preview"

// AzureOpenAIEndpoint is the resource endpoint an Azure OpenAI credential
// addresses: its own endpoint when it names one, else the resource's default
// host. Empty when it names neither, or names a resource that is not one
// host label.
//
// The resource name is spliced into a host, so it has to be a label: a name
// such as `evil.example#` would otherwise make the call's host
// evil.example. The credential's domain scope would still refuse that host,
// but only while the scope is Azure's default; this keeps the endpoint on
// openai.azure.com whatever the scope says.
func AzureOpenAIEndpoint(resourceName, endpoint string) string {
	if endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/"); endpoint != "" {
		return endpoint
	}
	if resourceName = strings.TrimSpace(resourceName); azureResourceLabel(resourceName) {
		return "https://" + resourceName + ".openai.azure.com"
	}
	return ""
}

// azureResourceLabel reports whether name can be the first label of a
// resource's host: letters, digits and inner hyphens, at most 63 of them.
func azureResourceLabel(name string) bool {
	if name == "" || len(name) > 63 || name[0] == '-' || name[len(name)-1] == '-' {
		return false
	}
	for _, character := range name {
		switch {
		case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z',
			character >= '0' && character <= '9', character == '-':
		default:
			return false
		}
	}
	return true
}

// NewAzureOpenAI builds the adapter for one Azure OpenAI deployment.
//
// Azure speaks the chat-completions protocol unchanged, so this is the same
// adapter with two differences: the deployment is named in the path, with the
// API version in the query, and the key travels in an `api-key` header. The
// body's model field still goes out, and Azure ignores it.
func NewAzureOpenAI(client *http.Client, endpoint, deployment, apiVersion, apiKey string) *OpenAICompatible {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if apiVersion = strings.TrimSpace(apiVersion); apiVersion == "" {
		apiVersion = DefaultAzureOpenAIAPIVersion
	}
	model := NewOpenAICompatible(client, endpoint, apiKey)
	model.completionsURL = endpoint + "/openai/deployments/" + url.PathEscape(strings.TrimSpace(deployment)) +
		"/chat/completions?api-version=" + url.QueryEscape(apiVersion)
	model.keyHeader = "api-key"
	return model
}

// WithCredentialScope binds the key's credential scope to every request the
// adapter sends, and returns the adapter.
//
// The key rides in an Authorization header, which Go drops across a host
// change but keeps on a same-host redirect — including one that steps down
// from https to plain http, where the key would cross the network in the
// clear. The redirect check reads the scope off the request's context, so
// without it none of the credential's redirect rules apply to a model call.
func (model *OpenAICompatible) WithCredentialScope(scope safehttp.CredentialScope) *OpenAICompatible {
	model.scope = &scope
	return model
}

// Complete returns one assistant turn.
func (model *OpenAICompatible) Complete(ctx context.Context, request ModelRequest) (ModelResponse, error) {
	body, err := model.send(ctx, request, false)
	if err != nil {
		return ModelResponse{}, err
	}
	var payload chatCompletion
	if err := json.Unmarshal(body, &payload); err != nil {
		return ModelResponse{}, fmt.Errorf("decode model response: %w", err)
	}
	if len(payload.Choices) == 0 || payload.Choices[0].FinishReason == "error" {
		// Some gateways answer 200 and put the provider's failure in the body.
		if err := payload.failure("model request", body); err != nil {
			return ModelResponse{}, err
		}
		if len(payload.Choices) == 0 {
			return ModelResponse{}, fmt.Errorf("model returned no choices")
		}
		return ModelResponse{}, fmt.Errorf("model request failed: the provider ended the answer with finish reason error")
	}
	message := payload.Choices[0].Message.toMessage()
	if err := emptyAnswerError(payload.Choices[0].FinishReason, message); err != nil {
		return ModelResponse{}, err
	}
	return ModelResponse{
		Message:      message,
		Usage:        payload.Usage.toUsage(),
		FinishReason: payload.Choices[0].FinishReason,
	}, nil
}

// emptyAnswerError is why a turn holds nothing, when its finish reason says so.
//
// A reasoning model's thinking counts against the token limit, so a small limit
// can be spent before the first word. Returned as an answer, that reached the
// next step as an empty text on a run that had succeeded. An answer cut short is
// still returned: its text is usable, and its finish reason says that it is
// partial.
func emptyAnswerError(finishReason string, message Message) error {
	if len(message.ToolCalls) > 0 || strings.TrimSpace(message.Content) != "" {
		return nil
	}
	// Gemini's endpoint may say more behind the reason, as in "content_filter:
	// PROHIBITED_CONTENT", and has one of its own for a call it cannot read.
	reason, detail, _ := strings.Cut(strings.ToLower(finishReason), ":")
	if detail = strings.TrimSpace(detail); detail != "" {
		detail = " (" + detail + ")"
	}
	switch reason {
	case "length":
		return errNoRoomToAnswer
	case "content_filter":
		return fmt.Errorf("%w: the provider's content filter stopped the answer%s", ErrDeclined, detail)
	case "function_call_filter", "malformed_function_call":
		return fmt.Errorf("the model wrote a tool call that the provider could not read%s, so there is no answer; run it again", detail)
	}
	return nil
}

// errNoRoomToAnswer is a token limit that was spent before the answer began.
var errNoRoomToAnswer = errors.New("the model reached its token limit before it began to answer, thinking included " +
	"(raise the model node's Maximum number of tokens option)")

// Stream emits incremental content and returns the completed turn.
func (model *OpenAICompatible) Stream(ctx context.Context, request ModelRequest, onChunk func(string)) (ModelResponse, error) {
	response, err := model.post(ctx, request, true)
	if err != nil {
		return ModelResponse{}, err
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		return ModelResponse{}, modelStatusError(response, model.apiKey)
	}

	var content, reasoning strings.Builder
	assembled := ModelResponse{Message: Message{Role: RoleAssistant}}
	var toolCalls streamedToolCalls
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	// A stream that ends without the provider saying it is done was cut off:
	// the connection closed cleanly mid-answer, and what had arrived — half a
	// sentence, or half a tool call's arguments — is not the answer. Either
	// end marker the protocol has makes it complete: the `data: [DONE]` line,
	// or a finish_reason on the choice. Not both, because compatible servers
	// differ: some send finish_reason and never [DONE], and OpenAI itself
	// sends the usage frame between the two, so a stream cut off there has the
	// whole answer and only lacks its token count.
	finished := false
	// notStream is what came before any data line: a server that fails before
	// it starts to stream may answer 200 with the error as a plain body.
	var notStream bytes.Buffer
	streaming := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			if !streaming && notStream.Len()+len(line) < 64*1024 {
				notStream.WriteString(line)
			}
			continue
		}
		streaming = true
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			finished = true
			break
		}
		var chunk chatCompletionChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			// A malformed frame mid-stream is not worth failing a run that is
			// otherwise producing output.
			continue
		}
		// A provider that fails after the response has started cannot change
		// the status, so it says so in a frame; the stream then usually ends,
		// often with [DONE], and what came before it is not an answer.
		if err := chunk.failure("model stream", []byte(payload)); err != nil {
			return ModelResponse{}, err
		}
		if chunk.Usage != nil {
			assembled.Usage = chunk.Usage.toUsage()
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if choice.FinishReason != "" {
			assembled.FinishReason = choice.FinishReason
			finished = true
		}
		// Thinking streams ahead of the answer under whichever name the
		// provider gives it. It is assembled to be sent back with the turn,
		// never emitted as content.
		if text := choice.Delta.Reasoning; text != "" {
			reasoning.WriteString(text)
			assembled.Message.ReasoningField = wireReasoning
		} else if text := choice.Delta.ReasoningContent; text != "" {
			reasoning.WriteString(text)
			assembled.Message.ReasoningField = wireReasoningContent
		}
		text := string(choice.Delta.Content)
		if text == "" {
			text = choice.Delta.Refusal
		}
		if text != "" {
			content.WriteString(text)
			if onChunk != nil {
				onChunk(text)
			}
		}
		// Tool calls arrive in fragments, so they are assembled rather than
		// replaced.
		for _, delta := range choice.Delta.ToolCalls {
			toolCalls.add(delta)
		}
	}
	if err := streamEndError(ctx, scanner.Err(), finished); err != nil {
		var refused providerError
		if errors.Is(err, errStreamCutOff) && json.Unmarshal(notStream.Bytes(), &refused) == nil {
			if failure := refused.failure("model request", notStream.Bytes()); failure != nil {
				return ModelResponse{}, failure
			}
		}
		return ModelResponse{}, err
	}
	// OpenRouter ends an answer its upstream failed with finish_reason
	// "error", and the error frame that normally rides with it can be absent.
	if assembled.FinishReason == "error" {
		return ModelResponse{}, fmt.Errorf("model stream failed: the provider ended the answer with finish reason error")
	}

	assembled.Message.Content = content.String()
	assembled.Message.Reasoning = reasoning.String()
	assembled.Message = withoutLeakedReasoning(assembled.Message)
	assembled.Message.ToolCalls = toolCalls.complete()
	if err := emptyAnswerError(assembled.FinishReason, assembled.Message); err != nil {
		return ModelResponse{}, err
	}
	return assembled, nil
}

func (model *OpenAICompatible) send(ctx context.Context, request ModelRequest, stream bool) ([]byte, error) {
	response, err := model.post(ctx, request, stream)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		return nil, modelStatusError(response, model.apiKey)
	}
	var buffer bytes.Buffer
	if _, err := buffer.ReadFrom(response.Body); err != nil {
		return nil, fmt.Errorf("read model response: %w", err)
	}
	return buffer.Bytes(), nil
}

func (model *OpenAICompatible) post(ctx context.Context, request ModelRequest, stream bool) (*http.Response, error) {
	payload := chatRequest{
		Model: request.Model, Stream: stream,
		Temperature: request.Temperature, TopP: request.TopP,
		FrequencyPenalty: request.FrequencyPenalty, PresencePenalty: request.PresencePenalty,
		ReasoningEffort: request.ReasoningEffort,
	}
	// OpenAI's reasoning models refuse max_tokens, and its other models read
	// either name. Compatible servers may know only the older one, so it is
	// what everyone else is sent.
	openAI := model.isOpenAI()
	if openAI {
		payload.MaxCompletionTokens = request.MaxTokens
	} else {
		payload.MaxTokens = request.MaxTokens
	}
	if request.ResponseSchema != nil {
		payload.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: &responseSchema{
			Name: "answer", Schema: request.ResponseSchema.Schema, Strict: request.ResponseSchema.Strict,
		}}
	} else if request.ResponseFormat != "" {
		payload.ResponseFormat = &responseFormat{Type: request.ResponseFormat}
	}
	if stream && !model.countsStreamsUnasked() {
		// A provider reports token usage on a streamed run only when asked to.
		// Without this the final chunk carries no `usage` object, every
		// streamed completion accounts for zero tokens, and every cost figure
		// built on that number is wrong — while streaming is on by default.
		//
		// Sent only when streaming: several OpenAI-compatible endpoints reject
		// `stream_options` outright on a non-streamed request.
		payload.StreamOptions = &streamOptions{IncludeUsage: true}
	}
	for _, message := range request.Messages {
		wire := wireMessageFrom(message)
		if openAI {
			// Another provider's extras, on the calls of a run that went on
			// here after its model failed, mean nothing to OpenAI.
			for index := range wire.ToolCalls {
				wire.ToolCalls[index].ExtraContent = nil
			}
		}
		payload.Messages = append(payload.Messages, wire)
	}
	for _, tool := range request.Tools {
		parameters := toolParameters(tool)
		payload.Tools = append(payload.Tools, wireTool{
			Type: "function",
			Function: wireToolFunction{
				Name: tool.Name, Description: tool.Description, Parameters: parameters,
			},
		})
	}

	// Only beside tools: the API refuses a tool_choice on a request that
	// defines none.
	if len(payload.Tools) > 0 {
		payload.ToolChoice = string(request.ToolChoice)
	}

	response, err := model.sendPayload(ctx, request, stream, payload)
	// A field that this server cannot know to be unwelcome is taken out once the
	// provider has named it: which model stands behind Azure or a gateway is not
	// known before, and neither is how strict an address of the author's own is.
	for err == nil && (response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnprocessableEntity) &&
		(payload.MaxTokens != 0 || payload.StreamOptions != nil) {
		refusal, readErr := io.ReadAll(io.LimitReader(response.Body, 64*1024))
		response.Body.Close()
		switch {
		case readErr == nil && payload.MaxTokens != 0 && bytes.Contains(refusal, []byte("max_completion_tokens")):
			payload.MaxTokens, payload.MaxCompletionTokens = 0, payload.MaxTokens
		case readErr == nil && payload.StreamOptions != nil && bytes.Contains(refusal, []byte("stream_options")):
			payload.StreamOptions = nil
		default:
			response.Body = io.NopCloser(bytes.NewReader(refusal))
			return response, nil
		}
		response, err = model.sendPayload(ctx, request, stream, payload)
	}
	return response, err
}

// countsStreamsUnasked reports whether requests go to Mistral, which ends every
// stream with its token count and refuses a request that holds a field it does
// not know, stream_options among them.
func (model *OpenAICompatible) countsStreamsUnasked() bool {
	target, err := url.Parse(model.baseURL)
	return err == nil && strings.EqualFold(target.Hostname(), "api.mistral.ai")
}

// toolParameters is a tool's schema as every provider takes it. One schema that a
// provider refuses ends the whole request, and the ones MCP servers and authors
// write leave out what their own reader does not need: OpenAI refuses an object
// at the top without properties and a list that does not say what it holds, and
// Anthropic and Gemini the name of the draft a schema was written in.
func toolParameters(tool ToolDefinition) map[string]any {
	parameters := make(map[string]any, len(tool.Parameters)+2)
	parameters["type"], parameters["properties"] = "object", map[string]any{}
	maps.Copy(parameters, withListItems(tool.Parameters))
	if parameters["properties"] == nil {
		parameters["properties"] = map[string]any{}
	}
	delete(parameters, "$schema")
	return parameters
}

// withListItems is a schema in which every list says what it holds, if only that
// it may be anything. What says so already is not copied.
func withListItems(schema map[string]any) map[string]any {
	completed, _ := completeLists(schema)
	return completed
}

func completeLists(schema map[string]any) (map[string]any, bool) {
	completed, copied := schema, false
	set := func(key string, value any) {
		if !copied {
			completed, copied = maps.Clone(schema), true
		}
		completed[key] = value
	}
	if _, present := schema["items"]; !present && namesType(schema["type"], "array") {
		set("items", map[string]any{})
	}
	for _, key := range []string{"items", "additionalProperties"} {
		if nested, isSchema := schema[key].(map[string]any); isSchema {
			if fixed, changed := completeLists(nested); changed {
				set(key, fixed)
			}
		}
	}
	for _, key := range []string{"properties", "$defs", "definitions"} {
		members, _ := schema[key].(map[string]any)
		var fixedMembers map[string]any
		for name, member := range members {
			nested, _ := member.(map[string]any)
			if fixed, changed := completeLists(nested); changed {
				if fixedMembers == nil {
					fixedMembers = maps.Clone(members)
				}
				fixedMembers[name] = fixed
			}
		}
		if fixedMembers != nil {
			set(key, fixedMembers)
		}
	}
	for _, key := range []string{"anyOf", "oneOf", "allOf"} {
		members, _ := schema[key].([]any)
		var fixedMembers []any
		for index, member := range members {
			nested, _ := member.(map[string]any)
			if fixed, changed := completeLists(nested); changed {
				if fixedMembers == nil {
					fixedMembers = slices.Clone(members)
				}
				fixedMembers[index] = fixed
			}
		}
		if fixedMembers != nil {
			set(key, fixedMembers)
		}
	}
	return completed, copied
}

// namesType reports whether a schema's type is name, or a list that holds it.
func namesType(declared any, name string) bool {
	switch typed := declared.(type) {
	case string:
		return typed == name
	case []string:
		return slices.Contains(typed, name)
	case []any:
		return slices.Contains(typed, any(name))
	}
	return false
}

// isOpenAI reports whether requests go to OpenAI itself.
func (model *OpenAICompatible) isOpenAI() bool {
	target, err := url.Parse(model.baseURL)
	return err == nil && model.completionsURL == "" && strings.EqualFold(target.Hostname(), "api.openai.com")
}

func (model *OpenAICompatible) sendPayload(ctx context.Context, request ModelRequest, stream bool, payload chatRequest) (*http.Response, error) {
	target := model.completionsURL
	if target == "" {
		target = model.baseURL + "/chat/completions"
	}
	return sendModelRequest(ctx, model.client, model.scope, request, stream, target, payload, model.apiKey, func(httpRequest *http.Request) {
		if model.apiKey == "" {
			return
		}
		if model.keyHeader != "" {
			httpRequest.Header.Set(model.keyHeader, model.apiKey)
			return
		}
		httpRequest.Header.Set("Authorization", "Bearer "+model.apiKey)
	})
}

// sendModelRequest posts one model request with the rules every
// adapter shares: a deadline per attempt (an idle one for a stream), the
// credential's redirect scope on the context, retries with backoff on a
// refusal worth retrying, and a transport error with the URL redacted.
// authenticate sets the adapter's own key headers on every attempt; apiKey is
// that key, withheld from the error a refused attempt leaves behind.
func sendModelRequest(ctx context.Context, client *http.Client, scope *safehttp.CredentialScope, request ModelRequest, stream bool, target string, payload any, apiKey string, authenticate func(*http.Request)) (*http.Response, error) {
	// Retrying happens here rather than around Complete or Stream because this
	// is the last point at which nothing has been consumed yet: a stream that
	// has already emitted chunks to the caller cannot be replayed, and a
	// retry loop one level up would duplicate half an answer.
	attempts := min(max(request.MaxRetries, 0), MaxModelRetries) + 1
	var lastErr error
	for attempt := range attempts {
		if err := ctx.Err(); err != nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, err
		}
		// Each attempt gets its own deadline, the way a provider's timeout
		// option is meant: a slow answer is this request's problem, not the
		// conversation's. The deadline is released when the body is closed,
		// so a streamed answer is not cut off by the call returning.
		//
		// A streamed answer is bounded by silence rather than by length. A
		// reasoning model streams its thinking for a long time before the
		// first word of the answer — gemma4 on Ollama sends a frame within a
		// second and content only after eighty — and a total deadline cut
		// such a stream off while it was plainly alive. The same duration
		// still bounds the wait for the first byte and every pause after it.
		attemptCtx := ctx
		cancel := context.CancelFunc(func() {})
		var idle *idleDeadline
		if request.Timeout > 0 {
			if stream {
				idle = newIdleDeadline(ctx, request.Timeout)
				attemptCtx, cancel = idle.ctx, idle.stop
			} else {
				attemptCtx, cancel = context.WithTimeout(ctx, request.Timeout)
			}
		}
		if scope != nil {
			attemptCtx = safehttp.WithCredentialScope(attemptCtx, *scope)
		}
		httpRequest, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, target, nil)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("build model request: %w", err)
		}
		if err := setModelRequestBody(httpRequest, payload); err != nil {
			cancel()
			return nil, err
		}
		httpRequest.Header.Set("Content-Type", "application/json")
		if authenticate != nil {
			authenticate(httpRequest)
		}
		if stream {
			httpRequest.Header.Set("Accept", "text/event-stream")
		}

		response, err := awaiting.Do(client, httpRequest)
		if err != nil {
			cancel()
			// The transport error prints the URL, which a provider's base URL
			// may have given a key in its query: only the scheme and host go on.
			err = safehttp.RedactError(err)
			// The attempt's own deadline is named only when the attempt is
			// what expired. A caller whose context ended first — the
			// deployment's run ceiling on an agent node — did not ask for too
			// little time: naming the request timeout there reported a
			// duration that had not elapsed and pointed the user at an option
			// that cannot raise a bound the node does not own.
			if request.Timeout > 0 && (errors.Is(attemptCtx.Err(), context.DeadlineExceeded) || idle.expired()) && ctx.Err() == nil {
				lastErr = fmt.Errorf("model request did not answer within %s (raise the model node's Timeout option to allow longer): %w", request.Timeout, err)
			} else {
				lastErr = fmt.Errorf("call model: %w", err)
			}
			if attempt+1 < attempts {
				if err := waitBeforeRetry(ctx, retryDelay(attempt, "")); err != nil {
					return nil, lastErr
				}
			}
			continue
		}
		if attempt+1 < attempts && retryableStatus(response.StatusCode) {
			// The body is drained and closed rather than abandoned so the
			// connection returns to the pool instead of being torn down on
			// every retry.
			lastErr = modelStatusError(response, apiKey)
			retryAfter := response.Header.Get("Retry-After")
			response.Body.Close()
			cancel()
			// A rate limit answered immediately produces the same rate limit:
			// back off, and honour the delay the provider asked for.
			if err := waitBeforeRetry(ctx, retryDelay(attempt, retryAfter)); err != nil {
				return nil, lastErr
			}
			continue
		}
		if request.Timeout > 0 {
			body := response.Body
			if idle != nil {
				body = idle.watch(body)
			}
			response.Body = cancelOnClose{ReadCloser: body, cancel: cancel}
		} else {
			cancel()
		}
		return response, nil
	}
	return nil, lastErr
}

// cancelOnClose releases an attempt's deadline once its body has been read,
// rather than when the call returned: a streamed answer is still arriving
// after post() hands the response back.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (body cancelOnClose) Close() error {
	err := body.ReadCloser.Close()
	body.cancel()
	return err
}

// Retry pacing: a refusal worth retrying is a refusal worth waiting out, and
// three requests a millisecond apart spend the user's quota to collect the
// same answer again.
const (
	// MaxModelRetries is the most a model request is sent again, whatever the
	// node asks for: a retry waits up to ten seconds, so ten outlast a throttle
	// of over a minute, and a mistyped number does not keep a run at a provider
	// that is down.
	MaxModelRetries = 10

	retryBackoffBase = 250 * time.Millisecond
	retryBackoffCap  = 10 * time.Second
)

// retryDelay is how long to wait before the retry that follows attempt
// (zero-based). A provider that states Retry-After is obeyed within this
// deployment's ceiling; otherwise the delay doubles per attempt, with jitter
// so several nodes that hit one rate limit do not return in lockstep.
func retryDelay(attempt int, retryAfter string) time.Duration {
	if seconds, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && seconds > 0 {
		delay := time.Duration(seconds) * time.Second
		if delay > retryBackoffCap {
			delay = retryBackoffCap
		}
		return delay
	}
	delay := retryBackoffBase
	for range attempt {
		delay *= 2
		if delay >= retryBackoffCap {
			delay = retryBackoffCap
			break
		}
	}
	if half := delay / 2; half > 0 {
		delay += time.Duration(rand.Int64N(int64(half)))
	}
	return delay
}

// waitBeforeRetry pauses until the delay elapses or the run is cancelled. It
// is a variable so a test can observe the pacing without spending it.
var waitBeforeRetry = func(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	return awaiting.Pause(ctx, delay)
}

// retryableStatus reports a refusal worth sending again.
//
// Rate limiting and a server-side fault are transient by definition; a 400 or a
// 401 is the request itself being wrong, and re-sending it only spends the
// user's quota to receive the same answer.
func retryableStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

// modelStatusError reports a provider failure without echoing the request,
// which would carry the conversation and the API key header.
//
// A gateway may echo the key in its error body. The key is withheld before
// the body is cut: the run's own scrubbing matches whole values only, so a
// cut through the key would leave its first part in the error for good.
func modelStatusError(response *http.Response, apiKey string) error {
	var buffer bytes.Buffer
	_, _ = buffer.ReadFrom(response.Body)
	detail := strings.TrimSpace(withholdKey(buffer.String(), apiKey))
	if len(detail) > 500 {
		detail = detail[:500]
	}
	if detail == "" {
		return fmt.Errorf("model request failed with status %d", response.StatusCode)
	}
	refused := fmt.Errorf("model request failed with status %d: %s", response.StatusCode, detail)
	if response.StatusCode == http.StatusBadRequest && slices.ContainsFunc(textRefusals, func(sign string) bool { return strings.Contains(detail, sign) }) {
		return declinedError{refused}
	}
	return refused
}

// textRefusals are what a provider says of a 400 that is about this text, and
// not about the request: its filter stopped it, as Azure's does, or it is too
// long.
var textRefusals = []string{"content_filter", "content_policy_violation", "context_length_exceeded", "prompt is too long"}

// declinedError is a refusal that counts as ErrDeclined and keeps its own words.
type declinedError struct{ error }

func (declinedError) Is(target error) bool { return target == ErrDeclined }

// withholdKey replaces every occurrence of the key in text. A key shorter
// than the run's scrubbing minimum is left alone, as the run leaves it.
func withholdKey(text, apiKey string) string {
	if len(apiKey) < 4 {
		return text
	}
	return strings.ReplaceAll(text, apiKey, execution.RedactedValue)
}

type chatRequest struct {
	Model               string          `json:"model"`
	Messages            []wireMessage   `json:"messages"`
	Tools               []wireTool      `json:"tools,omitempty"`
	ToolChoice          string          `json:"tool_choice,omitempty"`
	Temperature         *float64        `json:"temperature,omitempty"`
	TopP                *float64        `json:"top_p,omitempty"`
	FrequencyPenalty    *float64        `json:"frequency_penalty,omitempty"`
	PresencePenalty     *float64        `json:"presence_penalty,omitempty"`
	MaxTokens           int             `json:"max_tokens,omitempty"`
	MaxCompletionTokens int             `json:"max_completion_tokens,omitempty"`
	ReasoningEffort     string          `json:"reasoning_effort,omitempty"`
	ResponseFormat      *responseFormat `json:"response_format,omitempty"`
	Stream              bool            `json:"stream,omitempty"`
	StreamOptions       *streamOptions  `json:"stream_options,omitempty"`
}

// picturesApart are the pictures that the messages' JSON has marks for.
func (request chatRequest) picturesApart() (pictures []string) {
	for _, message := range request.Messages {
		for _, image := range message.Images {
			if _, apart := pictureApart(image); apart != "" {
				pictures = append(pictures, apart)
			}
		}
	}
	return pictures
}

// responseFormat is the `response_format` object of the chat-completions API,
// carried as a pointer so an absent instruction sends no key at all: several
// OpenAI-compatible endpoints refuse the object outright even with a value
// they would otherwise ignore.
type responseFormat struct {
	Type       string          `json:"type"`
	JSONSchema *responseSchema `json:"json_schema,omitempty"`
}

// responseSchema is the schema of a `json_schema` response format. The API
// requires the name, which nothing reads back.
type responseSchema struct {
	Name   string         `json:"name"`
	Schema map[string]any `json:"schema"`
	Strict bool           `json:"strict,omitempty"`
}

// streamOptions asks the provider for the accounting it otherwise withholds.
type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type wireMessage struct {
	Role       string         `json:"role"`
	Content    wireText       `json:"content,omitempty"`
	Name       string         `json:"name,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
	// A reasoning model's thinking arrives under one of two names: Ollama and
	// OpenRouter say `reasoning`, DeepSeek and vLLM `reasoning_content`. A
	// replayed turn carries it back under the name it came in.
	Reasoning        string `json:"reasoning,omitempty"`
	ReasoningContent string `json:"reasoning_content,omitempty"`
	// Refusal is what OpenAI answers instead of the content when the model will
	// not do what it was asked. It is only ever read.
	Refusal string `json:"refusal,omitempty"`
	// Images never carry their own JSON: MarshalJSON folds them into the
	// content parts, and a decoded response has none.
	Images []string `json:"-"`
}

// wireText is a turn's content. It is sent as a string and read as either form
// the API has: a string, or a list of parts, which Mistral's reasoning models
// and some gateways answer with. Only text parts are the answer; a part that
// holds thinking is not.
type wireText string

func (text *wireText) UnmarshalJSON(data []byte) error {
	if len(data) == 0 || data[0] != '[' {
		return json.Unmarshal(data, (*string)(text))
	}
	var parts []struct {
		Type string          `json:"type"`
		Text json.RawMessage `json:"text"`
	}
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	var joined strings.Builder
	for _, part := range parts {
		var words string
		if (part.Type == "text" || part.Type == "") && json.Unmarshal(part.Text, &words) == nil {
			joined.WriteString(words)
		}
	}
	*text = wireText(joined.String())
	return nil
}

// The wire names a provider's thinking arrives under, as
// Message.ReasoningField records them.
const (
	wireReasoning        = "reasoning"
	wireReasoningContent = "reasoning_content"
)

// MarshalJSON writes the text-only shape unless the turn carries images, in
// which case content becomes the part list the OpenAI API expects —
// `[{type:"text"},{type:"image_url"}]` — while everything else is unchanged.
// A plain request keeps the string form, which every compatible endpoint
// accepts.
func (wire wireMessage) MarshalJSON() ([]byte, error) {
	type plain wireMessage
	if len(wire.Images) == 0 {
		if wire.Content == "" && (wire.Role == string(RoleAssistant) || wire.Role == string(RoleTool)) {
			// An assistant turn that only called tools is replayed with an
			// empty content rather than none: gemma4 on Ollama, handed the
			// turn without the key, answered the tool's result wrongly. A tool
			// that returned nothing is answered the same way: OpenAI refuses a
			// tool message with no content key.
			return json.Marshal(struct {
				plain
				Content string `json:"content"`
			}{plain: plain(wire)})
		}
		return json.Marshal(plain(wire))
	}
	parts := make([]map[string]any, 0, len(wire.Images)+1)
	if wire.Content != "" {
		parts = append(parts, map[string]any{"type": "text", "text": wire.Content})
	}
	for _, image := range wire.Images {
		url, _ := pictureApart(image)
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}})
	}
	type withParts struct {
		Role       string           `json:"role"`
		Content    []map[string]any `json:"content"`
		Name       string           `json:"name,omitempty"`
		ToolCallID string           `json:"tool_call_id,omitempty"`
		ToolCalls  []wireToolCall   `json:"tool_calls,omitempty"`
	}
	return json.Marshal(withParts{
		Role: wire.Role, Content: parts,
		Name: wire.Name, ToolCallID: wire.ToolCallID, ToolCalls: wire.ToolCalls,
	})
}

func wireMessageFrom(message Message) wireMessage {
	wire := wireMessage{
		Role: string(message.Role), Content: wireText(message.Content),
		Name: message.Name, ToolCallID: message.ToolCallID,
		Images: message.Images,
	}
	// The thinking goes back exactly as it was received, under the same
	// name. Thinking recovered from leaked tags has no name and stays here.
	switch message.ReasoningField {
	case wireReasoning:
		wire.Reasoning = message.Reasoning
	case wireReasoningContent:
		wire.ReasoningContent = message.Reasoning
	}
	for _, call := range message.ToolCalls {
		arguments := string(call.Arguments)
		// Arguments that never parsed are replayed as {}: Ollama refuses a
		// conversation whose tool-call arguments it cannot decode, and the
		// tool result answering this call already quotes the raw text.
		if arguments == "" || !json.Valid(call.Arguments) {
			arguments = "{}"
		}
		wire.ToolCalls = append(wire.ToolCalls, wireToolCall{
			ID: call.ID, Type: "function",
			Function: wireToolCallFunction{Name: call.Name, Arguments: arguments}, ExtraContent: call.ProviderData,
		})
	}
	return wire
}

func (wire wireMessage) toMessage() Message {
	message := Message{
		Role: Role(wire.Role), Content: string(wire.Content),
		Name: wire.Name, ToolCallID: wire.ToolCallID,
	}
	if message.Content == "" {
		message.Content = wire.Refusal
	}
	if wire.Reasoning != "" {
		message.Reasoning, message.ReasoningField = wire.Reasoning, wireReasoning
	} else if wire.ReasoningContent != "" {
		message.Reasoning, message.ReasoningField = wire.ReasoningContent, wireReasoningContent
	}
	for _, call := range wire.ToolCalls {
		message.ToolCalls = append(message.ToolCalls, ToolCall{
			ID: toolCallID(call.ID), Name: call.Function.Name, Arguments: toolCallArguments(call.Function.Arguments),
			ProviderData: providerData(call.ExtraContent),
		})
	}
	return withoutLeakedReasoning(message)
}

// reasoningTags delimit thinking that leaked into a turn's content because
// the provider did not parse it out: DeepSeek-style think blocks, and gemma4's
// thought channel.
var reasoningTags = []struct{ open, close string }{
	{"<think>", "</think>"},
	{"<|channel>", "<channel|>"},
}

// withoutLeakedReasoning takes leaked thinking out of a turn's content, so
// the answer a workflow reads is the answer alone. What was taken out becomes
// the turn's reasoning when the provider sent none of its own; it is never
// sent back, since no provider sent it as a field.
func withoutLeakedReasoning(message Message) Message {
	answer, leaked, found := splitLeakedReasoning(message.Content)
	if !found {
		return message
	}
	message.Content = answer
	if message.Reasoning == "" {
		message.Reasoning = leaked
	}
	return message
}

// toolCallArguments is the argument text a model sent with a tool call. No
// text at all is how a parameterless tool is called, so it becomes {}. Text
// that does not parse is kept exactly as sent: substituting {} ran the tool
// with input the model never gave and hid the mistake, while the runtime can
// answer the call with the parse error and let the model try again.
func toolCallArguments(text string) json.RawMessage {
	if strings.TrimSpace(text) == "" {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(text)
}

// splitLeakedReasoning separates leaked thinking from the answer. A closing
// tag with no opening before it means the chat template opened the block in
// the prompt — gemma4 streamed "…Let me re-run the calculation.<channel|>The
// result is …" — so everything before it is thinking. An opening tag that
// never closes is an answer cut off mid-thought.
func splitLeakedReasoning(content string) (answer, reasoning string, found bool) {
	var thoughts []string
	for _, tag := range reasoningTags {
		for {
			start := strings.Index(content, tag.open)
			end := strings.Index(content, tag.close)
			var thought string
			if end >= 0 && (start < 0 || start > end) {
				thought, content = content[:end], content[end+len(tag.close):]
			} else if start >= 0 && end > start {
				thought = content[start+len(tag.open) : end]
				content = content[:start] + content[end+len(tag.close):]
			} else if start >= 0 {
				thought, content = content[start+len(tag.open):], content[:start]
			} else {
				break
			}
			found = true
			// gemma4 labels its channel: `<|channel>thought\n…`.
			if rest, labelled := strings.CutPrefix(thought, "thought"); labelled && (rest == "" || rest[0] == '\n') {
				thought = rest
			}
			if thought = strings.TrimSpace(thought); thought != "" {
				thoughts = append(thoughts, thought)
			}
		}
	}
	if !found {
		return content, "", false
	}
	return strings.TrimSpace(content), strings.Join(thoughts, "\n\n"), true
}

type wireToolCall struct {
	ID       string               `json:"id"`
	Type     string               `json:"type"`
	Function wireToolCallFunction `json:"function"`
	// ExtraContent is what a provider adds to a call and wants back with it.
	// Gemini puts its thought signature here and refuses the tool's result
	// when the call comes back without it.
	ExtraContent json.RawMessage `json:"extra_content,omitempty"`
}

// toolCallDelta is one fragment of a streamed tool call.
type toolCallDelta struct {
	// Index is nil when the provider sent none.
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	ExtraContent json.RawMessage `json:"extra_content"`
}

// streamedToolCalls puts the fragments of a turn's tool calls together, in the
// order the calls began.
//
// OpenAI numbers the calls and repeats the number on every fragment. Compatible
// servers do not all keep to that: some number every call 0, some send no
// number, and some start at 1 or leave a number out. So the number only says
// which call a fragment continues, never how many calls there are, and a
// fragment that plainly opens a call is not joined to the one before it.
type streamedToolCalls []*streamedToolCall

type streamedToolCall struct {
	index     int
	id, name  string
	arguments []byte
	extra     json.RawMessage
}

func (calls *streamedToolCalls) add(delta toolCallDelta) {
	var call *streamedToolCall
	// The last call of a number: a number used twice belongs to the later one.
	for position := len(*calls) - 1; position >= 0; position-- {
		if delta.Index == nil || (*calls)[position].index == *delta.Index {
			call = (*calls)[position]
			break
		}
	}
	if call == nil || call.endsBefore(delta) {
		call = &streamedToolCall{index: len(*calls)}
		if delta.Index != nil {
			call.index = *delta.Index
		}
		*calls = append(*calls, call)
	}
	if delta.ID != "" {
		call.id = delta.ID
	}
	if delta.Function.Name != "" {
		call.name = delta.Function.Name
	}
	call.arguments = append(call.arguments, delta.Function.Arguments...)
	if extra := providerData(delta.ExtraContent); extra != nil {
		call.extra = extra
	}
}

// endsBefore reports whether delta opens another call although it carries this
// one's number, or none. Only a fragment that names a tool can: a server that
// repeats the name on every fragment of one call repeats the id with it, and
// its arguments are not whole until the last.
func (call *streamedToolCall) endsBefore(delta toolCallDelta) bool {
	if delta.Function.Name == "" {
		return false
	}
	otherID := delta.ID != "" && call.id != "" && delta.ID != call.id
	if otherID && call.name != "" && delta.Function.Name != call.name {
		return true
	}
	whole := bytes.HasPrefix(bytes.TrimSpace(call.arguments), []byte("{")) && json.Valid(call.arguments)
	return whole && (otherID || strings.TrimSpace(delta.Function.Arguments) != "")
}

// complete is the assembled calls. A call that never got a name cannot be run
// and is left out.
func (calls streamedToolCalls) complete() []ToolCall {
	var assembled []ToolCall
	for _, call := range calls {
		if call.name == "" {
			continue
		}
		assembled = append(assembled, ToolCall{
			ID: toolCallID(call.id), Name: call.name, Arguments: toolCallArguments(string(call.arguments)),
			ProviderData: call.extra,
		})
	}
	return assembled
}

// toolCallID is the call's id, or a new one when the provider sent none: a
// result is matched to its call by id, and a provider that forgets to send one
// may still refuse to be answered without it.
func toolCallID(id string) string {
	if id != "" {
		return id
	}
	return fmt.Sprintf("call_%016x", rand.Uint64())
}

// providerData is what a provider sent beside a tool call, nil when it sent
// nothing.
func providerData(raw json.RawMessage) json.RawMessage {
	if raw = bytes.TrimSpace(raw); len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return raw
}

type wireToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireTool struct {
	Type     string           `json:"type"`
	Function wireToolFunction `json:"function"`
}

type wireToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters"`
}

type chatCompletion struct {
	Choices []struct {
		Message      wireMessage `json:"message"`
		FinishReason string      `json:"finish_reason"`
	} `json:"choices"`
	Usage wireUsage `json:"usage"`
	providerError
}

type chatCompletionChunk struct {
	Choices []struct {
		Delta struct {
			Content          wireText        `json:"content"`
			Reasoning        string          `json:"reasoning"`
			ReasoningContent string          `json:"reasoning_content"`
			Refusal          string          `json:"refusal"`
			ToolCalls        []toolCallDelta `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *wireUsage `json:"usage"`
	providerError
}

// providerError is a failure reported in an answer whose status said nothing
// of it: a frame of a stream, or the body of a 200.
type providerError struct {
	// Error stays raw because providers disagree on its shape: OpenAI and
	// OpenRouter send an object, some gateways a bare string.
	Error json.RawMessage `json:"error"`
}

// failure is the error payload reports, or nil for an ordinary answer. what
// names the thing that failed. Besides an `error` field it knows vLLM's older
// form, the error response itself: {"object":"error","message":…}.
func (reported providerError) failure(what string, payload []byte) error {
	var kind, message string
	raw := bytes.TrimSpace(reported.Error)
	switch {
	case len(raw) > 0 && raw[0] == '"':
		_ = json.Unmarshal(raw, &message)
	case len(raw) > 0 && raw[0] == '{':
		var failure struct {
			Message string          `json:"message"`
			Type    string          `json:"type"`
			Code    json.RawMessage `json:"code"`
		}
		_ = json.Unmarshal(raw, &failure)
		message, kind = failure.Message, failure.Type
		if kind == "" {
			// OpenRouter names the failure by a numeric code and no type.
			if code := strings.Trim(string(bytes.TrimSpace(failure.Code)), `"`); code != "null" {
				kind = code
			}
		}
	case bytes.Contains(payload, []byte(`"error"`)):
		var legacy struct {
			Object  string `json:"object"`
			Message string `json:"message"`
			Type    string `json:"type"`
		}
		if json.Unmarshal(payload, &legacy) != nil || legacy.Object != "error" {
			return nil
		}
		message, kind = legacy.Message, legacy.Type
	default:
		return nil
	}
	message, kind = strings.TrimSpace(message), strings.TrimSpace(kind)
	// The provider's own words, bounded as a status error's body is.
	if len(message) > 500 {
		message = message[:500]
	}
	switch {
	case kind != "" && message != "":
		return fmt.Errorf("%s failed: %s: %s", what, kind, message)
	case message != "":
		return fmt.Errorf("%s failed: %s", what, message)
	case kind != "":
		return fmt.Errorf("%s failed: %s", what, kind)
	case reported.Error != nil:
		// An `error` key that names nothing — null, "", {} — is not a
		// failure: an ordinary frame that carries it must not end the run.
		return nil
	}
	return fmt.Errorf("%s failed", what)
}

// errStreamCutOff is a streamed answer that stopped arriving before the
// provider said it was done.
var errStreamCutOff = errors.New("model stream ended before the answer was complete")

// streamEndError is the error a streamed answer ended with, nil when it
// ended complete. Every adapter's stream ends through it, so they agree on
// what a stream that stopped early means.
//
// The caller's own context ending comes first: a cancelled run, or one past
// its node's deadline, stops the read itself, and reporting that as a
// provider that cut the answer off would hide the cancellation the engine
// looks for. A read error that is not the caller's is the transport failing,
// and a stream that simply ran out before its end marker was cut off.
func streamEndError(ctx context.Context, readErr error, complete bool) error {
	if readErr == nil && complete {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("read model stream: %w", err)
	}
	if readErr != nil {
		return fmt.Errorf("read model stream: %w", readErr)
	}
	return errStreamCutOff
}

type wireUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// toUsage converts the wire counts to the package's own. The two structs
// differ only in their JSON tags, which a conversion ignores; a field added to
// one and not the other stops this compiling rather than dropping a count.
func (usage wireUsage) toUsage() Usage {
	return Usage(usage)
}

// idleDeadline cancels a streamed request once it has been silent for its
// window: before the response starts, and between any two reads after it.
type idleDeadline struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	window time.Duration
	timer  *time.Timer
}

// errStreamSilent is the cause an idle deadline cancels with, so an expiry can
// be told apart from the caller's own context ending.
var errStreamSilent = errors.New("model stream was silent past its request timeout")

func newIdleDeadline(parent context.Context, window time.Duration) *idleDeadline {
	ctx, cancel := context.WithCancelCause(parent)
	deadline := &idleDeadline{ctx: ctx, cancel: cancel, window: window}
	deadline.timer = time.AfterFunc(window, func() { cancel(errStreamSilent) })
	return deadline
}

// expired reports whether silence, rather than anything else, ended the
// request. A nil deadline never expires, so callers need not guard it.
func (deadline *idleDeadline) expired() bool {
	return deadline != nil && errors.Is(context.Cause(deadline.ctx), errStreamSilent)
}

func (deadline *idleDeadline) stop() {
	deadline.timer.Stop()
	deadline.cancel(nil)
}

// watch wraps a response body so every read that returns data restarts the
// silence window. Releasing the deadline is cancelOnClose's job, as it is for a
// plain request.
func (deadline *idleDeadline) watch(body io.ReadCloser) io.ReadCloser {
	return &idleBody{ReadCloser: body, deadline: deadline}
}

type idleBody struct {
	io.ReadCloser
	deadline *idleDeadline
}

func (body *idleBody) Read(buffer []byte) (int, error) {
	n, err := body.ReadCloser.Read(buffer)
	if n > 0 {
		body.deadline.timer.Reset(body.deadline.window)
	}
	// The end is no silence, however long the run then waited for its place.
	if err != nil && err != io.EOF && body.deadline.expired() {
		err = fmt.Errorf("model stream was silent for %s (raise the model node's Timeout option to allow a longer pause): %w", body.deadline.window, err)
	}
	return n, err
}
