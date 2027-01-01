package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/toomany"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// outlookGraphRoot is Microsoft Graph's v1.0 API. Every request the node
	// sends is under it: paths are built from escaped segments, and a next
	// page link is followed only when it points back under it.
	outlookGraphRoot = "https://graph.microsoft.com/v1.0"
	// outlookPageSize is how many results a listing asks for at a time.
	outlookPageSize = 100
	// outlookMaxPages bounds one listing, so a mailbox that keeps answering
	// with another page cannot hold a run forever.
	outlookMaxPages = 100
	// outlookMaxAttachmentBytes is what one message's attachments may come to
	// when they are sent inside the request that creates or sends it. Graph
	// refuses a request over 4 MB, and base64 makes the files a third larger.
	outlookMaxAttachmentBytes = 3 << 20
	// outlookSkippedAttachments is the key an item names the attachments
	// that were not downloaded under, because they are not files.
	outlookSkippedAttachments = "skippedAttachments"
	// outlookSimpleSelect is what the simplified output reads.
	outlookSimpleSelect = "id,conversationId,subject,bodyPreview,from,toRecipients,categories,hasAttachments"
)

// outlookFolderInURL is the folder ID in an Outlook on the web link.
var outlookFolderInURL = regexp.MustCompile(`^https://outlook\.office365\.com/mail/([A-Za-z0-9%]+)(?:[/?#]|$)`)

// MicrosoftOutlookExecutor runs the Microsoft Outlook node. Every request goes
// through the instance's egress policy, to Microsoft Graph, carrying the
// credential's token only within the credential's host scope.
type MicrosoftOutlookExecutor struct {
	policy safehttp.Policy
	root   *url.URL
	// client follows a read's redirects within the policy and the
	// credential's scope; stopping never follows one, so a write answered
	// with a redirect is not repeated as a read that changes nothing.
	client   *http.Client
	stopping *http.Client
}

// NewMicrosoftOutlookExecutor builds the Outlook node over the egress policy.
func NewMicrosoftOutlookExecutor(policy safehttp.Policy) *MicrosoftOutlookExecutor {
	return newMicrosoftOutlookExecutor(policy, outlookGraphRoot)
}

func newMicrosoftOutlookExecutor(policy safehttp.Policy, root string) *MicrosoftOutlookExecutor {
	parsed, err := url.Parse(strings.TrimRight(root, "/"))
	if err != nil {
		panic(fmt.Sprintf("microsoft outlook: graph root %q: %v", root, err))
	}
	client := safehttp.NewClient(policy)
	stopping := *client
	stopping.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &MicrosoftOutlookExecutor{policy: policy, root: parsed, client: client, stopping: &stopping}
}

// outlookRateLimitWaits bound how often a call Graph refuses with a 429 is sent
// again, after the wait Graph asks for.
var outlookRateLimitWaits = make([]time.Duration, 3)

// outlookMailbox is the mailbox one item's requests address: the signed-in
// user's own (/me), or the shared mailbox the credential names.
type outlookMailbox struct {
	base       string
	credential engine.Credential
}

func (executor *MicrosoftOutlookExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		produced, err := executor.runItem(ctx, resolved, item, request)
		if err != nil {
			return nil, err
		}
		for index := range produced {
			produced[index].Paired = item.Paired
		}
		return produced, nil
	})
}

func outlookOne(answer map[string]any) []workflow.Item {
	return []workflow.Item{{JSON: answer}}
}

func outlookSuccess() []workflow.Item {
	return outlookOne(map[string]any{"success": true})
}

// runItem performs one item's operation.
func (executor *MicrosoftOutlookExecutor) runItem(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	resource, operation := chatOperation(ir, OutlookResourceMessage, OutlookOperationSend)
	if !MicrosoftOutlookSupports(resource, operation) {
		return nil, unsupportedChatOperation(ir, "Microsoft Outlook", resource, operation)
	}
	mailbox, err := executor.mailbox(ctx, ir, request)
	if err != nil {
		return nil, err
	}
	switch resource + "." + operation {
	case "message.get":
		id, err := outlookID(ir, "messageId", "message")
		if err != nil {
			return nil, err
		}
		query, simple, err := outlookSelect(ir)
		if err != nil {
			return nil, err
		}
		answer, err := executor.object(ctx, ir, request, mailbox, http.MethodGet, "/messages/"+id, query, nil, "getting the message")
		if err != nil {
			return nil, err
		}
		return executor.messageItems(ctx, ir, request, mailbox, []map[string]any{answer}, simple)
	case "message.getAll", "folderMessage.getAll":
		path := "/messages"
		if resource == OutlookResourceFolderMessage {
			folder, err := outlookFolderID(ir, ir.Parameters["folderId"], "folderId")
			if err != nil {
				return nil, err
			}
			path = "/mailFolders/" + folder + "/messages"
		}
		query, simple, err := outlookSelect(ir)
		if err != nil {
			return nil, err
		}
		if err := outlookMessageFilter(ir, request.Workflow.Timezone, query); err != nil {
			return nil, err
		}
		messages, err := executor.list(ctx, ir, request, mailbox, path, query, "listing messages")
		if err != nil {
			return nil, err
		}
		return executor.messageItems(ctx, ir, request, mailbox, messages, simple)
	case "message.update":
		return executor.update(ctx, ir, request, mailbox)
	case "message.move":
		id, err := outlookID(ir, "messageId", "message")
		if err != nil {
			return nil, err
		}
		folder, err := outlookFolderID(ir, ir.Parameters["folderId"], "folderId")
		if err != nil {
			return nil, err
		}
		if _, err := executor.object(ctx, ir, request, mailbox, http.MethodPost, "/messages/"+id+"/move",
			nil, map[string]any{"destinationId": outlookRawID(folder)}, "moving the message"); err != nil {
			return nil, err
		}
		return outlookSuccess(), nil
	case "message.delete":
		id, err := outlookID(ir, "messageId", "message")
		if err != nil {
			return nil, err
		}
		if _, err := executor.object(ctx, ir, request, mailbox, http.MethodDelete, "/messages/"+id, nil, nil, "deleting the message"); err != nil {
			return nil, err
		}
		return outlookSuccess(), nil
	case "message.reply":
		return executor.reply(ctx, ir, item, request, mailbox)
	case "message.send":
		return executor.send(ctx, ir, item, request, mailbox)
	case "draft.create":
		fields := outlookCopy(mapValue(ir.Parameters["additionalFields"]))
		delete(fields, "saveToSentItems")
		fields["subject"] = textValue(ir.Parameters["subject"], "")
		fields["bodyContent"] = outlookBodyOrSpace(ir.Parameters["bodyContent"])
		message, err := outlookMessageBody(ir, fields)
		if err != nil {
			return nil, err
		}
		var files engine.HeldFiles
		defer files.Release(ctx)
		attachments, err := outlookAttachments(ctx, &files, ir, item, request, fields)
		if err != nil {
			return nil, err
		}
		if len(attachments) > 0 {
			message["attachments"] = attachments
		}
		answer, err := executor.object(ctx, ir, request, mailbox, http.MethodPost, "/messages", nil, message, "creating the draft")
		if err != nil {
			return nil, err
		}
		return outlookOne(answer), nil
	case "draft.send":
		id, err := outlookID(ir, "draftId", "draft")
		if err != nil {
			return nil, err
		}
		if recipients := outlookAddresses(ir.Parameters["to"]); len(recipients) > 0 {
			if _, err := executor.object(ctx, ir, request, mailbox, http.MethodPatch, "/messages/"+id, nil,
				map[string]any{"toRecipients": outlookRecipients(recipients)}, "setting the draft's recipients"); err != nil {
				return nil, err
			}
		}
		if _, err := executor.object(ctx, ir, request, mailbox, http.MethodPost, "/messages/"+id+"/send", nil, nil, "sending the draft"); err != nil {
			return nil, err
		}
		return outlookSuccess(), nil
	default: // folder.getAll
		return executor.folders(ctx, ir, request, mailbox)
	}
}

// mailbox resolves the node's credential and the mailbox it addresses.
func (executor *MicrosoftOutlookExecutor) mailbox(ctx context.Context, ir workflow.IRNode, request engine.Request) (outlookMailbox, error) {
	credential, found, err := request.ResolveAttachedCredential(ctx, ir, MicrosoftOutlookCredentialType)
	if err != nil {
		return outlookMailbox{}, err
	}
	if !found {
		return outlookMailbox{}, fmt.Errorf("node %q: no %s credential is attached to it", ir.Name, MicrosoftOutlookCredentialType)
	}
	if err := credential.CheckType(MicrosoftOutlookCredentialType); err != nil {
		return outlookMailbox{}, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if strings.TrimSpace(credential.Fields["access_token"]) == "" {
		return outlookMailbox{}, fmt.Errorf("node %q: the Microsoft Outlook credential is not connected: open it and press Connect", ir.Name)
	}
	base := "/me"
	if outlookTruthy(credential.Fields["useShared"]) {
		principal := strings.TrimSpace(credential.Fields["userPrincipalName"])
		if !outlookPlausiblePrincipal(principal) {
			return outlookMailbox{}, fmt.Errorf("node %q: the credential uses a shared mailbox, but its user principal name is not an address or an object ID", ir.Name)
		}
		base = "/users/" + url.PathEscape(principal)
	}
	return outlookMailbox{base: base, credential: credential}, nil
}

// outlookPlausiblePrincipal accepts a user principal name or an object ID:
// no path, query or space characters, nothing encoded.
func outlookPlausiblePrincipal(principal string) bool {
	if principal == "" || len(principal) > 256 || strings.Trim(principal, ".") == "" {
		return false
	}
	return !strings.ContainsAny(principal, "/\\?#%:, \t\r\n")
}

func outlookTruthy(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	case float64:
		return typed != 0
	}
	return false
}

// outlookID reads an ID parameter, a resource locator or text, as one escaped
// path segment.
func outlookID(ir workflow.IRNode, key, noun string) (string, error) {
	id := locatorValue(ir.Parameters[key])
	if id == "" {
		return "", fmt.Errorf("node %q: the %s ID (%s) is empty", ir.Name, noun, key)
	}
	return outlookSegment(ir, id, noun)
}

func outlookSegment(ir workflow.IRNode, id, noun string) (string, error) {
	if id == "." || id == ".." || len(id) > 1024 || strings.ContainsAny(id, "\r\n\t ") {
		return "", fmt.Errorf("node %q: %q is not a %s ID", ir.Name, truncateUTF8(id, 80), noun)
	}
	return url.PathEscape(id), nil
}

// outlookRawID undoes the escaping of a path segment, for an ID sent in a body.
func outlookRawID(segment string) string {
	raw, err := url.PathUnescape(segment)
	if err != nil {
		return segment
	}
	return raw
}

// outlookFolderID reads a folder locator: an ID, or a folder link from
// Outlook on the web. A well-known folder name such as inbox is an ID too.
func outlookFolderID(ir workflow.IRNode, raw any, key string) (string, error) {
	mode := ""
	if locator, ok := raw.(map[string]any); ok {
		mode = strings.TrimSpace(textValue(locator["mode"], ""))
	}
	value := locatorValue(raw)
	if value == "" {
		return "", fmt.Errorf("node %q: the folder ID (%s) is empty", ir.Name, key)
	}
	if mode == "url" || strings.HasPrefix(value, "https://") {
		match := outlookFolderInURL.FindStringSubmatch(value)
		if match == nil {
			return "", fmt.Errorf("node %q: %s is not an Outlook folder link (https://outlook.office365.com/mail/…)", ir.Name, key)
		}
		decoded, err := url.PathUnescape(match[1])
		if err != nil {
			return "", fmt.Errorf("node %q: the folder link in %s is not valid", ir.Name, key)
		}
		value = decoded
	}
	return outlookSegment(ir, value, "folder")
}

// outlookSelect builds the $select the output asks for, and reports whether
// the answer is to be simplified.
func outlookSelect(ir workflow.IRNode) (url.Values, bool, error) {
	query := url.Values{}
	output := strings.TrimSpace(textValue(ir.Parameters["output"], "simple"))
	download := outlookTruthy(mapValue(ir.Parameters["options"])["downloadAttachments"])
	switch output {
	case "simple":
		query.Set("$select", outlookSimpleSelect)
		return query, true, nil
	case "raw":
		return query, false, nil
	case "fields":
		fields := outlookList(ir.Parameters["fields"])
		if download && !outlookContains(fields, "hasAttachments") {
			fields = append(fields, "hasAttachments")
		}
		if len(fields) > 0 {
			query.Set("$select", strings.Join(fields, ","))
		}
		return query, false, nil
	}
	return nil, false, fmt.Errorf("node %q: output %q is not one of simple, raw or fields", ir.Name, output)
}

func outlookContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// outlookList reads a list parameter: a list, or text separated by commas.
func outlookList(raw any) []string {
	out := []string{}
	switch typed := raw.(type) {
	case []any:
		for _, entry := range typed {
			if text := strings.TrimSpace(textValue(entry, "")); text != "" {
				out = append(out, text)
			}
		}
	case []string:
		for _, entry := range typed {
			if text := strings.TrimSpace(entry); text != "" {
				out = append(out, text)
			}
		}
	case string:
		for _, entry := range strings.Split(typed, ",") {
			if text := strings.TrimSpace(entry); text != "" {
				out = append(out, text)
			}
		}
	}
	return out
}

// outlookQuote is an OData string literal.
func outlookQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// outlookTime reads a filter date: RFC 3339 text, a date, or milliseconds
// since the epoch, as an OData date-time literal in UTC. One without an offset
// is a time in the workflow's zone.
func outlookTime(ir workflow.IRNode, label string, raw any, location *time.Location) (string, error) {
	var at time.Time
	switch typed := raw.(type) {
	case float64:
		at = time.UnixMilli(int64(typed))
	case string:
		text := strings.TrimSpace(typed)
		parsed := false
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
			if value, err := time.ParseInLocation(layout, text, location); err == nil {
				at, parsed = value, true
				break
			}
		}
		if !parsed {
			if millis, err := strconv.ParseInt(text, 10, 64); err == nil {
				at, parsed = time.UnixMilli(millis), true
			}
		}
		if !parsed {
			return "", fmt.Errorf("node %q: %s %q is not a date and time", ir.Name, label, truncateUTF8(text, 60))
		}
	default:
		return "", fmt.Errorf("node %q: %s is not a date and time", ir.Name, label)
	}
	return at.UTC().Format("2006-01-02T15:04:05Z"), nil
}

// outlookMessageFilter adds a listing's $search or $filter.
func outlookMessageFilter(ir workflow.IRNode, zone string, query url.Values) error {
	values := mapValue(mapValue(ir.Parameters["filtersUI"])["values"])
	if values == nil {
		return nil
	}
	if strings.TrimSpace(textValue(values["filterBy"], "filters")) == "search" {
		search := textValue(values["search"], "")
		if search == "" {
			return nil
		}
		if strings.Contains(search, `"`) {
			return fmt.Errorf("node %q: the search may not contain a double quote", ir.Name)
		}
		query.Set("$search", `"`+search+`"`)
		return nil
	}
	filters := mapValue(values["filters"])
	parts := []string{}
	if folders := outlookList(filters["foldersToInclude"]); len(folders) > 0 {
		any := make([]string, 0, len(folders))
		for _, folder := range folders {
			any = append(any, "parentFolderId eq "+outlookQuote(folder))
		}
		parts = append(parts, "("+strings.Join(any, " or ")+")")
	}
	for _, folder := range outlookList(filters["foldersToExclude"]) {
		parts = append(parts, "parentFolderId ne "+outlookQuote(folder))
	}
	if sender := strings.TrimSpace(textValue(filters["sender"], "")); sender != "" {
		quoted := outlookQuote(sender)
		parts = append(parts, "(from/emailAddress/address eq "+quoted+" or from/emailAddress/name eq "+quoted+")")
	}
	switch raw := filters["hasAttachments"].(type) {
	case nil:
	case bool:
		if raw {
			parts = append(parts, "hasAttachments eq true")
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "", "false":
			if strings.TrimSpace(raw) != "" {
				parts = append(parts, "hasAttachments eq false")
			}
		case "true":
			parts = append(parts, "hasAttachments eq true")
		default:
			return fmt.Errorf("node %q: filters.hasAttachments must be true or false", ir.Name)
		}
	default:
		return fmt.Errorf("node %q: filters.hasAttachments must be true or false", ir.Name)
	}
	switch status := strings.TrimSpace(textValue(filters["readStatus"], "")); status {
	case "", "both":
	case "read", "unread":
		parts = append(parts, "isRead eq "+strconv.FormatBool(status == "read"))
	default:
		return fmt.Errorf("node %q: filters.readStatus %q is not one of both, unread or read", ir.Name, status)
	}
	location, _, err := workflowLocation("", zone)
	if err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}
	for _, bound := range []struct{ key, operator string }{{"receivedAfter", "ge"}, {"receivedBefore", "le"}} {
		raw := filters[bound.key]
		if raw == nil || textValue(raw, "") == "" {
			continue
		}
		literal, err := outlookTime(ir, "filters."+bound.key, raw, location)
		if err != nil {
			return err
		}
		parts = append(parts, "receivedDateTime "+bound.operator+" "+literal)
	}
	if custom := strings.TrimSpace(textValue(filters["custom"], "")); custom != "" {
		// Joined to the others, the custom filter is grouped so an "or" in it
		// cannot escape the "and" the other filters are bound by.
		if len(parts) > 0 {
			custom = "(" + custom + ")"
		}
		parts = append(parts, custom)
	}
	if len(parts) > 0 {
		query.Set("$filter", strings.Join(parts, " and "))
	}
	return nil
}

// outlookLimit reads a listing's bound: zero for Return All.
func outlookLimit(ir workflow.IRNode) (int, error) {
	if outlookTruthy(ir.Parameters["returnAll"]) {
		return 0, nil
	}
	raw, present := ir.Parameters["limit"]
	if !present || raw == nil || textValue(raw, "") == "" {
		return 100, nil
	}
	limit, err := strconv.ParseFloat(strings.TrimSpace(textValue(raw, "")), 64)
	if err != nil || limit < 1 || limit != float64(int(limit)) {
		return 0, fmt.Errorf("node %q: limit must be a whole number of at least 1, got %s", ir.Name, truncateUTF8(textValue(raw, ""), 40))
	}
	return int(limit), nil
}

// list reads a collection a page at a time, following @odata.nextLink while it
// stays under the Graph root, up to the limit or the page bound.
func (executor *MicrosoftOutlookExecutor) list(ctx context.Context, ir workflow.IRNode, request engine.Request, mailbox outlookMailbox, path string, query url.Values, action string) ([]map[string]any, error) {
	limit, err := outlookLimit(ir)
	if err != nil {
		return nil, err
	}
	pageSize := outlookPageSize
	if limit > 0 && limit < pageSize {
		pageSize = limit
	}
	query.Set("$top", strconv.Itoa(pageSize))
	target := executor.address(mailbox, path, query)
	collected := []map[string]any{}
	for page := 0; ; page++ {
		if page >= outlookMaxPages {
			return nil, fmt.Errorf("node %q: %s reached %d pages of %d; narrow it with filters or a limit", ir.Name, action, outlookMaxPages, pageSize)
		}
		var answer struct {
			Value    []map[string]any `json:"value"`
			NextLink string           `json:"@odata.nextLink"`
		}
		contents, err := executor.expect(ctx, ir, request, mailbox, http.MethodGet, target, nil, action)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(contents, &answer); err != nil {
			return nil, fmt.Errorf("node %q: Microsoft Graph did not answer %s with a list in JSON", ir.Name, action)
		}
		for _, entry := range answer.Value {
			if entry == nil {
				continue
			}
			collected = append(collected, entry)
			if limit > 0 && len(collected) >= limit {
				return collected, nil
			}
		}
		if answer.NextLink == "" {
			return collected, nil
		}
		next, err := executor.underRoot(answer.NextLink)
		if err != nil {
			return nil, fmt.Errorf("node %q: %s: %w", ir.Name, action, err)
		}
		target = next
	}
}

// underRoot admits a link Graph returned only when it points under the Graph
// root the node was built with, over the same scheme.
func (executor *MicrosoftOutlookExecutor) underRoot(raw string) (*url.URL, error) {
	link, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("the next page link is not a URL")
	}
	if link.Scheme != executor.root.Scheme || !strings.EqualFold(link.Host, executor.root.Host) || link.User != nil ||
		!strings.HasPrefix(link.EscapedPath(), executor.root.EscapedPath()+"/") {
		return nil, errors.New("the next page link points outside Microsoft Graph, and was not followed")
	}
	return link, nil
}

// address is the URL of a path under the mailbox.
func (executor *MicrosoftOutlookExecutor) address(mailbox outlookMailbox, path string, query url.Values) *url.URL {
	target := *executor.root
	// Paths are built from escaped segments, so the escaped form is the one
	// to keep.
	target.RawPath = executor.root.EscapedPath() + mailbox.base + path
	target.Path, _ = url.PathUnescape(target.RawPath)
	if len(query) > 0 {
		target.RawQuery = strings.ReplaceAll(query.Encode(), "+", "%20")
	}
	return &target
}

// object sends a request whose answer, if any, is one object.
func (executor *MicrosoftOutlookExecutor) object(ctx context.Context, ir workflow.IRNode, request engine.Request, mailbox outlookMailbox, method, path string, query url.Values, body any, action string) (map[string]any, error) {
	contents, err := executor.expect(ctx, ir, request, mailbox, method, executor.address(mailbox, path, query), body, action)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(contents)) == 0 {
		return map[string]any{}, nil
	}
	var answer map[string]any
	if err := json.Unmarshal(contents, &answer); err != nil || answer == nil {
		return nil, fmt.Errorf("node %q: Microsoft Graph did not answer %s with an object in JSON", ir.Name, action)
	}
	return answer, nil
}

// expect sends a request and fails on any status but success.
func (executor *MicrosoftOutlookExecutor) expect(ctx context.Context, ir workflow.IRNode, request engine.Request, mailbox outlookMailbox, method string, target *url.URL, body any, action string) ([]byte, error) {
	contents, response, err := executor.call(ctx, ir, request, mailbox, method, target, body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, outlookStatusError(ir, request, mailbox, action, response, contents)
	}
	return contents, nil
}

// call sends one request to Graph and reads its answer, up to the egress
// policy's response limit.
func (executor *MicrosoftOutlookExecutor) call(ctx context.Context, ir workflow.IRNode, request engine.Request, mailbox outlookMailbox, method string, target *url.URL, body any) ([]byte, *http.Response, error) {
	response, err := executor.open(ctx, ir, request, mailbox, method, target, body)
	if err != nil {
		return nil, nil, err
	}
	contents, truncated, err := executor.policy.ReadResponse(response)
	_ = response.Body.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: read the Microsoft Graph answer: %w", ir.Name, err)
	}
	if truncated {
		return nil, response, fmt.Errorf("node %q: the Microsoft Graph answer exceeds the configured size limit", ir.Name)
	}
	return contents, response, nil
}

// open sends one request to Graph, admitted by the egress policy, held to the
// credential's host scope, and signed with its token, and returns the answer
// unread: the caller closes its body.
func (executor *MicrosoftOutlookExecutor) open(ctx context.Context, ir workflow.IRNode, request engine.Request, mailbox outlookMailbox, method string, target *url.URL, body any) (*http.Response, error) {
	if err := executor.policy.CheckURL(target); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, safehttp.RedactError(err))
	}
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("node %q: the Microsoft Graph request could not be encoded: %w", ir.Name, err)
		}
		payload = bytes.NewReader(encoded)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, method, target.String(), payload)
	if err != nil {
		return nil, fmt.Errorf("node %q: the Microsoft Graph request could not be built", ir.Name)
	}
	httpRequest.Header.Set("Accept", "application/json")
	if body != nil {
		httpRequest.Header.Set("Content-Type", "application/json")
	}
	// The host check and redirect bound come before the token is placed.
	if err := mailbox.credential.ScopeRequest(httpRequest); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if err := credentials.Apply(httpRequest, mailbox.credential.Type, mailbox.credential.Fields); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	client := executor.client
	if method != http.MethodGet && method != http.MethodHead {
		client = executor.stopping
	}
	response, err := toomany.Do(client, httpRequest, outlookRateLimitWaits)
	if err != nil {
		return nil, fmt.Errorf("node %q: Microsoft Graph could not be reached: %w", ir.Name, safehttp.RedactError(err))
	}
	return response, nil
}

// outlookStatusError names Graph's own error code and message when it gave
// them, with the token scrubbed, and a hint for the statuses that have one.
func outlookStatusError(ir workflow.IRNode, request engine.Request, mailbox outlookMailbox, action string, response *http.Response, contents []byte) error {
	var refusal struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	detail := ""
	if json.Unmarshal(bytes.TrimSpace(contents), &refusal) == nil && (refusal.Error.Code != "" || refusal.Error.Message != "") {
		detail = strings.TrimSpace(refusal.Error.Message)
		if refusal.Error.Code != "" {
			detail = strings.TrimSpace(detail + " (" + refusal.Error.Code + ")")
		}
	} else {
		detail = strings.Join(strings.Fields(string(contents)), " ")
	}
	detail = request.Scrub(detail)
	for _, secret := range []string{mailbox.credential.Fields["access_token"], mailbox.credential.Fields["refresh_token"]} {
		if strings.TrimSpace(secret) != "" {
			detail = strings.ReplaceAll(detail, secret, "[redacted]")
		}
	}
	if cut := truncateUTF8(detail, 300); cut != detail {
		detail = cut + "…"
	}
	message := fmt.Sprintf("node %q: Microsoft Graph answered %d to %s", ir.Name, response.StatusCode, action)
	switch {
	case response.StatusCode >= 300 && response.StatusCode < 400:
		message += "; the redirect was not followed, because following it can turn a write into a read that changes nothing"
	case response.StatusCode == http.StatusUnauthorized:
		message += "; the sign-in has expired or was revoked: open the credential and press Connect again"
	case response.StatusCode == http.StatusForbidden:
		if mailbox.credential.Type == MicrosoftExcelCredentialType {
			message += "; the credential's scope does not allow this, or the account cannot open this workbook (workbooks need Files.ReadWrite)"
		} else {
			message += "; the credential's scope does not allow this (mail needs Mail.ReadWrite, and sending Mail.Send)"
		}
	case response.StatusCode == http.StatusTooManyRequests:
		if after := strings.TrimSpace(response.Header.Get("Retry-After")); after != "" {
			message += fmt.Sprintf("; Microsoft is rate limiting this account and asked for %s seconds before a retry", truncateUTF8(after, 12))
		}
	}
	if detail != "" {
		message += ": " + detail
	}
	return errors.New(message)
}

// --- Messages -------------------------------------------------------------------

// messageItems turns messages into items, simplified when asked, with their
// attachments in the binary store when asked.
func (executor *MicrosoftOutlookExecutor) messageItems(ctx context.Context, ir workflow.IRNode, request engine.Request, mailbox outlookMailbox, messages []map[string]any, simple bool) ([]workflow.Item, error) {
	options := mapValue(ir.Parameters["options"])
	download := outlookTruthy(options["downloadAttachments"])
	prefix := strings.TrimSpace(textValue(options["attachmentsPrefix"], ""))
	if prefix == "" {
		prefix = "attachment_"
	}
	items := make([]workflow.Item, 0, len(messages))
	for _, message := range messages {
		item := workflow.Item{JSON: message}
		var skipped []any
		if download && message["hasAttachments"] == true {
			binaries, notFiles, err := executor.downloadAttachments(ctx, ir, request, mailbox, textValue(message["id"], ""), prefix)
			if err != nil {
				return nil, err
			}
			if len(binaries) > 0 {
				item.Binary = binaries
			}
			skipped = notFiles
		}
		if simple {
			item.JSON = outlookSimplify(message)
		}
		if len(skipped) > 0 {
			item.JSON = outlookCopy(item.JSON)
			item.JSON[outlookSkippedAttachments] = skipped
		}
		items = append(items, item)
	}
	return items, nil
}

func outlookSimplify(message map[string]any) map[string]any {
	address := func(recipient any) any {
		return mapValue(mapValue(recipient)["emailAddress"])["address"]
	}
	to := []any{}
	if recipients, ok := message["toRecipients"].([]any); ok {
		for _, recipient := range recipients {
			to = append(to, address(recipient))
		}
	}
	return map[string]any{
		"id": message["id"], "conversationId": message["conversationId"], "subject": message["subject"],
		"bodyPreview": message["bodyPreview"], "from": address(message["from"]), "to": to,
		"categories": message["categories"], "hasAttachments": message["hasAttachments"],
	}
}

// downloadAttachments stores a message's file attachments, named by prefix
// and position. The listing names them without their bytes, which inline
// would put a message's every file into one answer and past its size limit;
// each file is then read from its $value straight into the binary store, which
// holds it to binary.max_bytes. An item or reference attachment is a message,
// event or link rather than a file: it is skipped, and named under the key
// outlookSkippedAttachments with why.
func (executor *MicrosoftOutlookExecutor) downloadAttachments(ctx context.Context, ir workflow.IRNode, request engine.Request, mailbox outlookMailbox, messageID, prefix string) (map[string]workflow.BinaryRef, []any, error) {
	if request.Binaries == nil {
		return nil, nil, fmt.Errorf("node %q: downloads attachments, but this run has no binary store", ir.Name)
	}
	id, err := outlookSegment(ir, messageID, "message")
	if err != nil {
		return nil, nil, err
	}
	listing := ir
	listing.Parameters = map[string]any{"returnAll": true}
	attachments, err := executor.list(ctx, listing, request, mailbox, "/messages/"+id+"/attachments",
		url.Values{"$select": {"id,name,contentType,size"}}, "listing the message's attachments")
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]workflow.BinaryRef, len(attachments))
	skipped := []any{}
	for index, attachment := range attachments {
		name := strings.TrimSpace(textValue(attachment["name"], ""))
		if name == "" {
			name = prefix + strconv.Itoa(index)
		}
		switch kind := textValue(attachment["@odata.type"], ""); kind {
		case "#microsoft.graph.itemAttachment", "#microsoft.graph.referenceAttachment":
			reason := "an attached Outlook item (a message, event or contact), not a file"
			if kind == "#microsoft.graph.referenceAttachment" {
				reason = "a link to a file stored elsewhere, not a file"
			}
			skipped = append(skipped, map[string]any{"name": name, "reason": reason})
			continue
		}
		media := strings.TrimSpace(textValue(attachment["contentType"], ""))
		if parsed, _, err := mime.ParseMediaType(media); err != nil || parsed == "" {
			media = "application/octet-stream"
		}
		attachmentID, err := outlookSegment(ir, textValue(attachment["id"], ""), "attachment")
		if err != nil {
			return nil, nil, err
		}
		action := "downloading attachment " + strconv.Quote(name)
		target := executor.address(mailbox, "/messages/"+id+"/attachments/"+attachmentID+"/$value", nil)
		response, err := executor.open(ctx, ir, request, mailbox, http.MethodGet, target, nil)
		if err != nil {
			return nil, nil, err
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			contents, _, _ := executor.policy.ReadResponse(response)
			_ = response.Body.Close()
			return nil, nil, outlookStatusError(ir, request, mailbox, action, response, contents)
		}
		media, body := binary.Identify(media, name, response.Body)
		reference, err := request.Binaries.Put(name, media, body)
		_ = response.Body.Close()
		if errors.Is(err, binary.ErrTooLarge) {
			return nil, nil, fmt.Errorf("node %q: attachment %q is larger than one stored file may be (binary.max_bytes, KILASFLOW_BINARY_MAX_BYTES)", ir.Name, name)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("node %q: store attachment %q: %w", ir.Name, name, safehttp.RedactError(err))
		}
		out[prefix+strconv.Itoa(index)] = reference
	}
	return out, skipped, nil
}

func outlookCopy(fields map[string]any) map[string]any {
	out := make(map[string]any, len(fields))
	for key, value := range fields {
		out[key] = value
	}
	return out
}

func outlookBodyOrSpace(raw any) string {
	if body := textValue(raw, ""); body != "" {
		return body
	}
	// Graph refuses a message whose body is empty.
	return " "
}

func outlookAddresses(raw any) []string {
	return outlookList(raw)
}

func outlookRecipients(addresses []string) []any {
	out := make([]any, 0, len(addresses))
	for _, address := range addresses {
		out = append(out, map[string]any{"emailAddress": map[string]any{"address": address}})
	}
	return out
}

// outlookMessageBody turns n8n's message fields into a Graph message: the
// body from bodyContent and its type, recipients from comma-separated
// addresses, headers from their collection, and the rest as given.
func outlookMessageBody(ir workflow.IRNode, fields map[string]any) (map[string]any, error) {
	message := map[string]any{}
	content, hasContent := fields["bodyContent"]
	kind, hasKind := fields["bodyContentType"]
	if hasContent || hasKind {
		body := map[string]any{"content": textValue(content, "")}
		if text := strings.TrimSpace(textValue(kind, "")); text != "" {
			body["contentType"] = text
		}
		message["body"] = body
	}
	for key, value := range fields {
		switch key {
		case "bodyContent", "bodyContentType", "attachments", "saveToSentItems", "folderId":
		case "toRecipients", "ccRecipients", "bccRecipients", "replyTo":
			switch value.(type) {
			case string, []any, []string, nil:
			default:
				return nil, fmt.Errorf("node %q: %s must be addresses separated by commas, or a list of them", ir.Name, key)
			}
			message[key] = outlookRecipients(outlookAddresses(value))
		case "from", "sender":
			if address := strings.TrimSpace(textValue(value, "")); address != "" {
				message[key] = map[string]any{"emailAddress": map[string]any{"address": address}}
			}
		case "categories":
			message[key] = outlookList(value)
		case "internetMessageHeaders":
			rows := collectionEntries(value, "headers")
			headers := make([]any, 0, len(rows))
			for _, row := range rows {
				name := strings.TrimSpace(textValue(row["name"], ""))
				if name == "" {
					continue
				}
				headers = append(headers, map[string]any{"name": name, "value": textValue(row["value"], "")})
			}
			if len(headers) > 0 {
				message[key] = headers
			}
		case "flag":
			status := strings.TrimSpace(textValue(value, ""))
			switch status {
			case "notFlagged", "flagged", "complete":
				message[key] = map[string]any{"flagStatus": status}
			default:
				return nil, fmt.Errorf("node %q: flag %q is not one of notFlagged, flagged or complete", ir.Name, truncateUTF8(status, 40))
			}
		case "isRead", "isReadReceiptRequested":
			message[key] = outlookTruthy(value)
		case "importance":
			level := strings.TrimSpace(textValue(value, ""))
			switch strings.ToLower(level) {
			case "low", "normal", "high":
				message[key] = level
			default:
				return nil, fmt.Errorf("node %q: importance %q is not one of Low, Normal or High", ir.Name, truncateUTF8(level, 40))
			}
		default:
			message[key] = value
		}
	}
	return message, nil
}

// outlookCopies is how often an attachment is in memory at once: as text, which is a third
// longer, and as that text in the request, whose buffer grows with several.
const outlookCopies = 3.5

// outlookAttachments reads the binary fields additionalFields.attachments
// names from the item, as Graph file attachments. The caller releases files once they are
// sent.
func outlookAttachments(ctx context.Context, files *engine.HeldFiles, ir workflow.IRNode, item workflow.Item, request engine.Request, fields map[string]any) ([]any, error) {
	rows := collectionEntries(fields["attachments"], "attachments")
	if len(rows) == 0 {
		return nil, nil
	}
	var names []string
	for _, row := range rows {
		names = append(names, splitBinaryList(textValue(row["binaryPropertyName"], ""))...)
	}
	if err := files.Hold(ctx, request.Binaries, outlookCopies, outlookMaxAttachmentBytes, attachedFiles(item, names...)...); err != nil {
		return nil, fmt.Errorf("node %q: read the attachments: %w", ir.Name, err)
	}
	out := make([]any, 0, len(rows))
	total := int64(0)
	for _, row := range rows {
		for _, property := range splitBinaryList(textValue(row["binaryPropertyName"], "")) {
			reference, present := item.Binary[property]
			if !present || reference.ID == "" {
				return nil, fmt.Errorf("node %q: attaches binary %q, which the item does not carry", ir.Name, property)
			}
			if request.Binaries == nil {
				return nil, fmt.Errorf("node %q: attaches binary %q, but this run has no binary store", ir.Name, property)
			}
			contents, size, err := func() (string, int64, error) {
				body, stored, err := request.Binaries.Get(reference.ID)
				if err != nil {
					return "", 0, err
				}
				defer body.Close()
				return base64Of(body, stored.Size, outlookMaxAttachmentBytes-total)
			}()
			if err != nil {
				return nil, fmt.Errorf("node %q: read attachment %q: %w", ir.Name, property, err)
			}
			total += size
			if total > outlookMaxAttachmentBytes {
				return nil, fmt.Errorf("node %q: the attachments come to more than the %d MiB a message can carry when it is sent in one request", ir.Name, outlookMaxAttachmentBytes>>20)
			}
			name := strings.TrimSpace(reference.FileName)
			if name == "" {
				name = property
			}
			attachment := map[string]any{
				"@odata.type":  "#microsoft.graph.fileAttachment",
				"name":         name,
				"contentBytes": contents,
			}
			if media, _, err := mime.ParseMediaType(reference.MediaType); err == nil && media != "" {
				attachment["contentType"] = media
			}
			out = append(out, attachment)
		}
	}
	return out, nil
}

func (executor *MicrosoftOutlookExecutor) send(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, mailbox outlookMailbox) ([]workflow.Item, error) {
	fields := outlookCopy(mapValue(ir.Parameters["additionalFields"]))
	if len(outlookAddresses(ir.Parameters["toRecipients"])) == 0 {
		return nil, fmt.Errorf("node %q: To (toRecipients) is empty, and a message cannot be sent to no one", ir.Name)
	}
	fields["toRecipients"] = ir.Parameters["toRecipients"]
	fields["subject"] = textValue(ir.Parameters["subject"], "")
	fields["bodyContent"] = outlookBodyOrSpace(ir.Parameters["bodyContent"])
	save := true
	if raw, present := fields["saveToSentItems"]; present && raw != nil && textValue(raw, "") != "" {
		save = outlookTruthy(raw)
	}
	message, err := outlookMessageBody(ir, fields)
	if err != nil {
		return nil, err
	}
	var files engine.HeldFiles
	defer files.Release(ctx)
	attachments, err := outlookAttachments(ctx, &files, ir, item, request, fields)
	if err != nil {
		return nil, err
	}
	if len(attachments) > 0 {
		message["attachments"] = attachments
	}
	if _, err := executor.object(ctx, ir, request, mailbox, http.MethodPost, "/sendMail", nil,
		map[string]any{"message": message, "saveToSentItems": save}, "sending the message"); err != nil {
		return nil, err
	}
	return outlookSuccess(), nil
}

// reply creates a reply (to the sender, with the fields given) or a reply to
// everyone (with the message as its comment), attaches files, and sends it
// unless it is to stay a draft.
func (executor *MicrosoftOutlookExecutor) reply(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, mailbox outlookMailbox) ([]workflow.Item, error) {
	id, err := outlookID(ir, "messageId", "message")
	if err != nil {
		return nil, err
	}
	text := textValue(ir.Parameters["message"], "")
	fields := outlookCopy(mapValue(ir.Parameters["additionalFields"]))
	delete(fields, "saveToSentItems")
	body := map[string]any{}
	action := "createReplyAll"
	if outlookTruthy(ir.Parameters["replyToSenderOnly"]) {
		action = "createReply"
		fields["bodyContent"] = text
		message, err := outlookMessageBody(ir, fields)
		if err != nil {
			return nil, err
		}
		body["message"] = message
	} else {
		// A reply to everyone carries its text as the comment. Graph refuses a
		// comment beside a message body, so the body fields are refused here;
		// the other fields ride in the message, and attachments are added to
		// the draft below, as for a reply to the sender.
		for _, key := range []string{"bodyContent", "bodyContentType"} {
			if _, present := fields[key]; present {
				return nil, fmt.Errorf("node %q: a reply to everyone takes its text from Message, so additionalFields.%s is not used: remove it, or turn on Reply to sender only", ir.Name, key)
			}
		}
		body["comment"] = text
		message, err := outlookMessageBody(ir, fields)
		if err != nil {
			return nil, err
		}
		if len(message) > 0 {
			body["message"] = message
		}
	}
	var files engine.HeldFiles
	defer files.Release(ctx)
	attachments, err := outlookAttachments(ctx, &files, ir, item, request, fields)
	if err != nil {
		return nil, err
	}
	draft, err := executor.object(ctx, ir, request, mailbox, http.MethodPost, "/messages/"+id+"/"+action, nil, body, "creating the reply")
	if err != nil {
		return nil, err
	}
	draftID, err := outlookSegment(ir, textValue(draft["id"], ""), "reply draft")
	if err != nil || textValue(draft["id"], "") == "" {
		return nil, fmt.Errorf("node %q: Microsoft Graph created the reply without giving its ID", ir.Name)
	}
	for _, attachment := range attachments {
		if _, err := executor.object(ctx, ir, request, mailbox, http.MethodPost, "/messages/"+draftID+"/attachments", nil, attachment,
			"attaching "+strconv.Quote(textValue(mapValue(attachment)["name"], ""))+" to the reply"); err != nil {
			return nil, err
		}
	}
	if !outlookTruthy(mapValue(ir.Parameters["options"])["saveAsDraft"]) {
		if _, err := executor.object(ctx, ir, request, mailbox, http.MethodPost, "/messages/"+draftID+"/send", nil, nil, "sending the reply"); err != nil {
			return nil, err
		}
	}
	return outlookOne(draft), nil
}

// update moves the message when a folder is given, then patches the other
// fields. A move alone answers with the moved message.
func (executor *MicrosoftOutlookExecutor) update(ctx context.Context, ir workflow.IRNode, request engine.Request, mailbox outlookMailbox) ([]workflow.Item, error) {
	id, err := outlookID(ir, "messageId", "message")
	if err != nil {
		return nil, err
	}
	fields := outlookCopy(mapValue(ir.Parameters["updateFields"]))
	folderRaw, hasFolder := fields["folderId"]
	delete(fields, "folderId")
	moving := hasFolder && locatorValue(folderRaw) != ""
	// Every field is checked before anything changes, so a field that is
	// refused does not leave the message moved and the rest unapplied.
	body, err := outlookMessageBody(ir, fields)
	if err != nil {
		return nil, err
	}
	if !moving && len(body) == 0 {
		return nil, fmt.Errorf("node %q: no fields to update were given", ir.Name)
	}
	if moving {
		folder, err := outlookFolderID(ir, folderRaw, "updateFields.folderId")
		if err != nil {
			return nil, err
		}
		moved, err := executor.object(ctx, ir, request, mailbox, http.MethodPost, "/messages/"+id+"/move",
			nil, map[string]any{"destinationId": outlookRawID(folder)}, "moving the message")
		if err != nil {
			return nil, err
		}
		if len(body) == 0 {
			return outlookOne(moved), nil
		}
		// A move gives the message a new ID in its new folder.
		if movedID := textValue(moved["id"], ""); movedID != "" {
			if id, err = outlookSegment(ir, movedID, "message"); err != nil {
				return nil, err
			}
		}
	}
	answer, err := executor.object(ctx, ir, request, mailbox, http.MethodPatch, "/messages/"+id, nil, body, "updating the message")
	if err != nil {
		return nil, err
	}
	return outlookOne(answer), nil
}

// folders lists mail folders, at the top or under a parent.
func (executor *MicrosoftOutlookExecutor) folders(ctx context.Context, ir workflow.IRNode, request engine.Request, mailbox outlookMailbox) ([]workflow.Item, error) {
	options := mapValue(ir.Parameters["options"])
	if outlookTruthy(options["includeChildFolders"]) {
		return nil, fmt.Errorf("node %q: options.includeChildFolders is not supported: list a parent's folders with options.folderId", ir.Name)
	}
	query := url.Values{}
	if fields := outlookList(options["fields"]); len(fields) > 0 {
		query.Set("$select", strings.Join(fields, ","))
	}
	if filter := strings.TrimSpace(textValue(mapValue(ir.Parameters["filters"])["filter"], "")); filter != "" {
		query.Set("$filter", filter)
	}
	path := "/mailFolders"
	if parent := options["folderId"]; locatorValue(parent) != "" {
		folder, err := outlookFolderID(ir, parent, "options.folderId")
		if err != nil {
			return nil, err
		}
		path = "/mailFolders/" + folder + "/childFolders"
	}
	folders, err := executor.list(ctx, ir, request, mailbox, path, query, "listing folders")
	if err != nil {
		return nil, err
	}
	items := make([]workflow.Item, 0, len(folders))
	for _, folder := range folders {
		items = append(items, workflow.Item{JSON: folder})
	}
	return items, nil
}
