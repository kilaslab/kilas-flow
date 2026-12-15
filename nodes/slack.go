package nodes

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	SlackExecutorID = "core.slack"
	SlackNodeType   = "kilasflow.slack"
	// SlackCredentialType is n8n's own name for it, so an imported node asks
	// for the credential the workflow was authored against.
	SlackCredentialType = "slackApi"
	// slackAPIRoot is the only address the Slack node calls.
	slackAPIRoot = "https://slack.com/api"
	// slackHistoryPage is how many messages one conversations.history call
	// asks for, and slackHistoryMaxPages bounds a Return All read: a workspace
	// that answers every page with a cursor would otherwise page forever.
	slackHistoryPage     = 200
	slackHistoryMaxPages = 500
)

// slackChannelLocator is n8n's channel locator: from a list, by ID, by name
// or by URL. The list mode has no loader here, so it is offered as the ID
// mode; an imported `list` value is a channel ID and reads the same way.
func slackChannelLocator(visible []node.VisibilityCondition) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "channelId", Label: "Channel", Kind: node.PropertyResourceLocator,
		Description: "The channel to act on. The bot must be a member of it.",
		VisibleWhen: visible,
		Modes: []node.PropertyMode{
			{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "C0123456789"},
			{Name: "name", Label: "By name", Kind: node.PropertyString, Placeholder: "#general"},
			{Name: "url", Label: "By URL", Kind: node.PropertyString, Placeholder: "https://app.slack.com/client/T0123456789/C0123456789"},
		},
	}
}

func slackNode() node.Definition {
	return node.Definition{
		Type:        SlackNodeType,
		Version:     workflow.V(2),
		DisplayName: "Slack",
		Description: "Posts and updates Slack messages and reads a channel's history. Other Slack resources are not in this slice.",
		Category:    "Communication",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:hash"},
		IconColor:   "#611f69",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: SlackCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "message",
				Options: []node.PropertyOption{{Label: "Message", Value: "message"}, {Label: "Channel", Value: "channel"}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "post",
				Options: []node.PropertyOption{
					{Label: "Send", Value: "post"},
					{Label: "Update", Value: "update"},
					{Label: "History", Value: "history"},
				},
				Description: "Send and Update belong to the Message resource; History belongs to Channel.",
			},
			{
				Key: "select", Label: "Send Message To", Kind: node.PropertyOptions, Default: "channel",
				Options:     []node.PropertyOption{{Label: "Channel", Value: "channel"}, {Label: "User", Value: "user"}},
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "post"}},
			},
			slackChannelLocator(nil),
			{
				Key: "user", Label: "User", Kind: node.PropertyResourceLocator,
				Description: "The member to message directly.",
				VisibleWhen: []node.VisibilityCondition{{Key: "select", Equals: "user"}},
				Modes: []node.PropertyMode{
					{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "U0123456789"},
					{Name: "username", Label: "By username", Kind: node.PropertyString, Placeholder: "@username"},
				},
			},
			{
				Key: "ts", Label: "Message Timestamp", Kind: node.PropertyString,
				Description: "The timestamp of the message to update, as Slack returned it, for example 1663233118.856619.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "update"}},
			},
			{
				Key: "messageType", Label: "Message Type", Kind: node.PropertyOptions, Default: "text",
				Options: []node.PropertyOption{
					{Label: "Simple Text Message", Value: "text"},
					{Label: "Blocks", Value: "block"},
					{Label: "Attachments", Value: "attachment"},
				},
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "post"}, {Key: "operation", Equals: "update"}},
			},
			{
				Key: "text", Label: "Message Text", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 4},
				Description: "The message, in Slack's mrkdwn. With blocks or attachments it is the fallback shown in notifications.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "post"}, {Key: "operation", Equals: "update"}},
			},
			{
				Key: "blocksUi", Label: "Blocks", Kind: node.PropertyJSON,
				Description: "Block Kit JSON: either a list of blocks or an object with a `blocks` list, as Slack's Block Kit Builder writes it.",
				VisibleWhen: []node.VisibilityCondition{{Key: "messageType", Equals: "block"}},
			},
			{
				Key: "attachments", Label: "Attachments", Kind: node.PropertyJSON,
				Description: "A list of Slack attachment objects.",
				VisibleWhen: []node.VisibilityCondition{{Key: "messageType", Equals: "attachment"}},
			},
			{
				Key: "otherOptions", Label: "Options", Kind: node.PropertyCollection,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "post"}, {Key: "operation", Equals: "update"}},
				Fields: []node.PropertyDefinition{
					{Key: "thread_ts", Label: "Reply to a Message", Kind: node.PropertyJSON,
						Description: "`{\"replyValues\": {\"thread_ts\": \"…\", \"reply_broadcast\": false}}`: the timestamp of the message to reply to, and whether the reply is also shown in the channel."},
					{Key: "mrkdwn", Label: "Use Markdown", Kind: node.PropertyBoolean, Default: true},
					{Key: "link_names", Label: "Link User and Channel Names", Kind: node.PropertyBoolean, Default: false},
					{Key: "unfurl_links", Label: "Unfurl Links", Kind: node.PropertyBoolean, Default: false},
					{Key: "unfurl_media", Label: "Unfurl Media", Kind: node.PropertyBoolean, Default: true},
					{Key: "sendAsUser", Label: "Custom Bot Username", Kind: node.PropertyString,
						Description: "Post under this name. It needs the chat:write.customize scope."},
					{Key: "botProfile", Label: "Custom Bot Profile Photo", Kind: node.PropertyJSON,
						Description: "`{\"imageValues\": {\"profilePhotoType\": \"emoji\", \"icon_emoji\": \":robot_face:\"}}` or the same with `\"image\"` and an `icon_url`."},
				},
			},
			{
				Key: "updateFields", Label: "Update Fields", Kind: node.PropertyCollection,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "update"}},
				Fields: []node.PropertyDefinition{
					{Key: "link_names", Label: "Link User and Channel Names", Kind: node.PropertyBoolean, Default: false},
					{Key: "parse", Label: "Parse", Kind: node.PropertyOptions, Default: "none",
						Options: []node.PropertyOption{{Label: "None", Value: "none"}, {Label: "Full", Value: "full"}}},
				},
			},
			{
				Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "history"}},
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: 100,
				Description: "How many messages to return, newest first.",
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "history"}},
			},
			{
				Key: "filters", Label: "Filters", Kind: node.PropertyCollection,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "history"}},
				Fields: []node.PropertyDefinition{
					{Key: "inclusive", Label: "Inclusive", Kind: node.PropertyBoolean, Default: false,
						Description: "Include messages whose timestamp equals Latest or Oldest."},
					{Key: "latest", Label: "Latest", Kind: node.PropertyString,
						Description: "Only messages up to this moment: a date and time, or a Slack timestamp."},
					{Key: "oldest", Label: "Oldest", Kind: node.PropertyString,
						Description: "Only messages from this moment on: a date and time, or a Slack timestamp."},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     SlackExecutorID,
		Validate:       validateSlack,
	}
}

// slackOperations are the resource and operation pairs this node runs.
var slackOperations = map[string]map[string]bool{
	"message": {"post": true, "update": true},
	"channel": {"history": true},
}

// SlackSupports reports whether this node runs a resource and operation. The
// importer asks, so the list an import is judged against is the list the
// executor dispatches on.
func SlackSupports(resource, operation string) bool {
	return slackOperations[resource][operation]
}

func validateSlack(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "resource", "operation") {
		return nil
	}
	resource := strings.TrimSpace(textValue(n.Parameters["resource"], "message"))
	operation := strings.TrimSpace(textValue(n.Parameters["operation"], "post"))
	if !SlackSupports(resource, operation) {
		return fmt.Errorf("the Slack node does not implement %s: %s; it sends and updates messages and reads a channel's history", resource, operation)
	}
	return nil
}

// SlackExecutor runs the Slack node.
type SlackExecutor struct {
	api *chatAPI
}

// NewSlackExecutor builds the Slack action node over the egress policy.
func NewSlackExecutor(policy safehttp.Policy) *SlackExecutor {
	return &SlackExecutor{api: newChatAPI("Slack", slackAPIRoot, policy)}
}

func (executor *SlackExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		resource, operation := chatOperation(resolved, "message", "post")
		switch {
		case resource == "message" && operation == "post":
			return executor.post(ctx, resolved, item, request)
		case resource == "message" && operation == "update":
			return executor.update(ctx, resolved, item, request)
		case resource == "channel" && operation == "history":
			return executor.history(ctx, resolved, item, request)
		default:
			return nil, unsupportedChatOperation(resolved, "Slack", resource, operation)
		}
	})
}

// slack calls one Web API method and refuses an answer Slack marked as failed.
//
// Slack answers 200 to a call it refused and says why in `error`, so the
// status proves nothing. Treating `ok: false` as the failure it is keeps a
// message that was never posted from flowing on as a success.
func (executor *SlackExecutor) slack(ctx context.Context, ir workflow.IRNode, request engine.Request, method, apiMethod string, query url.Values, body any) (map[string]any, error) {
	contents, response, err := executor.api.call(ctx, request, ir, SlackCredentialType, method, "/"+apiMethod, query, body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 400 {
		return nil, executor.api.statusError(ir, request, apiMethod, response, contents)
	}
	answer, err := executor.api.decodeObject(ir, contents)
	if err != nil {
		return nil, err
	}
	if accepted, _ := answer["ok"].(bool); !accepted {
		reason := textValue(answer["error"], "no reason given")
		if needed := textValue(answer["needed"], ""); needed != "" {
			reason += " (the token needs the " + needed + " scope)"
		}
		return nil, fmt.Errorf("node %q: Slack refused %s: %s", ir.Name, apiMethod, reason)
	}
	return answer, nil
}

func (executor *SlackExecutor) post(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	target, err := slackTarget(ir)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"channel": target}
	if err := slackContent(ir, body); err != nil {
		return nil, err
	}
	options := mapValue(ir.Parameters["otherOptions"])
	for _, key := range []string{"mrkdwn", "link_names", "unfurl_links", "unfurl_media"} {
		if value, present := options[key].(bool); present {
			body[key] = value
		}
	}
	if reply := mapValue(mapValue(options["thread_ts"])["replyValues"]); reply != nil {
		if thread := slackTimestamp(reply["thread_ts"]); thread != "" {
			body["thread_ts"] = thread
			if broadcast, _ := reply["reply_broadcast"].(bool); broadcast {
				body["reply_broadcast"] = true
			}
		}
	}
	if name := strings.TrimSpace(textValue(options["sendAsUser"], "")); name != "" {
		body["username"] = name
	}
	if photo := mapValue(mapValue(options["botProfile"])["imageValues"]); photo != nil {
		if emoji := strings.TrimSpace(textValue(photo["icon_emoji"], "")); emoji != "" {
			body["icon_emoji"] = emoji
		}
		if link := strings.TrimSpace(textValue(photo["icon_url"], "")); link != "" {
			body["icon_url"] = link
		}
	}
	answer, err := executor.slack(ctx, ir, request, http.MethodPost, "chat.postMessage", nil, body)
	if err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: answer, Paired: item.Paired}}, nil
}

func (executor *SlackExecutor) update(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	channel, err := slackChannel(ir.Parameters["channelId"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	ts := slackTimestamp(ir.Parameters["ts"])
	if ts == "" {
		return nil, fmt.Errorf("node %q: the timestamp of the message to update is required", ir.Name)
	}
	body := map[string]any{"channel": channel, "ts": ts}
	if err := slackContent(ir, body); err != nil {
		return nil, err
	}
	// n8n keeps these under Update Fields; the options collection is read too,
	// so a node configured either way sends what it shows.
	for _, collection := range []string{"otherOptions", "updateFields"} {
		fields := mapValue(ir.Parameters[collection])
		if value, present := fields["link_names"].(bool); present {
			body["link_names"] = value
		}
		if parse := strings.TrimSpace(textValue(fields["parse"], "")); parse != "" {
			body["parse"] = parse
		}
	}
	answer, err := executor.slack(ctx, ir, request, http.MethodPost, "chat.update", nil, body)
	if err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: answer, Paired: item.Paired}}, nil
}

func (executor *SlackExecutor) history(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	channel, err := slackChannel(ir.Parameters["channelId"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	returnAll := boolValue(ir.Parameters["returnAll"])
	limit := int(numberValue(ir.Parameters["limit"]))
	if limit <= 0 {
		limit = 100
	}
	filters := mapValue(ir.Parameters["filters"])
	base := url.Values{"channel": {channel}}
	if boolValue(filters["inclusive"]) {
		base.Set("inclusive", "true")
	}
	for _, bound := range []string{"latest", "oldest"} {
		moment, err := slackMoment(filters[bound])
		if err != nil {
			return nil, fmt.Errorf("node %q: the %s filter %w", ir.Name, bound, err)
		}
		if moment != "" {
			base.Set(bound, moment)
		}
	}

	messages := make([]workflow.Item, 0, limit)
	cursor := ""
	for page := 0; ; page++ {
		if page >= slackHistoryMaxPages {
			return nil, fmt.Errorf("node %q: the channel's history did not end after %d pages; narrow it with the Oldest and Latest filters", ir.Name, slackHistoryMaxPages)
		}
		query := url.Values{}
		for key, values := range base {
			query[key] = values
		}
		size := slackHistoryPage
		if !returnAll && limit-len(messages) < size {
			size = limit - len(messages)
		}
		query.Set("limit", strconv.Itoa(size))
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		answer, err := executor.slack(ctx, ir, request, http.MethodGet, "conversations.history", query, nil)
		if err != nil {
			return nil, err
		}
		list, _ := answer["messages"].([]any)
		for _, entry := range list {
			if message, ok := entry.(map[string]any); ok {
				messages = append(messages, workflow.Item{JSON: message, Paired: item.Paired})
			}
			if !returnAll && len(messages) >= limit {
				return messages, nil
			}
		}
		cursor = strings.TrimSpace(textValue(mapValue(answer["response_metadata"])["next_cursor"], ""))
		if cursor == "" {
			return messages, nil
		}
	}
}

// slackContent writes the message's text, blocks or attachments.
func slackContent(ir workflow.IRNode, body map[string]any) error {
	text := textValue(ir.Parameters["text"], "")
	messageType := strings.TrimSpace(textValue(ir.Parameters["messageType"], "text"))
	switch messageType {
	case "text":
		if strings.TrimSpace(text) == "" {
			return fmt.Errorf("node %q: the message text is empty", ir.Name)
		}
	case "block":
		decoded, err := jsonParameter(ir.Parameters["blocksUi"])
		if err != nil {
			return fmt.Errorf("node %q: the blocks are not valid JSON: %w", ir.Name, err)
		}
		// Block Kit Builder writes `{"blocks": [...]}`; a bare list is the
		// same thing with the wrapper taken off.
		if wrapped, ok := decoded.(map[string]any); ok {
			decoded = wrapped["blocks"]
		}
		blocks, ok := decoded.([]any)
		if !ok || len(blocks) == 0 {
			return fmt.Errorf("node %q: the blocks must be a non-empty list, or an object with a `blocks` list", ir.Name)
		}
		body["blocks"] = blocks
	case "attachment":
		decoded, err := jsonParameter(ir.Parameters["attachments"])
		if err != nil {
			return fmt.Errorf("node %q: the attachments are not valid JSON: %w", ir.Name, err)
		}
		attachments, ok := decoded.([]any)
		if !ok || len(attachments) == 0 {
			return fmt.Errorf("node %q: the attachments must be a non-empty list of attachment objects", ir.Name)
		}
		body["attachments"] = attachments
	default:
		return fmt.Errorf("node %q: message type %q is not one this node sends", ir.Name, messageType)
	}
	if strings.TrimSpace(text) != "" {
		body["text"] = text
	}
	return nil
}

// slackTarget is where a message goes: a channel, or a member for a direct
// message, which the Web API accepts in the same field.
func slackTarget(ir workflow.IRNode) (string, error) {
	if strings.TrimSpace(textValue(ir.Parameters["select"], "channel")) == "user" {
		user := locatorValue(ir.Parameters["user"])
		if user == "" {
			return "", fmt.Errorf("node %q: the user to message is required", ir.Name)
		}
		if mode, _ := mapValue(ir.Parameters["user"])["mode"].(string); mode == "username" && !strings.HasPrefix(user, "@") {
			user = "@" + user
		}
		return user, nil
	}
	channel, err := slackChannel(ir.Parameters["channelId"])
	if err != nil {
		return "", fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return channel, nil
}

// slackChannelInURL finds a conversation ID in a Slack link: the last path
// segment that looks like one.
var slackChannelInURL = regexp.MustCompile(`^[CDG][A-Z0-9]{8,}$`)

// slackChannel reads a channel locator in any of its modes.
func slackChannel(raw any) (string, error) {
	value := locatorValue(raw)
	if value == "" {
		return "", fmt.Errorf("the channel is required")
	}
	if mode, _ := mapValue(raw)["mode"].(string); mode == "url" {
		parsed, err := url.Parse(value)
		if err != nil {
			return "", fmt.Errorf("the channel link is not a URL")
		}
		segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		for index := len(segments) - 1; index >= 0; index-- {
			if slackChannelInURL.MatchString(segments[index]) {
				return segments[index], nil
			}
		}
		return "", fmt.Errorf("the channel link holds no channel ID")
	}
	return value, nil
}

// slackTimestamp renders a message timestamp the way Slack writes it. n8n
// stores a thread timestamp as a number, and a number printed in its shortest
// form loses the six decimals Slack matches on.
func slackTimestamp(raw any) string {
	if number, ok := raw.(float64); ok {
		if number == 0 {
			return ""
		}
		return strconv.FormatFloat(number, 'f', 6, 64)
	}
	return strings.TrimSpace(textValue(raw, ""))
}

// slackMoment reads a history bound: a Slack timestamp as it is, or a date
// and time as the seconds Slack compares.
func slackMoment(raw any) (string, error) {
	text := strings.TrimSpace(textValue(raw, ""))
	if text == "" {
		return "", nil
	}
	if _, err := strconv.ParseFloat(text, 64); err == nil {
		return text, nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if moment, err := time.Parse(layout, text); err == nil {
			return strconv.FormatFloat(float64(moment.UnixMicro())/1e6, 'f', 6, 64), nil
		}
	}
	return "", fmt.Errorf("is neither a Slack timestamp nor a date and time: %q", text)
}
