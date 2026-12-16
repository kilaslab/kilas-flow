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
	resolveWorkflowReferences(&result, options.WorkflowIDs)
	return result, nil
}

// ImportFragmentWith is ImportFragment with options.
func ImportFragmentWith(payload []byte, catalog workflow.Catalog, options ImportOptions) (ImportResult, error) {
	result, err := ImportFragment(payload, catalog)
	if err != nil {
		return ImportResult{}, err
	}
	resolveWorkflowReferences(&result, options.WorkflowIDs)
	return result, nil
}

// resolveWorkflowReferences points each sub-workflow call whose n8n ID is
// mapped at its KilasFlow workflow, and drops what the import said about that
// ID: it no longer names a workflow on another server. An expression, a call
// that names no ID, and an ID the map lacks are left as they were, with
// their report.
func resolveWorkflowReferences(result *ImportResult, mapped map[string]string) {
	if len(mapped) == 0 {
		return
	}
	resolved := map[string]bool{}
	for index := range result.Document.Nodes {
		node := &result.Document.Nodes[index]
		if node.Type != ExecuteWorkflowNodeType && node.Type != WorkflowToolNodeType {
			continue
		}
		id := n8nWorkflowReferenceID(node.Parameters["workflowId"])
		target, ok := mapped[id]
		if id == "" || !ok {
			continue
		}
		node.Parameters["workflowId"] = property.WriteLocator(property.Locator{Mode: "id", Value: target})
		resolved[node.ID] = true
	}
	if len(resolved) == 0 {
		return
	}
	kept := result.Unsupported[:0]
	for _, issue := range result.Unsupported {
		if resolved[issue.NodeID] && issue.Field == "workflowId" {
			continue
		}
		kept = append(kept, issue)
	}
	result.Unsupported = kept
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
