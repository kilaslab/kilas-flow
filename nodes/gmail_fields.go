package nodes

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/webhook"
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
	form := func(extra ...node.VisibilityCondition) []node.VisibilityCondition {
		return append([]node.VisibilityCondition{
			{Key: "resource", Equals: message}, {Key: "operation", Equals: "sendAndWait"}, {Key: "responseType", Equals: "customForm"},
		}, extra...)
	}
	return []node.PropertyDefinition{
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
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "get",
			Options: offeredBy(gmailOperations, []node.PropertyOption{
				{Label: "Get", Value: "get"},
				{Label: "Get Many", Value: "getAll"},
				{Label: "Send", Value: "send"},
				{Label: "Send and Wait for Response", Value: "sendAndWait"},
				{Label: "Reply", Value: "reply"},
				{Label: "Create", Value: "create"},
				{Label: "Add Labels", Value: "addLabels"},
				{Label: "Remove Labels", Value: "removeLabels"},
				{Label: "Mark as Read", Value: "markAsRead"},
				{Label: "Mark as Unread", Value: "markAsUnread"},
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
			Description: "The label's ID, which Label: Get Many lists.",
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
			Key: "emailType", Label: "Email Type", Kind: node.PropertyOptions, Default: "text",
			Options:     []node.PropertyOption{{Label: "Text", Value: "text"}, {Label: "HTML", Value: "html"}},
			VisibleWhen: gmailShown(written, "send", "reply", "create"),
		},
		{
			Key: "responseType", Label: "Response Type", Kind: node.PropertyOptions, Default: "approval",
			Options: []node.PropertyOption{
				{Label: "Approval", Value: "approval"},
				{Label: "Free Text", Value: "freeText"},
				{Label: "Custom Form", Value: "customForm"},
			},
			Description: "How the recipient answers: an approval link (approve, or approve and disapprove), " +
				"a page with a text box, or a page with the fields you define. The run waits until they answer, then continues with " +
				"{data: {approved}}, {data: {text}} or {data: {<field>: value}}.",
			VisibleWhen: gmailShown([]string{message}, "sendAndWait"),
		},
		{
			Key: "defineForm", Label: "Define Form", Kind: node.PropertyOptions, Default: formDefineFields,
			Options: []node.PropertyOption{
				{Label: "Using Fields Below", Value: formDefineFields},
				{Label: "Using JSON", Value: formDefineJSON},
			},
			VisibleWhen: form(),
		},
		{
			Key: "jsonOutput", Label: "Form Fields (JSON)", Kind: node.PropertyJSON,
			Description: "An array of fields in the same shape as the rows below, such as " +
				"[{\"fieldLabel\": \"Name\", \"requiredField\": true}]. Supports expressions.",
			VisibleWhen: form(node.VisibilityCondition{Key: "defineForm", Equals: formDefineJSON}),
		},
		formFieldsProperty(form(node.VisibilityCondition{Key: "defineForm", Equals: formDefineFields})),
		{
			Key: "approvalOptions", Label: "Approval Options", Kind: node.PropertyFixedCollection,
			Description: "The buttons in the mail. Without this there is one, Approve.",
			VisibleWhen: append(gmailShown([]string{message}, "sendAndWait"), node.VisibilityCondition{Key: "responseType", Equals: "approval"}),
			Groups:      []node.PropertyGroup{{Key: "values", Label: "Buttons", Fields: webhook.SendAndWaitApprovalFields(gmailSendAndWaitChannel.approve, gmailSendAndWaitChannel.disapprove)}},
		},
		{
			Key: "simple", Label: "Simplify", Kind: node.PropertyBoolean, Default: true,
			Description: "On: the id, labels, addresses, subject, text and html. Off: the whole answer as Gmail gives it.",
			VisibleWhen: gmailShown(written, "get", "getAll"),
		},
		{
			Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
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
	}
}

// gmailFilterFields narrow a list of messages, for the action node and the
// trigger.
func gmailFilterFields() []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{Key: "q", Label: "Search", Kind: node.PropertyString, Description: "More search terms, as in Gmail's own search box."},
		{Key: "sender", Label: "Sender", Kind: node.PropertyString, Description: "Only mail from this address or name."},
		{Key: "labelIds", Label: "Label", Kind: node.PropertyString, Description: "Only mail with this label, such as Invoices. Separate several with commas: mail must have them all."},
		{Key: "readStatus", Label: "Read Status", Kind: node.PropertyOptions, Default: "unread",
			Options: []node.PropertyOption{
				{Label: "Unread", Value: "unread"}, {Label: "Read", Value: "read"}, {Label: "Read and unread", Value: "both"},
			}},
		{Key: "receivedAfter", Label: "Received After", Kind: node.PropertyDateTime, Description: "A time without an offset is read in the workflow's time zone."},
		{Key: "receivedBefore", Label: "Received Before", Kind: node.PropertyDateTime, Description: "A time without an offset is read in the workflow's time zone."},
		{Key: "includeSpamTrash", Label: "Include Spam and Trash", Kind: node.PropertyBoolean, Default: false},
	}
}

// gmailDownloadFields are the attachment options of an operation that reads
// messages.
func gmailDownloadFields(shown []node.VisibilityCondition) []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{Key: "downloadAttachments", Label: "Download Attachments", Kind: node.PropertyBoolean, Default: true,
			Description: "Each attachment becomes a file on the item.", VisibleWhen: shown},
		{Key: "dataPropertyAttachmentsPrefixName", Label: "Attachment Name Prefix", Kind: node.PropertyString, Default: gmailAttachmentPrefix,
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
				{Key: "property", Label: "Binary Property", Kind: node.PropertyString, Default: "data",
					Description: "The name of the item's file to attach. Separate several with commas."},
			}}}},
		{Key: "ccList", Label: "CC", Kind: node.PropertyString, Description: "Copies go to these addresses, separated by commas.", VisibleWhen: written},
		{Key: "bccList", Label: "BCC", Kind: node.PropertyString, Description: "Hidden copies go to these addresses, separated by commas.", VisibleWhen: written},
		{Key: "senderName", Label: "Sender Name", Kind: node.PropertyString, Description: "The name shown beside your address.", VisibleWhen: written},
		{Key: "fromAlias", Label: "From Alias", Kind: node.PropertyString, Description: "Send as this address, one of the account's own aliases.", VisibleWhen: written},
		{Key: "replyTo", Label: "Reply To", Kind: node.PropertyString, Description: "Where answers go, when not to the sender.", VisibleWhen: written},
		{Key: "replyToSenderOnly", Label: "Reply to Sender Only", Kind: node.PropertyBoolean, Default: true,
			Description: "Answer the sender alone. Off: everyone the mail went to.", VisibleWhen: gmailShown([]string{"message", "thread"}, "reply")},
		{Key: "sendTo", Label: "Send To", Kind: node.PropertyString, Description: "The draft's recipient, used when To above is empty.", VisibleWhen: draft},
		{Key: "threadId", Label: "Thread ID", Kind: node.PropertyString, Description: "Files the draft in this conversation.", VisibleWhen: draft},
	}
	fields = append(fields, gmailDownloadFields(gmailShown([]string{"message", "thread", "draft"}, "get", "getAll"))...)
	return append(fields,
		node.PropertyDefinition{Key: "returnOnlyMessages", Label: "Return Only Messages", Kind: node.PropertyBoolean, Default: true,
			Description: "One item for each message, instead of one for the thread.", VisibleWhen: gmailShown([]string{"thread"}, "get")},
		node.PropertyDefinition{Key: "includeSpamTrash", Label: "Include Spam and Trash", Kind: node.PropertyBoolean, Default: true,
			VisibleWhen: gmailShown([]string{"draft"}, "getAll")},
		node.PropertyDefinition{Key: "labelListVisibility", Label: "Label List Visibility", Kind: node.PropertyOptions, Default: "labelShow",
			Description: "Whether the label shows in Gmail's list of labels.",
			Options: []node.PropertyOption{
				{Label: "Show", Value: "labelShow"}, {Label: "Show if unread", Value: "labelShowIfUnread"}, {Label: "Hide", Value: "labelHide"},
			}, VisibleWhen: label},
		node.PropertyDefinition{Key: "messageListVisibility", Label: "Message List Visibility", Kind: node.PropertyOptions, Default: "show",
			Description: "Whether the label shows on messages in the list.",
			Options:     []node.PropertyOption{{Label: "Show", Value: "show"}, {Label: "Hide", Value: "hide"}}, VisibleWhen: label},
		node.PropertyDefinition{Key: "limitWaitTime", Label: "Limit Wait Time", Kind: node.PropertyFixedCollection,
			Description: "How long to wait for the answer. When the limit passes, the workflow goes on with this node's items.",
			Groups:      []node.PropertyGroup{{Key: "values", Label: "Limit", Fields: sendAndWaitLimitFields()}}, VisibleWhen: waiting},
		node.PropertyDefinition{Key: "appendAttribution", Label: "Add Attribution", Kind: node.PropertyBoolean, Default: false,
			Description: "Whether the mail ends by saying it was sent automatically with KilasFlow. It does unless this is off.", VisibleWhen: waiting},
		node.PropertyDefinition{Key: "messageButtonLabel", Label: "Message Button Label", Kind: node.PropertyString, Default: "Respond",
			Description: "The button in the mail that opens the page.", VisibleWhen: page},
		node.PropertyDefinition{Key: "responseFormTitle", Label: "Page Title", Kind: node.PropertyString,
			Description: "The title of the page the button opens. The mail's subject unless set.", VisibleWhen: page},
		node.PropertyDefinition{Key: "responseFormDescription", Label: "Page Description", Kind: node.PropertyString,
			TypeOptions: &node.TypeOptions{Rows: 2}, Description: "The text on the page. The mail's message unless set.", VisibleWhen: page},
		node.PropertyDefinition{Key: "responseFormButtonLabel", Label: "Page Button Label", Kind: node.PropertyString, Default: "Submit", VisibleWhen: page},
	)
}
