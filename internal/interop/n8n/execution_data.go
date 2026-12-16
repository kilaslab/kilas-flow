package n8n

import (
	"fmt"
	"sort"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ExecutionDataNodeType mirrors nodes.ExecutionDataNodeType.
const ExecutionDataNodeType = "kilasflow.executionData"

// executionDataOperation is the one operation n8n's Execution Data node has:
// save the pairs on the execution. KilasFlow's node only saves, so it carries
// no operation parameter, and export writes this one back.
const executionDataOperation = "save"

// refuseUnsupportedExecutionDataOperation refuses an Execution Data node set
// to an operation other than saving. n8n publishes only "save"; a node naming
// another came from a build this server does not know, and importing it as a
// save would tag runs the author never asked to tag.
func refuseUnsupportedExecutionDataOperation(node Node) string {
	operation := stringParameter(node.Parameters, "operation")
	if operation == "" || operation == executionDataOperation {
		return ""
	}
	return fmt.Sprintf("this Execution Data node's operation is %q, and KilasFlow's Execution Data node only saves custom data; "+
		"it was imported as an unsupported placeholder so the workflow does not do something other than it was written to", operation)
}

// executionDataToKilas carries n8n's rows across unchanged in shape: both
// nodes keep dataToSave.values as key/value rows, and each cell keeps its
// expression. n8n's limits (ten pairs, 50-character keys, 255-character
// values) are the node's own here, so a row n8n would have cut or dropped is
// reported by the node's validation rather than here.
func executionDataToKilas(node Node) (map[string]any, []Unsupported) {
	issues := make([]Unsupported, 0)
	rows := make([]any, 0)
	container, _ := node.Parameters["dataToSave"].(map[string]any)
	values, _ := container["values"].([]any)
	for _, raw := range values {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		converted := map[string]any{}
		if key, present := row["key"]; present {
			converted["key"] = fromN8NValue(key)
		}
		if value, present := row["value"]; present {
			converted["value"] = fromN8NValue(value)
		}
		rows = append(rows, converted)
	}
	extra := make([]string, 0)
	for key := range node.Parameters {
		if key != "operation" && key != "dataToSave" {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)
	for _, key := range extra {
		issues = append(issues, Unsupported{
			Field:  key,
			Reason: fmt.Sprintf("the Execution Data parameter %q has no equivalent and was dropped", key),
		})
	}
	return map[string]any{"dataToSave": map[string]any{"values": rows}}, issues
}

func executionDataToN8N(node workflow.Node) (map[string]any, []Lossy) {
	rows := make([]any, 0)
	container, _ := node.Parameters["dataToSave"].(map[string]any)
	values, _ := container["values"].([]any)
	for _, raw := range values {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		converted := map[string]any{}
		if key, present := row["key"]; present {
			converted["key"] = toN8NValue(key)
		}
		if value, present := row["value"]; present {
			converted["value"] = toN8NValue(value)
		}
		rows = append(rows, converted)
	}
	return map[string]any{
		"operation":  executionDataOperation,
		"dataToSave": map[string]any{"values": rows},
	}, nil
}
