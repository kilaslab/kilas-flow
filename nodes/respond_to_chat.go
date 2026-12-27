package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Respond to Chat sends a message into the chat that started the run, and can
// wait for the person's reply: n8n's Respond to Chat node, for a Chat Trigger
// whose response mode is responseNodes.
//
// The parameters are n8n's keys: message, operation (send or sendAndWait) and
// options (memoryConnection, and limitWaitTime for a node that waits). n8n's
// first version spelled waiting as a waitUserReply flag; a workflow that
// carries it set to true waits too.
//
// The message reaches the chat through the run's record (see
// internal/webhook/chat_response_nodes.go): a message sent and passed on is
// kept with the node's trace row, and the message a waiting node sent is kept
// in the wait's checkpoint. The public chat resumes a waiting run with the
// session's next message, which becomes this node's output.
//
// options.limitWaitTime is the limit the Gmail and Telegram send and waits
// take, read by the same code (sendAndWaitDeadline): when it passes with no
// reply the run goes on with this node's items, which is what n8n hands on.
// Without one a wait lasts the engine's day and then fails the run by name.
const (
	RespondToChatNodeType   = engine.RespondToChatNodeType
	RespondToChatExecutorID = "core.respondToChat"
)

// The operations, in n8n's spelling.
const (
	respondToChatSend        = "send"
	respondToChatSendAndWait = "sendAndWait"
)

// respondToChatMemoryPort is the memory a sent message is added to, as the
// AI's turn, so the agent answering the chat remembers what was said.
var respondToChatMemoryPort = workflow.Port{
	Name: "memory", DisplayName: "Memory", Kind: workflow.ConnectionMemory, MaxConnections: 1,
}

func respondToChatNode() node.Definition {
	return node.Definition{
		Type:        RespondToChatNodeType,
		Group:       []node.NodeGroup{node.GroupTransform, node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:messages-square"},
		IconColor:   "#14b8a6",
		Version:     workflow.V(1),
		DisplayName: "Respond to Chat",
		Description: "Sends a message into the chat that started the workflow, and can wait for the reply.",
		Category:    "Core",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		PortsFor:    respondToChatPorts,
		Pauses:      true,
		Parameters: []node.PropertyDefinition{
			{
				Key: "generalNotice", Label: "Needs a chat trigger", Kind: node.PropertyNotice,
				Description: "Works in a workflow started by When chat message received, with its response mode set to Using Respond to Chat nodes.",
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: respondToChatSend,
				Options: []node.PropertyOption{
					{Label: "Send a message", Value: respondToChatSend},
					{Label: "Send a message and wait for the reply", Value: respondToChatSendAndWait},
				},
				Description: "Sending passes this node's items on at once. Waiting pauses the workflow until the person answers in the same chat; their reply becomes this node's output, with the text in chatInput.",
			},
			{
				Key: "message", Label: "Message", Kind: node.PropertyString, Required: true,
				TypeOptions: &node.TypeOptions{Rows: 4},
				Description: "What the chat shows. Read from the first item.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "memoryConnection", Label: "Add the message to memory", Kind: node.PropertyBoolean, Default: false,
						Description: "Adds a memory input. The message is stored there as the AI's turn, so an agent using the same memory knows it was said.",
					},
					{
						Key: "limitWaitTime", Label: "Limit wait time", Kind: node.PropertyFixedCollection,
						Description: "How long to wait for the reply, 7 days at most. When the limit passes the workflow goes on with this node's items, " +
							"and the person's next message starts a new run. Without a limit, a wait nobody answers fails the run after 24 hours.",
						VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: respondToChatSendAndWait}},
						Groups:      []node.PropertyGroup{{Key: "values", Label: "Limit", Fields: sendAndWaitLimitFields()}},
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     RespondToChatExecutorID,
		Validate:       validateRespondToChat,
		// One message per batch, from the first item, as n8n's node sends:
		// split into one-item calls it would send the message once per item.
		WholeBatch: true,
	}
}

// respondToChatUnknownMemoryPort is the memory input of a node whose options,
// or whose options.memoryConnection, are one expression: whether the message
// goes to memory is unknown, so a memory connected to it is kept, and none is
// required. The node is refused on save until the option is set, and then has
// the input or not.
var respondToChatUnknownMemoryPort = workflow.Port{
	Name: "memory", DisplayName: "Memory", Kind: workflow.ConnectionMemory, MaxConnections: 1,
}

// respondToChatPorts adds the memory input when the message goes to memory,
// as n8n's node does, and an optional one when options or
// options.memoryConnection are an expression. Mirrored in
// web/src/lib/workflow-editor/ports.ts.
func respondToChatPorts(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	if expression.IsExpression(parameters["options"]) {
		return append(mainInput(), respondToChatUnknownMemoryPort), mainOutput()
	}
	options, _ := parameters["options"].(map[string]any)
	if expression.IsExpression(options["memoryConnection"]) {
		return append(mainInput(), respondToChatUnknownMemoryPort), mainOutput()
	}
	if remember, _ := options["memoryConnection"].(bool); remember {
		return append(mainInput(), respondToChatMemoryPort), mainOutput()
	}
	return mainInput(), mainOutput()
}

func validateRespondToChat(n workflow.Node) error {
	switch operation := textParameter(n.Parameters, "operation"); operation {
	case "", respondToChatSend, respondToChatSendAndWait:
	default:
		return fmt.Errorf("operation %q is not supported; use %s or %s", operation, respondToChatSend, respondToChatSendAndWait)
	}
	if value, present := n.Parameters["waitUserReply"]; present && value != nil {
		if _, isBool := value.(bool); !isBool {
			return fmt.Errorf("waitUserReply must be true or false")
		}
	}
	if value, present := n.Parameters["responseType"]; present && value != nil && value != "freeText" {
		return fmt.Errorf("responseType %v is not supported: a Respond to Chat node here waits for a free-text reply", value)
	}
	if expression.IsExpression(n.Parameters["options"]) {
		// An expression is a map too; read as one, it has no
		// memoryConnection, and whether the node has a Memory input is
		// settled before any run exists to evaluate one.
		return fmt.Errorf("options cannot be an expression: whether the message goes to memory, and so whether the node has a Memory input, is settled before any run")
	}
	if value, present := n.Parameters["options"]; present && value != nil {
		if _, isMap := value.(map[string]any); !isMap {
			return fmt.Errorf("options must be a collection of settings")
		}
	}
	options, _ := n.Parameters["options"].(map[string]any)
	if value, present := options["memoryConnection"]; present && value != nil {
		if _, isBool := value.(bool); !isBool {
			return fmt.Errorf("options.memoryConnection must be true or false")
		}
	}
	if !respondToChatWaits(n.Parameters) {
		// A limit left from when the node waited is not read, nor shown.
		return nil
	}
	return validateRespondToChatLimit(n.Parameters, options)
}

// validateRespondToChatLimit refuses a wait limit no run could hold: what
// every send and wait refuses, a limit in another shape, which would be read
// as none, and a written-out one that is longer than a wait can be. Values an
// expression supplies, and a date that may pass before the node runs, are
// checked when it runs.
func validateRespondToChatLimit(parameters, options map[string]any) error {
	raw := options["limitWaitTime"]
	if raw == nil || expression.IsExpression(raw) {
		return nil
	}
	limit, isMap := raw.(map[string]any)
	if !isMap {
		return fmt.Errorf("options.limitWaitTime must be a collection with its settings under values")
	}
	if values := limit["values"]; values != nil && !expression.IsExpression(values) {
		if _, isMap := values.(map[string]any); !isMap {
			return fmt.Errorf("options.limitWaitTime.values must be a collection of settings")
		}
	}
	if err := webhook.ValidateSendAndWaitLimit(parameters); err != nil {
		return err
	}
	values := mapValue(limit["values"])
	if values == nil || expression.IsExpression(values) {
		return nil
	}
	switch limitType := values["limitType"]; limitType {
	case nil, "", waitLimitAfterInterval, waitLimitAtTime:
	default:
		if !expression.IsExpression(limitType) {
			return fmt.Errorf("options.limitWaitTime.values.limitType %v is not supported; use %s or %s", limitType, waitLimitAfterInterval, waitLimitAtTime)
		}
	}
	for _, value := range values {
		if expression.IsExpression(value) {
			return nil
		}
	}
	now := time.Now()
	deadline, mode, err := sendAndWaitLimit(options, now)
	if err != nil {
		return err
	}
	if mode == engine.WaitModeInterval {
		if !deadline.After(now) {
			return fmt.Errorf("a wait limit must be more than 0")
		}
		if deadline.Sub(now) > MaxWaitDuration {
			return waitTooLong(deadline.Sub(now))
		}
	}
	return nil
}

// respondToChatWaits reports whether a node waits for the reply.
func respondToChatWaits(parameters map[string]any) bool {
	if waits, _ := parameters["waitUserReply"].(bool); waits {
		return true
	}
	return textParameter(parameters, "operation") == respondToChatSendAndWait
}

// RespondToChatExecutor runs Respond to Chat over the same memory stores the
// agent uses, so a message added to memory is one the agent loads.
type RespondToChatExecutor struct {
	sources memorySources
}

// NewRespondToChatExecutor builds the executor.
func NewRespondToChatExecutor(builtin ai.Memory, guard sqlnode.Guard, policy safehttp.Policy) *RespondToChatExecutor {
	return &RespondToChatExecutor{sources: memorySources{builtin: builtin, sqlGuard: guard, policy: policy}}
}

// Execute sends the message, adds it to memory when asked, and passes its
// items on, or suspends the run until the chat's reply.
func (executor *RespondToChatExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := respondToChatTrigger(request); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	items := input["main"]
	item := workflow.Item{JSON: map[string]any{}}
	if len(items) > 0 {
		item = items[0]
	}
	parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, 0))
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	message, isText := parameters["message"].(string)
	if at, isDate := expression.DateOf(parameters["message"]); isDate {
		message = expression.DateText(at)
	} else if !isText {
		encoded, _ := json.Marshal(parameters["message"])
		message = string(encoded)
	}
	options, _ := parameters["options"].(map[string]any)
	waits := respondToChatWaits(parameters)
	var limit time.Time
	if waits {
		// Refused before anything is said or stored: nobody could answer.
		// chatCanAnswer holds Human Review to the same.
		if request.Execution.CalledWorkflow() {
			return nil, engine.SuspendInCalledWorkflowError(request.Workflow.Name, ir.Name)
		}
		if anonymousEmbedChat(request) {
			return nil, fmt.Errorf("node %q waits for the chat's reply, but the embed session that started this run names no actor, "+
				"so the reply could not be told from another user's: the host has to create the embed session with an actor, "+
				"or set the node to send without waiting", ir.Name)
		}
		if request.Execution.Mode != string(execution.TriggerWebhook) && !editorChatRun(request) {
			return nil, fmt.Errorf("node %q waits for the chat's reply, which only a chat can send: "+
				"send the message from the editor's chat or the public chat, or set the node to send without waiting", ir.Name)
		}
		if err := respondToChatAnswerable(request); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		// Read from the run's clock, which the service holds the deadline
		// against too; nil is the wall clock.
		now := time.Now()
		if request.Now != nil {
			now = request.Now()
		}
		if limit, _, err = sendAndWaitDeadline(options, now, "question"); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	if remember, _ := options["memoryConnection"].(bool); remember && message != "" {
		if err := executor.remember(ctx, ir, input, item, request, message); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	if waits {
		// With no limit the zero deadline takes the engine's day, after which
		// the run fails by name; a limit passes the items on instead.
		return nil, &engine.SuspendError{
			Mode: engine.WaitModeChat, ChatMessage: message, ExpiresAt: limit, ContinueAtLimit: !limit.IsZero(),
		}
	}
	detail, err := json.Marshal(webhook.ChatMessageDetail{ChatMessage: message})
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	request.Events.Emit(engine.NodeEvent{NodeID: ir.ID, Name: engine.ChatMessageEventName, Detail: detail})
	if items == nil {
		items = []workflow.Item{}
	}
	return workflow.NodeOutput{items}, nil
}

// chatCanAnswer refuses a run whose questions the chat's next message could
// not answer.
func chatCanAnswer(request engine.Request) error {
	if err := respondToChatTrigger(request); err != nil {
		return err
	}
	if anonymousEmbedChat(request) {
		return fmt.Errorf("the embed session that started this run names no actor, so a reply could not be told from another user's: " +
			"the host has to create the embed session with an actor")
	}
	if request.Execution.Mode != string(execution.TriggerWebhook) && !editorChatRun(request) {
		return fmt.Errorf("only a chat can answer: send the message from the editor's chat or the public chat")
	}
	return respondToChatAnswerable(request)
}

// respondToChatTrigger refuses a run this node cannot answer: one not started
// by a Chat Trigger, or by one that does not answer through these nodes.
func respondToChatTrigger(request engine.Request) error {
	if request.Trigger.Type != ChatTriggerNodeType {
		return fmt.Errorf("Respond to Chat answers a chat: start this workflow with When chat message received")
	}
	options, _ := request.Trigger.Parameters["options"].(map[string]any)
	if mode := textParameter(options, "responseMode"); mode != webhook.ChatRespondNodes {
		return fmt.Errorf("set the chat trigger's response mode to Using Respond to Chat nodes (%s) for this node to answer", webhook.ChatRespondNodes)
	}
	return nil
}

// editorChatRun reports whether a manual run is one the editor's test chat
// started: queued by a signed-in member, by an embed session for a user its
// host named, or with no actor on an install with sign-in turned off (never by
// an API key), with a chat message and its session as its trigger item. The
// editor's chat answers such a run's wait through the execution's chat-reply
// endpoint, which takes a reply only from the same kind of caller, for an
// embed the same host user, and in the same session. A retry is refused by
// respondToChatAnswerable, as for the public chat.
func editorChatRun(request engine.Request) bool {
	if request.Execution.Mode != string(execution.TriggerManual) {
		return false
	}
	switch request.Execution.ActorKind {
	case repository.ActorKindUser, "":
	case repository.ActorKindEmbed:
		if request.Execution.ActorID == "" {
			return false
		}
	default:
		return false
	}
	sessionID, _ := request.Input.JSON["sessionId"].(string)
	return sessionID != ""
}

// anonymousEmbedChat reports a run the embedded editor queued for nobody in
// particular. Every user of an embedded workflow reads its executions, so with
// no actor on the run nothing would say whose reply it waits for.
func anonymousEmbedChat(request engine.Request) bool {
	return request.Execution.Mode == string(execution.TriggerManual) &&
		request.Execution.ActorKind == repository.ActorKindEmbed && request.Execution.ActorID == ""
}

// respondToChatAnswerable refuses to wait in a run nobody's next message can
// reach: the chat resumes only a run that one of its messages started and
// whose session it remembers. A retry starts from the original's message,
// but the session has moved on to the retry's original run or past it, and a
// session loaded by hand (loadPreviousSession) is no message to answer.
func respondToChatAnswerable(request engine.Request) error {
	if request.Execution.RetryOf != "" {
		return fmt.Errorf("a retried run cannot wait for the chat's reply: nobody's next message reaches it; send the message in the chat again instead")
	}
	if action, _ := request.Input.JSON["action"].(string); action != webhook.ChatActionSend {
		return fmt.Errorf("only a run started by a chat message (action %s) can wait for the reply", webhook.ChatActionSend)
	}
	return nil
}

// remember adds the message to the connected memory as the AI's turn.
func (executor *RespondToChatExecutor) remember(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, item workflow.Item, request engine.Request, message string) error {
	descriptor, found, err := soleDescriptor(input["memory"], "memory")
	if err != nil {
		return err
	}
	if !found {
		// n8n adds nothing when the input is offered but left unwired.
		return nil
	}
	binding, ok, err := executor.sources.bind(ir.Name, descriptor, memoryItem(descriptor, item, request), input, request, 0)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("this server keeps no Simple Memory conversations")
	}
	if !binding.session.Valid() {
		return fmt.Errorf("the memory needs a tenant, a workflow and a session")
	}
	return binding.memory.Append(ctx, binding.session, []ai.Message{{Role: ai.RoleAssistant, Content: message}})
}

// memoryItem is the item a memory's session key is read from. A memory keyed
// from the input (the default, {{ $json.sessionId }}) reads the item's
// sessionId; after an AI Agent the item is the agent's answer, which carries
// none, so the chat's session comes from the run's trigger item instead: the
// conversation the agent itself remembered the message in.
func memoryItem(descriptor map[string]any, item workflow.Item, request engine.Request) workflow.Item {
	parameters, _ := descriptor["parameters"].(map[string]any)
	switch textValue(parameters["sessionIdType"], sessionIDTypeFromInput) {
	case sessionIDTypeFromInput, "":
	default:
		return item
	}
	if session, _ := item.JSON["sessionId"].(string); session != "" {
		return item
	}
	session, _ := request.Input.JSON["sessionId"].(string)
	if session == "" {
		return item
	}
	fields := make(map[string]any, len(item.JSON)+1)
	for key, value := range item.JSON {
		fields[key] = value
	}
	fields["sessionId"] = session
	withSession := item
	withSession.JSON = fields
	return withSession
}
