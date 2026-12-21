package nodes

import (
	"context"
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Gmail's "Send and Wait for Response", n8n's sendAndWait operation on a
// message: mail one recipient a question with links to answer it, park the
// run, and continue with the answer: an approval, a free-text reply, or a
// custom form whose fields are the Form node's own rows (defineForm fields, or
// jsonOutput when defined using JSON). The page, the answer and the wait are
// every channel's (send_and_wait.go); what is Gmail's is the mail, and that
// its answer may be a custom form.

const gmailSendAndWait = "sendandwait"

// gmailSendAndWaitChannel is Gmail's send and wait: its button labels when
// none is set, and a custom form among its answers.
var gmailSendAndWaitChannel = sendAndWaitChannel{approve: "Approve", disapprove: "Disapprove", customForm: true}

// sendAndWait sends the question once for the node, not once per item: the
// parameters are read against the first item, as n8n reads them (item 0), and
// one recipient answers once for the whole run.
func (executor *GmailExecutor) sendAndWait(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := sendAndWaitRefusesUnrunnable(ir, request); err != nil {
		return nil, err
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
	plan, err := planSendAndWait(ir, parameters, request, "mail", subject, message, gmailSendAndWaitChannel)
	if err != nil {
		return nil, err
	}

	outgoing := gmailMail{to: to, subject: subject, body: gmailSendAndWaitBody(message, plan.buttons, plan.attribution), html: true}
	raw, err := outgoing.raw(resolved)
	if err != nil {
		return nil, err
	}
	var sent map[string]any
	if err := executor.google.json(ctx, request, resolved, GmailCredentialType, http.MethodPost, gmailAPIRoot+"/users/me/messages/send",
		nil, map[string]any{"raw": base64.RawURLEncoding.EncodeToString(raw)}, &sent); err != nil {
		return nil, err
	}
	return nil, plan.suspend()
}

// gmailSendAndWaitBody is the mail's HTML: the message, escaped, with its line
// breaks kept, then one button per link. Every author value is escaped: the
// message is usually an expression over data that came from outside.
func gmailSendAndWaitBody(message string, buttons []sendAndWaitButton, attribution bool) string {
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
