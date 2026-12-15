package workflow

import (
	"fmt"
	"strings"
)

// apiEndpointNodeType is the API Endpoint trigger. Like the chat trigger's
// uniqueness rule, its stream-node rule is a graph rule: the node's own
// Validate sees one node and cannot tell whether a name it lists exists.
const apiEndpointNodeType = "kilasflow.apiEndpoint"

// endpointStreamingMode is the API Endpoint response mode that streams the
// text AI nodes generate.
const endpointStreamingMode = "streaming"

// EndpointStreamNodes is the list of node names an API Endpoint's streaming
// answer is limited to, in the order written, each once. Empty means every AI
// node in the run streams. The compiler checks each name against the document
// and the webhook extractor resolves them to node IDs, so both read the list
// the same way.
func EndpointStreamNodes(parameters map[string]any) []string {
	options, _ := parameters["options"].(map[string]any)
	text, _ := options["streamNodes"].(string)
	var names []string
	seen := map[string]bool{}
	for _, part := range strings.Split(text, ",") {
		name := strings.TrimSpace(part)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// EndpointStreams reports whether an API Endpoint answers with a stream.
func EndpointStreams(parameters map[string]any) bool {
	mode, _ := parameters["responseMode"].(string)
	return mode == endpointStreamingMode
}

// validateEndpointStreamNodes refuses a streaming endpoint that names a node
// the workflow does not have. A misspelt name would otherwise stream nothing
// at all, and the caller would see only the final result with no sign why.
func validateEndpointStreamNodes(ir IR, issues *ValidationErrors) {
	names := make(map[string]bool, len(ir.Nodes))
	for _, node := range ir.Nodes {
		names[node.Name] = true
	}
	for index, node := range ir.Nodes {
		if node.Type != apiEndpointNodeType || !EndpointStreams(node.Parameters) {
			continue
		}
		var missing []string
		for _, name := range EndpointStreamNodes(node.Parameters) {
			if !names[name] {
				missing = append(missing, fmt.Sprintf("%q", name))
			}
		}
		if len(missing) == 0 {
			continue
		}
		issues.add(ValidationError{
			Code: ErrorInvalidConfig, Path: fmt.Sprintf("/nodes/%d/parameters/options/streamNodes", index), NodeID: node.ID,
			Message: fmt.Sprintf("Stream From Nodes names no node in this workflow: %s", strings.Join(missing, ", ")),
		})
	}
}
