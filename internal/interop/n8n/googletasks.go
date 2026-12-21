package n8n

import (
	"fmt"
	"strings"
)

// Google Tasks and its agent-tool form. The native node reads n8n's resource,
// operation and parameter keys (the task list under `task`, the task under
// `taskId`), so the translator carries the parameters across as they are and
// writes down the defaults an export leaves out. An operation or a field the
// native node does not apply makes the source node arrive as the unsupported
// placeholder naming it, as for Calendar and Docs.

// The canonical types, mirrored from the nodes package;
// TestGoogleTasksImportAgreesWithTheNode keeps them in step.
const (
	GoogleTasksNodeType     = "kilasflow.googleTasks"
	GoogleTasksToolNodeType = "kilasflow.googleTasksTool"
)

const googleTasksRefusalTail = "; it was imported as an unsupported placeholder so the workflow does not change a task list other than how it was written to"

// googleTasksOperations are the operations the native node runs on its one
// resource.
var googleTasksOperations = map[string]bool{"create": true, "get": true, "getAll": true, "update": true, "delete": true}

// The fields the native node applies, by operation, under the collection n8n
// keeps them in: a create's and a Get Many's both under additionalFields, an
// update's under updateFields.
var (
	googleTasksCreateFields = map[string]bool{
		"completed": true, "deleted": true, "dueDate": true, "notes": true, "parent": true, "previous": true, "status": true,
	}
	googleTasksUpdateFields = map[string]bool{
		"completed": true, "deleted": true, "dueDate": true, "notes": true, "previous": true, "status": true, "title": true,
	}
	googleTasksListFilters = map[string]bool{
		"completedMax": true, "completedMin": true, "dueMin": true, "dueMax": true,
		"showCompleted": true, "showDeleted": true, "showHidden": true, "updatedMin": true,
	}
)

func refuseUnsupportedGoogleTasks(node Node) string {
	const runs = "it creates, gets, lists, updates and deletes tasks"
	resource, resourceIsExpression := chatSelector(node, "resource", "task")
	if resourceIsExpression {
		return ""
	}
	if resource != "task" {
		return fmt.Sprintf("this Google Tasks node works on the %s resource, which KilasFlow's Google Tasks node does not: %s", resource, runs) + googleTasksRefusalTail
	}
	operation, operationIsExpression := chatSelector(node, "operation", "create")
	if operationIsExpression {
		return ""
	}
	if !googleTasksOperations[operation] {
		return fmt.Sprintf("this Google Tasks node runs %s, which KilasFlow's Google Tasks node does not: %s", operation, runs) + googleTasksRefusalTail
	}
	collection, known := "", map[string]bool(nil)
	switch operation {
	case "create":
		collection, known = "additionalFields", googleTasksCreateFields
	case "getAll":
		collection, known = "additionalFields", googleTasksListFilters
	case "update":
		collection, known = "updateFields", googleTasksUpdateFields
	default:
		return ""
	}
	if unknown := unknownKeys(node.Parameters[collection], known); len(unknown) > 0 {
		return "this Google Tasks node sets " + collection + "." + strings.Join(unknown, ", "+collection+".") +
			", which KilasFlow's Google Tasks node does not implement for " + operation + googleTasksRefusalTail
	}
	return ""
}

func googleTasksToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	// The defaults an export leaves out, written down, so the native node does
	// not depend on having n8n's.
	if _, present := parameters["resource"]; !present {
		parameters["resource"] = "task"
	}
	if _, present := parameters["operation"]; !present {
		parameters["operation"] = "create"
	}
	return parameters, nil
}

// googleTasksToolToKilas maps n8n's Google Tasks tool: the generic tool
// translation over the Tasks node's own, and a blocking issue for what the
// tool form refuses (the model choosing what kind of call it makes, or which
// fields it sends).
func googleTasksToolToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, issues := toolFormToKilas(mapping{toKilas: googleTasksToKilas})(node)
	return parameters, append(issues, toolFormRefusals(GoogleTasksToolNodeType, parameters)...)
}
