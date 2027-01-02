package nodes

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The workflow-composition family.
const (
	ExecuteWorkflowNodeType    = "kilasflow.executeWorkflow"
	ExecuteWorkflowTriggerType = "kilasflow.executeWorkflowTrigger"

	ExecuteWorkflowExecutorID        = "core.executeWorkflow"
	ExecuteWorkflowTriggerExecutorID = "core.executeWorkflowTrigger"
)

// WorkflowListLoader names the internal loader that lists a tenant's workflows.
//
// Named here rather than in the composition root so the node and the
// registration cannot drift: a loader nobody registered fails at edit time with
// "this field's option source is not available", which reads as a server
// problem rather than a missing wire.
const WorkflowListLoader = "workflows.list"

// WorkflowInputsLoader names the internal schema loader that lists the fields
// a target workflow's trigger declares. The Workflow Tool's inputs mapper names
// it, for the same reason WorkflowListLoader is named here.
const WorkflowInputsLoader = "workflows.inputs"

// workflowInputsDependency is the parameter the inputs loader reads: the
// locator naming the workflow whose trigger it describes.
const workflowInputsDependency = loadoptions.WorkflowInputsDependency

// Execute Workflow modes.
const (
	subworkflowWaitForCompletion = "each"
	subworkflowFireAndForget     = "fireAndForget"
	subworkflowDetached          = "background"
)

// executeWorkflowNode calls another workflow of the same tenant.
func executeWorkflowNode() node.Definition {
	return node.Definition{
		Type:        ExecuteWorkflowNodeType,
		Version:     workflow.V(1),
		DisplayName: "Execute Sub-workflow",
		Description: "Runs another of your workflows and, if you want, returns its items.",
		Category:    "Flow",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:workflow"},
		IconColor:   "#8b5cf6",
		Subtitle:    "{{ $parameter.workflowId }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "workflowId", Label: "Workflow", Kind: node.PropertyResourceLocator, Required: true,
				Description: "The workflow to run. It must belong to this tenant and be active: a run is " +
					"pinned to an immutable revision, and the active one is the only revision this " +
					"server treats as the one that runs.",
				Modes: []node.PropertyMode{
					{
						Name: "list", Label: "From list", Kind: node.PropertyOptions,
						Placeholder: "Choose…",
						// Internal, not HTTP: the list comes from this process's
						// own storage, so there is no request to govern and no
						// credential to sign with.
						LoadOptions: &node.OptionsLoader{Source: property.LoaderInternal, Name: WorkflowListLoader},
					},
					{
						Name: "id", Label: "By ID", Kind: node.PropertyString,
						Placeholder: "wf_…",
						Hint:        "The KilasFlow workflow ID. Supports expressions.",
					},
				},
			},
			{
				Key: "mode", Label: "Mode", Kind: node.PropertyOptions, Default: subworkflowWaitForCompletion,
				Options: []node.PropertyOption{
					{Label: "Wait for the sub-workflow to finish", Value: subworkflowWaitForCompletion},
					{Label: "Wait, and continue without its output", Value: subworkflowFireAndForget},
					{Label: "Start it in the background and continue at once", Value: subworkflowDetached},
				},
				Description: "Waiting gives you its items and its failure. In the background it is a run of " +
					"its own: the incoming items pass through at once, and a failure shows on that run only.",
			},
			{
				Key: "itemsPerCall", Label: "Send", Kind: node.PropertyOptions, Default: "allItems",
				Options: []node.PropertyOption{
					{Label: "All incoming items in one run", Value: "allItems"},
					{Label: "One run per incoming item", Value: "eachItem"},
				},
			},
			{
				Key: "inputFields", Label: "Input fields", Kind: node.PropertyKeyValue,
				Description: "What to send the sub-workflow, evaluated in this workflow once per item — " +
					"field name to value, expressions allowed. Empty sends the incoming items unchanged.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     ExecuteWorkflowExecutorID,
		Validate:       validateExecuteWorkflowConfiguration,
		// "All items", the default, is one call with the whole batch: split
		// into one-item calls to tolerate failures item by item, the workflow
		// would run once per item and see a batch of one each time. "Each
		// item" reports each item's outcome itself.
		WholeBatch: true,
	}
}

// executeWorkflowTrigger is where a called workflow begins.
func executeWorkflowTrigger() node.Definition {
	return node.Definition{
		Type:        ExecuteWorkflowTriggerType,
		Version:     workflow.V(1),
		DisplayName: "When Executed by Another Workflow",
		Description: "Starts this workflow when another workflow calls it, with the items it was given.",
		Category:    "Triggers",
		Group:       []node.NodeGroup{node.GroupTrigger},
		Icon:        &node.NodeIcon{Light: "builtin:workflow"},
		IconColor:   "#8b5cf6",
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "inputSource", Label: "Input", Kind: node.PropertyOptions, Default: "passthrough",
				Options: []node.PropertyOption{
					{Label: "Accept all data the caller sends", Value: "passthrough"},
					{Label: "Define the fields this workflow expects", Value: "fields"},
				},
			},
			{
				Key: "workflowInputs", Label: "Expected fields", Kind: node.PropertyFixedCollection,
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add field"},
				Description: "The fields a caller is expected to send. They are documentation and a check, " +
					"never a filter: an item carrying more than this still arrives whole, because " +
					"silently dropping a caller's field is worse than receiving one nobody declared.",
				Groups: []node.PropertyGroup{{
					Key: "values", Label: "Field",
					Fields: []node.PropertyDefinition{
						{Key: "name", Label: "Name", Kind: node.PropertyString, Required: true},
						{
							Key: "type", Label: "Type", Kind: node.PropertyOptions, Default: "string",
							Options: []node.PropertyOption{
								{Label: "String", Value: "string"},
								{Label: "Number", Value: "number"},
								{Label: "Boolean", Value: "boolean"},
								{Label: "Array", Value: "array"},
								{Label: "Object", Value: "object"},
								{Label: "Any", Value: "any"},
							},
						},
					},
				}},
				VisibleWhen: []node.VisibilityCondition{{Key: "inputSource", Equals: "fields"}},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     ExecuteWorkflowTriggerExecutorID,
		Validate:       validateExecuteWorkflowTriggerConfiguration,
	}
}

// WorkflowInput is one field a called workflow's trigger declares it expects.
type WorkflowInput struct {
	Name string
	Type string
}

// DeclaredWorkflowInputs reads the fields a sub-workflow trigger declares, in
// declared order. The second result is false for a trigger that accepts
// whatever its caller sends, which declares no fields at all (as opposed to a
// trigger that defines its fields and happens to list none).
//
// One parser for the editor's column list and the model's tool schema, so what
// the author sees in the form is what the model is offered at run time. A field
// with no name is skipped; one with no type is a string, which is what the
// trigger's own form defaults it to.
func DeclaredWorkflowInputs(trigger workflow.Node) ([]WorkflowInput, bool) {
	if textParameter(trigger.Parameters, "inputSource") != "fields" {
		return nil, false
	}
	declaration, _ := trigger.Parameters["workflowInputs"].(map[string]any)
	values, _ := declaration["values"].([]any)
	inputs := make([]WorkflowInput, 0, len(values))
	for _, value := range values {
		field, _ := value.(map[string]any)
		name := strings.TrimSpace(textValue(field["name"], ""))
		if name == "" {
			continue
		}
		inputs = append(inputs, WorkflowInput{Name: name, Type: textValue(field["type"], "string")})
	}
	return inputs, true
}

// SubworkflowTriggerOf finds the node a call to the workflow starts from: its
// first sub-workflow trigger, the same rule the engine applies when it runs a
// child, so a description of a target is the one a call would meet.
func SubworkflowTriggerOf(document workflow.Document) (workflow.Node, bool) {
	for _, candidate := range document.Nodes {
		if candidate.Type == ExecuteWorkflowTriggerType {
			return candidate, true
		}
	}
	return workflow.Node{}, false
}

func validateExecuteWorkflowConfiguration(n workflow.Node) error {
	if !property.LocatorIsSet(n.Parameters["workflowId"]) {
		return fmt.Errorf("a sub-workflow call needs the workflow to run")
	}
	switch mode := textParameter(n.Parameters, "mode"); mode {
	case "", subworkflowWaitForCompletion, subworkflowFireAndForget, subworkflowDetached:
	default:
		return fmt.Errorf("mode %q is not supported", mode)
	}
	switch each := textParameter(n.Parameters, "itemsPerCall"); each {
	case "", "allItems", "eachItem":
	default:
		return fmt.Errorf("send mode %q is not supported", each)
	}
	return nil
}

func validateExecuteWorkflowTriggerConfiguration(n workflow.Node) error {
	switch source := textParameter(n.Parameters, "inputSource"); source {
	case "", "passthrough", "fields":
		return nil
	default:
		return fmt.Errorf("input source %q is not supported", source)
	}
}

// executeExecuteWorkflow runs the named workflow and returns what it produced.
func executeExecuteWorkflow(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if request.Workflows == nil {
		return nil, fmt.Errorf("node %q: this runtime cannot run sub-workflows", ir.Name)
	}
	items := input["main"]
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}

	// How to call is a property of the node rather than of an item, so it is read on
	// the first one. What to send is not among it: in a run for each item, a field
	// that the first item has no value for is a failure of that item alone.
	how, err := expression.Resolve(map[string]any{"mode": ir.Parameters["mode"], "itemsPerCall": ir.Parameters["itemsPerCall"]},
		expressionContext(items[0], input, request, 0))
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	mode := textValue(how["mode"], subworkflowWaitForCompletion)
	wait := mode != subworkflowFireAndForget && mode != subworkflowDetached

	if textValue(how["itemsPerCall"], "allItems") != "eachItem" {
		// The workflow to call, for all of the items, is the first one's too.
		parameters, err := expression.Resolve(ir.Parameters, expressionContext(items[0], input, request, 0))
		if err != nil {
			return nil, fmt.Errorf("node %q: item 1: %w", ir.Name, err)
		}
		// The declared fields are evaluated once per incoming item, because
		// that is what n8n's mapper means: one resolve against the first item
		// would send that item's values for all of them.
		sent, err := mappedSubworkflowItems(ir, items, input, request, parameters)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		produced, err := callSubworkflow(ctx, ir, request, parameters, sent, mode, 0)
		if err != nil {
			return nil, err
		}
		if !wait {
			// Fire and forget passes the incoming items through, so the branch
			// continues with what it had rather than with nothing.
			return workflow.NodeOutput{items}, nil
		}
		return workflow.NodeOutput{produced}, nil
	}

	// One call per item. The node is whole-batch, so a node that continues on
	// failure goes on past a failed item here and reports every item's
	// outcome, as n8n does inside its item loop; the runner routes the failed
	// ones. Without tolerance the first failure fails the node.
	out, ends := make([]workflow.Item, 0, len(items)), make([]int, 0, len(items))
	var outcomes engine.ItemOutcomes
	failed := false
	for index, item := range items {
		produced, err := callSubworkflowItem(ctx, ir, input, request, item, index, mode)
		if err != nil && !request.TolerateItemFailures {
			return nil, err
		}
		out = append(out, produced...)
		ends = append(ends, len(out))
		outcomes = append(outcomes, engine.ItemOutcome{Items: produced, Err: err})
		failed = failed || err != nil
	}
	if failed {
		return nil, outcomes
	}
	workflow.PairMade(ir.ID, items, out, ends)
	return workflow.NodeOutput{out}, nil
}

// callSubworkflowItem runs the called workflow for one item, resolving the
// node's parameters against it. Fire and forget passes the item through.
func callSubworkflowItem(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request, item workflow.Item, index int, mode string) ([]workflow.Item, error) {
	perItem, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
	if err != nil {
		return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
	}
	produced, err := callSubworkflow(ctx, ir, request, perItem, projectSubworkflowInput(perItem, []workflow.Item{item}), mode, index)
	if err != nil {
		return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
	}
	if mode == subworkflowFireAndForget || mode == subworkflowDetached {
		return []workflow.Item{item}, nil
	}
	// The run that made them let go of them, and here they are kept for as long
	// as the calls for the other items take.
	size := int64(0)
	for _, item := range produced {
		size += runmemory.Size(item.JSON)
	}
	if err := runmemory.Gather(ctx, size); err != nil {
		return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
	}
	return produced, nil
}

// mappedSubworkflowItems evaluates the declared input fields per incoming item.
//
// The fields are resolved from the node's raw parameters rather than from the
// already-resolved tree, so each item is mapped with its own `$json` — which is
// the whole point of the mapping.
func mappedSubworkflowItems(ir workflow.IRNode, items []workflow.Item, input workflow.NodeInput, request engine.Request, resolved map[string]any) ([]workflow.Item, error) {
	if fields, ok := resolved["inputFields"].(map[string]any); !ok || len(fields) == 0 {
		return items, nil
	}
	out := make([]workflow.Item, 0, len(items))
	for index, item := range items {
		fields, err := expression.Resolve(
			map[string]any{"inputFields": ir.Parameters["inputFields"]},
			expressionContext(item, input, request, index))
		if err != nil {
			return nil, fmt.Errorf("item %d: input fields: %w", request.ItemOffset+index+1, err)
		}
		out = append(out, projectSubworkflowInput(fields, []workflow.Item{item})...)
	}
	return out, nil
}

// projectSubworkflowInput replaces each item with the fields the caller
// declared.
//
// Declared keys only, and a declared key whose expression resolved to nothing
// arrives as null: n8n's mapper builds the item from the mapping, so a field
// the caller's expression could not produce is present and empty rather than
// missing, and a downstream `$json.x` reads null instead of failing to resolve.
// An undeclared key the caller's own items carried is not sent — the mapping is
// the contract, and passing the raw item through alongside it would send the
// very fields the mapping exists to replace.
func projectSubworkflowInput(parameters map[string]any, items []workflow.Item) []workflow.Item {
	fields, _ := parameters["inputFields"].(map[string]any)
	if len(fields) == 0 {
		return items
	}
	out := make([]workflow.Item, 0, len(items))
	for _, item := range items {
		projected := make(map[string]any, len(fields))
		for name, value := range fields {
			projected[name] = value
		}
		// The mapping is about fields; a file has no other way in.
		out = append(out, workflow.Item{JSON: projected, Binary: item.Binary})
	}
	return out
}

// WorkflowCall is one node in a document that names another workflow to run.
type WorkflowCall struct {
	// Node is the calling node itself, so a refusal can name it.
	Node workflow.Node
	// Target is the workflow the node names, read exactly as the executor will
	// read it: the plain text of the locator. Empty when the node names nothing
	// yet.
	Target string
	// Expression reports a locator whose value is only knowable at run time.
	Expression bool
}

// WorkflowCalls lists every node in a document that names another workflow to
// run.
//
// This is the one enumeration of "a node that calls a workflow", and it exists
// because there is more than one gate that has to know: activation refuses a
// call to a workflow that is not active, and an embed session's confinement is
// both minted from (DocumentReferences) and checked against (EmbedScopeIssues)
// the same reading. Two node types call another workflow — Execute Sub-workflow
// and the Workflow Tool an agent uses — and both name their target with the same
// locator key.
//
// When these walks were separate the Workflow Tool was missing from the
// confinement, so a guest editor could save a tool node naming any workflow in
// the tenant and run it with the tenant's authority. A node type added here is
// now a node type every gate knows about, which is the point.
func WorkflowCalls(document workflow.Document) []WorkflowCall {
	calls := make([]WorkflowCall, 0, 2)
	for _, node := range document.Nodes {
		if node.Type != ExecuteWorkflowNodeType && node.Type != WorkflowToolNodeType {
			continue
		}
		locator, _ := property.ReadLocator(node.Parameters["workflowId"])
		calls = append(calls, WorkflowCall{
			Node:       node,
			Target:     strings.TrimSpace(textValue(locator.Value, "")),
			Expression: expressionTarget(locator.Value),
		})
	}
	return calls
}

// expressionTarget reports a locator whose value is a template rather than a
// workflow ID.
//
// KilasFlow spells its expression marker as an explicit object; n8n spells it
// as a leading `=` on a plain string, and a document can still carry that
// spelling — it is what the importer translates, and both mean the same thing
// here. What matters to every gate reading this walk is that the text is not a
// workflow ID: looking it up as one refuses a call whose target is only
// knowable at run time, and the confinement walk would bound a name the run
// never uses.
func expressionTarget(value any) bool {
	if property.ExpressionMarker(value) {
		return true
	}
	text, _ := value.(string)
	return strings.HasPrefix(strings.TrimSpace(text), "=")
}

// SubworkflowCalls reads the workflows a document calls.
//
// For activation: a workflow whose document calls a workflow that is not active
// would activate cleanly and fail mid-run, so the store refuses it and this is
// the reading it refuses on.
//
// A node whose locator holds nothing is skipped rather than reported: the
// compiler already refuses an unset required locator at save time, and a
// half-built draft must not be the thing that blocks an unrelated activation.
//
// A node whose locator holds an expression is skipped for the same reason from
// the other side: its target is only knowable at run time, so there is no
// workflow to look up, and looking the template up as an ID refused the
// activation of every document that calls a sub-workflow dynamically.
func SubworkflowCalls(document workflow.Document) []repository.SubworkflowCall {
	var calls []repository.SubworkflowCall
	for _, call := range WorkflowCalls(document) {
		if call.Target == "" || call.Expression {
			continue
		}
		calls = append(calls, repository.SubworkflowCall{
			NodeID: call.Node.ID, NodeName: call.Node.Name, WorkflowID: call.Target,
		})
	}
	return calls
}

func callSubworkflow(ctx context.Context, ir workflow.IRNode, request engine.Request, parameters map[string]any, items []workflow.Item, mode string, index int) ([]workflow.Item, error) {
	// The locator's own value, never the object: the executor wants the
	// workflow ID, and a mode is how the user found it rather than part of it.
	locator, _ := property.ReadLocator(parameters["workflowId"])
	target := strings.TrimSpace(textValue(locator.Value, ""))
	if target == "" {
		return nil, fmt.Errorf("node %q: a sub-workflow call needs the workflow to run", ir.Name)
	}
	result, err := request.Workflows.InvokeWorkflow(ctx, request.Execution, engine.WorkflowCall{
		WorkflowID: target, Items: items, Detach: mode == subworkflowDetached,
		Wait: mode != subworkflowFireAndForget && mode != subworkflowDetached,
		Key:  fmt.Sprintf("%s/%d/%d", ir.ID, request.RunIndex, index),
	})
	var failed *engine.SubworkflowError
	switch {
	case err == nil:
		return result.Items, nil
	case !errors.As(err, &failed) && errors.Is(err, repository.ErrNotFound):
		// The lookup's own words are about a record, which tells the author
		// nothing. A sub-workflow that ran and could not find something keeps
		// its own error.
		return nil, fmt.Errorf("node %q: the sub-workflow %q is not active, or it no longer exists. Activate it, or choose another one", ir.Name, target)
	default:
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
}

// NamesCallFiles reports whether the input of a run of a called workflow can name the
// files on the caller's items: a call's does, and so does a retry of one, which counts
// as a run started by hand. In the input of any other run by hand the same key is
// whatever the person put there.
func NamesCallFiles(mode, retryOf string) bool {
	return mode == string(execution.TriggerSubworkflow) || mode == string(execution.TriggerManual) && retryOf != ""
}

// executeExecuteWorkflowTrigger emits the items the caller sent.
//
// The declared field list is not applied here. It describes what a caller ought
// to send, and enforcing it would mean dropping fields a caller did send —
// which turns a mismatched contract into silently missing data rather than a
// visible one. n8n behaves the same way: its trigger hands the caller's items
// through, and the caller's own field mapping (imported onto the Execute
// Sub-workflow node) is what shapes them.
func executeExecuteWorkflowTrigger(ctx context.Context, _ workflow.IRNode, _ workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A call sends a list; the trigger's input carries it under `items`. A run
	// started any other way — a manual test of the sub-workflow itself — has no
	// such key and emits whatever it was given, so the workflow stays testable
	// on its own.
	if list, ok := request.Input.JSON["items"].([]any); ok {
		items := make([]workflow.Item, 0, len(list))
		for _, entry := range list {
			fields, ok := entry.(map[string]any)
			if !ok {
				fields = map[string]any{"value": entry}
			}
			items = append(items, workflow.Item{JSON: fields})
		}
		if len(items) == 0 {
			items = []workflow.Item{{JSON: map[string]any{}}}
		}
		var files []any
		if NamesCallFiles(request.Execution.Mode, request.Execution.RetryOf) {
			files, _ = request.Input.JSON[chatfiles.RequestKey].([]any)
		}
		for _, entry := range files {
			file, ok := chatfiles.Read(entry)
			if !ok || file.ID == "" || file.Property == "" || file.Item < 0 || file.Item >= len(items) {
				return nil, fmt.Errorf("the files the caller sent arrived in a shape this trigger cannot read")
			}
			item := &items[file.Item]
			item.Binary = workflow.WithFile(item.Binary, file.Property, workflow.BinaryRef{ID: file.ID, FileName: file.Name, MediaType: file.MimeType, Size: file.Size})
		}
		return workflow.NodeOutput{items}, nil
	}
	return workflow.NodeOutput{{request.Input}}, nil
}
