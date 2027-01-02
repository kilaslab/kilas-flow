package n8n

import (
	"maps"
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
		googleDriveLegacyParameters(parameters, resource, operation)
	}
	switch operation {
	case "upload", "update":
		move(parameters, "inputDataFieldName", "binaryPropertyName")
		if operation == "update" {
			move(parameters, "newUpdatedFileName", "name")
		}
	case "download":
		move(options, "binaryPropertyName", "binaryPropertyName")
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
				if options == nil {
					options = map[string]any{}
					parameters["options"] = options
				}
				options["allowFileDiscovery"] = discovery
			}
			delete(parameters, "permissionsUi")
		}
	case "search":
		if _, set := parameters["searchMethod"]; !set {
			parameters["searchMethod"] = "name"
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

// googleDriveLegacyParameters moves what versions 1 and 2 name otherwise: one
// of several parents, the text of a file, and the folder to share or delete.
func googleDriveLegacyParameters(parameters map[string]any, resource, operation string) {
	if parents, _ := parameters["parents"].([]any); len(parents) > 0 && parameters["folderId"] == nil {
		if text, isText := parents[0].(string); isText {
			parameters["folderId"] = fromN8NValue(text)
			delete(parameters, "parents")
		}
	}
	switch operation {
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
	case "download":
		if field := stringParameter(parameters, "binaryPropertyName"); field != "" && field != "data" {
			option("binaryPropertyName", field)
		}
		delete(parameters, "binaryPropertyName")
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
