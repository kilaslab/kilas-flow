package n8n

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// AirtableNodeType mirrors nodes.AirtableNodeType rather than importing it,
// as every other type here does. TestAirtableTypeMatchesTheNodePack keeps the
// two in step.
const AirtableNodeType = "kilasflow.airtable"

// AirtableToolNodeType is the Airtable node as an AI Agent's tool
// (tool_forms.go), mirrored the same way.
const AirtableToolNodeType = "kilasflow.airtableTool"

// airtableTokenCredential is the one credential the native node signs in with.
const airtableTokenCredential = "airtableTokenApi"

// airtablePublishedVersions are the typeVersions of n8n's Airtable node whose
// parameters this server writes back: version 2 and its revisions. Version 1
// imports onto the version 2 shape and goes back out at 2.2.
var airtablePublishedVersions = []float64{2, 2.1, 2.2}

// airtableOperations are the record operations the native node runs, by n8n's
// version 2 names.
var airtableOperations = map[string]bool{
	"create": true, "upsert": true, "update": true, "deleteRecord": true, "get": true, "search": true,
}

// airtableReadOperations are the operations whose output n8n flattened before
// version 2.2.
var airtableReadOperations = map[string]bool{"search": true, "get": true}

// airtableIDExpression is an n8n expression that is the incoming item's own id
// and nothing else, in the spellings people write it.
var airtableIDExpression = regexp.MustCompile(`^=\s*\{\{\s*\$json(?:\.id|\[\s*["']id["']\s*\])\s*\}\}\s*$`)

func airtableIssue(field, reason string, severity IssueSeverity) Unsupported {
	return Unsupported{Severity: severity, Field: field, Reason: reason}
}

// airtableSettings is the node setting an Airtable import needs beyond the
// ones n8n wrote: a search that n8n ran once for the whole input, as version
// 2.0 and version 1's list did, runs once here too.
func airtableSettings(node Node) map[string]any {
	operation := stringParameter(node.Parameters, "operation")
	switch {
	case node.TypeVersion >= 2 && node.TypeVersion < 2.1 && operation == "search":
		return map[string]any{"executeOnce": true}
	case node.TypeVersion < 2 && operation == "list":
		return map[string]any{"executeOnce": true}
	}
	return nil
}

// airtableToKilas maps n8n's Airtable node onto the native one. Version 2
// crosses as it is, because the native node reads its names; version 1 is
// rewritten onto them.
func airtableToKilas(node Node) (map[string]any, []Unsupported) {
	issues := airtableCredentialIssues(node)
	if node.TypeVersion != 0 && node.TypeVersion < 2 {
		parameters, more := airtableV1ToKilas(node)
		return parameters, append(issues, more...)
	}
	parameters := make(map[string]any, len(node.Parameters)+2)
	for key, value := range node.Parameters {
		if key == "columns" {
			parameters[key] = sheetsMapper(value, fromN8NTree)
			continue
		}
		parameters[key] = fromN8NTree(value)
	}

	switch authentication := stringParameter(node.Parameters, "authentication"); authentication {
	case "", airtableTokenCredential:
		parameters["authentication"] = airtableTokenCredential
	case "airtableOAuth2Api":
		parameters["authentication"] = airtableTokenCredential
		issues = append(issues, airtableIssue("authentication", "this node signed in to Airtable with OAuth2, which this server does not support: "+
			"it signs in with a personal access token. It was imported set to Access token: create a token with the data.records:read "+
			"and data.records:write scopes, attach it as an Airtable Personal Access Token credential, and check the bases it may reach before activating.", SeverityBlocking))
	default:
		issues = append(issues, airtableIssue("authentication", fmt.Sprintf(
			"this node signed in with %q, which this server does not support: set Authentication to Access token and attach an "+
				"Airtable Personal Access Token credential before activating.", authentication), SeverityBlocking))
	}

	if resource := stringParameter(node.Parameters, "resource"); resource != "" && resource != "record" {
		issues = append(issues, airtableIssue("resource", fmt.Sprintf(
			"this node worked on Airtable's %q resource, which this server does not implement: it reads and writes the records of a table "+
				"and does not list bases or read their schema. It was imported with that setting: replace the node before activating.", resource), SeverityBlocking))
	}

	operation := stringParameter(node.Parameters, "operation")
	if _, present := node.Parameters["operation"]; !present || operation == "" {
		// n8n leaves its default out of the file, and its default is get.
		operation = "get"
		parameters["operation"] = operation
	}
	if !airtableOperations[operation] && !isExpressionText(operation) {
		issues = append(issues, airtableIssue("operation", fmt.Sprintf(
			"this node ran the operation %q, which this server does not implement. It was imported with that operation: "+
				"set the operation before activating.", operation), SeverityBlocking))
	}

	if options, _ := parameters["options"].(map[string]any); options != nil {
		if fields := options["downloadFields"]; fields != nil && !emptyList(fields) {
			issues = append(issues, airtableIssue("options.downloadFields",
				"this node downloaded the files of attachment fields as binary data, which this server's Airtable node does not do: "+
					"each attachment's url is still in the record. Remove the option, and fetch the files with an HTTP Request node, before activating.", SeverityBlocking))
		}
	}

	// Before 2.2 n8n put a read record's fields beside its id; from 2.2 they
	// are under fields. The native node does either, so the import keeps what
	// the expressions after it read.
	if _, present := parameters["outputLayout"]; !present {
		if node.TypeVersion != 0 && node.TypeVersion < 2.2 && (airtableReadOperations[operation] || isExpressionText(operation)) {
			parameters["outputLayout"] = "flattened"
		}
	}
	return parameters, issues
}

// emptyList is true for an absent selection: an empty list or empty text.
func emptyList(value any) bool {
	switch typed := value.(type) {
	case []any:
		return len(typed) == 0
	case string:
		return strings.TrimSpace(typed) == ""
	}
	return false
}

// airtableCredentialIssues explains the credentials n8n had that the native
// node does not sign in with. The import already reports every credential as
// one to attach; these say which one to make instead.
func airtableCredentialIssues(node Node) []Unsupported {
	issues := make([]Unsupported, 0)
	if _, legacy := node.Credentials["airtableApi"]; legacy {
		issues = append(issues, airtableIssue("credentials", "this node used an Airtable API key (airtableApi). Airtable retired API keys, "+
			"so the credential cannot work here or in n8n: create a personal access token at airtable.com/create/tokens with the "+
			"data.records:read and data.records:write scopes and access to this base, and attach it as an Airtable Personal Access Token credential.", SeverityBlocking))
	}
	if _, oauth := node.Credentials["airtableOAuth2Api"]; oauth {
		issues = append(issues, airtableIssue("credentials", "this node used an Airtable OAuth2 credential, which this server does not support: "+
			"attach an Airtable Personal Access Token credential instead.", SeverityBlocking))
	}
	return issues
}

// airtableV1ToKilas rewrites a version 1 node onto the version 2 names.
func airtableV1ToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	source := node.Parameters
	parameters := map[string]any{"authentication": airtableTokenCredential, "resource": "record", "outputLayout": "nested"}

	switch authentication := stringParameter(source, "authentication"); authentication {
	case airtableTokenCredential:
	case "airtableOAuth2Api":
		issues = append(issues, airtableIssue("authentication", "this node signed in to Airtable with OAuth2, which this server does not support. "+
			"It was imported set to Access token: attach an Airtable Personal Access Token credential before activating.", SeverityBlocking))
	default:
		// Version 1's default was an API key, which Airtable has retired.
		issues = append(issues, airtableIssue("authentication", "this node signed in to Airtable with an API key, which Airtable has retired. "+
			"It was imported set to Access token: create a personal access token with the data.records:read and data.records:write scopes "+
			"and attach it as an Airtable Personal Access Token credential before activating.", SeverityBlocking))
	}
	if value, present := source["application"]; present {
		parameters["base"] = fromN8NTree(value)
	}
	if value, present := source["table"]; present {
		parameters["table"] = fromN8NTree(value)
	}
	options, _ := source["options"].(map[string]any)
	writeOptions := map[string]any{}
	if options != nil {
		if typecast, present := options["typecast"]; present {
			writeOptions["typecast"] = fromN8NTree(typecast)
		}
		if ignore, present := options["ignoreFields"]; present {
			writeOptions["ignoreFields"] = fromN8NTree(ignore)
		}
		if _, present := options["bulkSize"]; present {
			issues = append(issues, airtableIssue("options.bulkSize",
				"the batch size was not carried: this server always sends ten records to a request, the most Airtable accepts.", SeverityDropped))
		}
	}

	operation := stringParameter(source, "operation")
	if operation == "" {
		operation = "read"
	}
	switch operation {
	case "append":
		parameters["operation"] = "create"
		parameters["columns"] = airtableV1Columns(source, "addAllFields", nil)
		if len(writeOptions) > 0 {
			parameters["options"] = writeOptions
		}
	case "update":
		parameters["operation"] = "update"
		id := source["id"]
		idText, _ := id.(string)
		allFields := true
		if flag, present := source["updateAllFields"].(bool); present {
			allFields = flag
		}
		if allFields && !airtableIDExpression.MatchString(idText) {
			issues = append(issues, airtableIssue("id", fmt.Sprintf(
				"this node updated the record %s with every field of the incoming item. This server sends every field only when the "+
					"record ID is the item's own id field; it was imported that way. Check that each item carries the record's ID as id, "+
					"or choose the fields to send, before activating.", airtableQuote(id)), SeverityBlocking))
		}
		parameters["columns"] = airtableV1Columns(source, "updateAllFields", id)
		if len(writeOptions) > 0 {
			parameters["options"] = writeOptions
		}
	case "delete":
		parameters["operation"] = "deleteRecord"
		parameters["id"] = fromN8NTree(source["id"])
	case "read":
		parameters["operation"] = "get"
		parameters["id"] = fromN8NTree(source["id"])
	case "list":
		parameters["operation"] = "search"
		returnAll := true
		if flag, present := source["returnAll"].(bool); present {
			returnAll = flag
		}
		parameters["returnAll"] = returnAll
		if limit, present := source["limit"]; present {
			parameters["limit"] = fromN8NTree(limit)
		} else if !returnAll {
			parameters["limit"] = 100.0
		}
		additional, _ := source["additionalOptions"].(map[string]any)
		searchOptions := map[string]any{}
		for key, value := range additional {
			switch key {
			case "filterByFormula":
				parameters["filterByFormula"] = fromN8NTree(value)
			case "sort":
				parameters["sort"] = fromN8NTree(value)
			case "fields":
				searchOptions["fields"] = fromN8NTree(value)
			case "view":
				searchOptions["view"] = map[string]any{"__rl": true, "mode": "id", "value": fromN8NTree(value)}
			default:
				issues = append(issues, airtableIssue("additionalOptions."+key, fmt.Sprintf(
					"the list option %q is not one this server knows and was not carried.", key), SeverityDropped))
			}
		}
		if len(searchOptions) > 0 {
			parameters["options"] = searchOptions
		}
		if download, _ := source["downloadAttachments"].(bool); download {
			issues = append(issues, airtableIssue("downloadAttachments",
				"this node downloaded the files of attachment fields as binary data, which this server's Airtable node does not do: "+
					"each attachment's url is still in the record. Fetch the files with an HTTP Request node, then turn the option off here, before activating.", SeverityBlocking))
		}
	default:
		parameters["operation"] = operation
		issues = append(issues, airtableIssue("operation", fmt.Sprintf(
			"this node ran the version 1 operation %q, which this server does not implement. "+
				"It was imported with that operation: set the operation before activating.", operation), SeverityBlocking))
	}
	return parameters, issues
}

// airtableV1Columns turns version 1's "all fields" flag and field list into a
// columns mapper. All fields is automatic mapping; a list sets each field to
// the item's field of the same name, which n8n read the same way. id, when
// given, is the record to update.
func airtableV1Columns(source map[string]any, allKey string, id any) map[string]any {
	all := true
	if flag, present := source[allKey].(bool); present {
		all = flag
	}
	matching := []any{}
	if allKey == "updateAllFields" {
		matching = []any{"id"}
	}
	columns := map[string]any{
		"mappingMode": "autoMapInputData", "value": map[string]any{}, "matchingColumns": matching,
		"schema": []any{}, "attemptToConvertTypes": false, "convertFieldsToString": false,
	}
	if all {
		return columns
	}
	values := map[string]any{}
	for _, name := range stringListParameter(source["fields"]) {
		values[name] = fromN8NValue(fmt.Sprintf("={{ $json[%q] }}", name))
	}
	if id != nil {
		values["id"] = fromN8NTree(id)
	}
	columns["mappingMode"] = "defineBelow"
	columns["value"] = values
	return columns
}

// stringListParameter reads version 1's field list: a list of names.
func stringListParameter(value any) []string {
	var names []string
	switch typed := value.(type) {
	case []any:
		for _, entry := range typed {
			if name, ok := entry.(string); ok && strings.TrimSpace(name) != "" {
				names = append(names, strings.TrimSpace(name))
			}
		}
	case string:
		for _, part := range strings.Split(typed, ",") {
			if part = strings.TrimSpace(part); part != "" {
				names = append(names, part)
			}
		}
	}
	return names
}

func airtableQuote(value any) string {
	if text, ok := value.(string); ok {
		return fmt.Sprintf("%q", text)
	}
	return fmt.Sprintf("%v", value)
}

// airtableExportVersion settles the version a node is written at by how it
// shapes a read record: n8n flattens before 2.2 and nests from 2.2, so the
// version, not a parameter, carries the choice back. The stored layout decides
// for any node that may read: a read operation, or an operation given as an
// expression, which the import set to the layout of the version it came from.
func airtableExportVersion(node workflow.Node, version float64) float64 {
	operation, literal := airtableOperationLiteral(node.Parameters["operation"])
	if literal && !airtableReadOperations[operation] {
		return version
	}
	layout, _ := node.Parameters["outputLayout"].(string)
	if layout == "flattened" {
		if version >= 2.2 {
			return 2.1
		}
		return version
	}
	return 2.2
}

// airtableOperationLiteral reads the operation when it is fixed text: absent
// is n8n's default, get; an expression object or expression text is not
// literal, since each item resolves its own.
func airtableOperationLiteral(value any) (string, bool) {
	if value == nil {
		return "get", true
	}
	text, ok := value.(string)
	if !ok || strings.HasPrefix(strings.TrimSpace(text), "=") || isExpressionText(text) {
		return "", false
	}
	if text = strings.TrimSpace(text); text == "" {
		return "get", true
	}
	return text, true
}

// airtableToN8N writes the native node in n8n's version 2 shape.
func airtableToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		switch key {
		case "columns":
			parameters[key] = sheetsMapper(value, toN8NTree)
		case "outputLayout":
			// Carried by the version written instead.
		default:
			parameters[key] = toN8NTree(value)
		}
	}
	return parameters, nil
}
