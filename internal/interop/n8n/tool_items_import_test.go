package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// `$json` in an n8n tool is the item its agent is answering, so the tools say so
// here, and say nothing of it on the way back.
func TestAnImportedToolReadsTheAgentsItem(t *testing.T) {
	t.Parallel()
	for source, parameters := range map[string]string{
		"n8n-nodes-base.httpRequestTool":           `{"toolDescription":"d","url":"=https://api.example.com/{{ $json.phone }}"}`,
		"@n8n/n8n-nodes-langchain.toolWorkflow":    `{"name":"look-up","description":"d","workflowId":{"__rl":true,"mode":"id","value":"={{ $workflow.id }}"}}`,
		"@n8n/n8n-nodes-langchain.toolHttpRequest": `{"toolDescription":"d","url":"https://api.example.com/"}`,
	} {
		imported, own := importOne(t, source, 1.1, parameters)
		if imported.Parameters["jsonSource"] != "agentItem" {
			t.Errorf("%s: parameters = %#v, want it to read the agent's item", source, imported.Parameters)
		}
		if name := imported.Parameters["toolName"]; strings.Contains(source, "toolWorkflow") && name != "look_up" {
			t.Errorf("the tool is called %v, which this server's tools refuse", name)
		}
		for _, issue := range own.Unsupported {
			if issue.Severity == n8n.SeverityBlocking {
				t.Errorf("%s: %+v", source, issue)
			}
		}
		exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{imported}}, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		for _, loss := range exported.Lossy {
			if loss.Field == "jsonSource" {
				t.Errorf("%s: the export reports %+v", source, loss)
			}
		}
	}
}

// Before version 2 a Workflow Tool sent what the model wrote as query, whole,
// and the author's own fields beside it.
func TestAnEarlyWorkflowToolSendsItsQuery(t *testing.T) {
	t.Parallel()
	for name, try := range map[string]struct {
		parameters string
		want       map[string]any
	}{
		"a text": {`{"name":"find","description":"d","workflowId":"={{ $workflow.id }}"}`, map[string]any{
			"query": expressionMarker("{{ $fromAI('query', 'The input to the tool', 'string') }}"),
		}},
		"the fields of an example": {`{"name":"find","description":"d","workflowId":"={{ $workflow.id }}","specifyInputSchema":true,"jsonSchemaExample":"{\"city\":\"x\",\"count\":1}"}`, map[string]any{
			"query": expressionMarker("{{ ({ 'city': $fromAI('city', '', 'string'), 'count': $fromAI('count', '', 'number') }) }}"),
		}},
		"a description with an example in it": {`{"name":"find","description":"d","workflowId":"={{ $workflow.id }}","specifyInputSchema":true,"schemaType":"manual","inputSchema":"{\"type\":\"object\",\"properties\":{\"filter\":{\"type\":\"string\",\"description\":\"like {{{\\\"a\\\":1}}}\"}}}"}`, map[string]any{
			"query": expressionMarker("{{ ({ 'filter': $fromAI('filter', 'like { { {\"a\":1} } }', 'string') }) }}"),
		}},
		"the author's fields": {`{"name":"find","description":"d","workflowId":"={{ $workflow.id }}","fields":{"values":[{"name":"chat","stringValue":"={{ $json.chatId }}"},{"name":"limit","type":"numberValue","numberValue":5}]}}`, map[string]any{
			"query": expressionMarker("{{ $fromAI('query', 'The input to the tool', 'string') }}"),
			"chat":  expressionMarker("{{ $json.chatId }}"),
			"limit": 5.0,
		}},
	} {
		imported, own := importOne(t, "@n8n/n8n-nodes-langchain.toolWorkflow", 1.2, try.parameters)
		inputs, _ := imported.Parameters["workflowInputs"].(map[string]any)
		if !reflect.DeepEqual(inputs["value"], try.want) {
			t.Errorf("%s: inputs = %#v, want %#v", name, inputs["value"], try.want)
		}
		if len(own.Unsupported) != 0 {
			t.Errorf("%s: issues = %+v, want none", name, own.Unsupported)
		}
	}
}
