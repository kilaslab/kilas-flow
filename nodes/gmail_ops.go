package nodes

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// gmailDefaultLimit is how many results a Get Many returns when the node sets
// neither a limit nor Return All. It is what the message list always returned.
const gmailDefaultLimit = 50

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
}

func (original gmailOriginal) header(name string) string {
	return strings.TrimSpace(textValue(original.headers[strings.ToLower(name)], ""))
}

func gmailOriginalFrom(message map[string]any) gmailOriginal {
	payload, _ := message["payload"].(map[string]any)
	return gmailOriginal{
		id:       textValue(message["id"], ""),
		threadID: textValue(message["threadId"], ""),
		headers:  gmailHeaderMap(payload),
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
// original's thread, which is what Gmail threads a reply by.
func (executor *GmailExecutor) reply(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, original gmailOriginal) ([]workflow.Item, error) {
	senderOnly := gmailFlag(ir.Parameters["replyToSenderOnly"])
	recipientsOnly := gmailFlag(ir.Parameters["replyToRecipientsOnly"])
	self := ""
	if !senderOnly {
		address, err := executor.ownAddress(ctx, ir, request)
		if err != nil {
			return nil, err
		}
		self = address
	}
	to, cc := gmailReplyRecipients(original, self, senderOnly, recipientsOnly)
	if len(to) == 0 {
		return nil, fmt.Errorf("node %q: the message being answered leaves nobody to reply to", ir.Name)
	}
	if extra := gmailAddressParameter(ir.Parameters["cc"]); extra != "" {
		cc = append(cc, extra)
	}
	subject := original.header("Subject")
	if !strings.HasPrefix(strings.ToLower(subject), "re:") {
		subject = strings.TrimSpace("Re: " + subject)
	}
	messageHeader := original.header("Message-ID")
	references := strings.TrimSpace(strings.Join(strings.Fields(original.header("References")+" "+messageHeader), " "))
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

func (executor *GmailExecutor) ownAddress(ctx context.Context, ir workflow.IRNode, request engine.Request) (string, error) {
	var profile map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/profile", nil, nil, &profile); err != nil {
		return "", err
	}
	return strings.ToLower(strings.TrimSpace(textValue(profile["emailAddress"], ""))), nil
}

// gmailReplyRecipients works out who a reply goes to. The sender is the
// original's Reply-To, or its From when it has none. Sender only answers just
// them; otherwise the original's To recipients join the sender on To and its
// CC recipients stay on CC, with the mailbox's own address left out, and
// recipients only leaves the sender out as well. Addresses are written bare,
// each once.
func gmailReplyRecipients(original gmailOriginal, self string, senderOnly, recipientsOnly bool) (to, cc []string) {
	sender := gmailAddresses(original.header("Reply-To"))
	if len(sender) == 0 {
		sender = gmailAddresses(original.header("From"))
	}
	if senderOnly {
		return sender, nil
	}
	seen := map[string]bool{}
	if self != "" {
		seen[self] = true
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
	if recipientsOnly {
		for _, address := range sender {
			seen[strings.ToLower(address)] = true
		}
	} else {
		to = take(sender)
	}
	to = append(to, take(gmailAddresses(original.header("To")))...)
	cc = take(gmailAddresses(original.header("Cc")))
	if len(to) == 0 && len(cc) > 0 {
		to, cc = cc, nil
	}
	if len(to) == 0 && !recipientsOnly {
		// A message the mailbox sent to itself: answering it reaches itself.
		to = sender
	}
	return to, cc
}

// gmailAddresses reads an address header into bare addresses. A header that
// does not parse as a list is split on its commas.
func gmailAddresses(header string) []string {
	header = strings.TrimSpace(header)
	if header == "" {
		return nil
	}
	if parsed, err := mail.ParseAddressList(header); err == nil {
		out := make([]string, 0, len(parsed))
		for _, address := range parsed {
			if address.Address != "" {
				out = append(out, address.Address)
			}
		}
		return out
	}
	out := make([]string, 0, 2)
	for _, part := range strings.Split(header, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// --- Drafts -------------------------------------------------------------------

func (executor *GmailExecutor) draft(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, operation string) ([]workflow.Item, error) {
	root := gmailAPIRoot + "/users/me/drafts"
	switch operation {
	case "create":
		raw, err := gmailRawMail(ir, gmailMail{
			To: gmailAddressParameter(ir.Parameters["to"]), Cc: gmailAddressParameter(ir.Parameters["cc"]),
			Bcc: gmailAddressParameter(ir.Parameters["bcc"]), Subject: strings.TrimSpace(textValue(ir.Parameters["subject"], "")),
			HTML: gmailHTML(ir.Parameters), Body: textValue(ir.Parameters["message"], ""),
		})
		if err != nil {
			return nil, err
		}
		message := map[string]any{"raw": raw}
		if threadID := locatorValue(ir.Parameters["draftThreadId"]); threadID != "" {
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
		listed, err := executor.listPages(ctx, ir, request, root, url.Values{}, "drafts", limit, all)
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
		labels := listed.Labels
		if !all && len(labels) > limit {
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
		var thread map[string]any
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, path, gmailMetadataQuery(), nil, &thread); err != nil {
			return nil, err
		}
		original, err := gmailThreadMessage(ir, thread, threadID, locatorValue(ir.Parameters["replyToMessageId"]))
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
// which has to be in the thread, or the thread's last.
func gmailThreadMessage(ir workflow.IRNode, thread map[string]any, threadID, messageID string) (gmailOriginal, error) {
	raw, _ := thread["messages"].([]any)
	if len(raw) == 0 {
		return gmailOriginal{}, fmt.Errorf("node %q: thread %q has no messages to reply to", ir.Name, threadID)
	}
	if messageID == "" {
		message, _ := raw[len(raw)-1].(map[string]any)
		original := gmailOriginalFrom(message)
		if original.threadID == "" {
			original.threadID = threadID
		}
		return original, nil
	}
	for _, entry := range raw {
		message, _ := entry.(map[string]any)
		if textValue(message["id"], "") == messageID {
			original := gmailOriginalFrom(message)
			if original.threadID == "" {
				original.threadID = threadID
			}
			return original, nil
		}
	}
	return gmailOriginal{}, fmt.Errorf("node %q: message %q is not in thread %q", ir.Name, messageID, threadID)
}

// --- Lists --------------------------------------------------------------------

// listPages reads a Gmail list call page by page until it has limit entries,
// or every entry when all is set. key names the list in each page.
func (executor *GmailExecutor) listPages(ctx context.Context, ir workflow.IRNode, request engine.Request, path string, base url.Values, key string, limit int, all bool) ([]map[string]any, error) {
	collected := make([]map[string]any, 0)
	token := ""
	for {
		size := gmailPageSize
		if !all {
			remaining := limit - len(collected)
			if remaining <= 0 {
				break
			}
			if remaining < size {
				size = remaining
			}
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
			if !all && len(collected) >= limit {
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
// gmailDefaultLimit entries.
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
// filters' label IDs when they are a list, and whether spam and trash count.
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
		if label, isText := filters["labelIds"].(string); isText && strings.TrimSpace(label) != "" && !strings.Contains(label, ",") {
			// One label written as text was always a search term, which
			// takes a label's name as well as its id.
			parts = append(parts, "label:"+strings.TrimSpace(label))
		} else if label := strings.TrimSpace(textValue(filters["label"], "")); label != "" {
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
		labels := filters["labelIds"]
		if text, isText := labels.(string); !isText || strings.Contains(text, ",") {
			for _, label := range gmailSplitList(labels) {
				params.Add("labelIds", label)
			}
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
		builder.WriteString(header.name + ": " + header.value + "\r\n")
	}
	contentType := "text/plain"
	if message.HTML {
		contentType = "text/html"
	}
	builder.WriteString("Content-Type: " + contentType + "; charset=utf-8\r\n\r\n" + message.Body)
	return base64.RawURLEncoding.EncodeToString([]byte(builder.String())), nil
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
