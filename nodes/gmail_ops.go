package nodes

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/googleerr"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Gmail node's thread, draft, label, reply and attachment operations.
// Everything here is Gmail's public REST API (users.messages, users.threads,
// users.drafts, users.labels) under the node's OAuth credential; the
// parameter names are n8n's, so an imported workflow reads the same keys.

const (
	// gmailDefaultLimit is how many results a Get Many returns when it
	// names no limit, n8n's default.
	gmailDefaultLimit = 50
	// gmailMaxListed bounds a Get Many, Return All included: each listed
	// message or draft costs one more request to read it.
	gmailMaxListed = 500
	// maxGmailAttachmentsBytes bounds what one outgoing message attaches in
	// all: Gmail refuses to send more than 25 MB of attachments, and each
	// byte is held in memory about three times over while the message is
	// encoded.
	maxGmailAttachmentsBytes = 25 << 20
	// gmailAttachmentPrefix is n8n's default binary property prefix for a
	// downloaded attachment (attachment_0, attachment_1, …).
	gmailAttachmentPrefix = "attachment_"
	// gmailAttachmentDefault is the file a row of Attachments names by itself.
	gmailAttachmentDefault = "data"
)

// gmailMessageID is the message (or draft) the operation acts on: the
// parameter, else the item's own id when a previous node fed it.
func gmailMessageID(ir workflow.IRNode, item workflow.Item, request engine.Request) string {
	if id := locatorValue(ir.Parameters["messageId"]); id != "" {
		return id
	}
	return locatorValue(gmailItemFields(item, request)["id"])
}

// gmailThreadID is the thread the operation acts on: the parameter, else
// the item's threadId.
func gmailThreadID(ir workflow.IRNode, item workflow.Item, request engine.Request) string {
	if id := locatorValue(ir.Parameters["threadId"]); id != "" {
		return id
	}
	return locatorValue(gmailItemFields(item, request)["threadId"])
}

func gmailOptions(ir workflow.IRNode) map[string]any {
	options, _ := ir.Parameters["options"].(map[string]any)
	if options == nil {
		return map[string]any{}
	}
	return options
}

// gmailLimit is how many results a Get Many collects.
func gmailLimit(ir workflow.IRNode) (int, error) {
	if boolValue(ir.Parameters["returnAll"]) {
		return gmailMaxListed, nil
	}
	limit, err := googleLimit(ir, gmailDefaultLimit)
	return min(limit, gmailMaxListed), err
}

// gmailListParams builds a messages or threads list request from the
// node's search, filters and options.
func gmailListParams(ir workflow.IRNode, request engine.Request) url.Values {
	params := url.Values{}
	location, _, err := workflowLocation("", request.Workflow.Timezone)
	if err != nil {
		location = time.UTC
	}
	if q := gmailQuery(ir, location); q != "" {
		params.Set("q", q)
	}
	filters, _ := ir.Parameters["filters"].(map[string]any)
	gmailLabelFilter(params, filters)
	if boolValue(filters["includeSpamTrash"]) || boolValue(gmailOptions(ir)["includeSpamTrash"]) {
		params.Set("includeSpamTrash", "true")
	}
	return params
}

// gmailLabelFilter puts the label IDs of a filter on the request, where Gmail
// matches them exactly.
func gmailLabelFilter(params url.Values, filters map[string]any) {
	ids, _ := gmailFilterLabels(filters)
	for _, id := range ids {
		params.Add("labelIds", id)
	}
}

// gmailLabelID is how Gmail writes the ID of a label: a person's own label by
// number, and its built-in ones in capitals.
var gmailLabelID = regexp.MustCompile(`^(Label_\d+|INBOX|SPAM|TRASH|UNREAD|STARRED|IMPORTANT|SENT|DRAFT|CHAT|CATEGORY_[A-Z]+)$`)

// gmailFilterLabels reads a filter's labels as IDs and names. A list, which an
// import brings, holds IDs. The form shows it as text and stores text once
// somebody edits it, so in text an ID is told by how it is written: a search
// for label:Label_12 finds nothing, and says nothing about it.
func gmailFilterLabels(filters map[string]any) (ids, names []string) {
	if list, isList := filters["labelIds"].([]any); isList {
		for _, label := range list {
			if id := strings.TrimSpace(textValue(label, "")); id != "" {
				ids = append(ids, id)
			}
		}
		return ids, nil
	}
	for _, label := range strings.Split(textValue(filters["labelIds"], textValue(filters["label"], "")), ",") {
		switch label = strings.TrimSpace(label); {
		case label == "":
		case gmailLabelID.MatchString(label):
			ids = append(ids, label)
		default:
			names = append(names, label)
		}
	}
	return ids, names
}

// gmailFilterTime reads n8n's receivedAfter/receivedBefore (a date or a
// date-time) as the epoch seconds Gmail's after:/before: terms take.
func gmailFilterTime(raw any, location *time.Location) (seconds int64, set bool, err error) {
	text := strings.TrimSpace(textValue(raw, ""))
	if seconds, err := strconv.ParseInt(text, 10, 64); err == nil {
		if seconds > 1e12 {
			seconds /= 1000
		}
		return seconds, true, nil
	}
	// As Gmail's own search box writes a day.
	if day, err := time.ParseInLocation("2006/1/2", text, location); err == nil {
		return day.Unix(), true, nil
	}
	parsed, set, err := parseGoogleTime(text, location)
	if err != nil || !set {
		return 0, false, err
	}
	return parsed.Unix(), true, nil
}

// checkGmailFilterTimes refuses a date that cannot be read. Left out, as it is
// in a search, it would let all mail through to the steps that follow.
func checkGmailFilterTimes(ir workflow.IRNode) error {
	filters, _ := ir.Parameters["filters"].(map[string]any)
	for _, filter := range []struct{ key, label string }{{"receivedAfter", "Received after"}, {"receivedBefore", "Received before"}} {
		if _, _, err := gmailFilterTime(filters[filter.key], time.UTC); err != nil {
			return fmt.Errorf("node %q: %s: %w", ir.Name, filter.label, err)
		}
	}
	return nil
}

// collect pages through a Gmail list endpoint and returns up to the node's
// limit of entries under key.
func (executor *GmailExecutor) collect(ctx context.Context, ir workflow.IRNode, request engine.Request, path string, params url.Values, key string) ([]map[string]any, error) {
	limit, err := gmailLimit(ir)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0)
	pageToken := ""
	for len(out) < limit {
		query := url.Values{}
		for name, values := range params {
			query[name] = append([]string(nil), values...)
		}
		pageSize := limit - len(out)
		if pageSize > 100 {
			pageSize = 100
		}
		query.Set("maxResults", strconv.Itoa(pageSize))
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		var page map[string]any
		if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+path, query, nil, &page); err != nil {
			return nil, err
		}
		entries, _ := page[key].([]any)
		for _, entry := range entries {
			if row, ok := entry.(map[string]any); ok && len(out) < limit {
				out = append(out, row)
			}
		}
		pageToken = strings.TrimSpace(textValue(page["nextPageToken"], ""))
		if pageToken == "" || len(entries) == 0 {
			break
		}
	}
	return out, nil
}

func (executor *GmailExecutor) fetchRawMessage(ctx context.Context, ir workflow.IRNode, request engine.Request, messageID string) (map[string]any, error) {
	if strings.TrimSpace(messageID) == "" {
		return nil, fmt.Errorf("node %q: messageId is required", ir.Name)
	}
	query := url.Values{}
	query.Set("format", "full")
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/messages/"+url.PathEscape(messageID), query, nil, &payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// messageItem is one message as an output item: simplified or Gmail's own
// shape, with its attachments as binary properties when the options ask.
func (executor *GmailExecutor) messageItem(ctx context.Context, ir workflow.IRNode, request engine.Request, raw map[string]any, item workflow.Item) (workflow.Item, error) {
	out := workflow.Item{JSON: shapeGmailMessage(raw, ir.Parameters), Paired: item.Paired}
	options := gmailOptions(ir)
	if !boolValue(options["downloadAttachments"]) {
		return out, nil
	}
	binaries, err := executor.downloadAttachments(ctx, ir, request, raw, options)
	if err != nil {
		return workflow.Item{}, err
	}
	if len(binaries) > 0 {
		out.Binary = binaries
	}
	return out, nil
}

// gmailAttachmentPart is one part of a message that is a file.
type gmailAttachmentPart struct {
	fileName, mimeType, attachmentID, inlineData string
}

func gmailAttachmentParts(part map[string]any, out []gmailAttachmentPart) []gmailAttachmentPart {
	if part == nil {
		return out
	}
	body, _ := part["body"].(map[string]any)
	name := strings.TrimSpace(textValue(part["filename"], ""))
	if name != "" {
		attachment := gmailAttachmentPart{
			fileName:     name,
			mimeType:     strings.TrimSpace(textValue(part["mimeType"], "")),
			attachmentID: strings.TrimSpace(textValue(body["attachmentId"], "")),
			inlineData:   strings.TrimSpace(textValue(body["data"], "")),
		}
		if attachment.attachmentID != "" || attachment.inlineData != "" {
			out = append(out, attachment)
		}
	}
	children, _ := part["parts"].([]any)
	for _, child := range children {
		childPart, _ := child.(map[string]any)
		out = gmailAttachmentParts(childPart, out)
	}
	return out
}

// downloadAttachments stores every file part of a message in the run's
// binary store, under prefix+index as n8n names them.
func (executor *GmailExecutor) downloadAttachments(ctx context.Context, ir workflow.IRNode, request engine.Request, raw map[string]any, options map[string]any) (map[string]workflow.BinaryRef, error) {
	payload, _ := raw["payload"].(map[string]any)
	parts := gmailAttachmentParts(payload, nil)
	if len(parts) == 0 {
		return nil, nil
	}
	if request.Binaries == nil {
		return nil, fmt.Errorf("node %q: downloads attachments, but this run has no binary store", ir.Name)
	}
	prefix := strings.TrimSpace(textValue(options["dataPropertyAttachmentsPrefixName"], textValue(options["attachmentPrefix"], "")))
	if prefix == "" {
		prefix = gmailAttachmentPrefix
	}
	messageID := textValue(raw["id"], "")
	out := make(map[string]workflow.BinaryRef, len(parts))
	for index, part := range parts {
		data := part.inlineData
		if part.attachmentID != "" {
			var attachment struct {
				Data string `json:"data"`
			}
			path := gmailAPIRoot + "/users/me/messages/" + url.PathEscape(messageID) + "/attachments/" + url.PathEscape(part.attachmentID)
			if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, path, nil, nil, &attachment); err != nil {
				return nil, err
			}
			data = attachment.Data
		}
		contents, err := decodeGmailBytes(data)
		if err != nil {
			return nil, fmt.Errorf("node %q: decode attachment %q: %w", ir.Name, part.fileName, err)
		}
		media := part.mimeType
		if media == "" {
			media = "application/octet-stream"
		}
		reference, err := request.Binaries.Put(part.fileName, binary.MediaType(media, part.fileName, contents), bytes.NewReader(contents))
		if err != nil {
			return nil, fmt.Errorf("node %q: store attachment %q: %w", ir.Name, part.fileName, err)
		}
		awaiting.Got(ctx, -reference.Size)
		out[prefix+strconv.Itoa(index)] = reference
	}
	return out, nil
}

func decodeGmailBytes(data string) ([]byte, error) {
	data = strings.TrimSpace(data)
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(data, "="))
	if err == nil {
		return decoded, nil
	}
	return base64.StdEncoding.DecodeString(data)
}

// --- Outgoing mail --------------------------------------------------------------

// gmailMail is one outgoing message before it is encoded for the API.
type gmailMail struct {
	from, to, cc, bcc, replyTo, subject string
	inReplyTo, references               string
	body                                string
	html                                bool
	attachments                         []gmailFile
}

// gmailFile is a stored file that a mail carries.
type gmailFile struct {
	property, name, mediaType string
	size                      int64
	open                      func() (io.ReadCloser, error)
}

// googleJSON is a request's body that is JSON already.
type googleJSON []byte

// request is the mail as Gmail's API takes it: the message in the thread, in an object
// of its own for a draft. The files go from the store into it, in both of their
// encodings at once.
func (outgoing gmailMail) request(ir workflow.IRNode, threadID string, draft bool) (googleJSON, error) {
	size := int64(len(outgoing.body)) + 4<<10
	for _, file := range outgoing.attachments {
		size += file.size*4/3*78/76 + 1<<10
	}
	var out bytes.Buffer
	out.Grow(int(size*4/3) + bytes.MinRead)
	if draft {
		out.WriteString(`{"message":`)
	}
	out.WriteString(`{"raw":"`)
	encoder := base64.NewEncoder(base64.RawURLEncoding, &out)
	if err := errors.Join(outgoing.write(ir, encoder), encoder.Close()); err != nil {
		return nil, err
	}
	out.WriteByte('"')
	if threadID != "" {
		thread, err := json.Marshal(threadID)
		if err != nil {
			return nil, err
		}
		out.WriteString(`,"threadId":`)
		out.Write(thread)
	}
	out.WriteByte('}')
	if draft {
		out.WriteByte('}')
	}
	return out.Bytes(), nil
}

// write writes the RFC 5322 message. The header block is written by hand, so a
// line break in any header value is refused: it would start a header of the
// caller's choosing (a Bcc to an outsider), and the values can come from a
// webhook or a model.
func (outgoing gmailMail) write(ir workflow.IRNode, out io.Writer) error {
	headers := []struct{ name, value string }{
		{"from", outgoing.from}, {"to", outgoing.to}, {"cc", outgoing.cc}, {"bcc", outgoing.bcc},
		{"replyTo", outgoing.replyTo}, {"subject", outgoing.subject},
		{"In-Reply-To", outgoing.inReplyTo}, {"References", outgoing.references},
	}
	for _, header := range headers {
		if strings.ContainsAny(header.value, "\r\n") {
			return fmt.Errorf("node %q: %s contains a line break, which would start another mail header", ir.Name, header.name)
		}
	}
	write := func(format string, arguments ...any) {
		_, _ = io.WriteString(out, foldMailHeader(fmt.Sprintf(format, arguments...))+"\r\n")
	}
	if outgoing.from != "" {
		write("From: %s", gmailEncodeAddresses(outgoing.from))
	}
	if outgoing.to != "" {
		write("To: %s", gmailEncodeAddresses(outgoing.to))
	}
	if outgoing.cc != "" {
		write("Cc: %s", gmailEncodeAddresses(outgoing.cc))
	}
	// Gmail reads Bcc from the raw message to deliver it and strips it from
	// what the recipients see.
	if outgoing.bcc != "" {
		write("Bcc: %s", gmailEncodeAddresses(outgoing.bcc))
	}
	if outgoing.replyTo != "" {
		write("Reply-To: %s", gmailEncodeAddresses(outgoing.replyTo))
	}
	write("Subject: %s", gmailEncodeHeader(outgoing.subject))
	if outgoing.inReplyTo != "" {
		write("In-Reply-To: %s", outgoing.inReplyTo)
	}
	if outgoing.references != "" {
		write("References: %s", outgoing.references)
	}
	write("MIME-Version: 1.0")
	contentType := "text/plain"
	if outgoing.html {
		contentType = "text/html"
	}
	if len(outgoing.attachments) == 0 && longestLine(outgoing.body) > mailLineLimit {
		// HTML often is one long line, which a mail may not hold.
		write("Content-Type: %s; charset=utf-8", contentType)
		write("Content-Transfer-Encoding: base64")
		write("")
		return writeBase64(out, strings.NewReader(outgoing.body))
	}
	if len(outgoing.attachments) == 0 {
		// Gmail's API takes the 8-bit body as written.
		write("Content-Type: %s; charset=utf-8", contentType)
		write("Content-Transfer-Encoding: 8bit")
		write("")
		_, err := io.WriteString(out, outgoing.body)
		return err
	}
	boundary := boundaryOf("mixed")
	write("Content-Type: multipart/mixed; boundary=%q", boundary)
	write("")
	write("--%s", boundary)
	write("Content-Type: %s; charset=utf-8", contentType)
	write("Content-Transfer-Encoding: base64")
	write("")
	if err := writeBase64(out, strings.NewReader(outgoing.body)); err != nil {
		return err
	}
	for _, file := range outgoing.attachments {
		// FormatMediaType quotes a plain name and writes any other (non-ASCII,
		// a quote, a control character) as an RFC 2231 parameter.
		write("--%s", boundary)
		write("Content-Type: %s", mime.FormatMediaType(file.mediaType, map[string]string{"name": file.name}))
		write("Content-Transfer-Encoding: base64")
		write("Content-Disposition: %s", mime.FormatMediaType("attachment", map[string]string{"filename": file.name}))
		write("")
		contents, err := file.open()
		if err == nil {
			err = writeBase64(out, contents)
			_ = contents.Close()
		}
		if err != nil {
			return fmt.Errorf("node %q: read attachment %q: %w", ir.Name, file.property, err)
		}
	}
	write("--%s--", boundary)
	return nil
}

// mailLineLimit is how long a line of a mail may be (RFC 5322, 2.1.1).
const mailLineLimit = 998

// longestLine is how many bytes the longest line of a text has.
func longestLine(text string) int {
	longest := 0
	for line := range strings.Lines(text) {
		longest = max(longest, len(line))
	}
	return longest
}

// foldMailHeader breaks a header that is too long for one line, such as To with
// many addresses, where it has a space or a comma. A reader joins it again.
func foldMailHeader(header string) string {
	const most = 900
	if len(header) <= most {
		return header
	}
	var out strings.Builder
	start, candidate := 0, 0
	for index := range len(header) {
		if header[index] == ' ' {
			candidate = index
		} else if index > 0 && header[index-1] == ',' {
			candidate = index
		}
		if index-start < most || candidate <= start {
			continue
		}
		out.WriteString(header[start:candidate] + "\r\n")
		if header[candidate] != ' ' {
			out.WriteByte(' ')
		}
		start = candidate
	}
	out.WriteString(header[start:])
	return out.String()
}

// gmailEncodeHeader leaves an ASCII value as it is and encodes any other as
// an RFC 2047 word, which every mail client decodes.
func gmailEncodeHeader(value string) string {
	for _, character := range value {
		if character > 0x7e {
			return mime.QEncoding.Encode("utf-8", value)
		}
	}
	return value
}

// gmailEncodeAddresses leaves an ASCII address list as it is and writes one
// with a non-ASCII display name with that name as an RFC 2047 word. A list
// net/mail cannot parse goes as written; Gmail reads UTF-8 headers.
func gmailEncodeAddresses(value string) string {
	ascii := true
	for _, character := range value {
		if character > 0x7e {
			ascii = false
			break
		}
	}
	if ascii {
		return value
	}
	parsed, err := mail.ParseAddressList(value)
	if err != nil {
		return value
	}
	out := make([]string, 0, len(parsed))
	for _, address := range parsed {
		out = append(out, address.String())
	}
	return strings.Join(out, ", ")
}

// gmailUnfold reads a header value of the message being answered as one
// line. Gmail hands long headers (References above all) back folded, and a
// line break in a header this node writes is refused.
func gmailUnfold(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "")
	return strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(value))
}

// composeMail reads the options every outgoing message shares: copies,
// reply address, sender name and attachments.
func (executor *GmailExecutor) composeMail(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, to, subject, body string) (gmailMail, error) {
	options := gmailOptions(ir)
	outgoing := gmailMail{
		to:      to,
		subject: subject,
		body:    body,
		html:    strings.EqualFold(strings.TrimSpace(textValue(ir.Parameters["emailType"], "")), "html"),
		cc:      gmailAddressText(options["ccList"]),
		bcc:     gmailAddressText(options["bccList"]),
		replyTo: gmailAddressText(options["replyTo"]),
	}
	if alias := strings.TrimSpace(textValue(options["fromAlias"], "")); alias != "" {
		outgoing.from = alias
	}
	if name := strings.TrimSpace(textValue(options["senderName"], "")); name != "" {
		address := outgoing.from
		if address == "" {
			own, err := executor.ownAddress(ctx, ir, request)
			if err != nil {
				return gmailMail{}, err
			}
			address = own
		}
		outgoing.from = (&mail.Address{Name: name, Address: address}).String()
	}
	attachments, err := gmailAttachments(ir, item, request, options)
	if err != nil {
		return gmailMail{}, err
	}
	outgoing.attachments = attachments
	return outgoing, nil
}

// gmailAddressText reads addresses as a header holds them: text as it is, and a
// list, which an expression or a model may give, with commas.
func gmailAddressText(raw any) string {
	if list, isList := raw.([]any); isList {
		return strings.Join(stringList(list), ", ")
	}
	return strings.TrimSpace(textValue(raw, ""))
}

// ownAddress is the mailbox's own address, from its Gmail profile.
func (executor *GmailExecutor) ownAddress(ctx context.Context, ir workflow.IRNode, request engine.Request) (string, error) {
	var profile struct {
		EmailAddress string `json:"emailAddress"`
	}
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/profile", nil, nil, &profile); err != nil {
		return "", err
	}
	return strings.TrimSpace(profile.EmailAddress), nil
}

// gmailAttachmentProperties reads n8n's attachmentsUi: a fixed collection of
// attachmentsBinary entries, each naming one or more binary properties
// separated by commas.
func gmailAttachmentProperties(options map[string]any) []string {
	ui, _ := options["attachmentsUi"].(map[string]any)
	if ui == nil {
		return nil
	}
	var entries []any
	switch typed := ui["attachmentsBinary"].(type) {
	case []any:
		entries = typed
	case map[string]any:
		entries = []any{typed}
	}
	properties := []string{}
	for _, entry := range entries {
		row, _ := entry.(map[string]any)
		name, set := row["property"]
		if !set {
			// The form shows the default, which a file of n8n's leaves out.
			name = gmailAttachmentDefault
		}
		properties = append(properties, splitBinaryList(textValue(name, ""))...)
	}
	return properties
}

// gmailCopies is how often an attachment is in memory at once: as the text of a text, in
// the request to Gmail.
const gmailCopies = 1.9

func gmailAttachments(ir workflow.IRNode, item workflow.Item, request engine.Request, options map[string]any) ([]gmailFile, error) {
	properties := gmailAttachmentProperties(options)
	if len(properties) == 0 {
		return nil, nil
	}
	attachments := make([]gmailFile, 0, len(properties))
	total := int64(0)
	for _, property := range properties {
		reference, present := item.Binary[property]
		if !present || reference.ID == "" {
			return nil, fmt.Errorf("node %q: attaches binary %q, which the item does not carry", ir.Name, property)
		}
		if request.Binaries == nil {
			return nil, fmt.Errorf("node %q: attaches binary %q, but this run has no binary store", ir.Name, property)
		}
		open := func() (io.ReadCloser, error) {
			body, _, err := request.Binaries.Get(reference.ID)
			return body, err
		}
		body, stored, err := request.Binaries.Get(reference.ID)
		if err != nil {
			return nil, fmt.Errorf("node %q: read attachment %q: %w", ir.Name, property, err)
		}
		_ = body.Close()
		if stored.Size > maxEmailAttachmentBytes {
			return nil, fmt.Errorf("node %q: attaches binary %q, which is larger than the %d MiB one attachment may be",
				ir.Name, property, maxEmailAttachmentBytes>>20)
		}
		name := strings.TrimSpace(reference.FileName)
		if name == "" {
			name = property
		}
		media, _, err := mime.ParseMediaType(reference.MediaType)
		if err != nil || media == "" {
			media = "application/octet-stream"
		}
		total += stored.Size
		if total > maxGmailAttachmentsBytes {
			return nil, fmt.Errorf("node %q: the attachments come to more than the %d MiB Gmail sends in one message",
				ir.Name, maxGmailAttachmentsBytes>>20)
		}
		attachments = append(attachments, gmailFile{property: property, name: name, mediaType: media, size: stored.Size, open: open})
	}
	return attachments, nil
}

// --- Reply ------------------------------------------------------------------------

// reply answers a message in its thread: Re: subject, In-Reply-To and
// References from the original, to its sender (Reply-To when set) and, unless
// replyToSenderOnly, to everyone else it went to except this mailbox. With
// replyToRecipientsOnly it goes to those alone.
func (executor *GmailExecutor) reply(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, threadID string) ([]workflow.Item, error) {
	messageID := gmailMessageID(ir, item, request)
	if messageID == "" {
		return nil, fmt.Errorf("node %q: messageId is required to reply", ir.Name)
	}
	query := url.Values{}
	query.Set("format", "metadata")
	for _, header := range []string{"From", "To", "Cc", "Reply-To", "Subject", "Message-ID", "References"} {
		query.Add("metadataHeaders", header)
	}
	var original map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/messages/"+url.PathEscape(messageID), query, nil, &original); err != nil {
		return nil, err
	}
	payload, _ := original["payload"].(map[string]any)
	headers := gmailHeaderMap(payload)
	for name, value := range headers {
		headers[name] = gmailUnfold(textValue(value, ""))
	}
	if threadID == "" {
		threadID = textValue(original["threadId"], "")
	}
	options := gmailOptions(ir)
	sender := gmailWithAddress(textValue(headers["reply-to"], ""))
	if len(sender) == 0 {
		sender = gmailWithAddress(textValue(headers["from"], ""))
	}
	recipients := sender
	var copies []string
	if !boolValue(options["replyToSenderOnly"]) {
		own, err := executor.ownAddress(ctx, ir, request)
		if err != nil {
			return nil, err
		}
		others := gmailAddressList(textValue(headers["to"], ""))
		copies = gmailWithout(gmailAddressList(textValue(headers["cc"], "")), own)
		if boolValue(options["replyToRecipientsOnly"]) {
			for _, address := range slices.Concat(sender, gmailAddressList(textValue(headers["from"], ""))) {
				others, copies = gmailWithout(others, gmailBareAddress(address)), gmailWithout(copies, gmailBareAddress(address))
			}
			if recipients = gmailWithout(others, own); len(recipients) == 0 {
				return nil, fmt.Errorf("node %q: the message being answered went to nobody but this mailbox: turn off Reply to recipients only to answer its sender", ir.Name)
			}
		} else {
			recipients = gmailWithout(slices.Concat(sender, others), own)
		}
	}
	if len(recipients) == 0 {
		// Mail that this mailbox sent to itself is answered to itself.
		recipients = sender
	}
	if len(recipients) == 0 {
		return nil, fmt.Errorf("node %q: the message being answered names no sender to reply to", ir.Name)
	}
	subject := strings.TrimSpace(textValue(headers["subject"], ""))
	if !strings.HasPrefix(strings.ToLower(subject), "re:") {
		subject = "Re: " + subject
	}
	body := textValue(ir.Parameters["message"], "")
	outgoing, err := executor.composeMail(ctx, ir, item, request, strings.Join(gmailDedupe(recipients), ", "), subject, body)
	if err != nil {
		return nil, err
	}
	if len(copies) > 0 {
		outgoing.cc = strings.Join(gmailDedupe(append(gmailAddressList(outgoing.cc), copies...)), ", ")
	}
	if originalID := strings.TrimSpace(textValue(headers["message-id"], "")); originalID != "" {
		outgoing.inReplyTo = originalID
		outgoing.references = gmailReferences(headers, originalID)
	}
	requestBody, err := outgoing.request(ir, threadID, false)
	if err != nil {
		return nil, err
	}
	var sent map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, gmailAPIRoot+"/users/me/messages/send", nil, requestBody, &sent); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: sent, Paired: item.Paired}}, nil
}

// gmailAddressList splits a header's addresses, keeping each as written.
func gmailAddressList(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if parsed, err := mail.ParseAddressList(value); err == nil {
		out := make([]string, 0, len(parsed))
		for _, address := range parsed {
			out = append(out, address.String())
		}
		return out
	}
	out := []string{}
	for _, entry := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// gmailWithAddress are the addresses of a header without the entries that are a
// name alone, as some programs write Reply-To.
func gmailWithAddress(header string) []string {
	return slices.DeleteFunc(gmailAddressList(header), func(entry string) bool { return !strings.Contains(entry, "@") })
}

func gmailBareAddress(value string) string {
	if parsed, err := mail.ParseAddress(value); err == nil {
		return strings.ToLower(parsed.Address)
	}
	return strings.ToLower(strings.TrimSpace(value))
}

func gmailWithout(addresses []string, own string) []string {
	own = strings.ToLower(strings.TrimSpace(own))
	out := make([]string, 0, len(addresses))
	for _, address := range addresses {
		if own != "" && gmailBareAddress(address) == own {
			continue
		}
		out = append(out, address)
	}
	return out
}

func gmailDedupe(addresses []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(addresses))
	for _, address := range addresses {
		key := gmailBareAddress(address)
		if _, already := seen[key]; already || key == "" {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, address)
	}
	return out
}

// --- Labels on messages and threads, trash, delete --------------------------------

// gmailLabelIDs reads labelIds as a list or a comma-separated string.
func gmailLabelIDs(raw any) []string {
	switch typed := raw.(type) {
	case string:
		// A list that a model wrote into a text.
		var list []any
		if strings.HasPrefix(strings.TrimSpace(typed), "[") && json.Unmarshal([]byte(typed), &list) == nil {
			return stringList(list)
		}
		return splitBinaryList(typed)
	default:
		return stringList(raw)
	}
}

// modify adds or removes labels on a message or a thread. Marking a message
// read or unread is removing or adding Gmail's UNREAD label.
func (executor *GmailExecutor) modify(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, collection, id, operation string) ([]workflow.Item, error) {
	if id == "" {
		return nil, fmt.Errorf("node %q: an id is required to %s", ir.Name, operation)
	}
	body := map[string]any{}
	switch operation {
	case "markasread":
		body["removeLabelIds"] = []string{"UNREAD"}
	case "markasunread":
		body["addLabelIds"] = []string{"UNREAD"}
	default:
		labels := gmailLabelIDs(ir.Parameters["labelIds"])
		if len(labels) == 0 {
			return nil, fmt.Errorf("node %q: labelIds is required", ir.Name)
		}
		if operation == "addlabels" {
			body["addLabelIds"] = labels
		} else {
			body["removeLabelIds"] = labels
		}
	}
	var payload map[string]any
	path := gmailAPIRoot + "/users/me/" + collection + "/" + url.PathEscape(id) + "/modify"
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, path, nil, body, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

func (executor *GmailExecutor) trash(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, threadID, operation string) ([]workflow.Item, error) {
	if threadID == "" {
		return nil, fmt.Errorf("node %q: threadId is required", ir.Name)
	}
	var payload map[string]any
	path := gmailAPIRoot + "/users/me/threads/" + url.PathEscape(threadID) + "/" + operation
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, path, nil, map[string]any{}, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

// remove deletes a message, thread, draft or label for good, and reports
// success the way n8n does.
func (executor *GmailExecutor) remove(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, collection, id string) ([]workflow.Item, error) {
	if id == "" {
		return nil, fmt.Errorf("node %q: an id is required to delete", ir.Name)
	}
	path := gmailAPIRoot + "/users/me/" + collection + "/" + url.PathEscape(id)
	if _, _, err := executor.google.do(ctx, request, ir, GmailCredentialType, http.MethodDelete, path, nil, nil); err != nil {
		// A credential does not ask for this scope by itself: it is all that an
		// account can do with its mail.
		var refusal *GoogleAPIError
		if (collection == "messages" || collection == "threads") && errors.As(err, &refusal) && refusal.Status == http.StatusForbidden &&
			refusal.Reason != googleerr.APIOff && refusal.Account == nil {
			refusal.Hint = fmt.Sprintf("Deleting mail for good needs the scope %s: add it to Scope in the credential and press Connect again, "+
				"or put the mail in the trash, by adding the label TRASH", credentials.GmailDeleteScope)
		}
		return nil, err
	}
	return []workflow.Item{{JSON: map[string]any{"success": true}, Paired: item.Paired}}, nil
}

// --- Threads ------------------------------------------------------------------------

func (executor *GmailExecutor) getThread(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, threadID string) ([]workflow.Item, error) {
	if threadID == "" {
		return nil, fmt.Errorf("node %q: threadId is required", ir.Name)
	}
	query := url.Values{}
	query.Set("format", "full")
	var thread map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/threads/"+url.PathEscape(threadID), query, nil, &thread); err != nil {
		return nil, err
	}
	rawMessages, _ := thread["messages"].([]any)
	messages := make([]workflow.Item, 0, len(rawMessages))
	for _, entry := range rawMessages {
		raw, _ := entry.(map[string]any)
		produced, err := executor.messageItem(ctx, ir, request, raw, item)
		if err != nil {
			return nil, err
		}
		messages = append(messages, produced)
	}
	if boolValue(gmailOptions(ir)["returnOnlyMessages"]) {
		if len(messages) == 0 {
			return nothingFound(ir, item), nil
		}
		return messages, nil
	}
	out := workflow.Item{JSON: map[string]any{}, Paired: item.Paired}
	for key, value := range thread {
		out.JSON[key] = value
	}
	list, files := make([]any, 0, len(messages)), map[string]workflow.BinaryRef{}
	for _, message := range messages {
		list = append(list, message.JSON)
		for key, reference := range message.Binary {
			files[fmt.Sprintf("%s_%d", key, len(list)-1)] = reference
		}
	}
	out.JSON["messages"] = list
	if len(files) > 0 {
		out.Binary = files
	}
	return []workflow.Item{out}, nil
}

func (executor *GmailExecutor) listThreads(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	if err := checkGmailFilterTimes(ir); err != nil {
		return nil, err
	}
	listed, err := executor.collect(ctx, ir, request, "/users/me/threads", gmailListParams(ir, request), "threads")
	if err != nil {
		return nil, err
	}
	if len(listed) == 0 {
		return nothingFound(ir, item), nil
	}
	items := make([]workflow.Item, 0, len(listed))
	for _, thread := range listed {
		items = append(items, workflow.Item{JSON: thread, Paired: item.Paired})
	}
	return items, nil
}

// --- Drafts -------------------------------------------------------------------------

// createDraft saves a message as a draft. n8n names the draft's recipient
// options.sendTo; this node's own `to` works too. options.threadId files it
// in a thread.
func (executor *GmailExecutor) createDraft(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	options := gmailOptions(ir)
	to := gmailAddressText(ir.Parameters["to"])
	if to == "" {
		to = gmailAddressText(options["sendTo"])
	}
	subject := strings.TrimSpace(textValue(ir.Parameters["subject"], ""))
	body := textValue(ir.Parameters["message"], "")
	outgoing, err := executor.composeMail(ctx, ir, item, request, to, subject, body)
	if err != nil {
		return nil, err
	}
	threadID := strings.TrimSpace(textValue(options["threadId"], ""))
	if threadID != "" {
		outgoing.inReplyTo, outgoing.references = executor.lastInThread(ctx, ir, request, threadID)
	}
	message, err := outgoing.request(ir, threadID, true)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, gmailAPIRoot+"/users/me/drafts", nil, message, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

// lastInThread is what a mail names to answer the last message of a thread: its
// Message-ID, and the references up to it. Gmail files a mail in a thread by
// these headers as well as by the thread's ID, and the recipient's mail program
// has only them. They are empty when the thread cannot be read: a credential
// that may only write drafts still writes one.
func (executor *GmailExecutor) lastInThread(ctx context.Context, ir workflow.IRNode, request engine.Request, threadID string) (inReplyTo, references string) {
	query := url.Values{"format": {"metadata"}, "metadataHeaders": {"Message-ID", "References"}}
	var thread struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/threads/"+url.PathEscape(threadID), query, nil, &thread); err != nil {
		return "", ""
	}
	for _, message := range thread.Messages {
		if slices.Contains(stringList(message["labelIds"]), "DRAFT") {
			continue
		}
		payload, _ := message["payload"].(map[string]any)
		headers := gmailHeaderMap(payload)
		if id := gmailUnfold(textValue(headers["message-id"], "")); id != "" {
			inReplyTo, references = id, gmailReferences(headers, id)
		}
	}
	return inReplyTo, references
}

// gmailReferences are the References of an answer to a message: those it has
// itself, and its own ID.
func gmailReferences(headers map[string]any, messageID string) string {
	return strings.Join(append(strings.Fields(textValue(headers["references"], "")), messageID), " ")
}

func (executor *GmailExecutor) getDraft(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, draftID string) ([]workflow.Item, error) {
	if draftID == "" {
		return nil, fmt.Errorf("node %q: messageId (the draft's ID) is required", ir.Name)
	}
	query := url.Values{}
	query.Set("format", "full")
	var draft map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/drafts/"+url.PathEscape(draftID), query, nil, &draft); err != nil {
		return nil, err
	}
	message, _ := draft["message"].(map[string]any)
	if message == nil {
		message = map[string]any{}
	}
	produced, err := executor.messageItem(ctx, ir, request, message, item)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{}
	for key, value := range produced.JSON {
		fields[key] = value
	}
	fields["messageId"] = message["id"]
	fields["id"] = textValue(draft["id"], draftID)
	produced.JSON = fields
	return []workflow.Item{produced}, nil
}

func (executor *GmailExecutor) listDrafts(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	params := url.Values{}
	if boolValue(gmailOptions(ir)["includeSpamTrash"]) {
		params.Set("includeSpamTrash", "true")
	}
	listed, err := executor.collect(ctx, ir, request, "/users/me/drafts", params, "drafts")
	if err != nil {
		return nil, err
	}
	items := make([]workflow.Item, 0, len(listed))
	for _, draft := range listed {
		produced, err := executor.getDraft(ctx, ir, item, request, textValue(draft["id"], ""))
		if err != nil {
			return nil, err
		}
		items = append(items, produced...)
	}
	if len(items) == 0 {
		return nothingFound(ir, item), nil
	}
	return items, nil
}

// --- Labels -------------------------------------------------------------------------

func (executor *GmailExecutor) createLabel(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	name := strings.TrimSpace(textValue(ir.Parameters["name"], ""))
	if name == "" {
		return nil, fmt.Errorf("node %q: name is required to create a label", ir.Name)
	}
	options := gmailOptions(ir)
	body := map[string]any{
		"name":                  name,
		"labelListVisibility":   textValue(options["labelListVisibility"], "labelShow"),
		"messageListVisibility": textValue(options["messageListVisibility"], "show"),
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodPost, gmailAPIRoot+"/users/me/labels", nil, body, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

func (executor *GmailExecutor) getLabel(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	labelID := locatorValue(ir.Parameters["labelId"])
	if labelID == "" {
		return nil, fmt.Errorf("node %q: labelId is required", ir.Name)
	}
	var payload map[string]any
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/labels/"+url.PathEscape(labelID), nil, nil, &payload); err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: payload, Paired: item.Paired}}, nil
}

func (executor *GmailExecutor) listLabels(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	limit, err := gmailLimit(ir)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Labels []map[string]any `json:"labels"`
	}
	if err := executor.google.json(ctx, request, ir, GmailCredentialType, http.MethodGet, gmailAPIRoot+"/users/me/labels", nil, nil, &payload); err != nil {
		return nil, err
	}
	items := make([]workflow.Item, 0, len(payload.Labels))
	for _, label := range payload.Labels {
		if len(items) >= limit {
			break
		}
		items = append(items, workflow.Item{JSON: label, Paired: item.Paired})
	}
	if len(items) == 0 {
		return nothingFound(ir, item), nil
	}
	return items, nil
}
