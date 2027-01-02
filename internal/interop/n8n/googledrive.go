package n8n

import (
	"maps"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// googleDriveDefaultOperation is the operation n8n's Google Drive node starts
// on for each resource. n8n leaves a default out of the file, and this node's
// own default is a search, so an import that kept silent about it turned an
// upload into a list of files.
var googleDriveDefaultOperation = map[string]string{"file": "upload", "folder": "create", "fileFolder": "search", "drive": "create"}

// googleDriveDefaultLimit is how many files n8n's search returns when it names
// no limit.
const googleDriveDefaultLimit = 50.0

// googleDrivePermission are the parts of a permission that are fields of their
// own on this node.
var googleDrivePermission = []string{"role", "type", "emailAddress", "domain"}

// googleDriveToKilas maps n8n's Google Drive node. The parameters cross as they
// are where this node has a field of the same name; what n8n keeps under
// another name moves into the field that the form shows, so that what the form
// says is what the step does.
func googleDriveToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	googleSignInToKilas(parameters, node, credentials.GoogleDriveOAuthType, atVersionOne)
	resource, computed := chatSelector(node, "resource", "file")
	if computed {
		return parameters, issues
	}
	operation, computed := chatSelector(node, "operation", googleDriveDefaultOperation[resource])
	if !computed && operation != "" {
		parameters["operation"] = operation
	}
	move := func(from map[string]any, name, to string) {
		value, present := from[name]
		if _, taken := parameters[to]; !present || taken {
			return
		}
		if text, isText := value.(string); isText {
			value = fromN8NValue(text)
		}
		parameters[to] = value
		delete(from, name)
	}
	options, _ := parameters["options"].(map[string]any)
	if options != nil && !expression.IsExpression(options) {
		options = maps.Clone(options)
		parameters["options"] = options
	}

	if node.TypeVersion > 0 && node.TypeVersion < 3 {
		issues = append(issues, googleDriveLegacyParameters(parameters, resource, operation)...)
	}
	setOption := func(name string, value any) {
		if expression.IsExpression(options) {
			return
		}
		if options == nil {
			options = map[string]any{}
			parameters["options"] = options
		}
		options[name] = value
	}
	if simplify, set := options["simplifyOutput"]; set {
		if simplify == false {
			setOption("fields", []any{"*"})
		}
		delete(options, "simplifyOutput")
	}
	if resource == "drive" {
		move(options, "name", "name")
		for _, name := range []string{"capabilities", "hidden"} {
			if _, set := options[name]; set {
				delete(options, name)
				issues = append(issues, Unsupported{
					Severity: SeverityDropped, Field: "options." + name,
					Reason: "Google Drive does not take this setting when a shared drive is made; set it in Drive if you need it",
				})
			}
		}
		return parameters, issues
	}
	switch operation {
	case "upload", "update":
		move(parameters, "inputDataFieldName", "binaryPropertyName")
		if operation == "update" {
			move(parameters, "newUpdatedFileName", "name")
		}
	case "download":
		move(options, "binaryPropertyName", "binaryPropertyName")
		if value, set := options["googleFileConversion"]; !set || !expression.IsExpression(value) {
			// What n8n takes where the step names no format. Here that is a PDF.
			conversion, _ := value.(map[string]any)
			formats, _ := conversion["conversion"].(map[string]any)
			if !expression.IsExpression(formats) {
				formats = maps.Clone(formats)
				if formats == nil {
					formats = map[string]any{}
				}
				for kind, format := range googleDriveExports(node.TypeVersion) {
					if _, named := formats[kind]; !named {
						formats[kind] = format
					}
				}
				setOption("googleFileConversion", map[string]any{"conversion": formats})
			}
		}
	case "copy":
		// The folder of a copy that stays where its file is, is off n8n's form.
		if same, set := parameters["sameFolder"].(bool); !set || same {
			delete(parameters, "folderId")
			delete(parameters, "driveId")
		}
		delete(parameters, "sameFolder")
	case "share":
		if resource == "folder" {
			move(parameters, "folderNoRootId", "folderId")
		}
		ui, _ := parameters["permissionsUi"].(map[string]any)
		if values, isSet := ui["permissionsValues"].(map[string]any); isSet && !expression.IsExpression(values) {
			values = maps.Clone(values)
			for _, name := range googleDrivePermission {
				move(values, name, name)
			}
			if discovery, set := values["allowFileDiscovery"]; set {
				setOption("allowFileDiscovery", discovery)
			}
			delete(parameters, "permissionsUi")
		}
	case "search":
		if _, set := parameters["searchMethod"]; !set {
			parameters["searchMethod"] = "name"
		}
		if filter, isMap := parameters["filter"].(map[string]any); !isMap && parameters["filter"] == nil || isMap && len(filter) == 0 {
			// Without a filter n8n also finds what is in the trash.
			parameters["filter"] = map[string]any{"includeTrashed": true}
		}
		if filter, _ := parameters["filter"].(map[string]any); googleDriveSearchesEverywhere(filter) {
			parameters["corpora"] = "allDrives"
		}
		fallthrough
	case "list":
		_, limited := parameters["limit"]
		if all, _ := parameters["returnAll"].(bool); !limited && !all {
			parameters["limit"] = googleDriveDefaultLimit
		}
	}
	return parameters, issues
}

// googleDriveExports are the formats n8n downloads a Google document in when the
// step names none. Versions 1 and 2 took another one for a spreadsheet.
func googleDriveExports(version float64) map[string]string {
	const office = "application/vnd.openxmlformats-officedocument."
	formats := map[string]string{
		"docsToFormat": office + "wordprocessingml.document", "sheetsToFormat": office + "spreadsheetml.sheet",
		"slidesToFormat": office + "presentationml.presentation", "drawingsToFormat": "image/jpeg",
	}
	if version > 0 && version < 3 {
		formats["sheetsToFormat"] = "application/x-vnd.oasis.opendocument.spreadsheet"
	}
	return formats
}

// googleDriveSearchesEverywhere is true for a search that n8n runs over every
// drive of the account: one that names no drive, and not My Drive's root.
func googleDriveSearchesEverywhere(filter map[string]any) bool {
	id := func(key string) any {
		if locator, isLocator := filter[key].(map[string]any); isLocator {
			return locator["value"]
		}
		return filter[key]
	}
	drive, folder := id("driveId"), id("folderId")
	return (drive == nil || drive == "") && folder != "root"
}

// googleDriveLegacyParameters moves what versions 1 and 2 name otherwise: one
// of several parents, the text of a file, and the folder to share or delete.
func googleDriveLegacyParameters(parameters map[string]any, resource, operation string) (issues []Unsupported) {
	if parents, _ := parameters["parents"].([]any); len(parents) > 0 && parameters["folderId"] == nil {
		if text, isText := parents[0].(string); isText {
			parameters["folderId"] = fromN8NValue(text)
			delete(parameters, "parents")
		}
	}
	options, _ := parameters["options"].(map[string]any)
	take := func(from map[string]any, name, to string) {
		if value, set := from[name]; set && value != "" && parameters[to] == nil {
			if text, isText := value.(string); isText {
				value = fromN8NValue(text)
			}
			parameters[to] = value
		}
		delete(from, name)
	}
	if parents, _ := options["parents"].([]any); operation == "copy" || operation == "create" {
		if len(parents) > 0 {
			take(map[string]any{"parent": parents[0]}, "parent", "folderId")
			parameters["sameFolder"] = false
		}
		delete(options, "parents")
	}
	switch operation {
	case "copy":
		take(options, "name", "name")
	case "update":
		fields, _ := parameters["updateFields"].(map[string]any)
		if expression.IsExpression(fields) {
			break
		}
		fields = maps.Clone(fields)
		take(fields, "fileName", "name")
		if trashed, set := fields["trashed"]; set {
			if options == nil {
				options = map[string]any{}
				parameters["options"] = options
			}
			options["trashed"] = trashed
		}
		if parent, _ := fields["parentId"].(string); parent != "" {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: "updateFields.parentId",
				Reason: "a file is in one folder, and this server's update does not move it; add a Google Drive step that moves it",
			})
		}
		delete(parameters, "updateFields")
	case "list":
		take(options, "driveId", "driveId")
		parameters["searchMethod"] = "query"
		parameters["filter"] = map[string]any{"includeTrashed": true}
		if byText, _ := parameters["useQueryString"].(bool); !byText {
			delete(parameters, "queryString")
			filters, _ := parameters["queryFilters"].(map[string]any)
			if !googleDriveLegacyList(parameters, filters) {
				issues = append(issues, Unsupported{
					Severity: SeverityBlocking, Field: "queryFilters",
					Reason: "this list compares a name with an expression in a way that KilasFlow's Google Drive node does not; write it in Query, such as name = 'report.pdf'",
				})
			}
		}
		delete(parameters, "useQueryString")
		delete(parameters, "queryFilters")
	case "upload":
		if binary, _ := parameters["binaryData"].(bool); !binary {
			parameters["operation"] = "createFromText"
			if content, set := parameters["fileContent"]; set {
				parameters["content"] = content
				delete(parameters, "fileContent")
			}
		}
		delete(parameters, "binaryData")
	case "share", "delete":
		if folder, set := parameters["fileId"]; set && resource == "folder" && parameters["folderId"] == nil {
			parameters["folderId"] = folder
			delete(parameters, "fileId")
		}
	}
	return issues
}

// googleDriveLegacyList is the search that versions 1 and 2 make of a list's
// filters: on the name, and on the kind of file. It is false for a name that an
// expression gives and that has to be the whole name, or one of several: this
// node escapes only the one that its search for a name takes.
func googleDriveLegacyList(parameters, filters map[string]any) bool {
	rows := func(key string) []map[string]any {
		list, _ := filters[key].([]any)
		found := make([]map[string]any, 0, len(list))
		for _, entry := range list {
			if row, isRow := entry.(map[string]any); isRow {
				found = append(found, row)
			}
		}
		return found
	}
	kinds := make([]any, 0)
	for _, row := range rows("mimeType") {
		kind := defaultString(stringOf(row["mimeType"]), "application/vnd.google-apps.file")
		if kind == "custom" {
			kind = stringOf(row["customMimeType"])
		}
		kinds = append(kinds, kind)
	}
	if len(kinds) > 0 {
		parameters["filter"].(map[string]any)["fileTypes"] = kinds
	}
	names := rows("name")
	if len(names) == 1 && defaultString(stringOf(names[0]["operation"]), "contains") == "contains" {
		parameters["searchMethod"], parameters["queryString"] = "name", fromN8NValue(names[0]["value"])
		return true
	}
	clauses := make([]string, 0, len(names))
	for _, row := range names {
		name := stringOf(row["value"])
		if strings.HasPrefix(name, "=") {
			return false
		}
		operation := defaultString(stringOf(row["operation"]), "contains")
		operation = defaultString(map[string]string{"is": "=", "isNot": "!="}[operation], operation)
		clauses = append(clauses, "name "+operation+" '"+strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(name)+"'")
	}
	if len(clauses) > 0 {
		parameters["queryString"] = strings.Join(clauses, " or ")
	}
	return true
}

// googleDriveToN8N writes the node back in the shape of n8n's version 3, with
// n8n's defaults left out as n8n leaves them.
func googleDriveToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters, issues := packToN8N(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	resource := defaultString(stringParameter(parameters, "resource"), "file")
	operation := defaultString(stringParameter(parameters, "operation"), "search")
	if strings.HasPrefix(resource, "=") || strings.HasPrefix(operation, "=") {
		return parameters, issues
	}
	option := func(name string, value any) {
		options, _ := parameters["options"].(map[string]any)
		options = maps.Clone(options)
		if options == nil {
			options = map[string]any{}
		}
		options[name] = value
		parameters["options"] = options
	}
	rename := func(from, to string) {
		if value, set := parameters[from]; set {
			if _, taken := parameters[to]; !taken {
				parameters[to] = value
			}
			delete(parameters, from)
		}
	}
	if resource == "file" && operation == "search" {
		resource = "fileFolder"
		parameters["resource"] = resource
	}
	folderNamed := resource == "folder" && (operation == "share" || operation == "delete" || operation == "deleteFolder")
	if options, _ := parameters["options"].(map[string]any); operation == "upload" || operation == "create" && resource == "folder" {
		// n8n has one switch there for every field or a few.
		if fields, _ := options["fields"].([]any); slices.Contains(fields, any("*")) {
			option("simplifyOutput", false)
			delete(parameters["options"].(map[string]any), "fields")
		}
	}
	switch operation {
	case "create":
		if resource == "file" {
			operation = "createFromText"
		}
	case "delete":
		operation = map[bool]string{true: "deleteFolder", false: "deleteFile"}[resource == "folder"]
		option("deletePermanently", true)
	case "upload", "update":
		rename("binaryPropertyName", "inputDataFieldName")
		if operation == "update" && resource == "file" {
			rename("name", "newUpdatedFileName")
		}
		if name := parameters["name"]; operation == "update" && resource == "drive" && name != nil {
			if name != "" {
				option("name", name)
			}
			delete(parameters, "name")
		}
	case "download":
		if field := stringParameter(parameters, "binaryPropertyName"); field != "" && field != "data" {
			option("binaryPropertyName", field)
		}
		delete(parameters, "binaryPropertyName")
		if field, _ := parameters["options"].(map[string]any); !expression.IsExpression(field) {
			if formats, changed := googleDriveExportsToN8N(field["googleFileConversion"]); changed {
				option("googleFileConversion", formats)
				if formats == nil {
					delete(parameters["options"].(map[string]any), "googleFileConversion")
				}
			}
		}
	case "copy":
		if folder := parameters["folderId"]; folder != nil && folder != "" {
			parameters["sameFolder"] = false
		}
	case "share":
		permission := googleDrivePermissionToN8N(parameters)
		if options, _ := parameters["options"].(map[string]any); options != nil {
			if discovery, set := options["allowFileDiscovery"]; set {
				permission["allowFileDiscovery"] = discovery
				options = maps.Clone(options)
				delete(options, "allowFileDiscovery")
				parameters["options"] = options
			}
		}
		parameters["permissionsUi"] = map[string]any{"permissionsValues": permission}
	case "search", "list":
		if filter, _ := parameters["filter"].(map[string]any); operation == "search" && parameters["corpora"] == "allDrives" && googleDriveSearchesEverywhere(filter) {
			delete(parameters, "corpora")
		}
		if operation == "search" && stringParameter(parameters, "searchMethod") == "" {
			parameters["searchMethod"] = "query"
		}
		if all, _ := parameters["returnAll"].(bool); !all {
			switch limit, set := parameters["limit"]; {
			case !set:
				parameters["limit"] = 100.0
			case limit == googleDriveDefaultLimit:
				delete(parameters, "limit")
			}
		}
	}
	if folderNamed {
		rename("folderId", "folderNoRootId")
	}
	delete(parameters, "operation")
	if operation != googleDriveDefaultOperation[resource] {
		parameters["operation"] = operation
	}
	for _, key := range []string{"fileId", "folderId", "folderNoRootId", "driveId"} {
		if text, isText := parameters[key].(string); isText {
			if text == "" {
				delete(parameters, key)
				continue
			}
			mode := "id"
			if strings.HasPrefix(text, "https://") {
				mode = "url"
			}
			parameters[key] = map[string]any{"__rl": true, "mode": mode, "value": text}
		}
	}
	return parameters, issues
}

// googleDriveExportsToN8N writes a PDF down where the step names no format, which
// n8n reads as an Office file, and leaves out the formats that n8n takes by itself.
func googleDriveExportsToN8N(value any) (formats any, changed bool) {
	conversion, _ := value.(map[string]any)
	named, _ := conversion["conversion"].(map[string]any)
	if value != nil && conversion == nil || expression.IsExpression(conversion) || expression.IsExpression(named) {
		return value, false
	}
	written := map[string]any{}
	for kind, usual := range googleDriveExports(3) {
		format := named[kind]
		if format == nil || format == "" {
			format = "application/pdf"
		}
		if format != usual {
			written[kind] = format
		}
	}
	if len(written) == 0 {
		return nil, value != nil
	}
	return map[string]any{"conversion": written}, true
}

// googleDrivePermissionToN8N takes the permission out of the node's fields, or
// out of the JSON that an older step holds.
func googleDrivePermissionToN8N(parameters map[string]any) map[string]any {
	permission := map[string]any{"role": "reader", "type": "user"}
	stored, _ := parameters["permissions"].(map[string]any)
	if ui, _ := parameters["permissionsUi"].(map[string]any); len(stored) == 0 {
		stored, _ = ui["permissionsValues"].(map[string]any)
	}
	for _, name := range googleDrivePermission {
		if value, set := parameters[name]; set {
			permission[name] = value
		}
		if value, set := stored[name]; set {
			permission[name] = value
		}
		delete(parameters, name)
	}
	delete(parameters, "permissions")
	for name, value := range permission {
		if value == "" {
			delete(permission, name)
		}
	}
	return permission
}
