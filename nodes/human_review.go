package nodes

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Human Review sits between an AI Agent and its tools. The agent sees the
// tools as they are; when it calls one, a person is asked first, the run is
// parked, and the tool runs only once that person has said yes. A no goes back
// to the model as the call's result, with the reason when one was given.
//
// The node only wraps the descriptors of the tools connected to it. The asking
// happens in the agent, where the call is made: the wrapped tool pauses the
// agent's loop (ai.PauseError) and the agent suspends the run
// (engine.SuspendError.Reenter), so nothing is held in memory while a person
// makes up their mind and a restart loses nothing.

const (
	HumanReviewNodeType   = "kilasflow.humanReview"
	HumanReviewExecutorID = "core.humanReview"

	toolKindReview = "humanReview"

	// Where the question goes.
	reviewByPage     = "page"
	reviewByChat     = "chat"
	reviewByTelegram = "telegram"
	reviewByGmail    = "gmail"
	reviewByWorkflow = "workflow"

	defaultReviewWait = 24.0

	// reviewMessageMax bounds a question in a chat or a Telegram message,
	// whose own limit is 4096 characters. The review page shows all of it.
	reviewMessageMax = 3500
)

var humanReviewDefaultMessage = map[string]any{
	"mode":  "expression",
	"value": "The agent wants to use {{ $tool.name }}:\n\n{{ $tool.parameters.toJsonString() }}",
}

func humanReviewNode() node.Definition {
	when := func(channels ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, len(channels))
		for index, channel := range channels {
			conditions[index] = node.VisibilityCondition{Key: "channel", Equals: channel}
		}
		return conditions
	}
	withPage := when(reviewByPage, reviewByTelegram, reviewByGmail, reviewByWorkflow)
	return node.Definition{
		Type: HumanReviewNodeType, Version: workflow.V(1),
		DisplayName: "Human Review",
		Description: "Asks a person before an AI Agent may use the tools connected to it.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:user-check"},
		IconColor:   "#f59e0b",
		Inputs:      []workflow.Port{{Name: "tools", DisplayName: "Tools", Kind: workflow.ConnectionTool, Required: true}},
		Outputs:     []workflow.Port{{Name: "tool", Kind: workflow.ConnectionTool}},
		Pauses:      true,
		Credentials: []node.CredentialRequirement{
			{Type: TelegramCredentialType, VisibleWhen: when(reviewByTelegram)},
			{Type: GmailCredentialType, VisibleWhen: when(reviewByGmail)},
		},
		Parameters: []node.PropertyDefinition{
			{
				Key: "channel", Label: "Ask", Kind: node.PropertyOptions, Default: reviewByPage,
				Options: []node.PropertyOption{
					{Label: "On the run's review page", Value: reviewByPage},
					{Label: "In the chat", Value: reviewByChat},
					{Label: "On Telegram", Value: reviewByTelegram},
					{Label: "By Gmail", Value: reviewByGmail},
					{Label: "Through another workflow", Value: reviewByWorkflow},
				},
				Description: "Who decides. The review page, linked from the run, the Telegram message and the mail each offer Approve and Reject; whoever has the link can answer, once. " +
					"Another workflow is handed the links and can send them any way it likes, WhatsApp for one.",
			},
			{
				Key: "chatNotice", Label: "The person chatting decides", Kind: node.PropertyNotice,
				Description: "This confirms what they want; it does not check that they may have it. Needs a When chat message received trigger " +
					"with its response mode set to Using Respond to Chat nodes.",
				VisibleWhen: when(reviewByChat),
			},
			{
				Key: "chatId", Label: "Chat ID", Kind: node.PropertyString, Required: true,
				Description: "The Telegram chat or group to ask.",
				VisibleWhen: when(reviewByTelegram),
			},
			{
				Key: "to", Label: "To", Kind: node.PropertyString, Required: true,
				Description: "The one address to ask.",
				VisibleWhen: when(reviewByGmail),
			},
			{
				Key: "subject", Label: "Subject", Kind: node.PropertyString, Default: "An AI agent needs your approval",
				VisibleWhen: when(reviewByGmail),
			},
			{
				Key: "workflowId", Label: "Workflow", Kind: node.PropertyResourceLocator, Required: true,
				Description: "Runs once for each question. Its input item holds message, tool, parameters, approveUrl, rejectUrl and reviewUrl.",
				Modes: []node.PropertyMode{
					{
						Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
						LoadOptions: &node.OptionsLoader{Source: property.LoaderInternal, Name: WorkflowListLoader},
					},
					{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "wf_…", Hint: "The KilasFlow workflow ID."},
				},
				VisibleWhen: when(reviewByWorkflow),
			},
			{
				Key: "message", Label: "Message", Kind: node.PropertyString, Required: true,
				TypeOptions: &node.TypeOptions{Rows: 4}, Default: humanReviewDefaultMessage,
				Description: "What the person reads. $tool.name is the tool the agent wants to use and $tool.parameters what it wants to give it; $json is the agent's input item.",
			},
			{
				Key: "onlyTools", Label: "Only these tools", Kind: node.PropertyString,
				Description: "Tool names separated by commas, like send_refund, delete_row. The other connected tools run without asking. Empty asks for every tool, which is safest: " +
					"a name that matches no tool is an error.",
			},
			{
				Key: "waitHours", Label: "Wait for (hours)", Kind: node.PropertyNumber, Default: defaultReviewWait,
				TypeOptions: &node.TypeOptions{MinValue: numberBound(0.01), MaxValue: numberBound(MaxWaitDuration.Hours())},
				Description: "How long the person has to answer, 168 hours (7 days) at most. With no answer the tool does not run and the agent is told so.",
			},
			{
				Key: "approveLabel", Label: "Approve button", Kind: node.PropertyString, Default: "Approve", VisibleWhen: withPage,
			},
			{
				Key: "rejectLabel", Label: "Reject button", Kind: node.PropertyString, Default: "Reject", VisibleWhen: withPage,
			},
			{
				Key: "askReason", Label: "Offer a reason when rejecting", Kind: node.PropertyBoolean, Default: true,
				Description: "Adds a text box to the review page. The agent reads the reason and can correct itself.",
				VisibleWhen: withPage,
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     HumanReviewExecutorID,
		Validate:       validateHumanReview,
		Codex:          &node.NodeCodex{Categories: []string{"AI"}, Subcategories: map[string][]string{"AI": {"Tools"}}},
	}
}

func validateHumanReview(n workflow.Node) error {
	channel := textValue(n.Parameters["channel"], reviewByPage)
	blank := func(key string) bool {
		text, isText := n.Parameters[key].(string)
		return n.Parameters[key] == nil || isText && strings.TrimSpace(text) == ""
	}
	switch channel {
	case reviewByPage, reviewByChat:
	case reviewByTelegram:
		if blank("chatId") {
			return fmt.Errorf("chatId is required to ask on Telegram")
		}
		if n.Credentials[TelegramCredentialType] == "" {
			return fmt.Errorf("asking on Telegram needs a Telegram credential")
		}
	case reviewByGmail:
		if blank("to") {
			return fmt.Errorf("to is required to ask by Gmail")
		}
		if n.Credentials[GmailCredentialType] == "" {
			return fmt.Errorf("asking by Gmail needs a Gmail credential")
		}
	case reviewByWorkflow:
		if !property.LocatorIsSet(n.Parameters["workflowId"]) {
			return fmt.Errorf("workflowId is required to ask through another workflow")
		}
	default:
		return fmt.Errorf("channel %q is not supported; use %s, %s, %s, %s or %s", channel,
			reviewByPage, reviewByChat, reviewByTelegram, reviewByGmail, reviewByWorkflow)
	}
	if message, present := n.Parameters["message"]; present && message != nil && blank("message") {
		return fmt.Errorf("message is required: it is what the person decides on")
	}
	if expression.IsExpression(n.Parameters["onlyTools"]) {
		return fmt.Errorf("onlyTools cannot be an expression: which tools need a person's yes is settled before the agent runs")
	}
	if hours, present := n.Parameters["waitHours"]; present && hours != nil && !expression.IsExpression(hours) {
		if _, err := reviewWait(hours); err != nil {
			return err
		}
	}
	return nil
}

// reviewWait is how long a question stays open.
func reviewWait(value any) (time.Duration, error) {
	hours := defaultReviewWait
	if value != nil {
		number, isNumber := value.(float64)
		if !isNumber {
			return 0, fmt.Errorf("waitHours must be a number")
		}
		hours = number
	}
	wait := time.Duration(hours * float64(time.Hour))
	if hours <= 0 {
		return 0, fmt.Errorf("waitHours must be more than 0")
	}
	if hours > MaxWaitDuration.Hours() {
		return 0, waitTooLong(wait)
	}
	return wait, nil
}

// executeHumanReview wraps the connected tools' descriptors.
func executeHumanReview(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	descriptors := descriptorsFrom(input["tools"])
	if len(descriptors) == 0 {
		return nil, fmt.Errorf("node %q: connect at least one tool that needs a person's yes", ir.Name)
	}
	only := splitNames(textValue(ir.Parameters["onlyTools"], ""))
	// The tools of an MCP server that is named for each item are known only then.
	later := slices.ContainsFunc(descriptors, toolsComeLater)
	var expected []any
	for _, name := range only {
		if slices.ContainsFunc(descriptors, func(descriptor map[string]any) bool { return textValue(descriptor["name"], "") == name }) {
			continue
		}
		if later {
			expected = append(expected, name)
			continue
		}
		names := make([]string, len(descriptors))
		for index, descriptor := range descriptors {
			names[index] = textValue(descriptor["name"], "")
		}
		return nil, unknownReviewedTool(ir.Name, name, names)
	}
	parameters := make(map[string]any, len(ir.Parameters))
	for key, value := range ir.Parameters {
		parameters[key] = value
	}
	credentials := make(map[string]any, len(ir.Credentials))
	for typeID, id := range ir.Credentials {
		credentials[typeID] = id
	}
	items := make([]workflow.Item, 0, len(descriptors))
	for _, descriptor := range descriptors {
		if toolsComeLater(descriptor) {
			names := make([]any, len(only))
			for index, name := range only {
				names[index] = name
			}
			items = append(items, workflow.Item{JSON: map[string]any{descriptorKey: map[string]any{
				"kind": toolKindReview, "nodeName": descriptor["nodeName"], "reviewNode": ir.Name, "tool": descriptor,
				"parameters": parameters, "credentials": credentials, reviewOnlyKey: names, reviewExpectsKey: expected,
			}}})
			continue
		}
		if len(only) > 0 && !slices.Contains(only, textValue(descriptor["name"], "")) {
			items = append(items, workflow.Item{JSON: map[string]any{descriptorKey: descriptor}})
			continue
		}
		items = append(items, workflow.Item{JSON: map[string]any{descriptorKey: map[string]any{
			"kind": toolKindReview, "name": descriptor["name"], "nodeName": descriptor["nodeName"],
			"reviewNode": ir.Name, "tool": descriptor, "parameters": parameters, "credentials": credentials,
		}}})
	}
	return workflow.NodeOutput{items}, nil
}

// A review of tools that are not known yet carries the names in Only these tools,
// and those of them that no other connected tool has.
const (
	reviewOnlyKey    = "onlyTools"
	reviewExpectsKey = "expectsTools"
)

// toolsComeLater reports whether a descriptor stands for tools whose names are
// only known for an item.
func toolsComeLater(descriptor map[string]any) bool {
	return textValue(descriptor["name"], "") == "" && readsItem(descriptor)
}

func unknownReviewedTool(reviewNode, name string, names []string) error {
	return fmt.Errorf("node %q: no connected tool is called %q, so nobody would be asked about it; the tools are %s", reviewNode, name, strings.Join(names, ", "))
}

func splitNames(text string) []string {
	var names []string
	for _, name := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' }) {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// agentToolFrom is toolFrom for the one node that can park its run on a
// person's answer.
func (executor *AgentExecutor) agentToolFrom(ctx context.Context, ir workflow.IRNode, descriptor map[string]any, request engine.Request) (ai.Tool, error) {
	switch textValue(descriptor["kind"], "") {
	case toolKindReview:
	case toolKindAgent:
		return executor.agentAsTool(ctx, ir, descriptor, request)
	default:
		return executor.toolFrom(ctx, ir, descriptor, request)
	}
	reviewNode := textValue(descriptor["reviewNode"], "Human Review")
	wrapped, _ := descriptor["tool"].(map[string]any)
	if wrapped == nil {
		return nil, fmt.Errorf("node %q: %q has no tool to ask about", ir.Name, reviewNode)
	}
	tool, err := executor.agentToolFrom(ctx, ir, wrapped, request)
	if err != nil {
		return nil, err
	}
	parameters, _ := descriptor["parameters"].(map[string]any)
	credentials := map[string]string{}
	attached, _ := descriptor["credentials"].(map[string]any)
	for typeID, id := range attached {
		credentials[typeID] = textValue(id, "")
	}
	review := &reviewedTool{
		tool: tool, executor: executor, request: request,
		node: workflow.IRNode{ID: ir.ID, Name: reviewNode, Type: HumanReviewNodeType, Parameters: parameters, Credentials: credentials},
	}
	// Refused before the model is asked anything: an agent that finds out
	// halfway that nobody can answer has already spent and done half its work.
	if err := review.answerable(); err != nil {
		return nil, fmt.Errorf("node %q: %w", reviewNode, err)
	}
	return review, nil
}

// reviewedTool is a tool a person has to allow each call of.
type reviewedTool struct {
	tool     ai.Tool
	executor *AgentExecutor
	node     workflow.IRNode
	request  engine.Request
	// item is the agent's input item and itemIndex its place (bindToolsToItem).
	itemIndex int
	item      workflow.Item
}

var _ ai.PausingTool = (*reviewedTool)(nil)

// reviewState is what a paused call keeps. Allowed says the person has said
// yes and it is the tool itself that waits, with its own state.
type reviewState struct {
	Allowed bool            `json:"allowed,omitempty"`
	Tool    json.RawMessage `json:"tool,omitempty"`
}

func (review *reviewedTool) Definition() ai.ToolDefinition { return review.tool.Definition() }

func (review *reviewedTool) Pauses() bool { return true }

func (review *reviewedTool) channel() string {
	return textValue(review.node.Parameters["channel"], reviewByPage)
}

// answerable refuses a run nobody could answer.
func (review *reviewedTool) answerable() error {
	if review.request.Execution.CalledWorkflow() {
		return fmt.Errorf("a workflow that another workflow calls cannot wait for a person: " +
			"put the agent with Human Review in the workflow that is started, not in the one it calls")
	}
	if review.channel() == reviewByChat {
		return chatCanAnswer(review.request)
	}
	if strings.TrimSpace(review.request.Execution.ResumeFormURL) == "" {
		return fmt.Errorf("this run has no review page, which only a stored run has")
	}
	if review.channel() != reviewByPage && !absoluteWebURL(review.request.Execution.ResumeFormURL) {
		return fmt.Errorf("the review page address %q is not a full http(s) URL; "+
			"set the server's public URL (server.public_url, KILASFLOW_SERVER_PUBLIC_URL) so that the person asked can open it", review.request.Execution.ResumeFormURL)
	}
	return nil
}

// Invoke asks, and pauses the agent until there is an answer. A question that
// cannot be sent fails the call, and the tool does not run.
func (review *reviewedTool) Invoke(ctx context.Context, arguments json.RawMessage) (string, error) {
	suspend, err := review.ask(ctx, arguments)
	if err != nil {
		return "", fmt.Errorf("%s did not run, because the person who has to allow it could not be asked: %w", review.Definition().Name, err)
	}
	return review.wait(reviewState{}, suspend)
}

func (review *reviewedTool) wait(state reviewState, cause error) (string, error) {
	encoded, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	return "", &ai.PauseError{State: encoded, Cause: cause}
}

// Resume acts on the answer: it runs the tool, or tells the model why not.
func (review *reviewedTool) Resume(ctx context.Context, arguments, raw, answer json.RawMessage) (string, error) {
	var state reviewState
	if err := json.Unmarshal(raw, &state); err != nil {
		return "", fmt.Errorf("read the paused review: %w", err)
	}
	if state.Allowed {
		tool, pausing := review.tool.(ai.PausingTool)
		if !pausing {
			return "", fmt.Errorf("%s was waiting and can no longer be continued", review.Definition().Name)
		}
		return review.passOn(tool.Resume(ctx, arguments, state.Tool, answer))
	}
	decision, err := readReviewAnswer(answer, review.channel())
	if err != nil {
		return "", err
	}
	if !decision.approved {
		return decision.refusal(review.Definition().Name), nil
	}
	return review.passOn(review.tool.Invoke(ctx, arguments))
}

// passOn hands back what the allowed tool returned, keeping the yes when the
// tool pauses in turn.
func (review *reviewedTool) passOn(output string, err error) (string, error) {
	var pause *ai.PauseError
	if errors.As(err, &pause) {
		return review.wait(reviewState{Allowed: true, Tool: pause.State}, pause.Cause)
	}
	return output, err
}

// resumeAnswer is how the agent hands a wait's answer to the tool that waits.
type resumeAnswer struct {
	Expired bool           `json:"expired,omitempty"`
	Answer  map[string]any `json:"answer,omitempty"`
}

type reviewDecision struct {
	approved, expired bool
	reason            string
}

// readReviewAnswer reads the page's {data: {approved, note}} or, for a question
// asked in the chat, the reply's {chatInput}. A reply arrives on the item the
// agent was given, whose other fields are data and never the answer. Anything
// that is not a clear yes is a no.
func readReviewAnswer(raw json.RawMessage, channel string) (reviewDecision, error) {
	var answer resumeAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return reviewDecision{}, fmt.Errorf("read the answer: %w", err)
	}
	if answer.Expired {
		return reviewDecision{expired: true}, nil
	}
	if channel != reviewByChat {
		data, _ := answer.Answer["data"].(map[string]any)
		approved, _ := data["approved"].(bool)
		return reviewDecision{approved: approved, reason: strings.TrimSpace(textValue(data["note"], ""))}, nil
	}
	reply := strings.TrimSpace(textValue(answer.Answer["chatInput"], ""))
	switch strings.ToLower(strings.Trim(reply, " .!,")) {
	case "yes", "y", "ok", "okay", "approve", "approved", "go ahead", "ya", "iya", "oke", "setuju", "boleh", "lanjut":
		return reviewDecision{approved: true}, nil
	case "", "no", "n", "reject", "rejected", "tidak", "nggak", "enggak", "ga", "gak", "jangan", "tolak":
		return reviewDecision{}, nil
	}
	return reviewDecision{reason: reply}, nil
}

// refusal is what the model reads in place of the tool's result.
func (decision reviewDecision) refusal(tool string) string {
	switch {
	case decision.expired:
		return tool + " did not run: nobody answered the request to allow it in time. Do not call it again now. Say that it is still waiting for a person's approval and was not done."
	case decision.reason != "":
		return fmt.Sprintf("%s did not run: the person asked did not allow it, and said: %q. Act on what they said. If that means calling the tool with other arguments, you may; they are asked again.", tool, decision.reason)
	default:
		return tool + " did not run: the person asked did not allow it. Do not call it again unless you are told to. Say what was not done, or ask how to go on."
	}
}

// ask puts the question and returns the suspension that waits for its answer.
func (review *reviewedTool) ask(ctx context.Context, arguments json.RawMessage) (error, error) {
	supplied, _, err := toolArgumentsItem(arguments)
	if err != nil {
		return nil, err
	}
	name := review.Definition().Name
	scope := expressionContext(review.item, nil, review.request, review.itemIndex)
	// The parameters are this node's, not the agent's whose request this is.
	scope.ParameterLabel = nil
	scope.Tool = map[string]any{"name": name, "parameters": supplied}
	parameters, err := expression.Resolve(review.node.Parameters, scope)
	if err != nil {
		return nil, err
	}
	message := parameters["message"]
	if _, stored := review.node.Parameters["message"]; !stored {
		defaults, err := expression.Resolve(map[string]any{"message": humanReviewDefaultMessage}, scope)
		if err != nil {
			return nil, err
		}
		message = defaults["message"]
	}
	question := strings.TrimSpace(textValue(message, ""))
	if question == "" {
		return nil, errors.New("the message came out empty, so there is nothing to decide on")
	}
	wait, err := reviewWait(parameters["waitHours"])
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if review.request.Now != nil {
		now = review.request.Now()
	}
	deadline := now.Add(wait)
	if review.channel() == reviewByChat {
		return &engine.SuspendError{
			Mode: engine.WaitModeChat, ExpiresAt: deadline, ContinueAtLimit: true,
			ChatMessage: shortened(question, reviewMessageMax, "") + "\n\nReply yes to allow it, no to refuse, or say what to change.",
		}, nil
	}

	// An address of this question's own: the run's is shared by everything it
	// asks before it is parked, and a yes to a question that was sent and then
	// failed must not count for the next one.
	pageURL, token, err := review.request.Execution.QuestionFormURL("review:" + review.node.Name + ":" + name + ":" + string(arguments))
	if err != nil {
		return nil, err
	}
	approveLabel, rejectLabel := textValue(parameters["approveLabel"], "Approve"), textValue(parameters["rejectLabel"], "Reject")
	subject := textValue(parameters["subject"], "")
	page, err := json.Marshal(webhook.FormPage{SendAndWait: &webhook.SendAndWaitPage{
		ResponseType: webhook.SendAndWaitApproval, Title: textValue(subject, "Allow "+name+"?"), Message: question,
		ApproveLabel: approveLabel, Disapprove: true, DisapproveLabel: rejectLabel,
		AskReason: boolOr(parameters, "askReason", true),
	}})
	if err != nil {
		return nil, err
	}
	approveURL, err := withApproved(pageURL, "true")
	if err != nil {
		return nil, err
	}
	rejectURL, err := withApproved(pageURL, "false")
	if err != nil {
		return nil, err
	}
	buttons := []sendAndWaitButton{
		{label: rejectLabel, url: rejectURL, style: "secondary"},
		{label: approveLabel, url: approveURL, style: "primary"},
	}
	brief := shortened(question, reviewMessageMax, pageURL)
	switch review.channel() {
	case reviewByTelegram:
		err = review.askOnTelegram(ctx, textValue(parameters["chatId"], ""), brief, buttons)
	case reviewByGmail:
		err = review.askByGmail(ctx, textValue(parameters["to"], ""), subject, question, buttons)
	case reviewByWorkflow:
		err = review.askThroughWorkflow(ctx, parameters["workflowId"], map[string]any{
			"message": question, "tool": name, "parameters": supplied,
			"approveUrl": approveURL, "rejectUrl": rejectURL, "reviewUrl": pageURL,
			"expiresAt": deadline.UTC().Format(time.RFC3339), "executionId": review.request.Execution.ID,
		})
	}
	if err != nil {
		return nil, err
	}
	return &engine.SuspendError{
		Mode: engine.WaitModeForm, ExpiresAt: deadline, Page: page,
		Ticket: &engine.WaitTicket{Token: token, NodeID: review.node.ID},
	}, nil
}

// shortened cuts a question to what a message can hold and says where the
// rest is. A cut question must not read as a whole one.
func shortened(text string, limit int, pageURL string) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	rest := " (cut: it is too long for a message"
	if pageURL != "" {
		rest += "; read all of it at " + pageURL
	}
	return string(runes[:limit]) + "…\n\n" + strings.TrimSpace(rest) + ")"
}

func (review *reviewedTool) askOnTelegram(ctx context.Context, chatID, message string, buttons []sendAndWaitButton) error {
	if strings.TrimSpace(chatID) == "" {
		return errors.New("there is no Telegram chat to ask")
	}
	resolved, err := review.credential(ctx, TelegramCredentialType)
	if err != nil {
		return err
	}
	bot, err := telegramBotFrom(resolved)
	if err != nil {
		return err
	}
	// Plain text: read as Markdown, what the model wants to send could hide
	// part of itself from the person deciding on it.
	_, err = telegramCall(ctx, review.executor.policy, bot, "sendMessage",
		telegramSendAndWaitPlainMessage(strings.TrimSpace(chatID), message, sendAndWaitPlan{buttons: buttons}))
	return err
}

func (review *reviewedTool) askByGmail(ctx context.Context, to, subject, message string, buttons []sendAndWaitButton) error {
	to = strings.TrimSpace(to)
	if strings.Count(to, "@") != 1 || strings.ContainsAny(to, ",;") {
		return fmt.Errorf("exactly one address can be asked, got %q", to)
	}
	mailer := review.nodeWith(GmailCredentialType)
	raw, err := gmailMail{to: to, subject: textValue(subject, "An AI agent needs your approval"), body: gmailSendAndWaitBody(message, buttons, false), html: true}.raw(mailer)
	if err != nil {
		return err
	}
	var sent map[string]any
	return NewGoogleClient(review.executor.policy).json(ctx, review.request, mailer, GmailCredentialType, http.MethodPost,
		gmailAPIRoot+"/users/me/messages/send", nil, map[string]any{"raw": base64.RawURLEncoding.EncodeToString(raw)}, &sent)
}

func (review *reviewedTool) askThroughWorkflow(ctx context.Context, locator any, question map[string]any) error {
	if review.request.Workflows == nil {
		return errors.New("this runtime cannot run other workflows")
	}
	value, _ := property.ReadLocator(locator)
	target := strings.TrimSpace(textValue(value.Value, ""))
	if target == "" {
		return errors.New("no workflow is chosen to ask through")
	}
	_, err := review.request.Workflows.InvokeWorkflow(ctx, review.request.Execution, engine.WorkflowCall{
		WorkflowID: target, Items: []workflow.Item{{JSON: question}}, Wait: true,
	})
	if err != nil {
		return workflowToolFailure(review.node.Name, target, err)
	}
	return nil
}

// nodeWith is the review node declaring the one credential a channel uses.
func (review *reviewedTool) nodeWith(credentialType string) workflow.IRNode {
	ir := review.node
	ir.Definition.CredentialTypes = []string{credentialType}
	ir.Credentials = map[string]string{}
	if id := review.node.Credentials[credentialType]; id != "" {
		ir.Credentials[credentialType] = id
	}
	return ir
}

func (review *reviewedTool) credential(ctx context.Context, credentialType string) (engine.Credential, error) {
	resolved, _, found, err := review.request.ResolveNodeCredential(ctx, review.nodeWith(credentialType))
	if err != nil {
		return engine.Credential{}, err
	}
	if !found {
		return engine.Credential{}, fmt.Errorf("node %q has no %s credential", review.node.Name, credentialType)
	}
	return resolved, resolved.CheckType(credentialType)
}
