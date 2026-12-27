package webhook

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/paced"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A public Chat Trigger's endpoint: the chat a person opens in a browser, and
// the protocol a chat widget speaks to it.
//
// It is a webhook binding like any other, so it exists only while its workflow
// is active and its trigger is public, under the opaque route activation
// mints, behind the same rate limit, CORS answer, address allow-list,
// authentication and body limit as every webhook. What follows those gates is
// the chat's own:
//
//   - GET serves the hosted chat page, a document this file renders whole: one
//     container, the chat's settings as JSON data, and the chat widget's script.
//   - POST carries one action. sendMessage queues a run whose trigger item is
//     the message, and is answered from that run in the chat's response mode.
//     loadPreviousSession answers with the conversation so far: nothing, the
//     messages the trigger's memory holds (read with no run), or whatever a run
//     of the workflow answers.
//
// The wire format is n8n's, keys and values, so a widget written for n8n's
// chat, and a chat moved from n8n, keep working. Every limit and every
// refusal is this server's.

// Reserved keys. chatMemoryParameter is a binding parameter, carried like
// $credentials and $streamNodes. ChatFilesKey is a trigger-item key: the
// files a message brought, read from the request here and stored under the
// run's ID just before the run is queued.
const (
	chatMemoryParameter = "$chatMemory"
	// ChatFilesKey names a message's files to the run, never their contents
	// (see package chatfiles). The Chat Trigger's executor replaces the list
	// with the binaries and the `files` summary the workflow reads.
	ChatFilesKey = chatfiles.Key
)

// The chat's own settings and protocol values, in n8n's spelling.
const (
	// ChatAuthUser admits a caller signed in to this instance, or one holding
	// an embed session for the workflow: KilasFlow's counterpart of n8n's
	// n8nUserAuth.
	ChatAuthUser = "kilasflowUserAuth"

	ChatModeHosted  = "hostedChat"
	ChatModeWebhook = "webhook"

	ChatActionSend = "sendMessage"
	ChatActionLoad = "loadPreviousSession"

	ChatLoadOff      = "notSupported"
	ChatLoadMemory   = "memory"
	ChatLoadManually = "manually"

	ChatRespondLastNode  = "lastNode"
	ChatRespondNode      = "responseNode"
	ChatRespondStreaming = "streaming"
	ChatRespondNodes     = "responseNodes"
)

// The words a hosted chat shows when its trigger names none. The node offers
// the same values as its parameters' defaults, so a chat saved before an
// option was set and one that left it empty read the same.
const (
	ChatDefaultTitle            = "Chat"
	ChatDefaultSubtitle         = "Ask anything and the answer appears here."
	ChatDefaultInputPlaceholder = "Write a message…"
	ChatDefaultGetStarted       = "Start chatting"
)

// ChatDefaultInitialMessages is the node's default opening message. Unlike
// the words above, the page shows no opening message when the parameter is
// absent, so an import that wants the default writes it.
const ChatDefaultInitialMessages = "Hello! How can I help?"

// ChatWidgetScriptPath is where the chat widget's hosted-page script is
// served. The widget's files are built and served by their own package; this
// boundary only names the address the page loads.
const ChatWidgetScriptPath = "/chat-widget/v1/hosted.js"

// The bounds of one chat request. A message is something a person typed, so
// 16 KiB is a long one; metadata is a widget's own bookkeeping; and a chat
// history is a page of messages, not an export. The body as a whole is still
// held to the webhook body limit first.
const (
	MaxChatSessionIDLength = 128
	MaxChatInputBytes      = 16 << 10
	MaxChatMetadataBytes   = 4 << 10
	MaxChatFiles           = 10
	maxChatHistoryMessages = 200
	maxChatHistoryBytes    = 512 << 10
	// maxChatParts bounds the parts of one multipart message: its four
	// fields, its files, and slack for a widget that sends a field more.
	maxChatParts = 32
	// maxChatHistoryReadsPerTenant is how many conversations one workspace's
	// chats may be loading from memory at once, across all its chats: each
	// is a connection to a store that may be the customer's own, which a
	// visitor reloading a page must not be able to multiply.
	maxChatHistoryReadsPerTenant = 4
	// chatHistoryReadWait is how long a load waits for a read slot before it
	// is refused with 503, and chatHistoryRetryAfter what it is told to wait.
	chatHistoryReadWait   = 2 * time.Second
	chatHistoryRetryAfter = 2 * time.Second
	// defaultChatTimeout is the shortest a chat waits for its answer, held
	// or streamed: an agent that calls tools can take minutes.
	defaultChatTimeout = 10 * time.Minute
)

// chatSessionID is what a session id may hold. n8n's widget sends a UUID; the
// bound keeps a session id usable as a memory key and a log value.
var chatSessionID = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)

// ChatCaller is who a chat that requires a KilasFlow sign-in admitted.
// UserID and Email name a signed-in user; both are empty for the holder of an
// embed session, who is the host's customer rather than an account here.
//
// Subject names an embed session's end user (the host's actor, or the embed
// session itself when the host named none). It is never a user of the item a
// message becomes: it only keeps one end user's Respond to Chat sessions apart
// from another's (see chatSessionKey), as UserID keeps accounts apart.
type ChatCaller struct {
	UserID  string
	Email   string
	Subject string
}

// ChatIdentity decides who may use a chat whose authentication is
// kilasflowUserAuth. It is wired at composition, from the dashboard's own
// session check and the embed token verifier, so a chat admits exactly the
// callers the API would.
//
// An error means the caller could not be checked, which is neither an
// admission nor a refusal.
type ChatIdentity interface {
	ChatCaller(r *http.Request, tenantID, workflowID string) (ChatCaller, bool, error)
}

// ChatIdentityFunc adapts a function to ChatIdentity.
type ChatIdentityFunc func(r *http.Request, tenantID, workflowID string) (ChatCaller, bool, error)

// ChatCaller implements ChatIdentity.
func (identify ChatIdentityFunc) ChatCaller(r *http.Request, tenantID, workflowID string) (ChatCaller, bool, error) {
	return identify(r, tenantID, workflowID)
}

// ChatHistory reads the conversation a chat's memory holds, for a chat that
// shows its earlier messages from memory. It is implemented beside the memory
// nodes, so the history is read from the same stores, under the same session
// keys and with the same credential scopes an agent uses.
type ChatHistory interface {
	ChatHistory(ctx context.Context, request ChatHistoryRequest) ([]ChatMessage, error)
}

// ChatHistoryRequest names one conversation to read.
type ChatHistoryRequest struct {
	TenantID   string
	WorkflowID string
	// Memory is the memory node wired into the trigger, as Extract carried
	// it: id, name, type, parameters and credentials.
	Memory map[string]any
	// Item is the trigger item the request would start a run with, so a
	// session key written as an expression over it resolves as it does in
	// the run.
	Item map[string]any
	// Limit is how many of the newest messages to return.
	Limit int
}

// The roles a chat shows. A tool result or a system prompt is part of how an
// agent got to an answer, not part of the conversation, and is never shown.
const (
	ChatRoleHuman = "human"
	ChatRoleAI    = "ai"
)

// ChatMessage is one message of a stored conversation.
type ChatMessage struct {
	Role    string
	Content string
}

// WithChatIdentity wires the check behind kilasflowUserAuth. Without it every
// such chat refuses its callers.
func (handler *Handler) WithChatIdentity(identity ChatIdentity) *Handler {
	handler.chatIdentity = identity
	return handler
}

// WithChatHistory wires the memory reader behind a chat that loads its
// earlier messages from memory.
func (handler *Handler) WithChatHistory(history ChatHistory) *Handler {
	handler.chatHistory = history
	return handler
}

// WithPublicURL tells the boundary where browsers reach this instance
// (server.public_url), for the addresses a hosted chat page names.
func (handler *Handler) WithPublicURL(publicURL string) *Handler {
	handler.publicURL = strings.TrimRight(strings.TrimSpace(publicURL), "/")
	return handler
}

// chatSettings is a chat trigger's configuration, read from its binding with
// n8n's defaults filled in.
type chatSettings struct {
	mode           string
	authentication string
	responseMode   string
	loadPrevious   string
	allowFiles     bool
	mimeTypes      string
	options        map[string]any
}

func chatSettingsOf(binding repository.WebhookBinding) chatSettings {
	options, _ := binding.Parameters["options"].(map[string]any)
	text := func(source map[string]any, key, fallback string) string {
		if value, ok := source[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		return fallback
	}
	allowFiles, _ := options["allowFileUploads"].(bool)
	return chatSettings{
		mode:           text(binding.Parameters, "mode", ChatModeHosted),
		authentication: text(binding.Parameters, "authentication", "none"),
		responseMode:   text(options, "responseMode", ChatRespondLastNode),
		loadPrevious:   text(options, "loadPreviousSession", ChatLoadOff),
		allowFiles:     allowFiles,
		mimeTypes:      text(options, "allowedFilesMimeTypes", "*"),
		options:        options,
	}
}

// attachedMemory is the node wired into a trigger's memory input, in the
// shape a chat history reader resolves it from, and whether there is one. A
// disabled memory runs nowhere, so it is no memory to read either.
func attachedMemory(document workflow.Document, triggerID string) (map[string]any, bool) {
	for _, connection := range document.Connections {
		if connection.Kind != workflow.ConnectionMemory || connection.Target.NodeID != triggerID {
			continue
		}
		for _, node := range document.Nodes {
			if node.ID != connection.Source.NodeID || node.Disabled {
				continue
			}
			parameters := make(map[string]any, len(node.Parameters))
			for key, value := range node.Parameters {
				parameters[key] = value
			}
			credentials := make(map[string]any, len(node.Credentials))
			for typeID, id := range node.Credentials {
				credentials[typeID] = id
			}
			return map[string]any{
				"id": node.ID, "name": node.Name, "type": node.Type,
				"parameters": parameters, "credentials": credentials,
			}, true
		}
	}
	return nil, false
}

// serveChat answers one request to a public chat. It is reached after
// routing, the rate limit, CORS and admission, with the body already read
// within the body limit; r is the request on its unstopped context and
// released the request as the server handed it over.
func (handler *Handler) serveChat(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, delivery Delivery) {
	binding = withoutDeliveryHeader(binding)
	settings := chatSettingsOf(binding)
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		// An embedded chat's GET never reaches here: serveBinding answers it
		// 404 before admission (see refuseChatWithoutPage).
		handler.count(binding.TenantID, metrics.WebhookAccepted)
		handler.writeChatPage(w, r, binding, settings)
		return
	case http.MethodPost:
	default:
		// Only GET and POST are bound; anything else never routes here.
		handler.count(binding.TenantID, metrics.WebhookRefused)
		w.Header().Set("Allow", "GET, POST")
		problem(w, http.StatusMethodNotAllowed, "A chat answers GET (its page) and POST (its messages).")
		return
	}

	message, refusal := readChatMessage(delivery, settings)
	if refusal != nil {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, refusal.status, refusal.detail)
		return
	}
	if message.action == ChatActionLoad && settings.loadPrevious != ChatLoadManually {
		handler.answerChatHistory(w, r, binding, settings, message)
		return
	}
	if len(message.files) > 0 && handler.binaries == nil {
		// The files are stored before the run is queued, and a server with no
		// binary storage has nowhere to put them. Refused here, before
		// anything is claimed, and named for the operator in the log.
		handler.logger.Warn("a chat message with files was refused: this server has no binary storage (binary.root)",
			"route", binding.Route, "workflow", binding.WorkflowID)
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusUnsupportedMediaType, "This chat cannot take files on this server.")
		return
	}

	caller, _ := chatCallerFrom(r)
	payload, err := json.Marshal(message.item(caller))
	if err != nil || jsonDepth(payload) > maxBodyDepth {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusBadRequest, "The message could not be encoded.")
		return
	}
	if settings.responseMode == ChatRespondNodes && message.action == ChatActionSend {
		// Respond to Chat nodes answer, and the message may be the reply a
		// waiting run is held for (see chat_response_nodes.go).
		handler.serveChatResponseNodes(w, r, released, binding, message, payload)
		return
	}
	record, queued := handler.queueDelivery(w, r, released, binding, payload, message.files)
	if !queued {
		return
	}

	switch chatAnswerMode(settings, message.action) {
	case ChatRespondStreaming:
		handler.streamChat(w, r, released, binding, record)
	case ChatRespondNode:
		// The Respond to Webhook node answers, exactly as a webhook set to
		// answer from a node is answered.
		handler.awaitRun(w, released, binding, record, runWait{
			nodeAnswers: true,
			timeout:     handler.limits.ChatTimeout,
			settle: func(w http.ResponseWriter, binding repository.WebhookBinding, record execution.Record) {
				if !handler.answerFromNode(w, released, binding, record) {
					w.WriteHeader(http.StatusOK)
				}
			},
			from: answerFrom{responses: true, first: true},
		})
	default:
		handler.awaitRun(w, released, binding, record, runWait{
			timeout: handler.limits.ChatTimeout,
			settle:  answerChatReply,
			from:    answerFrom{last: true, first: true},
		})
	}
}

// withoutDeliveryHeader is a chat's binding with no deliveryIdHeader: a chat
// message is never deduplicated by a header its sender sets, so a header can
// neither swallow a visitor's message as a duplicate nor name a delivery claim
// beside the sessions' (see chatSessionKeyPrefix). The Chat Trigger offers no
// such option; a document that carries one anyway is answered as if it did
// not.
func withoutDeliveryHeader(binding repository.WebhookBinding) repository.WebhookBinding {
	if _, present := binding.Parameters["deliveryIdHeader"]; !present {
		return binding
	}
	parameters := make(map[string]any, len(binding.Parameters))
	for key, value := range binding.Parameters {
		if key != "deliveryIdHeader" {
			parameters[key] = value
		}
	}
	binding.Parameters = parameters
	return binding
}

// refuseChatWithoutPage answers GET or HEAD to an embedded chat, which has
// no page: its widget lives on someone else's site and speaks to this
// address by POST alone. It runs before admission, so an address with no
// page shows no sign-in page and asks for no password either. It reports
// whether it answered.
func (handler *Handler) refuseChatWithoutPage(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if !handler.triggers.Lookup(binding.NodeType).Chat || chatSettingsOf(binding).mode == ChatModeHosted {
		return false
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	nothingHere(w, r)
	return true
}

// refuseChatOrigin answers 403 to a chat message (sendMessage or
// loadPreviousSession, JSON or multipart) that a browser sent from a site the
// chat's allowed origins do not name, and reports whether it answered.
//
// CORS alone does not keep such a site out. Withholding the Allow-Origin
// header only stops the page from reading the answer, after the message has
// run; and a message with files is a multipart post, a "simple" request a
// browser sends with no preflight. So any page on any site could run an
// allow-listed chat's workflow from its visitors' browsers. A browser always
// names the page's origin on such a post, so the refusal is made here, before
// the message spends an allowance, reads a history or queues a run.
//
// A request with no Origin is not a browser page's, and is not limited by
// the list: a server-to-server caller can send any header it likes, which is
// what the chat's Authentication is for.
func (handler *Handler) refuseChatOrigin(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) bool {
	if handler.chatOriginAllowed(r, binding) {
		return false
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	problem(w, http.StatusForbidden, "This chat does not take messages from this site: its allowed origins do not name it.")
	return true
}

// chatOriginAllowed reports whether a chat takes messages from the origin r
// names. No Origin, no list, an empty list or `*` allow every caller; `null`,
// the origin of a sandboxed frame or a local file, only then. Otherwise the
// origin must be one the list names, compared as the CORS answer compares it
// (originEntries), or this instance's own, where the hosted page posts from:
// embed.IsSelfOrigin, the rule KilasFlow user auth's sign-in check applies
// too — server.public_url's origin when the deployment names one, and the
// request's own scheme and Host only when it does not.
func (handler *Handler) chatOriginAllowed(r *http.Request, binding repository.WebhookBinding) bool {
	origin := strings.ToLower(strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/"))
	if origin == "" {
		return true
	}
	allowed := allowedOrigins(binding)
	if len(allowed) == 0 || allowed["*"] {
		return true
	}
	if origin == "null" {
		return false
	}
	return allowed[origin] || embed.IsSelfOrigin(r, handler.publicURL, origin)
}

// chatAnswerMode is how one message is answered.
//
// Loading a session by hand never streams: what the widget waits for is the
// list of messages, which no model streams. A run that answers from a Respond
// node still does, because that is how its author chose to answer. A mode
// this server does not serve, which only a document that skipped validation
// can carry, is answered from the run's result. A message to a chat answered
// by Respond to Chat nodes never reaches here (serveChatResponseNodes); a
// session loaded by hand there is answered from the run's result too.
func chatAnswerMode(settings chatSettings, action string) string {
	switch settings.responseMode {
	case ChatRespondStreaming:
		if action == ChatActionLoad {
			return ChatRespondLastNode
		}
		return ChatRespondStreaming
	case ChatRespondNode:
		return ChatRespondNode
	default:
		return ChatRespondLastNode
	}
}

// chatMessage is one request, read and checked.
type chatMessage struct {
	action    string
	sessionID string
	chatInput string
	metadata  map[string]any
	// files are the uploaded files, their types already checked.
	files []chatfiles.File
}

// chatRefusal is a request refused before it became anything: the status and
// the detail the caller is told.
type chatRefusal struct {
	status int
	detail string
}

func refuseChat(status int, detail string) *chatRefusal {
	return &chatRefusal{status: status, detail: detail}
}

// item is the trigger item a message starts its run with. It is built from
// the checked fields alone, so a key the caller added never reaches the
// workflow, and `user` is always the server's: a caller cannot name itself.
// The message's files are not on it: they are queued beside it (see queueRun),
// so that their contents are never part of what the execution store keeps.
func (message chatMessage) item(caller ChatCaller) map[string]any {
	item := map[string]any{"action": message.action, "sessionId": message.sessionID}
	if message.action == ChatActionSend {
		item["chatInput"] = message.chatInput
	}
	if message.metadata != nil {
		item["metadata"] = message.metadata
	}
	if caller.UserID != "" {
		item["user"] = map[string]any{"id": caller.UserID, "email": caller.Email}
	}
	return item
}

// readChatMessage reads one POST: JSON, or multipart/form-data when the chat
// takes files, with the same fields either way.
func readChatMessage(delivery Delivery, settings chatSettings) (chatMessage, *chatRefusal) {
	media := strings.ToLower(mediaType(delivery.ContentType))
	switch {
	case media == "" || media == "application/json" || strings.HasSuffix(media, "+json"):
		return readChatJSON(delivery.RawBody)
	case media == "multipart/form-data":
		if !settings.allowFiles {
			return chatMessage{}, refuseChat(http.StatusUnsupportedMediaType, "This chat does not take files: send the message as application/json.")
		}
		return readChatMultipart(delivery.RawBody, delivery.ContentType, settings.mimeTypes)
	default:
		return chatMessage{}, refuseChat(http.StatusUnsupportedMediaType, "Send a chat message as application/json, or as multipart/form-data when the chat takes files.")
	}
}

// chatFields are a message's fields before they are checked. chatInput is a
// pointer because a message must carry one, and an empty one is a message
// (a file sent alone), while a missing one is not.
type chatFields struct {
	action    string
	sessionID string
	chatInput *string
	metadata  map[string]any
}

func readChatJSON(raw []byte) (chatMessage, *chatRefusal) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return chatMessage{}, refuseChat(http.StatusBadRequest, "The request has no body: send a JSON object with action and sessionId.")
	}
	if jsonDepth(raw) > maxBodyDepth {
		return chatMessage{}, refuseChat(http.StatusBadRequest, "The request body nests too deeply.")
	}
	// One decode, which is also the validation: a syntax error is not JSON,
	// anything else that fails or decodes to null is not an object.
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) || errors.Is(err, io.ErrUnexpectedEOF) {
			return chatMessage{}, refuseChat(http.StatusBadRequest, "The request body is not valid JSON.")
		}
		return chatMessage{}, refuseChat(http.StatusBadRequest, "The request body must be a JSON object.")
	}
	var fields chatFields
	for key, target := range map[string]*string{"action": &fields.action, "sessionId": &fields.sessionID} {
		value, present := body[key]
		if !present {
			continue
		}
		if err := json.Unmarshal(value, target); err != nil {
			return chatMessage{}, refuseChat(http.StatusBadRequest, key+" must be a string.")
		}
	}
	if value, present := body["chatInput"]; present && string(value) != "null" {
		var input string
		if err := json.Unmarshal(value, &input); err != nil {
			return chatMessage{}, refuseChat(http.StatusBadRequest, "chatInput must be a string.")
		}
		fields.chatInput = &input
	}
	if value, present := body["metadata"]; present && string(value) != "null" {
		metadata, refusal := readChatMetadata(value)
		if refusal != nil {
			return chatMessage{}, refusal
		}
		fields.metadata = metadata
	}
	return checkChatFields(fields, nil)
}

// readChatMetadata reads the metadata a widget sends beside a message: an
// object, small. It travels into the run as it came.
//
// Its nesting is bounded here as well as with the JSON body it may arrive in,
// because a form field is not: 4 KiB of brackets nests two thousand deep,
// past what the execution store reads back (see maxBodyDepth), and the item
// holds the metadata one level down.
func readChatMetadata(raw []byte) (map[string]any, *chatRefusal) {
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, refuseChat(http.StatusBadRequest, "metadata must be a JSON object.")
	}
	if compact.Len() > MaxChatMetadataBytes {
		return nil, refuseChat(http.StatusBadRequest, "metadata is larger than the 4 KiB a chat message may carry.")
	}
	if jsonDepth(compact.Bytes()) >= maxBodyDepth {
		return nil, refuseChat(http.StatusBadRequest, "metadata nests too deeply.")
	}
	var metadata map[string]any
	if err := json.Unmarshal(compact.Bytes(), &metadata); err != nil || metadata == nil {
		return nil, refuseChat(http.StatusBadRequest, "metadata must be a JSON object.")
	}
	return metadata, nil
}

func readChatMultipart(raw []byte, contentType, allowed string) (chatMessage, *chatRefusal) {
	_, parameters, err := mime.ParseMediaType(contentType)
	if err != nil || parameters["boundary"] == "" {
		return chatMessage{}, refuseChat(http.StatusBadRequest, "The multipart body names no boundary.")
	}
	reader := multipart.NewReader(bytes.NewReader(raw), parameters["boundary"])
	var (
		fields chatFields
		files  []chatfiles.File
		seen   = map[string]bool{}
	)
	for parts := 0; ; parts++ {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return chatMessage{}, refuseChat(http.StatusBadRequest, "The multipart body could not be read.")
		}
		if parts >= maxChatParts {
			return chatMessage{}, refuseChat(http.StatusBadRequest, "The multipart body has more parts than a chat message may.")
		}
		contents, err := io.ReadAll(part)
		if err != nil {
			return chatMessage{}, refuseChat(http.StatusBadRequest, "The multipart body could not be read.")
		}
		name := part.FormName()
		if name == "files" {
			if part.FileName() == "" {
				return chatMessage{}, refuseChat(http.StatusBadRequest, "Each files part must be a file, with a file name.")
			}
			if len(files) == MaxChatFiles {
				return chatMessage{}, refuseChat(http.StatusBadRequest, "A chat message may carry at most 10 files.")
			}
			file, refusal := checkChatFile(part.FileName(), part.Header.Get("Content-Type"), contents, allowed)
			if refusal != nil {
				return chatMessage{}, refusal
			}
			files = append(files, file)
			continue
		}
		switch name {
		case "action", "sessionId", "chatInput", "metadata":
		default:
			// A widget's own extra field is not refused, and not carried:
			// the item holds the protocol's fields and nothing else.
			continue
		}
		if seen[name] {
			return chatMessage{}, refuseChat(http.StatusBadRequest, name+" is given more than once.")
		}
		seen[name] = true
		if !utf8.Valid(contents) {
			return chatMessage{}, refuseChat(http.StatusBadRequest, name+" must be UTF-8 text.")
		}
		value := string(contents)
		switch name {
		case "action":
			fields.action = value
		case "sessionId":
			fields.sessionID = value
		case "chatInput":
			fields.chatInput = &value
		case "metadata":
			if strings.TrimSpace(value) == "" {
				continue
			}
			metadata, refusal := readChatMetadata(contents)
			if refusal != nil {
				return chatMessage{}, refusal
			}
			fields.metadata = metadata
		}
	}
	return checkChatFields(fields, files)
}

// checkChatFields holds a message to the protocol, whichever encoding it
// arrived in.
func checkChatFields(fields chatFields, files []chatfiles.File) (chatMessage, *chatRefusal) {
	switch fields.action {
	case ChatActionSend, ChatActionLoad:
	case "":
		return chatMessage{}, refuseChat(http.StatusBadRequest, "action is required: sendMessage or loadPreviousSession.")
	default:
		return chatMessage{}, refuseChat(http.StatusBadRequest, "action must be sendMessage or loadPreviousSession.")
	}
	if fields.sessionID == "" {
		return chatMessage{}, refuseChat(http.StatusBadRequest, "sessionId is required.")
	}
	if len(fields.sessionID) > MaxChatSessionIDLength || !chatSessionID.MatchString(fields.sessionID) {
		return chatMessage{}, refuseChat(http.StatusBadRequest,
			"sessionId must be 1 to "+strconv.Itoa(MaxChatSessionIDLength)+" characters of letters, digits, and . _ : -")
	}
	message := chatMessage{action: fields.action, sessionID: fields.sessionID, metadata: fields.metadata}
	if fields.action == ChatActionLoad {
		if len(files) > 0 {
			return chatMessage{}, refuseChat(http.StatusBadRequest, "Files travel with a sendMessage action only.")
		}
		return message, nil
	}
	if fields.chatInput == nil {
		return chatMessage{}, refuseChat(http.StatusBadRequest, "chatInput is required with sendMessage: the message text, empty when only files are sent.")
	}
	if len(*fields.chatInput) > MaxChatInputBytes {
		return chatMessage{}, refuseChat(http.StatusBadRequest, "chatInput is longer than the 16 KiB a chat message may be.")
	}
	message.chatInput = *fields.chatInput
	message.files = files
	return message, nil
}

// checkChatFile admits one upload against the chat's allowed types.
//
// Both the type the browser declared and the type the bytes look like are
// held to the list. A type the sniffer cannot pin down (any binary, plain
// text, XML, a zip container such as a Word document) is the declared type's
// to decide; one it can (a PNG, a PDF, an HTML page) must be allowed too, so a
// page renamed photo.png is not let in by its name. An allow-all list checks
// neither, because it admits whatever either says.
func checkChatFile(fileName, declared string, contents []byte, allowed string) (chatfiles.File, *chatRefusal) {
	name := filepath.Base(strings.ReplaceAll(fileName, "\\", "/"))
	if name == "." || name == "/" || !utf8.ValidString(name) {
		name = "file"
	}
	declaredType := strings.ToLower(mediaType(declared))
	if declaredType == "" || declaredType == "application/octet-stream" {
		if byName := mediaType(mime.TypeByExtension(filepath.Ext(name))); byName != "" {
			declaredType = strings.ToLower(byName)
		} else if byName := binary.TypeByName(name); byName != "" {
			declaredType = byName
		}
	}
	sniffed := strings.ToLower(mediaType(http.DetectContentType(contents)))
	if declaredType == "" {
		declaredType = sniffed
	}
	list := mimeList(allowed)
	if !list.all {
		if !list.allows(declaredType) {
			return chatfiles.File{}, refuseChat(http.StatusBadRequest, "This chat does not take "+declaredType+" files.")
		}
		if !genericSniff(sniffed) && !list.allows(sniffed) {
			return chatfiles.File{}, refuseChat(http.StatusBadRequest, "This chat does not take "+sniffed+" files, which is what "+name+" contains.")
		}
	}
	return chatfiles.File{Name: name, MimeType: declaredType, Data: contents}, nil
}

// genericSniff reports a sniffed type that says what a file is not rather
// than what it is.
func genericSniff(sniffed string) bool {
	switch sniffed {
	case "application/octet-stream", "text/plain", "text/xml", "application/xml", "application/zip":
		return true
	}
	return false
}

// mimeTypes is an allowed-types list: exact types and type/* families.
type mimeTypes struct {
	all      bool
	exact    map[string]bool
	families map[string]bool
}

// mimeList reads a comma-separated list. An empty list allows everything,
// which is the option's default of `*` left blank.
func mimeList(raw string) mimeTypes {
	list := mimeTypes{exact: map[string]bool{}, families: map[string]bool{}}
	empty := true
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.ToLower(mediaType(entry))
		if entry == "" {
			continue
		}
		empty = false
		switch {
		case entry == "*" || entry == "*/*":
			list.all = true
		case strings.HasSuffix(entry, "/*"):
			list.families[strings.TrimSuffix(entry, "/*")] = true
		default:
			list.exact[entry] = true
		}
	}
	list.all = list.all || empty
	return list
}

func (list mimeTypes) allows(mediaType string) bool {
	if list.all {
		return true
	}
	if list.exact[mediaType] {
		return true
	}
	family, _, found := strings.Cut(mediaType, "/")
	return found && list.families[family]
}

// answerChatHistory answers loadPreviousSession without a run: with nothing,
// when the chat does not show earlier messages, or with what its memory
// holds.
func (handler *Handler) answerChatHistory(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, settings chatSettings, message chatMessage) {
	if settings.loadPrevious != ChatLoadMemory {
		handler.count(binding.TenantID, metrics.WebhookAccepted)
		writeChatHistory(w, nil)
		return
	}
	memory, attached := binding.Parameters[chatMemoryParameter].(map[string]any)
	if !attached {
		// The node needs a memory in this mode and refuses to compile
		// without one, so only a document that skipped validation is here.
		// There is nothing to read, which is what the visitor is shown.
		handler.logger.Warn("a chat loads earlier messages from memory but has no memory attached",
			"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID)
		handler.count(binding.TenantID, metrics.WebhookAccepted)
		writeChatHistory(w, nil)
		return
	}
	if handler.chatHistory == nil {
		handler.logger.Error("a chat's earlier messages could not be read: no chat history reader is wired",
			"route", binding.Route, "workflow", binding.WorkflowID)
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusInternalServerError, "The conversation could not be loaded.")
		return
	}
	// A load starts no run, so the queue bound never sees it, and the store
	// it reads may be the customer's own database or Redis: a few reads at a
	// time per workspace, a short wait for a slot, then a refusal to retry.
	release, admitted := handler.chatReads.acquire(r.Context(), binding.TenantID, handler.chatReadWait)
	if !admitted {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		w.Header().Set("Retry-After", strconv.Itoa(int(chatHistoryRetryAfter/time.Second)))
		problem(w, http.StatusServiceUnavailable, "Too many conversations are being loaded right now. Try again shortly.")
		return
	}
	defer release()
	caller, _ := chatCallerFrom(r)
	// The memory may be the customer's own database or Redis, so the read is
	// bounded like a held response is.
	ctx, cancel := context.WithTimeout(r.Context(), handler.limits.ResponseTimeout)
	defer cancel()
	messages, err := handler.chatHistory.ChatHistory(ctx, ChatHistoryRequest{
		TenantID: binding.TenantID, WorkflowID: binding.WorkflowID,
		Memory: memory, Item: message.item(caller), Limit: maxChatHistoryMessages,
	})
	if err != nil {
		// The cause names the memory's store and its error, which is the
		// operator's to read and not the visitor's.
		handler.logger.Warn("a chat's earlier messages could not be read",
			"route", binding.Route, "workflow", binding.WorkflowID, "error", err)
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusInternalServerError, "The conversation could not be loaded.")
		return
	}
	handler.count(binding.TenantID, metrics.WebhookAccepted)
	writeChatHistory(w, messages)
}

// chatReadSlots bounds the history reads in flight, per workspace.
//
// One slot set per tenant that has loaded a conversation, kept for the
// process's life: the tenant table bounds how many there are, and each is a
// channel of maxChatHistoryReadsPerTenant empty structs.
type chatReadSlots struct {
	mu    sync.Mutex
	slots map[string]chan struct{}
}

// acquire takes a read slot for tenantID, waiting at most wait for one, and
// returns its release. It reports false when no slot came free in time, or
// the caller left while it waited.
func (set *chatReadSlots) acquire(ctx context.Context, tenantID string, wait time.Duration) (func(), bool) {
	set.mu.Lock()
	if set.slots == nil {
		set.slots = map[string]chan struct{}{}
	}
	slots, found := set.slots[tenantID]
	if !found {
		slots = make(chan struct{}, maxChatHistoryReadsPerTenant)
		set.slots[tenantID] = slots
	}
	set.mu.Unlock()
	if wait <= 0 {
		wait = chatHistoryReadWait
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, true
	case <-timer.C:
		return nil, false
	case <-ctx.Done():
		return nil, false
	}
}

// writeChatHistory answers with a conversation as LangChain serialises its
// messages, which is what n8n answers and what its chat widget reads: the
// newest messages within the bounds, oldest first.
func writeChatHistory(w http.ResponseWriter, messages []ChatMessage) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"data": serializeChatHistory(messages)})
}

func serializeChatHistory(messages []ChatMessage) []any {
	shown := make([]any, 0, len(messages))
	sizes := make([]int, 0, len(messages))
	for _, message := range messages {
		var class string
		switch message.Role {
		case ChatRoleHuman:
			class = "HumanMessage"
		case ChatRoleAI:
			class = "AIMessage"
		default:
			continue
		}
		entry := map[string]any{
			"lc": 1, "type": "constructor",
			"id": []any{"langchain_core", "messages", class},
			"kwargs": map[string]any{
				"content": message.Content, "additional_kwargs": map[string]any{}, "response_metadata": map[string]any{},
			},
		}
		encoded, err := json.Marshal(entry)
		if err != nil {
			continue
		}
		shown = append(shown, entry)
		sizes = append(sizes, len(encoded)+1)
	}
	// The newest messages are the ones a returning visitor needs, so the
	// oldest go first when the conversation is past either bound.
	start := max(0, len(shown)-maxChatHistoryMessages)
	total := 0
	for _, size := range sizes[start:] {
		total += size
	}
	for start < len(shown) && total > maxChatHistoryBytes {
		total -= sizes[start]
		start++
	}
	return shown[start:]
}

// chatShutdownCancelledDetail is what a streamed chat shows its visitor when
// the server's shutdown stopped the run before it answered. It is written
// for a person in a chat, where shutdownCancelledDetail is written for a
// webhook's sender, and like every chat error it names nothing inside the
// workflow.
const chatShutdownCancelledDetail = "The chat is restarting and stopped before it answered. Send your message again in a moment."

// answerChatReply answers a message from its finished run.
func answerChatReply(w http.ResponseWriter, binding repository.WebhookBinding, record execution.Record) {
	if record.Status != execution.StatusSucceeded {
		writeWorkflowError(w)
		return
	}
	reply, _, _ := chatReply(record, binding.NodeID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, reply)
}

// chatReply is the item a finished run answers a chat with, and the node
// that produced it: the first item of the last node that ran — the
// succeeded run with the highest sequence, skipped (pruned) branches aside —
// and an empty object when that node put out no item. That is n8n's
// last-node-executed rule, and it is the one that keeps a chat safe to put a
// step after its agent: a moderation or guardrails node that blanks,
// rewrites or drops the agent's text is the last node, and what it returns
// (nothing included) is what the visitor is shown, never the raw text it
// replaced or an earlier node's item. found reports whether the reply came
// from a node's item; an empty reply names the last node that ran, or the
// trigger when none did.
//
// This differs from a webhook answering from its last node on purpose: that
// one passes over a node that produced nothing (see respondFromLastNode) and
// is left as it is.
//
// The canvas Chat (chatReplyFromExecution in
// web/src/lib/workflow-editor/chat.ts) still walks back to the newest item
// that says something, because there the author is testing their own
// workflow and the agent's text is what they want to see; the public
// boundary does not walk past the workflow's own last word.
func chatReply(record execution.Record, triggerNodeID string) (reply map[string]any, nodeID string, found bool) {
	nodeID, items, ran := lastExecutedOutput(record)
	if !ran {
		return map[string]any{}, triggerNodeID, false
	}
	if len(items) == 0 {
		return map[string]any{}, nodeID, false
	}
	return itemJSON(items[0]), nodeID, true
}

// lastExecutedOutput is the output of the last node that ran: the succeeded
// run with the highest sequence, whether it put out items or not. Skipped
// runs (an untaken branch, or a node after one that put out nothing) never
// ran, so they are passed over, and so is a sub-node (see configuresANode).
// ran is false when no node succeeded, or when the last one's output cannot be
// read.
func lastExecutedOutput(record execution.Record) (nodeID string, items []workflow.Item, ran bool) {
	ordered := append([]execution.NodeRun(nil), record.NodeRuns...)
	sort.SliceStable(ordered, func(left, right int) bool {
		return ordered[left].Sequence > ordered[right].Sequence
	})
	for _, run := range ordered {
		if run.Status != execution.StatusSucceeded {
			continue
		}
		items, stored := nodeRunItems(record, run)
		if configuresANode(items) {
			continue
		}
		if !stored {
			return "", nil, false
		}
		return run.NodeID, items, true
	}
	return "", nil, false
}

// chatReplyText is the text an item answers with: its `output`, else its
// `text`, each read the way the canvas reads it — a string as it is, a number
// or a boolean spelled out, an object or a list as JSON — and an empty one is
// no answer.
func chatReplyText(item map[string]any) (string, bool) {
	for _, key := range []string{"output", "text"} {
		if text, ok := fieldText(item[key]); ok {
			return text, true
		}
	}
	return "", false
}

// answersEmpty reports whether an item has the field an answer is read from
// and holds an empty text in it.
func answersEmpty(item map[string]any) bool {
	for _, key := range []string{"output", "text"} {
		if text, ok := item[key].(string); ok && text == "" {
			return true
		}
	}
	return false
}

func fieldText(value any) (string, bool) {
	switch typed := value.(type) {
	case nil:
		return "", false
	case string:
		return typed, typed != ""
	default:
		if at, ok := expression.DateOf(typed); ok {
			return expression.DateText(at), true
		}
		encoded, err := json.Marshal(typed)
		if err != nil {
			return "", false
		}
		return string(encoded), true
	}
}

// streamChat answers a message while its run goes on, as newline-delimited
// JSON chunks: n8n's streaming wire format.
//
//	{"type":"begin","metadata":M}                  before a node's first text
//	{"type":"item","content":"…","metadata":M}     each piece of text
//	{"type":"end","metadata":M}                    for every begun node, at the end
//	{"type":"error","content":"…","metadata":M}    last, when the run failed
//	{"type":"reset"}                               a recovered run starts over
//
// M is {nodeId, runIndex, itemIndex, timestamp}. nodeId is a positional
// label, "0" for the first node the answer names, that groups one node's
// chunks (see chatChunks.label), never the node's own ID. A run that streamed nothing, because no node in it streams, sends its
// reply as one item between a begin and an end, so a widget reads every
// answer the same way. A blank line is the keep-alive, which a reader skips.
//
// The rest is the API endpoint's stream (see followRun): the feed opens before
// the first byte, a recovered run resets, the tail of a relayed feed is
// awaited, and a caller who leaves leaves the run running.
//
// The stream is bounded by the chat timeout, as a held chat answer is. A run
// the server's own shutdown cancelled while the caller was still there ends
// in the shutdown's words, as a held answer's 503 does, rather than in the
// generic failure a widget would show as the workflow breaking.
func (handler *Handler) streamChat(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, record execution.Record) {
	subscription := handler.subscribe(binding, record)
	if subscription != nil {
		defer subscription.Close()
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// no-transform keeps a compressing proxy from holding chunks back, and
	// X-Accel-Buffering does the same for nginx.
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Del("Content-Length")
	w.WriteHeader(http.StatusOK)
	controller := http.NewResponseController(w)
	if controller.Flush() != nil {
		return
	}
	chunks := &chatChunks{w: w, controller: controller, now: time.Now}

	finished, held, end := handler.followRun(r.Context(), subscription, binding, record, runFeed{
		delta:   chunks.item,
		reset:   chunks.reset,
		idle:    chunks.idle,
		timeout: handler.limits.ChatTimeout,
	})
	defer held.Close()
	switch end {
	case runFinished:
		if finished.Status == execution.StatusCancelled && shutdown.Stopping(released.Context()) && r.Context().Err() == nil {
			// The server is stopping (the request as it was handed over ended
			// for the shutdown, the way a held answer's wait tells it, while
			// the caller is still here) and cancelled the run.
			chunks.fail(failedNodeID(finished, binding.NodeID), chatShutdownCancelledDetail)
			return
		}
		if finished.Status != execution.StatusSucceeded {
			chunks.fail(failedNodeID(finished, binding.NodeID), "Error in workflow")
			return
		}
		if !chunks.streamed {
			// A last node that put out nothing has nothing to say, so no
			// item is sent, rather than "{}" or an earlier node's text.
			if reply, nodeID, found := chatReply(finished, binding.NodeID); found {
				text, says := chatReplyText(reply)
				if !says && answersEmpty(reply) {
					// An agent whose model answered with nothing said
					// nothing; the rest of its item is not for a visitor.
					chunks.finish()
					return
				}
				if !says {
					encoded, _ := json.Marshal(reply)
					text = string(encoded)
				}
				held.Keep(int64(len(text)))
				chunks.held = held
				if !chunks.item(nodeID, text) {
					return
				}
			}
		}
		chunks.finish()
	case runUnread:
		chunks.fail(binding.NodeID, unreadMessage(finished))
	case runTimedOut:
		chunks.fail(binding.NodeID, "The workflow did not finish in time.")
	}
}

// failedNodeID is the node whose failure ended a run — the last to fail, as
// a run that continued past an earlier failure may have several — or the
// trigger's when the run names none.
func failedNodeID(record execution.Record, fallback string) string {
	nodeID, sequence := fallback, -1
	for _, run := range record.NodeRuns {
		if run.Status == execution.StatusFailed && run.Sequence > sequence {
			nodeID, sequence = run.NodeID, run.Sequence
		}
	}
	return nodeID
}

// chatChunks writes one streamed chat answer.
type chatChunks struct {
	w          http.ResponseWriter
	controller *http.ResponseController
	now        func() time.Time
	// labels are the nodes' labels in this answer, by node ID: "0", "1", …
	// in the order each node first appeared.
	labels map[string]string
	// begun are the labels of the nodes whose text has begun, in order, so
	// each is ended once and in the order it began.
	begun []string
	// streamed is whether text went out since the run last started.
	streamed bool
	// held is the memory that what is written is in, if it is counted.
	held *runmemory.Account
}

// label is a node's label in this answer: its position among the nodes the
// answer has named so far, counted from "0". A widget groups chunks by it;
// it says nothing of the node, whose ID this caller is never told, and it
// stays the same for a node across a reset within the answer.
func (chunks *chatChunks) label(nodeID string) string {
	if chunks.labels == nil {
		chunks.labels = map[string]string{}
	}
	label, found := chunks.labels[nodeID]
	if !found {
		label = strconv.Itoa(len(chunks.labels))
		chunks.labels[nodeID] = label
	}
	return label
}

func (chunks *chatChunks) metadata(label string) map[string]any {
	return map[string]any{"nodeId": label, "runIndex": 0, "itemIndex": 0, "timestamp": chunks.now().UnixMilli()}
}

func (chunks *chatChunks) write(chunk map[string]any) bool {
	encoded, err := json.Marshal(chunk)
	if err != nil {
		return false
	}
	encoded = append(encoded, '\n')
	if len(encoded) > smallAnswer {
		return paced.Send(chunks.w, bytes.NewReader(encoded), int64(len(encoded)), chunks.held)
	}
	if _, err := chunks.w.Write(encoded); err != nil {
		return false
	}
	return chunks.controller.Flush() == nil
}

func (chunks *chatChunks) item(nodeID, text string) bool {
	label := chunks.label(nodeID)
	begun := false
	for _, existing := range chunks.begun {
		begun = begun || existing == label
	}
	if !begun {
		chunks.begun = append(chunks.begun, label)
		if !chunks.write(map[string]any{"type": "begin", "metadata": chunks.metadata(label)}) {
			return false
		}
	}
	chunks.streamed = true
	return chunks.write(map[string]any{"type": "item", "content": text, "metadata": chunks.metadata(label)})
}

// reset tells the widget to drop what it was shown: the run is starting over,
// and every node begins again.
func (chunks *chatChunks) reset() bool {
	chunks.begun, chunks.streamed = nil, false
	return chunks.write(map[string]any{"type": "reset"})
}

func (chunks *chatChunks) idle() bool {
	if _, err := chunks.w.Write([]byte("\n")); err != nil {
		return false
	}
	return chunks.controller.Flush() == nil
}

// finish ends every node that began.
func (chunks *chatChunks) finish() bool {
	for _, label := range chunks.begun {
		if !chunks.write(map[string]any{"type": "end", "metadata": chunks.metadata(label)}) {
			return false
		}
	}
	chunks.begun = nil
	return true
}

// fail ends what began and then says the run failed, with the same generic
// words every other answer gives: the caller learns that it failed, never
// what inside the workflow did.
func (chunks *chatChunks) fail(nodeID, content string) {
	if !chunks.finish() {
		return
	}
	chunks.write(map[string]any{"type": "error", "content": content, "metadata": chunks.metadata(chunks.label(nodeID))})
}

// chatCallerKey carries the caller a kilasflowUserAuth chat admitted, from
// admission to the item it is put on.
type chatCallerKey struct{}

func withChatCaller(r *http.Request, caller ChatCaller) {
	*r = *r.WithContext(context.WithValue(r.Context(), chatCallerKey{}, caller))
}

func chatCallerFrom(r *http.Request) (ChatCaller, bool) {
	caller, found := r.Context().Value(chatCallerKey{}).(ChatCaller)
	return caller, found
}

// authenticateChatCaller admits a caller to a chat that requires a KilasFlow
// sign-in. Offered by the Chat Trigger alone: on any other trigger the mode
// is one this boundary does not know, and is refused as such.
func (handler *Handler) authenticateChatCaller(r *http.Request, binding repository.WebhookBinding) (int, error) {
	if !handler.triggers.Lookup(binding.NodeType).Chat {
		return http.StatusInternalServerError, errors.New("The webhook authentication mode is not supported.")
	}
	if handler.chatIdentity == nil {
		// Closed, not open: a chat its author restricted to signed-in people
		// must not answer everyone because this process cannot check.
		handler.logger.Error("a chat that requires a KilasFlow sign-in was refused: no sign-in check is wired",
			"route", binding.Route, "workflow", binding.WorkflowID)
		return http.StatusInternalServerError, errors.New("This chat requires a KilasFlow sign-in, which this server cannot check.")
	}
	caller, admitted, err := handler.chatIdentity.ChatCaller(r, binding.TenantID, binding.WorkflowID)
	if err != nil {
		handler.logger.Error("the sign-in of a chat's caller could not be checked", "route", binding.Route, "error", err)
		return http.StatusServiceUnavailable, errors.New("Your sign-in could not be checked. Try again.")
	}
	if !admitted {
		return http.StatusUnauthorized, errors.New("Sign in to KilasFlow to use this chat.")
	}
	withChatCaller(r, caller)
	return 0, nil
}

// basicChallenge is the WWW-Authenticate a basic-auth refusal sends. A chat's
// realm names its route, so a browser that cached the password of one chat
// does not offer it to another chat on the same instance.
func basicChallenge(binding repository.WebhookBinding, chat bool) string {
	if chat && binding.Route != "" {
		return `Basic realm="chat ` + binding.Route + `"`
	}
	return `Basic realm="webhook"`
}

// chatPageConfig is what the hosted page hands the chat widget: the reader of
// it is the widget's hosted-page script, which reads exactly these keys.
type chatPageConfig struct {
	WebhookURL            string            `json:"webhookUrl"`
	Mode                  string            `json:"mode"`
	ShowWelcomeScreen     bool              `json:"showWelcomeScreen"`
	LoadPreviousSession   bool              `json:"loadPreviousSession"`
	InitialMessages       []string          `json:"initialMessages"`
	I18n                  map[string]string `json:"i18n"`
	AllowFileUploads      bool              `json:"allowFileUploads"`
	AllowedFilesMimeTypes string            `json:"allowedFilesMimeTypes"`
	Streaming             bool              `json:"streaming"`
	CustomCSS             string            `json:"customCss"`
	Credentials           string            `json:"credentials"`
}

// writeChatPage serves the hosted chat page.
//
// Every other answer on this surface is sandboxed (see sandboxedWriter),
// because a workflow writes it. This page keeps its origin, and that is safe
// because nothing on it is the workflow's to run:
//
//   - The one script is this instance's chat widget, admitted by a nonce drawn
//     fresh for this response, so no other script can run, inline or loaded.
//   - Everything the chat's author wrote — the title, the subtitle, the
//     initial messages, the custom CSS — reaches the page as JSON data inside
//     a script element the browser never executes, encoded so it cannot end
//     that element, or as the escaped text of the title. The widget renders it
//     as text and styles, never as markup.
//   - Custom CSS can restyle the page and nothing more: style-src admits
//     inline styles, while scripts, frames, forms, plugins and the base URL
//     stay shut, and connections reach this origin alone.
//
// The policy is handed to the sandboxed writer as trusted (trustPolicy), so
// it replaces the sandbox for this response and no other.
func (handler *Handler) writeChatPage(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, settings chatSettings) {
	nonce, err := chatNonce()
	if err != nil {
		handler.logger.Error("a chat page could not be served: no randomness for its script nonce", "error", err)
		problem(w, http.StatusInternalServerError, "The chat could not be opened.")
		return
	}
	option := func(key, fallback string) string {
		if value, ok := settings.options[key].(string); ok && strings.TrimSpace(value) != "" {
			return value
		}
		return fallback
	}
	showWelcome, _ := settings.options["showWelcomeScreen"].(bool)
	customCSS, _ := settings.options["customCss"].(string)
	title := option("title", ChatDefaultTitle)
	config := chatPageConfig{
		WebhookURL:          handler.instanceURL(r.URL.Path),
		Mode:                "fullscreen",
		ShowWelcomeScreen:   showWelcome,
		LoadPreviousSession: (settings.loadPrevious == ChatLoadMemory && handler.chatHistory != nil) || settings.loadPrevious == ChatLoadManually,
		InitialMessages:     initialChatMessages(binding.Parameters["initialMessages"]),
		I18n: map[string]string{
			"title":            title,
			"subtitle":         option("subtitle", ChatDefaultSubtitle),
			"inputPlaceholder": option("inputPlaceholder", ChatDefaultInputPlaceholder),
			"getStarted":       option("getStarted", ChatDefaultGetStarted),
		},
		// Advertised only where a message's files can be kept: a server with
		// no binary storage refuses them (415), and a widget should not offer
		// an attach button that can only fail.
		AllowFileUploads:      settings.allowFiles && handler.binaries != nil,
		AllowedFilesMimeTypes: settings.mimeTypes,
		// A chat answered by Respond to Chat nodes answers in the streaming
		// format too, one whole message per node.
		Streaming: settings.responseMode == ChatRespondStreaming || settings.responseMode == ChatRespondNodes,
		CustomCSS: customCSS,
		// The page and the chat share this origin, so the visitor's session
		// cookie travels with a chat that requires a sign-in, and with no
		// other.
		Credentials: "same-origin",
	}
	data, err := scriptJSON(config)
	if err != nil {
		problem(w, http.StatusInternalServerError, "The chat could not be opened.")
		return
	}
	policy := handler.chatPagePolicy(nonce, binding, settings)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", policy)
	trustPolicy(w, policy)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A link a reply carries tells the site it opens nothing of this page.
	// The widget's own messages name their origin under any policy: fetch's
	// default cors mode sends the real Origin, which is what refuseChatOrigin
	// reads. same-origin rather than no-referrer is kept as harmless defence:
	// a no-cors fetch or a form post (which this page's form-action 'none'
	// already shuts) would send `Origin: null` under no-referrer, which a chat
	// whose allowed origins name other sites refuses.
	w.Header().Set("Referrer-Policy", "same-origin")
	// The page is per chat, and its nonce per response: a cached copy would
	// replay a nonce and could serve one chat's page as another's.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		// The headers a GET would get, and no document.
		return
	}
	_, _ = io.WriteString(w, renderChatPage(title, data, handler.instanceURL(ChatWidgetScriptPath), nonce))
}

// renderChatPage builds the hosted chat document. title is the author's text
// and is escaped; config is JSON already encoded for a script element; script
// is this instance's widget.
func renderChatPage(title string, config []byte, script, nonce string) string {
	var page strings.Builder
	page.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	page.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	page.WriteString("<title>" + html.EscapeString(title) + "</title>\n</head>\n<body>\n")
	page.WriteString("<main id=\"kilasflow-chat\"></main>\n")
	page.WriteString("<script type=\"application/json\" id=\"kilasflow-chat-config\">")
	page.Write(config)
	page.WriteString("</script>\n")
	page.WriteString("<script type=\"module\" nonce=\"" + html.EscapeString(nonce) + "\" src=\"" + html.EscapeString(script) + "\"></script>\n")
	page.WriteString("</body>\n</html>\n")
	return page.String()
}

// scriptJSON encodes a value for a script element's contents. encoding/json
// already writes <, > and & as \u escapes, and U+2028 and U+2029 too, so no
// author text can close the element or start a comment in it; this says so
// where the page depends on it, and checks it.
func scriptJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(true)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	encoded := bytes.TrimRight(buffer.Bytes(), "\n")
	if bytes.ContainsAny(encoded, "<>&") || bytes.Contains(encoded, []byte("\u2028")) || bytes.Contains(encoded, []byte("\u2029")) {
		return nil, errors.New("the chat configuration did not encode safely for a script element")
	}
	return encoded, nil
}

// chatPagePolicy is the hosted page's Content-Security-Policy.
//
// frame-ancestors follows the chat's allowed origins (originEntries), so a
// page that may call the chat may also frame it; `*`, or no list, lets any
// site frame an open chat, as n8n does. A chat that requires a KilasFlow
// sign-in is framed by this instance and by the origins listed by name, never
// by any site: framed, it acts with the visitor's session, which is what
// clickjacking needs. An entry that is not exactly an origin is left out
// rather than written, so the list cannot add a directive of its own to the
// policy.
//
// connect-src names the deployment's public origin beside the page's own,
// for a page reached at another address than the one it posts to. img-src
// is this origin and inline data only, so no image the author's CSS names
// reports a visitor to another host. require-trusted-types-for keeps every
// DOM sink that parses markup or script closed to plain strings, so the
// widget's own code cannot be turned into an injection by the text it
// renders.
func (handler *Handler) chatPagePolicy(nonce string, binding repository.WebhookBinding, settings chatSettings) string {
	connect := "'self'"
	if origin := originOf(handler.publicURL); origin != "" {
		connect += " " + origin
	}
	entries := originEntries(binding)
	anyOrigin := len(entries) == 0 || slices.Contains(entries, "*")
	ancestors := "'self'"
	switch {
	case anyOrigin && settings.authentication != ChatAuthUser:
		ancestors = "*"
	case !anyOrigin:
		for _, entry := range entries {
			if originOf(entry) == entry {
				ancestors += " " + entry
			}
		}
	}
	return "default-src 'none'; script-src 'nonce-" + nonce + "'; style-src 'unsafe-inline'; connect-src " + connect +
		"; img-src 'self' data: blob:; font-src 'self' data:; base-uri 'none'; form-action 'none'" +
		"; require-trusted-types-for 'script'; frame-ancestors " + ancestors
}

// originOf reduces an http(s) address to its origin, scheme://host[:port] in
// lower case, or "" when it names none a policy can carry.
func originOf(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := strings.ToLower(parsed.Host)
	for _, r := range host {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == ':' || r == '[' || r == ']') {
			return ""
		}
	}
	return scheme + "://" + host
}

// instanceURL is an address on this instance as a browser should use it:
// under server.public_url when the deployment names one, so a page behind a
// proxy that adds a path prefix names the right place, and relative to the
// page's own origin otherwise.
func (handler *Handler) instanceURL(path string) string {
	return handler.publicURL + path
}

// initialChatMessages reads the messages a hosted chat opens with: one per
// line, blank lines dropped.
func initialChatMessages(value any) []string {
	raw, _ := value.(string)
	messages := make([]string, 0, 2)
	for _, line := range strings.Split(raw, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			messages = append(messages, line)
		}
	}
	return messages
}

// chatNonce is a fresh script nonce: 128 random bits.
func chatNonce() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(random[:]), nil
}

// writeChatSignIn answers a person who opened a chat that requires a KilasFlow
// sign-in without being signed in: a page, under the hosted form pages'
// policy, that says so and leads to the sign-in page, which brings them back
// to this chat once they are in.
func (handler *Handler) writeChatSignIn(w http.ResponseWriter, r *http.Request) {
	login := handler.instanceURL("/login?next=" + url.QueryEscape(r.URL.Path))
	language := pageLanguage(r)
	var page strings.Builder
	openPage(&page, language, pageWord(language, "Sign in to chat"), "")
	page.WriteString("<p class=\"description\">" + html.EscapeString(pageWord(language,
		"This chat is open to people signed in to KilasFlow. Sign in and you are brought back to it.")) + "</p>\n")
	page.WriteString("<p><a href=\"" + html.EscapeString(login) + "\">" + html.EscapeString(pageWord(language, "Sign in to KilasFlow")) + "</a></p>\n")
	closePage(&page, "")
	writePage(w, http.StatusUnauthorized, []byte(page.String()))
}
