package n8n

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n's Chat Trigger and this server's are the same node under two names: the
// parameters are n8n's keys and values, so the import is mostly a copy. What
// this file adds is everything a copy gets wrong.
//
//   - n8n omits a parameter that holds its default, and some defaults hang on
//     other settings: a chat offered in n8n's Chat Hub streams when no
//     response mode was chosen, at every version. The import writes the
//     setting the chat ran with, so the imported chat answers the way the n8n
//     one did.
//   - n8nUserAuth is kilasflowUserAuth here, and admits a different set of
//     people, which the import report says. n8n never authenticates a private
//     chat, so a private chat's leftover authentication is not carried.
//   - n8n's Chat Hub, its trusted identity sources and its execute-permission
//     check have no counterpart, and each is named in the report rather than
//     dropped quietly.
//
// The settings are read before any run exists, so the chat refuses an
// expression in any of them at activation. An imported expression is carried
// as written, like every other trigger's, and reported as blocking, so the
// report and the activation check say the same thing. A value the chat does
// not accept, such as a public that is not true or false, is carried and
// reported the same way. The exception is a text n8n marked as an expression
// with no {{ in it, which n8n shows as the text after its `=` and which is
// carried as that text (chatPlainText).

const (
	n8nChatTriggerType = "@n8n/n8n-nodes-langchain.chatTrigger"
	// n8nRespondToChatType is n8n's Respond to Chat node ("Chat"), which a
	// chat set to responseNodes answers through.
	n8nRespondToChatType = "@n8n/n8n-nodes-langchain.chat"
	// n8nRespondToChatToolType is Respond to Chat as an agent's tool.
	n8nRespondToChatToolType = n8nRespondToChatType + "Tool"

	n8nChatUserAuth       = "n8nUserAuth"
	kilasflowChatUserAuth = "kilasflowUserAuth"

	chatResponseLastNode  = "lastNode"
	chatResponseStreaming = "streaming"
	chatResponseNode      = "responseNode"
	chatResponseNodes     = "responseNodes"
	chatModeHosted        = "hostedChat"
	chatLoadMemory        = "memory"
)

// respondToChatImports says whether the mapping table carries n8n's Respond to
// Chat node (see respond_to_chat.go). With it, a chat set to responseNodes
// imports without the blocking note below. The node's tool form still has no
// counterpart, and keeps its replacements entry.
const respondToChatImports = true

// chatTriggerTopKeys are the top-level settings carried as they are.
var chatTriggerTopKeys = []string{"public", "mode", "authentication", "initialMessages"}

// chatTriggerOptionKeys are the options carried as they are, key for key.
var chatTriggerOptionKeys = map[string]bool{
	"allowFileUploads": true, "allowedFilesMimeTypes": true, "allowedOrigins": true,
	"inputPlaceholder": true, "loadPreviousSession": true, "responseMode": true,
	"showWelcomeScreen": true, "getStarted": true, "subtitle": true, "title": true, "customCss": true,
}

// chatAcceptedValues are the values the chat accepts for its settings with a
// fixed set of them, under n8n's spelling where the import renames one, in the
// order the report lists them. A setting not named here, or in chatFlags or
// chatTexts, takes any value.
var chatAcceptedValues = map[string][]string{
	"mode":                        {chatModeHosted, "webhook"},
	"authentication":              {"none", "basicAuth", n8nChatUserAuth},
	"options.responseMode":        {chatResponseLastNode, chatResponseStreaming, chatResponseNode, chatResponseNodes},
	"options.loadPreviousSession": {"notSupported", chatLoadMemory, "manually"},
}

// chatFlags are the settings that are true or false.
var chatFlags = map[string]bool{"public": true, "options.allowFileUploads": true, "options.showWelcomeScreen": true}

// chatTexts are the settings that are text.
var chatTexts = map[string]bool{
	"initialMessages": true, "options.allowedOrigins": true, "options.allowedFilesMimeTypes": true, "options.title": true,
	"options.subtitle": true, "options.inputPlaceholder": true, "options.getStarted": true, "options.customCss": true,
}

// chatHubKeys are n8n Chat Hub's settings, in the order the report lists them:
// they list the workflow as an agent in n8n's own chat product, which this
// server does not have.
var chatHubKeys = []string{"availableInChat", "agentName", "agentDescription", "agentIcon", "suggestedPrompts"}

// chatUserAuthKeys are n8n's user-auth extras, reported beside the auth mode
// while it is in force and ignored by n8n otherwise.
var chatUserAuthKeys = []string{"requireExecuteAccess", "trustedSource", "includeUserInOutput"}

// chatHostedWording are the hosted page's texts, in the order the report
// lists them: an n8n chat that left one at its default showed n8n's wording,
// which is n8n's own text and not this server's to copy.
var chatHostedWording = []string{"initialMessages", "options.title", "options.subtitle", "options.inputPlaceholder", "options.getStarted"}

// chatPublicity reads n8n's public setting: whether the chat is public, and
// whether that is known. An expression, or a value that is not true or false,
// leaves it unknown, and the chat is refused at activation until it is set.
func chatPublicity(parameters map[string]any) (public, known bool) {
	switch value := parameters["public"].(type) {
	case nil:
		return false, true
	case bool:
		return value, true
	}
	return false, false
}

// chatFlagsRead has a flag that was written as the text "true" or "false" say so.
func chatFlagsRead(parameters map[string]any) map[string]any {
	read := maps.Clone(parameters)
	flag := func(in map[string]any, prefix string) {
		for key, value := range in {
			if text, isText := value.(string); isText && chatFlags[prefix+key] {
				if on, ok := property.ReadText(property.KindBoolean, text); ok {
					in[key] = on
				}
			}
		}
	}
	flag(read, "")
	if options, isObject := read["options"].(map[string]any); isObject {
		options = maps.Clone(options)
		flag(options, "options.")
		read["options"] = options
	}
	return read
}

// chatTriggerToKilas carries n8n's Chat Trigger, every published version,
// onto this server's.
func chatTriggerToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	parameters := map[string]any{}
	node.Parameters = chatFlagsRead(node.Parameters)
	version := node.TypeVersion
	if version == 0 {
		version = 1
	}
	// public is the chat known to be public; mayBePublic is one that is or
	// could be, once an unreadable public is set. What n8n reads only for a
	// public chat is kept for the second, so setting public loses nothing.
	public, known := chatPublicity(node.Parameters)
	mayBePublic := public || !known

	carry := func(target map[string]any, field string, value any) {
		key := field[strings.LastIndex(field, ".")+1:]
		if plain, isPlain := chatPlainText(field, value); isPlain {
			target[key] = plain
			return
		}
		if text, isText := value.(string); isText && strings.HasPrefix(text, "=") {
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: field,
				Reason: fmt.Sprintf("%s is an expression. The chat reads this setting before any run exists to evaluate one, "+
					"so the expression was carried as written and the chat cannot be activated until it is replaced with a fixed value", field),
			})
		} else if issue, refused := chatValueIssue(field, value); refused {
			issues = append(issues, issue)
		}
		target[key] = fromN8NValue(value)
	}

	for _, key := range chatTriggerTopKeys {
		value, present := node.Parameters[key]
		if !present || value == nil {
			continue
		}
		if key == "authentication" && !mayBePublic {
			// n8n serves a private chat only to the editor's canvas chat,
			// which it never asks to sign in. Carried, a leftover basicAuth
			// would refuse this chat for want of a credential it never used.
			if value != "none" && value != "" {
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: key,
					Reason: fmt.Sprintf("this chat is not public, and n8n never asked a private chat's visitors to sign in, "+
						"so its authentication (%v) had no effect there and was not carried. Choose one again after making the chat public", value),
				})
			}
			continue
		}
		carry(parameters, key, value)
	}
	if _, present := parameters["public"]; !present {
		// An unreadable public was carried and reported above; an absent
		// one is n8n's default.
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
	if public && parameters["authentication"] == "basicAuth" && len(node.Credentials) == 0 {
		// With any credential listed, the importer's credential issue names
		// httpBasicAuth as the one to attach (chatCredentialsInUse reads it
		// even when only a leftover of another type is listed); with none,
		// nothing else would.
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "credentials",
			Reason: "this chat uses basic auth but names no httpBasicAuth credential. Attach one before activating, " +
				"or the chat is refused at activation",
		})
	}
	if parameters["authentication"] == n8nChatUserAuth {
		parameters["authentication"] = kilasflowChatUserAuth
		issues = append(issues, chatUserAuthIssues(node, version)...)
	}

	options := map[string]any{}
	rawOptions, present := node.Parameters["options"]
	source, isCollection := rawOptions.(map[string]any)
	optionsExpression := false
	if present && rawOptions != nil && !isCollection {
		if text, isText := rawOptions.(string); isText && strings.HasPrefix(text, "=") {
			// Dropped, the chat would activate on its defaults, every origin
			// allowed among them, where the n8n chat ran with whatever the
			// expression gave. Carried, the chat's validator refuses it.
			optionsExpression = true
			parameters["options"] = fromN8NValue(rawOptions)
			issues = append(issues, Unsupported{
				Severity: SeverityBlocking, Field: "options",
				Reason: "the chat's options are one expression. The chat reads its options before any run exists to evaluate one, " +
					"so the expression was carried as written and the chat cannot be activated until the options are set as fixed values: " +
					"in the editor, clear the trigger's Options field and add each option again",
			})
		} else {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "options",
				Reason: "the chat's options were not a collection of settings, so none of them could be read or carried; " +
					"the chat uses its defaults",
			})
		}
	}
	for _, key := range sortedKeys(source) {
		value := source[key]
		field := "options." + key
		switch {
		case chatTriggerOptionKeys[key]:
			if value == nil {
				continue
			}
			if key == "loadPreviousSession" && value == chatLoadMemory && !mayBePublic {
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
		case key == "binaryPropertyName":
			if value == nil || value == "" {
				continue
			}
			named := fmt.Sprintf("n8n named a message's files after %v", value)
			if text, isText := value.(string); isText && strings.HasPrefix(text, "=") {
				named = "an expression named a message's files in n8n"
			}
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: field,
				Reason: named + "; KilasFlow names them data0, data1, … in the order sent, " +
					"so a step that reads a file under n8n's name must read it under KilasFlow's",
			})
		default:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: field,
				Reason: fmt.Sprintf("n8n's chat trigger option %q has no counterpart here and was not carried", key),
			})
		}
	}
	if !optionsExpression {
		if _, chosen := options["responseMode"]; !chosen {
			options["responseMode"] = chatDefaultResponseMode(node)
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
	}

	issues = append(issues, chatDroppedTopLevel(node)...)
	// A chat that may be public greets like a public one: n8n's page showed
	// its default greeting whenever the chat turned out public. Its mode is
	// not defaulted above, and an unset mode is a hosted page here as there.
	mode, moded := parameters["mode"]
	if mayBePublic && (mode == chatModeHosted || !moded) {
		_, greeted := parameters["initialMessages"]
		// Which texts an options expression set is unknown, so the note
		// names only the top-level greeting; the blocking note on the
		// options stands for the rest.
		if issue, defaulted := chatDefaultWordingIssue(parameters, options, !optionsExpression); defaulted {
			issues = append(issues, issue)
		}
		if !greeted {
			// The page shows no opening message without the parameter, where
			// n8n's showed its default greeting; this server's stands in.
			parameters["initialMessages"] = webhook.ChatDefaultInitialMessages
		}
	}
	return parameters, issues
}

// chatPlainText reads a chat text that n8n marked as an expression but that
// holds no {{: n8n evaluates such a value to the text after its `=`, as
// written, and it is carried as that fixed text. n8n's editor adds the `=` to
// any field switched to Expression, which is how an opening message such as
// "=Hi there!" comes to be in a template. Three cases stay expressions:
//   - a field that is not one of chatTexts, such as a choice;
//   - options.allowedOrigins, which n8n's webhook CORS reads as written,
//     never evaluated, so the `=` made the first origin in the list one no
//     browser sends, and dropping it here would allow that origin;
//   - a text whose remainder starts with `=` again, which n8n shows with
//     that `=` and which this server's export would write back as a new
//     expression, so the round trip would lose it.
func chatPlainText(field string, value any) (string, bool) {
	text, isText := value.(string)
	if !isText || !chatTexts[field] || field == "options.allowedOrigins" {
		return "", false
	}
	after, isExpression := strings.CutPrefix(text, "=")
	if !isExpression || strings.Contains(after, "{{") || strings.HasPrefix(after, "=") {
		return "", false
	}
	return after, true
}

// chatValueIssue reports a fixed value the chat does not accept for field: a
// choice outside its set, a flag that is not true or false, or text that is
// not text. The value is carried as written, so the chat's validator refuses
// it at activation, as the note says.
func chatValueIssue(field string, value any) (Unsupported, bool) {
	accepted := ""
	switch {
	case chatFlags[field]:
		if _, isBool := value.(bool); !isBool {
			accepted = "true or false"
		}
	case chatTexts[field]:
		if _, isText := value.(string); !isText {
			accepted = "text"
		}
	case chatAcceptedValues[field] != nil:
		if text, _ := value.(string); !slices.Contains(chatAcceptedValues[field], text) {
			accepted = "one of " + strings.Join(chatAcceptedValues[field], ", ")
		}
	}
	if accepted == "" {
		return Unsupported{}, false
	}
	written, _ := json.Marshal(value)
	return Unsupported{
		Severity: SeverityBlocking, Field: field,
		Reason: fmt.Sprintf("%s is %s, which the chat does not accept: it must be %s. The value was carried as written, "+
			"and the chat cannot be activated until it is changed", field, written, accepted),
	}, true
}

// chatDefaultResponseMode is the response mode an n8n chat that chose none
// ran with, at every version: streaming for a chat offered in n8n's Chat Hub,
// the last node's answer otherwise.
func chatDefaultResponseMode(node Node) string {
	if hub, _ := node.Parameters["availableInChat"].(bool); hub {
		return chatResponseStreaming
	}
	return chatResponseLastNode
}

// chatUserAuthIssues says how n8n User Auth changed on the way in: who it
// admits, the execute-permission check, the identity source, and what of the
// signed-in user appears on the trigger item.
func chatUserAuthIssues(node Node, version float64) []Unsupported {
	issues := []Unsupported{{
		Severity: SeverityLossy, Field: "authentication",
		Reason: "n8n User Auth admits people signed in to the n8n instance. It was imported as KilasFlow user auth " +
			"(kilasflowUserAuth), which admits people signed in to this workflow's workspace and embed sessions " +
			"allowed to run this workflow",
	}}
	switch required := node.Parameters["requireExecuteAccess"].(type) {
	case bool:
		if required {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "requireExecuteAccess",
				Reason: "n8n also required the visitor to have permission to execute this workflow. KilasFlow user auth " +
					"admits every signed-in member of the workspace, so that check was not carried: anyone in the " +
					"workspace can chat",
			})
		}
	case string:
		if strings.HasPrefix(required, "=") {
			issues = append(issues, Unsupported{
				Severity: SeverityLossy, Field: "requireExecuteAccess",
				Reason: "an expression decided whether n8n also required the visitor to have permission to execute this " +
					"workflow. KilasFlow user auth has no such check and admits every signed-in member of the workspace, " +
					"so the expression was not carried: anyone in the workspace can chat",
			})
		}
	}
	if source, present := node.Parameters["trustedSource"]; present && source != nil && source != "" {
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: "trustedSource",
			Reason: "n8n let visitors sign in through a chosen identity source. KilasFlow user auth uses this " +
				"instance's own sign-in, so the source was not carried",
		})
	}
	// KilasFlow puts a signed-in member on the item as user {id, email}, and
	// an embed session's message carries no user. n8n put the user there, with
	// their name, by default from 1.5 and only when asked before it; any
	// value but false counts as asked, as n8n reads it.
	included := version >= 1.5
	switch value := node.Parameters["includeUserInOutput"].(type) {
	case bool:
		included = value
	case string:
		if strings.HasPrefix(value, "=") {
			return append(issues, Unsupported{
				Severity: SeverityLossy, Field: "includeUserInOutput",
				Reason: "an expression decided whether n8n put the signed-in user on the trigger item. KilasFlow puts " +
					"user {id, email} there for signed-in members whatever the expression said, and no firstName or lastName",
			})
		}
		included = true
	case nil:
	default:
		included = true
	}
	if !included {
		return append(issues, Unsupported{
			Severity: SeverityLossy, Field: "includeUserInOutput",
			Reason: "n8n left the signed-in user out of the trigger item. KilasFlow puts user {id, email} there for " +
				"signed-in members, so their items gain that field",
		})
	}
	return append(issues, Unsupported{
		Severity: SeverityLossy, Field: "includeUserInOutput",
		Reason: "n8n put the signed-in user on the trigger item as user {id, email, firstName, lastName}. KilasFlow puts " +
			"user {id, email} there for signed-in members, so firstName and lastName are not on the item",
	})
}

// chatDroppedTopLevel reports the top-level settings that have no
// counterpart, in key order, n8n Chat Hub's in one note.
func chatDroppedTopLevel(node Node) []Unsupported {
	issues := make([]Unsupported, 0)
	hub := make([]string, 0, len(chatHubKeys))
	for _, key := range chatHubKeys {
		value, present := node.Parameters[key]
		if !present || value == nil || (key == "availableInChat" && value != true) {
			continue
		}
		hub = append(hub, key)
	}
	if len(hub) > 0 {
		verb, pronoun := "list", "they were"
		if len(hub) == 1 {
			verb, pronoun = "lists", "it was"
		}
		issues = append(issues, Unsupported{
			Severity: SeverityDropped, Field: hub[0],
			Reason: fmt.Sprintf("%s %s the workflow as an agent in n8n's Chat Hub, n8n's own chat product, "+
				"which KilasFlow does not have, so %s not carried", strings.Join(hub, ", "), verb, pronoun),
		})
	}
	for _, key := range sortedKeys(node.Parameters) {
		switch {
		case key == "options", slices.Contains(chatTriggerTopKeys, key), slices.Contains(chatUserAuthKeys, key),
			slices.Contains(chatHubKeys, key), strings.HasSuffix(key, "Notice"):
			// Carried; or n8n's user-auth extras, reported beside the auth
			// mode while it is in force and ignored by n8n otherwise; or Chat
			// Hub's, reported above; or n8n's notices, which hold nothing.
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
// n8n's defaults. The page shows this server's own default wording for them,
// and the import writes this server's default opening message. Where the
// options are unreadable, only the top-level texts are named.
func chatDefaultWordingIssue(parameters, options map[string]any, optionsKnown bool) (Unsupported, bool) {
	defaulted := make([]string, 0, len(chatHostedWording))
	welcome, _ := options["showWelcomeScreen"].(bool)
	for _, field := range chatHostedWording {
		key, inOptions := strings.CutPrefix(field, "options.")
		set := parameters
		if inOptions {
			if !optionsKnown {
				continue
			}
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
	reason := fmt.Sprintf("the n8n chat showed n8n's default wording for %s. The hosted page shows KilasFlow's own "+
		"default wording instead", strings.Join(defaulted, ", "))
	if defaulted[0] == "initialMessages" {
		reason += fmt.Sprintf(", and initialMessages was written as KilasFlow's default greeting, %q", webhook.ChatDefaultInitialMessages)
	}
	return Unsupported{
		Severity: SeverityLossy, Field: defaulted[0],
		Reason: reason + "; set them on the trigger to choose the words",
	}, true
}

// chatBasicAuthCredential is the one credential n8n's Chat Trigger reads: the
// user name and password basic auth asks a public chat's visitors for.
const chatBasicAuthCredential = "httpBasicAuth"

// chatCredentialsInUse says which of the chat's listed n8n credentials it
// reads, for the importer's credentialsInUse: httpBasicAuth for a chat that is
// public, or may be because public is unreadable, and authenticates with basic
// auth; nothing for a private chat, or a public one whose authentication is
// none or n8nUserAuth, so a credential left over from an earlier setting is
// left behind with nothing to attach. An authentication chosen by an
// expression may pick basic auth, so where it is one on a chat that is or may
// be public, which credential is read is unknown and every listed type stays.
func chatCredentialsInUse(node Node) []string {
	public, known := chatPublicity(node.Parameters)
	if known && !public {
		return nil
	}
	authentication, _ := node.Parameters["authentication"].(string)
	switch {
	case strings.HasPrefix(authentication, "="):
		return sortedKeys(node.Credentials)
	case authentication == "basicAuth":
		return []string{chatBasicAuthCredential}
	}
	return nil
}

// chatAddressReason is the note on a public chat's webhookId: the address the
// chat was reached at is built from it in n8n, and does not carry.
const chatAddressReason = "n8n built this chat's public address from its webhook id, which means nothing in this installation. " +
	"KilasFlow gives the chat an address of its own on activation, so every page that embeds the chat and every link " +
	"shared to it must be updated to the new address"

// chatAddressMoves says whether an n8n node is a chat that has, or may have, a
// public address that the import cannot keep.
func chatAddressMoves(node Node) bool {
	if node.Type != n8nChatTriggerType {
		return false
	}
	public, known := chatPublicity(node.Parameters)
	return public || !known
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

// chatPublicOnlyOptions are the options n8n offers only for a public chat:
// the hosted page's, the allowed origins and the earlier messages shown to a
// returning visitor. Its private chat offers file uploads alone at 1 and 1.1,
// no options at 1.2, and file uploads and a response mode from 1.3.
var chatPublicOnlyOptions = map[string]bool{
	"title": true, "subtitle": true, "inputPlaceholder": true, "showWelcomeScreen": true, "getStarted": true, "customCss": true,
	"allowedOrigins": true, "loadPreviousSession": true,
}

// chatMayBePublic says whether a chat here is public or may be: public is
// true, or is not true or false, such as an expression, whose value is
// unknown until it is set. What n8n reads only for a public chat is written
// for both, so setting public loses nothing.
func chatMayBePublic(parameters map[string]any) bool {
	switch value := parameters["public"].(type) {
	case nil:
		return false
	case bool:
		return value
	}
	return true
}

// chatPrivateMemoryEdge is the note on a memory connected to a private chat:
// this server gives a private chat that shows earlier messages from memory a
// Memory input, and n8n's private chat has none, so the edge is not written.
func chatPrivateMemoryEdge(chatName, memoryName string) Lossy {
	return Lossy{
		NodeName: chatName, Field: "connections", Severity: SeverityDropped,
		Reason: fmt.Sprintf("this chat is private, and n8n's private chat has no Memory input, so the memory %q "+
			"connected to it was not written. Make the chat public in n8n and connect the memory again to show "+
			"earlier messages from it", memoryName),
	}
}

// chatTriggerToN8N writes the chat's settings back under n8n's keys. The only
// renamed value is the user-auth mode; the item n8n's user auth produces then
// includes the signed-in user, as this server's does for a signed-in member.
//
// A private chat is written without what no version of n8n's private chat
// has: authentication, the hosted page's options, the allowed origins, the
// earlier messages and a Respond to Webhook answer. What is left out is named
// in one note. Its lastNode response mode is n8n's private default and is not
// written, since n8n's private chat offers no response mode before 1.3.
func chatTriggerToN8N(node workflow.Node) (map[string]any, []Lossy) {
	issues := make([]Lossy, 0)
	public := chatMayBePublic(node.Parameters)
	left := make([]string, 0)
	answersLast := false
	parameters := map[string]any{"public": false}
	for _, key := range chatTriggerTopKeys {
		value, present := node.Parameters[key]
		if !present || value == nil {
			continue
		}
		if !public && key == "authentication" {
			if value != "" && value != "none" {
				left = append(left, key)
			}
			continue
		}
		parameters[key] = toN8NValue(value)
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
	if options, ok := node.Parameters["options"].(map[string]any); ok && !isExpressionMarker(options) {
		written := map[string]any{}
		for _, key := range sortedKeys(options) {
			if options[key] == nil {
				continue
			}
			if !public && chatPublicOnlyOptions[key] {
				left = append(left, "options."+key)
				continue
			}
			if !public && key == "responseMode" && options[key] == chatResponseNode {
				left = append(left, "options."+key)
				answersLast = true
				continue
			}
			if !public && key == "responseMode" && options[key] == chatResponseLastNode {
				continue
			}
			written[key] = toN8NValue(options[key])
		}
		parameters["options"] = written
	} else if present := node.Parameters["options"]; present != nil {
		parameters["options"] = toN8NValue(present)
	}
	if len(left) > 0 {
		reason := fmt.Sprintf("this chat is private, and n8n's private chat has no %s, so it was not written",
			strings.Join(left, ", "))
		if answersLast {
			reason += ". With no response mode written, the n8n chat answers when the last node finishes, " +
				"not through a Respond to Webhook node"
		}
		issues = append(issues, Lossy{Severity: SeverityLossy, Field: left[0], Reason: reason})
	}
	return parameters, issues
}
