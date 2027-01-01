package nodes

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Notion node. It reads and writes the pages, databases and blocks a
// Notion internal integration was shared with, through Notion's public REST
// API (https://api.notion.com/v1), signed with the integration's secret.
//
// Parameter names, option values and collection shapes are those of n8n's
// Notion node at version 2 (2.0 to 2.2), so an imported workflow runs with its
// parameters as they were written. The requests themselves are made at a
// pinned API version, NotionAPIVersion, newer than the one n8n speaks: the
// node reads a database ID as n8n does and resolves it to the database's data
// source, which that version queries.
const (
	NotionExecutorID = "core.notion"
	NotionNodeType   = "kilasflow.notion"
	// NotionCredentialType is n8n's credential name, so an import asks for a
	// credential of the name it was authored against.
	NotionCredentialType = "notionApi"
	// NotionAPIVersion is the Notion-Version every request of the node sends.
	// It replaces the credential's default (2022-02-22, which the HTTP
	// Request node keeps for imported raw calls). 2026-03-11 is the version
	// Notion's own reference is written against; 2026-12-01 is newer but
	// returns only the title property from a query unless every property is
	// named, which would empty the simplified output.
	NotionAPIVersion = "2026-03-11"
)

// The resources and operations the node runs, by n8n's value strings.
const (
	NotionResourceBlock        = "block"
	NotionResourceDatabase     = "database"
	NotionResourceDatabasePage = "databasePage"
	NotionResourcePage         = "page"

	NotionOperationAppend  = "append"
	NotionOperationArchive = "archive"
	NotionOperationCreate  = "create"
	NotionOperationGet     = "get"
	NotionOperationGetAll  = "getAll"
	NotionOperationSearch  = "search"
	NotionOperationUpdate  = "update"
)

// notionOperations are the operations each resource runs here. n8n's user
// resource is refused.
var notionOperations = map[string]map[string]bool{
	NotionResourceBlock:        {NotionOperationAppend: true, NotionOperationGetAll: true},
	NotionResourceDatabase:     {NotionOperationGet: true, NotionOperationGetAll: true, NotionOperationSearch: true},
	NotionResourceDatabasePage: {NotionOperationCreate: true, NotionOperationGet: true, NotionOperationGetAll: true, NotionOperationUpdate: true},
	NotionResourcePage:         {NotionOperationCreate: true, NotionOperationGet: true, NotionOperationArchive: true, NotionOperationSearch: true},
}

// notionDefaultOperation is the operation each resource starts on in n8n's
// version 2 editor, and so the one an export that names none means.
var notionDefaultOperation = map[string]string{
	NotionResourceBlock:        NotionOperationAppend,
	NotionResourceDatabase:     NotionOperationGetAll,
	NotionResourceDatabasePage: NotionOperationCreate,
	NotionResourcePage:         NotionOperationCreate,
}

// NotionDefaultResource is the resource a node that names none works on.
const NotionDefaultResource = NotionResourcePage

// NotionSupports reports whether the node runs an operation of a resource.
// The importer asks it before mapping a node.
func NotionSupports(resource, operation string) bool {
	return notionOperations[resource][operation]
}

// NotionDefaultOperation is the operation a resource runs when the node names
// none.
func NotionDefaultOperation(resource string) string {
	return notionDefaultOperation[resource]
}

// NotionWritableTypes are the property types a create or update writes, and
// NotionFilterTypes the ones a manual filter compares. The importer reads both.
var (
	NotionWritableTypes = map[string]bool{
		"title": true, "rich_text": true, "number": true, "select": true, "multi_select": true, "status": true,
		"date": true, "checkbox": true, "url": true, "email": true, "phone_number": true, "people": true,
		"relation": true, "files": true,
	}
	NotionFilterTypes = map[string]bool{
		"title": true, "rich_text": true, "number": true, "select": true, "multi_select": true, "status": true,
		"date": true, "created_time": true, "last_edited_time": true, "checkbox": true, "url": true, "email": true,
		"phone_number": true, "people": true, "created_by": true, "last_edited_by": true, "relation": true, "files": true,
	}
	// NotionBlockTypes are the text blocks Append, and a new page's content,
	// write.
	NotionBlockTypes = map[string]bool{
		"paragraph": true, "heading_1": true, "heading_2": true, "heading_3": true, "bulleted_list_item": true,
		"numbered_list_item": true, "to_do": true, "toggle": true, "quote": true,
	}
)

func notionShown(resources []string, operations ...string) node.Visibility {
	return outlookShown(resources, operations...)
}

func notionLocator(key, label, description string, shown node.Visibility) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: key, Label: label, Kind: node.PropertyResourceLocator, Required: true,
		Description: description,
		Modes: []node.PropertyMode{
			{Name: "url", Label: "By URL", Kind: node.PropertyString, Placeholder: "https://www.notion.so/…"},
			{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "ab1545b247fb49fa8ae5d2b3a1b2c3d4"},
		},
		DisplayOptions: shown,
	}
}

// notionTypeShown shows a field of a property row only for the property type
// its key ends in: "Status|select" shows the select value.
func notionTypeShown(types ...string) node.Visibility {
	values := make([]any, 0, len(types))
	for _, kind := range types {
		values = append(values, "|"+kind)
	}
	return node.Visibility{Show: []node.Condition{{Key: "key", Operator: property.OperatorEndsWith, Values: values}}}
}

// notionRichTextFields are the fields that write text: plain text, or a list
// of formatted text runs.
func notionRichTextFields(shown node.Visibility) []node.PropertyDefinition {
	withRich := func(rich bool) node.Visibility {
		conditions := append([]node.Condition{}, shown.Show...)
		return node.Visibility{Show: append(conditions, node.Condition{Key: "richText", Values: []any{rich}})}
	}
	return []node.PropertyDefinition{
		{Key: "richText", Label: "Rich text", Kind: node.PropertyBoolean, Default: false, DisplayOptions: shown},
		{Key: "textContent", Label: "Text", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 3}, Default: "", DisplayOptions: withRich(false)},
		{
			Key: "text", Label: "Text", Kind: node.PropertyFixedCollection,
			TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add text"},
			Groups: []node.PropertyGroup{{
				Key: "text", Label: "Text",
				Fields: []node.PropertyDefinition{
					{Key: "textType", Label: "Type", Kind: node.PropertyOptions, Default: "text",
						Options: []node.PropertyOption{{Label: "Text", Value: "text"}}},
					{Key: "text", Label: "Text", Kind: node.PropertyString, Default: ""},
					{Key: "isLink", Label: "Is link", Kind: node.PropertyBoolean, Default: false},
					{Key: "textLink", Label: "Text link", Kind: node.PropertyString, Default: "",
						DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "isLink", Values: []any{true}}}}},
					{
						Key: "annotationUi", Label: "Annotations", Kind: node.PropertyCollection,
						Fields: []node.PropertyDefinition{
							{Key: "bold", Label: "Bold", Kind: node.PropertyBoolean, Default: false},
							{Key: "italic", Label: "Italic", Kind: node.PropertyBoolean, Default: false},
							{Key: "strikethrough", Label: "Strikethrough", Kind: node.PropertyBoolean, Default: false},
							{Key: "underline", Label: "Underline", Kind: node.PropertyBoolean, Default: false},
							{Key: "code", Label: "Code", Kind: node.PropertyBoolean, Default: false},
							{Key: "color", Label: "Color", Kind: node.PropertyString, Default: "default"},
						},
					},
				},
			}},
			DisplayOptions: withRich(true),
		},
	}
}

func notionBlockUi(shown node.Visibility) node.PropertyDefinition {
	options := make([]node.PropertyOption, 0, len(NotionBlockTypes))
	for _, kind := range []string{"bulleted_list_item", "heading_1", "heading_2", "heading_3", "numbered_list_item", "paragraph", "quote", "to_do", "toggle"} {
		options = append(options, node.PropertyOption{Label: plainLabel(kind), Value: kind})
	}
	fields := []node.PropertyDefinition{{Key: "type", Label: "Type", Kind: node.PropertyOptions, Default: "paragraph", Options: options}}
	fields = append(fields, notionRichTextFields(node.Visibility{})...)
	fields = append(fields, node.PropertyDefinition{
		Key: "checked", Label: "Checked", Kind: node.PropertyBoolean, Default: false,
		DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "type", Values: []any{"to_do"}}}},
	})
	return node.PropertyDefinition{
		Key: "blockUi", Label: "Blocks", Kind: node.PropertyFixedCollection,
		Description:    "The text blocks to add, in order.",
		TypeOptions:    &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add block"},
		Groups:         []node.PropertyGroup{{Key: "blockValues", Label: "Block", Fields: fields}},
		DisplayOptions: shown,
	}
}

func notionPropertiesUi() node.PropertyDefinition {
	fields := []node.PropertyDefinition{
		{Key: "key", Label: "Key", Kind: node.PropertyString, Default: "",
			Description: "The property's name and type, as Name|type: Status|select, Due|date."},
		{Key: "title", Label: "Title", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("title")},
	}
	fields = append(fields, notionRichTextFields(notionTypeShown("rich_text"))...)
	fields = append(fields,
		node.PropertyDefinition{Key: "numberValue", Label: "Number", Kind: node.PropertyNumber, Default: 0, DisplayOptions: notionTypeShown("number")},
		node.PropertyDefinition{Key: "selectValue", Label: "Option name", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("select")},
		node.PropertyDefinition{Key: "multiSelectValue", Label: "Option names", Kind: node.PropertyString, Default: "",
			Description: "Option names, separated by commas, or a list.", DisplayOptions: notionTypeShown("multi_select")},
		node.PropertyDefinition{Key: "statusValue", Label: "Status name", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("status")},
		node.PropertyDefinition{Key: "range", Label: "Range", Kind: node.PropertyBoolean, Default: false, DisplayOptions: notionTypeShown("date")},
		node.PropertyDefinition{Key: "includeTime", Label: "Include time", Kind: node.PropertyBoolean, Default: true, DisplayOptions: notionTypeShown("date")},
		node.PropertyDefinition{Key: "date", Label: "Date", Kind: node.PropertyDateTime, Default: "", DisplayOptions: notionTypeShown("date")},
		node.PropertyDefinition{Key: "dateStart", Label: "Date start", Kind: node.PropertyDateTime, Default: "", DisplayOptions: notionTypeShown("date")},
		node.PropertyDefinition{Key: "dateEnd", Label: "Date end", Kind: node.PropertyDateTime, Default: "", DisplayOptions: notionTypeShown("date")},
		node.PropertyDefinition{Key: "timezone", Label: "Timezone", Kind: node.PropertyString, Default: "default",
			Description: "An IANA time zone such as Asia/Jakarta, or default for none.", DisplayOptions: notionTypeShown("date")},
		node.PropertyDefinition{Key: "checkboxValue", Label: "Checked", Kind: node.PropertyBoolean, Default: false, DisplayOptions: notionTypeShown("checkbox")},
		node.PropertyDefinition{Key: "urlValue", Label: "URL", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("url")},
		node.PropertyDefinition{Key: "emailValue", Label: "Email", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("email")},
		node.PropertyDefinition{Key: "phoneValue", Label: "Phone number", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("phone_number")},
		node.PropertyDefinition{Key: "peopleValue", Label: "User IDs", Kind: node.PropertyString, Default: "",
			Description: "Notion user IDs, separated by commas, or a list.", DisplayOptions: notionTypeShown("people")},
		node.PropertyDefinition{Key: "relationValue", Label: "Related page IDs", Kind: node.PropertyString, Default: "",
			Description: "Page IDs or URLs, separated by commas, or a list.", DisplayOptions: notionTypeShown("relation")},
		node.PropertyDefinition{
			Key: "fileUrls", Label: "File URLs", Kind: node.PropertyFixedCollection,
			TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add file"},
			Groups: []node.PropertyGroup{{Key: "fileUrl", Label: "File", Fields: []node.PropertyDefinition{
				{Key: "name", Label: "Name", Kind: node.PropertyString, Default: ""},
				{Key: "url", Label: "URL", Kind: node.PropertyString, Default: ""},
			}}},
			DisplayOptions: notionTypeShown("files"),
		},
	)
	return node.PropertyDefinition{
		Key: "propertiesUi", Label: "Properties", Kind: node.PropertyFixedCollection,
		TypeOptions:    &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add property"},
		Groups:         []node.PropertyGroup{{Key: "propertyValues", Label: "Property", Fields: fields}},
		DisplayOptions: notionShown([]string{NotionResourceDatabasePage}, NotionOperationCreate, NotionOperationUpdate),
	}
}

func notionFilters() node.PropertyDefinition {
	conditions := make([]node.PropertyOption, 0, len(notionConditionsAll))
	for _, condition := range notionConditionsAll {
		conditions = append(conditions, node.PropertyOption{Label: plainLabel(condition), Value: condition})
	}
	return node.PropertyDefinition{
		Key: "filters", Label: "Filters", Kind: node.PropertyFixedCollection,
		TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add condition"},
		Groups: []node.PropertyGroup{{Key: "conditions", Label: "Condition", Fields: []node.PropertyDefinition{
			{Key: "key", Label: "Property", Kind: node.PropertyString, Default: "",
				Description: "The property's name and type, as Name|type: Status|select."},
			{Key: "condition", Label: "Condition", Kind: node.PropertyOptions, Default: "equals", Options: conditions},
			{Key: "titleValue", Label: "Title", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("title")},
			{Key: "richTextValue", Label: "Text", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("rich_text")},
			{Key: "numberValue", Label: "Number", Kind: node.PropertyNumber, Default: 0, DisplayOptions: notionTypeShown("number")},
			{Key: "checkboxValue", Label: "Checked", Kind: node.PropertyBoolean, Default: false, DisplayOptions: notionTypeShown("checkbox")},
			{Key: "selectValue", Label: "Option name", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("select")},
			{Key: "multiSelectValue", Label: "Option name", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("multi_select")},
			{Key: "statusValue", Label: "Status name", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("status")},
			{Key: "date", Label: "Date", Kind: node.PropertyDateTime, Default: "", DisplayOptions: notionTypeShown("date", "created_time", "last_edited_time")},
			{Key: "urlValue", Label: "URL", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("url")},
			{Key: "emailValue", Label: "Email", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("email")},
			{Key: "phoneNumberValue", Label: "Phone number", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("phone_number")},
			{Key: "peopleValue", Label: "User ID", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("people")},
			{Key: "createdByValue", Label: "User ID", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("created_by")},
			{Key: "lastEditedByValue", Label: "User ID", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("last_edited_by")},
			{Key: "relationValue", Label: "Page ID", Kind: node.PropertyString, Default: "", DisplayOptions: notionTypeShown("relation")},
		}}},
		DisplayOptions: node.Visibility{Show: []node.Condition{
			{Key: "resource", Values: []any{NotionResourceDatabasePage}},
			{Key: "operation", Values: []any{NotionOperationGetAll}},
			{Key: "filterType", Values: []any{"manual"}},
		}},
	}
}

func notionNode() node.Definition {
	blocks := []string{NotionResourceBlock}
	databasePages := []string{NotionResourceDatabasePage}
	listing := notionShown(nil, NotionOperationGetAll, NotionOperationSearch)
	getAllPages := notionShown(databasePages, NotionOperationGetAll)
	parameters := []node.PropertyDefinition{
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: NotionDefaultResource,
			Options: []node.PropertyOption{
				{Label: "Block", Value: NotionResourceBlock},
				{Label: "Database", Value: NotionResourceDatabase},
				{Label: "Database page", Value: NotionResourceDatabasePage},
				{Label: "Page", Value: NotionResourcePage},
			},
		},
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: NotionOperationCreate,
			Options: offeredBy(operationLists(notionOperations), []node.PropertyOption{
				{Label: "Append after", Value: NotionOperationAppend},
				{Label: "Archive", Value: NotionOperationArchive},
				{Label: "Create", Value: NotionOperationCreate},
				{Label: "Get", Value: NotionOperationGet},
				{Label: "Get many", Value: NotionOperationGetAll},
				{Label: "Search", Value: NotionOperationSearch},
				{Label: "Update", Value: NotionOperationUpdate},
			}),
		},
		notionLocator("blockId", "Block", "The block or page whose children are read or added to: its ID, or a link to it (a link to a block names it after the #).", notionShown(blocks)),
		notionLocator("databaseId", "Database", "The database: its ID, a link to it, or the ID of one of its data sources.",
			// A page of a database is read by its own ID.
			node.Visibility{ShowAny: [][]node.Condition{
				{{Key: "resource", Values: []any{NotionResourceDatabase}}, {Key: "operation", Values: []any{NotionOperationGet}}},
				{{Key: "resource", Values: []any{NotionResourceDatabasePage}}, {Key: "operation", Values: []any{NotionOperationCreate, NotionOperationGetAll}}},
			}}),
		notionLocator("pageId", "Page", "The page: its ID or a link to it. For Page Create, the parent page the new page goes under.",
			// A new page of a database goes into the database, under no page.
			node.Visibility{ShowAny: [][]node.Condition{
				{{Key: "resource", Values: []any{NotionResourceDatabasePage}}, {Key: "operation", Values: []any{NotionOperationGet, NotionOperationUpdate}}},
				{{Key: "resource", Values: []any{NotionResourcePage}}, {Key: "operation", Values: []any{NotionOperationGet, NotionOperationCreate, NotionOperationArchive}}},
			}}),
		{
			Key: "title", Label: "Title", Kind: node.PropertyString, Default: "",
			Description:    "The new page's title. For a database page it fills the database's title property.",
			DisplayOptions: notionShown([]string{NotionResourcePage, NotionResourceDatabasePage}, NotionOperationCreate),
		},
		{
			Key: "text", Label: "Search text", Kind: node.PropertyString, Default: "",
			Description:    "Matched against titles. Empty lists everything shared with the integration.",
			DisplayOptions: notionShown([]string{NotionResourceDatabase, NotionResourcePage}, NotionOperationSearch),
		},
		{
			Key: "simple", Label: "Simplify", Kind: node.PropertyBoolean, Default: true,
			Description: "Output each page as its ID, name, URL and plain property values (property_<name>), instead of Notion's whole answer.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{NotionResourceDatabase, NotionResourceDatabasePage, NotionResourcePage}},
			}},
		},
		{
			Key: "propertyValues", Label: "Property values", Kind: node.PropertyOptions, Default: "plain",
			Options: []node.PropertyOption{{Label: "Plain", Value: "plain"}, {Label: "With details", Value: notionValuesDetailed}},
			Description: "How dates and people come. Plain: a date is its start, or start and end when it has both, and a person is their ID. " +
				"With details: a date is always start, end and time_zone, a person is their email address, and Created by is a name.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{NotionResourceDatabasePage, NotionResourcePage}}, {Key: "simple", Values: []any{true}},
			}},
		},
		notionPropertiesUi(),
		notionBlockUi(node.Visibility{Show: []node.Condition{
			{Key: "operation", Values: []any{NotionOperationAppend, NotionOperationCreate}},
			{Key: "resource", Values: []any{NotionResourceBlock, NotionResourceDatabasePage, NotionResourcePage}},
		}}),
		{
			Key: "fetchNestedBlocks", Label: "Also fetch nested blocks", Kind: node.PropertyBoolean, Default: false,
			Description: fmt.Sprintf("Read the children of each block too, down to %d levels, each right after its parent "+
				"with the parent's ID in parent_id. The limit counts nested blocks too.", notionMaxDepth),
			DisplayOptions: notionShown(blocks, NotionOperationGetAll),
		},
		{
			Key: "simplifyOutput", Label: "Simplify output", Kind: node.PropertyBoolean, Default: false,
			Description: "Output each block without its created and edited times and creator, with root_id (the block asked for) " +
				"and its text as plain content: a child page's or database's title, or the block's text joined. A block " +
				"whose text was in n8n's old text field loses its type object; one with rich_text keeps it beside content.",
			DisplayOptions: notionShown(blocks, NotionOperationGetAll),
		},
		{
			Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
			Description:    fmt.Sprintf("Read every result, %d to a request, up to %d, instead of stopping at the limit.", notionPageSize, notionMaxResults),
			DisplayOptions: listing,
		},
		{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: notionDefaultLimit,
			Description: "The most to return.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "operation", Values: []any{NotionOperationGetAll, NotionOperationSearch}},
				{Key: "returnAll", Values: []any{false}},
			}},
		},
		{
			Key: "filterType", Label: "Filter", Kind: node.PropertyOptions, Default: "none",
			Options: []node.PropertyOption{
				{Label: "None", Value: "none"},
				{Label: "Build manually", Value: "manual"},
				{Label: "JSON", Value: "json"},
			},
			DisplayOptions: getAllPages,
		},
		{
			Key: "matchType", Label: "Must match", Kind: node.PropertyOptions, Default: "anyFilter",
			Options: []node.PropertyOption{
				{Label: "Any filter", Value: "anyFilter"},
				{Label: "All filters", Value: "allFilters"},
			},
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{NotionResourceDatabasePage}},
				{Key: "operation", Values: []any{NotionOperationGetAll}},
				{Key: "filterType", Values: []any{"manual"}},
			}},
		},
		notionFilters(),
		{
			Key: "filterJson", Label: "Filters (JSON)", Kind: node.PropertyJSON, Default: "",
			Description: "A Notion database filter object, such as {\"property\": \"Done\", \"checkbox\": {\"equals\": true}}.",
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "resource", Values: []any{NotionResourceDatabasePage}},
				{Key: "operation", Values: []any{NotionOperationGetAll}},
				{Key: "filterType", Values: []any{"json"}},
			}},
		},
		{
			Key: "options", Label: "Options", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{Key: "iconType", Label: "Icon type", Kind: node.PropertyOptions, Default: "emoji",
					Options:     []node.PropertyOption{{Label: "Emoji", Value: "emoji"}, {Label: "File", Value: "file"}},
					Description: "Create and update only."},
				{Key: "icon", Label: "Icon", Kind: node.PropertyString, Default: "",
					Description: "An emoji, or the https link of an image when Icon type is File. Create and update only."},
				{Key: "archive", Label: "Move to trash", Kind: node.PropertyBoolean, Default: false,
					Description: "Database page update only: move the page to the trash."},
				{
					Key: "sort", Label: "Sort", Kind: node.PropertyFixedCollection,
					TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add sort"},
					Groups: []node.PropertyGroup{{Key: "sortValue", Label: "Sort", Fields: []node.PropertyDefinition{
						{Key: "timestamp", Label: "Timestamp", Kind: node.PropertyBoolean, Default: false,
							Description: "Sort by when pages were created or edited rather than by a property."},
						{Key: "key", Label: "Property", Kind: node.PropertyString, Default: "",
							Description: "Name|type, or created_time or last_edited_time with Timestamp on. Search sorts by last_edited_time only."},
						{Key: "direction", Label: "Direction", Kind: node.PropertyOptions, Default: "descending",
							Options: []node.PropertyOption{{Label: "Ascending", Value: "ascending"}, {Label: "Descending", Value: "descending"}}},
					}}},
					Description: "Database page Get many and Search only.",
				},
				{
					Key: "filter", Label: "Filter", Kind: node.PropertyFixedCollection,
					Groups: []node.PropertyGroup{{Key: "filters", Label: "Filter", Fields: []node.PropertyDefinition{
						{Key: "property", Label: "Property", Kind: node.PropertyOptions, Default: "object",
							Options: []node.PropertyOption{{Label: "Object", Value: "object"}}},
						{Key: "value", Label: "Value", Kind: node.PropertyOptions, Default: "page",
							Options: []node.PropertyOption{{Label: "Database", Value: "database"}, {Label: "Page", Value: "page"}}},
					}}},
					Description: "Page Search only: keep pages or databases.",
				},
				{Key: "downloadFiles", Label: "Download files", Kind: node.PropertyBoolean, Default: false,
					Description: "Not supported here; it must stay off."},
			},
			DisplayOptions: node.Visibility{Show: []node.Condition{
				{Key: "operation", Values: []any{NotionOperationCreate, NotionOperationUpdate, NotionOperationGetAll, NotionOperationSearch}},
				{Key: "resource", Values: []any{NotionResourceDatabasePage, NotionResourcePage, NotionResourceDatabase}},
			}},
		},
	}
	return node.Definition{
		Type:        NotionNodeType,
		Version:     workflow.V(1),
		DisplayName: "Notion",
		Description: "Creates, reads, queries and updates database pages, creates, reads, searches and trashes pages, " +
			"reads and searches databases, and reads and appends blocks, through Notion's API with an internal integration's secret.",
		Category:       "Productivity",
		Group:          []node.NodeGroup{node.GroupOutput},
		Icon:           &node.NodeIcon{Light: "builtin:notebook-text"},
		IconColor:      "#000000",
		Subtitle:       "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:         mainInput(),
		Outputs:        mainOutput(),
		Credentials:    []node.CredentialRequirement{{Type: NotionCredentialType, Required: true}},
		Parameters:     parameters,
		SharedSettings: sharedSettings(),
		ExecutorID:     NotionExecutorID,
		Validate:       validateNotion,
	}
}

func validateNotion(n workflow.Node) error {
	resource, resourceLiteral := outlookLiteral(n.Parameters, "resource", NotionDefaultResource)
	if resourceLiteral && notionOperations[resource] == nil {
		return fmt.Errorf("resource %q is not supported: this node works on blocks, databases, database pages and pages", resource)
	}
	operation, operationLiteral := outlookLiteral(n.Parameters, "operation", notionDefaultOperation[resource])
	if resourceLiteral && operationLiteral && !NotionSupports(resource, operation) {
		return fmt.Errorf("operation %q of resource %q is not supported", operation, resource)
	}
	if filterType, literal := outlookLiteral(n.Parameters, "filterType", "none"); literal {
		switch filterType {
		case "none", "manual", "json":
		default:
			return fmt.Errorf("filter type %q is not one of none, manual or json", filterType)
		}
	}
	return nil
}
