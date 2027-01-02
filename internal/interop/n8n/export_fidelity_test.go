package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// What an export writes is what n8n's node of that type reads, under the type
// that does the same thing there.
func TestAnExportIsTheNodeN8nHasForIt(t *testing.T) {
	t.Parallel()
	const (
		embeddings = "kilasflow.embeddings"
		parser     = "kilasflow.outputParser"
		langchain  = "@n8n/n8n-nodes-langchain."
	)
	catalogue := registry(t)
	for name, test := range map[string]struct {
		nodeType   string
		parameters map[string]any
		wantType   string
		wantAt     float64
		want       map[string]any
		reported   []string
	}{
		"http, a JSON body never written": {"kilasflow.httpRequest", map[string]any{"method": "POST", "url": "https://example.com", "sendBody": true, "bodyType": "json"},
			"n8n-nodes-base.httpRequest", 4.2, map[string]any{"method": "POST", "url": "https://example.com", "options": map[string]any{}, "sendBody": true, "contentType": "json", "specifyBody": "json"}, nil},

		"embeddings, OpenAI": {embeddings, map[string]any{"model": "text-embedding-3-large", "baseUrl": "https://api.openai.com/v1", "timeout": 60000.0},
			langchain + "embeddingsOpenAi", 1.2, map[string]any{"model": "text-embedding-3-large", "options": map[string]any{}}, nil},
		"embeddings, another address": {embeddings, map[string]any{"model": "m", "baseUrl": "https://openrouter.ai/api/v1", "mode": "cluster", "timeout": 5000.0},
			langchain + "embeddingsOpenAi", 1.2, map[string]any{"model": "m", "options": map[string]any{"baseURL": "https://openrouter.ai/api/v1"}}, []string{"timeout"}},
		"embeddings, Ollama": {embeddings, map[string]any{"model": "nomic-embed-text", "baseUrl": "http://localhost:11434/v1", "mode": "cluster"},
			langchain + "embeddingsOllama", 1, map[string]any{"model": "nomic-embed-text"}, nil},
		"embeddings, Ollama elsewhere": {embeddings, map[string]any{"baseUrl": "http://ollama.internal:11434/v1/"},
			langchain + "embeddingsOllama", 1, map[string]any{"model": "text-embedding-3-small"}, []string{"baseUrl"}},
		"embeddings, Gemini": {embeddings, map[string]any{"model": "gemini-embedding-001", "baseUrl": "https://generativelanguage.googleapis.com/v1beta/openai"},
			langchain + "embeddingsGoogleGemini", 1, map[string]any{"modelName": "models/gemini-embedding-001"}, nil},

		"parser, a list of texts": {parser, map[string]any{"schemaType": "itemList", "jsonSchema": `{"type":"string"}`, "maxRetries": 0.0},
			langchain + "outputParserItemList", 1, map[string]any{"options": map[string]any{}}, nil},
		"parser, a list of texts asked for again": {parser, map[string]any{"schemaType": "itemList", "jsonSchema": `{"type":"string"}`, "maxRetries": 2.0},
			langchain + "outputParserItemList", 1, map[string]any{"options": map[string]any{}}, []string{"maxRetries"}},
		"parser, a list of objects": {parser, map[string]any{"schemaType": "itemList", "jsonSchema": `{"type":"object"}`, "maxRetries": 0.0},
			langchain + "outputParserStructured", 1.3, map[string]any{"schemaType": "manual", "autoFix": false,
				"inputSchema": "{\n  \"items\": {\n    \"type\": \"object\"\n  },\n  \"type\": \"array\"\n}"}, nil},
		"parser, a list of what an expression says": {parser, map[string]any{"schemaType": "itemList", "jsonSchema": map[string]any{"mode": "expression", "value": "{{ $json.schema }}"}, "maxRetries": 0.0},
			langchain + "outputParserStructured", 1.3, map[string]any{"schemaType": "manual", "autoFix": false}, []string{"jsonSchema"}},
		"parser, the schema alone": {parser, map[string]any{"jsonSchema": map[string]any{"type": "object"}, "maxRetries": 0.0},
			langchain + "outputParserStructured", 1.3, map[string]any{"schemaType": "manual", "autoFix": false, "inputSchema": "{\n  \"type\": \"object\"\n}"}, nil},
		"parser, nothing": {parser, map[string]any{"schemaType": "exampleJson", "maxRetries": 0.0},
			langchain + "outputParserStructured", 1.3, map[string]any{"schemaType": "fromJson", "autoFix": false}, []string{"exampleJson"}},

		"SQL, a query": {"kilasflow.postgres", map[string]any{"operation": "query", "statement": "SELECT * FROM people WHERE id = $1", "parameters": "[7]"},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "SELECT * FROM people WHERE id = $1", "options": map[string]any{"queryReplacement": "7"}}, nil},
		"SQL, MySQL's placeholders": {"kilasflow.mysql", map[string]any{"operation": "execute", "executeStatement": "UPDATE people SET name = ? WHERE id = ?", "parameters": `["Ani",7]`},
			"n8n-nodes-base.mySql", 2.5, map[string]any{"operation": "executeQuery", "query": "UPDATE people SET name = $1 WHERE id = $2", "options": map[string]any{"queryReplacement": "Ani,7"}}, nil},
		"SQL, a question mark in a text": {"kilasflow.mysql", map[string]any{"statement": "SELECT 'ok?' WHERE 1 = ?", "parameters": "[1]"},
			"n8n-nodes-base.mySql", 2.5, map[string]any{"operation": "executeQuery", "query": "SELECT 'ok?' WHERE 1 = ?", "options": map[string]any{"queryReplacement": "1"}}, []string{"statement"}},
		"SQL, a question mark in an expression": {"kilasflow.mysql", map[string]any{"statement": map[string]any{"mode": "expression", "value": "SELECT {{ $json.a ? 'x' : 'y' }} WHERE id = ? AND b = {{ $json.b ?? 1 }} LIMIT ?"}, "parameters": "[1,2]"},
			"n8n-nodes-base.mySql", 2.5, map[string]any{"operation": "executeQuery", "query": "=SELECT {{ $json.a ? 'x' : 'y' }} WHERE id = $1 AND b = {{ $json.b ?? 1 }} LIMIT $2", "options": map[string]any{"queryReplacement": "1,2"}}, nil},
		"SQL, a question mark beside a quoted expression": {"kilasflow.mysql", map[string]any{"statement": map[string]any{"mode": "expression", "value": "SELECT '{{ $json.a ? 1 : 2 }}' WHERE id = ?"}, "parameters": "[1]"},
			"n8n-nodes-base.mySql", 2.5, map[string]any{"operation": "executeQuery", "query": "=SELECT '{{ $json.a ? 1 : 2 }}' WHERE id = ?", "options": map[string]any{"queryReplacement": "1"}}, []string{"statement"}},
		"SQL, large numbers": {"kilasflow.postgres", map[string]any{"statement": "SELECT $1, $2, $3, $4", "parameters": "[123456789, 9007199254740993, 0.000001, true]"},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "SELECT $1, $2, $3, $4", "options": map[string]any{"queryReplacement": "123456789,9007199254740993,0.000001,true"}}, nil},
		"SQL, a large number in a list": {"kilasflow.postgres", map[string]any{"statement": "SELECT $1", "parameters": []any{123456789.0}},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "SELECT $1", "options": map[string]any{"queryReplacement": "123456789"}}, nil},
		"SQL, null": {"kilasflow.postgres", map[string]any{"statement": "SELECT $1, $2", "parameters": "[1, null]"},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "SELECT $1, $2", "options": map[string]any{}}, []string{"parameters"}},
		"SQL, an object": {"kilasflow.postgres", map[string]any{"statement": "SELECT $1", "parameters": `[{"a":1}]`},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "SELECT $1", "options": map[string]any{}}, []string{"parameters"}},
		"SQL, an empty text": {"kilasflow.postgres", map[string]any{"statement": "SELECT $1, $2", "parameters": `["", "b"]`},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "SELECT $1, $2", "options": map[string]any{}}, []string{"parameters"}},
		"SQL, a transaction with comments": {"kilasflow.postgres", map[string]any{"operation": "transaction", "statements": `[{"sql":"DELETE FROM a -- all of it"},{"sql":" ; "},{"sql":"-- first\nDELETE FROM b"}]`},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "DELETE FROM a -- all of it\n;\n-- first\nDELETE FROM b;", "options": map[string]any{"queryBatching": "transaction"}}, nil},
		"SQL, a transaction of nothing": {"kilasflow.postgres", map[string]any{"operation": "transaction", "statements": `[{"sql":""}]`},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "options": map[string]any{}}, []string{"statements"}},
		"SQL, a transaction": {"kilasflow.postgres", map[string]any{"operation": "transaction", "statements": `[{"sql":"DELETE FROM a;"},{"sql":"DELETE FROM b"}]`},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "DELETE FROM a;\nDELETE FROM b;", "options": map[string]any{"queryBatching": "transaction"}}, nil},
		"SQL, a transaction with values": {"kilasflow.postgres", map[string]any{"operation": "transaction", "statements": `[{"sql":"DELETE FROM a WHERE id = $1","parameters":[1]}]`},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "DELETE FROM a WHERE id = $1;", "options": map[string]any{"queryBatching": "transaction"}}, []string{"statements"}},

		"set, JSON": {"kilasflow.set", map[string]any{"mode": "raw", "jsonOutput": `{"a":1}`, "include": "none"},
			"n8n-nodes-base.set", 3.4, map[string]any{"mode": "raw", "jsonOutput": `{"a":1}`, "includeOtherFields": false, "assignments": map[string]any{"assignments": []any{}}, "options": map[string]any{}}, nil},
		"respond, JSON": {"kilasflow.respondToWebhook", map[string]any{"respondWith": "json", "responseBodyJSON": map[string]any{"mode": "expression", "value": "{{ $json }}"}},
			"n8n-nodes-base.respondToWebhook", 1.1, map[string]any{"respondWith": "json", "responseBody": "={{ $json }}", "options": map[string]any{}}, nil},
		"respond, events": {"kilasflow.respondToWebhook", map[string]any{"respondWith": "eventStream", "channel": "a"},
			"n8n-nodes-base.respondToWebhook", 1.1, map[string]any{"respondWith": "eventStream", "options": map[string]any{}}, []string{"respondWith"}},
		"extract, JSON": {"kilasflow.extractFromFile", map[string]any{"operation": "json", "destinationKey": "data"},
			"n8n-nodes-base.extractFromFile", 1, map[string]any{"operation": "fromJson", "destinationKey": "data"}, nil},
		"extract, base64": {"kilasflow.extractFromFile", map[string]any{"operation": "binarytoproperty", "base64As": "text"},
			"n8n-nodes-base.extractFromFile", 1, map[string]any{"operation": "binaryToPropery"}, nil},
		"extract, base64 in an object": {"kilasflow.extractFromFile", map[string]any{"operation": "binaryToProperty"},
			"n8n-nodes-base.extractFromFile", 1, map[string]any{"operation": "binaryToPropery"}, []string{"base64As"}},
		"extract, this node's default": {"kilasflow.extractFromFile", nil, "n8n-nodes-base.extractFromFile", 1, map[string]any{"operation": "pdf"}, nil},

		"SQL, values from one expression": {"kilasflow.postgres", map[string]any{"statement": "SELECT $1", "parameters": map[string]any{"mode": "expression", "value": "{{ JSON.stringify([$json.a]) }}"}},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "SELECT $1", "options": map[string]any{}}, []string{"parameters"}},
		"SQL, limits of this server's": {"kilasflow.postgres", map[string]any{"statement": "SELECT 1", "maxRows": 5.0, "statementTimeoutSeconds": 3.0},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "SELECT 1", "options": map[string]any{}}, []string{"statementTimeoutSeconds", "maxRows"}},
		"SQL, the limits as they were": {"kilasflow.postgres", map[string]any{"statement": "SELECT 1", "maxRows": 10000.0, "statementTimeoutSeconds": 30.0},
			"n8n-nodes-base.postgres", 2.7, map[string]any{"operation": "executeQuery", "query": "SELECT 1", "options": map[string]any{}}, nil},
		"set, copies": {"kilasflow.set", map[string]any{"mode": "raw", "jsonOutput": `{"a":1}`, "duplicateItem": true, "duplicateCount": 3.0},
			"n8n-nodes-base.set", 3.4, map[string]any{"mode": "raw", "jsonOutput": `{"a":1}`, "duplicateItem": true, "duplicateCount": 2.0, "includeOtherFields": true, "assignments": map[string]any{"assignments": []any{}}, "options": map[string]any{}}, []string{"duplicateItem"}},
		"set, one copy": {"kilasflow.set", map[string]any{"mode": "raw", "jsonOutput": `{"a":1}`, "duplicateItem": true, "duplicateCount": 1.0},
			"n8n-nodes-base.set", 3.4, map[string]any{"mode": "raw", "jsonOutput": `{"a":1}`, "includeOtherFields": true, "assignments": map[string]any{"assignments": []any{}}, "options": map[string]any{}}, nil},
		"webhook, several methods": {"kilasflow.webhook", map[string]any{"path": "a", "multipleMethods": true, "httpMethods": []any{"GET", "PUT"}},
			"n8n-nodes-base.webhook", 2.1, map[string]any{"path": "a", "multipleMethods": true, "httpMethod": []any{"GET", "PUT"}, "responseMode": "onReceived", "options": map[string]any{}}, nil},
		"webhook, one method beside a list switched off": {"kilasflow.webhook", map[string]any{"path": "a", "httpMethod": "POST", "multipleMethods": false, "httpMethods": []any{"GET", "PUT"}},
			"n8n-nodes-base.webhook", 2, map[string]any{"path": "a", "httpMethod": "POST", "responseMode": "onReceived", "options": map[string]any{}}, nil},
		"webhook, a filter": {"kilasflow.webhook", map[string]any{"path": "a", "triggerFilter": []any{map[string]any{"field": "{{ $json.body.a }}", "operator": "equals", "value": "1"}}},
			"n8n-nodes-base.webhook", 2, map[string]any{"path": "a", "httpMethod": "GET", "responseMode": "onReceived", "options": map[string]any{}}, []string{"triggerFilter"}},
		"webhook, an empty filter": {"kilasflow.webhook", map[string]any{"path": "a", "triggerFilter": []any{}, "deliveryIdHeader": " "},
			"n8n-nodes-base.webhook", 2, map[string]any{"path": "a", "httpMethod": "GET", "responseMode": "onReceived", "options": map[string]any{}}, nil},
		"MCP, a time limit": {"kilasflow.mcpClientTool", map[string]any{"serverUrl": "https://mcp.example/mcp", "toolDescription": "d", "requestTimeoutSeconds": 45.0},
			langchain + "mcpClientTool", 1.2, map[string]any{"endpointUrl": "https://mcp.example/mcp", "description": "d", "serverTransport": "httpStreamable", "include": "all", "options": map[string]any{"timeout": 45000.0}}, nil},
		"memory, a key and no type": {"kilasflow.memoryBuffer", map[string]any{"sessionKey": "k", "maxAgeMinutes": 5.0},
			langchain + "memoryBufferWindow", 1.3, map[string]any{"sessionIdType": "customKey", "sessionKey": "k"}, []string{"maxAgeMinutes"}},

		"OpenAI app, another address": {"kilasflow.openAi", map[string]any{"resource": "text", "operation": "message", "baseUrl": "https://proxy.example/v1"},
			langchain + "openAi", 1.8, map[string]any{"resource": "text", "operation": "message"}, []string{"baseUrl"}},
		"summary, a named text": {"kilasflow.chainSummarization", map[string]any{"textToSummarize": "={{ $json.body }}"},
			langchain + "chainSummarization", 2.1, map[string]any{"operationMode": "nodeInputJson"}, []string{"textToSummarize"}},
		"a tool's own name": {"kilasflow.thinkTool", map[string]any{"toolName": "ponder", "toolDescription": "think"},
			langchain + "toolThink", 1.1, map[string]any{"description": "think"}, []string{"toolName"}},
		"a sub-workflow not chosen": {"kilasflow.executeWorkflow", nil,
			"n8n-nodes-base.executeWorkflow", 1.2, map[string]any{"workflowId": map[string]any{"__rl": true, "mode": "id", "value": ""}, "options": map[string]any{}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			exported, lossy := exportOf(t, catalogue, workflow.Node{ID: "a", Name: "N", Type: test.nodeType, TypeVersion: workflow.V(1), Parameters: test.parameters})
			if exported.Type != test.wantType || exported.TypeVersion != test.wantAt {
				t.Errorf("exported as %s %v, want %s %v", exported.Type, exported.TypeVersion, test.wantType, test.wantAt)
			}
			if !reflect.DeepEqual(exported.Parameters, test.want) {
				t.Errorf("parameters = %#v,\nwant %#v", exported.Parameters, test.want)
			}
			var fields []string
			for _, loss := range lossy {
				fields = append(fields, loss.Field)
			}
			if !reflect.DeepEqual(fields, test.reported) {
				t.Errorf("reported %+v, want %v", lossy, test.reported)
			}
		})
	}
}

// An imported node keeps the number n8n gave it, and one whose address or schema
// changed since goes back as another n8n node, which has numbers of its own.
func TestAnExportAsAnotherNodeHasAVersionOfThatNode(t *testing.T) {
	t.Parallel()
	const langchain = "@n8n/n8n-nodes-langchain."
	for name, test := range map[string]struct {
		source     string
		at         float64
		parameters string
		change     map[string]any
		want       string
		wantAt     float64
		wantIn     map[string]any
	}{
		"OpenAI's embeddings at Ollama": {"embeddingsOpenAi", 1.2, `{"model":"nomic-embed-text","options":{"baseURL":"http://localhost:11434/v1"}}`, nil,
			"embeddingsOllama", 1, map[string]any{"model": "nomic-embed-text"}},
		"OpenAI's embeddings at Gemini": {"embeddingsOpenAi", 1.2, `{"model":"gemini-embedding-001","options":{"baseURL":"https://generativelanguage.googleapis.com/v1beta/openai"}}`, nil,
			"embeddingsGoogleGemini", 1, map[string]any{"modelName": "models/gemini-embedding-001"}},
		"with options the provider's node lacks": {"embeddingsOpenAi", 1.2, `{"model":"nomic-embed-text","options":{"baseURL":"http://localhost:11434/v1","dimensions":512,"batchSize":8,"stripNewLines":false}}`, nil,
			"embeddingsOpenAi", 1.2, map[string]any{"model": "nomic-embed-text", "options": map[string]any{"baseURL": "http://localhost:11434/v1", "dimensions": 512.0, "batchSize": 8.0, "stripNewLines": false}}},
		"a structured parser made a list": {"outputParserStructured", 1.3, `{"jsonSchemaExample":"{}"}`, map[string]any{"schemaType": "itemList", "jsonSchema": `{"type":"string"}`, "maxRetries": 0.0},
			"outputParserItemList", 1, map[string]any{"options": map[string]any{}}},
		"Gemini's model at Groq":       {"lmChatGoogleGemini", 1.1, `{"modelName":"models/gemini-2.5-pro"}`, map[string]any{"baseUrl": "https://api.groq.com/openai/v1"}, "lmChatGroq", 1, nil},
		"Gemini's model, its own":      {"lmChatGoogleGemini", 1.1, `{"modelName":"models/gemini-2.5-pro"}`, nil, "lmChatGoogleGemini", 1.1, nil},
		"Ollama's embeddings, its own": {"embeddingsOllama", 1, `{"model":"nomic-embed-text"}`, nil, "embeddingsOllama", 1, map[string]any{"model": "nomic-embed-text"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(langchain+test.source, test.at, test.parameters))
			for index := range result.Document.Nodes {
				if node := &result.Document.Nodes[index]; node.Name == "Legacy" {
					for key, value := range test.change {
						node.Parameters[key] = value
					}
				}
			}
			exported, err := n8n.Export(result.Document, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			node := exportedNode(t, exported.Document, "Legacy")
			if node.Type != langchain+test.want || node.TypeVersion != test.wantAt {
				t.Errorf("exported as %s %v, want %s %v", node.Type, node.TypeVersion, test.want, test.wantAt)
			}
			if test.wantIn != nil && !reflect.DeepEqual(node.Parameters, test.wantIn) {
				t.Errorf("parameters = %#v,\nwant %#v", node.Parameters, test.wantIn)
			}
			for _, loss := range exported.Lossy {
				if loss.NodeName == "Legacy" && loss.Field != "credentials" {
					t.Errorf("reported %+v, want nothing", loss)
				}
			}
		})
	}
}

// A GOWA node runs as an HTTP request here and goes back as one, with the
// message it sends.
func TestAGOWAMessageGoesBackWithItsBody(t *testing.T) {
	t.Parallel()
	result := importFixture(t, legacyNodeFixture("@aldinokemal2104/n8n-nodes-gowa.gowa", 1, `{"resource":"send","operation":"message","phone":"={{ $json.phone }}","message":"Hello"}`))
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	node := exportedNode(t, exported.Document, "Legacy")
	want := map[string]any{"parameters": []any{map[string]any{"name": "message", "value": "Hello"}, map[string]any{"name": "phone", "value": "={{ $json.phone }}"}}}
	if !strings.HasSuffix(textOfURL(node), "/send/message") || node.Parameters["specifyBody"] != "keypair" || !reflect.DeepEqual(node.Parameters["bodyParameters"], want) {
		t.Errorf("exported %s with %#v", node.Type, node.Parameters)
	}
	if _, present := node.Parameters["jsonBody"]; present {
		t.Errorf("jsonBody = %#v, want none beside the fields", node.Parameters["jsonBody"])
	}
}

func textOfURL(node n8n.Node) string {
	url, _ := node.Parameters["url"].(string)
	return url
}

// An option that has an equal here arrives, and one that n8n ignores in
// production does not arrive as one that counts there.
func TestAnImportKeepsTheSettingsItLost(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		source     string
		at         float64
		parameters string
		want       map[string]any
		reported   []string
	}{
		"MCP, a time limit":       {"@n8n/n8n-nodes-langchain.mcpClientTool", 1.2, `{"endpointUrl":"https://mcp.example/mcp","options":{"timeout":45000}}`, map[string]any{"requestTimeoutSeconds": 45.0}, nil},
		"MCP, a computed one":     {"@n8n/n8n-nodes-langchain.mcpClientTool", 1.2, `{"endpointUrl":"https://mcp.example/mcp","options":{"timeout":"={{ $json.ms }}"}}`, map[string]any{"requestTimeoutSeconds": expressionMarker("{{ ($json.ms) / 1000 }}")}, nil},
		"set, copies":             {"n8n-nodes-base.set", 3.4, `{"mode":"raw","jsonOutput":"{}","duplicateItem":true,"duplicateCount":2}`, map[string]any{"duplicateItem": nil}, []string{"duplicateItem"}},
		"webhook, methods unsaid": {"n8n-nodes-base.webhook", 2.1, `{"path":"a","multipleMethods":true}`, map[string]any{"httpMethods": []any{"GET", "POST"}, "httpMethod": nil}, nil},
		"webhook, the switch off": {"n8n-nodes-base.webhook", 2.1, `{"path":"a","multipleMethods":false}`, map[string]any{"httpMethods": nil, "httpMethod": "GET"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(test.source, test.at, test.parameters))
			node := nodeByName(result.Document, "Legacy")
			for key, want := range test.want {
				if got := node.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			var fields []string
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy {
					fields = append(fields, issue.Field)
				}
			}
			if !reflect.DeepEqual(fields, test.reported) {
				t.Errorf("reported %v, want %v", fields, test.reported)
			}
		})
	}
}
