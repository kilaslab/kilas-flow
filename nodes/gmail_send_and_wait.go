package nodes

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Gmail's "Send and Wait for Response", n8n's sendAndWait operation on a
// message: mail one recipient a question with links to answer it, park the
// run, and continue with the answer.
//
// The links are the run's own hosted page, $execution.resumeFormUrl: the
// address of the wait this node suspends on, unguessable, scoped to this one
// execution and spent by the first answer. The page (internal/webhook's
// send-and-wait page) records an approval, a free-text reply or a custom form
// and resumes the run with n8n's output, {data: {approved, respondedAt}},
// {data: {text, respondedAt}} or {data: {<field>: value, …, respondedAt}}. A
// custom form's fields are the Form node's own rows (defineForm fields, or
// jsonOutput when defined using JSON), drawn by the same hosted-form renderer. A limit on the wait, when the author sets one, is held as a
// timer like a Wait's: at the limit the run goes on with this node's input
// items, which is what n8n hands on when nobody answers in time.

const gmailSendAndWait = "sendandwait"

// Approval types, n8n's approvalOptions.values.approvalType.
const (
	gmailApprovalSingle = "single"
	gmailApprovalDouble = "double"
)

// gmailSendAndWaitButton is one link in the mail.
type gmailSendAndWaitButton struct {
	label, url, style string
}

// sendAndWait sends the question once for the node, not once per item: the
// parameters are read against the first item, as n8n reads them (item 0), and
// one recipient answers once for the whole run.
func (executor *GmailExecutor) sendAndWait(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if request.FromAIArguments != nil {
		// A tool call answers its agent now; parking the agent's whole run on
		// a person's mail is not something a tool can do.
		return nil, fmt.Errorf("node %q: send and wait for response cannot run as an agent's tool", ir.Name)
	}
	if request.Execution.CalledWorkflow() {
		// A called workflow is refused when it suspends, after this node
		// would already have mailed links to a wait that is never made.
		return nil, engine.SuspendInCalledWorkflowError(request.Execution.WorkflowID, ir.ID)
	}
	items := input["main"]
	first := workflow.Item{JSON: map[string]any{}}
	if len(items) > 0 {
		first = items[0]
	}
	resolved, err := resolveGoogleIR(ir, first, input, request, 0)
	if err != nil {
		return nil, err
	}
	parameters := resolved.Parameters

	// Everything that can refuse is read before the mail goes: a mail whose
	// links could never be answered must not be sent.
	to := strings.TrimSpace(textValue(parameters["to"], ""))
	if strings.Count(to, "@") != 1 || strings.ContainsAny(to, ",;") {
		return nil, fmt.Errorf("node %q: send and wait needs exactly one recipient address, got %q", ir.Name, to)
	}
	subject := strings.TrimSpace(textValue(parameters["subject"], ""))
	message := strings.TrimSpace(textValue(parameters["message"], ""))
	if message == "" {
		return nil, fmt.Errorf("node %q: send and wait needs a message", ir.Name)
	}
	responseType := textValue(parameters["responseType"], webhook.SendAndWaitApproval)
	if responseType != webhook.SendAndWaitApproval && responseType != webhook.SendAndWaitFreeText &&
		responseType != webhook.SendAndWaitCustomForm {
		return nil, fmt.Errorf("node %q: response type %q is not supported; use approval, freeText or customForm", ir.Name, responseType)
	}
	var customFields []webhook.FormField
	if responseType == webhook.SendAndWaitCustomForm {
		// Read before the mail goes, as n8n does: a form that cannot be
		// built must not be linked from a mail.
		customFields, err = gmailCustomFormFields(parameters)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	pageURL := strings.TrimSpace(request.Execution.ResumeFormURL)
	if pageURL == "" {
		return nil, fmt.Errorf("node %q: send and wait needs this run's response page ($execution.resumeFormUrl), "+
			"which only a stored execution has", ir.Name)
	}
	if !absoluteWebURL(pageURL) {
		// With no public URL the page is a bare path, and a link in a mail
		// that names no server opens nothing.
		return nil, fmt.Errorf("node %q: the response page address %q is not a full http(s) URL; "+
			"set the server's public URL (server.public_url, KILASFLOW_SERVER_PUBLIC_URL) so the approval links in the mail can be opened", ir.Name, pageURL)
	}
	options := mapValue(parameters["options"])
	// Read from the run's clock, which the service validates the deadline
	// against too; nil is the wall clock.
	now := time.Now()
	if request.Now != nil {
		now = request.Now()
	}
	limit, limitMode, err := gmailSendAndWaitLimit(options, now)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if !limit.IsZero() {
		if !limit.After(now) {
			return nil, fmt.Errorf("node %q: the wait limit has already passed, so the mail could never be answered", ir.Name)
		}
		if limit.Sub(now) > MaxWaitDuration {
			return nil, fmt.Errorf("node %q: a wait of %s is longer than this server's limit of %s",
				ir.Name, limit.Sub(now).Truncate(time.Second), MaxWaitDuration)
		}
	}

	attribution := true
	if value, set := options["appendAttribution"].(bool); set {
		attribution = value
	}
	page := webhook.FormPage{SendAndWait: &webhook.SendAndWaitPage{
		ResponseType: responseType, Title: subject, Message: message, Attribution: attribution,
	}}
	var buttons []gmailSendAndWaitButton
	switch responseType {
	case webhook.SendAndWaitFreeText, webhook.SendAndWaitCustomForm:
		fields := customFields
		if responseType == webhook.SendAndWaitFreeText {
			fields = []webhook.FormField{{Label: webhook.SendAndWaitResponseField, Kind: "textarea", Required: true}}
		}
		page.Form = webhook.Form{
			Title:       textValue(options["responseFormTitle"], subject),
			Description: textValue(options["responseFormDescription"], message),
			ButtonLabel: textValue(options["responseFormButtonLabel"], "Submit"),
			Attribution: attribution,
			Fields:      fields,
		}
		if strings.TrimSpace(page.Form.Title) == "" {
			page.Form.Title = "Response"
		}
		buttons = []gmailSendAndWaitButton{{label: textValue(options["messageButtonLabel"], "Respond"), url: pageURL, style: "primary"}}
	default:
		approval := gmailApprovalOptions(parameters)
		approveLink, err := withApproved(pageURL, "true")
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		page.SendAndWait.ApproveLabel = textValue(approval["approveLabel"], "Approve")
		approve := gmailSendAndWaitButton{label: page.SendAndWait.ApproveLabel, url: approveLink, style: textValue(approval["buttonApprovalStyle"], "primary")}
		if textValue(approval["approvalType"], gmailApprovalSingle) == gmailApprovalDouble {
			disapproveLink, err := withApproved(pageURL, "false")
			if err != nil {
				return nil, fmt.Errorf("node %q: %w", ir.Name, err)
			}
			page.SendAndWait.Disapprove = true
			page.SendAndWait.DisapproveLabel = textValue(approval["disapproveLabel"], "Disapprove")
			// n8n's order: the disapprove button first, then approve.
			buttons = append(buttons, gmailSendAndWaitButton{label: page.SendAndWait.DisapproveLabel, url: disapproveLink,
				style: textValue(approval["buttonDisapprovalStyle"], "secondary")})
		}
		buttons = append(buttons, approve)
	}
	encodedPage, err := json.Marshal(page)
	if err != nil {
		return nil, fmt.Errorf("node %q: encode the response page: %w", ir.Name, err)
	}

	outgoing := gmailMail{to: to, subject: subject, body: gmailSendAndWaitBody(message, buttons, attribution), html: true}
	raw, err := outgoing.raw(resolved)
	if err != nil {
		return nil, err
	}
	var sent map[string]any
	if err := executor.google.json(ctx, request, resolved, GmailCredentialType, http.MethodPost, gmailAPIRoot+"/users/me/messages/send",
		nil, map[string]any{"raw": base64.RawURLEncoding.EncodeToString(raw)}, &sent); err != nil {
		return nil, err
	}

	if limit.IsZero() {
		// No limit of its own. n8n waits for ever; a wait here is held at
		// most MaxWaitDuration, so an unlimited one is given all of it rather
		// than the engine's one-day default, and a mail nobody answers in
		// that time fails the run by name.
		return nil, &engine.SuspendError{Mode: engine.WaitModeForm, ExpiresAt: now.Add(MaxWaitDuration), Page: encodedPage}
	}
	// Held as a timer, as a limited Wait is: the page is served until the
	// limit, an answer ends the wait early, and the limit itself passes the
	// input items on.
	return nil, &engine.SuspendError{Mode: limitMode, ExpiresAt: limit, Page: encodedPage}
}

// gmailCustomFormFields reads a custom form's fields from the resolved
// parameters, as the Form node reads its page's: the formFields rows, or the
// array jsonOutput holds when the form is defined using JSON. A form with no
// field, or with a field this server's hosted form does not draw, is refused.
func gmailCustomFormFields(parameters map[string]any) ([]webhook.FormField, error) {
	var fields []webhook.FormField
	switch define := textValue(parameters["defineForm"], formDefineFields); define {
	case formDefineFields:
		fields = webhook.FormFromParameters(parameters).Fields
	case formDefineJSON:
		rows, err := formRowsFromJSON(parameters["jsonOutput"])
		if err != nil {
			return nil, fmt.Errorf("the custom form: %w", err)
		}
		fields = webhook.FormFieldsFromRows(rows)
	default:
		return nil, fmt.Errorf("the custom form's defineForm %q is not supported; use fields or json", define)
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("the custom form has no fields, so its answer would carry nothing")
	}
	if unrendered := webhook.UnrenderedFormFields(fields); len(unrendered) > 0 {
		return nil, fmt.Errorf("the custom form has fields this server's hosted form cannot show: %s", strings.Join(unrendered, ", "))
	}
	return fields, nil
}

// gmailApprovalOptions reads n8n's approvalOptions fixed collection, whose
// one set of values sits under "values"; a flat collection is read too.
func gmailApprovalOptions(parameters map[string]any) map[string]any {
	collection := mapValue(parameters["approvalOptions"])
	if values := mapValue(collection["values"]); values != nil {
		return values
	}
	if collection == nil {
		return map[string]any{}
	}
	return collection
}

// gmailSendAndWaitLimit reads n8n's options.limitWaitTime: absent (or with no
// values) is no limit; present, its missing fields take n8n's own defaults,
// after one hour. The result is the instant the wait ends and the timer mode
// it is held in.
func gmailSendAndWaitLimit(options map[string]any, now time.Time) (time.Time, string, error) {
	values := mapValue(mapValue(options["limitWaitTime"])["values"])
	if values == nil {
		return time.Time{}, "", nil
	}
	// The same reader as the Wait node's limit, under the Wait's names.
	limit, mode, err := waitLimit(map[string]any{
		"limitWaitTime": true,
		"limitType":     textValue(values["limitType"], waitLimitAfterInterval),
		"limitAmount":   gmailLimitAmount(values["resumeAmount"]),
		"limitUnit":     textValue(values["resumeUnit"], "hours"),
		"limitAt":       values["maxDateAndTime"],
	}, now)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("the wait limit: %w", err)
	}
	return limit, mode, nil
}

// gmailLimitAmount is n8n's resumeAmount, whose default is 1.
func gmailLimitAmount(value any) any {
	if value == nil {
		return float64(1)
	}
	return value
}

// withApproved adds n8n's approved query value to the page's address.
func withApproved(pageURL, approved string) (string, error) {
	parsed, err := url.Parse(pageURL)
	if err != nil {
		return "", fmt.Errorf("the response page address is not a URL: %w", err)
	}
	query := parsed.Query()
	query.Set("approved", approved)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

// gmailSendAndWaitBody is the mail's HTML: the message, escaped, with its line
// breaks kept, then one button per link. Every author value is escaped: the
// message is usually an expression over data that came from outside.
func gmailSendAndWaitBody(message string, buttons []gmailSendAndWaitButton, attribution bool) string {
	const (
		primary   = "display:inline-block;margin:8px 8px 0 0;padding:10px 18px;border-radius:6px;background:#7c3aed;color:#ffffff;text-decoration:none;font-weight:600;"
		secondary = "display:inline-block;margin:8px 8px 0 0;padding:10px 18px;border-radius:6px;background:#ffffff;color:#7c3aed;border:1px solid #7c3aed;text-decoration:none;font-weight:600;"
	)
	var builder strings.Builder
	builder.WriteString("<!doctype html>\n<html>\n<body style=\"font-family:system-ui,-apple-system,'Segoe UI',sans-serif;color:#111827;\">\n")
	escaped := html.EscapeString(message)
	escaped = strings.NewReplacer("\r\n", "<br>\n", "\n", "<br>\n").Replace(escaped)
	builder.WriteString("<p>" + escaped + "</p>\n<p>\n")
	for _, button := range buttons {
		style := primary
		if button.style == "secondary" {
			style = secondary
		}
		builder.WriteString("<a href=\"" + html.EscapeString(button.url) + "\" target=\"_blank\" style=\"" + style + "\">" +
			html.EscapeString(button.label) + "</a>\n")
	}
	builder.WriteString("</p>\n")
	if attribution {
		builder.WriteString("<p style=\"color:#6b7280;font-size:12px;\">This message was sent automatically with KilasFlow.</p>\n")
	}
	builder.WriteString("</body>\n</html>\n")
	return builder.String()
}

// absoluteWebURL reports whether address is an http(s) URL with a host, one
// a mail's reader can open.
func absoluteWebURL(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil {
		return false
	}
	return (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}
