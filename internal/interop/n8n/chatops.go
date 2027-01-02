package n8n

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The chat-ops nodes' canonical types, mirrored from the nodes package for the
// same reason every other type here is: the adapter must not depend on the
// node pack. TestChatOpsImportAgreesWithTheNodes keeps the two in step.
const (
	SlackNodeType           = "kilasflow.slack"
	SlackTriggerNodeType    = "kilasflow.slackTrigger"
	DiscordNodeType         = "kilasflow.discord"
	WhatsAppNodeType        = "kilasflow.whatsApp"
	WhatsAppTriggerNodeType = "kilasflow.whatsAppTrigger"
)

const chatOpsRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not send something other than what it was written to send"

// chatSelector reads a selector parameter with n8n's default for it. An
// expression is reported as such: its value is only known per item, so the
// import cannot judge it and the native node refuses an unsupported value by
// name when it runs.
func chatSelector(node Node, key, fallback string) (value string, expression bool) {
	text := stringParameter(node.Parameters, key)
	if strings.HasPrefix(text, "=") {
		return "", true
	}
	return defaultString(text, fallback), false
}

// unknownKeys lists the keys of an option collection that are set and are not
// in the known set, in a stable order.
func unknownKeys(collection any, known map[string]bool) []string {
	options, _ := collection.(map[string]any)
	unknown := make([]string, 0)
	for _, key := range sortedKeys(options) {
		if !known[key] && !ignorableMarkdownOption(options[key]) {
			unknown = append(unknown, key)
		}
	}
	return unknown
}

// keepRead leaves in an export what the node's operation reads. The editor
// stores every default of a form, and what was set for one operation stays when
// another is chosen. A file of n8n's holds neither, and the import refuses one
// that does. Each collection is named with the keys that are read of it; top is
// nil where every parameter stays.
func keepRead(parameters map[string]any, top map[string]bool, collections map[string]map[string]bool) {
	for key := range parameters {
		if top != nil && !top[key] && key != "resource" && key != "operation" {
			delete(parameters, key)
		}
	}
	for collection, read := range collections {
		if options, isMap := parameters[collection].(map[string]any); isMap {
			// A copy, as it may be the document's own.
			options = maps.Clone(options)
			maps.DeleteFunc(options, func(key string, _ any) bool { return !read[key] })
			parameters[collection] = options
		}
	}
}

// --- Slack ---------------------------------------------------------------------

// slackOperations are the resource and operation pairs the native node runs.
var slackOperations = map[string]map[string]bool{
	"message": {"post": true, "update": true, "search": true},
	"channel": {"history": true, "replies": true},
	"user":    {"info": true, "getAll": true, "getPresence": true, "getProfile": true},
}

// n8n's default operation for each Slack resource this file reads.
var slackDefaultOperation = map[string]string{"message": "post", "channel": "create", "user": "info"}

// The options the native node sends. includeLinkToWorkflow is n8n's own
// attribution line and is handled apart, in slackToKilas.
var (
	slackPostOptions = map[string]bool{
		"includeLinkToWorkflow": true, "thread_ts": true, "mrkdwn": true, "link_names": true,
		"unfurl_links": true, "unfurl_media": true, "sendAsUser": true, "botProfile": true,
	}
	slackUpdateFields    = map[string]bool{"link_names": true, "parse": true}
	slackHistoryFilters  = map[string]bool{"inclusive": true, "latest": true, "oldest": true}
	slackOptions         = map[string]map[string]bool{"search": {"searchChannel": true}, "getProfile": {"include_labels": true}}
	slackMemberReads     = map[string]bool{"info": true, "getPresence": true, "getProfile": true}
	slackPagedOperations = map[string]bool{"replies": true, "getAll": true, "search": true}
	// slackActsAsAuthor are the operations whose result depends on whose
	// token is sent: who a message shows as from, and which channels are read.
	slackActsAsAuthor = map[string]bool{"post": true, "update": true, "history": true, "replies": true}
)

const slackRuns = "it sends, updates and searches messages, reads a channel's history and a thread's replies, and reads members, their status and their profiles"

// slackV1 is true for n8n's version 1 Slack node, whose parameters have other
// names; slackV1ToV2 rewrites the ones that map onto the native node.
func slackV1(node Node) bool {
	return node.TypeVersion > 0 && node.TypeVersion < 2
}

func slackToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, lossy := packToN8N(node)
	if read, optional := slackOptions[stringOf(parameters["operation"])]; optional {
		keepRead(parameters, nil, map[string]map[string]bool{"options": read})
	}
	return parameters, lossy
}

// slackImportVersion lands a version 1 node, rewritten onto version 2's
// names, at version 2: the first version whose parameters it now holds.
func slackImportVersion(node Node) workflow.TypeVersion {
	if slackV1(node) {
		return workflow.V(2)
	}
	return workflow.TypeVersion{}
}

func refuseUnsupportedSlack(node Node) string {
	if slackV1(node) {
		translated, refusal := slackV1ToV2(node)
		if refusal != "" {
			return refusal
		}
		node = translated
	}
	if authentication, expression := chatSelector(node, "authentication", "accessToken"); !expression && authentication != "accessToken" && authentication != "oAuth2" {
		return fmt.Sprintf("this Slack node signs in with %q, and KilasFlow's Slack node signs in with an access token (slackApi) or OAuth2 (slackOAuth2Api)", authentication) + chatOpsRefusalTail
	}
	resource, resourceIsExpression := chatSelector(node, "resource", "message")
	if resourceIsExpression {
		return ""
	}
	operation, operationIsExpression := chatSelector(node, "operation", slackDefaultOperation[resource])
	if _, known := slackOperations[resource]; !known {
		return fmt.Sprintf("this Slack node works on the %s resource, which KilasFlow's Slack node does not: %s", resource, slackRuns) + chatOpsRefusalTail
	}
	if operationIsExpression {
		return ""
	}
	if !slackOperations[resource][operation] {
		return fmt.Sprintf("this Slack node runs %s: %s, which KilasFlow's Slack node does not: %s", resource, operation, slackRuns) + chatOpsRefusalTail
	}
	var unknown []string
	switch operation {
	case "post":
		unknown = unknownKeys(node.Parameters["otherOptions"], slackPostOptions)
	case "update":
		unknown = append(unknownKeys(node.Parameters["otherOptions"], slackPostOptions), unknownKeys(node.Parameters["updateFields"], slackUpdateFields)...)
	case "history", "replies":
		unknown = unknownKeys(node.Parameters["filters"], slackHistoryFilters)
	case "search":
		unknown = unknownKeys(node.Parameters["options"], slackOptions[operation])
	case "getProfile":
		unknown = unknownKeys(node.Parameters["options"], slackOptions[operation])
	}
	if len(unknown) > 0 {
		return "this Slack node sets the option " + strings.Join(unknown, ", ") + ", which KilasFlow's Slack node does not implement" + chatOpsRefusalTail
	}
	if slackMemberReads[operation] {
		if locator, _ := node.Parameters["user"].(map[string]any); locator != nil && locator["mode"] == "username" {
			return "this Slack node reads a member by username, and Slack's users methods read a member by ID (U0123456789): " +
				"set the user by ID" + chatOpsRefusalTail
		}
	}
	return ""
}

func slackToKilas(node Node) (map[string]any, []Unsupported) {
	v1 := slackV1(node)
	if v1 {
		// refuseUnsupportedSlack has already refused what does not translate.
		if translated, refusal := slackV1ToV2(node); refusal == "" {
			node = translated
		}
	}
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	issues := make([]Unsupported, 0)
	// The defaults an export leaves out, written down: n8n's are a message
	// post, and the native node must not depend on having the same ones.
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = "message"
	}
	if _, present := parameters["operation"]; !present {
		resource, _ := parameters["resource"].(string)
		parameters["operation"] = defaultString(slackDefaultOperation[resource], "post")
	}
	operation, _ := parameters["operation"].(string)

	// n8n's own default is the access token; an OAuth2 node keeps its
	// selector and so asks for the slackOAuth2Api credential.
	if _, present := parameters["authentication"]; !present {
		parameters["authentication"] = "accessToken"
	} else if authentication, _ := parameters["authentication"].(string); authentication == "oAuth2" && slackActsAsAuthor[operation] {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "authentication",
			Reason: "n8n's Slack OAuth2 credential acted as the person who connected it; this server's Slack OAuth2 credential acts as the app's bot, " +
				"so what this node sends shows the bot as its author and it reads only the channels the bot is in. Invite the bot to those channels before activating.",
		})
	}

	// n8n adds a line crediting the workflow to every message unless the
	// option is switched off, and its default is on. This server never adds
	// one, which is said once rather than left for the first message to show.
	// Version 1 had no such line.
	options, _ := node.Parameters["otherOptions"].(map[string]any)
	if operation == "post" && !v1 {
		if include, set := options["includeLinkToWorkflow"].(bool); !set || include {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "otherOptions.includeLinkToWorkflow",
				Reason: "n8n appends a line crediting the workflow to this message; this server's Slack node sends the message as written, without it",
			})
		}
	}
	if source, ok := parameters["otherOptions"].(map[string]any); ok {
		kept := make(map[string]any, len(source))
		for key, value := range source {
			if key != "includeLinkToWorkflow" {
				kept[key] = value
			}
		}
		parameters["otherOptions"] = kept
	}

	// n8n leaves a limit at its default out of the file, and this node's
	// default may not be n8n's for the operation.
	if slackPagedOperations[operation] {
		returnAll, _ := parameters["returnAll"].(bool)
		if _, present := parameters["limit"]; !present && !returnAll {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "limit",
				Reason: "the limit was left at n8n's default, which the file does not record; this server's Slack node returns up to 100. Set Limit before activating if it should be another number.",
			})
		}
	}
	return parameters, issues
}

// --- Slack version 1 -----------------------------------------------------------

// slackV1Parameters are the version 1 operations that map onto the native
// node, with the version 1 parameters each reads. Anything else set on the
// node is refused by name rather than dropped.
var slackV1Parameters = map[string]map[string][]string{
	"message": {
		"post":   {"channel", "text", "as_user", "attachments", "blocksUi", "jsonParameters", "attachmentsJson", "blocksJson", "otherOptions"},
		"update": {"channelId", "ts", "text", "updateFields"},
	},
	"channel": {
		"history": {"channelId", "returnAll", "limit", "filters"},
		"replies": {"channelId", "ts", "returnAll", "limit", "filters"},
	},
	"user": {
		"info":        {"user"},
		"getPresence": {"user"},
	},
}

// slackV1DefaultOperation is version 1's default operation per resource.
var slackV1DefaultOperation = map[string]string{"message": "post", "channel": "create", "user": "info"}

// slackConversationID is a conversation ID as Slack writes it.
var slackConversationID = regexp.MustCompile(`^[CDG][A-Z0-9]{8,}$`)

const slackV1Refusal = "this Slack node is version 1, and "

// slackV1ToV2 rewrites a version 1 node onto the version 2 names the native
// node reads, or says why it cannot. Version 1 sent what it was given to the
// same Web API methods, so a name that is only spelled differently maps; a
// setting with no equivalent refuses the node.
func slackV1ToV2(node Node) (Node, string) {
	source := node.Parameters
	resource, resourceIsExpression := chatSelector(node, "resource", "message")
	operation, operationIsExpression := chatSelector(node, "operation", slackV1DefaultOperation[resource])
	if resourceIsExpression || operationIsExpression {
		return node, slackV1Refusal + "it picks its resource or operation with an expression, which the import cannot translate to the native node's names: " +
			"set them, or recreate the node as a version 2 node" + chatOpsRefusalTail
	}
	keys, known := slackV1Parameters[resource][operation]
	if !known {
		return node, fmt.Sprintf(slackV1Refusal+"it runs %s: %s, which KilasFlow's Slack node does not: %s", resource, operation, slackRuns) + chatOpsRefusalTail
	}
	allowed := map[string]bool{"resource": true, "operation": true, "authentication": true}
	for _, key := range keys {
		allowed[key] = true
	}
	unknown := make([]string, 0)
	for _, key := range sortedKeys(source) {
		if !allowed[key] && !slackV1Unset(source[key]) {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		return node, slackV1Refusal + "it sets " + strings.Join(unknown, ", ") + ", which KilasFlow's Slack node has no equivalent for" + chatOpsRefusalTail
	}
	if slackV1Set(source["as_user"]) {
		return node, slackV1Refusal + "it posts as the signed-in user (as_user), which KilasFlow's Slack node does not: it posts as the app" + chatOpsRefusalTail
	}

	parameters := map[string]any{"resource": resource, "operation": operation}
	if authentication, present := source["authentication"]; present {
		parameters["authentication"] = authentication
	}
	copyKeys := func(keys ...string) {
		for _, key := range keys {
			if value, present := source[key]; present {
				parameters[key] = value
			}
		}
	}
	switch operation {
	case "post":
		parameters["select"] = "channel"
		parameters["channelId"] = slackV1Locator(source["channel"], true)
		copyKeys("text")
		if refusal := slackV1Content(source, parameters); refusal != "" {
			return node, refusal
		}
		options, refusal := slackV1Options(source["otherOptions"])
		if refusal != "" {
			return node, refusal
		}
		if len(options) > 0 {
			parameters["otherOptions"] = options
		}
	case "update":
		parameters["channelId"] = slackV1Locator(source["channelId"], true)
		parameters["messageType"] = "text"
		copyKeys("ts", "text")
		fields, _ := source["updateFields"].(map[string]any)
		kept := make(map[string]any, len(fields))
		for _, key := range sortedKeys(fields) {
			switch {
			case key == "as_user":
				if slackV1Set(fields[key]) {
					return node, slackV1Refusal + "it updates the message as the signed-in user (as_user), which KilasFlow's Slack node does not: it acts as the app" + chatOpsRefusalTail
				}
			case slackUpdateFields[key]:
				kept[key] = fields[key]
			case !slackV1Unset(fields[key]):
				return node, slackV1Refusal + "it sets the update field " + key + ", which KilasFlow's Slack node does not implement" + chatOpsRefusalTail
			}
		}
		if len(kept) > 0 {
			parameters["updateFields"] = kept
		}
	case "history", "replies":
		parameters["channelId"] = slackV1Locator(source["channelId"], true)
		copyKeys("ts", "returnAll", "limit", "filters")
	case "info", "getPresence":
		parameters["user"] = slackV1Locator(source["user"], false)
	}
	translated := node
	translated.Parameters = parameters
	return translated, ""
}

// slackV1Content sets the message type from version 1's attachments and
// blocks. Version 1 read JSON text when jsonParameters was on and its
// builders when it was off, and ignored the other pair.
func slackV1Content(source, parameters map[string]any) string {
	parameters["messageType"] = "text"
	if jsonParameters, _ := source["jsonParameters"].(bool); jsonParameters {
		blocks, attachments := slackV1Set(source["blocksJson"]), slackV1Set(source["attachmentsJson"])
		switch {
		case blocks && attachments:
			return slackV1Refusal + "it sends blocks and attachments together, and KilasFlow's Slack node sends one or the other: " +
				"move the attachments into blocks, or the blocks into attachments" + chatOpsRefusalTail
		case blocks:
			parameters["messageType"] = "block"
			parameters["blocksUi"] = source["blocksJson"]
		case attachments:
			parameters["messageType"] = "attachment"
			parameters["attachments"] = source["attachmentsJson"]
		}
		return ""
	}
	if slackV1Set(source["blocksUi"]) {
		return slackV1Refusal + "it builds its blocks with version 1's block builder, which KilasFlow's Slack node does not read: " +
			"paste the blocks as Block Kit JSON" + chatOpsRefusalTail
	}
	if slackV1Set(source["attachments"]) {
		parameters["messageType"] = "attachment"
		parameters["attachments"] = source["attachments"]
	}
	return ""
}

// slackV1Options rewrites version 1's other options onto version 2's.
func slackV1Options(raw any) (map[string]any, string) {
	source, _ := raw.(map[string]any)
	options := make(map[string]any)
	for _, key := range sortedKeys(source) {
		value := source[key]
		switch key {
		case "mrkdwn", "link_names", "unfurl_links", "unfurl_media":
			options[key] = value
		case "thread_ts", "reply_broadcast", "icon_emoji", "icon_url":
			// Below: each pair is one version 2 option.
		case "username":
			if slackV1Set(value) {
				options["sendAsUser"] = value
			}
		case "as_user":
			if slackV1Set(value) {
				return nil, slackV1Refusal + "it posts as the signed-in user (as_user), which KilasFlow's Slack node does not: it posts as the app" + chatOpsRefusalTail
			}
		case "parse":
			if text, _ := value.(string); strings.TrimSpace(text) != "" && text != "none" {
				return nil, slackV1Refusal + fmt.Sprintf("it sets parse to %q, which KilasFlow's Slack node does not send with a new message", text) + chatOpsRefusalTail
			}
		default:
			if !slackV1Unset(value) {
				return nil, slackV1Refusal + "it sets the option " + key + ", which KilasFlow's Slack node does not implement" + chatOpsRefusalTail
			}
		}
	}
	if slackV1Set(source["thread_ts"]) {
		reply := map[string]any{"thread_ts": source["thread_ts"]}
		if slackV1Set(source["reply_broadcast"]) {
			reply["reply_broadcast"] = source["reply_broadcast"]
		}
		options["thread_ts"] = map[string]any{"replyValues": reply}
	}
	emoji, link := slackV1Set(source["icon_emoji"]), slackV1Set(source["icon_url"])
	if emoji || link {
		photo := map[string]any{"profilePhotoType": "image"}
		if emoji {
			photo["profilePhotoType"] = "emoji"
			photo["icon_emoji"] = source["icon_emoji"]
		}
		if link {
			photo["icon_url"] = source["icon_url"]
		}
		options["botProfile"] = map[string]any{"imageValues": photo}
	}
	return options, ""
}

// slackV1Locator wraps version 1's plain channel or user text in version 2's
// locator. The value is sent to Slack as it was; the mode only says what it
// looks like, so the editor shows it under the right heading.
func slackV1Locator(raw any, channel bool) any {
	text, ok := raw.(string)
	if !ok {
		return raw
	}
	mode := "id"
	if channel && !strings.HasPrefix(text, "=") && !slackConversationID.MatchString(strings.TrimSpace(text)) {
		mode = "name"
	}
	return map[string]any{"__rl": true, "mode": mode, "value": text}
}

// slackV1Unset is true for a value that sets nothing: absent, empty, false,
// or a collection of such values.
func slackV1Unset(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(typed) == ""
	case bool:
		return !typed
	case []any:
		for _, entry := range typed {
			if !slackV1Unset(entry) {
				return false
			}
		}
		return true
	case map[string]any:
		for _, entry := range typed {
			if !slackV1Unset(entry) {
				return false
			}
		}
		return true
	}
	return false
}

func slackV1Set(value any) bool { return !slackV1Unset(value) }

// slackTriggerOptions are the trigger options the native trigger applies.
var slackTriggerOptions = map[string]bool{"userIds": true, "ownEvents": true}

func slackTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	issues := make([]Unsupported, 0)
	if download, _ := node.Parameters["downloadFiles"].(bool); download {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "downloadFiles",
			Reason: "this server's Slack Trigger does not download the files an event names; the event still carries their IDs and links",
		})
	}
	delete(parameters, "downloadFiles")
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		kept := map[string]any{}
		for _, key := range sortedKeys(options) {
			if slackTriggerOptions[key] {
				kept[key] = options[key]
				continue
			}
			if ignorableMarkdownOption(options[key]) {
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options." + key,
				Reason: fmt.Sprintf("the n8n Slack Trigger option %q has no equivalent in this server's Slack Trigger and was not carried", key),
			})
		}
		parameters["options"] = kept
	}
	return parameters, issues
}

// --- Discord -------------------------------------------------------------------

// discordOptions are the message options the native node sends, and wait, which
// asks a webhook for the message it posted: the node always does.
var discordOptions = map[string]bool{
	"tts": true, "flags": true, "message_reference": true, "username": true, "avatar_url": true, "wait": true,
}

func refuseUnsupportedDiscord(node Node) string {
	const runs = "it sends a message as a bot or through a webhook"
	if node.TypeVersion > 0 && node.TypeVersion < 2 {
		return "this Discord node is version 1, which keeps its webhook URL in the workflow itself; KilasFlow's Discord node reads it from a credential, so recreate the node as version 2 with a Discord Webhook credential" + chatOpsRefusalTail
	}
	authentication, authenticationIsExpression := chatSelector(node, "authentication", "botToken")
	if authenticationIsExpression {
		return ""
	}
	switch authentication {
	case "webhook":
		// A webhook connection has the one operation, whatever the bot's
		// picker was left on. A send and wait is the exception: run as a send
		// it would fail for want of a text, or send one left over in the node
		// and go on without the answer.
		if operation, _ := chatSelector(node, "operation", ""); operation == "sendAndWait" {
			return "this Discord node sends a message and waits for the answer to it, which KilasFlow's Discord node does not: " + runs + chatOpsRefusalTail
		}
	case "botToken":
		resource, resourceIsExpression := chatSelector(node, "resource", "channel")
		operation, operationIsExpression := chatSelector(node, "operation", map[string]string{"message": "send"}[resource])
		if resourceIsExpression || operationIsExpression {
			return ""
		}
		if resource != "message" || operation != "send" {
			return fmt.Sprintf("this Discord node runs %s: %s, which KilasFlow's Discord node does not: %s", resource, defaultString(operation, "its default operation"), runs) + chatOpsRefusalTail
		}
	default:
		return fmt.Sprintf("this Discord node connects with %s, and KilasFlow's Discord node connects with a bot token or a webhook", authentication) + chatOpsRefusalTail
	}
	if files, _ := node.Parameters["files"].(map[string]any); len(files) > 0 {
		if rows, _ := files["values"].([]any); len(rows) > 0 {
			return "this Discord node attaches files, which KilasFlow's Discord node does not send" + chatOpsRefusalTail
		}
	}
	if unknown := unknownKeys(node.Parameters["options"], discordOptions); len(unknown) > 0 {
		return "this Discord node sets the option " + strings.Join(unknown, ", ") + ", which KilasFlow's Discord node does not implement" + chatOpsRefusalTail
	}
	return ""
}

func discordToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	// n8n's defaults, written down. A webhook connection's operation is the
	// webhook send whatever the bot-side pickers were left on.
	if _, present := parameters["authentication"]; !present {
		parameters["authentication"] = "botToken"
	}
	if parameters["authentication"] == "webhook" {
		parameters["operation"] = "sendLegacy"
		delete(parameters, "resource")
	} else if _, present := parameters["operation"]; !present {
		parameters["operation"] = "send"
	}
	delete(parameters, "files")
	if options, _ := parameters["options"].(map[string]any); options["wait"] != nil {
		options = maps.Clone(options)
		delete(options, "wait")
		parameters["options"] = options
	}
	return parameters, nil
}

func discordToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, lossy := packToN8N(node)
	rowsToN8N(parameters, node.Parameters, map[string]string{"embeds": "values"})
	embeds, _ := parameters["embeds"].(map[string]any)
	rows, _ := embeds["values"].([]any)
	for index, row := range rows {
		rows[index] = discordRowToN8N(row)
	}
	return parameters, lossy
}

// discordRowToN8N writes an embed kept as Discord documents it as n8n's Raw
// JSON row: n8n's own fields hold an author or an image as text only.
func discordRowToN8N(row any) any {
	embed, _ := row.(map[string]any)
	if method, chosen := embed["inputMethod"]; chosen && method != "fields" {
		return row
	}
	written := make(map[string]any, len(embed))
	asWritten := false
	for key, value := range embed {
		switch value.(type) {
		case map[string]any, []any:
			asWritten = true
		}
		if key != "inputMethod" {
			written[key] = value
		}
	}
	if !asWritten {
		return row
	}
	// What this server reads as a row's text is an object in Discord's shape.
	for key, holds := range map[string]string{"author": "name", "image": "url", "thumbnail": "url"} {
		if text, isText := written[key].(string); isText {
			written[key] = map[string]any{holds: text}
		}
	}
	if color, isText := written["color"].(string); isText {
		if number, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(color), "#"), 16, 64); err == nil {
			written["color"] = number
		}
	}
	text, err := json.Marshal(written)
	if err != nil {
		return row
	}
	return map[string]any{"inputMethod": "json", "json": string(text)}
}

// rowsToN8N writes the named collections as n8n reads them, each with its rows
// under the group it is given with. An expression inside a row goes back to
// text with its `=`. A collection or a group kept as its JSON text, from when
// its field was a JSON box, goes back to what it says, and a list on its own
// goes under the group.
func rowsToN8N(parameters, stored map[string]any, groups map[string]string) {
	for key, group := range groups {
		value, present := stored[key]
		if !present {
			continue
		}
		value = parsedJSONText(value)
		if list, bare := value.([]any); bare {
			value = map[string]any{group: list}
		}
		if collection, isObject := value.(map[string]any); isObject {
			if rows, kept := collection[group]; kept {
				collection = maps.Clone(collection)
				collection[group] = parsedJSONText(rows)
				value = collection
			}
		}
		parameters[key] = deepToN8NValue(value)
	}
}

// parsedJSONText is a value kept as the JSON text of an object or a list as
// what it says, and any other value as it is.
func parsedJSONText(value any) any {
	text, isText := value.(string)
	if !isText {
		return value
	}
	var parsed any
	if json.Unmarshal([]byte(text), &parsed) != nil {
		return value
	}
	switch parsed.(type) {
	case map[string]any, []any:
		return parsed
	default:
		return value
	}
}

// --- WhatsApp Business Cloud ---------------------------------------------------

// whatsAppOperations are n8n's resource and operation pairs the native node
// runs. Download Media is this server's own operation and no n8n node names
// it, so it is not here.
var whatsAppOperations = map[string]map[string]bool{
	"message": {"send": true, "sendTemplate": true},
	"media":   {"mediaUpload": true, "mediaUrlGet": true, whatsAppMediaDelete: true},
}

const (
	// n8nWhatsAppMediaDelete is what n8n calls its Delete of media, and
	// whatsAppMediaDelete what the native node does.
	n8nWhatsAppMediaDelete = "mediaDelete"
	whatsAppMediaDelete    = "mediaUrlDelete"
)

// n8n's default operation for each WhatsApp resource.
var whatsAppDefaultOperation = map[string]string{"message": "sendTemplate", "media": "mediaUpload"}

// WhatsAppDefaultOperation is the operation an n8n WhatsApp node of a resource
// runs when it names none. TestChatOpsImportAgreesWithTheNodes holds it to
// the node's own.
func WhatsAppDefaultOperation(resource string) string {
	return whatsAppDefaultOperation[resource]
}

var (
	whatsAppMessageTypes = map[string]bool{
		"text": true, "image": true, "video": true, "audio": true, "document": true, "location": true,
	}
	whatsAppMediaSources = map[string]bool{"useMediaLink": true, "useMediaId": true, "useMedian8n": true}
	// The Additional Fields the node reads: Send's, and Upload's file name,
	// which n8n spells mediaFileName where Send's is mediaFilename.
	whatsAppAdditionalFields = map[string]bool{
		"previewUrl": true, "mediaCaption": true, "mediaFilename": true, "nameAndAddress": true, "mediaFileName": true,
	}
)

func refuseUnsupportedWhatsApp(node Node) string {
	const runs = "it sends text, media by link, media ID or from binary data, a location, and templates with text variables, and uploads, gets the URL of and deletes media"
	resource, resourceIsExpression := chatSelector(node, "resource", "message")
	if resourceIsExpression {
		return ""
	}
	operation, operationIsExpression := chatSelector(node, "operation", whatsAppDefaultOperation[resource])
	if operationIsExpression {
		return ""
	}
	if resource == "media" && operation == n8nWhatsAppMediaDelete {
		operation = whatsAppMediaDelete
	}
	if !whatsAppOperations[resource][operation] {
		return fmt.Sprintf("this WhatsApp node runs %s: %s, which KilasFlow's WhatsApp node does not: %s", resource, operation, runs) + chatOpsRefusalTail
	}
	if operation == "sendTemplate" {
		components, _ := node.Parameters["components"].(map[string]any)
		rows, _ := components["component"].([]any)
		for _, row := range rows {
			component, _ := row.(map[string]any)
			if refusal := whatsAppComponentRefusal(component); refusal != "" {
				return "this WhatsApp node's template has " + refusal + ", which KilasFlow's WhatsApp node does not send: " + runs + chatOpsRefusalTail
			}
		}
		return ""
	}
	if operation == "send" {
		messageType, typeIsExpression := chatSelector(node, "messageType", "text")
		if !typeIsExpression && !whatsAppMessageTypes[messageType] {
			return fmt.Sprintf("this WhatsApp node sends a %s message, which KilasFlow's WhatsApp node does not: %s", messageType, runs) + chatOpsRefusalTail
		}
		if !typeIsExpression && messageType != "text" && messageType != "location" {
			if source, sourceIsExpression := chatSelector(node, "mediaPath", "useMediaLink"); !sourceIsExpression && !whatsAppMediaSources[source] {
				return "this WhatsApp node takes its media from " + source + ", which KilasFlow's WhatsApp node does not: " + runs + chatOpsRefusalTail
			}
		}
	}
	if unknown := unknownKeys(node.Parameters["additionalFields"], whatsAppAdditionalFields); len(unknown) > 0 {
		return "this WhatsApp node sets the field " + strings.Join(unknown, ", ") + ", which KilasFlow's WhatsApp node does not implement" + chatOpsRefusalTail
	}
	return ""
}

// whatsAppComponentRefusal names a template component the native node does
// not build, or is empty. It asks what nodes.WhatsAppComponentRefusal asks,
// of the source node's own shape.
func whatsAppComponentRefusal(component map[string]any) string {
	kind := defaultString(stringParameter(component, "type"), "body")
	if kind != "body" && kind != "header" {
		return "a " + kind + " component"
	}
	wrapper, _ := component[kind+"Parameters"].(map[string]any)
	rows, _ := wrapper["parameter"].([]any)
	for _, row := range rows {
		parameter, _ := row.(map[string]any)
		parameterType := defaultString(stringParameter(parameter, "type"), "text")
		if parameterType == "text" || (parameterType == "image" && kind == "header") {
			continue
		}
		return "a " + parameterType + " parameter in a " + kind + " component"
	}
	return ""
}

// whatsAppRequestOptions says what each of n8n's Request Options becomes. n8n
// adds the collection to every node it routes declaratively, the WhatsApp
// node among them; the native node has none of it.
var whatsAppRequestOptions = map[string]string{
	"batching":               "the node sends one request per item, one after another",
	"timeout":                "the instance's outbound timeout applies",
	"proxy":                  "requests leave through the instance's own egress",
	"allowUnauthorizedCerts": "Meta's certificates are always verified",
}

func whatsAppToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	resource, _ := parameters["resource"].(string)
	if _, present := parameters["resource"]; !present {
		resource = "message"
		parameters["resource"] = resource
	}
	if _, present := parameters["operation"]; !present {
		parameters["operation"] = defaultString(whatsAppDefaultOperation[resource], "sendTemplate")
	}
	if parameters["operation"] == n8nWhatsAppMediaDelete {
		parameters["operation"] = whatsAppMediaDelete
	}
	var issues []Unsupported
	if options, isObject := node.Parameters["requestOptions"].(map[string]any); isObject {
		for _, key := range sortedKeys(options) {
			if ignorableRequestOption(options[key]) {
				continue
			}
			reason, known := whatsAppRequestOptions[key]
			if !known {
				reason = "the node has no such setting"
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "requestOptions." + key,
				Reason: fmt.Sprintf("n8n's request option %q is not carried: %s", key, reason),
			})
		}
	}
	delete(parameters, "requestOptions")
	return parameters, issues
}

// ignorableRequestOption is a Request Options member left at nothing: false,
// empty, or an empty object, which is how n8n writes the collection when
// nobody opened it.
func ignorableRequestOption(value any) bool {
	if object, isObject := value.(map[string]any); isObject {
		for _, member := range object {
			if !ignorableRequestOption(member) {
				return false
			}
		}
		return true
	}
	return ignorableMarkdownOption(value)
}

// whatsAppToN8N writes the node back in n8n's shape. Download Media has no
// n8n counterpart: it goes out as n8n's Download, which returns the media
// URL and not the file, and the export says so.
func whatsAppToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, _ := packToN8N(node)
	if parameters == nil {
		return nil, nil
	}
	switch operation, _ := parameters["operation"].(string); operation {
	case whatsAppMediaDelete:
		parameters["operation"] = n8nWhatsAppMediaDelete
		return parameters, nil
	case whatsAppMediaDownload:
	default:
		return parameters, nil
	}
	parameters["operation"] = "mediaUrlGet"
	delete(parameters, "mediaPropertyName")
	return parameters, []Lossy{{
		Severity: SeverityLossy, Field: "operation",
		Reason: "n8n's WhatsApp node has no Download media: it was exported as Download, which returns the media URL; " +
			"add an HTTP Request node that fetches that URL with the WhatsApp credential to get the file",
	}}
}

// whatsAppMediaDownload is the native node's own Download Media operation.
const whatsAppMediaDownload = "mediaDownload"

func whatsAppTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	issues := []Unsupported{{
		// n8n subscribes the Meta app to the callback itself when the
		// workflow is activated. This server does not, and a trigger that
		// looks ready and receives nothing is the failure to name up front.
		Severity: SeverityLossy, Field: "webhook",
		Reason: "n8n registers this trigger's callback with Meta on activation; here you enter the workflow's webhook URL and the credential's verify token in the Meta app's WhatsApp configuration yourself",
	}}
	if options, _ := node.Parameters["options"].(map[string]any); options["messageStatusUpdates"] == nil {
		issues[0].Reason += "; and what became of a message you sent (sent, delivered, read) starts it only when Message status updates names that status, where n8n starts on every one"
	}
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		kept := map[string]any{}
		for _, key := range sortedKeys(options) {
			if key == "messageStatusUpdates" {
				kept[key] = options[key]
				continue
			}
			if ignorableMarkdownOption(options[key]) {
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options." + key,
				Reason: fmt.Sprintf("the n8n WhatsApp Trigger option %q is not applied by this server's WhatsApp Trigger, which emits every change of the selected fields; filter them with an If node", key),
			})
		}
		parameters["options"] = kept
	}
	return parameters, issues
}
