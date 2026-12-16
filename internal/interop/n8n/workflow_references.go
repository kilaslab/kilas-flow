package n8n

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// WorkflowToolNodeType is the AI workflow tool's canonical type.
const WorkflowToolNodeType = "kilasflow.workflowTool"

// ImportOptions carries what the importer cannot know from the n8n JSON alone.
type ImportOptions struct {
	// WorkflowIDs maps an n8n workflow ID to the KilasFlow workflow that
	// stands in for it. An Execute Workflow node or a workflow tool that
	// calls a mapped ID imports calling the KilasFlow workflow instead, so a
	// set of workflows can be moved together: import the sub-workflows
	// first, then the callers with the IDs they were given. The caller is
	// trusted to have checked that each KilasFlow workflow exists.
	WorkflowIDs map[string]string
}

// ImportWith is Import with options.
func ImportWith(payload []byte, catalog workflow.Catalog, options ImportOptions) (ImportResult, error) {
	result, err := importDocument(payload, catalog, true)
	if err != nil {
		return ImportResult{}, err
	}
	result.WorkflowReferences = workflowReferences(result.Document, options.WorkflowIDs)
	resolveWorkflowReferences(&result, options.WorkflowIDs)
	return result, nil
}

// ImportFragmentWith is ImportFragment with options.
func ImportFragmentWith(payload []byte, catalog workflow.Catalog, options ImportOptions) (ImportResult, error) {
	result, err := ImportFragment(payload, catalog)
	if err != nil {
		return ImportResult{}, err
	}
	result.WorkflowReferences = workflowReferences(result.Document, options.WorkflowIDs)
	resolveWorkflowReferences(&result, options.WorkflowIDs)
	return result, nil
}

// WorkflowReference is one n8n workflow ID that sub-workflow calls in an
// imported document name, so a caller can offer to map it before importing.
type WorkflowReference struct {
	// N8NWorkflowID is the ID as the map takes it: read from a locator, a
	// string or an n8n workflow URL.
	N8NWorkflowID string `json:"n8nWorkflowId" doc:"The n8n workflow ID, as a workflowIds key takes it"`
	// Nodes are the Execute Workflow nodes, workflow tools and KilasFlow
	// nodes that name it, in document order.
	Nodes []WorkflowReferenceNode `json:"nodes" doc:"The Execute Workflow nodes, workflow tools and KilasFlow nodes that name it"`
	// WorkflowID is the KilasFlow workflow the request's map sends it to,
	// empty when the map does not name it.
	WorkflowID string `json:"workflowId,omitempty" doc:"The KilasFlow workflow the request's workflowIds map sends this ID to; absent when unmapped"`
}

// WorkflowReferenceNode is one node that calls a referenced workflow.
type WorkflowReferenceNode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// workflowReferences lists the n8n workflow IDs the document's sub-workflow
// calls name, by the rule resolveWorkflowReferences maps them by, so what is
// offered for mapping is exactly what a map would change. Each ID is listed
// once, in the order it first appears. It reads the document before the map
// rewrites it.
func workflowReferences(document workflow.Document, mapped map[string]string) []WorkflowReference {
	references := []WorkflowReference{}
	index := map[string]int{}
	for _, node := range document.Nodes {
		for _, slot := range workflowReferenceSlots(node) {
			id := n8nWorkflowReferenceID(slot.read())
			if id == "" {
				continue
			}
			at, seen := index[id]
			if !seen {
				at = len(references)
				index[id] = at
				references = append(references, WorkflowReference{N8NWorkflowID: id, WorkflowID: mapped[id]})
			}
			nodes := references[at].Nodes
			if len(nodes) > 0 && nodes[len(nodes)-1].ID == node.ID {
				// One node naming the same workflow twice is listed once.
				continue
			}
			references[at].Nodes = append(nodes, WorkflowReferenceNode{ID: node.ID, Name: node.Name})
		}
	}
	return references
}

// resolveWorkflowReferences points each workflow reference whose n8n ID is
// mapped at its KilasFlow workflow, and drops what the import said about that
// reference: it no longer names a workflow on another server. An expression,
// a reference that names no ID, and an ID the map lacks are left as they
// were, with their report.
func resolveWorkflowReferences(result *ImportResult, mapped map[string]string) {
	if len(mapped) == 0 {
		return
	}
	resolved := map[string]map[string]bool{}
	for index := range result.Document.Nodes {
		node := &result.Document.Nodes[index]
		for _, slot := range workflowReferenceSlots(*node) {
			id := n8nWorkflowReferenceID(slot.read())
			target, ok := mapped[id]
			if id == "" || !ok {
				continue
			}
			slot.write(target)
			if resolved[node.ID] == nil {
				resolved[node.ID] = map[string]bool{}
			}
			resolved[node.ID][slot.field] = true
		}
	}
	if len(resolved) == 0 {
		return
	}
	kept := result.Unsupported[:0]
	for _, issue := range result.Unsupported {
		if resolved[issue.NodeID][issue.Field] {
			continue
		}
		kept = append(kept, issue)
	}
	result.Unsupported = kept
}

// workflowReferenceSlot is one parameter of an imported node that names
// another workflow by ID, with the issue field the import reports it under.
type workflowReferenceSlot struct {
	field string
	read  func() any
	write func(target string)
}

// workflowReferenceSlots are the parameters of a node that name a workflow:
// the workflow a sub-workflow call or a workflow tool runs, and the workflow
// a KilasFlow node acts on or lists the executions of.
func workflowReferenceSlots(node workflow.Node) []workflowReferenceSlot {
	parameters := node.Parameters
	if parameters == nil {
		return nil
	}
	locator := workflowReferenceSlot{
		field: "workflowId",
		read:  func() any { return parameters["workflowId"] },
		write: func(target string) {
			parameters["workflowId"] = property.WriteLocator(property.Locator{Mode: "id", Value: target})
		},
	}
	switch node.Type {
	case ExecuteWorkflowNodeType, WorkflowToolNodeType:
		return []workflowReferenceSlot{locator}
	case KilasFlowNodeType:
		slots := []workflowReferenceSlot{}
		if _, present := parameters["workflowId"]; present {
			slots = append(slots, locator)
		}
		if filters, isObject := parameters["filters"].(map[string]any); isObject {
			slots = append(slots, workflowReferenceSlot{
				field: "filters.workflowId",
				read:  func() any { return filters["workflowId"] },
				write: func(target string) { filters["workflowId"] = target },
			})
		}
		return slots
	}
	return nil
}

// n8nWorkflowReferenceID is the n8n workflow ID an imported call names: the
// locator's or string's value, or the ID inside an n8n workflow URL
// (https://host/workflow/<id>). An expression names none.
func n8nWorkflowReferenceID(value any) string {
	text := ""
	if locator, ok := property.ReadLocator(value); ok {
		text, _ = locator.Value.(string)
	} else {
		text, _ = value.(string)
	}
	text = strings.TrimSpace(text)
	if text == "" || strings.HasPrefix(text, "=") || strings.Contains(text, "{{") {
		return ""
	}
	if index := strings.Index(text, "/workflow/"); index >= 0 && strings.Contains(text, "://") {
		rest := text[index+len("/workflow/"):]
		if cut := strings.IndexAny(rest, "/?#"); cut >= 0 {
			rest = rest[:cut]
		}
		return rest
	}
	return text
}
