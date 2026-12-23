package n8n

import (
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Supabase mapping: n8n's Supabase node, version 1, onto the native
// node, which reads n8n's parameter names, option values and collection
// shapes. What the import judges (the operations, the filter modes, the
// conditions and search functions) is asked of the nodes package, so the two
// cannot drift apart.

// SupabaseNodeType is the Supabase node's canonical type.
const SupabaseNodeType = nodes.SupabaseNodeType

// n8n's default schema for the Supabase node, which an export leaves out.
const supabaseDefaultSchema = "public"

const supabaseRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not read or write rows differently from how it was written"

var (
	// The parameters the node reads at its top level. jsonNotice is n8n's
	// editor notice, which holds nothing; projectRef names the project for
	// OAuth2, and one left over from it means nothing to a secret key.
	supabaseTopLevel = map[string]bool{
		"authentication": true, "resource": true, "operation": true, "useCustomSchema": true, "schema": true,
		"tableId": true, "filterType": true, "matchType": true, "filters": true, "filterString": true,
		"filterStringParameters": true, "dataToSend": true, "inputsToIgnore": true, "fieldsUi": true,
		"returnAll": true, "limit": true, "orderBy": true,
	}
	supabaseSilentlyDropped = map[string]bool{"jsonNotice": true}

	// The keys of each collection's rows.
	supabaseConditionKeys = map[string]bool{"keyName": true, "condition": true, "searchFunction": true, "keyValue": true}
	supabaseGetKeys       = map[string]bool{"keyName": true, "keyValue": true}
	supabaseFieldKeys     = map[string]bool{"fieldId": true, "fieldValue": true}
	supabaseValueKeys     = map[string]bool{"value": true}
)

// refuseUnsupportedSupabase names what the native node does not do: another
// sign-in than a secret key or OAuth2, a resource or an operation it does
// not run, a filter mode, a match type, a condition, a search function or a
// way to send a row it does not know, or a row key it would not read.
func refuseUnsupportedSupabase(node Node) string {
	authentication, expression := chatSelector(node, "authentication", nodes.SupabaseSecretKey)
	if expression || (authentication != nodes.SupabaseSecretKey && authentication != nodes.SupabaseOAuth2) {
		return "this Supabase node signs in with " + defaultString(authentication, "an expression") +
			", and KilasFlow's Supabase node signs in with a project URL and secret key (supabaseApi) or OAuth2 (supabaseOAuth2Api)" + supabaseRefusalTail
	}
	resource, expression := chatSelector(node, "resource", nodes.SupabaseResourceRow)
	if expression {
		return ""
	}
	if resource != nodes.SupabaseResourceRow {
		return fmt.Sprintf("this Supabase node works on the %s resource, and KilasFlow's Supabase node works on rows", resource) + supabaseRefusalTail
	}
	operation, expression := chatSelector(node, "operation", nodes.SupabaseDefaultOperation)
	if expression {
		return ""
	}
	if !nodes.SupabaseSupports(nodes.SupabaseSecretKey, resource, operation) {
		return fmt.Sprintf("this Supabase node runs row: %s, which KilasFlow's Supabase node does not: it creates, gets, updates and deletes rows", operation) + supabaseRefusalTail
	}
	if reason := supabaseRefuseFilter(node, operation); reason != "" {
		return reason + supabaseRefusalTail
	}
	if nodes.SupabaseSendsRow(operation) {
		dataToSend, expression := chatSelector(node, "dataToSend", nodes.SupabaseDefineBelow)
		if !expression && dataToSend != nodes.SupabaseAutoMap && dataToSend != nodes.SupabaseDefineBelow {
			return fmt.Sprintf("this Supabase node sends a row as %s, which KilasFlow's Supabase node does not know", dataToSend) + supabaseRefusalTail
		}
		if unknown := supabaseUnknownRowKeys(node.Parameters["fieldsUi"], "fieldValues", supabaseFieldKeys); len(unknown) > 0 {
			return "this Supabase node sets " + strings.Join(unknown, ", ") + " in a column of fieldsUi, which KilasFlow's Supabase node does not read" + supabaseRefusalTail
		}
	}
	return ""
}

// supabaseRefuseFilter judges an operation's filter: its mode, its match
// type, and each condition's keys, condition and search function.
func supabaseRefuseFilter(node Node, operation string) string {
	if operation == "get" {
		if unknown := supabaseUnknownRowKeys(node.Parameters["filters"], "conditions", supabaseGetKeys); len(unknown) > 0 {
			return "this Supabase get sets " + strings.Join(unknown, ", ") + " in a select condition, which n8n's Get does not read either"
		}
		return ""
	}
	modes := nodes.SupabaseFilterModes(operation)
	if modes == nil {
		return ""
	}
	filterType, expression := chatSelector(node, "filterType", nodes.SupabaseFilterManual)
	if expression {
		return ""
	}
	if !supabaseIn(filterType, modes) {
		return fmt.Sprintf("this Supabase %s filters by %s, which KilasFlow's Supabase node does not know for it", operation, filterType)
	}
	switch filterType {
	case nodes.SupabaseFilterManual:
		matchType, expression := chatSelector(node, "matchType", nodes.SupabaseMatchAny)
		if !expression && matchType != nodes.SupabaseMatchAny && matchType != nodes.SupabaseMatchAll {
			return fmt.Sprintf("this Supabase %s matches %s, which KilasFlow's Supabase node does not know", operation, matchType)
		}
		if unknown := supabaseUnknownRowKeys(node.Parameters["filters"], "conditions", supabaseConditionKeys); len(unknown) > 0 {
			return "this Supabase node sets " + strings.Join(unknown, ", ") + " in a condition, which KilasFlow's Supabase node does not read"
		}
		for index, row := range supabaseRowsOf(node.Parameters["filters"], "conditions") {
			condition := strings.TrimSpace(stringParameter(row, "condition"))
			if condition == "" || strings.HasPrefix(condition, "=") {
				continue
			}
			if !nodes.SupabaseKnowsCondition(condition) {
				return fmt.Sprintf("condition %d of this Supabase node compares with %s, which KilasFlow's Supabase node does not send", index+1, condition)
			}
			function := strings.TrimSpace(stringParameter(row, "searchFunction"))
			if condition == "fullText" && function != "" && !strings.HasPrefix(function, "=") && !nodes.SupabaseKnowsSearchFunction(function) {
				return fmt.Sprintf("condition %d of this Supabase node searches full text with %s, which KilasFlow's Supabase node does not send", index+1, function)
			}
		}
	case nodes.SupabaseFilterString:
		if unknown := supabaseUnknownRowKeys(node.Parameters["filterStringParameters"], "values", supabaseValueKeys); len(unknown) > 0 {
			return "this Supabase node sets " + strings.Join(unknown, ", ") + " in a filter string parameter, which KilasFlow's Supabase node does not read"
		}
	}
	return ""
}

// supabaseRowsOf reads a fixed collection's rows as n8n saves them:
// {group: [rows]}. Anything else has no rows to judge.
func supabaseRowsOf(collection any, group string) []map[string]any {
	fields, _ := collection.(map[string]any)
	list, _ := fields[group].([]any)
	rows := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if row, isRow := entry.(map[string]any); isRow {
			rows = append(rows, row)
		}
	}
	return rows
}

// supabaseUnknownRowKeys lists the keys outside known in a collection's rows,
// and a group other than the one the node reads.
func supabaseUnknownRowKeys(collection any, group string, known map[string]bool) []string {
	fields, _ := collection.(map[string]any)
	unknown := make([]string, 0)
	for _, key := range sortedKeys(fields) {
		if key != group {
			unknown = append(unknown, key)
		}
	}
	seen := map[string]bool{}
	for _, row := range supabaseRowsOf(collection, group) {
		for _, key := range sortedKeys(row) {
			if !known[key] && !seen[key] {
				seen[key] = true
				unknown = append(unknown, key)
			}
		}
	}
	return unknown
}

func supabaseIn(value string, list []string) bool {
	for _, entry := range list {
		if entry == value {
			return true
		}
	}
	return false
}

// supabaseToKilas carries the parameters across under their own names, with
// every expression marked however deep it sits, and writes down the defaults
// an export leaves out so the native node never leans on sharing them.
// What an operation cannot run without is a blocking issue naming it.
func supabaseToKilas(node Node) (map[string]any, []Unsupported) {
	parameters := make(map[string]any, len(node.Parameters)+6)
	issues := make([]Unsupported, 0)
	for _, key := range sortedKeys(node.Parameters) {
		if supabaseSilentlyDropped[key] {
			continue
		}
		if key == "projectRef" {
			continue
		}
		if !supabaseTopLevel[key] {
			issues = append(issues, Unsupported{
				Severity: SeverityDropped, Field: key,
				Reason: fmt.Sprintf("the Supabase node does not read a parameter named %s, so it was left behind", key),
			})
			continue
		}
		parameters[key] = fromN8NTree(node.Parameters[key])
	}

	if stringParameter(node.Parameters, "authentication") == nodes.SupabaseOAuth2 {
		parameters["authentication"] = nodes.SupabaseOAuth2
		if project, set := node.Parameters["projectRef"]; set && project != nil {
			parameters["projectRef"] = fromN8NTree(project)
		}
		if reason := supabaseProjectProblem(node); reason != "" {
			issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: "projectRef", Reason: reason})
		}
	} else {
		parameters["authentication"] = nodes.SupabaseSecretKey
	}
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = nodes.SupabaseResourceRow
	}
	if _, present := parameters["operation"]; !present {
		parameters["operation"] = nodes.SupabaseDefaultOperation
	}
	operation, _ := parameters["operation"].(string)
	if nodes.SupabaseSendsRow(operation) {
		if _, present := parameters["dataToSend"]; !present {
			parameters["dataToSend"] = nodes.SupabaseDefineBelow
		}
	}
	if modes := nodes.SupabaseFilterModes(operation); modes != nil {
		if _, present := parameters["filterType"]; !present {
			parameters["filterType"] = nodes.SupabaseFilterManual
		}
		if parameters["filterType"] == nodes.SupabaseFilterManual {
			if _, present := parameters["matchType"]; !present {
				parameters["matchType"] = nodes.SupabaseMatchAny
			}
		}
	}
	if operation == "getAll" {
		if _, present := parameters["returnAll"]; !present {
			parameters["returnAll"] = false
		}
		if returnAll, _ := parameters["returnAll"].(bool); !returnAll {
			if _, present := parameters["limit"]; !present {
				parameters["limit"] = float64(nodes.SupabaseDefaultLimit)
			}
		}
	}
	if custom, _ := parameters["useCustomSchema"].(bool); custom {
		if _, present := parameters["schema"]; !present {
			parameters["schema"] = supabaseDefaultSchema
		}
	}
	if !strings.HasPrefix(operation, "=") {
		issues = append(issues, supabaseMissing(node, operation)...)
	}
	return parameters, issues
}

// supabaseProjectProblem says what is wrong with the project an OAuth2 node
// names, or "" when it names one or an expression that will.
func supabaseProjectProblem(node Node) string {
	if gitHubBlank(node.Parameters["projectRef"]) {
		return "this Supabase node signs in with OAuth2 and names no project; choose one before activating"
	}
	ref := strings.TrimSpace(stringParameter(node.Parameters, "projectRef"))
	if strings.HasPrefix(ref, "=") {
		return ""
	}
	if _, err := credentials.SupabaseProjectURL(ref); err != nil {
		return "this Supabase node's project does not name one: " + err.Error() + "; choose one before activating"
	}
	return ""
}

// supabaseMissing names what the operation cannot run without and the node
// does not set: a table, the conditions of a Get, the filter of an update or
// a delete, a column of a condition or of a row. n8n will not run such a
// node either; the import does not invent a value: the node is kept, and
// says what it needs.
func supabaseMissing(node Node, operation string) []Unsupported {
	issues := make([]Unsupported, 0)
	missing := func(field, reason string) {
		issues = append(issues, Unsupported{Severity: SeverityBlocking, Field: field, Reason: "this Supabase " + operation + " " + reason + "; set it before activating"})
	}
	if gitHubBlank(node.Parameters["tableId"]) {
		missing("tableId", "names no table")
	}
	filterType, expression := chatSelector(node, "filterType", nodes.SupabaseFilterManual)
	conditions := supabaseRowsOf(node.Parameters["filters"], "conditions")
	switch {
	case operation == "get":
		if len(conditions) == 0 && !supabaseIsExpression(node.Parameters["filters"]) {
			missing("filters", "has no select condition, and Get needs at least one to name the row")
		}
	case (operation == "update" || operation == "delete") && !expression:
		switch filterType {
		case nodes.SupabaseFilterManual:
			if len(conditions) == 0 && !supabaseIsExpression(node.Parameters["filters"]) {
				missing("filters", "has no condition, and an update or delete with none would change every row of the table")
			}
		case nodes.SupabaseFilterString:
			if gitHubBlank(node.Parameters["filterString"]) {
				missing("filterString", "has an empty filter string, and an update or delete with none would change every row of the table")
			}
		}
	}
	if operation == "get" || (nodes.SupabaseFilterModes(operation) != nil && filterType == nodes.SupabaseFilterManual && !expression) {
		for index, row := range conditions {
			if gitHubBlank(row["keyName"]) {
				missing("filters", fmt.Sprintf("has a condition (%d) that names no column", index+1))
			}
			if operation == "get" {
				continue
			}
			condition := stringParameter(row, "condition")
			if strings.TrimSpace(condition) == "" {
				missing("filters", fmt.Sprintf("has a condition (%d) with no way to compare, which n8n refuses too", index+1))
			} else if condition == "fullText" && gitHubBlank(row["searchFunction"]) {
				missing("filters", fmt.Sprintf("has a full-text condition (%d) with no search function, which n8n refuses too", index+1))
			}
		}
	}
	if nodes.SupabaseSendsRow(operation) {
		if dataToSend, _ := chatSelector(node, "dataToSend", nodes.SupabaseDefineBelow); dataToSend == nodes.SupabaseDefineBelow {
			for index, row := range supabaseRowsOf(node.Parameters["fieldsUi"], "fieldValues") {
				if gitHubBlank(row["fieldId"]) {
					missing("fieldsUi", fmt.Sprintf("has a field (%d) that names no column", index+1))
				}
			}
		}
	}
	return issues
}

// supabaseIsExpression reports a collection given whole as an expression.
func supabaseIsExpression(value any) bool {
	text, isText := value.(string)
	return isText && strings.HasPrefix(text, "=")
}

// supabaseToN8N writes the parameters back as n8n saves its Supabase node:
// expressions with their `=`, and n8n's defaults left out, so a workflow
// that came in from n8n goes back out as it was.
func supabaseToN8N(node workflow.Node) (map[string]any, []Lossy) {
	parameters := make(map[string]any, len(node.Parameters))
	for key, value := range node.Parameters {
		parameters[key] = toN8NTree(value)
	}
	operation, _ := parameters["operation"].(string)
	for key, fallback := range map[string]any{
		"authentication": nodes.SupabaseSecretKey, "resource": nodes.SupabaseResourceRow, "operation": nodes.SupabaseDefaultOperation,
		"matchType": nodes.SupabaseMatchAny, "useCustomSchema": false,
	} {
		if parameters[key] == fallback {
			delete(parameters, key)
		}
	}
	if nodes.SupabaseSendsRow(operation) && parameters["dataToSend"] == nodes.SupabaseDefineBelow {
		delete(parameters, "dataToSend")
	}
	if nodes.SupabaseFilterModes(operation) != nil && parameters["filterType"] == nodes.SupabaseFilterManual {
		delete(parameters, "filterType")
	}
	if returnAll, isBool := parameters["returnAll"].(bool); isBool && !returnAll {
		delete(parameters, "returnAll")
	}
	if limit, isNumber := parameters["limit"].(float64); isNumber && limit == nodes.SupabaseDefaultLimit {
		delete(parameters, "limit")
	}
	if parameters["schema"] == supabaseDefaultSchema {
		delete(parameters, "schema")
	}
	return parameters, nil
}
