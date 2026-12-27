package nodes

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	DiscordExecutorID = "core.discord"
	DiscordNodeType   = "kilasflow.discord"
	// n8n's own credential names, one per connection type.
	DiscordBotCredentialType     = "discordBotApi"
	DiscordWebhookCredentialType = "discordWebhookApi"
	// discordAPIRoot is the only address a bot call goes to.
	discordAPIRoot = "https://discord.com/api/v10"
)

// discordWebhookHosts are the hosts a webhook credential's URL may name:
// Discord's own, under its current and its former domain.
var discordWebhookHosts = []string{"discord.com", "discordapp.com"}

func discordNode() node.Definition {
	bot := []node.VisibilityCondition{{Key: "authentication", Equals: "botToken"}}
	return node.Definition{
		Type:        DiscordNodeType,
		Version:     workflow.V(2),
		DisplayName: "Discord",
		Description: "Sends a Discord message, as a bot or through a channel webhook.",
		Category:    "Communication",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:headset"},
		IconColor:   "#5865f2",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{
			{Type: DiscordBotCredentialType, Required: true, VisibleWhen: bot},
			{Type: DiscordWebhookCredentialType, Required: true, VisibleWhen: []node.VisibilityCondition{{Key: "authentication", Equals: "webhook"}}},
		},
		Parameters: []node.PropertyDefinition{
			{
				Key: "authentication", Label: "Connection type", Kind: node.PropertyOptions, Default: "botToken",
				Options: []node.PropertyOption{
					{Label: "Bot token", Value: "botToken"},
					{Label: "Webhook", Value: "webhook"},
				},
				Description: "A bot can post to any channel it has been added to; a webhook posts to the one channel it was created in.",
			},
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "message",
				Options:     []node.PropertyOption{{Label: "Message", Value: "message"}},
				VisibleWhen: bot,
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "send",
				Options: []node.PropertyOption{
					{Label: "Send", Value: "send"},
					{Label: "Send (webhook)", Value: "sendLegacy"},
				},
				Description: "Send is the bot's operation; a webhook connection always sends through the webhook.",
			},
			{
				Key: "guildId", Label: "Server", Kind: node.PropertyResourceLocator, VisibleWhen: bot,
				Description: "The server the channel is in. Kept for imported workflows; a channel ID is enough to send.",
				Modes:       []node.PropertyMode{{Name: "id", Label: "By ID", Kind: node.PropertyString}},
			},
			{
				Key: "sendTo", Label: "Send to", Kind: node.PropertyOptions, Default: "channel", VisibleWhen: bot,
				Options: []node.PropertyOption{{Label: "Channel", Value: "channel"}, {Label: "User", Value: "user"}},
			},
			{
				Key: "channelId", Label: "Channel", Kind: node.PropertyResourceLocator, VisibleWhen: bot,
				Modes: []node.PropertyMode{
					{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "1168516240332034067"},
					{Name: "url", Label: "By URL", Kind: node.PropertyString, Placeholder: "https://discord.com/channels/<server>/<channel>"},
				},
			},
			{
				Key: "userId", Label: "User", Kind: node.PropertyResourceLocator, VisibleWhen: bot,
				Description: "The member to message directly, when Send to is User.",
				Modes:       []node.PropertyMode{{Name: "id", Label: "By ID", Kind: node.PropertyString}},
			},
			{
				Key: "content", Label: "Message", Kind: node.PropertyString,
				TypeOptions: &node.TypeOptions{Rows: 4},
				Description: "Up to 2000 characters.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "tts", Label: "Text-to-speech", Kind: node.PropertyBoolean, Default: false},
					{Key: "flags", Label: "Flags", Kind: node.PropertyMultiOptions,
						Options: []node.PropertyOption{
							{Label: "Suppress embeds", Value: "SUPPRESS_EMBEDS"},
							{Label: "Suppress notifications", Value: "SUPPRESS_NOTIFICATIONS"},
						}},
					{Key: "message_reference", Label: "Message to reply to", Kind: node.PropertyString,
						Description: "The ID of the message this one answers. Bot connection only."},
					{Key: "username", Label: "Username", Kind: node.PropertyString,
						Description: "Post under this name. Webhook connection only."},
					{Key: "avatar_url", Label: "Avatar URL", Kind: node.PropertyString,
						Description: "Post with this avatar. Webhook connection only."},
				},
			},
			{
				Key: "embeds", Label: "Embeds", Kind: node.PropertyFixedCollection,
				Description: "Cards shown under the message, up to 10.",
				TypeOptions: &node.TypeOptions{MultipleValues: true, JSONValue: true},
				Groups:      []node.PropertyGroup{{Key: "values", Label: "Embed", Fields: discordEmbedFields()}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     DiscordExecutorID,
		Validate:       validateDiscord,
	}
}

// discordEmbedFields are one embed's fields, under n8n's names.
func discordEmbedFields() []node.PropertyDefinition {
	fields := []node.VisibilityCondition{{Key: "inputMethod", Equals: "fields"}}
	return []node.PropertyDefinition{
		{
			Key: "inputMethod", Label: "Input method", Kind: node.PropertyOptions, Default: "fields",
			Options:     []node.PropertyOption{{Label: "Enter fields", Value: "fields"}, {Label: "Raw JSON", Value: "json"}},
			Description: "Raw JSON takes everything Discord allows in an embed, such as a footer or columns.",
		},
		{
			Key: "json", Label: "Embed JSON", Kind: node.PropertyJSON, TypeOptions: &node.TypeOptions{Rows: 6},
			Description: "One embed object as Discord documents it, or a list of them.",
			VisibleWhen: []node.VisibilityCondition{{Key: "inputMethod", Equals: "json"}},
		},
		{Key: "title", Label: "Title", Kind: node.PropertyString, VisibleWhen: fields},
		{Key: "description", Label: "Description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3}, VisibleWhen: fields},
		{Key: "url", Label: "URL", Kind: node.PropertyString, Description: "Where the title links to.", VisibleWhen: fields},
		{Key: "color", Label: "Color", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Editor: node.EditorColor}, Description: "The bar on the left of the embed, such as #5865f2.", VisibleWhen: fields},
		{Key: "author", Label: "Author", Kind: node.PropertyString, Description: "The name above the title.", VisibleWhen: fields},
		{Key: "image", Label: "Image URL", Kind: node.PropertyString, VisibleWhen: fields},
		{Key: "thumbnail", Label: "Thumbnail URL", Kind: node.PropertyString, Description: "The small picture on the right.", VisibleWhen: fields},
		{
			Key: "timestamp", Label: "Timestamp", Kind: node.PropertyString, Description: "A date and time such as 2026-12-24T09:00:00Z.",
			VisibleWhen: fields,
		},
	}
}

// DiscordSupports reports whether this node runs a connection type, resource
// and operation. The importer asks before it maps a node here.
func DiscordSupports(authentication, resource, operation string) bool {
	switch authentication {
	case "webhook":
		return operation == "sendLegacy"
	case "botToken":
		return resource == "message" && operation == "send"
	default:
		return false
	}
}

func discordSelection(parameters map[string]any) (authentication, resource, operation string) {
	authentication = strings.TrimSpace(textValue(parameters["authentication"], "botToken"))
	resource = strings.TrimSpace(textValue(parameters["resource"], "message"))
	operation = strings.TrimSpace(textValue(parameters["operation"], "send"))
	if authentication == "webhook" {
		// A webhook has one thing it can do, whatever the bot-side pickers
		// were left on.
		operation = "sendLegacy"
	}
	return authentication, resource, operation
}

func validateDiscord(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "authentication", "resource", "operation") {
		return nil
	}
	authentication, resource, operation := discordSelection(n.Parameters)
	if !DiscordSupports(authentication, resource, operation) {
		return fmt.Errorf("the Discord node does not implement %s: %s with the %s connection; it sends messages as a bot or through a webhook", resource, operation, authentication)
	}
	return nil
}

// DiscordExecutor runs the Discord node.
type DiscordExecutor struct {
	api *chatAPI
	// webhookHosts are the hosts a webhook URL may name.
	webhookHosts []string
	// webhookScheme is the scheme a webhook URL must use.
	webhookScheme string
}

// NewDiscordExecutor builds the Discord action node over the egress policy.
func NewDiscordExecutor(policy safehttp.Policy) *DiscordExecutor {
	api := newChatAPI("Discord", discordAPIRoot, policy)
	// Discord takes about five messages in five seconds for one channel, and
	// says how long to wait.
	api.rateLimitWaits = make([]time.Duration, 5)
	return &DiscordExecutor{
		api:           api,
		webhookHosts:  discordWebhookHosts,
		webhookScheme: "https",
	}
}

func (executor *DiscordExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		authentication, resource, operation := discordSelection(resolved.Parameters)
		if !DiscordSupports(authentication, resource, operation) {
			return nil, unsupportedChatOperation(resolved, "Discord", resource, operation+" ("+authentication+" connection)")
		}
		message, err := discordMessage(resolved, authentication == "webhook")
		if err != nil {
			return nil, err
		}
		var answer map[string]any
		if authentication == "webhook" {
			answer, err = executor.sendWebhook(ctx, resolved, request, message)
		} else {
			answer, err = executor.sendBot(ctx, resolved, request, message)
		}
		if err != nil {
			return nil, err
		}
		return []workflow.Item{{JSON: answer, Paired: item.Paired}}, nil
	})
}

// bot calls the bot API and refuses any answer that is not a success.
func (executor *DiscordExecutor) bot(ctx context.Context, ir workflow.IRNode, request engine.Request, action, path string, body any) (map[string]any, error) {
	contents, response, err := executor.api.call(ctx, request, ir, DiscordBotCredentialType, http.MethodPost, path, nil, body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 300 {
		return nil, executor.api.statusError(ir, request, action, response, contents)
	}
	return executor.api.decodeObject(ir, contents)
}

func (executor *DiscordExecutor) sendBot(ctx context.Context, ir workflow.IRNode, request engine.Request, message map[string]any) (map[string]any, error) {
	channel := ""
	if strings.TrimSpace(textValue(ir.Parameters["sendTo"], "channel")) == "user" {
		user := locatorValue(ir.Parameters["userId"])
		if user == "" {
			return nil, fmt.Errorf("node %q: the user to message is required", ir.Name)
		}
		// A direct message goes to a channel of its own, which Discord opens
		// (or returns, when it exists) for the bot and that member.
		opened, err := executor.bot(ctx, ir, request, "opening a direct message", "/users/@me/channels", map[string]any{"recipient_id": user})
		if err != nil {
			return nil, err
		}
		channel = strings.TrimSpace(textValue(opened["id"], ""))
		if channel == "" {
			return nil, fmt.Errorf("node %q: Discord opened no direct message channel for that user", ir.Name)
		}
	} else {
		var err error
		if channel, err = discordChannel(ir.Parameters["channelId"]); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
	}
	return executor.bot(ctx, ir, request, "sending a message", "/channels/"+url.PathEscape(channel)+"/messages", message)
}

// sendWebhook posts to the webhook the credential holds.
//
// The URL is the credential's own secret, so it is checked before anything is
// sent to it: it must be a webhook address on one of Discord's hosts, over
// TLS. That, and the credential's own host scope, is what keeps a credential
// edited to name some other address from turning this node into a request to
// it. The URL never appears in an error.
func (executor *DiscordExecutor) sendWebhook(ctx context.Context, ir workflow.IRNode, request engine.Request, message map[string]any) (map[string]any, error) {
	credential, found, err := request.ResolveAttachedCredential(ctx, ir, DiscordWebhookCredentialType)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("node %q: no %s credential is attached to it", ir.Name, DiscordWebhookCredentialType)
	}
	if err := credential.CheckType(DiscordWebhookCredentialType); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	target, err := url.Parse(strings.TrimSpace(credential.Fields["webhookUri"]))
	if err != nil || target.Host == "" {
		return nil, fmt.Errorf("node %q: the Discord webhook credential does not hold a URL", ir.Name)
	}
	if target.Scheme != executor.webhookScheme || target.User != nil || !discordWebhookPath(target.Path) || !executor.webhookHost(target.Hostname()) {
		return nil, fmt.Errorf("node %q: the Discord webhook credential must hold a webhook URL on %s, in the form https://discord.com/api/webhooks/<id>/<token>", ir.Name, strings.Join(discordWebhookHosts, " or "))
	}
	// `wait` makes Discord answer with the message it created rather than an
	// empty 204, so the node has something to pass on.
	query := target.Query()
	query.Set("wait", "true")
	target.RawQuery = query.Encode()
	target.Fragment = ""

	httpRequest, err := executor.api.newRequest(ctx, ir, http.MethodPost, target, message)
	if err != nil {
		return nil, err
	}
	if err := credential.ScopeRequest(httpRequest); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	contents, response, err := executor.api.send(ir, httpRequest)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 300 {
		return nil, executor.api.statusError(ir, request, "the webhook message", response, contents)
	}
	return executor.api.decodeObject(ir, contents)
}

func (executor *DiscordExecutor) webhookHost(host string) bool {
	host = strings.ToLower(host)
	for _, allowed := range executor.webhookHosts {
		if host == allowed {
			return true
		}
	}
	return false
}

// discordWebhookPath reports whether a path is a webhook's: /api/webhooks/…
// or the same under an API version.
func discordWebhookPath(path string) bool {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) >= 2 && segments[0] == "api" && strings.HasPrefix(segments[1], "v") {
		segments = append([]string{"api"}, segments[2:]...)
	}
	return len(segments) == 4 && segments[0] == "api" && segments[1] == "webhooks" && segments[2] != "" && segments[3] != ""
}

// discordChannel reads a channel locator: an ID, or the last segment of a
// channel link.
func discordChannel(raw any) (string, error) {
	value := locatorValue(raw)
	if value == "" {
		return "", fmt.Errorf("the channel is required")
	}
	if strings.Contains(value, "/") {
		parsed, err := url.Parse(value)
		if err != nil {
			return "", fmt.Errorf("the channel link is not a URL")
		}
		segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		value = segments[len(segments)-1]
	}
	if _, err := strconv.ParseUint(value, 10, 64); err != nil {
		return "", fmt.Errorf("the channel must be a Discord channel ID or a link ending in one")
	}
	return value, nil
}

// discordFlags are the message flags the node offers, as Discord's bit values.
var discordFlags = map[string]int{"SUPPRESS_EMBEDS": 1 << 2, "SUPPRESS_NOTIFICATIONS": 1 << 12}

// discordMessage builds the message body both connection types send.
func discordMessage(ir workflow.IRNode, webhook bool) (map[string]any, error) {
	message := map[string]any{}
	content := textValue(ir.Parameters["content"], "")
	if strings.TrimSpace(content) != "" {
		message["content"] = content
	}
	embeds, err := discordEmbeds(ir)
	if err != nil {
		return nil, err
	}
	if len(embeds) > 0 {
		message["embeds"] = embeds
	}
	if len(message) == 0 {
		return nil, fmt.Errorf("node %q: a Discord message needs text or at least one embed", ir.Name)
	}

	options := mapValue(ir.Parameters["options"])
	if boolValue(options["tts"]) {
		message["tts"] = true
	}
	flags := 0
	for _, name := range stringList(options["flags"]) {
		flags |= discordFlags[name]
	}
	if flags != 0 {
		message["flags"] = flags
	}
	if webhook {
		if name := strings.TrimSpace(textValue(options["username"], "")); name != "" {
			message["username"] = name
		}
		if avatar := strings.TrimSpace(textValue(options["avatar_url"], "")); avatar != "" {
			message["avatar_url"] = avatar
		}
	} else if reference := strings.TrimSpace(textValue(options["message_reference"], "")); reference != "" {
		message["message_reference"] = map[string]any{"message_id": reference}
	}
	return message, nil
}

// discordEmbeds reads the embeds collection into Discord's embed objects. A
// list on its own is read as the form shows it: as the embeds. An entry can be
// a row of the form, or an embed as Discord documents it, whose author, image,
// thumbnail, footer and columns are objects: those go out as they are written.
func discordEmbeds(ir workflow.IRNode) ([]any, error) {
	raw, err := jsonParameter(ir.Parameters["embeds"])
	if err != nil {
		return nil, fmt.Errorf("node %q: the embeds are not valid JSON: %w", ir.Name, err)
	}
	if list, bare := raw.([]any); bare {
		raw = map[string]any{"values": list}
	}
	embeds := make([]any, 0)
	for _, entry := range collectionEntries(raw, "values") {
		if strings.TrimSpace(textValue(entry["inputMethod"], "fields")) == "json" {
			decoded, err := jsonParameter(entry["json"])
			if err != nil {
				return nil, fmt.Errorf("node %q: an embed's JSON is not valid: %w", ir.Name, err)
			}
			switch typed := decoded.(type) {
			case map[string]any:
				embeds = append(embeds, typed)
			case []any:
				embeds = append(embeds, typed...)
			case nil:
			default:
				return nil, fmt.Errorf("node %q: an embed's JSON must be an embed object or a list of them", ir.Name)
			}
			continue
		}
		embed := map[string]any{}
		for _, key := range []string{"title", "description", "url", "timestamp"} {
			if value := strings.TrimSpace(textValue(entry[key], "")); value != "" {
				embed[key] = value
			}
		}
		for key, holds := range map[string]string{"author": "name", "image": "url", "thumbnail": "url"} {
			if _, written := entry[key].(map[string]any); written {
				embed[key] = entry[key]
			} else if text := strings.TrimSpace(textValue(entry[key], "")); text != "" {
				embed[key] = map[string]any{holds: text}
			}
		}
		if footer, written := entry["footer"].(map[string]any); written {
			embed["footer"] = footer
		}
		if columns, written := entry["fields"].([]any); written {
			embed["fields"] = columns
		}
		if color, present := discordColor(entry["color"]); present {
			embed["color"] = color
		}
		if len(embed) > 0 {
			embeds = append(embeds, embed)
		}
	}
	return embeds, nil
}

// discordColor reads an embed colour: n8n's colour picker stores `#rrggbb`,
// and Discord takes the same value as an integer.
func discordColor(raw any) (int64, bool) {
	if number, ok := raw.(float64); ok {
		return int64(number), true
	}
	text := strings.TrimPrefix(strings.TrimSpace(textValue(raw, "")), "#")
	if text == "" {
		return 0, false
	}
	parsed, err := strconv.ParseInt(text, 16, 64)
	if err != nil {
		return 0, false
	}
	return parsed, true
}

// chatSelectionIsLiteral reports whether every named parameter is absent or a
// plain string. A selector written as an expression is only known per item,
// so the save-time check leaves it to the run.
func chatSelectionIsLiteral(parameters map[string]any, keys ...string) bool {
	for _, key := range keys {
		switch parameters[key].(type) {
		case nil, string:
		default:
			return false
		}
	}
	return true
}
