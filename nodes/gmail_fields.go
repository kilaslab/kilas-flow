package nodes

import (
	"fmt"
	"slices"

	"github.com/kilaslab/kilas-flow/internal/node"
)

// gmailOperations are the operations each resource runs, as executeItem
// dispatches them.
var gmailOperations = map[string][]string{
	"message": {"get", "getAll", "send", "sendAndWait", "reply", "addLabels", "removeLabels", "markAsRead", "markAsUnread", "delete"},
	"thread":  {"get", "getAll", "reply", "addLabels", "removeLabels", "trash", "untrash", "delete"},
	"draft":   {"create", "get", "getAll", "delete"},
	"label":   {"create", "get", "getAll", "delete"},
}

// gmailShown shows a field for some resources and some of their operations.
// A nil list is every one.
func gmailShown(resources []string, operations ...string) []node.VisibilityCondition {
	conditions := make([]node.VisibilityCondition, 0, len(resources)+len(operations))
	for _, resource := range resources {
		conditions = append(conditions, node.VisibilityCondition{Key: "resource", Equals: resource})
	}
	for _, operation := range operations {
		conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
	}
	return conditions
}

// gmailParameters are the action node's settings, each shown for the
// operations that read it.
func gmailParameters() []node.PropertyDefinition {
	message, thread, draft, label := "message", "thread", "draft", "label"
	written := []string{message, thread, draft}
	return slices.Concat([]node.PropertyDefinition{
		googleAuthentication(googleAuthAsUser),
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: message,
			Options: []node.PropertyOption{
				{Label: "Message", Value: message},
				{Label: "Thread", Value: thread},
				{Label: "Draft", Value: draft},
				{Label: "Label", Value: label},
			},
		},
		{
			// A node without the key gets a message; a new one starts on what most
			// people add it for, and not on a field that asks for a message's id.
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "get", Initial: "send",
			Options: offeredBy(gmailOperations, []node.PropertyOption{
				{Label: "Get", Value: "get"},
				{Label: "Get many", Value: "getAll"},
				{Label: "Send", Value: "send"},
				{Label: "Send and wait for response", Value: "sendAndWait"},
				{Label: "Reply", Value: "reply"},
				{Label: "Create", Value: "create"},
				{Label: "Add labels", Value: "addLabels"},
				{Label: "Remove labels", Value: "removeLabels"},
				{Label: "Mark as read", Value: "markAsRead"},
				{Label: "Mark as unread", Value: "markAsUnread"},
				{Label: "Trash", Value: "trash"},
				{Label: "Untrash", Value: "untrash"},
				{Label: "Delete", Value: "delete"},
			}),
		},
		{
			Key: "messageId", Label: "Message ID", Kind: node.PropertyString,
			Description: "The message to act on; for a draft, the draft's ID. Empty takes the id of the incoming item.",
			VisibleWhen: gmailShown([]string{message, draft}, "get", "reply", "addLabels", "removeLabels", "markAsRead", "markAsUnread", "delete"),
		},
		{
			Key: "threadId", Label: "Thread ID", Kind: node.PropertyString,
			Description: "The conversation to act on. Empty takes the threadId of the incoming item.",
			VisibleWhen: gmailShown([]string{thread}, "get", "reply", "addLabels", "removeLabels", "trash", "untrash", "delete"),
		},
		{
			Key: "labelId", Label: "Label ID", Kind: node.PropertyString,
			Description: "The label's ID, which Label: Get many lists.",
			VisibleWhen: gmailShown([]string{label}, "get", "delete"),
		},
		{
			Key: "labelIds", Label: "Label IDs", Kind: node.PropertyString,
			Description: "Label IDs to add or remove, as a list or separated by commas.",
			VisibleWhen: gmailShown([]string{message, thread}, "addLabels", "removeLabels"),
		},
		{
			Key: "name", Label: "Name", Kind: node.PropertyString, Description: "The new label's name.",
			VisibleWhen: gmailShown([]string{label}, "create"),
		},
		{
			Key: "to", Label: "To", Kind: node.PropertyString,
			Description: "Who the mail goes to. Separate several addresses with commas; Send and Wait takes one.",
			VisibleWhen: gmailShown([]string{message, draft}, "send", "sendAndWait", "create"),
		},
		{
			Key: "subject", Label: "Subject", Kind: node.PropertyString,
			VisibleWhen: gmailShown([]string{message, draft}, "send", "sendAndWait", "create"),
		},
		{
			Key: "message", Label: "Message", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 5},
			VisibleWhen: gmailShown(written, "send", "sendAndWait", "reply", "create"),
		},
		{
			Key: "emailType", Label: "Email type", Kind: node.PropertyOptions, Default: "text",
			Options:     []node.PropertyOption{{Label: "Text", Value: "text"}, {Label: "HTML", Value: "html"}},
			VisibleWhen: gmailShown(written, "send", "reply", "create"),
		},
	}, sendAndWaitAnswerProperties(node.VisibilityCondition{Key: "resource", Equals: message}), []node.PropertyDefinition{
		{
			Key: "simple", Label: "Simplify", Kind: node.PropertyBoolean, Default: true,
			Description: "On: the id, labels, addresses, subject, text and html. Off: the whole answer as Gmail gives it.",
			VisibleWhen: gmailShown(written, "get", "getAll"),
		},
		gmailMessageFieldsProperty(gmailShown(written, "get", "getAll")),
		{
			Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
			Description: fmt.Sprintf("Follow every page, up to %d results.", gmailMaxListed),
			VisibleWhen: gmailShown(nil, "getAll"),
		},
		{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: float64(gmailDefaultLimit),
			VisibleWhen: append(gmailShown(nil, "getAll"), node.VisibilityCondition{Key: "returnAll", Equals: false}),
		},
		{
			Key: "q", Label: "Search", Kind: node.PropertyString,
			Description: "A search as in Gmail's own search box, such as from:billing@example.com has:attachment.",
			VisibleWhen: gmailShown([]string{message, thread}, "getAll"),
		},
		{
			Key: "filters", Label: "Filters", Kind: node.PropertyCollection, Fields: gmailFilterFields(),
			VisibleWhen: gmailShown([]string{message, thread}, "getAll"),
		},
		{Key: "options", Label: "Options", Kind: node.PropertyCollection, Fields: gmailOptionFields()},
	})
}

// gmailFilterFields narrow a list of messages, for the action node and the
// trigger.
func gmailFilterFields() []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{Key: "q", Label: "Search", Kind: node.PropertyString, Description: "More search terms, as in Gmail's own search box."},
		{Key: "sender", Label: "Sender", Kind: node.PropertyString, Description: "Only mail from this address or name."},
		{Key: "labelIds", Label: "Label", Kind: node.PropertyString, Description: "Only mail with this label, such as Invoices. Separate several with commas: mail must have them all."},
		{Key: "readStatus", Label: "Read status", Kind: node.PropertyOptions, Default: "unread",
			Options: []node.PropertyOption{
				{Label: "Unread", Value: "unread"}, {Label: "Read", Value: "read"}, {Label: "Read and unread", Value: "both"},
			}},
		{Key: "receivedAfter", Label: "Received after", Kind: node.PropertyDateTime, Description: "A time without an offset is read in the workflow's time zone."},
		{Key: "receivedBefore", Label: "Received before", Kind: node.PropertyDateTime, Description: "A time without an offset is read in the workflow's time zone."},
		{Key: "includeSpamTrash", Label: "Include spam and trash", Kind: node.PropertyBoolean, Default: false},
	}
}

// gmailDownloadFields are the attachment options of an operation that reads
// messages.
func gmailDownloadFields(shown []node.VisibilityCondition) []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{Key: "downloadAttachments", Label: "Download attachments", Kind: node.PropertyBoolean, Default: true,
			Description: "Each attachment becomes a file on the item.", VisibleWhen: shown},
		{Key: "dataPropertyAttachmentsPrefixName", Label: "Attachment name prefix", Kind: node.PropertyString, Default: gmailAttachmentPrefix,
			Description: "The files are named with this and a number: " + gmailAttachmentPrefix + "0, " + gmailAttachmentPrefix + "1.", VisibleWhen: shown},
	}
}

// gmailOptionFields are the members of Options, under n8n's keys.
func gmailOptionFields() []node.PropertyDefinition {
	written := gmailShown([]string{"message", "thread", "draft"}, "send", "reply", "create")
	draft := gmailShown([]string{"draft"}, "create")
	label := gmailShown([]string{"label"}, "create")
	waiting := gmailShown([]string{"message"}, "sendAndWait")
	page := append(gmailShown([]string{"message"}, "sendAndWait"),
		node.VisibilityCondition{Key: "responseType", Equals: "freeText"}, node.VisibilityCondition{Key: "responseType", Equals: "customForm"})
	fields := []node.PropertyDefinition{
		{Key: "attachmentsUi", Label: "Attachments", Kind: node.PropertyFixedCollection, VisibleWhen: written,
			TypeOptions: &node.TypeOptions{MultipleValues: true},
			Groups: []node.PropertyGroup{{Key: "attachmentsBinary", Label: "Attachment", Fields: []node.PropertyDefinition{
				{Key: "property", Label: "Binary property", Kind: node.PropertyString, Default: gmailAttachmentDefault,
					Description: "The name of the item's file to attach. Separate several with commas."},
			}}}},
		{Key: "ccList", Label: "CC", Kind: node.PropertyString, Description: "Copies go to these addresses, separated by commas.", VisibleWhen: written},
		{Key: "bccList", Label: "BCC", Kind: node.PropertyString, Description: "Hidden copies go to these addresses, separated by commas.", VisibleWhen: written},
		{Key: "senderName", Label: "Sender name", Kind: node.PropertyString, Description: "The name shown beside your address.", VisibleWhen: written},
		{Key: "fromAlias", Label: "From alias", Kind: node.PropertyString, Description: "Send as this address, one of the account's own aliases.", VisibleWhen: written},
		{Key: "replyTo", Label: "Reply to", Kind: node.PropertyString, Description: "Where answers go, when not to the sender.", VisibleWhen: written},
		{Key: "replyToSenderOnly", Label: "Reply to sender only", Kind: node.PropertyBoolean, Default: true,
			Description: "Answer the sender alone. Off: everyone the mail went to.", VisibleWhen: gmailShown([]string{"message", "thread"}, "reply")},
		{Key: "replyToRecipientsOnly", Label: "Reply to recipients only", Kind: node.PropertyBoolean, Default: true,
			Description: "Answer everyone the mail went to, and not its sender.", VisibleWhen: gmailShown([]string{"message", "thread"}, "reply")},
		{Key: "sendTo", Label: "Send to", Kind: node.PropertyString, Description: "The draft's recipient, used when To above is empty.", VisibleWhen: draft},
		{Key: "threadId", Label: "Thread ID", Kind: node.PropertyString, Description: "Files the draft in this conversation.", VisibleWhen: draft},
	}
	fields = append(fields, gmailDownloadFields(gmailShown([]string{"message", "thread", "draft"}, "get", "getAll"))...)
	return append(fields,
		node.PropertyDefinition{Key: "returnOnlyMessages", Label: "Return only messages", Kind: node.PropertyBoolean, Default: true,
			Description: "One item for each message, instead of one for the thread.", VisibleWhen: gmailShown([]string{"thread"}, "get")},
		node.PropertyDefinition{Key: "includeSpamTrash", Label: "Include spam and trash", Kind: node.PropertyBoolean, Default: true,
			VisibleWhen: gmailShown([]string{"draft"}, "getAll")},
		node.PropertyDefinition{Key: "labelListVisibility", Label: "Label list visibility", Kind: node.PropertyOptions, Default: "labelShow",
			Description: "Whether the label shows in Gmail's list of labels.",
			Options: []node.PropertyOption{
				{Label: "Show", Value: "labelShow"}, {Label: "Show if unread", Value: "labelShowIfUnread"}, {Label: "Hide", Value: "labelHide"},
			}, VisibleWhen: label},
		node.PropertyDefinition{Key: "messageListVisibility", Label: "Message list visibility", Kind: node.PropertyOptions, Default: "show",
			Description: "Whether the label shows on messages in the list.",
			Options:     []node.PropertyOption{{Label: "Show", Value: "show"}, {Label: "Hide", Value: "hide"}}, VisibleWhen: label},
		node.PropertyDefinition{Key: "limitWaitTime", Label: "Limit wait time", Kind: node.PropertyFixedCollection,
			Description: "How long to wait for the answer. When the limit passes, the workflow goes on with this node's items.",
			Groups:      []node.PropertyGroup{{Key: "values", Label: "Limit", Fields: sendAndWaitLimitFields()}}, VisibleWhen: waiting},
		node.PropertyDefinition{Key: "appendAttribution", Label: "Add attribution", Kind: node.PropertyBoolean, Default: false,
			Description: "Whether the mail ends by saying it was sent automatically with KilasFlow. It does unless this is off.", VisibleWhen: waiting},
		node.PropertyDefinition{Key: "messageButtonLabel", Label: "Message button label", Kind: node.PropertyString, Default: "Respond",
			Description: "The button in the mail that opens the page.", VisibleWhen: page},
		node.PropertyDefinition{Key: "responseFormTitle", Label: "Page title", Kind: node.PropertyString,
			Description: "The title of the page the button opens. The mail's subject unless set.", VisibleWhen: page},
		node.PropertyDefinition{Key: "responseFormDescription", Label: "Page description", Kind: node.PropertyString,
			TypeOptions: &node.TypeOptions{Rows: 2}, Description: "The text on the page. The mail's message unless set.", VisibleWhen: page},
		node.PropertyDefinition{Key: "responseFormButtonLabel", Label: "Page button label", Kind: node.PropertyString, Default: "Submit", VisibleWhen: page},
	)
}
