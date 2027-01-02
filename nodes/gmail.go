package nodes

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	netmail "net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	GmailExecutorID        = "core.gmail"
	GmailTriggerExecutorID = "core.gmailTrigger"
	GmailNodeType          = "kilasflow.gmail"
	GmailTriggerNodeType   = "kilasflow.gmailTrigger"
	GmailCredentialType    = "gmailOAuth2"
)

func gmailNode() node.Definition {
	return node.Definition{
		Type:           GmailNodeType,
		Version:        workflow.V(1),
		DisplayName:    "Gmail",
		Description:    "Gets, sends and replies to Gmail messages, with attachments, and manages threads, drafts and labels.",
		Category:       "Communication",
		Group:          []node.NodeGroup{node.GroupOutput},
		Icon:           &node.NodeIcon{Light: "builtin:mail"},
		IconColor:      "#ea4335",
		Subtitle:       "{{ $parameter.operation }}",
		Inputs:         mainInput(),
		Outputs:        mainOutput(),
		Credentials:    googleCredentials(GmailCredentialType),
		Parameters:     gmailParameters(),
		SharedSettings: settingsSince020("A search that finds nothing gives one empty item."),
		ExecutorID:     GmailExecutorID,
		WholeBatchFor:  gmailIsSendAndWait,
		Validate:       validateGmailConfiguration,
	}
}

// validateGmailConfiguration refuses a send-and-wait this node cannot run.
// Values an expression supplies are checked when the node runs.
func validateGmailConfiguration(n workflow.Node) error {
	if !gmailIsSendAndWait(n.Parameters) {
		return nil
	}
	return validateSendAndWaitForm(n.Parameters)
}

// validateSendAndWaitForm refuses the response settings a send and wait that
// also answers by a custom form cannot run. Values an expression supplies are
// checked when the node runs.
func validateSendAndWaitForm(parameters map[string]any) error {
	responseType, literal := parameters["responseType"].(string)
	if literal && responseType != "" {
		if err := webhook.SendAndWaitResponseTypeRefusal(responseType, true); err != nil {
			return fmt.Errorf("send and wait %w", err)
		}
		if responseType == webhook.SendAndWaitCustomForm {
			if err := validateGmailCustomForm(parameters); err != nil {
				return err
			}
		}
	}
	return webhook.ValidateSendAndWaitLimit(parameters)
}

// validateGmailCustomForm checks a custom form's fields as written; fields an
// expression supplies are checked when the node runs.
func validateGmailCustomForm(parameters map[string]any) error {
	switch define := parameters["defineForm"].(type) {
	case nil:
	case string:
		if define == formDefineJSON {
			raw := parameters["jsonOutput"]
			if raw == nil {
				return fmt.Errorf("a custom form defined using JSON needs its fields in jsonOutput")
			}
			if expression.IsExpression(raw) {
				return nil
			}
		} else if define != formDefineFields {
			return fmt.Errorf("the custom form's defineForm %q is not supported; use fields or json", define)
		}
	default:
		if expression.IsExpression(define) {
			return nil
		}
	}
	if textValue(parameters["defineForm"], formDefineFields) == formDefineFields && expression.IsExpression(parameters["formFields"]) {
		return nil
	}
	_, err := sendAndWaitCustomFormFields(parameters)
	return err
}

func gmailTrigger() node.Definition {
	return node.Definition{
		Type:        GmailTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "Gmail Trigger",
		Description: "Starts a workflow when a new email arrives in Gmail. Each email starts the workflow once, " +
			"with the whole message: simplified, or Gmail's own message when Simplify is off. " +
			"Drafts, and mail you send, do not start it.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:mail"},
		IconColor:   "#ea4335",
		Outputs:     mainOutput(),
		Credentials: googleCredentials(GmailCredentialType),
		Parameters: []node.PropertyDefinition{
			googleAuthentication(googleAuthAsUser),
			{
				Key: "simple", Label: "Simplify", Kind: node.PropertyBoolean, Default: true,
				Description: "On: the message's id, threadId, labels, headers, subject, text and html. " +
					"Off: the whole message as Gmail returns it, with its payload and every part.",
			},
			gmailMessageFieldsProperty(nil),
			{Key: "q", Label: "Search", Kind: node.PropertyString,
				Description: "Only mail this search finds, as in Gmail's own search box. With in:sent or in:drafts, the mail you send or draft starts the workflow too."},
			{Key: "filters", Label: "Filters", Kind: node.PropertyCollection, Fields: gmailFilterFields()},
			{Key: "options", Label: "Options", Kind: node.PropertyCollection, Fields: gmailDownloadFields(nil)},
			pollTimesProperty(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GmailTriggerExecutorID,
		ValidateNew:    validatePollTimes,
	}
}

// GmailExecutor runs Get / Get Many / Send.
type GmailExecutor struct {
	google *GoogleClient
}

// NewGmailExecutor builds the Gmail action node.
func NewGmailExecutor(policy safehttp.Policy) *GmailExecutor {
	return &GmailExecutor{google: NewGoogleClient(policy)}
}

func (executor *GmailExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if gmailIsSendAndWait(ir.Parameters) {
		return executor.sendAndWait(ctx, ir, input, request)
	}
	ir = withoutALimitOfNothing(ir)
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{}}
	}
	output := make([]workflow.Item, 0, len(items))
	var files engine.HeldFiles
	defer files.Release(ctx)
	var labels gmailLabelNames
	for index, item := range items {
		resolved, err := resolveGoogleIR(ir, item, input, request, index)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		if err := files.Hold(ctx, request.Binaries, gmailCopies, maxEmailAttachmentBytes,
			attachedFiles(item, gmailAttachmentProperties(gmailOptions(resolved))...)...); err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), fmt.Errorf("node %q: read the attachments: %w", ir.Name, err))
		}
		produced, err := executor.executeItem(ctx, resolved, item, request)
		if err != nil {
			return nil, engine.AtItem(ir.Name, request, index, len(items), err)
		}
		if err := labels.add(ctx, executor.google, resolved, request, produced); err != nil {
			return nil, err
		}
		output = append(output, produced...)
	}
	return workflow.NodeOutput{output}, nil
}

// gmailIsSendAndWait reports whether the node, as authored, sends and waits:
// that operation runs once for the node rather than once per item.
func gmailIsSendAndWait(parameters map[string]any) bool {
	resource := strings.ToLower(strings.TrimSpace(textValue(parameters["resource"], "message")))
	operation := strings.ToLower(strings.TrimSpace(textValue(parameters["operation"], "")))
	return resource == "message" && operation == gmailSendAndWait
}

func (executor *GmailExecutor) executeItem(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	resource := strings.ToLower(strings.TrimSpace(textValue(ir.Parameters["resource"], "message")))
	if resource == "" {
		resource = "message"
	}
	operation := strings.ToLower(strings.TrimSpace(textValue(ir.Parameters["operation"], "get")))
	if operation == "getmany" {
		operation = "getall"
	}
	switch resource {
	case "message":
		switch operation {
		case "get":
			return executor.get(ctx, ir, item, request)
		case "getall":
			return executor.list(ctx, ir, item, request)
		case "send":
			return executor.send(ctx, ir, item, request)
		case "reply":
			return executor.reply(ctx, ir, item, request, "")
		case "addlabels", "removelabels", "markasread", "markasunread":
			return executor.modify(ctx, ir, item, request, "messages", gmailMessageID(ir, item, request), operation)
		case "delete":
			return executor.remove(ctx, ir, item, request, "messages", gmailMessageID(ir, item, request))
		}
	case "thread":
		threadID := gmailThreadID(ir, item, request)
		switch operation {
		case "get":
			return executor.getThread(ctx, ir, item, request, threadID)
		case "getall":
			return executor.listThreads(ctx, ir, item, request)
		case "reply":
			if threadID == "" {
				return nil, fmt.Errorf("node %q: threadId is required", ir.Name)
			}
			return executor.reply(ctx, ir, item, request, threadID)
		case "addlabels", "removelabels":
			return executor.modify(ctx, ir, item, request, "threads", threadID, operation)
		case "trash", "untrash":
			return executor.trash(ctx, ir, item, request, threadID, operation)
		case "delete":
			return executor.remove(ctx, ir, item, request, "threads", threadID)
		}
	case "draft":
		switch operation {
		case "create":
			return executor.createDraft(ctx, ir, item, request)
		case "get":
			return executor.getDraft(ctx, ir, item, request, gmailMessageID(ir, item, request))
		case "getall":
			return executor.listDrafts(ctx, ir, item, request)
		case "delete":
			return executor.remove(ctx, ir, item, request, "drafts", gmailMessageID(ir, item, request))
		}
	case "label":
		switch operation {
		case "create":
			return executor.createLabel(ctx, ir, item, request)
		case "get":
			return executor.getLabel(ctx, ir, item, request)
		case "getall":
			return executor.listLabels(ctx, ir, item, request)
		case "delete":
			return executor.remove(ctx, ir, item, request, "labels", locatorValue(ir.Parameters["labelId"]))
		}
	default:
		return nil, fmt.Errorf("node %q: unsupported gmail resource %q", ir.Name, resource)
	}
	return nil, fmt.Errorf("node %q: unsupported gmail operation %q on %s", ir.Name, operation, resource)
}

func (executor *GmailExecutor) get(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	messageID := gmailMessageID(ir, item, request)
	if messageID == "" {
		return nil, fmt.Errorf("node %q: messageId is required", ir.Name)
	}
	raw, err := executor.fetchRawMessage(ctx, ir, request, messageID)
	if err != nil {
		return nil, err
	}
	produced, err := executor.messageItem(ctx, ir, request, raw, item)
	if err != nil {
		return nil, err
	}
	return []workflow.Item{produced}, nil
}

func (executor *GmailExecutor) list(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	if err := checkGmailFilterTimes(ir); err != nil {
		return nil, err
	}
	params := gmailListParams(ir, request)
	listed, err := executor.collect(ctx, ir, request, "/users/me/messages", params, "messages")
	if err != nil {
		return nil, err
	}
	items := make([]workflow.Item, 0, len(listed))
	for _, message := range listed {
		raw, err := executor.fetchRawMessage(ctx, ir, request, textValue(message["id"], ""))
		if err != nil {
			return nil, err
		}
		produced, err := executor.messageItem(ctx, ir, request, raw, item)
		if err != nil {
			return nil, err
		}
		items = append(items, produced)
	}
	if len(items) == 0 {
		return nothingFound(ir, item), nil
	}
	return items, nil
}

func (executor *GmailExecutor) send(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	fields := gmailItemFields(item, request)
	to := gmailAddressText(ir.Parameters["to"])
	if to == "" {
		to = gmailAddressText(fields["to"])
	}
	subject := strings.TrimSpace(textValue(ir.Parameters["subject"], textValue(fields["subject"], "")))
	body := textValue(ir.Parameters["message"], textValue(fields["message"], textValue(fields["text"], "")))
	if to == "" {
		return nil, fmt.Errorf("node %q: to is required to send", ir.Name)
	}
	outgoing, err := executor.composeMail(ctx, ir, item, request, to, subject, body)
	if err != nil {
		return nil, err
	}
	message, err := outgoing.request(ir, "", false)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, gmailAPIRoot+"/users/me/messages/send", nil, message, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

// gmailItemFields is what an unset recipient, subject, body or message id
// falls back to: the item's own fields, for a Gmail step fed by a previous
// node. Nothing when the node runs as an agent's tool form (the request
// carries the tool call's $fromAI arguments): that item is the agent's input,
// not mail fields addressed to this node, so a tool reads only what its author
// configured.
func gmailItemFields(item workflow.Item, request engine.Request) map[string]any {
	if request.FromAIArguments != nil {
		return nil
	}
	return item.JSON
}

func gmailSimple(parameters map[string]any) bool {
	raw, ok := parameters["simple"]
	if !ok || raw == nil {
		return true
	}
	if typed, isBool := raw.(bool); isBool {
		return typed
	}
	return boolValue(raw)
}

func simplifyGmailMessage(raw map[string]any) map[string]any {
	if raw == nil {
		return map[string]any{}
	}
	simplified := map[string]any{
		"id":           raw["id"],
		"threadId":     raw["threadId"],
		"labelIds":     raw["labelIds"],
		"snippet":      raw["snippet"],
		"historyId":    raw["historyId"],
		"sizeEstimate": raw["sizeEstimate"],
		"internalDate": raw["internalDate"],
	}
	payload, _ := raw["payload"].(map[string]any)
	headers := gmailHeaderMap(payload)
	simplified["headers"] = headers
	addGmailBodies(simplified, raw, payload, headers)
	return simplified
}

// addGmailBodies puts a message's subject and what it says into out.
func addGmailBodies(out, raw, payload, headers map[string]any) {
	if subject := strings.TrimSpace(textValue(headers["subject"], "")); subject != "" {
		out["subject"] = subject
	}
	text, htmlBody := gmailBodies(payload)
	if strings.TrimSpace(text) == "" {
		text = stripGmailHTML(htmlBody)
	}
	if strings.TrimSpace(text) == "" {
		text = strings.TrimSpace(textValue(raw["snippet"], ""))
	}
	out["text"] = text
	if htmlBody != "" {
		out["html"] = htmlBody
	}
}

// gmailFieldsDetailed is the choice of Message fields that an import from n8n
// makes.
const gmailFieldsDetailed = "detailed"

// gmailMessageFieldsProperty adds n8n's names for the parts of a mail. They are
// a choice, since a step after this one that takes every field of an item, such
// as an append to a sheet, would write them too.
func gmailMessageFieldsProperty(shown []node.VisibilityCondition) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "messageFields", Label: "Message fields", Kind: node.PropertyOptions, Default: "plain",
		Options: []node.PropertyOption{{Label: "Plain", Value: "plain"}, {Label: "With details", Value: gmailFieldsDetailed}},
		Description: "With details adds the parts of a mail under the names that n8n gives them. Simplify on: From, To, Cc, Bcc, Subject and labels. " +
			"Simplify off: from, to, cc, date, subject, text, html and headers, read out of the message.",
		VisibleWhen: shown,
	}
}

// shapeGmailMessage is a message as the node's Simplify and Message fields ask
// for it.
func shapeGmailMessage(raw, parameters map[string]any) map[string]any {
	detailed := parameters["messageFields"] == gmailFieldsDetailed
	if !gmailSimple(parameters) {
		if detailed {
			return wholeGmailMessage(raw)
		}
		return raw
	}
	simplified := simplifyGmailMessage(raw)
	if headers, _ := simplified["headers"].(map[string]any); detailed {
		for _, name := range []string{"From", "To", "Cc", "Bcc", "Subject"} {
			if value := textValue(headers[strings.ToLower(name)], ""); value != "" {
				simplified[name] = value
			}
		}
	}
	return simplified
}

// gmailLabelNames are the labels of a mailbox, which Gmail names apart from the
// messages that have them. A run asks for them once, when a message needs them.
type gmailLabelNames struct {
	asked bool
	list  []any
}

// add puts the labels of every simplified message beside their IDs, as n8n does.
func (names *gmailLabelNames) add(ctx context.Context, google *GoogleClient, ir workflow.IRNode, request engine.Request, items []workflow.Item) error {
	if ir.Parameters["messageFields"] != gmailFieldsDetailed || !gmailSimple(ir.Parameters) {
		return nil
	}
	messages := make([]map[string]any, 0, len(items))
	for _, item := range items {
		messages = append(messages, item.JSON)
		thread, _ := item.JSON["messages"].([]any)
		for _, message := range thread {
			if message, isMessage := message.(map[string]any); isMessage {
				messages = append(messages, message)
			}
		}
	}
	for _, message := range messages {
		ids := stringList(message["labelIds"])
		if len(ids) == 0 {
			continue
		}
		if !names.asked {
			var answer struct {
				Labels []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"labels"`
			}
			if err := google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/labels", nil, nil, &answer); err != nil {
				return err
			}
			names.asked = true
			for _, label := range answer.Labels {
				names.list = append(names.list, map[string]any{"id": label.ID, "name": label.Name})
			}
		}
		message["labels"] = slices.DeleteFunc(slices.Clone(names.list), func(label any) bool {
			return !slices.Contains(ids, mapValue(label)["id"].(string))
		})
	}
	return nil
}

// wholeGmailMessage is Gmail's own message with what it says beside it, under
// the names that n8n gives the parts of a mail: a payload is a tree of encoded
// parts, and an imported workflow reads from.value[0].address and text.
func wholeGmailMessage(raw map[string]any) map[string]any {
	payload, _ := raw["payload"].(map[string]any)
	if payload == nil {
		return raw
	}
	out := make(map[string]any, len(raw)+10)
	for key, value := range raw {
		out[key] = value
	}
	headers := gmailHeaderMap(payload)
	addGmailBodies(out, raw, payload, headers)
	paragraphs := strings.Split(strings.TrimSpace(strings.ReplaceAll(textValue(out["text"], ""), "\r\n", "\n")), "\n\n")
	for index, paragraph := range paragraphs {
		paragraphs[index] = "<p>" + strings.ReplaceAll(html.EscapeString(paragraph), "\n", "<br/>") + "</p>"
	}
	out["textAsHtml"] = strings.Join(paragraphs, "")
	for header, name := range map[string]string{"from": "from", "to": "to", "cc": "cc", "bcc": "bcc", "reply-to": "replyTo"} {
		if text := gmailUnfold(textValue(headers[header], "")); text != "" {
			out[name] = map[string]any{"value": gmailNamedAddresses(text), "text": text}
		}
	}
	if id := gmailUnfold(textValue(headers["message-id"], "")); id != "" {
		out["messageId"] = id
	}
	// Each header as the mail has it, name and all.
	lines := map[string]any{}
	list, _ := payload["headers"].([]any)
	for _, entry := range list {
		row := mapValue(entry)
		if name := strings.TrimSpace(textValue(row["name"], "")); name != "" {
			lines[strings.ToLower(name)] = name + ": " + textValue(row["value"], "")
		}
	}
	out["headers"] = lines
	if at, err := netmail.ParseDate(gmailUnfold(textValue(headers["date"], ""))); err == nil {
		out["date"] = at.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return out
}

// gmailNamedAddresses are the addresses of a header, each beside its name.
func gmailNamedAddresses(header string) []any {
	out := make([]any, 0, 1)
	for _, entry := range gmailAddressList(header) {
		name, address := "", entry
		if parsed, err := netmail.ParseAddress(entry); err == nil {
			name, address = parsed.Name, parsed.Address
		}
		out = append(out, map[string]any{"address": address, "name": name})
	}
	return out
}

func gmailHeaderMap(payload map[string]any) map[string]any {
	headers := map[string]any{}
	if payload == nil {
		return headers
	}
	list, _ := payload["headers"].([]any)
	for _, entry := range list {
		row, _ := entry.(map[string]any)
		name := strings.ToLower(strings.TrimSpace(textValue(row["name"], "")))
		if name == "" {
			continue
		}
		headers[name] = textValue(row["value"], "")
	}
	return headers
}

func gmailBodies(part map[string]any) (text, html string) {
	if part == nil {
		return "", ""
	}
	mime := strings.ToLower(strings.TrimSpace(textValue(part["mimeType"], "")))
	body, _ := part["body"].(map[string]any)
	decoded := decodeGmailBody(textValue(body["data"], ""))
	switch mime {
	case "text/plain":
		text = decoded
	case "text/html":
		html = decoded
	}
	parts, _ := part["parts"].([]any)
	for _, child := range parts {
		childPart, _ := child.(map[string]any)
		childText, childHTML := gmailBodies(childPart)
		if text == "" {
			text = childText
		}
		if html == "" {
			html = childHTML
		}
	}
	return text, html
}

func decodeGmailBody(data string) string {
	data = strings.TrimSpace(data)
	if data == "" {
		return ""
	}
	decoded, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(data)
	}
	if err != nil {
		return ""
	}
	return string(decoded)
}

var (
	gmailHTMLTag = regexp.MustCompile(`(?s)<[^>]*>`)
	// gmailHTMLHidden is what a mail's HTML holds that nobody reads.
	gmailHTMLHidden = regexp.MustCompile(`(?is)<!--.*?-->|<head\b.*?</head\s*>|<style\b.*?</style\s*>|<script\b.*?</script\s*>`)
)

func stripGmailHTML(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	stripped := gmailHTMLTag.ReplaceAllString(gmailHTMLHidden.ReplaceAllString(raw, " "), " ")
	stripped = html.UnescapeString(stripped)
	return strings.Join(strings.Fields(stripped), " ")
}

// gmailSearch reads a search the user wrote and closes a quote left open, which
// would make a part of the phrase of every term after it.
func gmailSearch(raw any) string {
	q := strings.TrimSpace(textValue(raw, ""))
	if strings.Count(q, `"`)%2 == 1 {
		q += `"`
	}
	return q
}

var gmailSenderGroup = regexp.MustCompile(`^(\{[^(){}"]*\}|"[^"]*")$`)

// gmailSender keeps the sender one part of the search. Gmail ends from: at the
// first space, so "me OR in:anywhere", which a sender taken from a form may be,
// would list the whole mailbox; inside parentheses it is all about the sender.
// One quoted name and one {a b} group, which is Gmail's "either", hold already.
func gmailSender(sender string) string {
	if !strings.ContainsAny(sender, " \t\r\n(){}\"") || gmailSenderGroup.MatchString(sender) {
		return sender
	}
	return "(" + strings.Join(strings.Fields(strings.NewReplacer("(", " ", ")", " ", "{", " ", "}", " ", `"`, " ").Replace(sender)), " ") + ")"
}

// gmailQuery is the search a list or a poll runs: Search, and every filter
// that is a search term. A date without an offset is read in location.
func gmailQuery(ir workflow.IRNode, location *time.Location) string {
	filters, _ := ir.Parameters["filters"].(map[string]any)
	parts := make([]string, 0, 4)
	if q := gmailSearch(ir.Parameters["q"]); q != "" {
		parts = append(parts, q)
	}
	if q := gmailSearch(textValue(filters["q"], textValue(filters["search"], ""))); q != "" {
		parts = append(parts, q)
	}
	if sender := strings.TrimSpace(textValue(filters["sender"], "")); sender != "" {
		parts = append(parts, "from:"+gmailSender(sender))
	}
	// A label's ID goes on the request's labelIds; a name is a search term, and
	// Gmail writes the spaces in one as dashes.
	_, names := gmailFilterLabels(filters)
	for _, name := range names {
		parts = append(parts, "label:"+strings.Join(strings.Fields(name), "-"))
	}
	if read := strings.ToLower(strings.TrimSpace(textValue(filters["readStatus"], ""))); read == "unread" {
		parts = append(parts, "is:unread")
	} else if read == "read" {
		parts = append(parts, "is:read")
	}
	if after, set, _ := gmailFilterTime(filters["receivedAfter"], location); set {
		parts = append(parts, fmt.Sprintf("after:%d", after))
	}
	if before, set, _ := gmailFilterTime(filters["receivedBefore"], location); set {
		parts = append(parts, fmt.Sprintf("before:%d", before))
	}
	return strings.Join(parts, " ")
}

// GmailTriggerExecutor emits the polled message the run started with, with
// its attachments as binary properties when the options ask for them.
type GmailTriggerExecutor struct {
	gmail *GmailExecutor
}

// NewGmailTriggerExecutor builds the Gmail trigger's executor.
func NewGmailTriggerExecutor(policy safehttp.Policy) GmailTriggerExecutor {
	return GmailTriggerExecutor{gmail: NewGmailExecutor(policy)}
}

func (executor GmailTriggerExecutor) Execute(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	item := request.Input
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	// Attachments are fetched here rather than by the poll: a poll queues
	// JSON, and only a run has a binary store to keep files in. A manual run
	// carries no polled message, so there is nothing to fetch.
	messageID := strings.TrimSpace(textValue(item.JSON["id"], ""))
	if options := gmailOptions(ir); boolValue(options["downloadAttachments"]) && messageID != "" && executor.gmail != nil {
		raw, err := executor.gmail.fetchRawMessage(ctx, ir, request, messageID)
		if err != nil {
			return nil, err
		}
		binaries, err := executor.gmail.downloadAttachments(ctx, ir, request, raw, options)
		if err != nil {
			return nil, err
		}
		if len(binaries) > 0 {
			merged := make(map[string]workflow.BinaryRef, len(item.Binary)+len(binaries))
			for key, reference := range item.Binary {
				merged[key] = reference
			}
			for key, reference := range binaries {
				merged[key] = reference
			}
			item.Binary = merged
		}
	}
	return workflow.NodeOutput{{item}}, nil
}

// GmailPoller lists new Gmail messages since the last leased cursor.
type GmailPoller struct {
	google *GoogleClient
}

// NewGmailPoller builds the Gmail trigger poll handler.
func NewGmailPoller(policy safehttp.Policy) *GmailPoller {
	return &GmailPoller{google: newGooglePollClient(policy)}
}

type gmailPollCursor struct {
	HistoryID string   `json:"historyId"`
	Seen      []string `json:"seen"`
	// At is when the mailbox was last read up to, in Unix seconds. It bounds
	// the search a trigger with filters makes, and the one that takes over from
	// history once Gmail has forgotten HistoryID, which it may after about a
	// week: a trigger that polls once a month gets there every time.
	At int64 `json:"at,omitempty"`
	// From and For say what Seen covers: every message since From, in Unix
	// seconds, that the filters For find. Reading further back, or with other
	// filters, would take old mail for new.
	From int64  `json:"from,omitempty"`
	For  string `json:"for,omitempty"`
	// Pending are the messages that search found and no poll has fetched yet,
	// oldest first.
	Pending []string `json:"pending,omitempty"`
}

const (
	// gmailPollBatch caps how many pending messages one tick fetches.
	gmailPollBatch = 100
	// gmailPollHistoryPages caps how many empty pages of history one tick reads.
	gmailPollHistoryPages = 10
	// gmailPollListPages caps a search at 10 pages of 500 messages.
	gmailPollListPages = 10
	// gmailPollSeen caps the memory of messages already emitted. A search keeps
	// all it found on top, because the next reads some of it again.
	gmailPollSeen = 200
	// gmailPollOverlap is read again by a search that starts at At, for mail
	// that Gmail dates before it arrives, or lets a search find later. Seen
	// keeps it from repeating.
	gmailPollOverlap = time.Hour
	// gmailPollBlindOverlap takes its place as long as Seen does not cover it.
	gmailPollBlindOverlap = 5 * time.Minute
)

// searchFrom is the moment the next search with these filters starts at, or 0
// when the cursor holds none.
func (cursor gmailPollCursor) searchFrom(filters string) int64 {
	if cursor.At == 0 {
		return 0
	}
	covered := cursor.From
	if covered == 0 || cursor.For != filters {
		covered = cursor.At - int64(gmailPollBlindOverlap/time.Second)
	}
	return max(covered, cursor.At-int64(gmailPollOverlap/time.Second))
}

// newestSeen forgets the oldest IDs beyond a limit.
func newestSeen(seen []string, limit int) []string {
	return seen[max(0, len(seen)-limit):]
}

func (cursor gmailPollCursor) encode() string {
	encoded, _ := json.Marshal(cursor)
	return string(encoded)
}

// gmailPollMoment is the tick's own time.
func gmailPollMoment(claim poller.Claim) int64 {
	if claim.Now.IsZero() {
		return time.Now().Unix()
	}
	return claim.Now.Unix()
}

func (pollerHandler *GmailPoller) Poll(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	items, next, err := pollerHandler.poll(ctx, claim)
	if err != nil {
		return items, next, err
	}
	var labels gmailLabelNames
	if err := labels.add(ctx, pollerHandler.google, irFromNode(claim.Node), claim.Request, items); err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	return items, next, nil
}

func (pollerHandler *GmailPoller) poll(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	ir := irFromNode(claim.Node)
	if strings.TrimSpace(claim.Cursor.Cursor) == "" {
		return pollerHandler.bootstrap(ctx, claim, ir)
	}
	var cursor gmailPollCursor
	_ = json.Unmarshal([]byte(claim.Cursor.Cursor), &cursor)
	if cursor.At == 0 && claim.Cursor.LastPollAt != nil {
		// A cursor from before At was kept.
		cursor.At = claim.Cursor.LastPollAt.Unix()
	}
	if now := gmailPollMoment(claim); cursor.At > now {
		// The clock was ahead at the last poll and has been set right since.
		cursor.At = now
		if cursor.From > now {
			cursor.From = 0
		}
	}
	if len(cursor.Pending) > 0 {
		return pollerHandler.pollPending(ctx, claim, ir, cursor)
	}
	if strings.TrimSpace(cursor.HistoryID) != "" && !gmailFiltered(ir) {
		items, next, err := pollerHandler.pollHistory(ctx, claim, ir, cursor)
		if err == nil {
			return items, next, nil
		}
		if !googleAPIStatus(err, 404) && !errors.Is(err, errGmailHistoryQuiet) {
			return nil, claim.Cursor.Cursor, err
		}
	}
	return pollerHandler.pollListed(ctx, claim, ir, cursor)
}

// gmailFiltered is true for a trigger that wants some of the mail and not all
// of it. Which that is only a search can say: history lists every new message,
// and a search term or a label's name means what Gmail makes of it.
func gmailFiltered(ir workflow.IRNode) bool {
	return gmailFilterKey(ir) != ""
}

// gmailFilterKey names what a trigger's filters ask for, empty without any.
func gmailFilterKey(ir workflow.IRNode) string {
	asked := url.Values{}
	filters, _ := ir.Parameters["filters"].(map[string]any)
	gmailLabelFilter(asked, filters)
	// Only to tell one set of filters from another, so any zone will do.
	if q := gmailQuery(ir, time.UTC); q != "" {
		asked.Set("q", q)
	}
	// With nothing else asked for, history has the spam too.
	if len(asked) > 0 && boolValue(filters["includeSpamTrash"]) {
		asked.Set("includeSpamTrash", "true")
	}
	return asked.Encode()
}

func (pollerHandler *GmailPoller) bootstrap(ctx context.Context, claim poller.Claim, ir workflow.IRNode) ([]workflow.Item, string, error) {
	// What the next search reads again is all that has to be known.
	from := gmailPollMoment(claim) - int64(gmailPollOverlap/time.Second)
	listed, err := pollerHandler.listMessages(ctx, claim, ir, from)
	if err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	nextSeen := make([]string, 0, len(listed))
	for _, message := range listed {
		nextSeen = append(nextSeen, message.ID)
	}
	next := gmailPollCursor{Seen: nextSeen, At: gmailPollMoment(claim), From: from, For: gmailFilterKey(ir)}
	if !gmailFiltered(ir) {
		next.HistoryID = pollerHandler.profileHistoryID(ctx, claim, ir)
	}
	return nil, next.encode(), nil
}

func (pollerHandler *GmailPoller) pollHistory(ctx context.Context, claim poller.Claim, ir workflow.IRNode, cursor gmailPollCursor) ([]workflow.Item, string, error) {
	payload, err := pollerHandler.historyPage(ctx, claim, ir, cursor.HistoryID)
	if err != nil {
		return nil, "", err
	}
	seen := map[string]struct{}{}
	for _, id := range cursor.Seen {
		seen[id] = struct{}{}
	}
	items := make([]workflow.Item, 0)
	nextSeen := append([]string{}, cursor.Seen...)
	history, _ := payload["history"].([]any)
	for _, entry := range history {
		row, _ := entry.(map[string]any)
		added, _ := row["messagesAdded"].([]any)
		for _, addedEntry := range added {
			addedRow, _ := addedEntry.(map[string]any)
			message, _ := addedRow["message"].(map[string]any)
			id := strings.TrimSpace(textValue(message["id"], ""))
			if id == "" {
				continue
			}
			if _, already := seen[id]; already {
				continue
			}
			produced, found, err := pollerHandler.messageItem(ctx, claim, ir, id)
			if err != nil {
				return nil, "", err
			}
			if found {
				items = append(items, produced)
			}
			nextSeen = append(nextSeen, id)
			seen[id] = struct{}{}
		}
	}
	next := gmailPollCursor{
		HistoryID: strings.TrimSpace(textValue(payload["historyId"], cursor.HistoryID)),
		Seen:      newestSeen(nextSeen, gmailPollSeen), At: gmailPollMoment(claim),
	}
	// The answer's historyId is the mailbox's newest, past the pages not read
	// yet. Going on from the last record that was read is what keeps them.
	if textValue(payload["nextPageToken"], "") != "" {
		next.HistoryID, next.At = gmailLastRecord(history), cursor.At
		claim.LeaveBacklog()
	}
	return items, next.encode(), nil
}

// errGmailHistoryQuiet says that many pages of history held no records, so
// there is no record to go on from.
var errGmailHistoryQuiet = errors.New("gmail history: only empty pages")

// historyPage reads the first page of history after an ID that has records, or
// the last page. Only a missing page token says that a page is the last: one
// without records can have others behind it.
func (pollerHandler *GmailPoller) historyPage(ctx context.Context, claim poller.Claim, ir workflow.IRNode, after string) (map[string]any, error) {
	params := url.Values{}
	params.Set("startHistoryId", after)
	params.Add("historyTypes", "messageAdded")
	for range gmailPollHistoryPages {
		contents, _, err := pollerHandler.google.do(ctx, claim.Request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/history", params, nil)
		if err != nil {
			return nil, err
		}
		var payload map[string]any
		if len(bytes.TrimSpace(contents)) > 0 {
			if err := json.Unmarshal(contents, &payload); err != nil {
				return nil, fmt.Errorf("node %q: decode google json: %w", ir.Name, err)
			}
		}
		token := textValue(payload["nextPageToken"], "")
		if records, _ := payload["history"].([]any); token == "" || gmailLastRecord(records) != "" {
			return payload, nil
		}
		params.Set("pageToken", token)
	}
	return nil, errGmailHistoryQuiet
}

// gmailLastRecord is the ID of the last of a page's history records.
func gmailLastRecord(records []any) string {
	last := ""
	for _, record := range records {
		row, _ := record.(map[string]any)
		last = strings.TrimSpace(textValue(row["id"], last))
	}
	return last
}

// pollListed finds new mail by searching for it since the last poll: when the
// trigger has filters, or when there is no history to read, because Gmail no
// longer knows the stored ID, never gave one, or answers with one empty page
// after another. It starts a fresh history ID first, so what arrives during the
// search is not lost. A trigger with filters keeps none: were they removed, it
// would bring back the mail they had left out.
func (pollerHandler *GmailPoller) pollListed(ctx context.Context, claim poller.Claim, ir workflow.IRNode, cursor gmailPollCursor) ([]workflow.Item, string, error) {
	if gmailFiltered(ir) {
		cursor.HistoryID = ""
	} else if historyID := pollerHandler.profileHistoryID(ctx, claim, ir); historyID != "" {
		cursor.HistoryID = historyID
	}
	from := cursor.searchFrom(gmailFilterKey(ir))
	listed, err := pollerHandler.listMessages(ctx, claim, ir, from)
	if err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	cursor.At, cursor.From, cursor.For = gmailPollMoment(claim), from, gmailFilterKey(ir)
	seen := map[string]bool{}
	for _, id := range cursor.Seen {
		seen[id] = true
	}
	// Gmail lists the newest first, and one message on two pages when others
	// arrive in between.
	found, foundIDs := map[string]bool{}, make([]string, 0, len(listed))
	for _, message := range slices.Backward(listed) {
		if found[message.ID] {
			continue
		}
		found[message.ID], foundIDs = true, append(foundIDs, message.ID)
		if !seen[message.ID] {
			cursor.Pending = append(cursor.Pending, message.ID)
		}
	}
	// The next search can find all of these again, so none of them is forgotten,
	// however many. Of the others, which a filter may let back in, the newest stay.
	others := slices.DeleteFunc(cursor.Seen, func(id string) bool { return found[id] })
	cursor.Seen = append(newestSeen(others, gmailPollSeen), foundIDs...)
	return pollerHandler.pollPending(ctx, claim, ir, cursor)
}

// pollPending fetches the next of the messages a search found, which counts them
// as seen already.
func (pollerHandler *GmailPoller) pollPending(ctx context.Context, claim poller.Claim, ir workflow.IRNode, cursor gmailPollCursor) ([]workflow.Item, string, error) {
	batch := cursor.Pending[:min(len(cursor.Pending), gmailPollBatch)]
	cursor.Pending = cursor.Pending[len(batch):]
	items := make([]workflow.Item, 0, len(batch))
	for _, id := range batch {
		produced, found, err := pollerHandler.messageItem(ctx, claim, ir, id)
		if err != nil {
			return nil, claim.Cursor.Cursor, err
		}
		if found {
			items = append(items, produced)
		}
	}
	if len(cursor.Pending) > 0 {
		claim.LeaveBacklog()
	}
	return items, cursor.encode(), nil
}

// messageItem fetches one new message whole and shapes it as the Gmail
// node's Get does: simplified by default, Gmail's own message when simple is
// off. A message deleted between the listing and the fetch reports not found
// and is skipped, as is one of the mailbox's own, or spam nobody asked for; any
// other failure fails the tick, which keeps its cursor so the next tick tries again.
func (pollerHandler *GmailPoller) messageItem(ctx context.Context, claim poller.Claim, ir workflow.IRNode, id string) (workflow.Item, bool, error) {
	fetcher := GmailExecutor{google: pollerHandler.google}
	raw, err := fetcher.fetchRawMessage(ctx, ir, claim.Request, id)
	if err != nil {
		if googleAPIStatus(err, 404) {
			return workflow.Item{}, false, nil
		}
		return workflow.Item{}, false, err
	}
	if gmailOwnMail(ir, raw) || gmailLeftOut(ir, raw) {
		return workflow.Item{}, false, nil
	}
	return workflow.Item{JSON: shapeGmailMessage(raw, ir.Parameters)}, true, nil
}

// gmailLeftOut is true for spam and trash in a trigger that takes every new mail
// and has "Include spam and trash" off. Its history lists them, where a search,
// which is how a trigger with other filters reads, leaves them out by itself.
func gmailLeftOut(ir workflow.IRNode, raw map[string]any) bool {
	filters, _ := ir.Parameters["filters"].(map[string]any)
	if gmailFiltered(ir) || boolValue(filters["includeSpamTrash"]) {
		return false
	}
	labels := stringList(raw["labelIds"])
	return slices.Contains(labels, "SPAM") || slices.Contains(labels, "TRASH")
}

// gmailOwnMail is true for a draft, for mail set to go out later, and for a message
// this mailbox sent, unless the trigger's filters ask for them. A new message is one of these as much as one
// that arrives: a workflow that answers every new mail would answer its own answer
// at the next poll, and that one at the next. Mail somebody sends to themselves is
// in the inbox as well, and counts as arrived.
//
// So does mail addressed to its own sender that a rule has filed out of the inbox.
func gmailOwnMail(ir workflow.IRNode, raw map[string]any) bool {
	filters, _ := ir.Parameters["filters"].(map[string]any)
	labels, search := stringList(raw["labelIds"]), gmailQuery(ir, time.UTC)
	ids, _ := gmailFilterLabels(filters)
	if slices.Contains(labels, "SCHEDULED") {
		return !gmailAsksForScheduled.MatchString(search)
	}
	if slices.Contains(labels, "DRAFT") {
		return !slices.Contains(ids, "DRAFT") && !boolValue(filters["includeDrafts"]) && !gmailAsksForDrafts.MatchString(search)
	}
	if !slices.Contains(labels, "SENT") || slices.Contains(labels, "INBOX") || slices.Contains(ids, "SENT") || gmailAsksForSent.MatchString(search) {
		return false
	}
	payload, _ := raw["payload"].(map[string]any)
	headers := gmailHeaderMap(payload)
	addresses := func(header string) []string {
		found := make([]string, 0, 1)
		for _, entry := range gmailAddressList(textValue(headers[header], "")) {
			if parsed, err := netmail.ParseAddress(entry); err == nil {
				entry = parsed.Address
			}
			found = append(found, strings.ToLower(entry))
		}
		return found
	}
	senders := addresses("from")
	return !slices.ContainsFunc(append(addresses("to"), addresses("cc")...), func(recipient string) bool {
		return slices.Contains(senders, recipient)
	})
}

// A search term, and not one with a minus in front, which leaves out what it names.
const (
	gmailTerm    = `(?i)(^|[\s({])`
	gmailTermEnd = `($|[\s)}"])`
)

var (
	gmailAsksForSent   = regexp.MustCompile(gmailTerm + `((in|is|label):["(]*sent|from:["(]*me)` + gmailTermEnd)
	gmailAsksForDrafts = regexp.MustCompile(gmailTerm + `(in|is|label):["(]*drafts?` + gmailTermEnd)
	// Mail set to go out later: a search finds it by this name.
	gmailAsksForScheduled = regexp.MustCompile(gmailTerm + `(in|is|label):["(]*scheduled` + gmailTermEnd)
)

type gmailListedMessage struct {
	ID       string
	ThreadID string
}

// listMessages lists the newest messages the trigger's filters match: the last
// 25, or everything from a moment on when one is given.
func (pollerHandler *GmailPoller) listMessages(ctx context.Context, claim poller.Claim, ir workflow.IRNode, from int64) ([]gmailListedMessage, error) {
	params := url.Values{}
	location, _, err := workflowLocation("", textValue(claim.Document.Settings["timezone"], ""))
	if err != nil {
		location = time.UTC
	}
	q, limit := gmailQuery(ir, location), 25
	if from > 0 {
		// The bound comes first, where nothing the user wrote can reach it.
		after := fmt.Sprintf("after:%d", from)
		if !gmailAsksForScheduled.MatchString(q) {
			after += " -in:scheduled"
		}
		if q != "" {
			after += " (" + q + ")"
		}
		q, limit = after, 500
	}
	if q != "" {
		params.Set("q", q)
	}
	filters, _ := ir.Parameters["filters"].(map[string]any)
	gmailLabelFilter(params, filters)
	if boolValue(filters["includeSpamTrash"]) {
		params.Set("includeSpamTrash", "true")
	}
	params.Set("maxResults", strconv.Itoa(limit))
	out := make([]gmailListedMessage, 0)
	for range gmailPollListPages {
		var listed struct {
			Messages []struct {
				ID       string `json:"id"`
				ThreadID string `json:"threadId"`
			} `json:"messages"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := pollerHandler.google.json(ctx, claim.Request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/messages", params, nil, &listed); err != nil {
			return nil, err
		}
		for _, message := range listed.Messages {
			out = append(out, gmailListedMessage{ID: message.ID, ThreadID: message.ThreadID})
		}
		if from == 0 || listed.NextPageToken == "" {
			break
		}
		params.Set("pageToken", listed.NextPageToken)
	}
	return out, nil
}

func (pollerHandler *GmailPoller) profileHistoryID(ctx context.Context, claim poller.Claim, ir workflow.IRNode) string {
	var profile map[string]any
	if err := pollerHandler.google.json(ctx, claim.Request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/profile", nil, nil, &profile); err != nil {
		return ""
	}
	return strings.TrimSpace(textValue(profile["historyId"], ""))
}

func googleAPIStatus(err error, status int) bool {
	var refusal *GoogleAPIError
	return errors.As(err, &refusal) && refusal.Status == status
}
