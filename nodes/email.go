package nodes

// The email pair n8n's failure-alerting channel runs on: Send Email over
// SMTP, and the IMAP Email Trigger on the leased poll framework (FEAT-sz4ddp).
//
// The sending node speaks through internal/mail, which applies the
// deployment's outbound policy to the dial the way every HTTP request has it
// applied, upgrades with STARTTLS or connects with TLS per the credential,
// and builds the MIME message itself — text and HTML as alternatives when
// both are set, attachments from the item's binary properties. The parameter
// keys are n8n's Send Email v2 own (fromEmail, toEmail, emailFormat, text,
// html, options.fileAttachments), so an imported node's stored parameters
// carry across, and the legacy v1 spellings — ccEmail and bccEmail at the top
// level, attachments as a plain list — are read at run time the way a renamed
// parameter always is: both keys, the new one first.
//
// The trigger polls a mailbox with a UID watermark on the same leased cursor
// framework the Gmail and Google triggers use, so two replicas cannot emit
// one mail twice. It speaks the small IMAP client in internal/mail: select,
// search above the watermark, fetch without marking seen, then mark seen only
// when the node's action says to.
import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/quotedprintable"
	netmail "net/mail"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html/charset"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/mail"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/poller"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	EmailSendExecutorID     = "core.emailSend"
	EmailReadImapExecutorID = "core.emailReadImap"

	EmailSendNodeType     = "kilasflow.emailSend"
	EmailReadImapNodeType = "kilasflow.emailReadImap"

	// The Send Email node's operations, in n8n's spelling. A node that names
	// none sends, as every one did before there were two.
	emailSendOperation        = "send"
	emailSendAndWaitOperation = "sendAndWait"

	// SMTPCredentialType and IMAPCredentialType are n8n's own credential IDs,
	// so an imported workflow that names `smtp` or `imap` finds a type of
	// exactly that name — the same rule every provider credential here
	// follows.
	SMTPCredentialType = "smtp"
	IMAPCredentialType = "imap"
)

// The IMAP trigger's formats, under n8n's values. n8n also offers `resolved`,
// which resolves the full mail into items with attachments as binary; this
// server's poll framework has no binary store, so the importer downgrades it
// to simple and the node offers only the two it runs.
const (
	imapFormatSimple = "simple"
	imapFormatRaw    = "raw"
)

// maxEmailAttachmentBytes bounds one attachment read into memory. A mail with
// a larger part is refused by name rather than buffered whole.
const maxEmailAttachmentBytes = 10 << 20

// imapPollBatch caps how many messages one tick fetches, the same budget
// n8n's trigger works to: a mailbox that received a thousand mails overnight
// drains over several ticks instead of holding the lease for all of them.
const imapPollBatch = 20

func emailSendNode() node.Definition {
	sends := []node.VisibilityCondition{{Key: "operation", Equals: emailSendOperation}}
	waits := []node.VisibilityCondition{{Key: "operation", Equals: emailSendAndWaitOperation}}
	return node.Definition{
		Type:        EmailSendNodeType,
		Version:     workflow.V(1),
		DisplayName: "Send Email",
		Description: "Sends an email over SMTP: text or HTML, with attachments from the workflow's binary data. " +
			"Can also ask a question by email and wait for the answer.",
		Category:    "Communication",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "emailSend"},
		IconLight:   emailArtwork("send"),
		IconColor:   "#0f766e",
		Subtitle:    "{{ $parameter.emailFormat }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: SMTPCredentialType, Required: true}},
		Parameters: append([]node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: emailSendOperation,
				Options: []node.PropertyOption{
					{Label: "Send", Value: emailSendOperation},
					{Label: "Send and wait for response", Value: emailSendAndWaitOperation},
				},
				Description: "Send and Wait mails one question with links to answer it, for the whole input. " +
					"The workflow continues when somebody answers.",
			},
			{
				Key: "fromEmail", Label: "From email", Kind: node.PropertyString, Required: true,
				Description: "The sender's address, optionally with a name: Ops <ops@example.test>.",
			},
			{
				Key: "toEmail", Label: "To email", Kind: node.PropertyString, Required: true,
				Description: "The recipient's address. Several can be comma-separated.",
			},
			{Key: "subject", Label: "Subject", Kind: node.PropertyString},
			{
				Key: "message", Label: "Message", Kind: node.PropertyString, Required: true,
				TypeOptions: &node.TypeOptions{Rows: 5},
				Description: "The question, as plain text. The links to answer it follow. Supports expressions.",
				VisibleWhen: waits,
			},
			{
				Key: "emailFormat", Label: "Email format", Kind: node.PropertyOptions, Default: "html",
				Options: []node.PropertyOption{
					{Label: "Text", Value: "text"},
					{Label: "HTML", Value: "html"},
					{Label: "Both", Value: "both"},
				},
				Description: "Send the message as plain text, as HTML, or as both — the recipient's client picks.",
				VisibleWhen: sends,
			},
			{
				Key: "text", Label: "Text", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 5},
				Description: "The plain-text body. Supports expressions.",
				VisibleWhen: []node.VisibilityCondition{sends[0], {Key: "emailFormat", Equals: "text"}, {Key: "emailFormat", Equals: "both"}},
			},
			{
				Key: "html", Label: "HTML", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 5},
				Description: "The HTML body. Supports expressions.",
				VisibleWhen: []node.VisibilityCondition{sends[0], {Key: "emailFormat", Equals: "html"}, {Key: "emailFormat", Equals: "both"}},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "ccEmail", Label: "CC email", Kind: node.PropertyString, Description: "Carbon-copy recipients, comma-separated.", VisibleWhen: sends},
					{Key: "bccEmail", Label: "BCC email", Kind: node.PropertyString, Description: "Blind carbon-copy recipients, comma-separated. They receive the mail but no header names them.", VisibleWhen: sends},
					{Key: "replyTo", Label: "Reply to", Kind: node.PropertyString, Description: "The address replies go to.", VisibleWhen: sends},
					{
						Key: "attachments", Label: "Attachments (inline)", Kind: node.PropertyString,
						Description: "Binary properties to embed in the body, comma-separated. Reference them in the HTML via cid:propertyName.",
						VisibleWhen: sends,
					},
					{
						Key: "fileAttachments", Label: "Attachments (file)", Kind: node.PropertyString,
						Description: "Binary properties to attach as files, comma-separated.",
						VisibleWhen: sends,
					},
					{
						Key: "allowUnauthorizedCerts", Label: "Ignore SSL issues (insecure)", Kind: node.PropertyBoolean, Default: false,
						Description: "Connect even if the server's certificate cannot be verified.",
					},
					{
						Key: "limitWaitTime", Label: "Limit wait time", Kind: node.PropertyFixedCollection,
						Description: "How long to wait for the answer, 7 days at most. When the limit passes the workflow goes on with this node's items. " +
							"Without a limit, a question nobody answers fails the run after 7 days.",
						VisibleWhen: waits,
						Groups:      []node.PropertyGroup{{Key: "values", Label: "Limit", Fields: sendAndWaitLimitFields()}},
					},
					{
						Key: "appendAttribution", Label: "Append attribution", Kind: node.PropertyBoolean, Default: true,
						Description: "End the mail and the answer page with a line that says KilasFlow sent it.",
						VisibleWhen: waits,
					},
					{Key: "messageButtonLabel", Label: "Message button label", Kind: node.PropertyString, Description: "The link in the mail when the answer is a text or a form. Respond when empty.", VisibleWhen: waits},
					{Key: "responseFormTitle", Label: "Response form title", Kind: node.PropertyString, Description: "The subject when empty.", VisibleWhen: waits},
					{Key: "responseFormDescription", Label: "Response form description", Kind: node.PropertyString, Description: "The message when empty.", VisibleWhen: waits},
					{Key: "responseFormButtonLabel", Label: "Response form button label", Kind: node.PropertyString, Description: "Submit when empty.", VisibleWhen: waits},
				},
			},
		}, sendAndWaitAnswerProperties()...),
		SharedSettings: sharedSettings(),
		ExecutorID:     EmailSendExecutorID,
		WholeBatchFor:  emailIsSendAndWait,
		Validate:       validateEmailSend,
	}
}

func emailReadImapNode() node.Definition {
	return node.Definition{
		Type:        EmailReadImapNodeType,
		Version:     workflow.V(1),
		DisplayName: "Email Trigger (IMAP)",
		Description: "Starts a workflow when a new email arrives in a mailbox. Each email starts the workflow once.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "emailInbox"},
		IconLight:   emailArtwork("inbox"),
		IconColor:   "#16a34a",
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: IMAPCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{Key: "mailbox", Label: "Mailbox name", Kind: node.PropertyString, Default: "INBOX"},
			{
				Key: "postProcessAction", Label: "Action", Kind: node.PropertyOptions, Default: "read",
				Options: []node.PropertyOption{
					{Label: "Mark as read", Value: "read"},
					{Label: "Nothing", Value: "nothing"},
				},
				Description: "What to do after a message is emitted. Nothing means an unread message is emitted again on the next poll.",
			},
			{
				Key: "format", Label: "Format", Kind: node.PropertyOptions, Default: imapFormatSimple,
				Options: []node.PropertyOption{
					{Label: "Simple", Value: imapFormatSimple},
					{Label: "RAW", Value: imapFormatRaw},
				},
				Description: "Simple emits headers, text and HTML; RAW emits the whole message base64url-encoded.",
			},
			pollTimesProperty(),
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     EmailReadImapExecutorID,
		ValidateNew:    validatePollTimes,
	}
}

func validateEmailSend(n workflow.Node) error {
	if strings.TrimSpace(n.Credentials[SMTPCredentialType]) == "" {
		return fmt.Errorf("a %s credential holding the server and login is required", SMTPCredentialType)
	}
	// Anything but these is refused rather than run as a send, which would fail
	// for want of a body or mail one the node still holds from an earlier
	// setting. An expression is refused with it, because the operation is read
	// as it is stored.
	if resource := n.Parameters["resource"]; resource != nil && resource != "" && resource != "email" {
		return fmt.Errorf("resource %v is not supported: this node sends mail and nothing else", resource)
	}
	switch operation := n.Parameters["operation"]; operation {
	case nil, "", emailSendOperation:
	case emailSendAndWaitOperation:
		if err := validateSendAndWaitForm(n.Parameters); err != nil {
			return err
		}
	default:
		if expression.IsExpression(operation) {
			return fmt.Errorf("operation cannot be an expression: choose send or sendAndWait")
		}
		return fmt.Errorf("operation %v is not supported: use send or sendAndWait", operation)
	}
	for _, key := range []string{"fromEmail", "toEmail"} {
		if strings.TrimSpace(statementText(n.Parameters, key)) == "" && !expression.IsExpression(n.Parameters[key]) {
			return fmt.Errorf("%s is required", key)
		}
	}
	switch format := statementText(n.Parameters, "emailFormat"); format {
	case "", "text", "html", "both":
	default:
		return fmt.Errorf("emailFormat %q is not supported", format)
	}
	// A line break in a header value would start a header the author never
	// chose — a Bcc to somebody else. The values can come from a webhook.
	for _, key := range []string{"fromEmail", "toEmail", "subject"} {
		if value, isText := n.Parameters[key].(string); isText && !expression.IsExpression(value) &&
			strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("%s contains a line break, which would start another mail header", key)
		}
	}
	for _, key := range []string{"ccEmail", "bccEmail", "replyTo"} {
		for _, value := range []any{n.Parameters[key], mapValue(n.Parameters["options"])[key]} {
			if text, isText := value.(string); isText && !expression.IsExpression(text) &&
				strings.ContainsAny(text, "\r\n") {
				return fmt.Errorf("%s contains a line break, which would start another mail header", key)
			}
		}
	}
	return nil
}

// emailIsSendAndWait reports whether the node asks a question and waits, once
// for its whole input, rather than sending a mail for each item.
func emailIsSendAndWait(parameters map[string]any) bool {
	return parameters["operation"] == emailSendAndWaitOperation
}

// EmailSendExecutor sends one message per item through internal/mail.
type EmailSendExecutor struct {
	policy safehttp.Policy
}

// NewEmailSendExecutor builds the node from the deployment's outbound policy.
func NewEmailSendExecutor(policy safehttp.Policy) *EmailSendExecutor {
	return &EmailSendExecutor{policy: policy}
}

func (executor *EmailSendExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if emailIsSendAndWait(ir.Parameters) {
		return executor.sendAndWait(ctx, ir, input, request)
	}
	credential, err := resolveMailCredential(ctx, ir, request, SMTPCredentialType)
	if err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{}}
	}
	output := make([]workflow.Item, 0, len(items))
	var files engine.HeldFiles
	defer files.Release(ctx)
	for index, item := range items {
		resolved, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
		if err != nil {
			return nil, sentBefore(ir.Name, request, index, len(items), fmt.Errorf("node %q: %w", ir.Name, err))
		}
		named, inline := emailAttachmentNames(resolved, mapValue(resolved["options"]))
		if err := files.Hold(ctx, request.Binaries, emailCopies, maxEmailAttachmentBytes, attachedFiles(item, append(named, inline...)...)...); err != nil {
			return nil, sentBefore(ir.Name, request, index, len(items), fmt.Errorf("node %q: read the attachments: %w", ir.Name, err))
		}
		produced, err := executor.sendItem(ctx, &files, ir, resolved, item, request, credential)
		if err != nil {
			return nil, sentBefore(ir.Name, request, index, len(items), err)
		}
		output = append(output, produced)
	}
	return workflow.NodeOutput{output}, nil
}

func (executor *EmailSendExecutor) sendItem(ctx context.Context, files *engine.HeldFiles, ir workflow.IRNode, resolved map[string]any, item workflow.Item, request engine.Request, credential engine.Credential) (workflow.Item, error) {
	from := strings.TrimSpace(textValue(resolved["fromEmail"], ""))
	options := mapValue(resolved["options"])
	to := emailAddresses(textValue(resolved["toEmail"], ""))
	// n8n's v1 kept CC and BCC at the top level; v2 moved them into options.
	// Both are read, the newer spelling first.
	cc := append(emailAddresses(textValue(resolved["ccEmail"], "")), emailAddresses(textValue(options["ccEmail"], ""))...)
	bcc := append(emailAddresses(textValue(resolved["bccEmail"], "")), emailAddresses(textValue(options["bccEmail"], ""))...)
	replyTo := strings.TrimSpace(textValue(options["replyTo"], ""))
	subject := textValue(resolved["subject"], "")
	textBody := textValue(resolved["text"], "")
	htmlBody := textValue(resolved["html"], "")
	// The body of the other format is one the node holds from before its
	// Email format was changed, and the form no longer shows it. It is sent
	// only by a node that has none in the format it names, and never in place
	// of one that came out empty.
	format := textValue(resolved["emailFormat"], "")
	switch {
	case format == "text" && chainParameterSet(ir.Parameters["text"]):
		htmlBody = ""
	case format == "html" && chainParameterSet(ir.Parameters["html"]):
		textBody = ""
	default:
		format = "text or html"
	}

	if from == "" {
		return workflow.Item{}, fmt.Errorf("node %q: fromEmail is required", ir.Name)
	}
	if len(to) == 0 {
		return workflow.Item{}, fmt.Errorf("node %q: toEmail is required", ir.Name)
	}
	if strings.TrimSpace(textBody) == "" && strings.TrimSpace(htmlBody) == "" {
		return workflow.Item{}, fmt.Errorf("node %q: the message has no body: %s is empty", ir.Name, format)
	}
	attachments, err := emailAttachments(ir, item, request, resolved, options)
	if err != nil {
		return workflow.Item{}, err
	}
	recipients := append(append([]string{}, to...), append(cc, bcc...)...)
	messageID := newMessageID(from)
	if err := executor.deliver(ctx, files, ir, credential, options, recipients, emailMessage{
		from: from, to: to, cc: cc, replyTo: replyTo,
		subject: subject, text: textBody, html: htmlBody,
		messageID: messageID, attachments: attachments,
	}); err != nil {
		return workflow.Item{}, err
	}
	return workflow.Item{JSON: map[string]any{
		"accepted":  toAny(envelopeRecipients(recipients)),
		"rejected":  []any{},
		"messageId": messageID,
		"envelope":  map[string]any{"from": envelopeAddress(from), "to": toAny(envelopeRecipients(recipients))},
		"response":  "accepted by the server",
	}, Paired: item.Paired}, nil
}

// deliver hands one message to the credential's server for every recipient,
// the blind copies among them, which no header names. The recipients are as the
// author wrote them, names included: a line break in a name reaches a header.
func (executor *EmailSendExecutor) deliver(ctx context.Context, files *engine.HeldFiles, ir workflow.IRNode, credential engine.Credential, options map[string]any,
	recipients []string, outgoing emailMessage) error {
	for _, header := range append(
		[]struct{ key, value string }{{"fromEmail", outgoing.from}, {"subject", outgoing.subject}, {"replyTo", outgoing.replyTo}},
		recipientsWithNames(recipients)...) {
		if strings.ContainsAny(header.value, "\r\n") {
			return fmt.Errorf("node %q: %s contains a line break, which would start another mail header", ir.Name, header.key)
		}
	}
	message, err := buildEmailMessage(outgoing)
	if err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}
	// Only the mail is left while the server is waited for.
	files.Keep(ctx, int64(len(message)))
	settings := mail.SMTPSettings{
		Host: credential.Fields["host"], Port: credential.Fields["port"],
		Secure: credentialBool(credential.Fields["secure"], true),
		User:   credential.Fields["user"], Password: credential.Fields["password"],
		DisableStartTLS: credentialBool(credential.Fields["disableStartTls"], false),
		InsecureCerts:   credentialBool(textValue(options["allowUnauthorizedCerts"], ""), false),
		From:            envelopeAddress(outgoing.from), Recipients: envelopeRecipients(recipients),
		Message: message, Policy: executor.policy, AllowedHost: credential.AllowsHost,
	}
	if err := awaiting.For(ctx, int64(len(message)), func() error { return mail.Send(ctx, settings) }); err != nil {
		return fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return nil
}

// sendAndWait mails a question with links to answer it and parks the run until
// somebody does: Gmail's send and wait over SMTP, with the same mail, page,
// limit and output (send_and_wait.go, gmail_send_and_wait.go).
//
// It sends once for the node, read against the first item, as n8n does. A
// question may go to several people; the first answer is the one that counts.
func (executor *EmailSendExecutor) sendAndWait(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := sendAndWaitRefusesUnrunnable(ir, request); err != nil {
		return nil, err
	}
	first := workflow.Item{JSON: map[string]any{}}
	if items := input["main"]; len(items) > 0 {
		first = items[0]
	}
	parameters, err := expression.Resolve(ir.Parameters, expressionContext(first, input, request, 0))
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	// Everything that can refuse is read before the mail goes: a mail whose
	// links could never be answered must not be sent.
	from := strings.TrimSpace(textValue(parameters["fromEmail"], ""))
	to := emailAddresses(textValue(parameters["toEmail"], ""))
	if from == "" || len(to) == 0 {
		return nil, fmt.Errorf("node %q: send and wait needs fromEmail and toEmail", ir.Name)
	}
	subject := strings.TrimSpace(textValue(parameters["subject"], ""))
	message := strings.TrimSpace(textValue(parameters["message"], ""))
	plan, err := planSendAndWait(ir, parameters, request, "mail", subject, message, gmailSendAndWaitChannel)
	if err != nil {
		return nil, err
	}
	credential, err := resolveMailCredential(ctx, ir, request, SMTPCredentialType)
	if err != nil {
		return nil, err
	}
	if err := executor.deliver(ctx, &engine.HeldFiles{}, ir, credential, mapValue(parameters["options"]), to, emailMessage{
		from: from, to: to, subject: subject, messageID: newMessageID(from),
		html: gmailSendAndWaitBody(message, plan.buttons, plan.attribution),
	}); err != nil {
		return nil, err
	}
	return nil, plan.suspend()
}

func recipientsWithNames(groups ...[]string) []struct{ key, value string } {
	out := []struct{ key, value string }{}
	for _, group := range groups {
		for _, address := range group {
			out = append(out, struct{ key, value string }{"a recipient", address})
		}
	}
	return out
}

func toAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

// resolveMailCredential reads and checks the node's own mail credential: type
// checked, fields read, and never carried anywhere but into the mail client.
func resolveMailCredential(ctx context.Context, ir workflow.IRNode, request engine.Request, credentialType string) (engine.Credential, error) {
	if request.Credentials == nil {
		return engine.Credential{}, fmt.Errorf("node %q: credentials are not available in this runtime", ir.Name)
	}
	resolved, found, err := request.ResolveAttachedCredential(ctx, ir, credentialType)
	if err != nil {
		return engine.Credential{}, err
	}
	if !found {
		return engine.Credential{}, triggerproblem.As(triggerproblem.CredentialMissing,
			fmt.Errorf("node %q: a %s credential holding the server and login is required", ir.Name, credentialType))
	}
	if resolved.Type != credentialType {
		return engine.Credential{}, triggerproblem.As(triggerproblem.CredentialUnusable,
			fmt.Errorf("node %q: credential %q is a %s credential, which this node cannot authenticate with", ir.Name, resolved.Name, resolved.Type))
	}
	if strings.TrimSpace(resolved.Fields["host"]) == "" {
		return engine.Credential{}, triggerproblem.As(triggerproblem.CredentialUnusable, fmt.Errorf("node %q: credential %q names no host", ir.Name, resolved.Name))
	}
	return resolved, nil
}

// credentialBool reads a boolean the credential stored as a string, defaulting
// when the field is absent — the SMTP and IMAP credentials keep their TLS
// switches this way.
func credentialBool(value string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	}
	return fallback
}

// emailAddresses splits a comma-separated recipient list, dropping empties. A
// comma inside a quoted name or a comment belongs to its entry: "Doe, Jane"
// <jane@example.test> is one recipient. A list whose quotes or parentheses do
// not close has no such inside, and splits at every comma.
func emailAddresses(value string) []string {
	quoted, escaped, comments, start := false, false, 0, 0
	entries := []string{}
	for index, char := range value {
		switch {
		case escaped:
			escaped = false
		case char == '\\' && (quoted || comments > 0):
			escaped = true
		case char == '"' && comments == 0:
			quoted = !quoted
		case quoted:
		case char == '(':
			comments++
		case char == ')' && comments > 0:
			comments--
		case char == ',' && comments == 0:
			entries = append(entries, value[start:index])
			start = index + 1
		}
	}
	entries = append(entries, value[start:])
	if quoted || comments > 0 {
		entries = strings.Split(value, ",")
	}
	addresses := []string{}
	for _, entry := range entries {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			addresses = append(addresses, trimmed)
		}
	}
	return addresses
}

// envelopeRecipients are the bare addresses of a recipient list, which is what
// a mail server is told: a name with one belongs in the header alone. An entry
// with neither a name nor a comment is passed on as it is written.
func envelopeRecipients(recipients []string) []string {
	addresses := make([]string, 0, len(recipients))
	for _, recipient := range recipients {
		address := envelopeAddress(recipient)
		if strings.ContainsAny(recipient, "<(") {
			if parsed, err := netmail.ParseAddress(recipient); err == nil {
				// Written back rather than taken as it is, which would lose
				// the quotes of a quoted local part.
				address = strings.Trim((&netmail.Address{Address: parsed.Address}).String(), "<>")
			}
		}
		addresses = append(addresses, address)
	}
	return addresses
}

// headerRecipients is a recipient list as a header carries it: as written, but
// for a name that is not plain ASCII, which a header has to encode.
func headerRecipients(recipients []string) string {
	written := make([]string, 0, len(recipients))
	for _, recipient := range recipients {
		if strings.ContainsFunc(recipient, func(char rune) bool { return char > unicode.MaxASCII }) {
			if parsed, err := netmail.ParseAddress(recipient); err == nil && parsed.Name != "" {
				recipient = parsed.String()
			}
		}
		written = append(written, recipient)
	}
	return strings.Join(written, ", ")
}

// envelopeAddress extracts the bare address from a value that may carry a
// display name: "Ops <ops@example.test>" → "ops@example.test".
func envelopeAddress(value string) string {
	if open := strings.LastIndex(value, "<"); open >= 0 {
		if close := strings.Index(value[open:], ">"); close > 0 {
			return strings.TrimSpace(value[open+1 : open+close])
		}
	}
	return strings.TrimSpace(value)
}

// newMessageID mints one RFC 5322 message id from random bytes, under the
// sender's own domain — the shape every mail client expects.
func newMessageID(from string) string {
	buffer := make([]byte, 16)
	_, _ = rand.Read(buffer)
	domain := "kilasflow.local"
	if address := envelopeAddress(from); strings.Contains(address, "@") {
		if candidate := strings.ToLower(strings.TrimSpace(address[strings.LastIndex(address, "@")+1:])); candidate != "" {
			domain = candidate
		}
	}
	return "<" + hex.EncodeToString(buffer) + "@" + domain + ">"
}

// emailAttachment is one binary property dressed as a MIME part.
type emailAttachment struct {
	// contentID, when set, makes the part inline and referenceable from the
	// HTML as cid:<contentID>.
	contentID   string
	fileName    string
	mediaType   string
	contents    []byte
	disposition string
}

// emailCopies is how often an attachment is in memory at once: as it is, and as the text
// in the mail, which is a third longer.
const emailCopies = 2.5

// emailAttachmentNames are the binary fields to send as files and those to show in the
// text.
func emailAttachmentNames(resolved, options map[string]any) (named, inline []string) {
	named = append(
		splitBinaryList(textValue(options["fileAttachments"], "")),
		splitBinaryList(textValue(resolved["attachments"], ""))...,
	)
	return named, splitBinaryList(textValue(options["attachments"], ""))
}

// emailAttachments reads the binary properties the node names: v2's
// options.fileAttachments (files) and options.attachments (inline), plus the
// v1 top-level `attachments` list, which named files.
func emailAttachments(ir workflow.IRNode, item workflow.Item, request engine.Request, resolved, options map[string]any) ([]emailAttachment, error) {
	fileProperties, inlineProperties := emailAttachmentNames(resolved, options)
	if len(fileProperties) == 0 && len(inlineProperties) == 0 {
		return nil, nil
	}
	attachments := []emailAttachment{}
	read := func(property string, contentID string, disposition string) error {
		reference, present := item.Binary[property]
		if !present {
			return fmt.Errorf("node %q: reads binary %q, which the item does not carry", ir.Name, property)
		}
		if request.Binaries == nil {
			return fmt.Errorf("node %q: reads binary %q, but this run has no binary store", ir.Name, property)
		}
		body, stored, err := request.Binaries.Get(reference.ID)
		if err != nil {
			return fmt.Errorf("node %q: read attachment %q: %w", ir.Name, property, err)
		}
		defer body.Close()
		contents, readErr := readWhole(body, stored.Size, maxEmailAttachmentBytes)
		if readErr != nil {
			return fmt.Errorf("node %q: read attachment %q: %w", ir.Name, property, readErr)
		}
		if len(contents) > maxEmailAttachmentBytes {
			return fmt.Errorf("node %q: reads binary %q, which is larger than the %d MiB one attachment may be",
				ir.Name, property, maxEmailAttachmentBytes>>20)
		}
		name := strings.TrimSpace(reference.FileName)
		if name == "" {
			name = property
		}
		// A name holding a line break would break the part's own headers; the
		// property key is the honest fallback.
		if strings.ContainsAny(name, "\r\n") {
			name = property
		}
		media := reference.MediaType
		if media == "" {
			media = "application/octet-stream"
		}
		attachments = append(attachments, emailAttachment{
			contentID: contentID, fileName: name, mediaType: media,
			contents: contents, disposition: disposition,
		})
		return nil
	}
	for _, property := range fileProperties {
		if err := read(property, "", "attachment"); err != nil {
			return nil, err
		}
	}
	for _, property := range inlineProperties {
		if err := read(property, property, "inline"); err != nil {
			return nil, err
		}
	}
	return attachments, nil
}

// splitBinaryList splits a comma-separated list of binary property names.
func splitBinaryList(value string) []string {
	properties := []string{}
	for _, entry := range strings.Split(value, ",") {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			properties = append(properties, trimmed)
		}
	}
	return properties
}

// emailMessage is everything one outgoing mail carries.
type emailMessage struct {
	from, replyTo, subject string
	to, cc                 []string
	text, html             string
	messageID              string
	attachments            []emailAttachment
}

// buildEmailMessage assembles the RFC 5322 message: headers, then the body as
// alternatives when both text and HTML are set, then attachments — base64
// throughout, so nothing depends on the transport being 8-bit clean.
func buildEmailMessage(message emailMessage) ([]byte, error) {
	var out bytes.Buffer
	out.Grow(attachmentsText(message.attachments))
	write := func(format string, arguments ...any) {
		_, _ = fmt.Fprintf(&out, format+"\r\n", arguments...)
	}
	write("From: %s", headerRecipients([]string{message.from}))
	write("To: %s", headerRecipients(message.to))
	if len(message.cc) > 0 {
		write("Cc: %s", headerRecipients(message.cc))
	}
	// Bcc recipients are on the envelope only: a header naming them is the
	// leak the field exists to prevent.
	if message.replyTo != "" {
		write("Reply-To: %s", headerRecipients(emailAddresses(message.replyTo)))
	}
	write("Subject: %s", mime.QEncoding.Encode("utf-8", message.subject))
	write("Date: %s", time.Now().Format(time.RFC1123Z))
	write("Message-ID: %s", message.messageID)
	write("MIME-Version: 1.0")

	bodyWriter := func() error {
		switch {
		case strings.TrimSpace(message.text) == "":
			write("Content-Type: text/html; charset=utf-8")
			write("Content-Transfer-Encoding: base64")
			write("")
			return writeBase64(&out, strings.NewReader(message.html))
		case strings.TrimSpace(message.html) == "":
			write("Content-Type: text/plain; charset=utf-8")
			write("Content-Transfer-Encoding: base64")
			write("")
			return writeBase64(&out, strings.NewReader(message.text))
		default:
			boundary := boundaryOf("alt")
			write("Content-Type: multipart/alternative; boundary=%q", boundary)
			write("")
			write("--%s", boundary)
			write("Content-Type: text/plain; charset=utf-8")
			write("Content-Transfer-Encoding: base64")
			write("")
			if err := writeBase64(&out, strings.NewReader(message.text)); err != nil {
				return err
			}
			write("--%s", boundary)
			write("Content-Type: text/html; charset=utf-8")
			write("Content-Transfer-Encoding: base64")
			write("")
			if err := writeBase64(&out, strings.NewReader(message.html)); err != nil {
				return err
			}
			write("--%s--", boundary)
			return nil
		}
	}

	if len(message.attachments) == 0 {
		if err := bodyWriter(); err != nil {
			return nil, err
		}
		return out.Bytes(), nil
	}
	boundary := boundaryOf("mixed")
	write("Content-Type: multipart/mixed; boundary=%q", boundary)
	write("")
	write("--%s", boundary)
	if err := bodyWriter(); err != nil {
		return nil, err
	}
	for _, attachment := range message.attachments {
		write("--%s", boundary)
		mediaType, parameters, err := mime.ParseMediaType(attachment.mediaType)
		if err != nil {
			mediaType, parameters = "application/octet-stream", map[string]string{}
		}
		parameters["name"] = attachment.fileName
		write("Content-Type: %s", emailPartHeader(mediaType, parameters))
		write("Content-Transfer-Encoding: base64")
		if attachment.contentID != "" {
			write("Content-ID: <%s>", attachment.contentID)
		}
		write("Content-Disposition: %s", emailPartHeader(attachment.disposition, map[string]string{"filename": attachment.fileName}))
		write("")
		if err := writeBase64(&out, bytes.NewReader(attachment.contents)); err != nil {
			return nil, err
		}
	}
	write("--%s--", boundary)
	return out.Bytes(), nil
}

// emailPartHeader is a part's header value with a file name in it. A plain name
// is quoted; any other is written so that every mail client reads it, where the
// bytes as they are would leave it to the client to guess.
func emailPartHeader(value string, parameters map[string]string) string {
	for _, key := range slices.Sorted(maps.Keys(parameters)) {
		parameter := parameters[key]
		if strings.ContainsFunc(parameter, func(char rune) bool { return char > unicode.MaxASCII || unicode.IsControl(char) }) {
			continue
		}
		value += fmt.Sprintf("; %s=%q", key, parameter)
		delete(parameters, key)
	}
	if len(parameters) == 0 {
		return value
	}
	_, encoded, _ := strings.Cut(mime.FormatMediaType("x/x", parameters), ";")
	return value + ";" + encoded
}

// writeBase64 writes what it reads wrapped at 76 characters, the line length every
// mail transport honours.
func writeBase64(out io.Writer, contents io.Reader) error {
	const lineBytes, most = 76 / 4 * 3, 500
	part, lines := make([]byte, lineBytes*most), make([]byte, 0, 78*most)
	for began := false; ; began = true {
		count, err := io.ReadFull(contents, part)
		ended := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !ended {
			return err
		}
		if count == 0 && began {
			return nil
		}
		lines = lines[:0]
		for rest := part[:count]; len(lines) == 0 || len(rest) > 0; {
			line := rest[:min(lineBytes, len(rest))]
			rest = rest[len(line):]
			lines = append(base64.StdEncoding.AppendEncode(lines, line), "\r\n"...)
		}
		if _, err := out.Write(lines); err != nil || ended {
			return err
		}
	}
}

// attachmentsText is a little more than the attachments take as text in a mail.
func attachmentsText(attachments []emailAttachment) int {
	size := 0
	for _, attachment := range attachments {
		size += len(attachment.contents)*4/3*78/76 + 1024
	}
	return size
}

// boundaryOf mints a MIME boundary no body is going to contain.
func boundaryOf(kind string) string {
	buffer := make([]byte, 12)
	_, _ = rand.Read(buffer)
	return "----kilasflow-" + kind + "-" + hex.EncodeToString(buffer)
}

// EmailReadImapTriggerExecutor emits the polled message on a manual run.
type EmailReadImapTriggerExecutor struct{}

func (EmailReadImapTriggerExecutor) Execute(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	item := request.Input
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	return workflow.NodeOutput{{item}}, nil
}

// EmailImapPoller fetches new messages above the UID watermark.
type EmailImapPoller struct {
	policy safehttp.Policy
}

// NewEmailImapPoller builds the IMAP trigger's poll handler.
func NewEmailImapPoller(policy safehttp.Policy) *EmailImapPoller {
	return &EmailImapPoller{policy: policy}
}

// imapPollCursor is the leased watermark: the mailbox's UIDVALIDITY and the
// highest UID already emitted. A mailbox recreated behind the same name gets
// a new validity, which resets the watermark rather than comparing UIDs from
// two different generations.
type imapPollCursor struct {
	UIDValidity uint32 `json:"uidValidity"`
	UID         uint32 `json:"uid"`
}

func (pollerHandler *EmailImapPoller) Poll(ctx context.Context, claim poller.Claim) ([]workflow.Item, string, error) {
	ir := irFromNode(claim.Node)
	credential, err := resolveMailCredential(ctx, ir, claim.Request, IMAPCredentialType)
	if err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	mailbox := strings.TrimSpace(textValue(claim.Node.Parameters["mailbox"], "INBOX"))
	if mailbox == "" {
		mailbox = "INBOX"
	}
	action := strings.ToLower(strings.TrimSpace(textValue(claim.Node.Parameters["postProcessAction"], "read")))
	format := strings.ToLower(strings.TrimSpace(textValue(claim.Node.Parameters["format"], imapFormatSimple)))
	if format == "" {
		format = imapFormatSimple
	}

	client, err := mail.DialIMAP(ctx, mail.IMAPSettings{
		Host: credential.Fields["host"], Port: credential.Fields["port"],
		Secure: credentialBool(credential.Fields["secure"], true),
		User:   credential.Fields["user"], Password: credential.Fields["password"],
		InsecureCerts: credentialBool(credential.Fields["allowUnauthorizedCerts"], false),
		Policy:        pollerHandler.policy, AllowedHost: credential.AllowsHost,
	})
	if err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	defer client.Close()

	info, err := client.Select(mailbox)
	if err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	var cursor imapPollCursor
	if strings.TrimSpace(claim.Cursor.Cursor) != "" {
		_ = json.Unmarshal([]byte(claim.Cursor.Cursor), &cursor)
	}
	// First poll, or a mailbox that was recreated: everything that exists now
	// is the baseline, and the next poll starts from its top.
	if cursor.UIDValidity == 0 || info.UIDValidity != cursor.UIDValidity {
		encoded, _ := json.Marshal(imapPollCursor{UIDValidity: info.UIDValidity, UID: highestBaseline(info)})
		return nil, string(encoded), nil
	}

	uids, err := client.SearchUIDsAfter(cursor.UID)
	if err != nil {
		return nil, claim.Cursor.Cursor, err
	}
	if len(uids) > imapPollBatch {
		uids = uids[:imapPollBatch]
		claim.LeaveBacklog()
	}
	items := make([]workflow.Item, 0, len(uids))
	highest := cursor.UID
	read := func(uid uint32) (mail.IMAPMessage, error) {
		message, err := client.FetchMessage(uid)
		if err == nil && action == "read" {
			err = client.MarkSeen(uid)
		}
		return message, err
	}
	for _, uid := range uids {
		message, err := read(uid)
		if err != nil && len(items) == 0 {
			return nil, claim.Cursor.Cursor, err
		}
		if err != nil {
			// A slow server can use up the poll's time in the middle of a batch.
			// What was read starts its runs now, and the next poll goes on
			// behind it, instead of reading the same messages again without end.
			encoded, _ := json.Marshal(imapPollCursor{UIDValidity: cursor.UIDValidity, UID: highest})
			claim.LeaveBacklog()
			return items, string(encoded), nil
		}
		highest = max(highest, uid)
		items = append(items, imapMessageItem(message, format))
	}
	// A tick that drained everything the search found may still sit below the
	// mailbox's top — messages deleted before this poll, say — so the
	// watermark moves to UIDNEXT minus one and the next poll reads only what
	// arrives after now. A capped tick keeps the UID it reached, so the rest
	// are fetched next time.
	if len(uids) < imapPollBatch && info.UIDNext > 1 && info.UIDNext-1 > highest {
		highest = info.UIDNext - 1
	}
	encoded, _ := json.Marshal(imapPollCursor{UIDValidity: cursor.UIDValidity, UID: highest})
	return items, string(encoded), nil
}

// highestBaseline is the UID a first poll watermarks: UIDNEXT minus one, the
// newest message the mailbox already holds, so activation emits only mail
// that arrives afterwards.
func highestBaseline(info mail.MailboxInfo) uint32 {
	if info.UIDNext > 1 {
		return info.UIDNext - 1
	}
	return 0
}

// imapMessageItem shapes one message the way n8n's trigger does: the simple
// format keeps the mail's own headers lowercased under metadata with
// subject/from/to/cc/date promoted to the top level, plus the decoded text
// and HTML bodies and the UID; the raw format base64url-encodes the whole
// message.
func imapMessageItem(message mail.IMAPMessage, format string) workflow.Item {
	if format == imapFormatRaw {
		return workflow.Item{JSON: map[string]any{
			"raw":        base64.URLEncoding.EncodeToString(message.Body),
			"attributes": map[string]any{"uid": float64(message.UID)},
		}}
	}
	parsed := parseEmailMessage(message.Body)
	json := map[string]any{
		"textPlain":  parsed.textPlain,
		"textHtml":   parsed.textHtml,
		"metadata":   parsed.metadata,
		"attributes": map[string]any{"uid": float64(message.UID)},
	}
	for _, key := range []string{"subject", "from", "to", "cc", "date"} {
		if value, present := parsed.metadata[key]; present {
			json[key] = value
		}
	}
	return workflow.Item{JSON: json}
}

// parsedEmailMessage is a decoded RFC 822 message: its headers (lowercased,
// first value, encoded words decoded) and its text and HTML bodies.
type parsedEmailMessage struct {
	metadata  map[string]any
	textPlain string
	textHtml  string
}

// parseEmailMessage walks one message's MIME structure far enough to read its
// bodies. Attachments are not extracted: the poll framework has no binary
// store to put them in, and the ticket's slice is the trigger's text output.
func parseEmailMessage(raw []byte) parsedEmailMessage {
	headerBlock, body := splitHeaders(raw)
	headers := readEmailHeaders(headerBlock)
	parsed := parsedEmailMessage{metadata: headers}
	contentType, parameters, _ := mime.ParseMediaType(headerValue(headerBlock, "content-type"))
	collectBodies(body, contentType, parameters, headerValue(headerBlock, "content-transfer-encoding"), &parsed)
	if parsed.textPlain == "" {
		parsed.textPlain = strings.TrimSpace(parsed.textHtml)
	}
	return parsed
}

// emailHeader is one unfolded header line: a key and its value.
type emailHeader struct {
	key   string
	value string
}

// splitHeaders divides a message at its blank line, unfolding continuation
// lines — a header wrapped over several lines is one header, and reading it
// as five would both mis-key and mis-value the message.
func splitHeaders(raw []byte) ([]emailHeader, []byte) {
	text := string(raw)
	if index := strings.Index(text, "\r\n\r\n"); index >= 0 {
		return parseEmailHeaders(text[:index]), []byte(text[index+4:])
	}
	if index := strings.Index(text, "\n\n"); index >= 0 {
		return parseEmailHeaders(text[:index]), []byte(text[index+2:])
	}
	return parseEmailHeaders(text), nil
}

func parseEmailHeaders(block string) []emailHeader {
	headers := []emailHeader{}
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if len(headers) > 0 {
				headers[len(headers)-1].value += " " + strings.TrimSpace(line)
			}
			continue
		}
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		headers = append(headers, emailHeader{key: strings.TrimSpace(key), value: strings.TrimSpace(value)})
	}
	return headers
}

// readEmailHeaders renders the header block the way n8n's trigger reports
// it: keys lowercased, first value, RFC 2047 encoded words decoded.
func readEmailHeaders(headers []emailHeader) map[string]any {
	values := map[string]any{}
	for _, header := range headers {
		key := strings.ToLower(header.key)
		if _, seen := values[key]; seen {
			continue
		}
		values[key] = decodeEmailHeader(header.value)
	}
	return values
}

// headerValue finds one header's value by name, case-insensitively.
func headerValue(headers []emailHeader, name string) string {
	for _, header := range headers {
		if strings.EqualFold(header.key, name) {
			return header.value
		}
	}
	return ""
}

// decodeEmailHeader decodes RFC 2047 encoded words on a best-effort basis: an
// undecodable value crosses as itself rather than costing the message.
func decodeEmailHeader(value string) string {
	decoder := mime.WordDecoder{CharsetReader: mailCharsetReader}
	decoded, err := decoder.DecodeHeader(value)
	if err != nil {
		return value
	}
	return decoded
}

// collectBodies walks a MIME part: a multipart part recurses into its
// children, a text part decodes into the body its subtype names, and anything
// else is an attachment this slice leaves alone. So is a text that says it is
// one: a notes.txt beside an HTML mail is not what the mail says.
func collectBodies(body []byte, contentType string, parameters map[string]string, transferEncoding string, parsed *parsedEmailMessage) {
	if contentType == "" {
		contentType = "text/plain"
	}
	if media, _, isMultipart := strings.Cut(contentType, "/"); isMultipart && media == "multipart" {
		boundary := parameters["boundary"]
		if boundary == "" {
			return
		}
		for _, part := range splitMultipart(body, boundary) {
			partHeaders, partBody := splitHeaders(part)
			partType, partParameters, _ := mime.ParseMediaType(headerValue(partHeaders, "content-type"))
			if partType == "" {
				partType = "text/plain"
			}
			if nestedMedia, _, isNested := strings.Cut(partType, "/"); isNested && nestedMedia == "multipart" {
				collectBodies(partBody, partType, partParameters, headerValue(partHeaders, "content-transfer-encoding"), parsed)
				continue
			}
			if disposition, _, _ := strings.Cut(headerValue(partHeaders, "content-disposition"), ";"); strings.EqualFold(strings.TrimSpace(disposition), "attachment") {
				continue
			}
			if partMedia, _, isText := strings.Cut(partType, "/"); isText && partMedia == "text" {
				decoded := decodeText(partBody, headerValue(partHeaders, "content-transfer-encoding"), partParameters["charset"])
				switch strings.ToLower(partType) {
				case "text/plain":
					if parsed.textPlain == "" {
						parsed.textPlain = decoded
					}
				case "text/html":
					if parsed.textHtml == "" {
						parsed.textHtml = decoded
					}
				}
			}
		}
		return
	}
	if media, _, isText := strings.Cut(contentType, "/"); isText && media == "text" {
		decoded := decodeText(body, transferEncoding, parameters["charset"])
		switch strings.ToLower(contentType) {
		case "text/plain":
			parsed.textPlain = decoded
		case "text/html":
			parsed.textHtml = decoded
		}
	}
}

// decodeText is a text part's body in UTF-8, whatever charset it was written in.
// Much mail is still in ISO-8859-1 or Windows-1252, and some of it does not say
// so: bytes that are no UTF-8 are read as the latter, which is what they mostly
// are. In a text that says it is UTF-8 they are a letter cut in half, and the
// rest of it stays. A charset nobody can read leaves the text as it came.
func decodeText(body []byte, transferEncoding, label string) string {
	decoded := decodeTransfer(body, transferEncoding)
	if utf8.ValidString(decoded) && (label == "" || strings.EqualFold(label, "utf-8") || strings.EqualFold(label, "us-ascii")) {
		return decoded
	}
	if label == "" {
		label = "windows-1252"
	}
	reader, err := mailCharsetReader(label, strings.NewReader(decoded))
	if err != nil {
		return decoded
	}
	text, err := io.ReadAll(reader)
	if err != nil {
		return decoded
	}
	return string(text)
}

// mailCharsetNames are names mail programs give a character set that the web's
// list, which charset reads, knows under another one.
var mailCharsetNames = map[string]string{
	"cp932":       "shift_jis",
	"cp936":       "gbk",
	"ms936":       "gbk",
	"windows-936": "gbk",
	"cp949":       "euc-kr",
	"ms949":       "euc-kr",
	"cp950":       "big5",
}

// mailCharsetReader reads a text in the character set a mail names. The web's
// list has a few it refuses to read, such as ISO-2022-KR: it stands one
// replacement character in for the whole text. That is an error here, so the
// text is kept as it came.
func mailCharsetReader(label string, input io.Reader) (io.Reader, error) {
	if known, renamed := mailCharsetNames[strings.ToLower(strings.TrimSpace(label))]; renamed {
		label = known
	}
	if _, name := charset.Lookup(label); name == "replacement" {
		return nil, fmt.Errorf("unsupported charset: %q", label)
	}
	return charset.NewReaderLabel(label, input)
}

// splitMultipart divides a multipart body on its boundary, dropping the
// preamble and the epilogue. The boundary stands on a line of its own: a part
// inside may have one that begins the same way.
func splitMultipart(body []byte, boundary string) [][]byte {
	segments := [][]byte{}
	start := -1
	for offset := 0; offset < len(body); {
		end := len(body)
		if newline := bytes.IndexByte(body[offset:], '\n'); newline >= 0 {
			end = offset + newline + 1
		}
		line := string(bytes.TrimRight(body[offset:end], " \t\r\n"))
		if line == "--"+boundary || line == "--"+boundary+"--" {
			if start >= 0 {
				segment := bytes.TrimSuffix(body[start:offset], []byte("\n"))
				segments = append(segments, bytes.TrimSuffix(segment, []byte("\r")))
			}
			start = end
			if line != "--"+boundary {
				return segments
			}
		}
		offset = end
	}
	if start >= 0 {
		// Cut off before its last boundary: what arrived is still read.
		segments = append(segments, body[start:])
	}
	return segments
}

// decodeTransfer decodes one part's body by its transfer encoding, falling
// back to the bytes as written for anything it cannot decode.
func decodeTransfer(body []byte, encoding string) string {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, string(body)))
		if err != nil {
			return string(body)
		}
		return string(decoded)
	case "quoted-printable":
		decoded, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
		if err != nil {
			return string(body)
		}
		return string(decoded)
	default:
		return string(body)
	}
}

// emailArtwork is the small monochrome mark each email node ships as its own
// artwork, in the stroke idiom the editor's builtin glyphs draw in. No
// shipped glyph is free — mail belongs to Gmail, send to Telegram — so each
// email node draws its own, served by the icon route without an editor
// change.
func emailArtwork(key string) *node.IconAsset {
	marks := map[string]string{
		// An envelope leaving: the flap closed, an arrow out.
		"send": `<rect x="2" y="4" width="20" height="16" rx="2"/><path d="m2 7 10 6 10-6"/><path d="M18 15h4"/><path d="m20 13 2 2-2 2"/>`,
		// An envelope arriving: the flap open, a signal above it.
		"inbox": `<path d="m2 13 5-8h10l5 8"/><path d="M2 13h5l2 4h6l2-4h5"/><path d="M12 2v3"/><path d="m10.5 4.5 1.5-1.5 1.5 1.5"/>`,
	}
	body, drawn := marks[key]
	if !drawn {
		return nil
	}
	return &node.IconAsset{
		MediaType: node.IconSVG,
		Bytes:     []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`),
	}
}
