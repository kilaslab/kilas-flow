package nodes

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Gmail node's resources and what each one runs. Message is the default
// resource and Get the default operation, so a node saved before the other
// resources existed (no resource, get/getAll/send) runs as it always did.
const (
	gmailResourceMessage = "message"
	gmailResourceDraft   = "draft"
	gmailResourceLabel   = "label"
	gmailResourceThread  = "thread"
)

// gmailResourceOperations lists every resource and its operations, in the
// order the editor offers them.
var gmailResourceOperations = []struct {
	resource   string
	operations []string
}{
	{gmailResourceMessage, []string{"get", "getAll", "send", "reply", "delete", "markAsRead", "markAsUnread", "addLabels", "removeLabels"}},
	{gmailResourceDraft, []string{"create", "get", "getAll", "delete"}},
	{gmailResourceLabel, []string{"create", "get", "getAll", "delete"}},
	{gmailResourceThread, []string{"get", "getAll", "reply", "delete", "trash", "untrash", "addLabels", "removeLabels"}},
}

// GmailSupports reports whether the Gmail node runs an operation on a
// resource. Both are the canonical names (gmailSelection reads them).
func GmailSupports(resource, operation string) bool {
	for _, entry := range gmailResourceOperations {
		if entry.resource != resource {
			continue
		}
		for _, candidate := range entry.operations {
			if candidate == operation {
				return true
			}
		}
	}
	return false
}

// gmailSelection reads the resource and operation a node runs. An unset
// resource is message and an unset operation get, the node's defaults. Letter
// case is not significant, and getMany is accepted for getAll, as the node
// always accepted it. A name it does not know comes back as written.
func gmailSelection(parameters map[string]any) (resource, operation string) {
	resource = strings.ToLower(strings.TrimSpace(textValue(parameters["resource"], gmailResourceMessage)))
	written := strings.TrimSpace(textValue(parameters["operation"], "get"))
	lowered := strings.ToLower(written)
	if lowered == "getmany" {
		lowered = "getall"
	}
	for _, entry := range gmailResourceOperations {
		for _, candidate := range entry.operations {
			if strings.ToLower(candidate) == lowered {
				return resource, candidate
			}
		}
	}
	return resource, written
}

// validateGmail refuses a resource and operation the node does not run, when
// both are written as plain values. One set by an expression is checked when
// the node runs.
func validateGmail(n workflow.Node) error {
	if !chatSelectionIsLiteral(n.Parameters, "resource", "operation") {
		return nil
	}
	resource, operation := gmailSelection(n.Parameters)
	if !GmailSupports(resource, operation) {
		return fmt.Errorf("the Gmail node has no %s operation %q; %s", resource, operation, gmailOperationsSummary())
	}
	if operation == "reply" && gmailFlag(n.Parameters["replyToSenderOnly"]) && gmailFlag(n.Parameters["replyToRecipientsOnly"]) {
		return fmt.Errorf("the Gmail reply cannot run: %s", gmailBothReplyScopesMessage)
	}
	return nil
}

func gmailOperationsSummary() string {
	parts := make([]string, 0, len(gmailResourceOperations))
	for _, entry := range gmailResourceOperations {
		parts = append(parts, entry.resource+": "+strings.Join(entry.operations, ", "))
	}
	return "it runs " + strings.Join(parts, "; ")
}

// gmailShownFor shows a property for the listed resources and operations.
// Both lists must match, so a property is shown wherever one of the resources
// is selected with one of the operations.
func gmailShownFor(resources []string, operations ...string) []node.VisibilityCondition {
	conditions := make([]node.VisibilityCondition, 0, len(resources)+len(operations))
	for _, resource := range resources {
		conditions = append(conditions, node.VisibilityCondition{Key: "resource", Equals: resource})
	}
	for _, operation := range operations {
		conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
	}
	return conditions
}

func gmailResources(resources ...string) []string { return resources }

func gmailParameters() []node.PropertyDefinition {
	message := gmailResources(gmailResourceMessage)
	draft := gmailResources(gmailResourceDraft)
	label := gmailResources(gmailResourceLabel)
	thread := gmailResources(gmailResourceThread)
	composing := gmailResources(gmailResourceMessage, gmailResourceDraft, gmailResourceThread)
	reading := gmailResources(gmailResourceMessage, gmailResourceDraft, gmailResourceThread)
	listing := gmailResources(gmailResourceMessage, gmailResourceThread)
	labelled := gmailResources(gmailResourceMessage, gmailResourceThread)
	addressed := gmailResources(gmailResourceMessage, gmailResourceDraft)
	return []node.PropertyDefinition{
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: gmailResourceMessage,
			Options: []node.PropertyOption{
				{Label: "Message", Value: gmailResourceMessage},
				{Label: "Draft", Value: gmailResourceDraft},
				{Label: "Label", Value: gmailResourceLabel},
				{Label: "Thread", Value: gmailResourceThread},
			},
		},
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "get",
			Description: "Message: get, get many, send, reply, delete, mark as read or unread, add or remove labels. " +
				"Draft: create, get, get many, delete. Label: create, get, get many, delete. " +
				"Thread: get, get many, reply, delete, trash, untrash, add or remove labels.",
			Options: []node.PropertyOption{
				{Label: "Get", Value: "get"},
				{Label: "Get Many", Value: "getAll"},
				{Label: "Send", Value: "send"},
				{Label: "Reply", Value: "reply"},
				{Label: "Create", Value: "create"},
				{Label: "Delete", Value: "delete"},
				{Label: "Mark as Read", Value: "markAsRead"},
				{Label: "Mark as Unread", Value: "markAsUnread"},
				{Label: "Add Labels", Value: "addLabels"},
				{Label: "Remove Labels", Value: "removeLabels"},
				{Label: "Trash", Value: "trash"},
				{Label: "Untrash", Value: "untrash"},
			},
		},
		{
			Key: "messageId", Label: "Message ID", Kind: node.PropertyString,
			Description: "The message to act on. Left empty, Get, Reply, Mark and the label operations use the incoming item's id; " +
				"Delete never does.",
			VisibleWhen: gmailShownFor(message, "get", "reply", "delete", "markAsRead", "markAsUnread", "addLabels", "removeLabels"),
		},
		{
			Key: "threadId", Label: "Thread ID", Kind: node.PropertyString,
			Description: "The thread to act on. Left empty, every operation but Delete uses the incoming item's threadId.",
			VisibleWhen: gmailShownFor(thread, "get", "reply", "delete", "trash", "untrash", "addLabels", "removeLabels"),
		},
		{
			Key: "replyToMessageId", Label: "Message to Reply To", Kind: node.PropertyString,
			Description: "The message in the thread to answer. Left empty, the thread's last message.",
			VisibleWhen: gmailShownFor(thread, "reply"),
		},
		{
			Key: "draftId", Label: "Draft ID", Kind: node.PropertyString,
			VisibleWhen: gmailShownFor(draft, "get", "delete"),
		},
		{
			Key: "labelId", Label: "Label ID", Kind: node.PropertyString,
			VisibleWhen: gmailShownFor(label, "get", "delete"),
		},
		{
			Key: "labelIds", Label: "Label IDs", Kind: node.PropertyString,
			Description: "Label IDs, separated by commas (INBOX, UNREAD, Label_12…), or an expression that returns a list.",
			VisibleWhen: gmailShownFor(labelled, "addLabels", "removeLabels"),
		},
		{
			Key: "name", Label: "Label Name", Kind: node.PropertyString,
			VisibleWhen: gmailShownFor(label, "create"),
		},
		{
			Key: "labelListVisibility", Label: "Label List Visibility", Kind: node.PropertyOptions, Default: "labelShow",
			Options: []node.PropertyOption{
				{Label: "Show", Value: "labelShow"},
				{Label: "Show If Unread", Value: "labelShowIfUnread"},
				{Label: "Hide", Value: "labelHide"},
			},
			VisibleWhen: gmailShownFor(label, "create"),
		},
		{
			Key: "messageListVisibility", Label: "Message List Visibility", Kind: node.PropertyOptions, Default: "show",
			Options: []node.PropertyOption{
				{Label: "Show", Value: "show"},
				{Label: "Hide", Value: "hide"},
			},
			VisibleWhen: gmailShownFor(label, "create"),
		},
		{Key: "simple", Label: "Simplify", Kind: node.PropertyBoolean, Default: true,
			Description: "Return the headers, subject and text of each message instead of Gmail's full answer.",
			VisibleWhen: gmailShownFor(reading, "get", "getAll")},
		{
			Key: "returnOnlyMessages", Label: "Return Only Messages", Kind: node.PropertyBoolean, Default: true,
			Description: "Output one item per message in the thread instead of one item for the thread.",
			VisibleWhen: gmailShownFor(thread, "get"),
		},
		{Key: "to", Label: "To", Kind: node.PropertyString,
			Description: "Recipients, separated by commas. Optional on a draft.",
			VisibleWhen: gmailShownFor(addressed, "send", "create")},
		{Key: "cc", Label: "CC", Kind: node.PropertyString,
			Description: "Copied recipients, separated by commas.",
			VisibleWhen: gmailShownFor(composing, "send", "reply", "create")},
		{Key: "bcc", Label: "BCC", Kind: node.PropertyString,
			Description: "Blind-copied recipients, separated by commas.",
			VisibleWhen: gmailShownFor(composing, "send", "reply", "create")},
		{Key: "subject", Label: "Subject", Kind: node.PropertyString,
			VisibleWhen: gmailShownFor(addressed, "send", "create")},
		{Key: "message", Label: "Message", Kind: node.PropertyString,
			VisibleWhen: gmailShownFor(composing, "send", "reply", "create")},
		{
			Key: "emailType", Label: "Email Type", Kind: node.PropertyOptions, Default: "text",
			Options:     []node.PropertyOption{{Label: "Text", Value: "text"}, {Label: "HTML", Value: "html"}},
			VisibleWhen: gmailShownFor(composing, "send", "reply", "create"),
		},
		{
			Key: "draftThreadId", Label: "Thread ID", Kind: node.PropertyString,
			Description: "Files the draft in this thread.",
			VisibleWhen: gmailShownFor(draft, "create"),
		},
		{
			Key: "replyToSenderOnly", Label: "Reply to Sender Only", Kind: node.PropertyBoolean, Default: false,
			Description: "Address only the sender. Off, the reply also goes to the original's other To recipients (and " +
				"its CC recipients when they are copied), leaving out this mailbox's own address. When the message " +
				"answered is this mailbox's own, the reply goes to its recipients instead.",
			VisibleWhen: gmailShownFor(labelled, "reply"),
		},
		{
			Key: "replyToRecipientsOnly", Label: "Reply to Recipients Only", Kind: node.PropertyBoolean, Default: false,
			Description: "Address the original's other recipients and leave the sender out. It cannot be on together " +
				"with Reply to Sender Only.",
			VisibleWhen: gmailShownFor(thread, "reply"),
		},
		{
			Key: "replyCopyCc", Label: "Copy the Original CC Recipients", Kind: node.PropertyBoolean, Default: true,
			Description: "Keep the original's CC recipients on the reply's CC. n8n's Gmail reply never copies them, so a " +
				"reply imported from n8n has this off.",
			VisibleWhen: gmailShownFor(labelled, "reply"),
		},
		{
			Key: "replyUseReplyTo", Label: "Answer the Reply-To Address", Kind: node.PropertyBoolean, Default: true,
			Description: "Address the original's Reply-To instead of its From when it has one. n8n's Gmail does so from " +
				"its version 2.2 only, so a reply imported from an earlier version has this off.",
			VisibleWhen: gmailShownFor(labelled, "reply"),
		},
		{Key: "q", Label: "Search", Kind: node.PropertyString,
			Description: "A Gmail search, as typed in Gmail's search box. When set it replaces the filters' search terms; " +
				"their label list and spam and trash setting still apply.",
			VisibleWhen: gmailShownFor(listing, "getAll")},
		{
			Key: "filters", Label: "Filters", Kind: node.PropertyCollection,
			VisibleWhen: gmailShownFor(listing, "getAll"),
			Fields: []node.PropertyDefinition{
				{Key: "q", Label: "Search", Kind: node.PropertyString},
				{Key: "sender", Label: "Sender", Kind: node.PropertyString},
				{Key: "labelIds", Label: "Label IDs", Kind: node.PropertyString,
					Description: "Only mail with every one of these label IDs, separated by commas."},
				{
					Key: "readStatus", Label: "Read Status", Kind: node.PropertyOptions, Default: "both",
					Options: []node.PropertyOption{
						{Label: "Read and unread", Value: "both"},
						{Label: "Unread only", Value: "unread"},
						{Label: "Read only", Value: "read"},
					},
				},
				{Key: "receivedAfter", Label: "Received After", Kind: node.PropertyDateTime},
				{Key: "receivedBefore", Label: "Received Before", Kind: node.PropertyDateTime},
				{Key: "includeSpamTrash", Label: "Include Spam and Trash", Kind: node.PropertyBoolean, Default: false},
			},
		},
		{
			Key: "includeSpamTrash", Label: "Include Spam and Trash", Kind: node.PropertyBoolean, Default: false,
			Description: "List drafts in spam and trash as well.",
			VisibleWhen: gmailShownFor(draft, "getAll"),
		},
		{
			Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
			Description: fmt.Sprintf("Return every result, up to %d: a list stops there, so it never reads a whole mailbox.", gmailListCap),
			VisibleWhen: gmailShownFor(gmailResources(gmailResourceMessage, gmailResourceDraft, gmailResourceLabel, gmailResourceThread), "getAll"),
		},
		{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: gmailDefaultLimit,
			Description: fmt.Sprintf("How many to return at most. A limit above %d returns %d.", gmailListCap, gmailListCap),
			DisplayOptions: node.Visibility{
				Show: []node.Condition{{Key: "operation", Values: []any{"getAll"}}},
				Hide: []node.Condition{{Key: "returnAll", Values: []any{true}}},
			},
		},
	}
}
