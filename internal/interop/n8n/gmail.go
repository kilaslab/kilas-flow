package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// --- Gmail ---------------------------------------------------------------------
//
// n8n's Gmail node has two implementations. Version 1 has the message, draft,
// label and messageLabel resources, its recipients in lists and its options
// under additionalFields; version 2 (2, 2.1, 2.2) has message, draft, label and
// thread, its recipients as text and its options under options. This
// server's Gmail node has message, draft, label and thread, with the
// recipients, copies and the few options it runs as top-level parameters.

// gmailTarget is the resource and operation an n8n Gmail operation runs as
// here.
type gmailTarget struct{ resource, operation string }

// gmailOperationTable maps each n8n resource and operation this server runs.
// What is absent is refused with a reason.
func gmailOperationTable(versionOne bool) map[string]map[string]gmailTarget {
	same := func(resource string, operations ...string) map[string]gmailTarget {
		table := make(map[string]gmailTarget, len(operations))
		for _, operation := range operations {
			table[operation] = gmailTarget{resource, operation}
		}
		return table
	}
	if versionOne {
		return map[string]map[string]gmailTarget{
			"message": same("message", "get", "getAll", "send", "delete"),
			"messageLabel": {
				"add":    {"message", "addLabels"},
				"remove": {"message", "removeLabels"},
			},
			"draft": same("draft", "create", "get", "getAll", "delete"),
			"label": same("label", "create", "get", "getAll", "delete"),
		}
	}
	return map[string]map[string]gmailTarget{
		"message": same("message", "get", "getAll", "send", "reply", "delete", "markAsRead", "markAsUnread", "addLabels", "removeLabels"),
		"draft":   same("draft", "create", "get", "getAll", "delete"),
		"label":   same("label", "create", "get", "getAll", "delete"),
		"thread":  same("thread", "get", "getAll", "reply", "delete", "trash", "untrash", "addLabels", "removeLabels"),
	}
}

// gmailDefaultOperation is the operation an n8n Gmail node runs when its
// export names none: n8n omits a parameter left at its default, and each
// resource has its own.
func gmailDefaultOperation(versionOne bool, resource string) string {
	switch resource {
	case "draft":
		return "create"
	case "label":
		if versionOne {
			return "create"
		}
		return "getAll"
	case "thread":
		return "getAll"
	case "messageLabel":
		return "add"
	default:
		return "send"
	}
}

// gmailComposes reports an operation that writes a mail.
func gmailComposes(target gmailTarget) bool {
	switch target {
	case gmailTarget{"message", "send"}, gmailTarget{"message", "reply"}, gmailTarget{"draft", "create"}, gmailTarget{"thread", "reply"}:
		return true
	}
	return false
}

// gmailFilterKeys are the list filters this server's node applies.
var gmailFilterKeys = map[string]bool{
	"includeSpamTrash": true, "labelIds": true, "q": true, "readStatus": true,
	"receivedAfter": true, "receivedBefore": true, "sender": true,
}

// gmailToKilas maps n8n's Gmail node.
//
// The recipient is `sendTo` in version 2 (a `toList` array in version 1) and
// `to` here. n8n's defaults are not this node's: an export omits a parameter
// still at its default, and n8n's Gmail sends by default (version 1 even
// defaults to the draft resource) and sends HTML from a message, where this
// node gets a message and sends text, so the import writes n8n's choice down.
// An operation this node does not run is a blocking issue naming it, not a
// node that imports cleanly and fails on its first run.
func gmailToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	issues := make([]Unsupported, 0)
	versionOne := node.TypeVersion > 0 && node.TypeVersion < 2

	resource := stringParameter(node.Parameters, "resource")
	if resource == "" {
		resource = "message"
		if versionOne {
			resource = "draft"
		}
	}
	operation := stringParameter(node.Parameters, "operation")
	if operation == "" {
		operation = gmailDefaultOperation(versionOne, resource)
	}
	table := gmailOperationTable(versionOne)
	operations, resourceKnown := table[resource]
	target, known := operations[operation]
	switch {
	case operation == "sendAndWait":
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: "this node sends a mail and waits for the recipient's answer before the workflow goes on (n8n's " +
				"Send and Wait for Response). This server's Gmail node sends, but does not pause a run for a person's " +
				"reply: send with the Send operation and receive the answer with a Gmail Trigger or a Wait node, before activating",
		})
	case versionOne && resource == "message" && operation == "reply":
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: "version 1 of n8n's Gmail reply sets its own recipients and subject, and this server's reply takes both " +
				"from the message it answers; rebuild it as a Reply (n8n's Gmail version 2) or a Send before activating",
		})
	case !resourceKnown:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "resource",
			Reason: fmt.Sprintf("this server's Gmail node works on messages, drafts, labels and threads, and this node "+
				"works on %q; replace it or rebuild the call as an HTTP Request before activating", resource),
		})
	case !known:
		issues = append(issues, Unsupported{
			Severity: SeverityBlocking, Field: "operation",
			Reason: fmt.Sprintf("this server's Gmail node has no %q operation on the %s resource; "+
				"replace it or rebuild the call as an HTTP Request before activating", operation, resource),
		})
	}
	if !known {
		target = gmailTarget{resource, operation}
	}
	parameters["resource"] = target.resource
	parameters["operation"] = target.operation

	// The recipient, under this node's name.
	delete(parameters, "sendTo")
	delete(parameters, "toList")
	if sendTo, present := node.Parameters["sendTo"]; present {
		parameters["to"] = fromN8NValue(sendTo)
	} else if list, present := node.Parameters["toList"]; present {
		parameters["to"] = gmailRecipients(list)
	}

	// The id n8n keeps under messageId when it names a draft, or the message a
	// thread reply answers.
	switch target {
	case gmailTarget{"draft", "get"}, gmailTarget{"draft", "delete"}:
		gmailRename(parameters, "messageId", "draftId")
	case gmailTarget{"thread", "reply"}:
		gmailRename(parameters, "messageId", "replyToMessageId")
	}
	if labels, present := parameters["labelIds"]; present {
		parameters["labelIds"] = gmailLabelList(labels)
	}

	if gmailComposes(target) {
		issues = append(issues, gmailBodyType(node, parameters, versionOne, target)...)
	}
	delete(parameters, "includeHtml")
	delete(parameters, "htmlMessage")

	issues = append(issues, gmailCollections(node, parameters, versionOne, target)...)
	if target.operation == "reply" && !versionOne {
		issues = append(issues, gmailReplyScope(node, parameters)...)
	}

	if target.operation == "getAll" {
		if _, present := node.Parameters["limit"]; !present && versionOne && !boolParameter(node.Parameters, "returnAll") &&
			(target.resource == "message" || target.resource == "draft") {
			// Version 1 lists ten by default, this node fifty.
			parameters["limit"] = 10
		}
	}
	if filters, ok := node.Parameters["filters"].(map[string]any); ok {
		unread := make([]string, 0)
		for _, key := range sortedKeys(filters) {
			if !gmailFilterKeys[key] {
				unread = append(unread, key)
			}
		}
		if len(unread) > 0 {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "filters",
				Reason: "these Gmail filters are not applied by this server's Gmail node: " + strings.Join(unread, ", "),
			})
		}
	}
	if target.operation == "delete" && (target.resource == "message" || target.resource == "thread") {
		issues = append(issues, Unsupported{
			Severity: SeverityLossy, Field: "operation",
			Reason: "this node deletes mail permanently, which Gmail allows only to a credential holding the " +
				"https://mail.google.com/ scope. This server's Gmail credential asks for gmail.modify by default, which " +
				"can trash but not delete: add that scope to the credential's Scope field and connect again, or trash instead",
		})
	}
	return parameters, issues
}

// gmailReplyScope writes down who n8n's reply addresses, which is not who
// this node's reply all addresses by default. n8n's reply (version 2 on)
// goes to the original's From, or its Reply-To from version 2.2, and its To
// recipients, and never copies its CC recipients. Both scope options on at
// once is a node n8n refuses when it runs.
func gmailReplyScope(node Node, parameters map[string]any) []Unsupported {
	parameters["replyCopyCc"] = false
	parameters["replyUseReplyTo"] = node.TypeVersion >= 2.2
	options, _ := node.Parameters["options"].(map[string]any)
	if options["replyToSenderOnly"] == true && options["replyToRecipientsOnly"] == true {
		return []Unsupported{{
			Severity: SeverityBlocking, Field: "options",
			Reason: "this reply has both Reply to Sender Only and Reply to Recipients Only on, which n8n refuses when it " +
				"runs and this server's Gmail node refuses too: turn one of them off before activating",
		}}
	}
	return nil
}

// gmailBodyType writes down which body the mail is sent as. n8n's version 2
// sends a message's Send and Reply as HTML and a draft or thread reply as
// text unless told otherwise; version 1 sent text, with an optional second
// HTML body this node cannot add.
func gmailBodyType(node Node, parameters map[string]any, versionOne bool, target gmailTarget) []Unsupported {
	if versionOne {
		parameters["emailType"] = "text"
		if includeHTML, _ := node.Parameters["includeHtml"].(bool); includeHTML {
			return []Unsupported{{
				Severity: SeverityDropped, Field: "htmlMessage",
				Reason: "this node also sent an HTML body; this server's Gmail node sends one body, so the plain-text message is sent",
			}}
		}
		return nil
	}
	if stringParameter(node.Parameters, "emailType") == "" {
		if target.resource == "message" {
			parameters["emailType"] = "html"
		} else {
			parameters["emailType"] = "text"
		}
	}
	return nil
}

// gmailCollections lifts the n8n options this node runs out of options and
// additionalFields onto its own parameters, and names every other one as not
// carried.
func gmailCollections(node Node, parameters map[string]any, versionOne bool, target gmailTarget) []Unsupported {
	var issues []Unsupported
	for _, collection := range []string{"options", "additionalFields"} {
		options, _ := node.Parameters[collection].(map[string]any)
		delete(parameters, collection)
		for _, key := range sortedKeys(options) {
			value := options[key]
			if value == nil {
				continue
			}
			if lifted := gmailLiftedOption(parameters, versionOne, target, key, value); lifted {
				continue
			}
			if key == "appendAttribution" && value == false {
				// This node never appends one, so nothing is lost.
				continue
			}
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: collection + "." + key,
				Reason: fmt.Sprintf("the n8n Gmail option %q has no equivalent in this server's Gmail node and was not carried", key),
			})
		}
	}
	return issues
}

// gmailLiftedOption carries one option this node runs, and reports whether it
// did.
func gmailLiftedOption(parameters map[string]any, versionOne bool, target gmailTarget, key string, value any) bool {
	composes := gmailComposes(target)
	switch {
	case composes && key == "ccList":
		parameters["cc"] = gmailRecipients(value)
	case composes && key == "bccList":
		parameters["bcc"] = gmailRecipients(value)
	case target == gmailTarget{"draft", "create"} && (key == "sendTo" || key == "toList"):
		parameters["to"] = gmailRecipients(value)
	case target == gmailTarget{"draft", "create"} && key == "threadId":
		parameters["draftThreadId"] = fromN8NValue(value)
	case target.operation == "reply" && (key == "replyToSenderOnly" || (key == "replyToRecipientsOnly" && target.resource == "thread")):
		parameters[key] = fromN8NValue(value)
	case target == gmailTarget{"thread", "get"} && key == "returnOnlyMessages":
		parameters[key] = fromN8NValue(value)
	case target == gmailTarget{"label", "create"} && (key == "labelListVisibility" || key == "messageListVisibility"):
		parameters[key] = fromN8NValue(value)
	case target == gmailTarget{"draft", "getAll"} && key == "includeSpamTrash":
		// A draft list's own setting, in either version.
		parameters[key] = fromN8NValue(value)
	case versionOne && target.operation == "getAll" && (key == "q" || key == "labelIds" || key == "includeSpamTrash"):
		// Version 1 kept a list's search in additionalFields; here it is a filter.
		filters, _ := parameters["filters"].(map[string]any)
		copied := make(map[string]any, len(filters)+1)
		for name, existing := range filters {
			copied[name] = existing
		}
		copied[key] = fromN8NValue(value)
		parameters["filters"] = copied
	default:
		return false
	}
	return true
}

func gmailRename(parameters map[string]any, from, to string) {
	if value, present := parameters[from]; present {
		parameters[to] = value
		delete(parameters, from)
	}
}

// gmailLabelList writes n8n's label list as this node's comma-separated text.
// A list holding an expression is kept as a list, which the node also reads.
func gmailLabelList(value any) any {
	list, ok := value.([]any)
	if !ok {
		return value
	}
	labels := make([]string, 0, len(list))
	for _, entry := range list {
		text, isText := entry.(string)
		if !isText || strings.HasPrefix(text, "=") {
			converted := make([]any, len(list))
			for index, nested := range list {
				converted[index] = fromN8NValue(nested)
			}
			return converted
		}
		if text = strings.TrimSpace(text); text != "" {
			labels = append(labels, text)
		}
	}
	return strings.Join(labels, ", ")
}

// gmailRecipients joins a recipient list into one address line. Text is kept
// as it is.
func gmailRecipients(value any) any {
	list, ok := value.([]any)
	if !ok {
		return fromN8NValue(value)
	}
	addresses := make([]string, 0, len(list))
	for _, entry := range list {
		if text, isText := entry.(string); isText && strings.TrimSpace(text) != "" {
			addresses = append(addresses, strings.TrimSpace(text))
		}
	}
	return strings.Join(addresses, ", ")
}

func boolParameter(parameters map[string]any, key string) bool {
	value, _ := parameters[key].(bool)
	return value
}

// gmailToN8N writes the node back in n8n's version 2 shape.
func gmailToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, _ := packToN8N(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	var issues []Lossy
	resource := strings.TrimSpace(stringParameter(node.Parameters, "resource"))
	if resource == "" {
		resource = "message"
	}
	if stringParameter(node.Parameters, "operation") == "" {
		// This node's default; n8n's is send.
		parameters["operation"] = "get"
	}
	operation, _ := parameters["operation"].(string)
	target := gmailTarget{resource, operation}

	options := map[string]any{}
	if existing, ok := parameters["options"].(map[string]any); ok {
		for key, value := range existing {
			options[key] = value
		}
	}
	moveToOptions := func(from, to string) {
		if value, present := parameters[from]; present {
			options[to] = value
			delete(parameters, from)
		}
	}
	if to, present := parameters["to"]; present {
		delete(parameters, "to")
		if target == (gmailTarget{"draft", "create"}) {
			options["sendTo"] = to
		} else {
			parameters["sendTo"] = to
		}
	}
	moveToOptions("cc", "ccList")
	moveToOptions("bcc", "bccList")
	moveToOptions("draftThreadId", "threadId")
	for _, key := range []string{"replyToSenderOnly", "replyToRecipientsOnly", "returnOnlyMessages", "labelListVisibility", "messageListVisibility"} {
		moveToOptions(key, key)
	}

	// n8n keeps a draft's id, and the message a thread reply answers, under
	// messageId. Each is renamed only for the operation that reads it, as the
	// import renames it, and a leftover from another operation is not written.
	switch target {
	case gmailTarget{"draft", "get"}, gmailTarget{"draft", "delete"}:
		delete(parameters, "messageId")
		gmailRename(parameters, "draftId", "messageId")
	case gmailTarget{"thread", "reply"}:
		delete(parameters, "messageId")
		gmailRename(parameters, "replyToMessageId", "messageId")
		if !gmailNamesAMessage(parameters["messageId"]) {
			issues = append(issues, Lossy{
				Severity: SeverityLossy, Field: "messageId",
				Reason: "this thread reply answers the thread's last message, and n8n's thread reply needs the message " +
					"to answer named in Message ID: set it in n8n before running the workflow there",
			})
		}
	}
	delete(parameters, "draftId")
	delete(parameters, "replyToMessageId")

	if target.operation == "reply" {
		issues = append(issues, gmailReplyScopeToN8N(node)...)
	}
	delete(parameters, "replyCopyCc")
	delete(parameters, "replyUseReplyTo")

	if labels, isText := parameters["labelIds"].(string); isText && !strings.HasPrefix(labels, "=") {
		parameters["labelIds"] = gmailLabelArray(labels)
	} else if labels, isList := node.Parameters["labelIds"].([]any); isList {
		converted := make([]any, len(labels))
		for index, label := range labels {
			converted[index] = toN8NValue(label)
		}
		parameters["labelIds"] = converted
	}

	switch target {
	case gmailTarget{"message", "getAll"}, gmailTarget{"thread", "getAll"}:
		issues = append(issues, gmailFiltersToN8N(parameters)...)
	default:
		// The search and filters of a list, left behind when the node was
		// switched to another operation.
		delete(parameters, "q")
		if target != (gmailTarget{"draft", "getAll"}) {
			delete(parameters, "filters")
		}
	}
	if target == (gmailTarget{"draft", "getAll"}) {
		// n8n's draft list takes spam and trash as an option and has no
		// filters; an n8n version 1 import kept the setting in the filters.
		filters, _ := parameters["filters"].(map[string]any)
		delete(parameters, "filters")
		if value, present := parameters["includeSpamTrash"]; present {
			options["includeSpamTrash"] = value
		} else if value, present := filters["includeSpamTrash"]; present {
			options["includeSpamTrash"] = value
		}
	}
	delete(parameters, "includeSpamTrash")

	if gmailComposes(target) {
		if _, present := parameters["emailType"]; !present {
			// This node's default; n8n's is html for a message.
			parameters["emailType"] = "text"
		}
	}
	if target == (gmailTarget{"message", "send"}) || target == (gmailTarget{"message", "reply"}) {
		// n8n appends an attribution line to a message it sends from 2.1
		// unless told not to; this node sends none, so the export says not to.
		options["appendAttribution"] = false
	}
	if len(options) > 0 {
		parameters["options"] = options
	}
	return parameters, issues
}

// gmailNamesAMessage reports an exported id that names something: text that
// is not blank, a resource locator with a value, or an expression.
func gmailNamesAMessage(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(typed) != ""
	case map[string]any:
		return gmailNamesAMessage(typed["value"])
	default:
		return true
	}
}

// gmailLabelArray writes label IDs held as comma-separated text as n8n's list.
func gmailLabelArray(text string) []any {
	list := make([]any, 0)
	for _, label := range strings.Split(text, ",") {
		if label = strings.TrimSpace(label); label != "" {
			list = append(list, label)
		}
	}
	return list
}

// gmailSearchFilterKeys are the filters this node turns into search terms,
// which its own Search replaces when it is set.
var gmailSearchFilterKeys = []string{"q", "search", "sender", "label", "readStatus", "receivedAfter", "receivedBefore"}

// gmailFiltersToN8N writes a list's search and filters in n8n's version 2
// shape, which reads the search from filters.q only and the label IDs as a
// list. The node's own Search replaces the filters' search terms, so when it
// is set those terms were never applied and are not written either: n8n would
// apply them.
func gmailFiltersToN8N(parameters map[string]any) []Lossy {
	filters := map[string]any{}
	if existing, ok := parameters["filters"].(map[string]any); ok {
		for key, value := range existing {
			filters[key] = value
		}
	}
	var issues []Lossy
	if query, present := parameters["q"]; present {
		delete(parameters, "q")
		if text, isText := query.(string); !isText || strings.TrimSpace(text) != "" {
			var unapplied []string
			for _, key := range gmailSearchFilterKeys {
				if _, set := filters[key]; set && key != "q" {
					unapplied = append(unapplied, key)
				}
				delete(filters, key)
			}
			filters["q"] = query
			if len(unapplied) > 0 {
				issues = append(issues, Lossy{
					Severity: SeverityDropped, Field: "filters",
					Reason: "Search is set, so this node never applied these filters' search terms, and they were not " +
						"written for n8n, which would apply them: " + strings.Join(unapplied, ", "),
				})
			}
		}
	}
	if labels, isText := filters["labelIds"].(string); isText && !strings.HasPrefix(labels, "=") {
		filters["labelIds"] = gmailLabelArray(labels)
	}
	if len(filters) > 0 {
		parameters["filters"] = filters
	} else {
		delete(parameters, "filters")
	}
	return issues
}

// gmailMinimumVersion raises a reply that answers the Reply-To address to
// n8n's version 2.2, the first whose reply does.
func gmailMinimumVersion(node workflow.Node) float64 {
	if gmailAnswersReplyTo(node) {
		return 2.2
	}
	return 0
}

// gmailAnswersReplyTo reports a reply that, as configured, answers the
// original's Reply-To rather than its From.
func gmailAnswersReplyTo(node workflow.Node) bool {
	if stringParameter(node.Parameters, "operation") != "reply" || gmailExportFlag(node.Parameters["replyToRecipientsOnly"], false) {
		return false
	}
	return gmailExportFlag(node.Parameters["replyUseReplyTo"], true)
}

// gmailExportVersion is the n8n version a Gmail node is written at: the one it
// was imported at when n8n publishes it, else the pin, raised to 2.2 for a
// reply that answers Reply-To. It mirrors exportVersion for this mapping.
func gmailExportVersion(node workflow.Node) float64 {
	version := 2.1
	if own := node.TypeVersion.Float(); own == 2 || own == 2.1 || own == 2.2 {
		version = own
	}
	if minimum := gmailMinimumVersion(node); minimum > version {
		version = minimum
	}
	return version
}

// gmailReplyScopeToN8N names what n8n's reply cannot do as configured here:
// copy the original's CC recipients, or answer From at a version whose reply
// answers Reply-To.
func gmailReplyScopeToN8N(node workflow.Node) []Lossy {
	var issues []Lossy
	senderOnly := gmailExportFlag(node.Parameters["replyToSenderOnly"], false)
	if !senderOnly && gmailExportFlag(node.Parameters["replyCopyCc"], true) {
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "replyCopyCc",
			Reason: "this reply copies the original's CC recipients, and n8n's Gmail reply never does: in n8n the reply " +
				"goes to the sender and the original's To recipients only",
		})
	}
	recipientsOnly := gmailExportFlag(node.Parameters["replyToRecipientsOnly"], false)
	if !recipientsOnly && !gmailExportFlag(node.Parameters["replyUseReplyTo"], true) && gmailExportVersion(node) >= 2.2 {
		issues = append(issues, Lossy{
			Severity: SeverityLossy, Field: "replyUseReplyTo",
			Reason: "this reply answers the original's From even when it has a Reply-To, and n8n's Gmail 2.2, which this " +
				"node is written at, answers the Reply-To",
		})
	}
	return issues
}

// gmailExportFlag reads a boolean the node holds, fallback when it holds none
// (unset, or an expression the export cannot read).
func gmailExportFlag(value any, fallback bool) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "true":
			return true
		case "false":
			return false
		}
	}
	return fallback
}
