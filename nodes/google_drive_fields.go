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
	ofAFile := without(on("upload", "createFromText", "update"), "folder", "drive")
	ofADrive := with(on("create", "update"), node.Condition{Key: "resource", Values: []any{"drive"}})
	return []node.PropertyDefinition{
		googleAuthentication(googleAuthOnFiles),
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "file",
			Options: []node.PropertyOption{
				{Label: "File", Value: "file"},
				{Label: "Folder", Value: "folder"},
				{Label: "File or folder", Value: "fileFolder"},
				{Label: "Shared drive", Value: "drive"},
			},
		},
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "search",
			Description: "Delete permanently skips the trash: what it deletes cannot be brought back.",
			Options: offeredBy(googleDriveOperations, []node.PropertyOption{
				{Label: "Search", Value: "search"},
				{Label: "Download", Value: "download"},
				{Label: "Upload", Value: "upload"},
				{Label: "Create", Value: "create"},
				{Label: "Create from text", Value: "createFromText"},
				{Label: "Copy", Value: "copy"},
				{Label: "Move", Value: "move"},
				{Label: "Share", Value: "share"},
				{Label: "Get", Value: "get"},
				{Label: "List", Value: "list"},
				{Label: "Update", Value: "update"},
				{Label: "Move to trash", Value: "deleteFile"},
				{Label: "Move to trash", Value: "deleteFolder"},
				{Label: "Delete permanently", Value: "delete"},
				{Label: "Delete permanently", Value: "deleteDrive"},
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
			Key: "folderNoRootId", Label: "Folder to delete", Kind: node.PropertyString,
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
			Key: "changeFileContent", Label: "Replace the content", Kind: node.PropertyBoolean, Default: false,
			Description:    "Put the item's file in place of what the file holds. Off changes the name alone.",
			DisplayOptions: without(on("update"), "drive"),
		},
		{
			Key: "binaryPropertyName", Label: "Binary property", Kind: node.PropertyString, Default: "data",
			Description:    "The name of the item's file: the one to upload, or the one a download makes.",
			DisplayOptions: without(on("download", "upload", "update"), "drive"),
		},
		{
			Key: "permissions", Label: "Permission", Kind: node.PropertyJSON,
			Description: "The permission this step was saved with. What it names is used instead of the fields below: empty it to use them.",
			// The one way to say it before those fields were there, so only a
			// step that has it shows it.
			DisplayOptions: with(on("share"), node.Condition{Key: "permissions", Operator: property.OperatorExists}),
		},
		{
			Key: "type", Label: "Share with", Kind: node.PropertyOptions, Default: "user",
			Options: []node.PropertyOption{
				{Label: "A person", Value: "user"},
				{Label: "A group", Value: "group"},
				{Label: "Everyone in a domain", Value: "domain"},
				{Label: "Anyone with the link", Value: "anyone"},
			},
			DisplayOptions: on("share"),
		},
		{
			Key: "emailAddress", Label: "Email address", Kind: node.PropertyString,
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
			Key: "searchMethod", Label: "Search method", Kind: node.PropertyOptions, Default: "query", Initial: "name",
			Options:        []node.PropertyOption{{Label: "Name contains", Value: "name"}, {Label: "Drive search query", Value: "query"}},
			DisplayOptions: on("search"),
		},
		{
			Key: "queryString", Label: "Query", Kind: node.PropertyString,
			Description:    "Part of the name, or a Drive search query such as name contains 'invoice' and mimeType = 'application/pdf'.",
			DisplayOptions: on("search"),
		},
		{
			Key: "corpora", Label: "Search in", Kind: node.PropertyOptions, Default: "user",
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
				{Key: "whatToSearch", Label: "What to search", Kind: node.PropertyOptions, Default: "files",
					Options: []node.PropertyOption{{Label: "Files", Value: "files"}, {Label: "Folders", Value: "folders"}, {Label: "Files and folders", Value: "all"}}},
				{Key: "fileTypes", Label: "File types", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{MultipleValues: true},
					Description: "Only these MIME types, such as application/pdf."},
				{Key: "includeTrashed", Label: "Include trashed items", Kind: node.PropertyBoolean, Default: true},
			},
			DisplayOptions: on("search"),
		},
		{
			Key: "returnAll", Label: "Return all", Kind: node.PropertyBoolean, Default: false,
			DisplayOptions: on("search", "list"),
		},
		{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: float64(driveDefaultLimit),
			DisplayOptions: with(on("search", "list"), node.Condition{Key: "returnAll", Values: []any{false}}),
		},
		{
			Key: "options", Label: "Options", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{Key: "deletePermanently", Label: "Delete permanently", Kind: node.PropertyBoolean, Default: false,
					Description: "Skip the trash. What is deleted this way cannot be brought back.", DisplayOptions: on("deleteFile", "deleteFolder")},
				{Key: "fileName", Label: "File name", Kind: node.PropertyString,
					Description: "What the downloaded file is called, such as report.pdf. Empty keeps its name in Drive.", DisplayOptions: on("download")},
				{Key: "googleFileConversion", Label: "Google file conversion", Kind: node.PropertyFixedCollection,
					Description:    "The format a Google document is downloaded in. Without one it is a PDF.",
					DisplayOptions: on("download"),
					Groups: []node.PropertyGroup{{Key: "conversion", Label: "Formats", Fields: []node.PropertyDefinition{
						{Key: "docsToFormat", Label: "Google Docs", Kind: node.PropertyOptions, Default: "application/pdf", Options: []node.PropertyOption{
							{Label: "PDF", Value: "application/pdf"},
							{Label: "Plain text", Value: "text/plain"},
							{Label: "Markdown", Value: "text/markdown"},
							{Label: "HTML", Value: "text/html"},
							{Label: "Word (DOCX)", Value: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
							{Label: "OpenDocument (ODT)", Value: "application/vnd.oasis.opendocument.text"},
							{Label: "Rich text (RTF)", Value: "application/rtf"},
						}},
						{Key: "sheetsToFormat", Label: "Google Sheets", Kind: node.PropertyOptions, Default: "application/pdf", Options: []node.PropertyOption{
							{Label: "PDF", Value: "application/pdf"},
							{Label: "CSV, the first sheet only", Value: "text/csv"},
							{Label: "Excel (XLSX)", Value: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
							{Label: "OpenDocument (ODS)", Value: "application/x-vnd.oasis.opendocument.spreadsheet"},
						}},
						{Key: "slidesToFormat", Label: "Google Slides", Kind: node.PropertyOptions, Default: "application/pdf", Options: []node.PropertyOption{
							{Label: "PDF", Value: "application/pdf"},
							{Label: "PowerPoint (PPTX)", Value: "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
							{Label: "OpenDocument (ODP)", Value: "application/vnd.oasis.opendocument.presentation"},
							{Label: "Plain text", Value: "text/plain"},
						}},
						{Key: "drawingsToFormat", Label: "Google Drawings", Kind: node.PropertyOptions, Default: "application/pdf", Options: []node.PropertyOption{
							{Label: "PDF", Value: "application/pdf"},
							{Label: "PNG", Value: "image/png"},
							{Label: "JPEG", Value: "image/jpeg"},
							{Label: "SVG", Value: "image/svg+xml"},
						}},
					}}}},
				{Key: "description", Label: "Description", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2},
					Description: "The copy's description in Drive.", DisplayOptions: on("copy")},
				{Key: "copyRequiresWriterPermission", Label: "Only editors may download", Kind: node.PropertyBoolean, Default: false,
					Description: "Viewers and commenters cannot copy, print or download the new file.", DisplayOptions: on("copy")},
				{Key: "folderColorRgb", Label: "Folder colour", Kind: node.PropertyString,
					Description:    "Such as #4285f4. Drive takes the nearest of its own colours.",
					DisplayOptions: with(on("create"), node.Condition{Key: "resource", Values: []any{"folder"}})},
				driveProperties("propertiesUi", "propertyValues", "Properties", "Keys and values kept with the file, which every app that opens it can read.", ofAFile),
				driveProperties("appPropertiesUi", "appPropertyValues", "App properties", "Keys and values kept with the file, which only this credential's app can read.", ofAFile),
				{Key: "keepRevisionForever", Label: "Keep this revision", Kind: node.PropertyBoolean, Default: false,
					Description: "Drive deletes an old version of a file after 30 days. Not this one.", DisplayOptions: ofAFile},
				{Key: "ocrLanguage", Label: "Language of the text in a picture", Kind: node.PropertyString,
					Description: "A hint for reading it, as an ISO 639-1 code such as id or en.", DisplayOptions: ofAFile},
				{Key: "useContentAsIndexableText", Label: "Search in the content", Kind: node.PropertyBoolean, Default: false,
					Description: "Drive's search finds the file by the text that is uploaded.", DisplayOptions: ofAFile},
				{Key: "convertToGoogleDocument", Label: "Make a Google document", Kind: node.PropertyBoolean, Default: false,
					Description: "Make a Google Docs document of the text instead of a .txt file.", DisplayOptions: on("createFromText")},
				{Key: "sendNotificationEmail", Label: "Send an email", Kind: node.PropertyBoolean, Default: true,
					Description: "Google mails the person or the group that gets access. Off sends nothing.", DisplayOptions: on("share")},
				{Key: "emailMessage", Label: "Email message", Kind: node.PropertyString,
					Description: "A message of your own in that email.", DisplayOptions: on("share")},
				{Key: "allowFileDiscovery", Label: "Findable by search", Kind: node.PropertyBoolean, Default: false,
					Description: "For a domain or anyone: the file can be found by a search, without its link.", DisplayOptions: on("share")},
				{Key: "q", Label: "Query", Kind: node.PropertyString,
					Description: "Only shared drives this query finds, such as name contains 'Team'.", DisplayOptions: on("list")},
				{Key: "colorRgb", Label: "Colour", Kind: node.PropertyString,
					Description:    "The shared drive's colour, such as #4285f4.",
					DisplayOptions: ofADrive},
				{Key: "restrictions", Label: "Restrictions", Kind: node.PropertyCollection, DisplayOptions: ofADrive,
					Fields: []node.PropertyDefinition{
						{Key: "adminManagedRestrictions", Label: "Only admins change restrictions", Kind: node.PropertyBoolean, Default: false},
						{Key: "copyRequiresWriterPermission", Label: "Only editors may download", Kind: node.PropertyBoolean, Default: false},
						{Key: "domainUsersOnly", Label: "Only people of the domain", Kind: node.PropertyBoolean, Default: false},
						{Key: "driveMembersOnly", Label: "Only members of the drive", Kind: node.PropertyBoolean, Default: false},
					}},
				{Key: "useDomainAdminAccess", Label: "Use domain admin access", Kind: node.PropertyBoolean, Default: false,
					Description:    "As an administrator of the domain, also reach drives you are not a member of.",
					DisplayOptions: with(on("get", "list"), node.Condition{Key: "resource", Values: []any{"drive"}})},
			},
		},
	}
}

// driveProperties is a list of keys and values that Drive keeps with a file.
func driveProperties(key, rows, label, description string, shown node.Visibility) node.PropertyDefinition {
	return node.PropertyDefinition{
		Key: key, Label: label, Kind: node.PropertyFixedCollection, Description: description, DisplayOptions: shown,
		TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add property"},
		Groups: []node.PropertyGroup{{Key: rows, Label: "Property", Fields: []node.PropertyDefinition{
			{Key: "key", Label: "Key", Kind: node.PropertyString},
			{Key: "value", Label: "Value", Kind: node.PropertyString},
		}}},
	}
}
