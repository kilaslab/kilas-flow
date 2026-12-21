package n8n

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n's Chat Trigger and this server's are the same node under two names: the
// parameters are n8n's keys and values, so the import is mostly a copy. What
// this file adds is everything a copy gets wrong.
//
//   - n8n omits a parameter that holds its default, and some defaults depend
//     on the version: a chat offered in n8n's Chat Hub streams from 1.2 when
//     no response mode was chosen. The import writes the setting the chat ran
//     with, so the imported chat answers the way the n8n one did.
//   - n8nUserAuth is kilasflowUserAuth here, and admits a different set of
//     people, which the import report says.
//   - n8n's Chat Hub, its trusted identity sources and its execute-permission
//     check have no counterpart, and each is named in the report rather than
//     dropped quietly.
//
// The settings are read before any run exists, so the chat refuses an
// expression in any of them at activation. An imported expression is carried
// as written, like every other trigger's, and reported as blocking, so the
// report and the activation check say the same thing.

const (
	n8nChatTriggerType = "@n8n/n8n-nodes-langchain.chatTrigger"
	// n8nRespondToChatType is n8n's Respond to Chat node ("Chat"), which a
	// chat set to responseNodes answers through.
	n8nRespondToChatType = "@n8n/n8n-nodes-langchain.chat"

	n8nChatUserAuth       = "n8nUserAuth"
	kilasflowChatUserAuth = "kilasflowUserAuth"

	chatResponseLastNode  = "lastNode"
	chatResponseStreaming = "streaming"
	chatResponseNodes     = "responseNodes"
	chatModeHosted        = "hostedChat"
	chatLoadMemory        = "memory"
)

// respondToChatImports says whether the mapping table carries n8n's Respond to
// Chat node. It is the one switch to flip when that node arrives: a chat set
// to responseNodes then imports without the blocking note below, and the
// replacements entry for the node goes with it.
const respondToChatImports = false

// chatTriggerTopKeys are the top-level settings carried as they are.
var chatTriggerTopKeys = []string{"public", "mode", "authentication", "initialMessages"}

// chatTriggerOptionKeys are the options carried as they are, key for key.
var chatTriggerOptionKeys = map[string]bool{
	"allowFileUploads": true, "allowedFilesMimeTypes": true, "allowedOrigins": true,
	"inputPlaceholder": true, "loadPreviousSession": true, "responseMode": true,
	"showWelcomeScreen": true, "getStarted": true, "subtitle": true, "title": true, "customCss": true,
}

// chatHubKeys are n8n Chat Hub's settings: they list the workflow as an agent
// in n8n's own chat product, which this server does not have.
var chatHubKeys = map[string]bool{
	"availableInChat": true, "agentName": true, "agentDescription": true, "agentIcon": true, "suggestedPrompts": true,
}

// chatHostedWording are the hosted page's texts, in the order the report
// lists them: an n8n chat that left one at its default showed n8n's wording,
// which is n8n's own text and not this server's to copy.
var chatHostedWording = []string{"initialMessages", "options.title", "options.subtitle", "options.inputPlaceholder", "options.getStarted"}

// chatTriggerToKilas carries n8n's Chat Trigger, every published version,
// onto this server's.
func chatTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}
	version := node.TypeVersion
	if version == 0 {
		version = 1
	}

	carry := func(target map[string]any, field string, value any) {
		if text, isText := value.(string); isText && strings.HasPrefix(text, "=") {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: field,
				Reason: fmt.Sprintf("%s is an expression. The chat reads this setting before any run exists to evaluate one, "+
					"so the expression was carried as written and the chat cannot be activated until it is replaced with a fixed value", field),
			})
		}
		target[field[strings.LastIndex(field, ".")+1:]] = fromN8NValue(value)
	}

	for _, key := range chatTriggerTopKeys {
		if value, present := node.Parameters[key]; present && value != nil {
			carry(parameters, key, value)
		}
	}
	public, _ := parameters["public"].(bool)
	if _, present := parameters["public"]; !present {
		parameters["public"] = false
	}
	if public {
		// n8n's defaults for a public chat, which its export leaves out.
		if _, present := parameters["mode"]; !present {
			parameters["mode"] = chatModeHosted
		}
		if _, present := parameters["authentication"]; !present {
			parameters["authentication"] = "none"
		}
	}
	if public && parameters["authentication"] == "basicAuth" {
		if _, named := node.Credentials["httpBasicAuth"]; !named {
			// With a credential named, the importer's credential issue says
			// what to attach; without one, nothing else would.
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "credentials",
				Reason: "this chat uses basic auth but names no httpBasicAuth credential. Attach one before activating, " +
					"or the chat is refused at activation",
			})
		}
	}
	if parameters["authentication"] == n8nChatUserAuth {
		parameters["authentication"] = kilasflowChatUserAuth
		if public {
			issues = append(issues, chatUserAuthIssues(node, version)...)
		}
	}

	options := map[string]any{}
	source, isCollection := node.Parameters["options"].(map[string]any)
	if raw, present := node.Parameters["options"]; present && raw != nil && !isCollection {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "options",
			Reason: "the chat's options were not a collection of settings, so none of them could be read or carried; " +
				"the chat uses its defaults",
		})
	}
	for _, key := range sortedKeys(source) {
		value := source[key]
		field := "options." + key
		switch {
		case chatTriggerOptionKeys[key]:
			if value == nil {
				continue
			}
			if key == "loadPreviousSession" && value == chatLoadMemory && !public {
				// n8n gives a private chat no Memory input, so the setting
				// did nothing there. Carried, it would give this chat a
				// required input n8n's never had.
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: field,
					Reason: "this chat is not public, and n8n reads earlier messages from memory only for a public chat, " +
						"so the setting had no effect there and was not carried. Set it again after making the chat public",
				})
				continue
			}
			carry(options, field, value)
		case key == "autoSaveHighlightedData":
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: field,
				Reason: "n8n's choice of whether to save each chat message as highlighted execution data has no counterpart: " +
					"KilasFlow keeps the message as the execution's trigger item and has no separate highlighted data, " +
					"so the setting was not carried",
			})
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: field,
				Reason: fmt.Sprintf("n8n's chat trigger option %q has no counterpart here and was not carried", key),
			})
		}
	}
	if _, chosen := options["responseMode"]; !chosen {
		options["responseMode"] = chatDefaultResponseMode(node, version)
	}
	if options["responseMode"] == chatResponseNodes && !respondToChatImports {
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "options.responseMode",
			Reason: "this chat answers through Respond to Chat nodes (responseNodes), which KilasFlow does not support yet. " +
				"The value was kept so the chat reads as it did in n8n, and the chat cannot be activated until its " +
				"response mode is changed to lastNode, streaming or responseNode",
		})
	}
	parameters["options"] = options

	issues = append(issues, chatDroppedTopLevel(node)...)
	if public && parameters["mode"] == chatModeHosted {
		if issue, defaulted := chatDefaultWordingIssue(parameters, options); defaulted {
			issues = append(issues, issue)
		}
	}
	return parameters, issues
}

// chatDefaultResponseMode is the response mode an n8n chat that chose none
// ran with: streaming for a chat offered in n8n's Chat Hub from 1.2, the
// first version that streams, and the last node's answer otherwise.
func chatDefaultResponseMode(node Node, version float64) string {
	if hub, _ := node.Parameters["availableInChat"].(bool); hub && version >= 1.2 {
		return chatResponseStreaming
	}
	return chatResponseLastNode
}

// chatUserAuthIssues says how n8n User Auth changed on the way in: who it
// admits, the execute-permission check, the identity source, and whether the
// signed-in user appears on the trigger item.
func chatUserAuthIssues(node Node, version float64) []Unsupported {
	issues := []Unsupported{{
		Severity: SeverityLossy, Field: "authentication",
		Reason: "n8n User Auth admits people signed in to the n8n instance. It was imported as KilasFlow user auth " +
			"(kilasflowUserAuth), which admits people signed in to this workflow's workspace and embed sessions " +
			"allowed to run this workflow",
	}}
	if required, _ := node.Parameters["requireExecuteAccess"].(bool); required {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "requireExecuteAccess",
			Reason: "n8n also required the visitor to have permission to execute this workflow. KilasFlow user auth " +
				"admits every signed-in member of the workspace, so that check was not carried: anyone in the " +
				"workspace can chat",
		})
	}
	if source, present := node.Parameters["trustedSource"]; present && source != nil && source != "" {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "trustedSource",
			Reason: "n8n let visitors sign in through a chosen identity source. KilasFlow user auth uses this " +
				"instance's own sign-in, so the source was not carried",
		})
	}
	// KilasFlow always puts the signed-in person on the item. n8n did so
	// by default from 1.5, and only when asked before it.
	included := version >= 1.5
	if value, present := node.Parameters["includeUserInOutput"].(bool); present {
		included = value
	}
	if !included {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "includeUserInOutput",
			Reason: "n8n left the signed-in user out of the trigger item. KilasFlow always includes it as user {id, email}, " +
				"so the item gains that field",
		})
	}
	return issues
}

// chatDroppedTopLevel reports the top-level settings that have no
// counterpart, in key order.
func chatDroppedTopLevel(node Node) []Unsupported {
	issues := make([]Unsupported, 0)
	for _, key := range sortedKeys(node.Parameters) {
		value := node.Parameters[key]
		switch {
		case key == "options", slices.Contains(chatTriggerTopKeys, key),
			key == "requireExecuteAccess", key == "trustedSource", key == "includeUserInOutput",
			strings.HasSuffix(key, "Notice"):
			// Carried; or n8n's user-auth extras, reported beside the auth
			// mode while it is in force and ignored by n8n otherwise; or
			// n8n's notices, which hold nothing.
		case chatHubKeys[key]:
			if key == "availableInChat" && value != true {
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: "this setting lists the workflow as an agent in n8n's Chat Hub, n8n's own chat product, " +
					"which KilasFlow does not have, so it was not carried",
			})
		case key == "binaryPropertyName":
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: "KilasFlow names a message's files data0, data1, … in the order sent, so the binary property name was not carried",
			})
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("n8n's chat trigger parameter %q has no counterpart here and was not carried", key),
			})
		}
	}
	return issues
}

// chatDefaultWordingIssue names the hosted page's texts the n8n chat left at
// n8n's defaults. The page shows this server's own default wording for them.
func chatDefaultWordingIssue(parameters, options map[string]any) (Unsupported, bool) {
	defaulted := make([]string, 0, len(chatHostedWording))
	welcome, _ := options["showWelcomeScreen"].(bool)
	for _, field := range chatHostedWording {
		key, inOptions := strings.CutPrefix(field, "options.")
		set := parameters
		if inOptions {
			set = options
		}
		if key == "getStarted" && !welcome {
			continue
		}
		if _, present := set[key]; !present {
			defaulted = append(defaulted, field)
		}
	}
	if len(defaulted) == 0 {
		return Unsupported{}, false
	}
	return Unsupported{
		Severity: SeverityLossy, Field: defaulted[0],
		Reason: fmt.Sprintf("the n8n chat showed n8n's default wording for %s. The hosted page shows KilasFlow's own "+
			"default wording instead; set them on the trigger to choose the words", strings.Join(defaulted, ", ")),
	}, true
}

// chatTriggerMinimumVersion is the oldest n8n Chat Trigger version whose
// options offer this chat's response mode: streaming arrived at 1.2 for a
// public chat and at 1.3 for a private one, and responseNodes at 1.3.
func chatTriggerMinimumVersion(node workflow.Node) float64 {
	options, _ := node.Parameters["options"].(map[string]any)
	public, _ := node.Parameters["public"].(bool)
	switch options["responseMode"] {
	case chatResponseNodes:
		return 1.3
	case chatResponseStreaming:
		if public {
			return 1.2
		}
		return 1.3
	}
	return 0
}

// chatTriggerToN8N writes the chat's settings back under n8n's keys. The only
// renamed value is the user-auth mode; the item n8n's user auth produces then
// includes the signed-in user, which is what this server's always does.
func chatTriggerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	issues := make([]Lossy, 0)
	parameters := map[string]any{"public": false}
	for _, key := range chatTriggerTopKeys {
		if value, present := node.Parameters[key]; present && value != nil {
			parameters[key] = toN8NValue(value)
		}
	}
	if parameters["authentication"] == kilasflowChatUserAuth {
		parameters["authentication"] = n8nChatUserAuth
		parameters["includeUserInOutput"] = true
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "authentication",
			Reason: "KilasFlow user auth was written as n8n User Auth, which admits people signed in to the n8n " +
				"instance; embed sessions that could chat here have no counterpart there",
		})
	}
	if options, ok := node.Parameters["options"].(map[string]any); ok {
		written := map[string]any{}
		for _, key := range sortedKeys(options) {
			if options[key] != nil {
				written[key] = toN8NValue(options[key])
			}
		}
		parameters["options"] = written
	}
	return parameters, issues
}
