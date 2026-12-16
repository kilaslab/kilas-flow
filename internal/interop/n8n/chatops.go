package n8n

import (
	"fmt"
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

// --- Slack ---------------------------------------------------------------------

// slackOperations are the resource and operation pairs the native node runs.
var slackOperations = map[string]map[string]bool{
	"message": {"post": true, "update": true},
	"channel": {"history": true},
}

// n8n's default operation for each Slack resource this file reads.
var slackDefaultOperation = map[string]string{"message": "post", "channel": "create"}

// The options the native node sends. includeLinkToWorkflow is n8n's own
// attribution line and is handled apart, in slackToKilas.
var (
	slackPostOptions = map[string]bool{
		"includeLinkToWorkflow": true, "thread_ts": true, "mrkdwn": true, "link_names": true,
		"unfurl_links": true, "unfurl_media": true, "sendAsUser": true, "botProfile": true,
	}
	slackUpdateFields   = map[string]bool{"link_names": true, "parse": true}
	slackHistoryFilters = map[string]bool{"inclusive": true, "latest": true, "oldest": true}
)

func refuseUnsupportedSlack(node Node) string {
	const runs = "it sends and updates messages and reads a channel's history"
	if node.TypeVersion > 0 && node.TypeVersion < 2 {
		return "this Slack node is version 1, whose parameters KilasFlow's Slack node does not read: recreate it as a version 2 node" + chatOpsRefusalTail
	}
	if authentication, _ := chatSelector(node, "authentication", "accessToken"); authentication == "oAuth2" {
		return "this Slack node signs in with OAuth2, and KilasFlow's Slack node uses a bot token credential (slackApi)" + chatOpsRefusalTail
	}
	resource, resourceIsExpression := chatSelector(node, "resource", "message")
	if resourceIsExpression {
		return ""
	}
	operation, operationIsExpression := chatSelector(node, "operation", slackDefaultOperation[resource])
	if _, known := slackOperations[resource]; !known {
		return fmt.Sprintf("this Slack node works on the %s resource, which KilasFlow's Slack node does not: %s", resource, runs) + chatOpsRefusalTail
	}
	if operationIsExpression {
		return ""
	}
	if !slackOperations[resource][operation] {
		return fmt.Sprintf("this Slack node runs %s: %s, which KilasFlow's Slack node does not: %s", resource, operation, runs) + chatOpsRefusalTail
	}
	var unknown []string
	switch operation {
	case "post":
		unknown = unknownKeys(node.Parameters["otherOptions"], slackPostOptions)
	case "update":
		unknown = append(unknownKeys(node.Parameters["otherOptions"], slackPostOptions), unknownKeys(node.Parameters["updateFields"], slackUpdateFields)...)
	case "history":
		unknown = unknownKeys(node.Parameters["filters"], slackHistoryFilters)
	}
	if len(unknown) > 0 {
		return "this Slack node sets the option " + strings.Join(unknown, ", ") + ", which KilasFlow's Slack node does not implement" + chatOpsRefusalTail
	}
	return ""
}

func slackToKilas(node Node) (map[string]any, []Unsupported) {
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
		parameters["operation"] = "post"
	}
	// One connection type here, so the selector has nothing to select.
	delete(parameters, "authentication")

	// n8n adds a line crediting the workflow to every message unless the
	// option is switched off, and its default is on. This server never adds
	// one, which is said once rather than left for the first message to show.
	options, _ := node.Parameters["otherOptions"].(map[string]any)
	if operation, _ := parameters["operation"].(string); operation == "post" {
		if include, set := options["includeLinkToWorkflow"].(bool); !set || include {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "otherOptions.includeLinkToWorkflow",
				Reason: "n8n appends a line crediting the workflow to this message; this server's Slack node sends the message as written, without it",
			})
		}
	}
	if options != nil {
		kept := make(map[string]any, len(options))
		for key, value := range options {
			if key != "includeLinkToWorkflow" {
				kept[key] = value
			}
		}
		parameters["otherOptions"] = kept
	}
	return parameters, issues
}

// slackTriggerOptions are the trigger options the native trigger applies.
var slackTriggerOptions = map[string]bool{"userIds": true}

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

// discordOptions are the message options the native node sends.
var discordOptions = map[string]bool{
	"tts": true, "flags": true, "message_reference": true, "username": true, "avatar_url": true,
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
		// A webhook connection has the one operation.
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
	return parameters, nil
}

// --- WhatsApp Business Cloud ---------------------------------------------------

// whatsAppOperations are n8n's resource and operation pairs the native node
// runs. Download Media is this server's own operation and no n8n node names
// it, so it is not here.
var whatsAppOperations = map[string]map[string]bool{
	"message": {"send": true, "sendTemplate": true},
	"media":   {"mediaUpload": true, "mediaUrlGet": true, "mediaUrlDelete": true},
}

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
	if operation, _ := parameters["operation"].(string); operation != whatsAppMediaDownload {
		return parameters, nil
	}
	parameters["operation"] = "mediaUrlGet"
	delete(parameters, "mediaPropertyName")
	return parameters, []Lossy{{
		Severity: SeverityLossy, Field: "operation",
		Reason: "n8n's WhatsApp node has no Download Media: it was exported as Download, which returns the media URL; " +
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
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		for _, key := range sortedKeys(options) {
			if ignorableMarkdownOption(options[key]) {
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options." + key,
				Reason: fmt.Sprintf("the n8n WhatsApp Trigger option %q is not applied by this server's WhatsApp Trigger, which emits every change of the selected fields; filter them with an If node", key),
			})
		}
		delete(parameters, "options")
	}
	return parameters, issues
}
