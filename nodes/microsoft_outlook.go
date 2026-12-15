package nodes

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Microsoft Outlook node. It reads, sends and files the mail of a
// Microsoft 365 or Outlook.com mailbox through Microsoft Graph's mail API
// (https://graph.microsoft.com/v1.0/me), signed with an OAuth2 access token
// from the Microsoft identity platform. Parameter names, option values and
// collection shapes are those of n8n's Microsoft Outlook node at version 2, so
// an imported workflow runs with its parameters as they were written; the
// importer rewrites version 1's shapes onto them.
const (
	MicrosoftOutlookExecutorID = "core.microsoftOutlook"
	MicrosoftOutlookNodeType   = "kilasflow.microsoftOutlook"
	// MicrosoftOutlookCredentialType is n8n's credential name, so an import
	// asks for a credential of the name it was authored against.
	MicrosoftOutlookCredentialType = "microsoftOutlookOAuth2Api"
)

// The resources and operations the node runs, by n8n's value strings.
const (
	OutlookResourceMessage       = "message"
	OutlookResourceDraft         = "draft"
	OutlookResourceFolder        = "folder"
	OutlookResourceFolderMessage = "folderMessage"

	OutlookOperationGet    = "get"
	OutlookOperationGetAll = "getAll"
	OutlookOperationUpdate = "update"
	OutlookOperationMove   = "move"
	OutlookOperationDelete = "delete"
	OutlookOperationReply  = "reply"
	OutlookOperationSend   = "send"
	OutlookOperationCreate = "create"
)

// outlookOperations are the operations each resource runs here. n8n's other
// resources (calendar, contact, event, message attachment) and operations
// (send and wait, the remaining draft and folder operations) are refused.
var outlookOperations = map[string]map[string]bool{
	OutlookResourceMessage: {
		OutlookOperationGet: true, OutlookOperationGetAll: true, OutlookOperationUpdate: true, OutlookOperationMove: true,
		OutlookOperationDelete: true, OutlookOperationReply: true, OutlookOperationSend: true,
	},
	OutlookResourceDraft:         {OutlookOperationCreate: true, OutlookOperationSend: true},
	OutlookResourceFolder:        {OutlookOperationGetAll: true},
	OutlookResourceFolderMessage: {OutlookOperationGetAll: true},
}

// MicrosoftOutlookSupports reports whether the node runs an operation of a
// resource. The importer asks it before mapping a node.
func MicrosoftOutlookSupports(resource, operation string) bool {
	return outlookOperations[resource][operation]
}

// OutlookMessageFields are the message properties Graph can be asked to
// $select, as n8n's "Select Included Fields" offers them.
var OutlookMessageFields = []string{
	"bccRecipients", "body", "bodyPreview", "categories", "ccRecipients", "changeKey", "conversationId",
	"createdDateTime", "flag", "from", "hasAttachments", "importance", "inferenceClassification",
	"internetMessageId", "isDeliveryReceiptRequested", "isDraft", "isRead", "isReadReceiptRequested",
	"lastModifiedDateTime", "parentFolderId", "receivedDateTime", "replyTo", "sender", "sentDateTime",
	"subject", "toRecipients", "webLink",
}

// outlookFolderFields are the folder properties folder Get Many can $select.
var outlookFolderFields = []string{
	"childFolderCount", "displayName", "isHidden", "parentFolderId", "totalItemCount", "unreadItemCount",
}

func outlookShown(resources []string, operations ...string) node.Visibility {
	conditions := make([]node.Condition, 0, 2)
	if len(resources) > 0 {
		values := make([]any, 0, len(resources))
		for _, resource := range resources {
			values = append(values, resource)
		}
		conditions = append(conditions, node.Condition{Key: "resource", Values: values})
	}
	if len(operations) > 0 {
		values := make([]any, 0, len(operations))
		for _, operation := range operations {
			values = append(values, operation)
		}
		conditions = append(conditions, node.Condition{Key: "operation", Values: values})
	}
	return node.Visibility{Show: conditions}
}

var (
	outlookMessageOnly       = []string{OutlookResourceMessage}
	outlookDraftOnly         = []string{OutlookResourceDraft}
	outlookFolderOnly        = []string{OutlookResourceFolder}
	outlookFolderMessageOnly = []string{OutlookResourceFolderMessage}
	outlookListedMessages    = []string{OutlookResourceMessage, OutlookResourceFolderMessage}
)

// outlookLocator is a resource locator for a mailbox item by its Graph ID.
// An imported "From list" value is an ID too, and runs as one.
func outlookLocator(key, label, noun string, withURL bool, shown node.Visibility, required bool) node.PropertyDefinition {
	modes := []node.PropertyMode{
		{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "AAMkAD…"},
	}
	if withURL {
		modes = append(modes, node.PropertyMode{
			Name: "url", Label: "By URL", Kind: node.PropertyString,
			Placeholder: "https://outlook.office365.com/mail/AAMkAD…",
			Pattern:     `^https://outlook\.office365\.com/mail/[A-Za-z0-9%]+`,
			PatternHint: "Use a folder link, https://outlook.office365.com/mail/…",
		})
	}
	return node.PropertyDefinition{
		Key: key, Label: label, Kind: node.PropertyResourceLocator, Required: required,
		Description:    "The " + noun + "'s ID, as Microsoft Graph gives it.",
		Modes:          modes,
		DisplayOptions: shown,
	}
}

func outlookImportance() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "importance", Label: "Importance", Kind: node.PropertyOptions, Default: "Normal",
		Options: []node.PropertyOption{{Label: "Low", Value: "Low"}, {Label: "Normal", Value: "Normal"}, {Label: "High", Value: "High"}},
	}
}

func outlookBodyType() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "bodyContentType", Label: "Message Type", Kind: node.PropertyOptions, Default: "html",
		Options: []node.PropertyOption{{Label: "HTML", Value: "html"}, {Label: "Text", Value: "Text"}},
	}
}

func outlookHeadersField() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "internetMessageHeaders", Label: "Custom Headers", Kind: node.PropertyFixedCollection,
		TypeOptions: &node.TypeOptions{MultipleValues: true},
		Description: "Headers whose names start with X- to add to a new message. Graph takes them only when a message is created.",
		Groups: []node.PropertyGroup{{
			Key: "headers", Label: "Header",
			Fields: []node.PropertyDefinition{
				{Key: "name", Label: "Name", Kind: node.PropertyString, Default: ""},
				{Key: "value", Label: "Value", Kind: node.PropertyString, Default: ""},
			},
		}},
	}
}

func outlookAttachmentsField() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "attachments", Label: "Attachments", Kind: node.PropertyFixedCollection,
		TypeOptions: &node.TypeOptions{MultipleValues: true},
		Description: fmt.Sprintf("Binary fields of the input item to attach. Graph takes attachments of up to %d MiB in all this way.", outlookMaxAttachmentBytes>>20),
		Groups: []node.PropertyGroup{{
			Key: "attachments", Label: "Attachment",
			Fields: []node.PropertyDefinition{
				{Key: "binaryPropertyName", Label: "Input Data Field Name", Kind: node.PropertyString, Default: ""},
			},
		}},
	}
}

func outlookRecipientField(key, label string) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: key, Label: label, Kind: node.PropertyString, Default: "",
		Description: "Email addresses, separated by commas.",
	}
}

func outlookCategoriesField() node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: "categories", Label: "Categories", Kind: node.PropertyString, Default: "",
		Description: "Category names, separated by commas, or an expression that gives a list.",
	}
}

// outlookMessageFields are the fields a new message, a reply to the sender
// or an update can set. update adds what only an existing message takes.
func outlookMessageWriteFields(kind string) []node.PropertyDefinition {
	fields := []node.PropertyDefinition{}
	if kind != "update" {
		fields = append(fields, outlookAttachmentsField())
	}
	fields = append(fields,
		outlookRecipientField("bccRecipients", "BCC Recipients"),
		outlookCategoriesField(),
		outlookRecipientField("ccRecipients", "CC Recipients"),
	)
	if kind != "update" {
		fields = append(fields, outlookHeadersField(), node.PropertyDefinition{
			Key: "from", Label: "From", Kind: node.PropertyString, Default: "",
			Description: "The mailbox the message is sent from; it must be one the signed-in account may send as.",
		})
	}
	if kind == "update" {
		fields = append(fields,
			outlookLocator("folderId", "Move to Folder", "folder", true, node.Visibility{}, false),
			node.PropertyDefinition{
				Key: "flag", Label: "Flag", Kind: node.PropertyOptions, Default: "notFlagged",
				Options: []node.PropertyOption{
					{Label: "Not Flagged", Value: "notFlagged"}, {Label: "Flagged", Value: "flagged"}, {Label: "Complete", Value: "complete"},
				},
				Description: "The follow-up flag's status.",
			},
			node.PropertyDefinition{Key: "isRead", Label: "Is Read", Kind: node.PropertyBoolean, Default: false},
		)
	}
	fields = append(fields, outlookImportance())
	if kind == "update" {
		fields = append(fields, node.PropertyDefinition{Key: "bodyContent", Label: "Message", Kind: node.PropertyString, Default: "",
			TypeOptions: &node.TypeOptions{Rows: 2}})
	}
	fields = append(fields,
		outlookBodyType(),
		node.PropertyDefinition{Key: "isReadReceiptRequested", Label: "Read Receipt Requested", Kind: node.PropertyBoolean, Default: false},
		outlookRecipientField("replyTo", "Reply To"),
	)
	fields = append(fields, outlookRecipientField("toRecipients", "To"))
	{
		fields = append(fields, node.PropertyDefinition{Key: "subject", Label: "Subject", Kind: node.PropertyString, Default: ""})
	}
	if kind != "update" {
		fields = append(fields, node.PropertyDefinition{
			Key: "saveToSentItems", Label: "Save To Sent Items", Kind: node.PropertyBoolean, Default: true,
		})
	}
	return fields
}

func outlookFilterFields() []node.PropertyDefinition {
	return []node.PropertyDefinition{
		{
			Key: "custom", Label: "Filter Query", Kind: node.PropertyString, Default: "",
			Description: "An OData $filter, such as isRead eq false, joined to the others with and.",
		},
		{Key: "hasAttachments", Label: "Has Attachments", Kind: node.PropertyBoolean, Default: false},
		{
			Key: "foldersToExclude", Label: "Folders to Exclude", Kind: node.PropertyString, Default: "",
			Description: "Folder IDs, separated by commas, or an expression that gives a list.",
		},
		{
			Key: "foldersToInclude", Label: "Folders to Include", Kind: node.PropertyString, Default: "",
			Description: "Folder IDs, separated by commas, or an expression that gives a list.",
		},
		{
			Key: "readStatus", Label: "Read Status", Kind: node.PropertyOptions, Default: "unread",
			Options: []node.PropertyOption{
				{Label: "Unread and read messages", Value: "both"},
				{Label: "Unread messages only", Value: "unread"},
				{Label: "Read messages only", Value: "read"},
			},
		},
		{Key: "receivedAfter", Label: "Received After", Kind: node.PropertyDateTime, Default: ""},
		{Key: "receivedBefore", Label: "Received Before", Kind: node.PropertyDateTime, Default: ""},
		{Key: "sender", Label: "Sender", Kind: node.PropertyString, Default: "", Description: "The sender's address or name."},
	}
}

func microsoftOutlookNode() node.Definition {
	byMessage := []string{OutlookOperationGet, OutlookOperationUpdate, OutlookOperationMove, OutlookOperationDelete, OutlookOperationReply}
	listedOutput := outlookShown(outlookListedMessages, OutlookOperationGet, OutlookOperationGetAll)
	options := make([]node.PropertyOption, 0, len(OutlookMessageFields))
	for _, field := range OutlookMessageFields {
		options = append(options, node.PropertyOption{Label: field, Value: field})
	}
	folderOptions := make([]node.PropertyOption, 0, len(outlookFolderFields))
	for _, field := range outlookFolderFields {
		folderOptions = append(folderOptions, node.PropertyOption{Label: field, Value: field})
	}
	return node.Definition{
		Type:        MicrosoftOutlookNodeType,
		Version:     workflow.V(1),
		DisplayName: "Microsoft Outlook",
		Description: "Gets, lists, sends, replies to, updates, moves and deletes Outlook mail, creates and sends drafts and lists mail folders, " +
			"through Microsoft Graph with an Outlook OAuth2 credential. Calendars, contacts and events are not in this node.",
		Category:    "Communication",
		Group:       []node.NodeGroup{node.GroupOutput},
		Icon:        &node.NodeIcon{Light: "builtin:inbox"},
		IconColor:   "#0078d4",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: MicrosoftOutlookCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: OutlookResourceMessage,
				Options: []node.PropertyOption{
					{Label: "Message", Value: OutlookResourceMessage},
					{Label: "Draft", Value: OutlookResourceDraft},
					{Label: "Folder", Value: OutlookResourceFolder},
					{Label: "Folder Message", Value: OutlookResourceFolderMessage},
				},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: OutlookOperationSend,
				Description: "Message: get, getAll, update, move, delete, reply, send. Draft: create, send. Folder and Folder Message: getAll.",
				Options: []node.PropertyOption{
					{Label: "Create", Value: OutlookOperationCreate},
					{Label: "Delete", Value: OutlookOperationDelete},
					{Label: "Get", Value: OutlookOperationGet},
					{Label: "Get Many", Value: OutlookOperationGetAll},
					{Label: "Move", Value: OutlookOperationMove},
					{Label: "Reply", Value: OutlookOperationReply},
					{Label: "Send", Value: OutlookOperationSend},
					{Label: "Update", Value: OutlookOperationUpdate},
				},
			},
			outlookLocator("messageId", "Message", "message", false, outlookShown(outlookMessageOnly, byMessage...), true),
			outlookLocator("draftId", "Draft", "draft", false, outlookShown(outlookDraftOnly, OutlookOperationSend), true),
			outlookLocator("folderId", "Folder", "folder", true, node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{OutlookResourceMessage, OutlookResourceFolderMessage}},
				{Key: "operation", Values: []any{OutlookOperationMove, OutlookOperationGetAll}},
			}}, false),
			{
				Key: "toRecipients", Label: "To", Kind: node.PropertyString, Required: true, Default: "",
				Description:    "Email addresses, separated by commas.",
				DisplayOptions: outlookShown(outlookMessageOnly, OutlookOperationSend),
			},
			{
				Key: "subject", Label: "Subject", Kind: node.PropertyString, Default: "",
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "resource", Values: []any{OutlookResourceMessage, OutlookResourceDraft}},
					{Key: "operation", Values: []any{OutlookOperationSend, OutlookOperationCreate}},
				}},
			},
			{
				Key: "bodyContent", Label: "Message", Kind: node.PropertyString, Default: "", TypeOptions: &node.TypeOptions{Rows: 2},
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "resource", Values: []any{OutlookResourceMessage, OutlookResourceDraft}},
					{Key: "operation", Values: []any{OutlookOperationSend, OutlookOperationCreate}},
				}},
			},
			{
				Key: "replyToSenderOnly", Label: "Reply to Sender Only", Kind: node.PropertyBoolean, Default: false,
				Description:    "Answer the sender alone. Off answers everyone the message went to.",
				DisplayOptions: outlookShown(outlookMessageOnly, OutlookOperationReply),
			},
			{
				Key: "message", Label: "Message", Kind: node.PropertyString, Default: "", TypeOptions: &node.TypeOptions{Rows: 2},
				DisplayOptions: outlookShown(outlookMessageOnly, OutlookOperationReply),
			},
			{
				Key: "to", Label: "To", Kind: node.PropertyString, Default: "",
				Description:    "Addresses, separated by commas, that replace the draft's recipients before it is sent. Empty sends it to the recipients it has.",
				DisplayOptions: outlookShown(outlookDraftOnly, OutlookOperationSend),
			},
			{
				Key: "additionalFields", Label: "Additional Fields", Kind: node.PropertyCollection,
				Description: "Send and draft create take every field but Subject and To, which they have as their own parameters; " +
					"a reply to the sender takes every field but Save To Sent Items, and a reply to everyone takes none.",
				Fields: outlookMessageWriteFields("send"),
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "resource", Values: []any{OutlookResourceMessage, OutlookResourceDraft}},
					{Key: "operation", Values: []any{OutlookOperationSend, OutlookOperationReply, OutlookOperationCreate}},
				}},
			},
			{
				Key: "updateFields", Label: "Update Fields", Kind: node.PropertyCollection,
				Fields:         outlookMessageWriteFields("update"),
				DisplayOptions: outlookShown(outlookMessageOnly, OutlookOperationUpdate),
			},
			{
				Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
				Description:    fmt.Sprintf("Follow every page, up to %d results.", outlookMaxPages*outlookPageSize),
				DisplayOptions: outlookShown(nil, OutlookOperationGetAll),
			},
			{
				Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: float64(100),
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "operation", Values: []any{OutlookOperationGetAll}},
					{Key: "returnAll", Values: []any{false}},
				}},
			},
			{
				Key: "output", Label: "Output", Kind: node.PropertyOptions, Default: "simple",
				Options: []node.PropertyOption{
					{Label: "Simplified", Value: "simple"}, {Label: "Raw", Value: "raw"}, {Label: "Select Included Fields", Value: "fields"},
				},
				DisplayOptions: listedOutput,
			},
			{
				Key: "fields", Label: "Fields", Kind: node.PropertyMultiOptions, Options: options,
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "resource", Values: []any{OutlookResourceMessage, OutlookResourceFolderMessage}},
					{Key: "output", Values: []any{"fields"}},
				}},
			},
			{
				Key: "filtersUI", Label: "Filters", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: false},
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Values",
					Fields: []node.PropertyDefinition{
						{
							Key: "filterBy", Label: "Filter By", Kind: node.PropertyOptions, Default: "filters",
							Options: []node.PropertyOption{{Label: "Filters", Value: "filters"}, {Label: "Search", Value: "search"}},
						},
						{
							Key: "search", Label: "Search", Kind: node.PropertyString, Default: "",
							Description: "Words to find in the sender, subject and body; a property prefix such as subject: narrows it. A double quote is not allowed.",
						},
						{Key: "filters", Label: "Filters", Kind: node.PropertyCollection, Fields: outlookFilterFields()},
					},
				}},
				DisplayOptions: outlookShown(outlookListedMessages, OutlookOperationGetAll),
			},
			{
				Key: "filters", Label: "Filters", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{{
					Key: "filter", Label: "Filter Query", Kind: node.PropertyString, Default: "",
					Description: "An OData $filter on the folders, such as displayName eq 'Invoices'.",
				}},
				DisplayOptions: outlookShown(outlookFolderOnly, OutlookOperationGetAll),
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Description: "Get and Get Many take the attachment options, Reply takes Save as Draft, and folder Get Many takes Fields and Parent Folder.",
				Fields: []node.PropertyDefinition{
					{
						Key: "downloadAttachments", Label: "Download Attachments", Kind: node.PropertyBoolean, Default: false,
						Description: "Store each message's file attachments as binary fields of its item.",
					},
					{
						Key: "attachmentsPrefix", Label: "Attachments Prefix", Kind: node.PropertyString, Default: "attachment_",
						Description: "The binary fields are named this and a number from 0.",
					},
					{
						Key: "saveAsDraft", Label: "Save as Draft", Kind: node.PropertyBoolean, Default: false,
						Description: "Keep the reply as a draft instead of sending it.",
					},
					{Key: "fields", Label: "Folder Fields", Kind: node.PropertyMultiOptions, Options: folderOptions},
					outlookLocator("folderId", "Parent Folder", "parent folder", true, node.Visibility{}, false),
				},
				DisplayOptions: node.Visibility{Show: []node.Condition{
					{Key: "operation", Values: []any{OutlookOperationGet, OutlookOperationGetAll, OutlookOperationReply}},
				}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     MicrosoftOutlookExecutorID,
		Validate:       validateMicrosoftOutlook,
	}
}

// outlookLiteral reads a selector as fixed text, with fallback for an absent
// or empty one; literal is false for an expression.
func outlookLiteral(parameters map[string]any, key, fallback string) (string, bool) {
	raw, present := parameters[key]
	if !present || raw == nil {
		return fallback, true
	}
	text, isText := raw.(string)
	if !isText {
		return "", false
	}
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "=") || strings.Contains(text, "{{") {
		return "", false
	}
	if text == "" {
		return fallback, true
	}
	return text, true
}

func validateMicrosoftOutlook(n workflow.Node) error {
	resource, resourceLiteral := outlookLiteral(n.Parameters, "resource", OutlookResourceMessage)
	if resourceLiteral && outlookOperations[resource] == nil {
		return fmt.Errorf("resource %q is not supported: this node works on messages, drafts, folders and folder messages", resource)
	}
	operation, operationLiteral := outlookLiteral(n.Parameters, "operation", OutlookOperationSend)
	if resourceLiteral && operationLiteral && !MicrosoftOutlookSupports(resource, operation) {
		return fmt.Errorf("operation %q of resource %q is not supported", operation, resource)
	}
	return nil
}
