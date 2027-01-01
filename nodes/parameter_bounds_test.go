package nodes_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// checkOnTheWayIn is what saving and activating a version check in a node.
func checkOnTheWayIn(validate, validateNew workflow.ConfigValidator, n workflow.Node) error {
	if validate != nil {
		if err := validate(n); err != nil {
			return err
		}
	}
	if validateNew != nil {
		return validateNew(n)
	}
	return nil
}

// A version that was active before these settings were checked ran with the
// node's default, or with the setting as it was. An upgrade must not stop it on
// its next webhook: only a version on its way in is held to the check. In a
// test of its own because every other one looks at a single node's validators.
func TestAnActiveVersionKeepsASettingThatIsRefusedNow(t *testing.T) {
	t.Parallel()
	registry := aiRegistry(t)
	model := map[string]any{"model": "llama3"}
	for name, test := range map[string]struct {
		nodeType    string
		parameters  map[string]any
		credentials map[string]string
		refused     string
	}{
		"agent":          {nodes.AgentNodeType, map[string]any{"prompt": "Go", "maxIterations": float64(150)}, nil, "maxIterations"},
		"model, tokens":  {nodes.ChatModelNodeType, map[string]any{"maxTokens": float64(0)}, nil, "maxTokens"},
		"model, timeout": {nodes.ChatModelNodeType, map[string]any{"options": map[string]any{"timeout": float64(-1)}}, nil, "timeout"},
		"parser":         {nodes.OutputParserNodeType, map[string]any{"jsonSchema": `{"type":"object","properties":{"to":{"$ref":"#/$defs/a"}},"$defs":{"a":{"type":"string"}}}`}, nil, "$ref"},
		"splitter":       {nodes.TextSplitterNodeType, map[string]any{"chunkSize": 1500.5}, nil, "chunkSize"},
		"vector table":   {nodes.VectorStorePGVectorNodeType, map[string]any{"mode": "getMany", "topK": float64(200)}, map[string]string{"postgres": "c"}, "topK"},
		"HTTP Request":   {"kilasflow.httpRequest", map[string]any{"method": "GET", "url": "https://example.test", "requestTimeoutSeconds": float64(-1)}, nil, "requestTimeoutSeconds"},
		"classifier":     {nodes.TextClassifierNodeType, map[string]any{"categories": map[string]any{"values": []any{map[string]any{"category": "a"}, map[string]any{"category": "b", "description": map[string]any{"mode": "expression", "value": "{{ $now }}"}}}}}, nil, "category 2: description must be a fixed value"},
		"extractor":      {nodes.InformationExtractorNodeType, map[string]any{"attributes": map[string]any{"values": []any{map[string]any{"name": map[string]any{"mode": "expression", "value": "{{ $json.n }}"}}}}}, nil, "attribute 1: name must be a fixed value"},
		"MCP Client":     {nodes.MCPClientToolNodeType, map[string]any{"serverUrl": "https://example.test/mcp", "requestTimeoutSeconds": "soon"}, nil, "requestTimeoutSeconds"},
		"Code":           {nodes.CodeNodeType, map[string]any{"code": "return items, nil", "scriptTimeoutSeconds": float64(0)}, nil, "scriptTimeoutSeconds"},
		"JavaScript":     {nodes.JSCodeNodeType, map[string]any{"jsCode": "return items;", "scriptTimeoutSeconds": float64(0)}, nil, "scriptTimeoutSeconds"},
		"Data table":     {nodes.DatastoreNodeType, datastoreRowParams("ds", nodes.DatastoreOperationGet, map[string]any{"limitPerInputRow": float64(0)}), nil, "limitPerInputRow"},
		"Redis memory":   {nodes.MemoryRedisChatNodeType, map[string]any{"sessionIdType": "customKey", "sessionKey": "s", "sessionTTL": 0.5}, map[string]string{nodes.RedisCredentialType: "c"}, "sessionTTL"},
		"embeddings":     {nodes.EmbeddingsNodeType, map[string]any{"model": "m", "timeout": float64(0)}, nil, "timeout"},
	} {
		if test.nodeType == nodes.ChatModelNodeType {
			for key, value := range model {
				test.parameters[key] = value
			}
		}
		definition, found := registry.Lookup(test.nodeType, workflow.V(1))
		if !found {
			t.Fatalf("%s is not registered", test.nodeType)
		}
		document := workflow.Node{ID: "n", Type: test.nodeType, TypeVersion: workflow.V(1), Parameters: test.parameters, Credentials: test.credentials}
		if definition.Validate != nil {
			if err := definition.Validate(document); err != nil {
				t.Errorf("%s: an active version stops: %v", name, err)
			}
		}
		if err := checkOnTheWayIn(definition.Validate, definition.ValidateNew, document); err == nil || !strings.Contains(err.Error(), test.refused) {
			t.Errorf("%s: on the way in: %v, want %s refused", name, err, test.refused)
		}
	}
}
