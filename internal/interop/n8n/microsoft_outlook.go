package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// MicrosoftOutlookNodeType is the Outlook node's canonical type, mirrored from
// the nodes package. TestOutlookImportAgreesWithTheNode keeps the two in step.
const MicrosoftOutlookNodeType = "kilasflow.microsoftOutlook"

// The n8n side's defaults, which an export leaves out.
const (
	outlookDefaultAuth     = "microsoftOutlookOAuth2Api"
	outlookDefaultResource = "message"
)

const outlookRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not act on the mailbox differently from how it was written"

const outlookRuns = "it gets, lists, updates, moves, deletes, replies to and sends messages, creates and sends drafts, and lists folders"

var (
	// outlookDefaultOperation is the operation each resource starts on in
	// n8n's editor, and so the one an export that names none means. Both
	// versions agree on the resources the native node has.
	outlookDefaultOperation = map[string]string{
		"message": "send", "draft": "create", "folder": "create", "folderMessage": "getAll",
		"messageAttachment": "add", "calendar": "getAll", "contact": "getAll", "event": "getAll",
	}

	// outlookImplemented is what the native node runs.
	outlookImplemented = map[string]map[string]bool{
		"message":       {"get": true, "getAll": true, "update": true, "move": true, "delete": true, "reply": true, "send": true},
		"draft":         {"create": true, "send": true},
		"folder":        {"getAll": true},
		"folderMessage": {"getAll": true},
	}

	// The fields a message is written with.
	outlookWriteFields = map[string]bool{
		"attachments": true, "bccRecipients": true, "bodyContent": true, "bodyContentType": true, "categories": true,
		"ccRecipients": true, "from": true, "importance": true, "internetMessageHeaders": true,
		"isReadReceiptRequested": true, "replyTo": true, "subject": true, "toRecipients": true,
	}
	outlookSendFields   = outlookWith(outlookWriteFields, "saveToSentItems")
	outlookUpdateFields = outlookWith(outlookWithout(outlookWriteFields, "attachments"), "isRead", "folderId", "flag")
	outlookReadOptions  = map[string]bool{"downloadAttachments": true, "attachmentsPrefix": true}
	outlookFilterFields = map[string]bool{"custom": true, "hasAttachments": true, "foldersToExclude": true, "foldersToInclude": true, "readStatus": true, "receivedAfter": true, "receivedBefore": true, "sender": true}
	// The options each operation reads.
	outlookOptions = map[string]map[string]bool{
		"message.get": outlookReadOptions, "message.getAll": outlookReadOptions, "folderMessage.getAll": outlookReadOptions,
		"message.reply": {"saveAsDraft": true}, "folder.getAll": {"fields": true, "folderId": true},
	}

	// The parameters the native node reads at its top level, beside the
	// selectors n8n uses for signing in.
	outlookTopLevel = map[string]bool{
		"resource": true, "operation": true, "messageId": true, "draftId": true, "folderId": true,
		"toRecipients": true, "subject": true, "bodyContent": true, "replyToSenderOnly": true, "message": true,
		"to": true, "additionalFields": true, "updateFields": true, "returnAll": true, "limit": true,
		"output": true, "fields": true, "filtersUI": true, "filters": true, "options": true,
	}

	// Version 1's collections, which version 2 reads under other names.
	outlookV1ReadFields = map[string]bool{"fields": true, "filter": true, "dataPropertyAttachmentsPrefixName": true}
)

func outlookWith(base map[string]bool, keys ...string) map[string]bool {
	merged := make(map[string]bool, len(base)+len(keys))
	for key := range base {
		merged[key] = true
	}
	for _, key := range keys {
		merged[key] = true
	}
	return merged
}

func outlookWithout(base map[string]bool, keys ...string) map[string]bool {
	kept := outlookWith(base)
	for _, key := range keys {
		delete(kept, key)
	}
	return kept
}

// refuseUnsupportedOutlook names what the native node does not do. Signing in
// another way, a resource or operation it lacks, or an option it would not
// honour arrives as the placeholder: a message sent differently from how it
// was written, or a mailbox other than the one meant, is worse than none.
func refuseUnsupportedOutlook(node Node) string {
	authentication, authenticationIsExpression := chatSelector(node, "authentication", outlookDefaultAuth)
	if authenticationIsExpression || authentication != outlookDefaultAuth {
		return "this Microsoft Outlook node signs in with " + defaultString(authentication, "an expression") +
			", and KilasFlow's Outlook node signs in with an Outlook OAuth2 credential (microsoftOutlookOAuth2Api) to the signed-in mailbox or a shared one set on the credential" +
			outlookRefusalTail
	}
	resource, resourceIsExpression := chatSelector(node, "resource", outlookDefaultResource)
	if resourceIsExpression {
		return ""
	}
	if outlookImplemented[resource] == nil {
		return fmt.Sprintf("this Microsoft Outlook node works on the %s resource, which KilasFlow's Outlook node does not: %s", resource, outlookRuns) + outlookRefusalTail
	}
	operation, operationIsExpression := chatSelector(node, "operation", outlookDefaultOperation[resource])
	if operationIsExpression {
		return ""
	}
	if !outlookImplemented[resource][operation] {
		return fmt.Sprintf("this Microsoft Outlook node runs %s: %s, which KilasFlow's Outlook node does not: %s", resource, operation, outlookRuns) + outlookRefusalTail
	}
	if node.TypeVersion > 0 && node.TypeVersion < 2 {
		return refuseUnsupportedOutlookV1(node, resource, operation)
	}
	var unknown []string
	options := node.Parameters["options"]
	switch resource + "." + operation {
	case "message.send":
		unknown = unknownKeys(node.Parameters["additionalFields"], outlookSendFields)
	case "draft.create":
		unknown = unknownKeys(node.Parameters["additionalFields"], outlookWriteFields)
	case "message.reply":
		unknown = append(unknownKeys(node.Parameters["additionalFields"], outlookWriteFields), unknownKeys(options, outlookOptions["message.reply"])...)
		// A reply to everyone sends Message as its comment, beside which Graph
		// takes no body of its own.
		if senderOnly, present := node.Parameters["replyToSenderOnly"]; !present || senderOnly == false {
			fields, _ := node.Parameters["additionalFields"].(map[string]any)
			for _, key := range []string{"bodyContent", "bodyContentType"} {
				if _, set := fields[key]; set {
					unknown = append(unknown, key)
				}
			}
		}
	case "message.update":
		unknown = unknownKeys(node.Parameters["updateFields"], outlookUpdateFields)
	case "message.get":
		unknown = unknownKeys(options, outlookReadOptions)
	case "message.getAll", "folderMessage.getAll":
		unknown = unknownKeys(options, outlookReadOptions)
		values, _ := node.Parameters["filtersUI"].(map[string]any)
		group, _ := values["values"].(map[string]any)
		unknown = append(unknown, unknownKeys(group["filters"], outlookFilterFields)...)
	case "folder.getAll":
		unknown = append(unknownKeys(options, outlookOptions["folder.getAll"]), unknownKeys(node.Parameters["filters"], map[string]bool{"filter": true})...)
	}
	if len(unknown) > 0 {
		return fmt.Sprintf("this Microsoft Outlook node sets %s, which KilasFlow's Outlook node does not do for %s: %s",
			strings.Join(unknown, ", "), resource+" "+operation, outlookRuns) + outlookRefusalTail
	}
	return ""
}

// refuseUnsupportedOutlookV1 names what of version 1 has no clear reading in
// the native node, whose parameters are version 2's.
func refuseUnsupportedOutlookV1(node Node, resource, operation string) string {
	refuse := func(what string) string {
		return "this Microsoft Outlook node is version 1, and its " + what + outlookRefusalTail
	}
	additional := node.Parameters["additionalFields"]
	var unknown []string
	switch resource + "." + operation {
	case "message.send":
		unknown = unknownKeys(additional, outlookSendFields)
	case "draft.create":
		unknown = unknownKeys(additional, outlookWriteFields)
	case "message.update":
		unknown = unknownKeys(node.Parameters["updateFields"], outlookUpdateFields)
	case "message.reply":
		if replyType, isExpression := chatSelector(node, "replyType", "reply"); isExpression || replyType != "replyAll" {
			return refuse("reply to the sender sends its comment together with a rewritten message, which KilasFlow's Outlook node does not: reply to all, or recreate the node as a version 2 reply")
		}
		if send, present := node.Parameters["send"]; present {
			if _, isBool := send.(bool); !isBool {
				return refuse("send switch is an expression, so whether the reply is sent is only known per item")
			}
		}
		unknown = unknownKeys(additional, map[string]bool{"attachments": true})
	case "message.get":
		unknown = unknownKeys(additional, map[string]bool{"fields": true})
		if fields, _ := additional.(map[string]any); fields["dataPropertyAttachmentsPrefixName"] != nil {
			return refuse("attachment download on a single message stops after the first input item, which KilasFlow's Outlook node does not copy: use a version 2 get with Download attachments")
		}
	case "message.getAll", "folderMessage.getAll":
		unknown = unknownKeys(additional, outlookV1ReadFields)
	case "folder.getAll":
		unknown = unknownKeys(additional, map[string]bool{"fields": true, "filter": true})
	case "draft.send":
		unknown = unknownKeys(additional, map[string]bool{"recipients": true})
	}
	if fields, _ := additional.(map[string]any); outlookIsExpression(fields["fields"]) {
		return refuse("field list is an expression, which version 2 picks from a list")
	}
	if len(unknown) > 0 {
		return refuse("sets " + strings.Join(unknown, ", ") + ", which KilasFlow's Outlook node does not read for " + resource + " " + operation)
	}
	return ""
}

func outlookIsExpression(value any) bool {
	text, isText := value.(string)
	return isText && strings.HasPrefix(text, "=")
}

// microsoftOutlookToKilas carries version 2's parameters across under their
// own names and rewrites version 1's into version 2's, writing down the
// defaults an export leaves out.
func microsoftOutlookToKilas(node Node) (map[string]any, []Unsupported) {
	source := node.Parameters
	if node.TypeVersion > 0 && node.TypeVersion < 2 {
		source = outlookV1ToV2(node.Parameters)
	}
	parameters := make(map[string]any, len(source)+2)
	issues := make([]Unsupported, 0)
	for _, key := range sortedKeys(source) {
		switch {
		case key == "authentication" || key == "mailbox" || key == "servicePrincipalNotice":
			// Only the default sign-in reaches here, under which n8n shows
			// and reads no mailbox; the credential settles the mailbox.
			continue
		case !outlookTopLevel[key]:
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("the Microsoft Outlook node does not read a parameter named %s, so it was left behind", key),
			})
			continue
		}
		parameters[key] = fromN8NTree(source[key])
	}
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = outlookDefaultResource
	}
	resource, _ := parameters["resource"].(string)
	if _, present := parameters["operation"]; !present {
		if operation, known := outlookDefaultOperation[resource]; known {
			parameters["operation"] = operation
		}
	}
	return parameters, issues
}

// outlookV1ToV2 rewrites version 1's parameters as version 2 holds them. Only
// the shapes refuseUnsupportedOutlookV1 lets through reach it.
func outlookV1ToV2(source map[string]any) map[string]any {
	parameters := make(map[string]any, len(source))
	for key, value := range source {
		parameters[key] = value
	}
	resource := stringParameter(source, "resource")
	if resource == "" {
		resource = outlookDefaultResource
	}
	operation := stringParameter(source, "operation")
	if operation == "" {
		operation = outlookDefaultOperation[resource]
	}
	additional, _ := source["additionalFields"].(map[string]any)
	read := func() {
		delete(parameters, "additionalFields")
		if fields := strings.TrimSpace(stringParameter(additional, "fields")); fields != "" {
			list := make([]any, 0)
			for _, field := range strings.Split(fields, ",") {
				if field = strings.TrimSpace(field); field != "" {
					list = append(list, field)
				}
			}
			parameters["output"] = "fields"
			parameters["fields"] = list
		} else {
			// Version 1 answers with the whole message as Graph sends it.
			parameters["output"] = "raw"
		}
		options := map[string]any{}
		if prefix, present := additional["dataPropertyAttachmentsPrefixName"]; present {
			options["downloadAttachments"] = true
			options["attachmentsPrefix"] = prefix
		}
		if len(options) > 0 || resource != "folder" {
			parameters["options"] = options
		}
	}
	switch resource + "." + operation {
	case "message.get":
		read()
	case "message.getAll", "folderMessage.getAll":
		read()
		if filter, present := additional["filter"]; present {
			parameters["filtersUI"] = map[string]any{"values": map[string]any{"filterBy": "filters", "filters": map[string]any{"custom": filter}}}
		}
		if _, present := parameters["limit"]; !present {
			if returnAll, _ := parameters["returnAll"].(bool); !returnAll {
				// Version 1's default page, which the export left out.
				parameters["limit"] = float64(100)
			}
		}
	case "folder.getAll":
		delete(parameters, "additionalFields")
		options := map[string]any{}
		if fields := strings.TrimSpace(stringParameter(additional, "fields")); fields != "" {
			list := make([]any, 0)
			for _, field := range strings.Split(fields, ",") {
				if field = strings.TrimSpace(field); field != "" {
					list = append(list, field)
				}
			}
			options["fields"] = list
		}
		parameters["options"] = options
		if filter, present := additional["filter"]; present {
			parameters["filters"] = map[string]any{"filter": filter}
		}
		if _, present := parameters["limit"]; !present {
			if returnAll, _ := parameters["returnAll"].(bool); !returnAll {
				parameters["limit"] = float64(100)
			}
		}
	case "message.reply":
		delete(parameters, "replyType")
		delete(parameters, "comment")
		delete(parameters, "send")
		parameters["replyToSenderOnly"] = false
		parameters["message"] = source["comment"]
		if parameters["message"] == nil {
			parameters["message"] = ""
		}
		send, present := source["send"].(bool)
		parameters["options"] = map[string]any{"saveAsDraft": present && !send}
	case "draft.send":
		delete(parameters, "messageId")
		delete(parameters, "additionalFields")
		parameters["draftId"] = source["messageId"]
		if recipients, present := additional["recipients"]; present {
			parameters["to"] = recipients
		}
	}
	return parameters
}

// microsoftOutlookToN8N writes the parameters back as n8n's version 2 saves
// them: expressions with their `=`, and the defaults left out.
func microsoftOutlookToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	resource, _ := parameters["resource"].(string)
	if resource == outlookDefaultResource {
		delete(parameters, "resource")
	}
	if resource == "" {
		resource = outlookDefaultResource
	}
	if operation, isText := parameters["operation"].(string); isText {
		if read, checked := outlookOptions[resource+"."+operation]; checked {
			keepRead(parameters, nil, map[string]map[string]bool{"options": read})
		}
		if operation == outlookDefaultOperation[resource] {
			delete(parameters, "operation")
		}
	}
	return parameters, nil
}
