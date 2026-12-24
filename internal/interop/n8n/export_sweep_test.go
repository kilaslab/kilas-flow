package n8n_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// exportOf is one node as the export writes it, and what was reported on it.
func exportOf(t *testing.T, catalogue workflow.Catalog, exported workflow.Node) (n8n.Node, []n8n.Lossy) {
	t.Helper()
	result, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{exported}}, catalogue)
	if err != nil {
		t.Fatal(err)
	}
	return result.Document.Nodes[0], result.Lossy
}

// leftOutOfExports are fields the export drops without a line in its report,
// each for a reason a reader of the report would not miss.
var leftOutOfExports = map[string][]string{
	// Fields from before the one the form shows now, which wins.
	"kilasflow.agent": {"systemPrompt"}, "kilasflow.calculatorTool": {"expression"}, "kilasflow.memoryBuffer": {"sessionId"},
	// The report says the whole operation has no equal.
	"kilasflow.crypto": {"password", "passwordHash"}, "kilasflow.datastore": {"counterColumn"}, "kilasflow.respondToWebhook": {"channel", "firstEvent"},
	"kilasflow.vectorStore": {"queryVector", "ids"},
	// One of several fields is used at a time, and the form shows them all.
	"kilasflow.foreignCode": {"mode", "jsCode", "pythonCode"}, "kilasflow.mcpClientTool": {"excludeTools"}, "kilasflow.outputParser": {"exampleJson"},
	"kilasflow.stopAndError": {"errorObject"}, "kilasflow.vectorStorePinecone": {"toolName"},
	// A transaction's values are in its statements.
	"kilasflow.postgres": {"parameters"}, "kilasflow.mysql": {"parameters"},
	// The original is what goes back.
	"kilasflow.unsupported": {"originalType"},
	// This server's own setting for repeated deliveries.
	"kilasflow.webhook": {"deliveryIdHeader"},
}

// Every node type of the catalogue, with each of its operations and the fields
// that operation shows, goes out with no null and no marker of this server's,
// and a text somebody filled in is in the file or in the report.
func TestNoExportLosesAFieldInSilence(t *testing.T) {
	t.Parallel()
	const filled = "written_in_"
	catalogue := registry(t)
	for _, definition := range catalogue.List() {
		version := definition.Version.String()
		for _, chosen := range selectorChoices(definition) {
			parameters := map[string]any{}
			for key, value := range chosen {
				parameters[key] = value
			}
			// A field may show another, which may show one more.
			for range 3 {
				for _, parameter := range definition.Parameters {
					if _, set := parameters[parameter.Key]; set || !property.VisibleProperty(parameter, parameters, version) {
						continue
					}
					switch {
					case parameter.Default != nil && parameter.Default != "":
						parameters[parameter.Key] = parameter.Default
					case len(parameter.Options) > 0:
						parameters[parameter.Key] = parameter.Options[0].Value
					case parameter.Kind == node.PropertyJSON:
						parameters[parameter.Key] = `{"` + filled + parameter.Key + `":1}`
					case parameter.Kind == node.PropertyString || parameter.Kind == property.KindResourceLocator:
						parameters[parameter.Key] = filled + parameter.Key
					}
				}
			}
			exported, lossy := exportOf(t, catalogue, workflow.Node{ID: "a", Name: "N", Type: definition.Type, TypeVersion: definition.Version, Parameters: parameters})
			if exported.Type == definition.Type {
				// n8n has no such node, and the report says so.
				continue
			}
			name := fmt.Sprintf("%s %s %v", definition.Type, version, chosen)
			for _, place := range unreadableIn(exported.Parameters, "") {
				t.Errorf("%s: %s", name, place)
			}
			encoded, _ := json.Marshal(exported.Parameters)
			for key, value := range parameters {
				if text, _ := value.(string); !strings.Contains(text, filled+key) || strings.Contains(string(encoded), filled+key) ||
					slices.Contains(leftOutOfExports[definition.Type], key) ||
					slices.ContainsFunc(lossy, func(loss n8n.Lossy) bool { return strings.Contains(loss.Field+loss.Reason, key) }) {
					continue
				}
				t.Errorf("%s: %s is neither in the file nor in the report", name, key)
			}
		}
	}
}

// selectorChoices are the ways to choose what a node does.
func selectorChoices(definition node.Definition) []map[string]any {
	choices := []map[string]any{{}}
	for _, parameter := range definition.Parameters {
		if !slices.Contains([]string{"resource", "operation", "mode", "action", "schemaType", "bodyType", "promptType", "respondWith", "messageType"}, parameter.Key) ||
			len(parameter.Options) == 0 {
			continue
		}
		next := make([]map[string]any, 0, len(choices))
		for _, chosen := range choices {
			if _, set := chosen[parameter.Key]; set || !property.VisibleProperty(parameter, chosen, definition.Version.String()) {
				next = append(next, chosen)
				continue
			}
			for _, option := range parameter.Options {
				with := map[string]any{parameter.Key: option.Value}
				for key, value := range chosen {
					with[key] = value
				}
				next = append(next, with)
			}
		}
		choices = next
	}
	return choices
}

// unreadableIn are the places in an exported value that hold what n8n's nodes
// do not read: a null, or an expression in this server's spelling.
func unreadableIn(value any, at string) []string {
	switch typed := value.(type) {
	case nil:
		if at == "" {
			return nil
		}
		return []string{at + " is null"}
	case map[string]any:
		if typed["mode"] == "expression" {
			return []string{at + " is an expression marker"}
		}
		var found []string
		for key, nested := range typed {
			found = append(found, unreadableIn(nested, at+"."+key)...)
		}
		return found
	case []any:
		var found []string
		for index, nested := range typed {
			found = append(found, unreadableIn(nested, fmt.Sprintf("%s[%d]", at, index))...)
		}
		return found
	}
	return nil
}
