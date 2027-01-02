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

	"github.com/kilaslab/kilas-flow/internal/awaiting"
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
	// SlackOAuthCredentialType is n8n's Slack OAuth2 credential: a Slack app
	// connected to a workspace with the Connect popup. It holds a bot token,
	// which every operation but message search sends, and a user token, which
	// message search sends.
	SlackOAuthCredentialType = "slackOAuth2Api"
	// slackUserTokenField is where the OAuth credential keeps the user token.
	slackUserTokenField = "user_access_token"
	// slackAPIRoot is the only address the Slack node calls.
	slackAPIRoot = "https://slack.com/api"
	// slackHistoryPage is how many messages one conversations.history or
	// conversations.replies call, or members one users.list call, asks for,
	// and slackHistoryMaxPages bounds a Return All read: a workspace that
	// answers every page with a cursor would otherwise page forever.
	slackHistoryPage     = 200
	slackHistoryMaxPages = 500
	// slackSearchPage is the most matches search.messages returns a page, and
	// slackSearchMaxPages the last page it serves.
	slackSearchPage     = 100
	slackSearchMaxPages = 100
	// slackMaxWait is the longest Retry-After the node waits out before a
	// rate-limited call is sent again.
	slackMaxWait = 60 * time.Second
)

// slackChannelLocator is n8n's channel locator: from a list, by ID, by name
// or by URL. The list mode has no loader here, so it is offered as the ID
// mode; an imported `list` value is a channel ID and reads the same way.
func slackChannelLocator(visible node.Visibility) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "channelId", Label: "Channel", Kind: node.PropertyResourceLocator,
		Description:    "The channel to act on. The bot must be a member of it.",
		DisplayOptions: visible,
		Modes: []node.PropertyMode{
			{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "C0123456789"},
			{Name: "name", Label: "By name", Kind: node.PropertyString, Placeholder: "#general"},
			{Name: "url", Label: "By URL", Kind: node.PropertyString, Placeholder: "https://app.slack.com/client/T0123456789/C0123456789"},
		},
	}
}

// slackTargetShown shows where a message goes, a channel or a user, when Send message
// to says so, and the same field for the operations that always read it.
func slackTargetShown(target string, operations ...any) node.Visibility {
	return node.Visibility{ShowAny: [][]node.Condition{
		{{Key: "operation", Values: operations}},
		{{Key: "operation", Values: []any{"post"}}, {Key: "select", Values: []any{target}}},
	}}
}

// slackWhen is a visibility rule that holds for any of the operations.
func slackWhen(operations ...string) []node.VisibilityCondition {
	conditions := make([]node.VisibilityCondition, 0, len(operations))
	for _, operation := range operations {
		conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
	}
	return conditions
}

func slackNode() node.Definition {
	return node.Definition{
		Type:        SlackNodeType,
		Version:     workflow.V(2),
		DisplayName: "Slack",
		Description: "Posts, updates and searches Slack messages, reads a channel's history and a thread's replies, and reads members, their presence and their profiles. Other Slack resources are not in this slice.",
		Category:    "Communication",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:hash"},
		IconColor:   "#611f69",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{
			{Type: SlackCredentialType, Required: true, VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: "accessToken"}}},
			{Type: SlackOAuthCredentialType, Required: true, VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: "oAuth2"}}},
		},
		Parameters: []node.PropertyDefinition{
			{
				Key: "authentication", Label: "Authentication", Kind: node.PropertyOptions, Default: "accessToken",
				Options: []node.PropertyOption{
					{Label: "Access token", Value: "accessToken"},
					{Label: "OAuth2", Value: "oAuth2"},
				},
				Description: "An access token pasted from the Slack app's settings, or the app connected to the workspace with Connect. " +
					"OAuth2 acts as the app's bot, and searches with the user token Connect was granted.",
			},
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "message",
				Options: []node.PropertyOption{{Label: "Message", Value: "message"}, {Label: "Channel", Value: "channel"}, {Label: "User", Value: "user"}},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "post",
				Options: offeredBy(operationLists(slackOperations), []node.PropertyOption{
					{Label: "Send", Value: "post"},
					{Label: "Update", Value: "update"},
					{Label: "Search", Value: "search"},
					{Label: "History", Value: "history"},
					{Label: "Replies", Value: "replies"},
					{Label: "Get", Value: "info"},
					{Label: "Get many", Value: "getAll"},
					{Label: "Get status", Value: "getPresence"},
					{Label: "Get profile", Value: "getProfile"},
				}),
			},
			{
				Key: "select", Label: "Send message to", Kind: node.PropertyOptions, Default: "channel",
				Options:     []node.PropertyOption{{Label: "Channel", Value: "channel"}, {Label: "User", Value: "user"}},
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "post"}},
			},
			slackChannelLocator(slackTargetShown("channel", "update", "history", "replies")),
			{
				Key: "user", Label: "User", Kind: node.PropertyResourceLocator,
				Description:    "The member to read, or to message directly when Send message to is User.",
				DisplayOptions: slackTargetShown("user", "info", "getPresence", "getProfile"),
				Modes: []node.PropertyMode{
					{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "U0123456789"},
					{Name: "username", Label: "By username", Kind: node.PropertyString, Placeholder: "@username"},
				},
			},
			{
				Key: "ts", Label: "Message timestamp", Kind: node.PropertyString,
				Description: "The timestamp of the message to update, or of the thread's parent message, as Slack returned it, for example 1663233118.856619.",
				VisibleWhen: slackWhen("update", "replies"),
			},
			{
				Key: "query", Label: "Search query", Kind: node.PropertyString,
				Description: "What to search for, in Slack's search syntax. Slack searches with a user token only: an OAuth2 credential's user token, " +
					"or an access token that is a user token (xoxp-) with the search:read scope.",
				VisibleWhen: slackWhen("search"),
			},
			{
				Key: "sort", Label: "Sort by", Kind: node.PropertyOptions, Default: "desc",
				Options: []node.PropertyOption{
					{Label: "Newest", Value: "desc"},
					{Label: "Oldest", Value: "asc"},
					{Label: "Relevance score", Value: "relevance"},
				},
				VisibleWhen: slackWhen("search"),
			},
			{
				Key: "messageType", Label: "Message type", Kind: node.PropertyOptions, Default: "text",
				Options: []node.PropertyOption{
					{Label: "Simple text message", Value: "text"},
					{Label: "Blocks", Value: "block"},
					{Label: "Attachments", Value: "attachment"},
				},
				VisibleWhen: slackWhen("post", "update"),
			},
			{
				Key: "text", Label: "Message text", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 4},
				Description: "The message, in Slack's mrkdwn. With blocks or attachments it is the fallback shown in notifications.",
				VisibleWhen: slackWhen("post", "update"),
			},
			{
				Key: "blocksUi", Label: "Blocks", Kind: node.PropertyJSON,
				Description: "Block Kit JSON: either a list of blocks or an object with a `blocks` list, as Slack's Block Kit Builder writes it.",
				VisibleWhen: append(slackWhen("post", "update"), node.VisibilityCondition{Key: "messageType", Equals: "block"}),
			},
			{
				Key: "attachments", Label: "Attachments", Kind: node.PropertyJSON,
				Description: "A list of Slack attachment objects. An attachment's fields may be a list, or n8n's `{\"item\": [...]}` collection of them.",
				VisibleWhen: append(slackWhen("post", "update"), node.VisibilityCondition{Key: "messageType", Equals: "attachment"}),
			},
			{
				Key: "otherOptions", Label: "Options", Kind: node.PropertyCollection,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "post"}, {Key: "operation", Equals: "update"}},
				Fields: []node.PropertyDefinition{
					{Key: "thread_ts", Label: "Reply to a message", Kind: node.PropertyJSON,
						Description: "`{\"replyValues\": {\"thread_ts\": \"…\", \"reply_broadcast\": false}}`: the timestamp of the message to reply to, and whether the reply is also shown in the channel."},
					{Key: "mrkdwn", Label: "Use Markdown", Kind: node.PropertyBoolean, Default: true},
					{Key: "link_names", Label: "Link user and channel names", Kind: node.PropertyBoolean, Default: false},
					{Key: "unfurl_links", Label: "Unfurl links", Kind: node.PropertyBoolean, Default: false},
					{Key: "unfurl_media", Label: "Unfurl media", Kind: node.PropertyBoolean, Default: true},
					{Key: "sendAsUser", Label: "Custom bot username", Kind: node.PropertyString,
						Description: "Post under this name. It needs the chat:write.customize scope."},
					{Key: "botProfile", Label: "Custom bot profile photo", Kind: node.PropertyJSON,
						Description: "`{\"imageValues\": {\"profilePhotoType\": \"emoji\", \"icon_emoji\": \":robot_face:\"}}` or the same with `\"image\"` and an `icon_url`."},
				},
			},
			{
				Key: "updateFields", Label: "Update fields", Kind: node.PropertyCollection,
				VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: "update"}},
				Fields: []node.PropertyDefinition{
					{Key: "link_names", Label: "Link user and channel names", Kind: node.PropertyBoolean, Default: false},
					{Key: "parse", Label: "Parse", Kind: node.PropertyOptions, Default: "none",
						Options: []node.PropertyOption{{Label: "None", Value: "none"}, {Label: "Full", Value: "full"}}},
				},
			},
			{
				Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
				VisibleWhen: slackWhen("history", "replies", "getAll", "search"),
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: 100,
				Description: "How many to return: messages (a channel's newest first), members or search matches.",
				VisibleWhen: slackWhen("history", "replies", "getAll", "search"),
			},
			{
				Key: "filters", Label: "Filters", Kind: node.PropertyCollection,
				VisibleWhen: slackWhen("history", "replies"),
				Fields: []node.PropertyDefinition{
					{Key: "inclusive", Label: "Inclusive", Kind: node.PropertyBoolean, Default: false,
						Description: "Include messages whose timestamp equals Latest or Oldest."},
					{Key: "latest", Label: "Latest", Kind: node.PropertyString,
						Description: "Only messages up to this moment: a date and time, or a Slack timestamp."},
					{Key: "oldest", Label: "Oldest", Kind: node.PropertyString,
						Description: "Only messages from this moment on: a date and time, or a Slack timestamp."},
				},
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				VisibleWhen: slackWhen("search", "getProfile"),
				Fields: []node.PropertyDefinition{
					{Key: "searchChannel", Label: "Search in channel", Kind: node.PropertyJSON,
						Description: "Message search only: a list of channels, by name (#general) or ID, to search in. Each is added to the query as in:."},
					{Key: "include_labels", Label: "Include labels", Kind: node.PropertyBoolean, Default: false,
						Description: "Get profile only: include the labels of the workspace's custom profile fields."},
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
	"message": {"post": true, "update": true, "search": true},
	"channel": {"history": true, "replies": true},
	"user":    {"info": true, "getAll": true, "getPresence": true, "getProfile": true},
}

// SlackSupports reports whether this node runs a resource and operation. The
// importer asks, so the list an import is judged against is the list the
// executor dispatches on.
func SlackSupports(resource, operation string) bool {
	return slackOperations[resource][operation]
}

const slackRuns = "it sends, updates and searches messages, reads a channel's history and a thread's replies, and reads members, their status and their profiles"

func validateSlack(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "resource", "operation") {
		return nil
	}
	resource := strings.TrimSpace(textValue(n.Parameters["resource"], "message"))
	operation := strings.TrimSpace(textValue(n.Parameters["operation"], "post"))
	if !SlackSupports(resource, operation) {
		return fmt.Errorf("the Slack node does not implement %s: %s; %s", resource, operation, slackRuns)
	}
	return nil
}

// SlackExecutor runs the Slack node.
type SlackExecutor struct {
	api *chatAPI
	// sleep is a seam so a test does not wait out a rate limit.
	sleep func(context.Context, time.Duration) error
	// retries is how many times a rate-limited call is sent again.
	retries int
}

// NewSlackExecutor builds the Slack action node over the egress policy.
func NewSlackExecutor(policy safehttp.Policy) *SlackExecutor {
	return &SlackExecutor{api: newChatAPI("Slack", slackAPIRoot, policy), sleep: awaiting.Pause, retries: 3}
}

func (executor *SlackExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if request.FromAIArguments != nil {
		// Run as an agent's tool form: refused before anything is sent. The
		// agent validated the form already; the executor does not take its
		// word.
		if err := refuseWorkspaceToolRun(SlackToolNodeType, ir); err != nil {
			return nil, err
		}
	}
	return chatItems(ctx, withoutALimitOfNothing(ir), input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		resource, operation := chatOperation(resolved, "message", "post")
		switch {
		case resource == "message" && operation == "post":
			return executor.post(ctx, resolved, item, request)
		case resource == "message" && operation == "update":
			return executor.update(ctx, resolved, item, request)
		case resource == "message" && operation == "search":
			return executor.search(ctx, resolved, item, request)
		case resource == "channel" && operation == "history":
			return executor.conversation(ctx, resolved, item, request, "conversations.history")
		case resource == "channel" && operation == "replies":
			return executor.conversation(ctx, resolved, item, request, "conversations.replies")
		case resource == "user" && operation == "getAll":
			return executor.members(ctx, resolved, item, request)
		case resource == "user" && (operation == "info" || operation == "getPresence" || operation == "getProfile"):
			return executor.member(ctx, resolved, item, request, operation)
		default:
			return nil, unsupportedChatOperation(resolved, "Slack", resource, operation)
		}
	})
}

// slackCredentialType is the credential the node signs in with: the one its
// Authentication names, or, when it names none, the OAuth credential if that
// is the only one attached.
func slackCredentialType(ir workflow.IRNode) string {
	switch strings.TrimSpace(textValue(ir.Parameters["authentication"], "")) {
	case "oAuth2":
		return SlackOAuthCredentialType
	case "accessToken":
		return SlackCredentialType
	}
	if strings.TrimSpace(ir.Credentials[SlackCredentialType]) == "" && strings.TrimSpace(ir.Credentials[SlackOAuthCredentialType]) != "" {
		return SlackOAuthCredentialType
	}
	return SlackCredentialType
}

// slackToken says which of a credential's tokens a call is sent with.
type slackToken int

const (
	// slackBotToken is the credential's own token: the pasted access token,
	// or the OAuth credential's bot token.
	slackBotToken slackToken = iota
	// slackUserToken is the OAuth credential's user token, which message
	// search needs. A pasted access token is sent as it is: it is a user
	// token or Slack refuses the search.
	slackUserToken
)

// slack calls one Web API method and refuses an answer Slack marked as failed.
//
// Slack answers 200 to a call it refused and says why in `error`, so the
// status proves nothing. Treating `ok: false` as the failure it is keeps a
// message that was never posted from flowing on as a success. A call Slack
// rate limits (429) is sent again after the Retry-After it names, a bounded
// number of times.
func (executor *SlackExecutor) slack(ctx context.Context, ir workflow.IRNode, request engine.Request, method, apiMethod string, query url.Values, body any) (map[string]any, error) {
	return executor.slackWith(ctx, ir, request, slackBotToken, method, apiMethod, query, body)
}

func (executor *SlackExecutor) slackWith(ctx context.Context, ir workflow.IRNode, request engine.Request, token slackToken, method, apiMethod string, query url.Values, body any) (map[string]any, error) {
	for attempt := 0; ; attempt++ {
		contents, response, err := executor.send(ctx, ir, request, token, method, apiMethod, query, body)
		if err != nil {
			return nil, err
		}
		if response.StatusCode == http.StatusTooManyRequests && attempt < executor.retries {
			wait, known := slackRetryAfter(response.Header.Get("Retry-After"))
			if known && wait <= slackMaxWait {
				if err := executor.sleep(ctx, wait); err != nil {
					return nil, err
				}
				continue
			}
		}
		if response.StatusCode >= 400 {
			return nil, executor.api.statusError(ir, request, apiMethod, response, contents)
		}
		answer, err := executor.api.decodeObject(ir, contents)
		if err != nil {
			return nil, err
		}
		if accepted, _ := answer["ok"].(bool); !accepted {
			return nil, slackRefusal(ir, apiMethod, answer)
		}
		return answer, nil
	}
}

// slackRefusal is the error for an answer with `ok: false`: Slack's reason,
// the scope it says is missing, and for a search refused a bot token, what
// token it needs.
func slackRefusal(ir workflow.IRNode, apiMethod string, answer map[string]any) error {
	code := textValue(answer["error"], "no reason given")
	reason := code
	if needed := textValue(answer["needed"], ""); needed != "" {
		reason += " (the token needs the " + needed + " scope)"
	}
	if code == "not_allowed_token_type" && apiMethod == "search.messages" {
		reason += ": Slack searches messages with a user token only. Connect a Slack OAuth2 credential with search:read in its User scopes, " +
			"or use an access token that is a user token (xoxp-) with the search:read scope; a bot token (xoxb-) cannot search"
	}
	return fmt.Errorf("node %q: Slack refused %s: %s", ir.Name, apiMethod, reason)
}

// slackRetryAfter reads Slack's Retry-After, a whole number of seconds.
func slackRetryAfter(raw string) (time.Duration, bool) {
	seconds, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || seconds < 0 {
		return 0, false
	}
	return time.Duration(seconds) * time.Second, true
}

// send makes one call under the node's credential.
func (executor *SlackExecutor) send(ctx context.Context, ir workflow.IRNode, request engine.Request, token slackToken, method, apiMethod string, query url.Values, body any) ([]byte, *http.Response, error) {
	credentialType := slackCredentialType(ir)
	if token == slackBotToken || credentialType != SlackOAuthCredentialType {
		return executor.api.call(ctx, request, ir, credentialType, method, "/"+apiMethod, query, body)
	}
	// The user token is not the type's bearer value, so it is placed here,
	// after the same checks the engine applies: the credential is the one
	// the node attached, of the type it names, and allowed on this host.
	credential, found, err := request.ResolveAttachedCredential(ctx, ir, credentialType)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, nil, fmt.Errorf("node %q: no %s credential is attached to it", ir.Name, credentialType)
	}
	userToken := strings.TrimSpace(credential.Fields[slackUserTokenField])
	if userToken == "" {
		return nil, nil, fmt.Errorf("node %q: %s needs a Slack user token, and credential %q holds none: add search:read to its User scopes and press Connect again", ir.Name, apiMethod, credential.Name)
	}
	target, err := url.Parse(executor.api.root + "/" + apiMethod)
	if err != nil {
		return nil, nil, fmt.Errorf("node %q: the Slack address could not be built", ir.Name)
	}
	if len(query) > 0 {
		target.RawQuery = query.Encode()
	}
	httpRequest, err := executor.api.newRequest(ctx, ir, method, target, body)
	if err != nil {
		return nil, nil, err
	}
	if err := credential.ScopeRequest(httpRequest); err != nil {
		return nil, nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	httpRequest.Header.Set("Authorization", "Bearer "+userToken)
	return executor.api.send(ir, httpRequest)
}

func (executor *SlackExecutor) post(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	target, err := slackTarget(ir, request.FromAIArguments != nil)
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

// slackLimit reads Return All and Limit: how many to return, with zero for
// all of them.
func slackLimit(ir workflow.IRNode) (int, error) {
	if boolValue(ir.Parameters["returnAll"]) {
		return 0, nil
	}
	return googleLimit(ir, 100)
}

// slackPages reads a cursor-paged list: it asks for a page, takes the entries
// under key, and follows response_metadata.next_cursor until it has limit
// entries (all of them when limit is zero), the list ends, or the page bound
// is reached.
func (executor *SlackExecutor) slackPages(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, apiMethod, key string, base url.Values, limit int, what string) ([]workflow.Item, error) {
	capacity := limit
	if capacity <= 0 || capacity > slackHistoryPage {
		capacity = slackHistoryPage
	}
	entries := make([]workflow.Item, 0, capacity)
	cursor := ""
	for page := 0; ; page++ {
		if page >= slackHistoryMaxPages {
			return nil, fmt.Errorf("node %q: %s did not end after %d pages; set a limit or narrow it", ir.Name, what, slackHistoryMaxPages)
		}
		query := url.Values{}
		for name, values := range base {
			query[name] = values
		}
		size := slackHistoryPage
		if limit > 0 && limit-len(entries) < size {
			size = limit - len(entries)
		}
		query.Set("limit", strconv.Itoa(size))
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		answer, err := executor.slack(ctx, ir, request, http.MethodGet, apiMethod, query, nil)
		if err != nil {
			return nil, err
		}
		list, _ := answer[key].([]any)
		for _, entry := range list {
			if object, ok := entry.(map[string]any); ok {
				entries = append(entries, workflow.Item{JSON: object, Paired: item.Paired})
			}
			if limit > 0 && len(entries) >= limit {
				return entries, nil
			}
		}
		cursor = strings.TrimSpace(textValue(mapValue(answer["response_metadata"])["next_cursor"], ""))
		if cursor == "" {
			return entries, nil
		}
	}
}

// conversation reads a channel's history (conversations.history) or one
// thread's replies, the parent message first (conversations.replies), one
// item a message.
func (executor *SlackExecutor) conversation(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, apiMethod string) ([]workflow.Item, error) {
	channel, err := slackChannel(ir.Parameters["channelId"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	filters := mapValue(ir.Parameters["filters"])
	base := url.Values{"channel": {channel}}
	what := "the channel's history"
	if apiMethod == "conversations.replies" {
		ts := slackTimestamp(ir.Parameters["ts"])
		if ts == "" {
			return nil, fmt.Errorf("node %q: the timestamp of the thread's parent message is required", ir.Name)
		}
		base.Set("ts", ts)
		what = "the thread"
	}
	if boolValue(filters["inclusive"]) {
		base.Set("inclusive", "true")
	}
	location, _, err := workflowLocation("", request.Workflow.Timezone)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	for _, bound := range []string{"latest", "oldest"} {
		moment, err := slackMoment(filters[bound], location)
		if err != nil {
			return nil, fmt.Errorf("node %q: the %s filter %w", ir.Name, bound, err)
		}
		if moment != "" {
			base.Set(bound, moment)
		}
	}
	limit, err := slackLimit(ir)
	if err != nil {
		return nil, err
	}
	return executor.slackPages(ctx, ir, item, request, apiMethod, "messages", base, limit, what)
}

// members lists the workspace's members (users.list), one item a member.
func (executor *SlackExecutor) members(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	limit, err := slackLimit(ir)
	if err != nil {
		return nil, err
	}
	return executor.slackPages(ctx, ir, item, request, "users.list", "members", url.Values{}, limit, "the member list")
}

// member reads one member: their user record (users.info), their presence
// (users.getPresence, Slack's whole answer) or their profile
// (users.profile.get, the profile alone).
func (executor *SlackExecutor) member(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request, operation string) ([]workflow.Item, error) {
	user := locatorValue(ir.Parameters["user"])
	if user == "" {
		return nil, fmt.Errorf("node %q: the user is required", ir.Name)
	}
	if mode, _ := mapValue(ir.Parameters["user"])["mode"].(string); mode == "username" {
		return nil, fmt.Errorf("node %q: Slack reads a member by ID (U0123456789), not by username", ir.Name)
	}
	query := url.Values{"user": {user}}
	apiMethod, key := "users.info", "user"
	switch operation {
	case "getPresence":
		apiMethod, key = "users.getPresence", ""
	case "getProfile":
		apiMethod, key = "users.profile.get", "profile"
		if boolValue(mapValue(ir.Parameters["options"])["include_labels"]) {
			query.Set("include_labels", "true")
		}
	}
	answer, err := executor.slack(ctx, ir, request, http.MethodGet, apiMethod, query, nil)
	if err != nil {
		return nil, err
	}
	result := answer
	if key != "" {
		object, ok := answer[key].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("node %q: Slack's %s answer holds no %s", ir.Name, apiMethod, key)
		}
		result = object
	}
	return []workflow.Item{{JSON: result, Paired: item.Paired}}, nil
}

// search finds messages (search.messages), one item a match. Slack serves it
// to a user token only; the OAuth credential's user token is sent.
func (executor *SlackExecutor) search(ctx context.Context, ir workflow.IRNode, item workflow.Item, request engine.Request) ([]workflow.Item, error) {
	query := strings.TrimSpace(textValue(ir.Parameters["query"], ""))
	if query == "" {
		return nil, fmt.Errorf("node %q: the search query is empty", ir.Name)
	}
	channels, err := slackSearchChannels(mapValue(ir.Parameters["options"])["searchChannel"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	if len(channels) > 0 && request.FromAIArguments != nil && slackSearchModifier.MatchString(query) {
		// Run as an agent's tool confined to the author's channels: a
		// model's in: would widen the search past them.
		return nil, fmt.Errorf("node %q: the search query names a channel or person with in: or -in:, and this tool searches only the channels its author chose; leave them out of the query", ir.Name)
	}
	for _, channel := range channels {
		query += " in:" + channel
	}
	base := url.Values{"query": {query}}
	switch sort := strings.TrimSpace(textValue(ir.Parameters["sort"], "desc")); sort {
	case "relevance":
		base.Set("sort", "score")
	case "asc", "desc":
		base.Set("sort", "timestamp")
		base.Set("sort_dir", sort)
	default:
		return nil, fmt.Errorf("node %q: sort %q is not one Slack's search takes: desc, asc or relevance", ir.Name, sort)
	}
	limit, err := slackLimit(ir)
	if err != nil {
		return nil, err
	}
	// The size stays the same for every page: Slack counts pages in it, so a
	// smaller last page would be a page of the results read already.
	size := slackSearchPage
	if limit > 0 {
		size = min(size, limit)
	}
	matches := make([]workflow.Item, 0)
	for page := 1; ; page++ {
		if page > slackSearchMaxPages {
			// Slack serves no page past its hundredth.
			return matches, nil
		}
		params := url.Values{}
		for name, values := range base {
			params[name] = values
		}
		params.Set("count", strconv.Itoa(size))
		params.Set("page", strconv.Itoa(page))
		answer, err := executor.slackWith(ctx, ir, request, slackUserToken, http.MethodGet, "search.messages", params, nil)
		if err != nil {
			return nil, err
		}
		messages := mapValue(answer["messages"])
		list, _ := messages["matches"].([]any)
		for _, entry := range list {
			if object, ok := entry.(map[string]any); ok {
				matches = append(matches, workflow.Item{JSON: object, Paired: item.Paired})
			}
			if limit > 0 && len(matches) >= limit {
				return matches, nil
			}
		}
		pages := int(numberValue(mapValue(messages["paging"])["pages"]))
		if len(list) == 0 || page >= pages {
			return matches, nil
		}
	}
}

// slackSearchChannels reads Search in Channel: a list of channel names or IDs
// (or one, or a comma-separated line), each as Slack's search syntax writes
// it: in:#name, or in:<#C0123456789> for an ID.
func slackSearchChannels(raw any) ([]string, error) {
	decoded, err := jsonParameter(raw)
	if err != nil {
		// Not JSON: a plain list of names, one line.
		decoded = raw
	}
	var entries []string
	switch typed := decoded.(type) {
	case nil:
	case []any:
		for _, entry := range typed {
			entries = append(entries, textValue(entry, ""))
		}
	case string:
		entries = strings.Split(typed, ",")
	default:
		return nil, fmt.Errorf("search in channel must be a list of channel names or IDs")
	}
	channels := make([]string, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		switch {
		case entry == "":
		case slackChannelInURL.MatchString(entry):
			channels = append(channels, "<#"+entry+">")
		case strings.ContainsAny(entry, " \t\n<>"):
			return nil, fmt.Errorf("search in channel holds %q, which is not a channel name or ID", entry)
		default:
			channels = append(channels, "#"+strings.TrimPrefix(entry, "#"))
		}
	}
	return channels, nil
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
		body["attachments"] = slackAttachments(attachments)
	default:
		return fmt.Errorf("node %q: message type %q is not one this node sends", ir.Name, messageType)
	}
	if strings.TrimSpace(text) != "" {
		body["text"] = text
	}
	return nil
}

// slackTarget is where a message goes: a channel, or a member for a direct
// message, which the Web API accepts in the same field. Run as an agent's
// tool (toolRun), the target must be of the kind the author chose: the
// field takes either, so a model's value could otherwise send a channel
// message to a member or a direct message to a channel.
func slackTarget(ir workflow.IRNode, toolRun bool) (string, error) {
	if strings.TrimSpace(textValue(ir.Parameters["select"], "channel")) == "user" {
		user := locatorValue(ir.Parameters["user"])
		if user == "" {
			return "", fmt.Errorf("node %q: the user to message is required", ir.Name)
		}
		if toolRun && (strings.HasPrefix(user, "#") || slackChannelInURL.MatchString(user)) {
			return "", fmt.Errorf("node %q: the user to message, %q, is a channel, and this tool sends direct messages to members only", ir.Name, user)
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
	if toolRun && (strings.HasPrefix(channel, "@") || slackMemberID.MatchString(channel)) {
		return "", fmt.Errorf("node %q: the channel, %q, is a member, and this tool sends to channels only", ir.Name, channel)
	}
	return channel, nil
}

// slackMemberID is a member's ID: a user (U) or an Enterprise Grid user (W).
var slackMemberID = regexp.MustCompile(`^[UW][A-Z0-9]{8,}$`)

// slackSearchModifier is Slack search's in: or -in: modifier, as a word of
// its own, in any case.
var slackSearchModifier = regexp.MustCompile(`(?i)(^|[^\pL\pN_])-?in:`)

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
// and time as the seconds Slack compares. One without an offset is a time in
// the workflow's zone.
func slackMoment(raw any, location *time.Location) (string, error) {
	text := strings.TrimSpace(textValue(raw, ""))
	if text == "" {
		return "", nil
	}
	if _, err := strconv.ParseFloat(text, 64); err == nil {
		return text, nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if moment, err := time.ParseInLocation(layout, text, location); err == nil {
			return strconv.FormatFloat(float64(moment.UnixMicro())/1e6, 'f', 6, 64), nil
		}
	}
	return "", fmt.Errorf("is neither a Slack timestamp nor a date and time: %q", text)
}

// slackAttachments is the attachments as Slack takes them. n8n's attachment
// collection keeps an attachment's fields as `{"item": [...]}`; Slack takes
// the list, so the wrapper is taken off. Nothing else is changed.
func slackAttachments(attachments []any) []any {
	unwrapped := make([]any, 0, len(attachments))
	for _, entry := range attachments {
		attachment, ok := entry.(map[string]any)
		if !ok {
			unwrapped = append(unwrapped, entry)
			continue
		}
		if fields, wrapped := attachment["fields"].(map[string]any); wrapped {
			copied := make(map[string]any, len(attachment))
			for key, value := range attachment {
				copied[key] = value
			}
			if items, ok := fields["item"].([]any); ok {
				copied["fields"] = items
			} else if len(fields) == 0 {
				delete(copied, "fields")
			}
			attachment = copied
		}
		unwrapped = append(unwrapped, attachment)
	}
	return unwrapped
}
