package nodes

import (
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
)

// googleDriveOperations are the operations the editor offers for each
// resource. The executor also runs a file operation on a folder, as documents
// saved before the list was split by resource may ask.
var googleDriveOperations = map[string][]string{
	"file":       {"search", "download", "upload", "createFromText", "copy", "move", "share", "update", "deleteFile", "delete"},
	"folder":     {"search", "create", "share", "deleteFolder", "delete"},
	"fileFolder": {"search"},
	"drive":      {"list", "get", "create", "update", "deleteDrive"},
}

// googleDriveParameters are the action node's settings, each shown for the
// operations that read it.
func googleDriveParameters() []node.PropertyDefinition {
	on := func(operations ...any) node.Visibility {
		return node.Visibility{Show: []node.Condition{{Key: "operation", Values: operations}}}
	}
	with := func(visibility node.Visibility, condition node.Condition) node.Visibility {
		visibility.Show = append(visibility.Show, condition)
		return visibility
	}
	without := func(visibility node.Visibility, resources ...any) node.Visibility {
		visibility.Hide = append(visibility.Hide, node.Condition{Key: "resource", Values: resources})
		return visibility
	}
	return []node.PropertyDefinition{
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "file",
			Options: []node.PropertyOption{
				{Label: "File", Value: "file"},
				{Label: "Folder", Value: "folder"},
				{Label: "File or Folder", Value: "fileFolder"},
				{Label: "Shared Drive", Value: "drive"},
			},
		},
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "search",
			Description: "Delete Permanently skips the trash: what it deletes cannot be brought back.",
			Options: offeredBy(googleDriveOperations, []node.PropertyOption{
				{Label: "Search", Value: "search"},
				{Label: "Download", Value: "download"},
				{Label: "Upload", Value: "upload"},
				{Label: "Create", Value: "create"},
				{Label: "Create From Text", Value: "createFromText"},
				{Label: "Copy", Value: "copy"},
				{Label: "Move", Value: "move"},
				{Label: "Share", Value: "share"},
				{Label: "Get", Value: "get"},
				{Label: "List", Value: "list"},
				{Label: "Update", Value: "update"},
				{Label: "Move to Trash", Value: "deleteFile"},
				{Label: "Move to Trash", Value: "deleteFolder"},
				{Label: "Delete Permanently", Value: "delete"},
				{Label: "Delete Permanently", Value: "deleteDrive"},
			}),
		},
		{
			Key: "fileId", Label: "File ID", Kind: node.PropertyString,
			Description:    "The file to act on: the long code in its link. Empty takes the id of the incoming item.",
			DisplayOptions: without(on("download", "move", "copy", "update", "delete", "deleteFile", "share"), "folder", "drive"),
		},
		{
			Key: "name", Label: "Name", Kind: node.PropertyString,
			Description:    "What the result is called. Empty keeps the name it has, or the incoming item's.",
			DisplayOptions: on("create", "createFromText", "upload", "copy", "update"),
		},
		{
			Key: "content", Label: "Content", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 5},
			Description:    "The text the file holds.",
			DisplayOptions: without(on("createFromText", "create"), "folder", "drive"),
		},
		{
			Key: "folderId", Label: "Folder ID", Kind: node.PropertyString,
			Description: "To share or delete a folder, that folder. To make, copy or move something, the folder it goes into, where empty is My Drive. " +
				"In a search with nothing else to look for, the folder to list.",
			DisplayOptions: without(on("search", "create", "createFromText", "upload", "copy", "move", "share", "delete", "deleteFolder"), "drive"),
		},
		{
			Key: "folderNoRootId", Label: "Folder to Delete", Kind: node.PropertyString,
			Description: "The folder an imported workflow deletes. It is used instead of Folder ID.",
			// Only an import writes it, so only a node that has it shows it.
			DisplayOptions: with(on("deleteFolder"), node.Condition{Key: "folderNoRootId", Operator: property.OperatorExists}),
		},
		{
			Key: "driveId", Label: "Drive", Kind: node.PropertyString,
			Description:    "A shared drive's ID. Empty, root or My Drive work in My Drive.",
			DisplayOptions: on("search", "create", "createFromText", "upload", "copy", "move", "get", "update", "deleteDrive"),
		},
		{
			Key: "binaryPropertyName", Label: "Binary Property", Kind: node.PropertyString, Default: "data",
			Description:    "The name of the item's file: the one to upload, or the one a download makes.",
			DisplayOptions: on("download", "upload"),
		},
		{
			Key: "permissions", Label: "Permission", Kind: node.PropertyJSON,
			Description: "The permission this step was saved with. What it names is used instead of the fields below: empty it to use them.",
			// The one way to say it before those fields were there, so only a
			// step that has it shows it.
			DisplayOptions: with(on("share"), node.Condition{Key: "permissions", Operator: property.OperatorExists}),
		},
		{
			Key: "type", Label: "Share With", Kind: node.PropertyOptions, Default: "user",
			Options: []node.PropertyOption{
				{Label: "A person", Value: "user"},
				{Label: "A group", Value: "group"},
				{Label: "Everyone in a domain", Value: "domain"},
				{Label: "Anyone with the link", Value: "anyone"},
			},
			DisplayOptions: on("share"),
		},
		{
			Key: "emailAddress", Label: "Email Address", Kind: node.PropertyString,
			Description:    "The person's or the group's address.",
			DisplayOptions: with(on("share"), node.Condition{Key: "type", Values: []any{"user", "group"}}),
		},
		{
			Key: "domain", Label: "Domain", Kind: node.PropertyString,
			Description:    "The Google Workspace domain, such as example.com.",
			DisplayOptions: with(on("share"), node.Condition{Key: "type", Values: []any{"domain"}}),
		},
		{
			Key: "role", Label: "Role", Kind: node.PropertyOptions, Default: "reader",
			Options: []node.PropertyOption{
				{Label: "Viewer", Value: "reader"},
				{Label: "Commenter", Value: "commenter"},
				{Label: "Editor", Value: "writer"},
			},
			DisplayOptions: on("share"),
		},
		{
			Key: "searchMethod", Label: "Search Method", Kind: node.PropertyOptions, Default: "query",
			Options:        []node.PropertyOption{{Label: "Name contains", Value: "name"}, {Label: "Drive search query", Value: "query"}},
			DisplayOptions: on("search"),
		},
		{
			Key: "queryString", Label: "Query", Kind: node.PropertyString,
			Description:    "Part of the name, or a Drive search query such as name contains 'invoice' and mimeType = 'application/pdf'.",
			DisplayOptions: on("search"),
		},
		{
			Key: "corpora", Label: "Search In", Kind: node.PropertyOptions, Default: "user",
			Description: "Which files a search covers. A shared drive in Drive searches that drive alone.",
			Options: []node.PropertyOption{
				{Label: "My files and files shared with me", Value: "user"},
				{Label: "My domain", Value: "domain"},
				{Label: "One shared drive", Value: "drive"},
				{Label: "All drives", Value: "allDrives"},
			},
			DisplayOptions: on("search"),
		},
		{
			Key: "filter", Label: "Filter", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{Key: "folderId", Label: "Folder ID", Kind: node.PropertyString, Description: "Only what is directly in this folder."},
				{Key: "driveId", Label: "Drive", Kind: node.PropertyString, Description: "Only this shared drive, when Drive above is empty."},
				{Key: "whatToSearch", Label: "What to Search", Kind: node.PropertyOptions, Default: "files",
					Options: []node.PropertyOption{{Label: "Files", Value: "files"}, {Label: "Folders", Value: "folders"}, {Label: "Files and folders", Value: "all"}}},
				{Key: "fileTypes", Label: "File Types", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{MultipleValues: true},
					Description: "Only these MIME types, such as application/pdf."},
				{Key: "includeTrashed", Label: "Include Trashed Items", Kind: node.PropertyBoolean, Default: true},
			},
			DisplayOptions: on("search"),
		},
		{
			Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
			DisplayOptions: on("search", "list"),
		},
		{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: float64(driveDefaultLimit),
			DisplayOptions: with(on("search", "list"), node.Condition{Key: "returnAll", Values: []any{false}}),
		},
		{
			Key: "options", Label: "Options", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{Key: "deletePermanently", Label: "Delete Permanently", Kind: node.PropertyBoolean, Default: false,
					Description: "Skip the trash. What is deleted this way cannot be brought back.", DisplayOptions: on("deleteFile", "deleteFolder")},
				{Key: "q", Label: "Query", Kind: node.PropertyString,
					Description: "Only shared drives this query finds, such as name contains 'Team'.", DisplayOptions: on("list")},
				{Key: "colorRgb", Label: "Colour", Kind: node.PropertyString,
					Description:    "The shared drive's colour, such as #4285f4.",
					DisplayOptions: with(on("update"), node.Condition{Key: "resource", Values: []any{"drive"}})},
			},
		},
	}
}
