package nodes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Telegram's "Send and Wait for Response", n8n's sendAndWait operation on a
// message: send a chat the question with buttons that open the run's response
// page, park the run, and continue with the answer.
//
// The Telegram node is a declarative pack, and a request cannot suspend a
// run, so the pack marks this one operation native and the routing
// interpreter hands it here (RegisterRoutingExecutor installs it). Everything
// but the message is every channel's send and wait (send_and_wait.go): the
// same page, the same single-use scanner-safe answer, the same output.
//
// The buttons are URL buttons on an inline keyboard, one row, as n8n sends
// them. n8n's "Approve Within Chat" — callback buttons answered through the
// bot's own webhook — is not offered: it takes the bot's webhook over, and the
// link buttons answer the same question.

// Telegram's resource and operation for it, as the pack and n8n name them.
const (
	TelegramSendAndWaitResource  = "message"
	TelegramSendAndWaitOperation = "sendAndWait"
)

// telegramSendAndWaitChannel is n8n's Telegram defaults: marked labels when
// the approval options are set, a bare Approve when they are not. It answers
// by approval or free text only: no custom form.
var telegramSendAndWaitChannel = sendAndWaitChannel{approve: "✅ Approve", disapprove: "❌ Decline", bareApprove: "Approve"}

// telegramAttribution is the line appended to the message unless the author
// turns it off, in Telegram's Markdown (italic).
const telegramAttribution = "_" + telegramPlainAttribution + "_"

// telegramPlainAttribution is the attribution line as plain text, for a
// message resent without a parse mode.
const telegramPlainAttribution = "This message was sent automatically with KilasFlow"

// TelegramSendAndWaitExecutor runs the Telegram pack's sendAndWait.
type TelegramSendAndWaitExecutor struct {
	policy safehttp.Policy
}

// NewTelegramSendAndWaitExecutor builds it under the deployment's egress
// policy, the one the rest of the pack's requests go through.
func NewTelegramSendAndWaitExecutor(policy safehttp.Policy) *TelegramSendAndWaitExecutor {
	return &TelegramSendAndWaitExecutor{policy: policy}
}

// Execute sends the question once for the node, not once per item: the
// parameters are read against the first item, as n8n reads them (item 0), and
// one chat answers once for the whole run.
func (executor *TelegramSendAndWaitExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := sendAndWaitRefusesUnrunnable(ir, request); err != nil {
		return nil, err
	}
	if approval, _ := ir.Parameters["chatApproval"].(bool); approval {
		return nil, fmt.Errorf("node %q: %s", ir.Name, telegramChatApprovalRefusal)
	}
	items := input["main"]
	first := workflow.Item{JSON: map[string]any{}}
	if len(items) > 0 {
		first = items[0]
	}
	parameters, err := expression.Resolve(ir.Parameters, request.ExpressionContext(first, input, 0))
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}

	// Everything that can refuse is read before the message goes: a message
	// whose buttons could never be answered must not be sent.
	chatID := strings.TrimSpace(textValue(parameters["chatId"], ""))
	if chatID == "" {
		return nil, fmt.Errorf("node %q: send and wait needs a chat ID", ir.Name)
	}
	message := strings.TrimSpace(textValue(parameters["message"], ""))
	plan, err := planSendAndWait(ir, parameters, request, "message", "", message, telegramSendAndWaitChannel)
	if err != nil {
		return nil, err
	}

	resolved, _, found, err := request.ResolveNodeCredential(ctx, ir)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("node %q: send and wait needs a %s credential", ir.Name, TelegramCredentialType)
	}
	if err := resolved.CheckType(TelegramCredentialType); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	bot, err := telegramBotFrom(resolved)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	_, err = telegramCall(ctx, executor.policy, bot, "sendMessage", telegramSendAndWaitMessage(chatID, message, plan))
	if telegramMarkdownRefused(err) {
		// The message is sent in Telegram's Markdown, as n8n sends it, and
		// an unbalanced `_`, `*`, backtick or `[` (snake_case, an email, a
		// URL) makes the Bot API refuse the whole message. Refused, nothing
		// was delivered, so it goes once more as plain text.
		_, err = telegramCall(ctx, executor.policy, bot, "sendMessage", telegramSendAndWaitPlainMessage(chatID, message, plan))
	}
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return nil, plan.suspend()
}

// telegramMarkdownRefused reports whether the Bot API refused a message
// because its Markdown does not parse: a 400 whose description says it
// cannot parse the entities.
func telegramMarkdownRefused(err error) bool {
	var refused *telegramAPIError
	return errors.As(err, &refused) && refused.status == http.StatusBadRequest &&
		strings.Contains(strings.ToLower(refused.reason), "parse entities")
}

// telegramSendAndWaitPlainMessage is the same message with no parse mode,
// and the attribution line without its Markdown italics.
func telegramSendAndWaitPlainMessage(chatID, message string, plan sendAndWaitPlan) map[string]any {
	arguments := telegramSendAndWaitMessage(chatID, message, plan)
	delete(arguments, "parse_mode")
	if plan.attribution {
		arguments["text"] = message + "\n\n" + telegramPlainAttribution
	}
	return arguments
}

// telegramSendAndWaitMessage is the sendMessage call: n8n's shape, the text
// in Markdown with the attribution line after a blank line, link previews
// off, and one row of URL buttons.
func telegramSendAndWaitMessage(chatID, message string, plan sendAndWaitPlan) map[string]any {
	text := message
	if plan.attribution {
		text += "\n\n" + telegramAttribution
	}
	row := make([]any, 0, len(plan.buttons))
	for _, button := range plan.buttons {
		row = append(row, map[string]any{"text": button.label, "url": button.url})
	}
	return map[string]any{
		"chat_id":                  chatID,
		"text":                     text,
		"parse_mode":               "Markdown",
		"disable_web_page_preview": true,
		"reply_markup":             map[string]any{"inline_keyboard": []any{row}},
	}
}

// telegramChatApprovalRefusal names the one send-and-wait setting this
// server's node does not run. The pack's own rule (packs/telegram) refuses it
// when the workflow is validated, in the same words.
const telegramChatApprovalRefusal = "send and wait approves through link buttons here; " +
	"approving within the chat (chatApproval) is not supported, turn it off"
