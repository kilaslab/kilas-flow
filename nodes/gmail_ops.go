package nodes

import (
	"context"
	"encoding/base64"
	"fmt"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// gmailDefaultLimit is how many results a Get Many returns when the node sets
// neither a limit nor Return All. It is what the message list always returned.
const gmailDefaultLimit = 50

// gmailListCap is the most a Get Many returns, Return All included, so a list
// never reads a whole mailbox (each message listed is one more call to read
// it). A var so a test can lower it.
var gmailListCap = 5000

// gmailPageSize is the most Gmail's list calls return in one page.
const gmailPageSize = 500

// gmailFullScopeHint is added to a 403 from a permanent delete: Gmail refuses
// one to a token without the full mail scope, and the credential's default
// scope is gmail.modify, so the bare status would not say what to change.
const gmailFullScopeHint = "; deleting permanently needs the https://mail.google.com/ scope on the Gmail credential " +
	"(its default, gmail.modify, can trash but not delete): add that scope and connect again, or trash the thread instead"

// gmailReplyHeaders are the headers a reply reads from the message it answers.
var gmailReplyHeaders = []string{"Message-ID", "References", "Subject", "From", "Reply-To", "To", "Cc"}

// --- Messages -----------------------------------------------------------------

func (executor *GmailExecutor) message(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, operation string) ([]workflow.Item, error) {
	messageID := locatorValue(ir.Parameters["messageId"])
	if messageID == "" && operation != "delete" {
		// A Get, Reply, Mark or label step fed by a trigger or a list acts on
		// the message it was handed. Delete never guesses: it needs the id
		// written on the node.
		messageID = locatorValue(gmailItemFields(item, request)["id"])
	}
	if messageID == "" {
		return nil, fmt.Errorf("node %q: messageId is required to %s a message", ir.Name, gmailOperationVerb(operation))
	}
	path := gmailAPIRoot + "/users/me/messages/" + url.PathEscape(messageID)
	switch operation {
	case "reply":
		original, err := executor.replyHeaders(ctx, ir, request, messageID)
		if err != nil {
			return nil, err
		}
		return executor.reply(ctx, ir, item, request, original)
	case "delete":
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodDelete, path, nil, nil, nil); err != nil {
			return nil, gmailDeleteError(err)
		}
		return []workflow.Item{{JSON: map[string]any{"id": messageID, "success": true}, Paired: item.Paired}}, nil
	case "markAsRead":
		return executor.modify(ctx, ir, item, request, path+"/modify", nil, []string{"UNREAD"})
	case "markAsUnread":
		return executor.modify(ctx, ir, item, request, path+"/modify", []string{"UNREAD"}, nil)
	case "addLabels", "removeLabels":
		labels, err := gmailLabelIDs(ir)
		if err != nil {
			return nil, err
		}
		if operation == "addLabels" {
			return executor.modify(ctx, ir, item, request, path+"/modify", labels, nil)
		}
		return executor.modify(ctx, ir, item, request, path+"/modify", nil, labels)
	default:
		return nil, fmt.Errorf("node %q: unsupported gmail operation %q on message", ir.Name, operation)
	}
}

// modify adds and removes labels on a message or a thread. Only the list that
// has entries is sent.
func (executor *GmailExecutor) modify(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, path string, add, remove []string) ([]workflow.Item, error) {
	body := map[string]any{}
	if len(add) > 0 {
		body["addLabelIds"] = add
	}
	if len(remove) > 0 {
		body["removeLabelIds"] = remove
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, path, nil, body, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: gmailPayload(payload), Paired: item.Paired}}, nil
}

// gmailOriginal is what a reply needs of the message it answers.
type gmailOriginal struct {
	id, threadID string
	headers      map[string]any
	labels       []string
}

func (original gmailOriginal) header(name string) string {
	return strings.TrimSpace(textValue(original.headers[strings.ToLower(name)], ""))
}

func (original gmailOriginal) hasLabel(label string) bool {
	for _, candidate := range original.labels {
		if candidate == label {
			return true
		}
	}
	return false
}

// sentByMailbox reports a message this mailbox sent: Gmail labels every one
// SENT, and its From is the mailbox's own address when that is known.
func (original gmailOriginal) sentByMailbox(self string) bool {
	if original.hasLabel("SENT") {
		return true
	}
	if self == "" {
		return false
	}
	from, err := gmailAddresses(original.header("From"))
	if err != nil {
		return false
	}
	for _, address := range from {
		if strings.EqualFold(address, self) {
			return true
		}
	}
	return false
}

func gmailOriginalFrom(message map[string]any) gmailOriginal {
	payload, _ := message["payload"].(map[string]any)
	return gmailOriginal{
		id:       textValue(message["id"], ""),
		threadID: textValue(message["threadId"], ""),
		headers:  gmailHeaderMap(payload),
		labels:   gmailSplitList(message["labelIds"]),
	}
}

func gmailMetadataQuery() url.Values {
	query := url.Values{}
	query.Set("format", "metadata")
	for _, name := range gmailReplyHeaders {
		query.Add("metadataHeaders", name)
	}
	return query
}

func (executor *GmailExecutor) replyHeaders(ctx context.Context, ir workflow.IRNode, request engine.Request, messageID string) (gmailOriginal, error) {
	var message map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet,
		gmailAPIRoot+"/users/me/messages/"+url.PathEscape(messageID), gmailMetadataQuery(), nil, &message); err != nil {
		return gmailOriginal{}, err
	}
	return gmailOriginalFrom(message), nil
}

// reply answers a message in its own thread. The subject is the original's
// with "Re: " in front unless it already starts with it, In-Reply-To and
// References point at the original's Message-ID, and the send names the
// original's thread, which is what Gmail threads a reply by. A reply to anyone
// but the sender alone reads the mailbox's own address, to leave it out.
func (executor *GmailExecutor) reply(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, original gmailOriginal) ([]workflow.Item, error) {
	options, err := gmailReplyOptionsOf(ir)
	if err != nil {
		return nil, err
	}
	self := ""
	if !options.senderOnly {
		address, err := executor.ownAddress(ctx, ir, request)
		if err != nil {
			return nil, err
		}
		self = address
	}
	to, cc, err := gmailReplyRecipients(original, self, options)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if len(to) == 0 {
		return nil, fmt.Errorf("node %q: the message being answered leaves nobody to reply to", ir.Name)
	}
	if extra := gmailAddressParameter(ir.Parameters["cc"]); extra != "" {
		cc = append(cc, extra)
	}
	subject := gmailReplySubject(original.header("Subject"))
	messageHeader, references := gmailThreadingHeaders(original)
	raw, err := gmailRawMail(ir, gmailMail{
		To: strings.Join(to, ", "), Cc: strings.Join(cc, ", "), Bcc: gmailAddressParameter(ir.Parameters["bcc"]),
		Subject: subject, InReplyTo: messageHeader, References: references,
		HTML: gmailHTML(ir.Parameters), Body: textValue(ir.Parameters["message"], ""),
	})
	if err != nil {
		return nil, err
	}
	body := map[string]any{"raw": raw}
	if original.threadID != "" {
		body["threadId"] = original.threadID
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, gmailAPIRoot+"/users/me/messages/send", nil, body, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: gmailPayload(payload), Paired: item.Paired}}, nil
}

// gmailReplySubject is the original's subject with "Re: " in front, unless it
// already starts with it.
func gmailReplySubject(subject string) string {
	subject = strings.TrimSpace(subject)
	if strings.HasPrefix(strings.ToLower(subject), "re:") {
		return subject
	}
	return strings.TrimSpace("Re: " + subject)
}

// gmailThreadingHeaders are the In-Reply-To and References of an answer to
// original: its Message-ID, and its own References with that added.
func gmailThreadingHeaders(original gmailOriginal) (inReplyTo, references string) {
	inReplyTo = original.header("Message-ID")
	references = strings.TrimSpace(strings.Join(strings.Fields(original.header("References")+" "+inReplyTo), " "))
	return inReplyTo, references
}

// gmailReplyOptions are the choices that decide who a reply goes to.
type gmailReplyOptions struct {
	// senderOnly answers just the sender; recipientsOnly everyone but them.
	senderOnly, recipientsOnly bool
	// copyCc keeps the original's CC recipients on the reply's CC.
	copyCc bool
	// useReplyTo answers the original's Reply-To, when it has one, rather
	// than its From.
	useReplyTo bool
}

// gmailReplyOptionsOf reads the reply options. Copying the CC recipients and
// answering Reply-To are on unless the node turns them off (an n8n import
// does, to match the n8n version it came from).
func gmailReplyOptionsOf(ir workflow.IRNode) (gmailReplyOptions, error) {
	options := gmailReplyOptions{
		senderOnly:     gmailFlag(ir.Parameters["replyToSenderOnly"]),
		recipientsOnly: gmailFlag(ir.Parameters["replyToRecipientsOnly"]),
		copyCc:         gmailFlagOr(ir.Parameters["replyCopyCc"], true),
		useReplyTo:     gmailFlagOr(ir.Parameters["replyUseReplyTo"], true),
	}
	if options.senderOnly && options.recipientsOnly {
		return options, fmt.Errorf("node %q: %s", ir.Name, gmailBothReplyScopesMessage)
	}
	return options, nil
}

// gmailBothReplyScopesMessage refuses a reply that is to go to the sender only
// and to everyone but the sender at once.
const gmailBothReplyScopesMessage = "Reply to Sender Only and Reply to Recipients Only are both on, and a reply can " +
	"answer only one of the two: turn one of them off"

func (executor *GmailExecutor) ownAddress(ctx context.Context, ir workflow.IRNode, request engine.Request) (string, error) {
	var profile map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/profile", nil, nil, &profile); err != nil {
		return "", err
	}
	return strings.ToLower(strings.TrimSpace(textValue(profile["emailAddress"], ""))), nil
}

// gmailReplyRecipients works out who a reply goes to. The sender is the
// original's Reply-To when it has one and the options answer it, or its From.
// Sender only answers just them, unless the original is the mailbox's own
// mail, when it answers that mail's recipients instead. Otherwise the
// original's To recipients join the sender on To and, when the options copy
// them, its CC recipients stay on CC, with the mailbox's own address left out;
// recipients only leaves the sender out as well. Addresses are written bare,
// each once.
func gmailReplyRecipients(original gmailOriginal, self string, options gmailReplyOptions) (to, cc []string, err error) {
	var sender []string
	if options.useReplyTo {
		if sender, err = gmailHeaderAddresses(original, "Reply-To"); err != nil {
			return nil, nil, err
		}
	}
	if len(sender) == 0 {
		if sender, err = gmailHeaderAddresses(original, "From"); err != nil {
			return nil, nil, err
		}
	}
	seen := map[string]bool{}
	if self != "" {
		seen[strings.ToLower(self)] = true
	}
	take := func(list []string) []string {
		kept := make([]string, 0, len(list))
		for _, address := range list {
			key := strings.ToLower(address)
			if seen[key] {
				continue
			}
			seen[key] = true
			kept = append(kept, address)
		}
		return kept
	}
	if options.senderOnly && !original.sentByMailbox(self) {
		return sender, nil, nil
	}
	originalTo, err := gmailHeaderAddresses(original, "To")
	if err != nil {
		return nil, nil, err
	}
	if options.senderOnly {
		// Answering the sender of the mailbox's own mail would reach only the
		// mailbox; its recipients are who the answer is for.
		if recipients := take(originalTo); len(recipients) > 0 {
			return recipients, nil, nil
		}
		return sender, nil, nil
	}
	if options.recipientsOnly {
		for _, address := range sender {
			seen[strings.ToLower(address)] = true
		}
	} else {
		to = take(sender)
	}
	to = append(to, take(originalTo)...)
	if options.copyCc {
		originalCc, err := gmailHeaderAddresses(original, "Cc")
		if err != nil {
			return nil, nil, err
		}
		cc = take(originalCc)
	}
	if len(to) == 0 && len(cc) > 0 {
		to, cc = cc, nil
	}
	if len(to) == 0 && !options.recipientsOnly {
		// A message the mailbox sent to itself: answering it reaches itself.
		to = sender
	}
	return to, cc, nil
}

// gmailHeaderAddresses reads one address header of the original, naming the
// header when it holds no address at all.
func gmailHeaderAddresses(original gmailOriginal, name string) ([]string, error) {
	addresses, err := gmailAddresses(original.header(name))
	if err != nil {
		return nil, fmt.Errorf("the %s header of the message being answered: %w", name, err)
	}
	return addresses, nil
}

// gmailAddresses reads an address header into bare addresses. A header that
// does not parse as a list as a whole is read entry by entry, keeping the
// entries that are addresses; one with no address at all is an error, so a
// reply is never sent to whatever text the header held.
func gmailAddresses(header string) ([]string, error) {
	header = strings.TrimSpace(header)
	if header == "" {
		return nil, nil
	}
	if parsed, err := mail.ParseAddressList(header); err == nil {
		out := make([]string, 0, len(parsed))
		for _, address := range parsed {
			if address.Address != "" {
				out = append(out, address.Address)
			}
		}
		return out, nil
	}
	out := make([]string, 0, 2)
	for _, part := range gmailSplitAddressList(header) {
		if parsed, err := mail.ParseAddress(part); err == nil && parsed.Address != "" {
			out = append(out, parsed.Address)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%q holds no address that can be read", header)
	}
	return out, nil
}

// gmailSplitAddressList splits an address list on the commas between its
// entries: not those inside a quoted name, an angle-bracketed address or a
// comment.
func gmailSplitAddressList(header string) []string {
	var parts []string
	var current strings.Builder
	quoted, escaped := false, false
	angle, comment := 0, 0
	for _, r := range header {
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			escaped = true
		case quoted:
			quoted = r != '"'
		case r == '"':
			quoted = true
		case r == '(':
			comment++
		case r == ')' && comment > 0:
			comment--
		case r == '<':
			angle++
		case r == '>' && angle > 0:
			angle--
		case r == ',' && angle == 0 && comment == 0:
			if part := strings.TrimSpace(current.String()); part != "" {
				parts = append(parts, part)
			}
			current.Reset()
			continue
		}
		current.WriteRune(r)
	}
	if part := strings.TrimSpace(current.String()); part != "" {
		parts = append(parts, part)
	}
	return parts
}

// --- Drafts -------------------------------------------------------------------

func (executor *GmailExecutor) draft(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, operation string) ([]workflow.Item, error) {
	root := gmailAPIRoot + "/users/me/drafts"
	switch operation {
	case "create":
		draft := gmailMail{
			To: gmailAddressParameter(ir.Parameters["to"]), Cc: gmailAddressParameter(ir.Parameters["cc"]),
			Bcc: gmailAddressParameter(ir.Parameters["bcc"]), Subject: strings.TrimSpace(textValue(ir.Parameters["subject"], "")),
			HTML: gmailHTML(ir.Parameters), Body: textValue(ir.Parameters["message"], ""),
		}
		threadID := locatorValue(ir.Parameters["draftThreadId"])
		if threadID != "" {
			// Gmail files a draft in a thread only when its headers answer a
			// message there, so the draft answers the thread's last message.
			if err := executor.threadDraftHeaders(ctx, ir, request, threadID, &draft); err != nil {
				return nil, err
			}
		}
		raw, err := gmailRawMail(ir, draft)
		if err != nil {
			return nil, err
		}
		message := map[string]any{"raw": raw}
		if threadID != "" {
			message["threadId"] = threadID
		}
		var payload map[string]any
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, root, nil, map[string]any{"message": message}, &payload); err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: gmailPayload(payload), Paired: item.Paired}}, nil
	case "get", "delete":
		draftID := locatorValue(ir.Parameters["draftId"])
		if draftID == "" {
			return nil, fmt.Errorf("node %q: draftId is required to %s a draft", ir.Name, gmailOperationVerb(operation))
		}
		if operation == "delete" {
			if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodDelete, root+"/"+url.PathEscape(draftID), nil, nil, nil); err != nil {
				return nil, err
			}
			return []workflow.Item{{JSON: map[string]any{"id": draftID, "success": true}, Paired: item.Paired}}, nil
		}
		payload, err := executor.fetchDraft(ctx, ir, request, draftID)
		if err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
	case "getAll":
		limit, all := gmailLimit(ir.Parameters)
		params := url.Values{}
		if gmailDraftsIncludeSpamTrash(ir.Parameters) {
			params.Set("includeSpamTrash", "true")
		}
		listed, err := executor.listPages(ctx, ir, request, root, params, "drafts", limit, all)
		if err != nil {
			return nil, err
		}
		items := make([]workflow.Item, 0, len(listed))
		for _, entry := range listed {
			payload, err := executor.fetchDraft(ctx, ir, request, textValue(entry["id"], ""))
			if err != nil {
				return nil, err
			}
			items = append(items, workflow.Item{JSON: payload, Paired: item.Paired})
		}
		return gmailItemsOrEmpty(items, item), nil
	default:
		return nil, fmt.Errorf("node %q: unsupported gmail operation %q on draft", ir.Name, operation)
	}
}

// threadDraftHeaders points a draft filed in a thread at the thread's last
// message that is not a draft, as a reply's headers do, and gives it that
// message's subject with "Re: " when the draft has none. A thread holding
// only drafts leaves the draft as it is.
func (executor *GmailExecutor) threadDraftHeaders(ctx context.Context, ir workflow.IRNode, request engine.Request, threadID string, draft *gmailMail) error {
	var thread map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet,
		gmailAPIRoot+"/users/me/threads/"+url.PathEscape(threadID), gmailMetadataQuery(), nil, &thread); err != nil {
		return err
	}
	raw, _ := thread["messages"].([]any)
	sent := gmailThreadSentMessages(raw, threadID)
	if len(sent) == 0 {
		return nil
	}
	last := sent[len(sent)-1]
	draft.InReplyTo, draft.References = gmailThreadingHeaders(last)
	if draft.Subject == "" {
		draft.Subject = gmailReplySubject(last.header("Subject"))
	}
	return nil
}

// gmailDraftsIncludeSpamTrash reads whether a draft list counts drafts in spam
// and trash: the node's own setting, or the filters' one an n8n version 1
// import wrote.
func gmailDraftsIncludeSpamTrash(parameters map[string]any) bool {
	if value, present := parameters["includeSpamTrash"]; present && value != nil {
		return gmailFlag(value)
	}
	filters, _ := parameters["filters"].(map[string]any)
	return gmailFlag(filters["includeSpamTrash"])
}

// fetchDraft reads one draft. Simplified, it is the draft's message as Get
// returns one, under the draft's id, with the message's own id as messageId.
func (executor *GmailExecutor) fetchDraft(ctx context.Context, ir workflow.IRNode, request engine.Request, draftID string) (map[string]any, error) {
	query := url.Values{}
	query.Set("format", "full")
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/drafts/"+url.PathEscape(draftID), query, nil, &payload); err != nil {
		return nil, err
	}
	if !gmailSimple(ir.Parameters) {
		return gmailPayload(payload), nil
	}
	message, _ := payload["message"].(map[string]any)
	simplified := simplifyGmailMessage(message)
	simplified["messageId"] = simplified["id"]
	simplified["id"] = payload["id"]
	return simplified, nil
}

// --- Labels -------------------------------------------------------------------

var gmailLabelVisibilities = map[string][]string{
	"labelListVisibility":   {"labelShow", "labelShowIfUnread", "labelHide"},
	"messageListVisibility": {"show", "hide"},
}

func (executor *GmailExecutor) label(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, operation string) ([]workflow.Item, error) {
	root := gmailAPIRoot + "/users/me/labels"
	switch operation {
	case "create":
		name := strings.TrimSpace(textValue(ir.Parameters["name"], ""))
		if name == "" {
			return nil, fmt.Errorf("node %q: name is required to create a label", ir.Name)
		}
		body := map[string]any{"name": name}
		for _, key := range []string{"labelListVisibility", "messageListVisibility"} {
			value := strings.TrimSpace(textValue(ir.Parameters[key], ""))
			if value == "" {
				continue
			}
			if !gmailOneOf(value, gmailLabelVisibilities[key]) {
				return nil, fmt.Errorf("node %q: %s is %q; it is one of %s", ir.Name, key, value, strings.Join(gmailLabelVisibilities[key], ", "))
			}
			body[key] = value
		}
		var payload map[string]any
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, root, nil, body, &payload); err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: gmailPayload(payload), Paired: item.Paired}}, nil
	case "get", "delete":
		labelID := locatorValue(ir.Parameters["labelId"])
		if labelID == "" {
			return nil, fmt.Errorf("node %q: labelId is required to %s a label", ir.Name, gmailOperationVerb(operation))
		}
		path := root + "/" + url.PathEscape(labelID)
		if operation == "delete" {
			if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodDelete, path, nil, nil, nil); err != nil {
				return nil, err
			}
			return []workflow.Item{{JSON: map[string]any{"id": labelID, "success": true}, Paired: item.Paired}}, nil
		}
		var payload map[string]any
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, path, nil, nil, &payload); err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: gmailPayload(payload), Paired: item.Paired}}, nil
	case "getAll":
		// Gmail lists every label in one answer, with no pages.
		var listed struct {
			Labels []map[string]any `json:"labels"`
		}
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, root, nil, nil, &listed); err != nil {
			return nil, err
		}
		limit, all := gmailLimit(ir.Parameters)
		if all || limit > gmailListCap {
			limit = gmailListCap
		}
		labels := listed.Labels
		if len(labels) > limit {
			labels = labels[:limit]
		}
		items := make([]workflow.Item, 0, len(labels))
		for _, label := range labels {
			items = append(items, workflow.Item{JSON: gmailPayload(label), Paired: item.Paired})
		}
		return gmailItemsOrEmpty(items, item), nil
	default:
		return nil, fmt.Errorf("node %q: unsupported gmail operation %q on label", ir.Name, operation)
	}
}

// --- Threads ------------------------------------------------------------------

func (executor *GmailExecutor) thread(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, operation string) ([]workflow.Item, error) {
	root := gmailAPIRoot + "/users/me/threads"
	if operation == "getAll" {
		params, err := gmailListParams(ir)
		if err != nil {
			return nil, err
		}
		limit, all := gmailLimit(ir.Parameters)
		listed, err := executor.listPages(ctx, ir, request, root, params, "threads", limit, all)
		if err != nil {
			return nil, err
		}
		items := make([]workflow.Item, 0, len(listed))
		for _, entry := range listed {
			items = append(items, workflow.Item{JSON: entry, Paired: item.Paired})
		}
		return gmailItemsOrEmpty(items, item), nil
	}
	threadID := locatorValue(ir.Parameters["threadId"])
	if threadID == "" && operation != "delete" {
		threadID = locatorValue(gmailItemFields(item, request)["threadId"])
	}
	if threadID == "" {
		return nil, fmt.Errorf("node %q: threadId is required to %s a thread", ir.Name, gmailOperationVerb(operation))
	}
	path := root + "/" + url.PathEscape(threadID)
	switch operation {
	case "get":
		return executor.getThread(ctx, ir, item, request, path)
	case "reply":
		options, err := gmailReplyOptionsOf(ir)
		if err != nil {
			return nil, err
		}
		var thread map[string]any
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, path, gmailMetadataQuery(), nil, &thread); err != nil {
			return nil, err
		}
		original, err := gmailThreadMessage(ir, thread, threadID, locatorValue(ir.Parameters["replyToMessageId"]), options.senderOnly)
		if err != nil {
			return nil, err
		}
		return executor.reply(ctx, ir, item, request, original)
	case "delete":
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodDelete, path, nil, nil, nil); err != nil {
			return nil, gmailDeleteError(err)
		}
		return []workflow.Item{{JSON: map[string]any{"id": threadID, "success": true}, Paired: item.Paired}}, nil
	case "trash", "untrash":
		var payload map[string]any
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, path+"/"+operation, nil, nil, &payload); err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: gmailPayload(payload), Paired: item.Paired}}, nil
	case "addLabels", "removeLabels":
		labels, err := gmailLabelIDs(ir)
		if err != nil {
			return nil, err
		}
		if operation == "addLabels" {
			return executor.modify(ctx, ir, item, request, path+"/modify", labels, nil)
		}
		return executor.modify(ctx, ir, item, request, path+"/modify", nil, labels)
	default:
		return nil, fmt.Errorf("node %q: unsupported gmail operation %q on thread", ir.Name, operation)
	}
}

// getThread reads a thread. Return Only Messages makes each of its messages an
// item of its own; otherwise the thread is one item holding them.
func (executor *GmailExecutor) getThread(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, path string) ([]workflow.Item, error) {
	query := url.Values{}
	query.Set("format", "full")
	var thread map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, path, query, nil, &thread); err != nil {
		return nil, err
	}
	thread = gmailPayload(thread)
	raw, _ := thread["messages"].([]any)
	messages := make([]any, 0, len(raw))
	for _, entry := range raw {
		message, _ := entry.(map[string]any)
		if gmailSimple(ir.Parameters) {
			messages = append(messages, simplifyGmailMessage(message))
		} else {
			messages = append(messages, message)
		}
	}
	onlyMessages := true
	if value, present := ir.Parameters["returnOnlyMessages"]; present && value != nil {
		onlyMessages = gmailFlag(value)
	}
	if !onlyMessages {
		thread["messages"] = messages
		return []workflow.Item{{JSON: thread, Paired: item.Paired}}, nil
	}
	items := make([]workflow.Item, 0, len(messages))
	for _, message := range messages {
		payload, _ := message.(map[string]any)
		items = append(items, workflow.Item{JSON: gmailPayload(payload), Paired: item.Paired})
	}
	return gmailItemsOrEmpty(items, item), nil
}

// gmailThreadMessage picks the message a thread reply answers: the one named,
// which has to be in the thread, or the thread's last message that is not a
// draft. A reply to the sender only skips back past the mailbox's own mail
// (Gmail labels it SENT) to the latest message somebody else sent, and answers
// the last one's recipients when the mailbox sent them all.
func gmailThreadMessage(ir workflow.IRNode, thread map[string]any, threadID, messageID string, senderOnly bool) (gmailOriginal, error) {
	raw, _ := thread["messages"].([]any)
	if len(raw) == 0 {
		return gmailOriginal{}, fmt.Errorf("node %q: thread %q has no messages to reply to", ir.Name, threadID)
	}
	inThread := func(message map[string]any) gmailOriginal {
		original := gmailOriginalFrom(message)
		if original.threadID == "" {
			original.threadID = threadID
		}
		return original
	}
	if messageID != "" {
		for _, entry := range raw {
			message, _ := entry.(map[string]any)
			if textValue(message["id"], "") == messageID {
				return inThread(message), nil
			}
		}
		return gmailOriginal{}, fmt.Errorf("node %q: message %q is not in thread %q", ir.Name, messageID, threadID)
	}
	sent := gmailThreadSentMessages(raw, threadID)
	if len(sent) == 0 {
		return gmailOriginal{}, fmt.Errorf("node %q: thread %q holds only drafts, so there is no message to reply to", ir.Name, threadID)
	}
	if senderOnly {
		for index := len(sent) - 1; index >= 0; index-- {
			if !sent[index].sentByMailbox("") {
				return sent[index], nil
			}
		}
	}
	return sent[len(sent)-1], nil
}

// gmailThreadSentMessages are a thread's messages that are not drafts, in the
// thread's order. A draft is not part of the conversation yet: answering it
// would thread the reply under mail nobody has received.
func gmailThreadSentMessages(raw []any, threadID string) []gmailOriginal {
	out := make([]gmailOriginal, 0, len(raw))
	for _, entry := range raw {
		message, _ := entry.(map[string]any)
		original := gmailOriginalFrom(message)
		if original.hasLabel("DRAFT") {
			continue
		}
		if original.threadID == "" {
			original.threadID = threadID
		}
		out = append(out, original)
	}
	return out
}

// --- Lists --------------------------------------------------------------------

// listPages reads a Gmail list call page by page until it has limit entries,
// or every entry when all is set, and never more than gmailListCap. key names
// the list in each page.
func (executor *GmailExecutor) listPages(ctx context.Context, ir workflow.IRNode, request engine.Request, path string, base url.Values, key string, limit int, all bool) ([]map[string]any, error) {
	if all || limit > gmailListCap {
		limit = gmailListCap
	}
	collected := make([]map[string]any, 0)
	token := ""
	for {
		size := gmailPageSize
		remaining := limit - len(collected)
		if remaining <= 0 {
			break
		}
		if remaining < size {
			size = remaining
		}
		params := url.Values{}
		for name, values := range base {
			params[name] = append([]string(nil), values...)
		}
		params.Set("maxResults", strconv.Itoa(size))
		if token != "" {
			params.Set("pageToken", token)
		}
		var page map[string]any
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, path, params, nil, &page); err != nil {
			return nil, err
		}
		entries, _ := page[key].([]any)
		for _, entry := range entries {
			if len(collected) >= limit {
				break
			}
			if row, ok := entry.(map[string]any); ok {
				collected = append(collected, row)
			}
		}
		next := strings.TrimSpace(textValue(page["nextPageToken"], ""))
		if next == "" || next == token || len(entries) == 0 {
			break
		}
		token = next
	}
	return collected, nil
}

// gmailLimit reads Return All and Limit. With neither set a list returns
// gmailDefaultLimit entries. Either way a list stops at gmailListCap.
func gmailLimit(parameters map[string]any) (limit int, all bool) {
	if gmailFlag(parameters["returnAll"]) {
		return 0, true
	}
	limit = gmailDefaultLimit
	switch typed := parameters["limit"].(type) {
	case string:
		if parsed, err := strconv.Atoi(strings.TrimSpace(typed)); err == nil && parsed > 0 {
			limit = parsed
		}
	default:
		if parsed := int(numberValue(typed)); parsed > 0 {
			limit = parsed
		}
	}
	return limit, false
}

// gmailListParams is the query of a message or thread list: the search (the
// node's own Search, or the filters' search terms when it has none), the
// filters' label IDs, and whether spam and trash count.
func gmailListParams(ir workflow.IRNode) (url.Values, error) {
	params := url.Values{}
	filters, _ := ir.Parameters["filters"].(map[string]any)
	query := strings.TrimSpace(textValue(ir.Parameters["q"], ""))
	if query == "" && filters != nil {
		parts := make([]string, 0, 6)
		if q := strings.TrimSpace(textValue(filters["q"], textValue(filters["search"], ""))); q != "" {
			parts = append(parts, q)
		}
		if sender := strings.TrimSpace(textValue(filters["sender"], "")); sender != "" {
			parts = append(parts, "from:"+sender)
		}
		if label := strings.TrimSpace(textValue(filters["label"], "")); label != "" {
			// A label by name, as the trigger's filters write it.
			parts = append(parts, "label:"+label)
		}
		switch strings.ToLower(strings.TrimSpace(textValue(filters["readStatus"], ""))) {
		case "unread":
			parts = append(parts, "is:unread")
		case "read":
			parts = append(parts, "is:read")
		}
		for _, bound := range []struct{ key, operator string }{{"receivedAfter", "after:"}, {"receivedBefore", "before:"}} {
			raw := strings.TrimSpace(textValue(filters[bound.key], ""))
			if raw == "" {
				continue
			}
			when, err := gmailFilterTime(raw)
			if err != nil {
				return nil, fmt.Errorf("node %q: filters.%s %q is not a date or time", ir.Name, bound.key, raw)
			}
			parts = append(parts, bound.operator+strconv.FormatInt(when.Unix(), 10))
		}
		query = strings.Join(parts, " ")
	}
	if query != "" {
		params.Set("q", query)
	}
	if filters != nil {
		// Label IDs, one or several, as text or a list, are Gmail's labelIds
		// whether or not a search is set.
		for _, label := range gmailSplitList(filters["labelIds"]) {
			params.Add("labelIds", label)
		}
		if gmailFlag(filters["includeSpamTrash"]) {
			params.Set("includeSpamTrash", "true")
		}
	}
	return params, nil
}

func gmailDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// gmailFilterTime reads a Received After or Before value: an RFC 3339 time,
// a date and time without a zone (read as UTC), a date, or Unix seconds.
func gmailFilterTime(raw string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed, nil
		}
	}
	if gmailDigits(raw) {
		seconds, err := strconv.ParseInt(raw, 10, 64)
		if err == nil {
			return time.Unix(seconds, 0), nil
		}
	}
	return time.Time{}, fmt.Errorf("not a time")
}

// --- Mail ---------------------------------------------------------------------

// gmailMail is a message the node writes: its headers and one body.
type gmailMail struct {
	To, Cc, Bcc, Subject  string
	InReplyTo, References string
	HTML                  bool
	Body                  string
}

// gmailRawMail writes a message in the base64url form Gmail's send and draft
// calls take. The header block is built by hand, so a line break in any header
// value would start a header of the caller's choosing (a Bcc to somebody
// else); such a value is refused. Values can come from a webhook, a model or
// the message being answered.
func gmailRawMail(ir workflow.IRNode, message gmailMail) (string, error) {
	headers := []struct{ name, key, value string }{
		{"To", "to", message.To},
		{"Cc", "cc", message.Cc},
		{"Bcc", "bcc", message.Bcc},
		{"Subject", "subject", message.Subject},
		{"In-Reply-To", "In-Reply-To", message.InReplyTo},
		{"References", "References", message.References},
	}
	var builder strings.Builder
	for _, header := range headers {
		if strings.ContainsAny(header.value, "\r\n") {
			return "", fmt.Errorf("node %q: %s contains a line break, which would start another mail header", ir.Name, header.key)
		}
		// The subject is always written, empty or not, as the send always
		// wrote it; the others only when they have a value.
		if header.value == "" && header.name != "Subject" {
			continue
		}
		value := header.value
		if header.name == "Subject" {
			value = gmailEncodedSubject(value)
		}
		builder.WriteString(header.name + ": " + value + "\r\n")
	}
	contentType := "text/plain"
	if message.HTML {
		contentType = "text/html"
	}
	// The body is declared as MIME (RFC 2045 asks every MIME message to say
	// so), which is also what lets a reader decode an encoded subject.
	builder.WriteString("MIME-Version: 1.0\r\nContent-Type: " + contentType + "; charset=utf-8\r\n\r\n" + message.Body)
	return base64.RawURLEncoding.EncodeToString([]byte(builder.String())), nil
}

// gmailEncodedSubject writes a subject with characters beyond ASCII as RFC
// 2047 encoded words, which is the only form a header may carry them in. An
// ASCII subject is written as it is.
func gmailEncodedSubject(subject string) string {
	for _, r := range subject {
		if r >= utf8.RuneSelf {
			return mime.QEncoding.Encode("utf-8", subject)
		}
	}
	return subject
}

func gmailHTML(parameters map[string]any) bool {
	return strings.EqualFold(strings.TrimSpace(textValue(parameters["emailType"], "")), "html")
}

// gmailAddressParameter reads a recipient field: text, or a list joined with
// commas.
func gmailAddressParameter(value any) string {
	if _, isText := value.(string); isText || value == nil {
		return strings.TrimSpace(textValue(value, ""))
	}
	return strings.Join(gmailSplitList(value), ", ")
}

// gmailLabelIDs reads Label IDs: text separated by commas, or a list (an
// expression's), each entry of which may itself hold several.
func gmailLabelIDs(ir workflow.IRNode) ([]string, error) {
	labels := gmailSplitList(ir.Parameters["labelIds"])
	if len(labels) == 0 {
		return nil, fmt.Errorf("node %q: labelIds is required: name at least one label ID", ir.Name)
	}
	return labels, nil
}

func gmailSplitList(value any) []string {
	var entries []string
	switch typed := value.(type) {
	case nil:
		return nil
	case string:
		entries = []string{typed}
	case []string:
		entries = typed
	case []any:
		for _, entry := range typed {
			entries = append(entries, textValue(entry, ""))
		}
	default:
		entries = []string{textValue(typed, "")}
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		for _, part := range strings.Split(entry, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// gmailFlagOr reads a boolean parameter, fallback when it is unset or is not
// a boolean.
func gmailFlagOr(value any, fallback bool) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		if parsed, err := strconv.ParseBool(strings.TrimSpace(typed)); err == nil {
			return parsed
		}
	}
	return fallback
}

// gmailFlag reads a boolean parameter that may have been written as text.
func gmailFlag(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(typed))
		return err == nil && parsed
	default:
		return false
	}
}

func gmailOneOf(value string, allowed []string) bool {
	for _, candidate := range allowed {
		if candidate == value {
			return true
		}
	}
	return false
}

func gmailOperationVerb(operation string) string {
	switch operation {
	case "markAsRead":
		return "mark as read"
	case "markAsUnread":
		return "mark as unread"
	case "addLabels":
		return "add labels to"
	case "removeLabels":
		return "remove labels from"
	default:
		return operation
	}
}

// gmailPayload is never nil, so an empty answer is still an item.
func gmailPayload(payload map[string]any) map[string]any {
	if payload == nil {
		return map[string]any{}
	}
	return payload
}

// gmailItemsOrEmpty keeps the node's rule for a list that finds nothing: one
// empty item, as the message list has always returned.
func gmailItemsOrEmpty(items []workflow.Item, item workflow.Item) []workflow.Item {
	if len(items) == 0 {
		return []workflow.Item{{JSON: map[string]any{}, Paired: item.Paired}}
	}
	return items
}

func gmailDeleteError(err error) error {
	if googleAPIStatus(err, http.StatusForbidden) {
		return fmt.Errorf("%w%s", err, gmailFullScopeHint)
	}
	return err
}
