package nodes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Chat Trigger starts a workflow from a chat message. Every chat can be tested
// from the editor's canvas Chat panel, which runs the workflow through the run
// API with the message as the trigger item. Made public, the trigger also
// binds a route of its own, served by internal/webhook/chat.go: a hosted chat
// page, or an endpoint a chat widget on another site posts to.
//
// The parameters are n8n's, key for key and value for value, so a chat moved
// from n8n keeps its configuration and a widget written for n8n's chat keeps
// working. The labels, descriptions and defaults are this server's own.
const (
	ChatTriggerNodeType   = "kilasflow.chatTrigger"
	ChatTriggerExecutorID = "core.chatTrigger"
)

// chatMemoryPort is the input a chat that shows its earlier messages from
// memory reads them through: the same memory the agent answering it keeps the
// conversation in.
var chatMemoryPort = workflow.Port{
	Name: "memory", DisplayName: "Memory", Kind: workflow.ConnectionMemory,
	Required: true, MaxConnections: 1,
}

func chatTrigger() node.Definition {
	public := []node.VisibilityCondition{{Key: "public", Equals: true}}
	hosted := []node.VisibilityCondition{{Key: "public", Equals: true}, {Key: "mode", Equals: webhook.ChatModeHosted}}
	return node.Definition{
		Type:        ChatTriggerNodeType,
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:messages-square"},
		IconColor:   "#14b8a6",
		Version:     workflow.V(1),
		DisplayName: "When chat message received",
		Description: "Starts a workflow from a chat message: in the editor, on a hosted chat page, or from a chat widget on your own site.",
		Category:    "Triggers",
		// POST carries every message. GET is the hosted page, bound beside it
		// on the same route; an embedded chat answers it with 404. Nothing
		// binds while the chat is private, so a private chat has no address.
		Webhook: &node.WebhookDeclaration{
			Name:            "chat",
			StaticPath:      "chat",
			Method:          http.MethodPost,
			HandshakeMethod: http.MethodGet,
			BindWhen:        chatIsPublic,
			StreamNodes:     chatStreamNodes,
		},
		Credentials: authCredentials(WebhookAuthBasic),
		Outputs:     mainOutput(),
		PortsFor:    chatTriggerPorts,
		Parameters: []node.PropertyDefinition{
			{
				Key: "editorChatNotice", Label: "Try it from the canvas", Kind: node.PropertyNotice,
				Description: "Open Chat on the canvas and send a message to run this workflow while you build it. That works whether or not the chat is public.",
			},
			{
				Key: "public", Label: "Make chat public", Kind: node.PropertyBoolean, Default: false,
				Description: "Give this chat an address of its own while the workflow is active, for people outside the editor to chat with.",
			},
			{
				Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Default: webhook.ChatModeHosted,
				Options: []node.PropertyOption{
					{Label: "Hosted chat page", Value: webhook.ChatModeHosted},
					{Label: "Embedded chat widget", Value: webhook.ChatModeWebhook},
				},
				Description: "A hosted chat is a page this server serves at the chat's address. An embedded chat is a widget on your own site, or any client, posting messages to that address.",
				VisibleWhen: public,
			},
			{
				Key: "publicChatNotice", Label: "Where to find the chat", Kind: node.PropertyNotice,
				Description: "The chat's address appears once the workflow is active. Until then, and whenever the chat is private, it answers nothing.",
				VisibleWhen: public,
			},
			{
				Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Default: WebhookAuthNone,
				Options: []node.PropertyOption{
					{Label: "None", Value: WebhookAuthNone},
					{Label: "Basic auth", Value: WebhookAuthBasic},
					{Label: "KilasFlow user auth", Value: webhook.ChatAuthUser},
				},
				Description: "Who may chat. Basic auth asks for the user name and password of an attached credential. KilasFlow user auth admits people signed in to this workspace, and embed sessions that may run this workflow.",
				VisibleWhen: public,
			},
			{
				Key: "initialMessages", Label: "Opening messages", Kind: node.PropertyString,
				Default:     webhook.ChatDefaultInitialMessages,
				TypeOptions: &node.TypeOptions{Rows: 3},
				Description: "Messages the chat shows before anyone writes, one per line.",
				VisibleWhen: hosted,
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{
						Key: "responseMode", Label: "Response mode", Kind: node.PropertyOptions, Default: webhook.ChatRespondLastNode,
						Options: []node.PropertyOption{
							{Label: "When the workflow finishes", Value: webhook.ChatRespondLastNode},
							{Label: "Streaming", Value: webhook.ChatRespondStreaming},
							{Label: "Using a Respond to Webhook node", Value: webhook.ChatRespondNode},
							{Label: "Using Respond to Chat nodes", Value: webhook.ChatRespondNodes},
						},
						Description: "When the workflow finishes, the chat answers with the first item of the last node that ran, so a step after the agent has the final word. Streaming shows an AI Agent's text as it is written. A Respond to Webhook node answers with what it is set to send. Respond to Chat nodes each send a message, and one that waits holds the workflow until the person's reply.",
					},
					{
						Key: "loadPreviousSession", Label: "Show earlier messages", Kind: node.PropertyOptions, Default: webhook.ChatLoadOff,
						Options: []node.PropertyOption{
							{Label: "Off", Value: webhook.ChatLoadOff},
							{Label: "From memory", Value: webhook.ChatLoadMemory},
							{Label: "From a workflow run", Value: webhook.ChatLoadManually},
						},
						Description: "Whether a returning visitor sees their conversation so far. From memory reads it from the memory connected to this trigger, which should be the one the agent keeps the conversation in. From a workflow run runs this workflow with the action loadPreviousSession and shows what it answers.",
					},
					{
						Key: "allowedOrigins", Label: "Allowed origins (CORS)", Kind: node.PropertyString, Default: "*",
						Description: "Comma-separated origins whose pages may call this chat from a browser, and frame its hosted page. `*` allows any.",
					},
					{
						Key: "allowFileUploads", Label: "Allow file uploads", Kind: node.PropertyBoolean, Default: false,
						Description: "Let a message carry files. They reach the workflow as binary data, data0 for the first.",
					},
					{
						Key: "allowedFilesMimeTypes", Label: "Allowed file types", Kind: node.PropertyString, Default: "*",
						Description: "Comma-separated MIME types a file may have, such as image/*, application/pdf. `*` allows any.",
					},
					{
						Key: "title", Label: "Title", Kind: node.PropertyString, Default: webhook.ChatDefaultTitle,
						Description: "The heading of the hosted chat page.",
						VisibleWhen: hosted,
					},
					{
						Key: "subtitle", Label: "Subtitle", Kind: node.PropertyString, Default: webhook.ChatDefaultSubtitle,
						Description: "The line under the heading.",
						VisibleWhen: hosted,
					},
					{
						Key: "inputPlaceholder", Label: "Input placeholder", Kind: node.PropertyString, Default: webhook.ChatDefaultInputPlaceholder,
						Description: "The hint in the empty message box.",
						VisibleWhen: hosted,
					},
					{
						Key: "showWelcomeScreen", Label: "Start with a welcome screen", Kind: node.PropertyBoolean, Default: false,
						Description: "Show a screen with a button that opens the conversation, rather than opening it straight away.",
						VisibleWhen: hosted,
					},
					{
						Key: "getStarted", Label: "Welcome button text", Kind: node.PropertyString, Default: webhook.ChatDefaultGetStarted,
						Description: "The button on the welcome screen.",
						VisibleWhen: hosted,
					},
					{
						Key: "customCss", Label: "Custom CSS", Kind: node.PropertyString, Default: "",
						TypeOptions: &node.TypeOptions{Rows: 8},
						Description: "Styles added to the hosted chat page. They change how it looks and nothing else: the page runs no script but the chat's own.",
						VisibleWhen: hosted,
					},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     ChatTriggerExecutorID,
		Validate:       validateChatTrigger,
	}
}

// chatIsPublic is the trigger's BindWhen: only a public chat has an address.
func chatIsPublic(parameters map[string]any) bool {
	public, _ := parameters["public"].(bool)
	return public
}

// chatStreamNodes is the trigger's StreamNodes: the AI Agents of the
// document, whose text is the conversation. A text classifier, an
// information extractor, a chain or an output parser's repair attempt also
// streams what its model writes, and none of that is a reply the visitor
// should see half-written, so a streaming chat shows its agents alone, and a
// workflow with no agent streams nothing until its reply arrives whole.
// A disabled agent never runs, so it is left out.
func chatStreamNodes(document workflow.Document) []string {
	ids := make([]string, 0, 1)
	for _, candidate := range document.Nodes {
		if candidate.Type == AgentNodeType && !candidate.Disabled {
			ids = append(ids, candidate.ID)
		}
	}
	return ids
}

// chatUnknownMemoryPort is the memory input of a chat whose options are one
// expression: whether it shows earlier messages from memory is unknown, so a
// memory connected to it is kept, and none is required. The chat is refused
// at activation until its options are set, and then has the input or not.
var chatUnknownMemoryPort = workflow.Port{
	Name: "memory", DisplayName: "Memory", Kind: workflow.ConnectionMemory, MaxConnections: 1,
}

// chatTriggerPorts gives the trigger a memory input when it shows earlier
// messages from memory, as n8n's does, an optional one when its options are
// an expression, and none otherwise. A trigger stays a root with it: the input
// takes an attachment, never items. Mirrored in
// web/src/lib/workflow-editor/ports.ts.
func chatTriggerPorts(parameters map[string]any, _ workflow.TypeVersion) ([]workflow.Port, []workflow.Port) {
	if expression.IsExpression(parameters["options"]) {
		return []workflow.Port{chatUnknownMemoryPort}, mainOutput()
	}
	options, _ := parameters["options"].(map[string]any)
	if load, _ := options["loadPreviousSession"].(string); load == webhook.ChatLoadMemory {
		return []workflow.Port{chatMemoryPort}, mainOutput()
	}
	return nil, mainOutput()
}

// chatSettingKeys are the parameters the chat reads with no run to evaluate
// an expression in: the route binds before any run exists, and the page and
// the protocol are answered without one. An expression in any of them could
// never resolve, so it is refused rather than silently read as its default.
var chatSettingKeys = []string{"public", "mode", "authentication", "initialMessages"}

var chatOptionKeys = []string{
	"responseMode", "loadPreviousSession", "allowedOrigins", "allowFileUploads", "allowedFilesMimeTypes",
	"title", "subtitle", "inputPlaceholder", "showWelcomeScreen", "getStarted", "customCss",
}

// validateChatTrigger refuses a configuration the chat could not serve,
// naming the setting and what it may be.
func validateChatTrigger(n workflow.Node) error {
	for _, key := range chatSettingKeys {
		if expression.IsExpression(n.Parameters[key]) {
			return fmt.Errorf("%s cannot be an expression: the chat reads it before any run exists to evaluate one", key)
		}
	}
	if value, present := n.Parameters["public"]; present && value != nil {
		if _, isBool := value.(bool); !isBool {
			return fmt.Errorf("public must be true or false")
		}
	}
	switch mode := textParameter(n.Parameters, "mode"); mode {
	case "", webhook.ChatModeHosted, webhook.ChatModeWebhook:
	default:
		return fmt.Errorf("mode %q is not supported; use %q for a hosted chat page or %q for an embedded chat widget",
			mode, webhook.ChatModeHosted, webhook.ChatModeWebhook)
	}
	switch authentication := textParameter(n.Parameters, "authentication"); authentication {
	case "", WebhookAuthNone, webhook.ChatAuthUser:
	case WebhookAuthBasic:
		// Only a public chat asks its visitors to sign in: a private one is
		// the canvas chat's alone, and the editor hides its authentication,
		// so a basicAuth left over from when it was public must not refuse
		// it for want of a credential it never uses.
		if public, _ := n.Parameters["public"].(bool); public && !hasCredential(n, credentialTypesForAuth[WebhookAuthBasic]) {
			return fmt.Errorf("this chat authenticates with basicAuth, so it needs an httpBasicAuth credential attached before it can be activated")
		}
	default:
		return fmt.Errorf("authentication %q is not supported; use none, basicAuth or %s", authentication, webhook.ChatAuthUser)
	}
	if value, present := n.Parameters["initialMessages"]; present && value != nil {
		if _, isText := value.(string); !isText {
			return fmt.Errorf("initialMessages must be text, one message per line")
		}
	}
	return validateChatOptions(n.Parameters["options"])
}

func validateChatOptions(value any) error {
	if value == nil {
		return nil
	}
	if expression.IsExpression(value) {
		// An expression is a map too; read as one, its keys are no options
		// and the chat would serve its defaults, every origin allowed.
		return fmt.Errorf("options cannot be an expression: the chat reads them before any run exists to evaluate one")
	}
	options, isMap := value.(map[string]any)
	if !isMap {
		return fmt.Errorf("options must be a collection of settings")
	}
	for _, key := range chatOptionKeys {
		if expression.IsExpression(options[key]) {
			return fmt.Errorf("options.%s cannot be an expression: the chat reads it before any run exists to evaluate one", key)
		}
	}
	for _, key := range []string{"allowFileUploads", "showWelcomeScreen"} {
		if flag, present := options[key]; present && flag != nil {
			if _, isBool := flag.(bool); !isBool {
				return fmt.Errorf("options.%s must be true or false", key)
			}
		}
	}
	for _, key := range []string{"allowedOrigins", "allowedFilesMimeTypes", "title", "subtitle", "inputPlaceholder", "getStarted", "customCss"} {
		if text, present := options[key]; present && text != nil {
			if _, isText := text.(string); !isText {
				return fmt.Errorf("options.%s must be text", key)
			}
		}
	}
	if err := validateChatResponseMode(textParameter(options, "responseMode")); err != nil {
		return err
	}
	switch load := textParameter(options, "loadPreviousSession"); load {
	case "", webhook.ChatLoadOff, webhook.ChatLoadMemory, webhook.ChatLoadManually:
	default:
		return fmt.Errorf("options.loadPreviousSession %q is not supported; use %s, %s or %s",
			load, webhook.ChatLoadOff, webhook.ChatLoadMemory, webhook.ChatLoadManually)
	}
	return nil
}

// validateChatResponseMode is the one place that says which response modes a
// chat serves.
func validateChatResponseMode(mode string) error {
	switch mode {
	case "", webhook.ChatRespondLastNode, webhook.ChatRespondStreaming, webhook.ChatRespondNode, webhook.ChatRespondNodes:
		return nil
	default:
		return fmt.Errorf("options.responseMode %q is not supported; use %s, %s, %s or %s",
			mode, webhook.ChatRespondLastNode, webhook.ChatRespondStreaming, webhook.ChatRespondNode, webhook.ChatRespondNodes)
	}
}

// ChatTriggerKind is how the webhook boundary serves a public chat.
func ChatTriggerKind() webhook.TriggerKind {
	return webhook.TriggerKind{Chat: true}
}

// executeChatTrigger emits the item the run was started with: the message the
// canvas Chat sent through the run API, or the one a public chat's boundary
// queued.
//
// The panel sends `{action, sessionId, chatInput}`. A run that names this
// trigger without an input still emits that empty item rather than inventing
// a message — Execute is supposed to leave this node alone, and a mistaken
// call should not look like a successful empty chat.
func executeChatTrigger(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	item, err := chatTriggerItem(request)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return workflow.NodeOutput{{item}}, nil
}

// chatTriggerItem puts the files a message brought on its item, when it brought
// any.
//
// The boundary stored them under this execution before it queued it, and the
// input names them (see package chatfiles). The item the workflow sees has
// n8n's shape: each file as binary data0, data1, … and a `files` list
// describing them. Nothing is written here, so a run taken over by another
// worker reads the same files again rather than storing a second copy. The one
// exception is an input queued before the boundary stored files, which holds
// the contents themselves: those are stored here, as they were then.
//
// Only a run the chat boundary queued (a webhook run, or a retry of one)
// carries files this way. Any other run that names the key — a run-API
// caller passing it in its input, a sub-workflow call — has it dropped
// unread: the boundary is what read and checked those files, and a caller
// that skipped it must not have the trigger store whatever it sent.
func chatTriggerItem(request engine.Request) (workflow.Item, error) {
	raw, present := request.Input.JSON[webhook.ChatFilesKey]
	if !present {
		return request.Input, nil
	}
	fields := make(map[string]any, len(request.Input.JSON))
	for key, value := range request.Input.JSON {
		if key != webhook.ChatFilesKey {
			fields[key] = value
		}
	}
	if request.Execution.Mode != string(execution.TriggerWebhook) {
		return workflow.Item{JSON: fields, Binary: request.Input.Binary}, nil
	}
	entries, isList := raw.([]any)
	if !isList {
		return workflow.Item{}, fmt.Errorf("the message's files arrived in a shape this trigger cannot read")
	}
	if len(entries) > 0 && request.Binaries == nil {
		return workflow.Item{}, fmt.Errorf("this server has no binary storage (binary.root), so the files sent with this message cannot be kept")
	}
	binaries := make(map[string]workflow.BinaryRef, len(request.Input.Binary)+len(entries))
	for key, reference := range request.Input.Binary {
		binaries[key] = reference
	}
	files := make([]any, 0, len(entries))
	for index, entry := range entries {
		file, ok := chatfiles.Read(entry)
		if !ok {
			return workflow.Item{}, fmt.Errorf("file %d of the message could not be read", index+1)
		}
		reference, err := chatFileReference(request.Binaries, file)
		if err != nil {
			return workflow.Item{}, fmt.Errorf("file %d of the message: %w", index+1, err)
		}
		key := fmt.Sprintf("data%d", index)
		binaries[key] = reference
		files = append(files, map[string]any{
			"fileName":      file.Name,
			"fileSize":      float64(reference.Size),
			"mimeType":      file.MimeType,
			"fileExtension": strings.TrimPrefix(filepath.Ext(file.Name), "."),
			"binaryKey":     key,
		})
	}
	fields["files"] = files
	return workflow.Item{JSON: fields, Binary: binaries}, nil
}

// chatFileReference is the binary a message's or request's file is on the
// item, checked to be there: a workflow should not reach the node that opens a
// file to learn that it is gone.
func chatFileReference(store engine.BinaryStore, file chatfiles.Entry) (workflow.BinaryRef, error) {
	if file.ID == "" {
		return store.Put(file.Name, file.MimeType, bytes.NewReader(file.Data))
	}
	body, stored, err := store.Get(file.ID)
	if errors.Is(err, binary.ErrNotFound) {
		return workflow.BinaryRef{}, fmt.Errorf("%q is not in this worker's binary storage: it was deleted, or the process that took it does not share binary.root (KILASFLOW_BINARY_ROOT) with this one", file.Name)
	}
	if err != nil {
		return workflow.BinaryRef{}, err
	}
	_ = body.Close()
	return workflow.BinaryRef{ID: file.ID, FileName: file.Name, MediaType: file.MimeType, Size: stored.Size}, nil
}
