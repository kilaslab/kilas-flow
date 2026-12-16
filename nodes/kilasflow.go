package nodes

import (
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The KilasFlow node lists, reads, activates and deactivates the workflows,
// and lists, reads and deletes the executions, of the workspace (the tenant)
// the running workflow belongs to. It is n8n's "n8n" node, which calls an n8n
// instance's public API with an API key, turned inward: it acts through the
// engine's own stores and the API's own activation path (engine.Workspace),
// so it needs no credential and makes no HTTP call, and it can reach no
// other tenant, because the runtime binds it to the run's tenant before the
// executor sees it.
//
// Parameter names are n8n's version 1 names where they say the same thing,
// so an imported node reads as it was written. Two differ: the execution
// option n8n calls activeWorkflows is includeData here, and the workflow ID
// filter of an execution listing is a plain ID.
const (
	KilasFlowNodeType   = "kilasflow.kilasflow"
	KilasFlowExecutorID = "core.kilasflow"

	KilasFlowResourceWorkflow  = "workflow"
	KilasFlowResourceExecution = "execution"

	KilasFlowOperationGetAll     = "getAll"
	KilasFlowOperationGet        = "get"
	KilasFlowOperationActivate   = "activate"
	KilasFlowOperationDeactivate = "deactivate"
	KilasFlowOperationDelete     = "delete"

	// KilasFlowDefaultResource is the resource a node that names none works
	// on, n8n's default.
	KilasFlowDefaultResource = KilasFlowResourceWorkflow
	// KilasFlowMaxItems bounds a listing with Return All. A workspace with
	// more matching workflows or executions fails the node rather than
	// handing a run an unbounded list: narrow the filters or set a limit.
	KilasFlowMaxItems = 1000
	// KilasFlowMaxLimit is the largest Limit, n8n's.
	KilasFlowMaxLimit     = 250
	kilasFlowDefaultLimit = 100
)

// kilasFlowOperations are the operations each resource runs. Creating,
// updating and deleting workflows are not among them: a run carries no
// caller, so a document a workflow wrote would skip the checks the API makes
// of whoever saves one (an embed session's or a scoped key's confinement),
// and deleting one is the tenant-wide key's alone. The KilasFlow section of
// docs/src/content/docs/guides/n8n-migration.md says so for users.
var kilasFlowOperations = map[string]map[string]bool{
	KilasFlowResourceWorkflow: {
		KilasFlowOperationGetAll: true, KilasFlowOperationGet: true,
		KilasFlowOperationActivate: true, KilasFlowOperationDeactivate: true,
	},
	KilasFlowResourceExecution: {
		KilasFlowOperationGetAll: true, KilasFlowOperationGet: true, KilasFlowOperationDelete: true,
	},
}

// KilasFlowSupports reports whether the node runs an operation of a resource.
// The importer asks it before mapping a node.
func KilasFlowSupports(resource, operation string) bool {
	return kilasFlowOperations[resource][operation]
}

// KilasFlowChanges reports whether an operation changes the workspace rather
// than reading it: what a confined caller's document may not do.
func KilasFlowChanges(resource, operation string) bool {
	switch resource + "." + operation {
	case "workflow.activate", "workflow.deactivate", "execution.delete":
		return true
	}
	return false
}

// kilasFlowStatuses maps the status filter's values onto execution statuses.
// The first three are n8n's names; the rest are runs n8n's filter cannot ask
// for.
var kilasFlowStatuses = map[string][]string{
	"success":   {"succeeded"},
	"error":     {"failed"},
	"waiting":   {"waiting"},
	"running":   {"running", "cancelling"},
	"queued":    {"queued"},
	"cancelled": {"cancelled"},
}

// KilasFlowSupportsStatus reports whether the status filter takes a value.
func KilasFlowSupportsStatus(status string) bool {
	_, known := kilasFlowStatuses[status]
	return known
}

func kilasFlowNode() node.Definition {
	workflows := []string{KilasFlowResourceWorkflow}
	executions := []string{KilasFlowResourceExecution}
	listings := outlookShown(nil, KilasFlowOperationGetAll)
	limited := node.Visibility{Show: append(append([]node.Condition{}, listings.Show...), node.Condition{Key: "returnAll", Values: []any{false}})}
	parameters := []node.PropertyDefinition{
		{
			Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: KilasFlowDefaultResource,
			Options: []node.PropertyOption{
				{Label: "Execution", Value: KilasFlowResourceExecution},
				{Label: "Workflow", Value: KilasFlowResourceWorkflow},
			},
		},
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: KilasFlowOperationGetAll,
			Description: "Workflow: getAll, get, activate, deactivate. Execution: getAll, get, delete.",
			Options: []node.PropertyOption{
				{Label: "Activate", Value: KilasFlowOperationActivate},
				{Label: "Deactivate", Value: KilasFlowOperationDeactivate},
				{Label: "Delete", Value: KilasFlowOperationDelete},
				{Label: "Get", Value: KilasFlowOperationGet},
				{Label: "Get Many", Value: KilasFlowOperationGetAll},
			},
		},
		{
			Key: "workflowId", Label: "Workflow", Kind: node.PropertyResourceLocator, Required: true,
			Description: "A workflow of this workspace. Activating pins its latest revision, as the dashboard's Activate does; " +
				"deactivating keeps the pinned revision. A workflow may deactivate itself: the run carries on to its end, and no new run starts.",
			Modes: []node.PropertyMode{
				{
					Name: "list", Label: "From list", Kind: node.PropertyOptions, Placeholder: "Choose…",
					LoadOptions: &node.OptionsLoader{Source: property.LoaderInternal, Name: WorkflowListLoader},
				},
				{
					Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "wf_…",
					Hint: "The KilasFlow workflow ID. Supports expressions.",
				},
			},
			DisplayOptions: outlookShown(workflows, KilasFlowOperationGet, KilasFlowOperationActivate, KilasFlowOperationDeactivate),
		},
		{
			Key: "executionId", Label: "Execution ID", Kind: node.PropertyString, Default: "", Required: true,
			Description: "An execution of this workspace. Only a finished execution (succeeded, failed or cancelled) can be deleted, " +
				"so a run cannot delete itself or a run that called it.",
			DisplayOptions: outlookShown(executions, KilasFlowOperationGet, KilasFlowOperationDelete),
		},
		{
			Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
			Description:    fmt.Sprintf("Return every match, up to %d. More than that fails the node: narrow the filters or set a limit.", KilasFlowMaxItems),
			DisplayOptions: listings,
		},
		{
			Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: kilasFlowDefaultLimit,
			TypeOptions: &node.TypeOptions{MinValue: numberBound(1), MaxValue: numberBound(KilasFlowMaxLimit)},
			Description: "The most to return.", DisplayOptions: limited,
		},
		{
			Key: "filters", Label: "Filters", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{
					Key: "activeWorkflows", Label: "Return Only Active Workflows", Kind: node.PropertyBoolean, Default: true,
					Description: "On, only active workflows; off, only inactive ones. Leave it out for both. Workflow Get Many only.",
				},
				{
					Key: "tags", Label: "Tags", Kind: node.PropertyString, Default: "",
					Description: "Only workflows carrying every one of these tags, separated by commas; case is ignored. Workflow Get Many only.",
				},
				{
					Key: "name", Label: "Name", Kind: node.PropertyString, Default: "",
					Description: "Only workflows whose name contains this, ignoring case. Workflow Get Many only.",
				},
				{
					Key: "workflowId", Label: "Workflow ID", Kind: node.PropertyString, Default: "",
					Description: "Only executions of this workflow. Execution Get Many only.",
				},
				{
					Key: "status", Label: "Status", Kind: node.PropertyOptions, Default: "success",
					Options: []node.PropertyOption{
						{Label: "Cancelled", Value: "cancelled"},
						{Label: "Error", Value: "error"},
						{Label: "Queued", Value: "queued"},
						{Label: "Running", Value: "running"},
						{Label: "Success", Value: "success"},
						{Label: "Waiting", Value: "waiting"},
					},
					Description: "Only executions in this state. Running includes a run being cancelled. Execution Get Many only.",
				},
			},
			DisplayOptions: listings,
		},
		{
			Key: "options", Label: "Options", Kind: node.PropertyCollection,
			Fields: []node.PropertyDefinition{
				{
					Key: "includeData", Label: "Include Execution Details", Kind: node.PropertyBoolean, Default: false,
					Description: "Add the execution's input, output and error, and every node run with its input and output.",
				},
			},
			DisplayOptions: outlookShown(executions, KilasFlowOperationGet, KilasFlowOperationGetAll),
		},
	}
	return node.Definition{
		Type:        KilasFlowNodeType,
		Version:     workflow.V(1),
		DisplayName: "KilasFlow",
		Description: "Lists, reads, activates and deactivates this workspace's workflows, and lists, reads and deletes its executions. " +
			"It acts on the workspace the workflow belongs to, needs no credential, and cannot reach another workspace.",
		Category:       "Core",
		Group:          []node.NodeGroup{node.GroupTransform},
		Icon:           &node.NodeIcon{Light: "builtin:folder-cog"},
		IconColor:      "#4f46e5",
		Subtitle:       "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:         mainInput(),
		Outputs:        mainOutput(),
		Parameters:     parameters,
		SharedSettings: sharedSettings(),
		ExecutorID:     KilasFlowExecutorID,
		Validate:       validateKilasFlow,
	}
}

func validateKilasFlow(n workflow.Node) error {
	resource, resourceLiteral := outlookLiteral(n.Parameters, "resource", KilasFlowDefaultResource)
	if resourceLiteral && kilasFlowOperations[resource] == nil {
		return fmt.Errorf("resource %q is not supported: this node works on workflows and executions", resource)
	}
	operation, operationLiteral := outlookLiteral(n.Parameters, "operation", KilasFlowOperationGetAll)
	if !resourceLiteral || !operationLiteral {
		return nil
	}
	if !KilasFlowSupports(resource, operation) {
		return fmt.Errorf("operation %q of resource %q is not supported", operation, resource)
	}
	if filters, ok := n.Parameters["filters"].(map[string]any); ok && resource == KilasFlowResourceExecution {
		if status, literal := outlookLiteral(filters, "status", ""); literal && status != "" && !KilasFlowSupportsStatus(status) {
			return fmt.Errorf("status filter %q is not supported: use success, error, waiting, running, queued or cancelled", status)
		}
	}
	return nil
}

// KilasFlowConfinement is what a confined API caller may do with the
// KilasFlow node in a document it saves or runs.
type KilasFlowConfinement int

const (
	// KilasFlowRefused refuses every KilasFlow node. An embed session and an
	// API key bound to one workflow get this: the node reaches every workflow
	// and execution of the workspace, and either caller is confined to less
	// than that (one workflow, or a host's folder of them), so a node that
	// reads the rest would undo the confinement.
	KilasFlowRefused KilasFlowConfinement = iota
	// KilasFlowReadOnly lets the node list and read, and refuses activating,
	// deactivating and deleting. A tenant-wide scoped key gets this: through
	// the API it may read every workflow and execution of the tenant, but not
	// change activation or delete an execution, which stay with the
	// tenant-wide key.
	KilasFlowReadOnly
)

// ConfinedWorkspaceIssues names each KilasFlow node of a document that a
// confined caller may not save or run, one sentence each, the caller named in
// the caller's words ("this embed session").
//
// A run carries no caller, so this check at save and run time is what keeps
// the node inside a caller's authority. A node whose resource or operation is
// an expression is checked as if it changed the workspace, because which it
// does is only knowable at run time. A disabled node is checked like any
// other: it is one save from running.
func ConfinedWorkspaceIssues(document workflow.Document, confinement KilasFlowConfinement, caller string) []string {
	var issues []string
	for _, n := range document.Nodes {
		if n.Type != KilasFlowNodeType {
			continue
		}
		if confinement == KilasFlowRefused {
			issues = append(issues, fmt.Sprintf(
				"node %s is a KilasFlow node, which reaches every workflow and execution of the workspace, and %s cannot use one",
				embedNodeLabel(n), caller))
			continue
		}
		resource, resourceLiteral := outlookLiteral(n.Parameters, "resource", KilasFlowDefaultResource)
		operation, operationLiteral := outlookLiteral(n.Parameters, "operation", KilasFlowOperationGetAll)
		switch {
		case !resourceLiteral || !operationLiteral:
			issues = append(issues, fmt.Sprintf(
				"node %s chooses its KilasFlow operation by expression, and %s may only use one that reads", embedNodeLabel(n), caller))
		case KilasFlowChanges(resource, operation):
			target := "a workflow"
			if resource == KilasFlowResourceExecution {
				target = "an execution"
			}
			issues = append(issues, fmt.Sprintf(
				"node %s would %s %s, which %s may not do: only the tenant-wide key may", embedNodeLabel(n), operation, target, caller))
		}
	}
	return issues
}
