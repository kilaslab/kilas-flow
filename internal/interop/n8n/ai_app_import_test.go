package n8n_test

// The PR #36 follow-up: the provider app nodes and the root chains import.
// Each lands on the node PR #36 registered under n8n's own parameter keys,
// the operations that node does not run are refused with the reason a
// workflow author can act on, and the two output-parser types map — the
// item-list one onto the item-list schema source, the auto-fixing wrapper
// merged into the parser it wrapped.

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// chainFixture wires one model sub-node to one root chain, the shape every
// template uses.
func chainFixture(chainType string, typeVersion float64, chainParameters, modelParameters string) string {
	return `{
	  "name": "Chain",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"c","name":"Chain","type":"` + chainType + `","typeVersion":` + jsonNumber(typeVersion) + `,"position":[220,0],"parameters":` + chainParameters + `},
	    {"id":"m","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,220],
	     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":` + modelParameters + `}}
	  ],
	  "connections": {
	    "Manual": {"main": [[{"node":"Chain","type":"main","index":0}]]},
	    "Model": {"ai_languageModel": [[{"node":"Chain","type":"ai_languageModel","index":0}]]}
	  }
	}`
}

func TestTheOpenAiAppNodeImportsItsV1Family(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "OpenAI",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"OpenAI","type":"@n8n/n8n-nodes-langchain.openAi","typeVersion":1.5,"position":[220,0],
	     "parameters":{"resource":"text","operation":"message",
	       "modelId":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},
	       "messages":{"values":[{"role":"user","content":"hello"},{"role":"assistant","content":"hi"}]},
	       "jsonOutput":false,
	       "options":{"temperature":0.4,"frequency_penalty":0.2,"maxTokens":512,"n":1}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"OpenAI","type":"main","index":0}]]}}
	}`)
	node := nodeByName(result.Document, "OpenAI")
	if node.Type != n8n.OpenAIAppNodeType {
		t.Fatalf("imported as %q, want %q", node.Type, n8n.OpenAIAppNodeType)
	}
	if locator, isMap := node.Parameters["modelId"].(map[string]any); !isMap || locator["value"] != "gpt-4o-mini" {
		t.Fatalf("modelId = %#v, want the locator carried", node.Parameters["modelId"])
	}
	messages, isMap := node.Parameters["messages"].(map[string]any)
	if !isMap {
		t.Fatalf("messages = %#v, want the collection carried", node.Parameters["messages"])
	}
	rows, _ := messages["messageValues"].([]any)
	if len(rows) != 2 {
		t.Fatalf("messageValues = %#v, want the rows renamed from n8n's values", messages)
	}
	options, _ := node.Parameters["options"].(map[string]any)
	if options["frequencyPenalty"] != 0.2 || options["temperature"] != 0.4 || options["maxTokens"] != 512.0 {
		t.Fatalf("options = %#v, want the snake-case penalties renamed and the rest carried", options)
	}
	if _, has := options["n"]; has {
		t.Errorf("options carried n, which was reported dropped instead")
	}
	var dropped bool
	for _, issue := range result.Unsupported {
		if issue.Field == "options.n" {
			dropped = true
		}
	}
	if !dropped {
		t.Errorf("no issue named the dropped completions count: %#v", result.Unsupported)
	}
	if blocking := blockingFor(result, "OpenAI"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
}

func TestTheOpenAiAppNodeRefusesTheOperationsItCannotRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		typeVersion float64
		parameters  string
		wantNeedle  string
		// wantShutdown says whether the reason names OpenAI's shutdown of
		// the Assistants API, which only the assistant and thread
		// resources call.
		wantShutdown bool
	}{
		{
			name: "v2 message a model is the responses protocol", typeVersion: 2.3,
			parameters: `{"resource":"text","operation":"response"}`, wantNeedle: "text/response",
		},
		{
			name: "v2 with no operation defaults to the responses protocol", typeVersion: 2,
			parameters: `{}`, wantNeedle: "text/response",
		},
		{
			name: "a file with no operation is an upload", typeVersion: 1.5,
			parameters: `{"resource":"file"}`, wantNeedle: "file/upload",
		},
		{
			name: "an assistant with no operation messages it", typeVersion: 1.8,
			parameters: `{"resource":"assistant"}`, wantNeedle: "assistant/message", wantShutdown: true,
		},
		{
			name: "creating an assistant", typeVersion: 1.8,
			parameters: `{"resource":"assistant","operation":"create","modelId":"gpt-4o"}`, wantNeedle: "assistant/create", wantShutdown: true,
		},
		{
			name: "a v1 thread", typeVersion: 1,
			parameters: `{"resource":"thread","operation":"message"}`, wantNeedle: "thread/message", wantShutdown: true,
		},
		{
			name: "v2 conversations", typeVersion: 2.1,
			parameters: `{"resource":"conversation"}`, wantNeedle: "conversation/create",
		},
		{
			name: "v2 video generation", typeVersion: 2.3,
			parameters: `{"resource":"video"}`, wantNeedle: "video/generate",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.openAi", test.typeVersion, test.parameters))
			node := nodeByName(result.Document, "Legacy")
			if node.Type != n8n.UnsupportedNodeType {
				t.Fatalf("imported as %q, want the placeholder", node.Type)
			}
			blocking := blockingFor(result, "Legacy")
			if len(blocking) != 1 || !strings.Contains(blocking[0].Reason, test.wantNeedle) {
				t.Fatalf("blocking issues = %#v, want the reason naming %q", blocking, test.wantNeedle)
			}
			shutdown := strings.Contains(blocking[0].Reason, "shut down on August 26, 2026") &&
				strings.Contains(blocking[0].Reason, "AI Agent")
			if shutdown != test.wantShutdown {
				t.Errorf("reason %q names the Assistants API shutdown = %v, want %v", blocking[0].Reason, shutdown, test.wantShutdown)
			}
		})
	}
}

func TestTheGeminiAppNodeImportsAndMapsTheModelRole(t *testing.T) {
	t.Parallel()

	result := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.googleGemini", 1.2,
		`{"resource":"text","operation":"message",
		  "modelId":{"__rl":true,"mode":"list","value":"models/gemini-2.5-flash"},
		  "messages":{"values":[{"role":"user","content":"hello"},{"role":"model","content":"hi there"}]},
		  "jsonOutput":true}`))
	node := nodeByName(result.Document, "Legacy")
	if node.Type != n8n.GoogleGeminiAppNodeType {
		t.Fatalf("imported as %q, want %q", node.Type, n8n.GoogleGeminiAppNodeType)
	}
	messages, _ := node.Parameters["messages"].(map[string]any)
	rows, _ := messages["messageValues"].([]any)
	second, _ := rows[1].(map[string]any)
	if second["role"] != "assistant" {
		t.Fatalf("role = %#v, want Gemini's model role renamed to assistant", second["role"])
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}

	// Built-in tools change what the model answers; they are refused.
	refused := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.googleGemini", 1.2,
		`{"builtInTools":{"googleSearch":true}}`))
	if node := nodeByName(refused.Document, "Legacy"); node.Type != n8n.UnsupportedNodeType {
		t.Fatalf("imported as %q with tools on, want the placeholder", node.Type)
	}
	if blocking := blockingFor(refused, "Legacy"); len(blocking) != 1 || !strings.Contains(blocking[0].Reason, "built-in tools") {
		t.Fatalf("blocking issues = %#v, want the tools named", blocking)
	}
}

func TestTheRootChainsImportOntoTheirNodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		n8nType     string
		typeVersion float64
		parameters  string
		wantType    string
		check       func(*testing.T, workflow.Node)
	}{
		{
			name: "information extractor renames its attribute rows", n8nType: "@n8n/n8n-nodes-langchain.informationExtractor",
			typeVersion: 1.2, wantType: n8n.InformationExtractorType,
			parameters: `{"text":"={{ $json.chatInput }}","attributes":{"attributes":[
				{"name":"city","type":"string","description":"where","required":false},
				{"name":"founded","type":"date"}]}}`,
			check: func(t *testing.T, node workflow.Node) {
				attributes, _ := node.Parameters["attributes"].(map[string]any)
				rows, _ := attributes["values"].([]any)
				if len(rows) != 2 {
					t.Fatalf("attributes = %#v, want the rows renamed from n8n's attributes list", attributes)
				}
				first, _ := rows[0].(map[string]any)
				second, _ := rows[1].(map[string]any)
				if second["type"] != "string" {
					t.Errorf("date attribute = %#v, want it read as a string", second)
				}
				if first["required"] != false || second["required"] != false {
					t.Errorf("attributes = %#v, want both optional: off is n8n's default and not in its file", rows)
				}
			},
		},
		{
			name: "text classifier renames its category rows", n8nType: "@n8n/n8n-nodes-langchain.textClassifier",
			typeVersion: 1.1, wantType: n8n.TextClassifierType,
			parameters: `{"inputText":"={{ $json.chatInput }}","categories":{"categories":[
				{"category":"question","description":"asks something"},
				{"category":"complaint"}]}}`,
			check: func(t *testing.T, node workflow.Node) {
				categories, _ := node.Parameters["categories"].(map[string]any)
				rows, _ := categories["values"].([]any)
				if len(rows) != 2 {
					t.Fatalf("categories = %#v, want the rows renamed from n8n's categories list", categories)
				}
			},
		},
		{
			name: "summarization maps the json input mode", n8nType: "@n8n/n8n-nodes-langchain.chainSummarization",
			typeVersion: 2.1, wantType: n8n.ChainSummarizationType,
			parameters: `{"operationMode":"nodeInputJson","chunkingMode":"simple"}`,
			check: func(t *testing.T, node workflow.Node) {
				if node.Parameters["operationMode"] != "nodeInputJson" || node.Parameters["chunkingMode"] != "simple" {
					t.Fatalf("parameters = %#v, want the JSON input mode and simple chunking carried", node.Parameters)
				}
				if node.TypeVersion.String() != "2.1" || node.Parameters["outputKey"] != "output" {
					t.Fatalf("version %s, outputKey %#v; want 2.1 answering under output", node.TypeVersion, node.Parameters["outputKey"])
				}
			},
		},
		{
			name: "question and answer takes the query", n8nType: "@n8n/n8n-nodes-langchain.chainRetrievalQa",
			typeVersion: 1.5, wantType: n8n.ChainRetrievalQaType,
			parameters: `{"query":"={{ $json.chatInput }}","options":{"systemPromptTemplate":"answer briefly"}}`,
			check: func(t *testing.T, node workflow.Node) {
				if marker, isMap := node.Parameters["prompt"].(map[string]any); !isMap || marker["value"] != "{{ $json.chatInput }}" {
					t.Fatalf("prompt = %#v, want the query carried as an expression marker", node.Parameters["prompt"])
				}
				options, _ := node.Parameters["options"].(map[string]any)
				if options["systemPromptTemplate"] != "answer briefly" {
					t.Fatalf("options = %#v, want the system prompt carried", options)
				}
			},
		},
		{
			name: "question and answer keeps the context slot of its template", n8nType: "@n8n/n8n-nodes-langchain.chainRetrievalQa",
			typeVersion: 1.7, wantType: n8n.ChainRetrievalQaType,
			parameters: `{"promptType":"define","text":"={{ $json.q }}","options":{"systemPromptTemplate":"=Answer in {{ $json.lang }}. {question}\nContext: {context}"}}`,
			check: func(t *testing.T, node workflow.Node) {
				options, _ := node.Parameters["options"].(map[string]any)
				marker, isMap := options["systemPromptTemplate"].(map[string]any)
				if !isMap || marker["mode"] != "expression" || marker["value"] != "Answer in {{ $json.lang }}. {question}\nContext: {context}" {
					t.Fatalf("systemPromptTemplate = %#v, want the template carried as written from version 1.5 on", options["systemPromptTemplate"])
				}
			},
		},
		{
			name: "question and answer before 1.5 renames its question slot", n8nType: "@n8n/n8n-nodes-langchain.chainRetrievalQa",
			typeVersion: 1.4, wantType: n8n.ChainRetrievalQaType,
			parameters: `{"query":"={{ $json.q }}","options":{"systemPromptTemplate":"Context: {context}\nQ: {question} (again: {question})"}}`,
			check: func(t *testing.T, node workflow.Node) {
				options, _ := node.Parameters["options"].(map[string]any)
				if options["systemPromptTemplate"] != "Context: {context}\nQ: {input} (again: {question})" {
					t.Fatalf("systemPromptTemplate = %#v, want the first {question} renamed to {input}", options["systemPromptTemplate"])
				}
			},
		},
		{
			name: "question and answer before 1.5 renames only in the template's own text", n8nType: "@n8n/n8n-nodes-langchain.chainRetrievalQa",
			typeVersion: 1.3, wantType: n8n.ChainRetrievalQaType,
			parameters: `{"query":"q","options":{"systemPromptTemplate":"={{ $json['{question}'] }} asks {question}: {context}"}}`,
			check: func(t *testing.T, node workflow.Node) {
				options, _ := node.Parameters["options"].(map[string]any)
				marker, _ := options["systemPromptTemplate"].(map[string]any)
				if marker["value"] != "{{ $json['{question}'] }} asks {input}: {context}" {
					t.Fatalf("systemPromptTemplate = %#v, want the expression untouched and the literal renamed", options["systemPromptTemplate"])
				}
			},
		},
		{
			name: "sentiment analysis keeps its default scale", n8nType: "@n8n/n8n-nodes-langchain.sentimentAnalysis",
			typeVersion: 1.1, wantType: n8n.SentimentAnalysisType,
			parameters: `{"inputText":"={{ $json.chatInput }}"}`,
			check: func(t *testing.T, node workflow.Node) {
				if marker, isMap := node.Parameters["inputText"].(map[string]any); !isMap || marker["value"] != "{{ $json.chatInput }}" {
					t.Fatalf("inputText = %#v, want it carried as an expression marker", node.Parameters["inputText"])
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chainFixture(test.n8nType, test.typeVersion, test.parameters, `{}`))
			node := nodeByName(result.Document, "Chain")
			if node.Type != test.wantType {
				t.Fatalf("imported as %q, want %q", node.Type, test.wantType)
			}
			test.check(t, node)
			if blocking := blockingFor(result, "Chain"); len(blocking) != 0 {
				t.Fatalf("blocking issues = %#v, want none", blocking)
			}
			// The model edge lands on the chain's model port.
			wired := false
			for _, connection := range result.Document.Connections {
				if connection.Kind == "ai_languageModel" && connection.Target.NodeID == "c" && connection.Source.NodeID == "m" {
					wired = true
				}
			}
			if !wired {
				t.Fatalf("the model edge did not land on the chain: %#v", result.Document.Connections)
			}
		})
	}
}

func TestTheChainsRefuseTheShapesTheyCannotRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		n8nType    string
		parameters string
		wantNeedle string
	}{
		{
			name: "a multi-class classifier", n8nType: "@n8n/n8n-nodes-langchain.textClassifier",
			parameters: `{"inputText":"x","categories":{"categories":[{"category":"a"}]},"options":{"multiClass":true}}`,
			wantNeedle: "several categories",
		},
		{
			name: "a summarization over an input mode it does not have", n8nType: "@n8n/n8n-nodes-langchain.chainSummarization",
			parameters: `{"operationMode":"nodeInputMarkdown"}`, wantNeedle: `"nodeInputMarkdown"`,
		},
		{
			name: "sentiment categories set by an expression", n8nType: "@n8n/n8n-nodes-langchain.sentimentAnalysis",
			parameters: `{"inputText":"x","options":{"categories":"={{ $json.moods }}"}}`,
			wantNeedle: "categories are an expression",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(test.n8nType, 1.1, test.parameters))
			node := nodeByName(result.Document, "Legacy")
			if node.Type != n8n.UnsupportedNodeType {
				t.Fatalf("imported as %q, want the placeholder", node.Type)
			}
			blocking := blockingFor(result, "Legacy")
			if len(blocking) != 1 || !strings.Contains(blocking[0].Reason, test.wantNeedle) {
				t.Fatalf("blocking issues = %#v, want the reason naming %q", blocking, test.wantNeedle)
			}
		})
	}
}

func TestTheChainsRoundTripAtTheirAuthoredVersions(t *testing.T) {
	t.Parallel()

	result := importFixture(t, chainFixture("@n8n/n8n-nodes-langchain.informationExtractor", 1.1,
		`{"text":"hello","attributes":{"attributes":[{"name":"city","type":"string","description":"where"}]}}`, `{}`))
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name != "Chain" {
			continue
		}
		if node.Type != "@n8n/n8n-nodes-langchain.informationExtractor" || node.TypeVersion != 1.1 {
			t.Fatalf("exported as %q v%v, want the authored identity", node.Type, node.TypeVersion)
		}
		attributes, _ := node.Parameters["attributes"].(map[string]any)
		if _, has := attributes["attributes"]; !has {
			t.Fatalf("attributes = %#v, want the rows returned to n8n's list name", node.Parameters["attributes"])
		}
	}
}

func TestTheItemListParserImportsOntoTheItemListSchemaSource(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Item list",
	  "nodes": [
	    {"id":"a","name":"Chain","type":"@n8n/n8n-nodes-langchain.chainLlm","typeVersion":1.5,"position":[0,0],
	     "parameters":{"promptType":"define","text":"list three"}},
	    {"id":"b","name":"Legacy","type":"@n8n/n8n-nodes-langchain.outputParserItemList","typeVersion":1,"position":[220,0],
	     "parameters":{"options":{"numberOfItems":3,"separator":"|"}}}
	  ],
	  "connections": {"Legacy": {"ai_outputParser": [[{"node":"Chain","type":"ai_outputParser","index":0}]]}}
	}`)
	node := nodeByName(result.Document, "Legacy")
	if node.Type != "kilasflow.outputParser" {
		t.Fatalf("imported as %q, want kilasflow.outputParser", node.Type)
	}
	if node.Parameters["schemaType"] != "itemList" {
		t.Fatalf("schemaType = %#v, want the item-list source", node.Parameters["schemaType"])
	}
	if node.Parameters["jsonSchema"] != `{"type":"string"}` {
		t.Fatalf("jsonSchema = %#v, want a string item", node.Parameters["jsonSchema"])
	}
	report := ""
	for _, issue := range result.Unsupported {
		report += issue.Reason + "\n"
	}
	if !strings.Contains(report, "3 items") || !strings.Contains(report, "separator") {
		t.Fatalf("the report does not name the count and separator differences:\n%s", report)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
}

func TestTheAutofixingParserMergesIntoTheParserItWrapped(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Autofix",
	  "nodes": [
	    {"id":"a","name":"Chain","type":"@n8n/n8n-nodes-langchain.chainLlm","typeVersion":1.5,"position":[0,0],
	     "parameters":{"promptType":"define","text":"extract"}},
	    {"id":"w","name":"Auto-fixing Output Parser","type":"@n8n/n8n-nodes-langchain.outputParserAutofixing","typeVersion":1,"position":[220,0],
	     "parameters":{"options":{"prompt":"repair it"}}},
	    {"id":"p","name":"Structured Output Parser","type":"@n8n/n8n-nodes-langchain.outputParserStructured","typeVersion":1.3,"position":[440,0],
	     "parameters":{"schemaType":"fromJson","jsonSchemaExample":"{\"city\":\"Lyon\"}"}},
	    {"id":"m","name":"Repair Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,220],
	     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}},
	     "credentials":{"openAiApi":{"id":"1","name":"x"}}},
	    {"id":"c","name":"Chain Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[0,220],
	     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}}
	  ],
	  "connections": {
	    "Chain Model": {"ai_languageModel": [[{"node":"Chain","type":"ai_languageModel","index":0}]]},
	    "Repair Model": {"ai_languageModel": [[{"node":"Auto-fixing Output Parser","type":"ai_languageModel","index":0}]]},
	    "Structured Output Parser": {"ai_outputParser": [[{"node":"Auto-fixing Output Parser","type":"ai_outputParser","index":0}]]},
	    "Auto-fixing Output Parser": {"ai_outputParser": [[{"node":"Chain","type":"ai_outputParser","index":0}]]}
	  }
	}`)

	// The wrapper is gone: its whole contribution is the repair loop, which
	// the merged parser now carries.
	for _, node := range result.Document.Nodes {
		if node.ID == "w" {
			t.Fatalf("the wrapper survived the import: %#v", node)
		}
	}
	// The structured parser reaches the chain directly, with its repair loop
	// turned on and its schema intact.
	parser := nodeByName(result.Document, "Structured Output Parser")
	if parser.Parameters["maxRetries"] != float64(2) {
		t.Fatalf("maxRetries = %#v, want the wrapper's repair loop switched on", parser.Parameters["maxRetries"])
	}
	if parser.Parameters["exampleJson"] != `{"city":"Lyon"}` {
		t.Fatalf("exampleJson = %#v, want the schema the wrapper wrapped", parser.Parameters["exampleJson"])
	}
	wired := false
	for _, connection := range result.Document.Connections {
		if connection.Kind == "ai_outputParser" && connection.Source.NodeID == "p" && connection.Target.NodeID == "a" {
			wired = true
		}
		if connection.Kind == "ai_outputParser" && connection.Source.NodeID == "w" {
			t.Fatalf("an output-parser edge still leaves the removed wrapper: %#v", connection)
		}
	}
	if !wired {
		t.Fatalf("the wrapped parser does not reach the chain: %#v", result.Document.Connections)
	}
	// And the import says what it did.
	report := ""
	for _, issue := range result.Unsupported {
		report += issue.Reason + "\n"
	}
	for _, want := range []string{"was merged into the parser it wrapped"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not say %q:\n%s", want, report)
		}
	}
	if blocking := blockingFor(result, "Auto-fixing Output Parser"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
	// The repair model fed only the wrapper, so it has nothing left to power:
	// it is left out rather than left standing wired to nothing, and nothing
	// asks for its credential.
	for _, node := range result.Document.Nodes {
		if node.ID == "m" {
			t.Fatalf("the repair model survived wired to nothing: %#v", node)
		}
	}
	if blocking := blockingFor(result, "Repair Model"); len(blocking) != 0 {
		t.Fatalf("blocking issues for the repair model = %#v, want none", blocking)
	}
	// Of everything said about it (its credential, the edge to the wrapper)
	// one note is left: that it was left out, stamped with its n8n type.
	assertLeftOutOnce(t, result, "m", "@n8n/n8n-nodes-langchain.lmChatOpenAi")
	if nodeByName(result.Document, "Chain Model").ID != "c" {
		t.Fatalf("the chain's own model went missing")
	}
}

// A model that repairs for the wrapper and also drives a chain stays: only a
// model with nothing left to power is left out.
func TestARepairModelThatAlsoDrivesAChainStays(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Shared model",
	  "nodes": [
	    {"id":"a","name":"Chain","type":"@n8n/n8n-nodes-langchain.chainLlm","typeVersion":1.5,"position":[0,0],
	     "parameters":{"promptType":"define","text":"extract"}},
	    {"id":"w","name":"Auto-fixing Output Parser","type":"@n8n/n8n-nodes-langchain.outputParserAutofixing","typeVersion":1,"position":[220,0],
	     "parameters":{}},
	    {"id":"p","name":"Structured Output Parser","type":"@n8n/n8n-nodes-langchain.outputParserStructured","typeVersion":1.3,"position":[440,0],
	     "parameters":{"schemaType":"fromJson","jsonSchemaExample":"{\"city\":\"Lyon\"}"}},
	    {"id":"m","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[0,220],
	     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}}
	  ],
	  "connections": {
	    "Model": {"ai_languageModel": [[{"node":"Chain","type":"ai_languageModel","index":0},{"node":"Auto-fixing Output Parser","type":"ai_languageModel","index":0}]]},
	    "Structured Output Parser": {"ai_outputParser": [[{"node":"Auto-fixing Output Parser","type":"ai_outputParser","index":0}]]},
	    "Auto-fixing Output Parser": {"ai_outputParser": [[{"node":"Chain","type":"ai_outputParser","index":0}]]}
	  }
	}`)
	if nodeByName(result.Document, "Model").ID != "m" {
		t.Fatalf("the shared model was left out: %#v", result.Document.Nodes)
	}
	wired := false
	for _, connection := range result.Document.Connections {
		if connection.Kind == "ai_languageModel" && connection.Source.NodeID == "m" && connection.Target.NodeID == "a" {
			wired = true
		}
	}
	if !wired {
		t.Fatalf("the shared model no longer drives the chain: %#v", result.Document.Connections)
	}
	noneLeftOut(t, result)
	// It still stays off the merged parser's repair loop, and the wrapper
	// says so.
	said := false
	for _, issue := range result.Unsupported {
		if strings.Contains(issue.Reason, "repair model is not connected") {
			said = true
		}
	}
	if !said {
		t.Fatalf("the wrapper does not say its repair model is not connected: %#v", result.Unsupported)
	}
}

// assertLeftOutOnce fails unless the only issue about node id is one dropped
// note saying the model was left out, stamped with the model's n8n type.
func assertLeftOutOnce(t *testing.T, result n8n.ImportResult, id, n8nType string) {
	t.Helper()
	var about []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeID == id {
			about = append(about, issue)
		}
	}
	if len(about) != 1 {
		t.Fatalf("issues about %q = %#v, want exactly one left-out note", id, about)
	}
	note := about[0]
	if note.Severity != n8n.SeverityDropped || !strings.Contains(note.Reason, "left out") || note.Type != n8nType {
		t.Fatalf("note = %#v, want a dropped left-out note on a %s", note, n8nType)
	}
	for _, issue := range result.Unsupported {
		if strings.Contains(issue.Reason, "repair model is not connected") {
			t.Fatalf("issue %#v says again what the left-out note says", issue)
		}
	}
}

// noneLeftOut fails if the import says it left any node out.
func noneLeftOut(t *testing.T, result n8n.ImportResult) {
	t.Helper()
	for _, issue := range result.Unsupported {
		if strings.Contains(issue.Reason, "left out") {
			t.Fatalf("issue %#v, want no model left out", issue)
		}
	}
}

// A wrapper with no parser inside stays as a node of its own, so the model
// wired to it still has something to power and stays too.
func TestTheModelOfAStandaloneAutofixingParserStays(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Standalone wrapper",
	  "nodes": [
	    {"id":"a","name":"Chain","type":"@n8n/n8n-nodes-langchain.chainLlm","typeVersion":1.5,"position":[0,0],
	     "parameters":{"promptType":"define","text":"extract"}},
	    {"id":"w","name":"Auto-fixing Output Parser","type":"@n8n/n8n-nodes-langchain.outputParserAutofixing","typeVersion":1,"position":[220,0],
	     "parameters":{}},
	    {"id":"m","name":"Repair Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,220],
	     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}}
	  ],
	  "connections": {
	    "Repair Model": {"ai_languageModel": [[{"node":"Auto-fixing Output Parser","type":"ai_languageModel","index":0}]]},
	    "Auto-fixing Output Parser": {"ai_outputParser": [[{"node":"Chain","type":"ai_outputParser","index":0}]]}
	  }
	}`)
	if nodeByName(result.Document, "Auto-fixing Output Parser").ID != "w" {
		t.Fatalf("the standalone wrapper went missing: %#v", result.Document.Nodes)
	}
	if nodeByName(result.Document, "Repair Model").ID != "m" {
		t.Fatalf("the standalone wrapper's model was left out: %#v", result.Document.Nodes)
	}
	noneLeftOut(t, result)
}

// One model repairing for two merged wrappers is left out once, with one note,
// and neither wrapper says again that it is not connected.
func TestAModelRepairingForTwoMergedWrappersIsLeftOutOnce(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Two wrappers",
	  "nodes": [
	    {"id":"a1","name":"Chain 1","type":"@n8n/n8n-nodes-langchain.chainLlm","typeVersion":1.5,"position":[0,0],
	     "parameters":{"promptType":"define","text":"extract"}},
	    {"id":"a2","name":"Chain 2","type":"@n8n/n8n-nodes-langchain.chainLlm","typeVersion":1.5,"position":[0,400],
	     "parameters":{"promptType":"define","text":"extract"}},
	    {"id":"w1","name":"Fixer 1","type":"@n8n/n8n-nodes-langchain.outputParserAutofixing","typeVersion":1,"position":[220,0],
	     "parameters":{}},
	    {"id":"w2","name":"Fixer 2","type":"@n8n/n8n-nodes-langchain.outputParserAutofixing","typeVersion":1,"position":[220,400],
	     "parameters":{}},
	    {"id":"p1","name":"Parser 1","type":"@n8n/n8n-nodes-langchain.outputParserStructured","typeVersion":1.3,"position":[440,0],
	     "parameters":{"schemaType":"fromJson","jsonSchemaExample":"{\"city\":\"Lyon\"}"}},
	    {"id":"p2","name":"Parser 2","type":"@n8n/n8n-nodes-langchain.outputParserStructured","typeVersion":1.3,"position":[440,400],
	     "parameters":{"schemaType":"fromJson","jsonSchemaExample":"{\"city\":\"Lyon\"}"}},
	    {"id":"m","name":"Repair Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,200],
	     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}},
	     "credentials":{"openAiApi":{"id":"1","name":"x"}}}
	  ],
	  "connections": {
	    "Repair Model": {"ai_languageModel": [[
	      {"node":"Fixer 1","type":"ai_languageModel","index":0},
	      {"node":"Fixer 2","type":"ai_languageModel","index":0}]]},
	    "Parser 1": {"ai_outputParser": [[{"node":"Fixer 1","type":"ai_outputParser","index":0}]]},
	    "Parser 2": {"ai_outputParser": [[{"node":"Fixer 2","type":"ai_outputParser","index":0}]]},
	    "Fixer 1": {"ai_outputParser": [[{"node":"Chain 1","type":"ai_outputParser","index":0}]]},
	    "Fixer 2": {"ai_outputParser": [[{"node":"Chain 2","type":"ai_outputParser","index":0}]]}
	  },
	  "pinData": {"Repair Model": [{"json": {"text": "pinned"}}]}
	}`)
	for _, node := range result.Document.Nodes {
		if node.ID == "m" {
			t.Fatalf("the repair model survived wired to nothing: %#v", node)
		}
	}
	assertLeftOutOnce(t, result, "m", "@n8n/n8n-nodes-langchain.lmChatOpenAi")
	// Its pin went with it, said in the same note rather than as a pin for
	// a node that does not exist.
	for _, issue := range result.Unsupported {
		if strings.Contains(issue.Reason, "not a node in this workflow") {
			t.Fatalf("issue %#v, want the left-out model's pin named in its own note", issue)
		}
		if issue.NodeID == "m" && !strings.Contains(issue.Reason, "pinned") {
			t.Fatalf("note %#v does not say the model's pinned data went too", issue)
		}
	}
	if _, pinned := result.Document.PinData["Repair Model"]; pinned {
		t.Fatalf("the left-out model's pin was carried")
	}
}

// A connection key that names no node, or a node whose all-whitespace name
// was replaced on import so no key can reach it, is no model to leave out:
// the connection pass reports the stray key, and no left-out note is made up.
func TestNoModelIsLeftOutForAKeyThatNamesNoNode(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Stray keys",
	  "nodes": [
	    {"id":"a","name":"Chain","type":"@n8n/n8n-nodes-langchain.chainLlm","typeVersion":1.5,"position":[0,0],
	     "parameters":{"promptType":"define","text":"extract"}},
	    {"id":"w","name":"Auto-fixing Output Parser","type":"@n8n/n8n-nodes-langchain.outputParserAutofixing","typeVersion":1,"position":[220,0],
	     "parameters":{}},
	    {"id":"p","name":"Structured Output Parser","type":"@n8n/n8n-nodes-langchain.outputParserStructured","typeVersion":1.3,"position":[440,0],
	     "parameters":{"schemaType":"fromJson","jsonSchemaExample":"{\"city\":\"Lyon\"}"}},
	    {"id":"m","name":"   ","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,220],
	     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}}
	  ],
	  "connections": {
	    "   ": {"ai_languageModel": [[{"node":"Auto-fixing Output Parser","type":"ai_languageModel","index":0}]]},
	    "Ghost": {"ai_languageModel": [[{"node":"Auto-fixing Output Parser","type":"ai_languageModel","index":0}]]},
	    "Structured Output Parser": {"ai_outputParser": [[{"node":"Auto-fixing Output Parser","type":"ai_outputParser","index":0}]]},
	    "Auto-fixing Output Parser": {"ai_outputParser": [[{"node":"Chain","type":"ai_outputParser","index":0}]]}
	  }
	}`)
	if nodeByName(result.Document, "Node 4").ID != "m" {
		t.Fatalf("the renamed model went missing: %#v", result.Document.Nodes)
	}
	noneLeftOut(t, result)
	stray := false
	for _, issue := range result.Unsupported {
		if strings.Contains(issue.Reason, `"Ghost"`) && strings.Contains(issue.Reason, "not a node in this workflow") {
			stray = true
		}
	}
	if !stray {
		t.Fatalf("the stray key %q was not reported: %#v", "Ghost", result.Unsupported)
	}
}

func TestAnAutofixingParserStandingAloneStaysAndNamesItself(t *testing.T) {
	t.Parallel()

	result := importFixture(t, legacyNodeFixture("@n8n/n8n-nodes-langchain.outputParserAutofixing", 1, `{}`))
	node := nodeByName(result.Document, "Legacy")
	if node.Type != "kilasflow.outputParser" {
		t.Fatalf("imported as %q, want kilasflow.outputParser", node.Type)
	}
	// Nothing wraps: the node stays, and the parser's own validator names the
	// schema it never had — the honest refusal rather than a silent drop.
	definition, ok := registry(t).Resolve("kilasflow.outputParser", workflow.V(1))
	if !ok {
		t.Fatal("the output parser is not registered")
	}
	if err := definition.Validate(workflow.Node{Parameters: node.Parameters}); err == nil ||
		!strings.Contains(err.Error(), "required") {
		t.Fatalf("Validate() = %v, want the missing schema named", err)
	}
}
