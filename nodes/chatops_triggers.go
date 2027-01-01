package nodes

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Slack and WhatsApp triggers.
//
// Both receive a vendor's deliveries on a minted route, and both refuse every
// request they cannot verify. That is deliberately stricter than a pack
// trigger, which leaves a node with no secret unverified so that an imported
// workflow keeps receiving: these two senders always sign, so a request that
// is not signed is not from them, and a trigger with no secret to check
// against has nothing it can safely accept. Verification runs at the HTTP
// boundary, on the bytes as they arrived and before anything reads them as
// JSON, and a refused request never becomes an execution.

const (
	SlackTriggerExecutorID = "core.slackTrigger"
	SlackTriggerNodeType   = "kilasflow.slackTrigger"
	// The two headers Slack signs a request with, and how old a signed
	// timestamp may be before the request is treated as a replay.
	SlackSignatureHeader    = "X-Slack-Signature"
	SlackTimestampHeader    = "X-Slack-Request-Timestamp"
	slackSignatureTolerance = 5 * time.Minute

	WhatsAppTriggerExecutorID = "core.whatsAppTrigger"
	WhatsAppTriggerNodeType   = "kilasflow.whatsAppTrigger"
	// WhatsAppTriggerCredentialType is n8n's name for the trigger's credential.
	WhatsAppTriggerCredentialType = "whatsAppTriggerApi"
	// WhatsAppSignatureHeader carries Meta's signature over the raw body.
	WhatsAppSignatureHeader = "X-Hub-Signature-256"
)

// slackTriggerEvents is n8n's Trigger On list, in n8n's order and under its
// values, because an imported workflow carries these strings.
var slackTriggerEvents = []node.PropertyOption{
	{Label: "Any event", Value: "any_event"},
	{Label: "Bot / app mention", Value: "app_mention"},
	{Label: "File made public", Value: "file_public"},
	{Label: "File shared", Value: "file_share"},
	{Label: "New message posted to channel", Value: "message"},
	{Label: "New public channel created", Value: "channel_created"},
	{Label: "New user", Value: "team_join"},
	{Label: "Reaction added", Value: "reaction_added"},
}

func slackTrigger() node.Definition {
	return node.Definition{
		Type:        SlackTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "Slack Trigger",
		Description: "Starts a workflow when Slack's Events API delivers an event. Every request is checked against the app's signing secret.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:hash"},
		IconColor:   "#611f69",
		Subtitle:    "{{ $parameter.path }}",
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: SlackCredentialType, Required: true}},
		Webhook:     &node.WebhookDeclaration{Name: "default", PathParameter: "path", Method: http.MethodPost},
		ExecutorID:  SlackTriggerExecutorID,
		Parameters: []node.PropertyDefinition{
			{
				Key: "path", Label: "Path", Kind: node.PropertyString, Required: true,
				Description: "A label for this endpoint. The public URL uses an opaque route minted on activation.",
			},
			{
				Key: "setup", Label: "Setting it up", Kind: node.PropertyNotice,
				Description: "Activate the workflow, then paste its webhook URL into your Slack app's Event Subscriptions page as the Request URL and subscribe the app to the bot events you want. The credential needs the app's Signing Secret: without it every request is refused.",
			},
			{
				Key: "trigger", Label: "Trigger on", Kind: node.PropertyMultiOptions, Required: true,
				Default: []any{"message"}, Options: slackTriggerEvents,
				Description: "Which events start the workflow. Slack only delivers the events the app is subscribed to.",
			},
			{
				Key: "watchWorkspace", Label: "Watch whole workspace", Kind: node.PropertyBoolean, Default: false,
				Description: "Act on events from every channel the app can see. Off, only the channel below is watched.",
			},
			slackChannelLocator(node.Visibility{Show: []node.Condition{{Key: "watchWorkspace", Values: []any{false}}}}),
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "userIds", Label: "Users to ignore", Kind: node.PropertyString,
						Description: "Comma-separated member IDs. An event from any of them is answered and ignored, without starting a run."},
					{Key: "ownEvents", Label: "Include the app's own messages", Kind: node.PropertyBoolean, Default: false,
						Description: "Also start for what this Slack app itself posts, shares or reacts to, and for changes to its messages. A workflow that posts to the channel it watches then starts itself, again and again."},
				},
			},
		},
		SharedSettings: sharedSettings(),
		Validate:       validateSlackTrigger,
	}
}

func validateSlackTrigger(n workflow.Node) error {
	if path, _ := n.Parameters["path"].(string); strings.TrimSpace(path) == "" {
		return fmt.Errorf("a Slack trigger needs a path label")
	}
	if len(stringList(n.Parameters["trigger"])) == 0 {
		return fmt.Errorf("a Slack trigger needs at least one event to trigger on")
	}
	if watch, _ := n.Parameters["watchWorkspace"].(bool); !watch && locatorValue(n.Parameters["channelId"]) == "" {
		return fmt.Errorf("a Slack trigger needs a channel to watch, or Watch whole workspace turned on")
	}
	return nil
}

// slackSignatureScheme is Slack's request signature: an HMAC-SHA256, in hex
// behind `v0=`, over `v0:<timestamp>:<raw body>`, with the timestamp held to
// five minutes either way.
var slackSignatureScheme = webhook.HMACScheme{
	Header:          SlackSignatureHeader,
	Algorithm:       "sha256",
	Prefix:          "v0=",
	SigningString:   "v0:{{ .timestamp }}:{{ .body }}",
	TimestampHeader: SlackTimestampHeader,
	Tolerance:       slackSignatureTolerance,
}

// SlackTriggerVerifier refuses a request Slack did not sign.
//
// The check is webhook.HMACSchemeVerifier's: it computes the digest over the
// raw bytes, compares in constant time, and refuses a missing signature, a
// missing or unreadable timestamp, and one outside the tolerance. What this
// adds is where the secret comes from, and that there is no unverified mode:
// a node with no credential, or a credential with no signing secret, refuses
// everything.
func SlackTriggerVerifier(delivery webhook.Delivery) error {
	return webhook.HMACSchemeVerifier(slackSignatureScheme, func(delivery webhook.Delivery) (string, error) {
		return chatTriggerSecret(delivery, SlackCredentialType, "signatureSecret")
	})(delivery)
}

// chatTriggerSecret reads the secret a trigger verifies with out of the
// credential its node carries. An absent credential and an empty field are
// both errors: these triggers have no unverified mode to fall back to.
func chatTriggerSecret(delivery webhook.Delivery, credentialType, field string) (string, error) {
	fields, err := delivery.Fields(credentialType)
	if err != nil {
		return "", err
	}
	secret := strings.TrimSpace(fields[field])
	if secret == "" {
		return "", fmt.Errorf("the %s credential has no %s", credentialType, field)
	}
	return secret, nil
}

// SlackTriggerAnswer answers the Events API's endpoint check.
//
// When a Request URL is saved, Slack posts `{"type": "url_verification",
// "challenge": "…"}` and expects the challenge back. The request is signed
// like any other and has passed SlackTriggerVerifier by the time this runs, so
// the challenge is only ever echoed to Slack.
func SlackTriggerAnswer(delivery webhook.Delivery) (webhook.Reply, bool) {
	body, _ := delivery.Body.(map[string]any)
	if kind, _ := body["type"].(string); kind != "url_verification" {
		return webhook.Reply{}, false
	}
	challenge, _ := body["challenge"].(string)
	return webhook.Reply{Body: []byte(challenge)}, true
}

// SlackTriggerFilter drops a verified delivery the node did not ask for: one
// that is not an event, an event type outside Trigger On, another channel's,
// the app's own, or an ignored member's. It is answered 200, so Slack does not retry it.
func SlackTriggerFilter(delivery webhook.Delivery) (bool, string) {
	body, _ := delivery.Body.(map[string]any)
	event, _ := body["event"].(map[string]any)
	if kind, _ := body["type"].(string); kind != "event_callback" || event == nil {
		return false, "the delivery is not an event"
	}
	parameters := delivery.Binding.Parameters
	if !slackEventSelected(stringList(parameters["trigger"]), event) {
		return false, fmt.Sprintf("event %s is not one this trigger is set to act on", textValue(event["type"], "(untyped)"))
	}
	if watch, _ := parameters["watchWorkspace"].(bool); !watch {
		wanted, err := slackChannel(parameters["channelId"])
		if err != nil {
			return false, "this trigger watches one channel and none is configured"
		}
		if channel := slackEventChannel(event); channel != wanted {
			return false, "the event is from a channel this trigger does not watch"
		}
	}
	options := mapValue(parameters["options"])
	if own, _ := options["ownEvents"].(bool); !own && slackOwnEvent(body, event) {
		return false, "the event is this Slack app's own"
	}
	ignored := options["userIds"]
	user := textValue(event["user"], "")
	for _, id := range slackIDList(ignored) {
		if id == user && user != "" {
			return false, "the event is from a user this trigger ignores"
		}
	}
	return true, ""
}

// slackOwnEvent is true for what the app that delivers the event did itself. Slack
// tells an app of its own messages as of anybody's, so a workflow that answers in
// the channel it watches would answer itself without end.
//
// A message carries the ID of the app that posted it, and one that was edited or
// deleted carries it on the message inside. Otherwise the event names the user who
// did it, for an app its bot user, which the delivery lists under authorizations.
func slackOwnEvent(body, event map[string]any) bool {
	bots := map[string]bool{}
	authorizations, _ := body["authorizations"].([]any)
	for _, raw := range authorizations {
		authorization := mapValue(raw)
		if bot, _ := authorization["is_bot"].(bool); bot {
			bots[textValue(authorization["user_id"], "")] = true
		}
	}
	delete(bots, "")
	id := func(value any) string { text, _ := value.(string); return text }
	app := id(body["api_app_id"])
	for _, message := range []map[string]any{event, mapValue(event["message"]), mapValue(event["previous_message"])} {
		if app != "" && (id(message["app_id"]) == app || id(mapValue(message["bot_profile"])["app_id"]) == app) || bots[id(message["user"])] {
			return true
		}
	}
	// A shared file and a new channel name who did it elsewhere.
	return bots[id(event["user_id"])] || bots[id(mapValue(event["channel"])["creator"])]
}

// slackEventSelected reports whether an event is one of the selected kinds.
// A shared file arrives as a message with a subtype, which is how n8n's
// "File Shared" is told apart from "New Message".
func slackEventSelected(selected []string, event map[string]any) bool {
	kind, _ := event["type"].(string)
	subtype, _ := event["subtype"].(string)
	for _, wanted := range selected {
		switch wanted {
		case "any_event":
			return true
		case "file_share":
			if kind == "message" && subtype == "file_share" {
				return true
			}
		default:
			if wanted == kind {
				return true
			}
		}
	}
	return false
}

// slackEventChannel finds the channel an event belongs to. Most events name
// it directly; a reaction names it on the item reacted to, and a channel
// event carries the channel as an object.
func slackEventChannel(event map[string]any) string {
	switch channel := event["channel"].(type) {
	case string:
		return channel
	case map[string]any:
		id, _ := channel["id"].(string)
		return id
	}
	if channel, _ := mapValue(event["item"])["channel"].(string); channel != "" {
		return channel
	}
	channel, _ := event["channel_id"].(string)
	return channel
}

// slackIDList reads a list of IDs stored as a list or as comma-separated text.
func slackIDList(raw any) []string {
	if text, ok := raw.(string); ok {
		ids := make([]string, 0)
		for _, entry := range strings.Split(text, ",") {
			if trimmed := strings.TrimSpace(entry); trimmed != "" {
				ids = append(ids, trimmed)
			}
		}
		return ids
	}
	return stringList(raw)
}

// SlackTriggerKind is how the HTTP boundary handles a Slack delivery.
func SlackTriggerKind() webhook.TriggerKind {
	return webhook.TriggerKind{
		Shape:  webhook.ShapeBodyAsItem,
		Verify: SlackTriggerVerifier,
		Answer: SlackTriggerAnswer,
		Accept: SlackTriggerFilter,
	}
}

// SlackTriggerExecutor emits the event a delivery carried.
type SlackTriggerExecutor struct{}

// Execute puts the event object on the node's one output, which is the item
// an imported workflow reads: `$json.text`, `$json.channel`, `$json.user`.
func (SlackTriggerExecutor) Execute(_ context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	item := request.Input
	if event, ok := item.JSON["event"].(map[string]any); ok {
		item.JSON = event
	}
	if item.JSON == nil {
		item.JSON = map[string]any{}
	}
	return workflow.NodeOutput{{item}}, nil
}

// whatsAppTriggerUpdates is n8n's Trigger On list for the WhatsApp trigger:
// the webhook fields of a WhatsApp Business Account.
var whatsAppTriggerUpdates = []node.PropertyOption{
	{Label: "Account review update", Value: "account_review_update"},
	{Label: "Account update", Value: "account_update"},
	{Label: "Business capability update", Value: "business_capability_update"},
	{Label: "Message template quality update", Value: "message_template_quality_update"},
	{Label: "Message template status update", Value: "message_template_status_update"},
	{Label: "Messages", Value: "messages"},
	{Label: "Phone number name update", Value: "phone_number_name_update"},
	{Label: "Phone number quality update", Value: "phone_number_quality_update"},
	{Label: "Security", Value: "security"},
	{Label: "Template category update", Value: "template_category_update"},
}

// whatsAppMessageStatuses is n8n's list for the option of the same name.
var whatsAppMessageStatuses = []node.PropertyOption{
	{Label: "All", Value: "all"},
	{Label: "Deleted", Value: "deleted"},
	{Label: "Delivered", Value: "delivered"},
	{Label: "Failed", Value: "failed"},
	{Label: "Read", Value: "read"},
	{Label: "Sent", Value: "sent"},
}

func whatsAppTrigger() node.Definition {
	return node.Definition{
		Type:        WhatsAppTriggerNodeType,
		Version:     workflow.V(1),
		DisplayName: "WhatsApp Trigger",
		Description: "Starts a workflow when Meta delivers a WhatsApp Business Account event. Every delivery is checked against the app secret.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:message-circle-more"},
		IconColor:   "#25d366",
		Subtitle:    "{{ $parameter.path }}",
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: WhatsAppTriggerCredentialType, Required: true}},
		// Meta checks the callback URL with a GET before it posts anything to
		// it, so the route answers both.
		Webhook: &node.WebhookDeclaration{
			Name: "default", PathParameter: "path", Method: http.MethodPost, HandshakeMethod: http.MethodGet,
		},
		ExecutorID: WhatsAppTriggerExecutorID,
		Parameters: []node.PropertyDefinition{
			{
				Key: "path", Label: "Path", Kind: node.PropertyString, Required: true,
				Description: "A label for this endpoint. The public URL uses an opaque route minted on activation.",
			},
			{
				Key: "setup", Label: "Setting it up", Kind: node.PropertyNotice,
				Description: "Activate the workflow, then enter its webhook URL as the Callback URL in the Meta app's WhatsApp configuration, with the credential's verify token, and subscribe to the fields you want. This server does not register the subscription for you.",
			},
			{
				Key: "updates", Label: "Trigger on", Kind: node.PropertyMultiOptions, Required: true,
				Default: []any{"messages"}, Options: whatsAppTriggerUpdates,
				Description: "Which webhook fields start the workflow. Meta only delivers the fields the app is subscribed to.",
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "messageStatusUpdates", Label: "Message status updates", Kind: node.PropertyMultiOptions,
						Options: whatsAppMessageStatuses,
						Description: "Also start when a message you sent gets one of these statuses. Meta reports them under Messages. " +
							"A workflow that sends a message whenever it starts then starts itself, again and again."},
				},
			},
		},
		SharedSettings: sharedSettings(),
		Validate:       validateWhatsAppTrigger,
	}
}

func validateWhatsAppTrigger(n workflow.Node) error {
	if path, _ := n.Parameters["path"].(string); strings.TrimSpace(path) == "" {
		return fmt.Errorf("a WhatsApp trigger needs a path label")
	}
	if len(stringList(n.Parameters["updates"])) == 0 {
		return fmt.Errorf("a WhatsApp trigger needs at least one update to trigger on")
	}
	return nil
}

// whatsAppSignatureScheme is Meta's delivery signature: an HMAC-SHA256 of the
// raw body under the app secret, in hex behind `sha256=`.
var whatsAppSignatureScheme = webhook.HMACScheme{
	Header:    WhatsAppSignatureHeader,
	Algorithm: "sha256",
	Prefix:    "sha256=",
}

// WhatsAppTriggerVerifier refuses a request Meta did not send.
//
// The route receives two kinds of request and each proves itself its own way.
// The callback handshake is a GET carrying the verify token typed into Meta's
// configuration, compared here in constant time. A delivery is a POST signed
// with the app secret. Anything else, and either kind without its proof, is
// refused; there is no unverified mode.
func WhatsAppTriggerVerifier(delivery webhook.Delivery) error {
	if delivery.Request.Method != http.MethodGet {
		return webhook.HMACSchemeVerifier(whatsAppSignatureScheme, func(delivery webhook.Delivery) (string, error) {
			return chatTriggerSecret(delivery, WhatsAppTriggerCredentialType, "clientSecret")
		})(delivery)
	}
	query := delivery.Request.URL.Query()
	if query.Get("hub.mode") != "subscribe" || query.Get("hub.challenge") == "" {
		return fmt.Errorf("this endpoint answers Meta's subscription handshake and signed deliveries only")
	}
	expected, err := chatTriggerSecret(delivery, WhatsAppTriggerCredentialType, "verifyToken")
	if err != nil {
		return fmt.Errorf("the verify token for this endpoint could not be read")
	}
	if subtle.ConstantTimeCompare([]byte(query.Get("hub.verify_token")), []byte(expected)) != 1 {
		return fmt.Errorf("the hub.verify_token does not match this endpoint's verify token")
	}
	return nil
}

// WhatsAppTriggerAnswer completes the callback handshake by echoing
// `hub.challenge`. It runs only after WhatsAppTriggerVerifier accepted the
// verify token, and a GET is never anything but a handshake.
func WhatsAppTriggerAnswer(delivery webhook.Delivery) (webhook.Reply, bool) {
	if delivery.Request.Method != http.MethodGet {
		return webhook.Reply{}, false
	}
	return webhook.Reply{Body: []byte(delivery.Request.URL.Query().Get("hub.challenge"))}, true
}

// WhatsAppTriggerFilter drops a verified delivery that carries nothing the
// node asked for.
func WhatsAppTriggerFilter(delivery webhook.Delivery) (bool, string) {
	body, _ := delivery.Body.(map[string]any)
	if object, _ := body["object"].(string); object != "whatsapp_business_account" {
		return false, "the delivery is not a WhatsApp Business Account event"
	}
	if len(whatsAppChanges(body, delivery.Binding.Parameters)) == 0 {
		return false, "the delivery carries no update this trigger is set to act on"
	}
	return true, ""
}

// whatsAppChanges flattens a delivery into its changes, keeping those whose
// field is selected. Each becomes the change's value with the field's name
// beside it, which is the item an imported workflow reads:
// `$json.messages[0].text.body`, `$json.contacts[0].wa_id`, `$json.field`.
//
// Meta reports what became of a message the account sent under the same field as
// one it received. Such a change is left out unless the options name its status:
// a workflow that sends a message for each one would start itself three times over.
func whatsAppChanges(body, parameters map[string]any) []map[string]any {
	wanted := map[string]bool{}
	for _, field := range stringList(parameters["updates"]) {
		wanted[field] = true
	}
	statuses := map[string]bool{}
	for _, status := range stringList(mapValue(parameters["options"])["messageStatusUpdates"]) {
		statuses[status] = true
	}
	changes := make([]map[string]any, 0, 1)
	entries, _ := body["entry"].([]any)
	for _, rawEntry := range entries {
		list, _ := mapValue(rawEntry)["changes"].([]any)
		for _, rawChange := range list {
			change := mapValue(rawChange)
			field, _ := change["field"].(string)
			if !wanted[field] {
				continue
			}
			item := map[string]any{}
			for key, value := range mapValue(change["value"]) {
				item[key] = value
			}
			item["field"] = field
			if reported, isStatus := item["statuses"].([]any); isStatus && field == "messages" && !statuses["all"] {
				reported = slices.DeleteFunc(slices.Clone(reported), func(raw any) bool {
					return !statuses[textValue(mapValue(raw)["status"], "")]
				})
				if len(reported) > 0 {
					item["statuses"] = reported
				} else if delete(item, "statuses"); item["messages"] == nil {
					continue
				}
			}
			changes = append(changes, item)
		}
	}
	return changes
}

// WhatsAppTriggerKind is how the HTTP boundary handles a WhatsApp delivery.
func WhatsAppTriggerKind() webhook.TriggerKind {
	return webhook.TriggerKind{
		Shape:  webhook.ShapeBodyAsItem,
		Verify: WhatsAppTriggerVerifier,
		Answer: WhatsAppTriggerAnswer,
		Accept: WhatsAppTriggerFilter,
	}
}

// WhatsAppTriggerExecutor emits one item per selected change in a delivery.
type WhatsAppTriggerExecutor struct{}

func (WhatsAppTriggerExecutor) Execute(_ context.Context, ir workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	changes := whatsAppChanges(request.Input.JSON, ir.Parameters)
	items := make([]workflow.Item, 0, len(changes))
	for _, change := range changes {
		items = append(items, workflow.Item{JSON: change})
	}
	return workflow.NodeOutput{items}, nil
}
