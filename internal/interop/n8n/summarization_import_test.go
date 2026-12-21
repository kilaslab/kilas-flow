package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const summarizationType = "@n8n/n8n-nodes-langchain.chainSummarization"

// issuesOn lists the issues reported for one node, any severity.
func issuesOn(result n8n.ImportResult, name string) []n8n.ImportIssue {
	var issues []n8n.ImportIssue
	for _, issue := range result.Unsupported {
		if issue.NodeName == name {
			issues = append(issues, issue)
		}
	}
	return issues
}

func summaryIssue(issues []n8n.ImportIssue, field string) (n8n.ImportIssue, bool) {
	for _, issue := range issues {
		if issue.Field == field {
			return issue, true
		}
	}
	return n8n.ImportIssue{}, false
}

// Each method's prompts land where this server's chain reads them, n8n's
// shared `prompt` on the combine prompt for map-reduce and on the one prompt
// for stuff, and every version lands on version 2.
func TestSummarizationImportCarriesEachMethodsPrompts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		typeVersion float64
		parameters  string
		want        map[string]any
	}{
		{
			name: "map reduce", typeVersion: 2,
			parameters: `{"operationMode":"nodeInputJson","chunkingMode":"simple","chunkSize":2000,"chunkOverlap":100,
				"options":{"summarizationMethodAndPrompts":{"values":{"combineMapPrompt":"one part: {text}","prompt":"all parts: {text}"}}}}`,
			want: map[string]any{
				"operationMode": "nodeInputJson", "chunkingMode": "simple", "chunkSize": float64(2000), "chunkOverlap": float64(100),
				"mapPrompt": "one part: {text}", "combinePrompt": "all parts: {text}", "outputKey": "response",
			},
		},
		{
			name: "stuff", typeVersion: 2,
			parameters: `{"operationMode":"nodeInputJson","options":{"summarizationMethodAndPrompts":{"values":{
				"summarizationMethod":"stuff","prompt":"everything: {text}"}}}}`,
			want: map[string]any{"summarizationMethod": "stuff", "stuffPrompt": "everything: {text}", "outputKey": "response"},
		},
		{
			name: "refine", typeVersion: 2.1,
			parameters: `{"options":{"summarizationMethodAndPrompts":{"values":{"summarizationMethod":"refine",
				"refineQuestionPrompt":"first: {text}","refinePrompt":"had {existing_answer}, now {text}"}}}}`,
			want: map[string]any{
				"operationMode": "nodeInputJson", "summarizationMethod": "refine",
				"initialPrompt": "first: {text}", "refinePrompt": "had {existing_answer}, now {text}", "outputKey": "output",
			},
		},
		{
			name: "version 1 reads its loader and its type", typeVersion: 1,
			parameters: `{"type":"refine","options":{"refinePrompt":"had {existing_answer}, now {text}"}}`,
			want: map[string]any{
				"operationMode": "documentLoader", "summarizationMethod": "refine",
				"refinePrompt": "had {existing_answer}, now {text}", "outputKey": "response",
			},
		},
		{
			name: "an expression prompt", typeVersion: 2,
			parameters: `{"options":{"summarizationMethodAndPrompts":{"values":{"summarizationMethod":"stuff","prompt":"={{ $json.prompt }}"}}}}`,
			want:       map[string]any{"stuffPrompt": map[string]any{"mode": "expression", "value": "{{ $json.prompt }}"}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chainFixture(summarizationType, test.typeVersion, test.parameters, `{}`))
			node := nodeByName(result.Document, "Chain")
			if node.Type != n8n.ChainSummarizationType {
				t.Fatalf("imported as %q, want the summarization chain", node.Type)
			}
			if definition, found := registry(t).Lookup(node.Type, node.TypeVersion); !found || definition.Version != nodes.ChainSummarizationV2Version {
				t.Fatalf("version %s resolves to %v, want the chain's version 2", node.TypeVersion, definition.Version)
			}
			for key, want := range test.want {
				if got := node.Parameters[key]; !sameValue(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			for _, issue := range blockingFor(result, "Chain") {
				// Version 1 reads a loader this fixture does not wire; the
				// loader test below wires one.
				if issue.Field != "topology" || test.typeVersion >= 2 {
					t.Errorf("blocking issue = %+v, want none", issue)
				}
			}
		})
	}
}

func sameValue(got, want any) bool {
	if wantMap, isMap := want.(map[string]any); isMap {
		gotMap, isGotMap := got.(map[string]any)
		if !isGotMap || len(gotMap) != len(wantMap) {
			return false
		}
		for key, value := range wantMap {
			if gotMap[key] != value {
				return false
			}
		}
		return true
	}
	return got == want
}

// n8n's version decides where the summary lands: 2 under response, 2.1 under
// output when it batches, which it does unless the batch size is 1.
func TestSummarizationImportPicksTheOutputFieldByVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		typeVersion float64
		options     string
		want        string
		wantIssue   string
		severity    n8n.IssueSeverity
	}{
		{"version 2", 2, `{}`, "response", "", ""},
		{"version 2 ignores batching", 2, `{"batching":{"batchSize":3}}`, "response", "options.batching", n8n.SeverityDropped},
		{"version 2.1 batches by default", 2.1, `{}`, "output", "", ""},
		{"version 2.1 one at a time", 2.1, `{"batching":{"batchSize":1}}`, "response", "", ""},
		{"version 2.1 with a pause", 2.1, `{"batching":{"batchSize":5,"delayBetweenBatches":1000}}`, "output",
			"options.batching.delayBetweenBatches", n8n.SeverityDropped},
		{"version 2.1 with a computed size", 2.1, `{"batching":{"batchSize":"={{ 2 }}"}}`, "output",
			"options.batching.batchSize", n8n.SeverityLossy},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chainFixture(summarizationType, test.typeVersion, `{"options":`+test.options+`}`, `{}`))
			node := nodeByName(result.Document, "Chain")
			if node.Parameters["outputKey"] != test.want {
				t.Fatalf("outputKey = %#v, want %q", node.Parameters["outputKey"], test.want)
			}
			issues := issuesOn(result, "Chain")
			if test.wantIssue == "" {
				for _, issue := range issues {
					if strings.HasPrefix(issue.Field, "options") {
						t.Errorf("unexpected issue %+v", issue)
					}
				}
				return
			}
			issue, found := summaryIssue(issues, test.wantIssue)
			if !found || issue.Severity != test.severity {
				t.Fatalf("issues = %+v, want %s reported as %s", issues, test.wantIssue, test.severity)
			}
		})
	}
}

// What the chain cannot honour is named: blocking where running it would
// change what it does, dropped where n8n ignored it too.
func TestSummarizationImportNamesWhatItCannotCarry(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		parameters string
		field      string
		severity   n8n.IssueSeverity
		needle     string
	}{
		{
			name:       "an unknown method",
			parameters: `{"options":{"summarizationMethodAndPrompts":{"values":{"summarizationMethod":"cluster"}}}}`,
			field:      "summarizationMethod", severity: n8n.SeverityBlocking, needle: `"cluster"`,
		},
		{
			name:       "a prompt without the text",
			parameters: `{"options":{"summarizationMethodAndPrompts":{"values":{"summarizationMethod":"stuff","prompt":"Summarize it."}}}}`,
			field:      "options.summarizationMethodAndPrompts.values.prompt", severity: n8n.SeverityBlocking, needle: "{text}",
		},
		{
			name: "a refine prompt that forgets the summary so far",
			parameters: `{"options":{"summarizationMethodAndPrompts":{"values":{"summarizationMethod":"refine",
				"refinePrompt":"More: {text}"}}}}`,
			field: "options.summarizationMethodAndPrompts.values.refinePrompt", severity: n8n.SeverityBlocking, needle: "{existing_answer}",
		},
		{
			name: "a prompt the method never reads",
			parameters: `{"options":{"summarizationMethodAndPrompts":{"values":{"summarizationMethod":"refine",
				"combineMapPrompt":"part: {text}"}}}}`,
			field: "options.summarizationMethodAndPrompts.values.combineMapPrompt", severity: n8n.SeverityDropped, needle: "refine method never reads",
		},
		{
			name:       "the binary field",
			parameters: `{"options":{"binaryDataKey":"file"}}`,
			field:      "options.binaryDataKey", severity: n8n.SeverityDropped, needle: "binary",
		},
		{
			name:       "an option this chain does not read",
			parameters: `{"options":{"returnIntermediateSteps":true}}`,
			field:      "options.returnIntermediateSteps", severity: n8n.SeverityDropped, needle: "not carried",
		},
		{
			name:       "an unknown chunking strategy",
			parameters: `{"chunkingMode":"semantic"}`,
			field:      "chunkingMode", severity: n8n.SeverityBlocking, needle: `"semantic"`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, chainFixture(summarizationType, 2, test.parameters, `{}`))
			if node := nodeByName(result.Document, "Chain"); node.Type != n8n.ChainSummarizationType {
				t.Fatalf("imported as %q, want the chain with the issue named", node.Type)
			}
			issue, found := summaryIssue(issuesOn(result, "Chain"), test.field)
			if !found || issue.Severity != test.severity || !strings.Contains(issue.Reason, test.needle) {
				t.Fatalf("issues = %+v, want %s as %s naming %q", issuesOn(result, "Chain"), test.field, test.severity, test.needle)
			}
		})
	}

	for _, refused := range []struct{ mode, needle string }{
		{"fromTheAether", `"fromTheAether"`},
	} {
		result := importFixture(t, chainFixture(summarizationType, 2, `{"operationMode":"`+refused.mode+`"}`, `{}`))
		if node := nodeByName(result.Document, "Chain"); node.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s imported as %q, want the placeholder", refused.mode, node.Type)
		}
		if blocking := blockingFor(result, "Chain"); len(blocking) != 1 || !strings.Contains(blocking[0].Reason, refused.needle) {
			t.Errorf("%s blocking = %+v, want the reason naming %q", refused.mode, blocking, refused.needle)
		}
	}
}

// summarizationLoaderFixture is the document-loader shape: the items on the
// chain's main input, a Default Data Loader with a Token Splitter hanging off
// it as the chain's ai_document sub-node.
const summarizationLoaderFixture = `{
  "name": "Summarize",
  "nodes": [
    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
    {"id":"c","name":"Chain","type":"@n8n/n8n-nodes-langchain.chainSummarization","typeVersion":CHAIN_VERSION,"position":[220,0],
     "parameters":CHAIN_PARAMETERS},
    {"id":"m","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,220],
     "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}},
    {"id":"l","name":"Loader","type":"@n8n/n8n-nodes-langchain.documentDefaultDataLoader","typeVersion":1,"position":[420,220],"parameters":{"options":{}}},
    {"id":"s","name":"Splitter","type":"@n8n/n8n-nodes-langchain.textSplitterTokenSplitter","typeVersion":1,"position":[420,420],"parameters":{"chunkSize":3000}},
    {"id":"d","name":"Done","type":"n8n-nodes-base.noOp","typeVersion":1,"position":[440,0],"parameters":{}}
  ],
  "connections": {
    "Manual": {"main": [[{"node":"Chain","type":"main","index":0}]]},
    "Model": {"ai_languageModel": [[{"node":"Chain","type":"ai_languageModel","index":0}]]},
    "Loader": {"ai_document": [[{"node":"Chain","type":"ai_document","index":0}]]},
    "Splitter": {"ai_textSplitter": [[{"node":"Loader","type":"ai_textSplitter","index":0}]]},
    "Chain": {"main": [[{"node":"Done","type":"main","index":0}]]}
  }
}`

// In document-loader mode the items go into the loader and the chain reads
// the documents, as for an insert-mode vector store; the graph compiles, and
// it goes back out wired as n8n wires it.
func TestSummarizationImportWiresTheDocumentLoader(t *testing.T) {
	t.Parallel()

	for _, shape := range []struct{ version, parameters string }{
		{"2", `{"operationMode":"documentLoader","options":{"summarizationMethodAndPrompts":{"values":{
			"combineMapPrompt":"part: {text}","prompt":"whole: {text}"}}}}`},
		{"1", `{"type":"map_reduce","options":{"combineMapPrompt":"part: {text}","prompt":"whole: {text}"}}`},
	} {
		t.Run("version "+shape.version, func(t *testing.T) {
			t.Parallel()
			fixture := strings.NewReplacer("CHAIN_VERSION", shape.version, "CHAIN_PARAMETERS", shape.parameters).
				Replace(summarizationLoaderFixture)
			checkSummarizationLoaderImport(t, importFixture(t, fixture))
		})
	}
}

func checkSummarizationLoaderImport(t *testing.T, result n8n.ImportResult) {
	t.Helper()
	if blocking := blockingFor(result, "Chain"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %+v, want none", blocking)
	}
	edges := "," + edgesOf(result.Document) + ","
	for _, want := range []string{
		"Manual.main->Loader.main",
		"Loader.document->Chain.document",
		"Model.model->Chain.model",
		"Splitter.splitter->Loader.splitter",
		"Chain.main->Done.main",
	} {
		if !strings.Contains(edges, ","+want+",") {
			t.Errorf("edges = %s, want %s among them", edges, want)
		}
	}

	document := result.Document
	document.ID = "wf_summarize"
	bindRAGCredentials(&document)
	if _, err := workflow.Compile(document, registry(t)); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	var chain n8n.Node
	for _, node := range exported.Document.Nodes {
		if node.Name == "Chain" {
			chain = node
		}
	}
	if chain.Type != summarizationType || chain.TypeVersion != 2 || chain.Parameters["operationMode"] != "documentLoader" {
		t.Fatalf("exported chain = %s v%v %#v, want version 2 reading its loader", chain.Type, chain.TypeVersion, chain.Parameters)
	}
	values := mapAt(mapAt(chain.Parameters["options"])["summarizationMethodAndPrompts"])["values"]
	if prompts := mapAt(values); prompts["combineMapPrompt"] != "part: {text}" || prompts["prompt"] != "whole: {text}" {
		t.Fatalf("exported prompts = %#v, want n8n's names back", values)
	}
	manual := exported.Document.Connections["Manual"]["main"]
	if len(manual) != 1 || len(manual[0]) != 1 || manual[0][0].Node != "Chain" {
		t.Fatalf("Manual's main = %#v, want it back on the chain", manual)
	}
}

func mapAt(value any) map[string]any {
	typed, _ := value.(map[string]any)
	return typed
}

// A chain built here goes out at the version whose output field it has, its
// prompts under n8n's names, and what n8n cannot hold is named.
func TestSummarizationExportWritesTheVersionOfItsOutputField(t *testing.T) {
	t.Parallel()

	document := workflow.Document{
		ID: "wf", Name: "Native",
		Nodes: []workflow.Node{{
			ID: "c", Name: "Chain", Type: nodes.ChainSummarizationNodeType, TypeVersion: nodes.ChainSummarizationV2Version,
			Parameters: map[string]any{
				"operationMode": "nodeInputJson", "summarizationMethod": "stuff", "stuffPrompt": "all: {text}",
				"mapPrompt": "unused: {text}", "outputKey": "output", "chunkSize": float64(800),
				"textToSummarize": map[string]any{"mode": "expression", "value": "{{ $json.body }}"},
				"options":         map[string]any{"maxChunks": float64(20)},
			},
		}},
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	chain := exported.Document.Nodes[0]
	if chain.TypeVersion != 2.1 {
		t.Fatalf("typeVersion = %v, want 2.1 for the output field", chain.TypeVersion)
	}
	values := mapAt(mapAt(mapAt(chain.Parameters["options"])["summarizationMethodAndPrompts"])["values"])
	if values["summarizationMethod"] != "stuff" || values["prompt"] != "all: {text}" || len(values) != 2 {
		t.Fatalf("values = %#v, want stuff's one prompt under prompt", values)
	}
	if chain.Parameters["chunkSize"] != float64(800) {
		t.Fatalf("chunkSize = %#v", chain.Parameters["chunkSize"])
	}
	fields := map[string]bool{}
	for _, lossy := range exported.Lossy {
		fields[lossy.Field] = true
	}
	if !fields["textToSummarize"] || !fields["options.maxChunks"] {
		t.Fatalf("lossy = %+v, want the named text and the chunk bound reported", exported.Lossy)
	}

	document.Nodes[0].Parameters["outputKey"] = "response"
	exported, err = n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	if exported.Document.Nodes[0].TypeVersion != 2 {
		t.Fatalf("typeVersion = %v, want 2 for response", exported.Document.Nodes[0].TypeVersion)
	}
}

// Binary input imports onto the same mode, with the binary property and the
// chunking it reads the file with, and nothing blocking; and it exports back.
func TestSummarizationImportsBinaryInput(t *testing.T) {
	t.Parallel()

	result := importFixture(t, chainFixture(summarizationType, 2,
		`{"operationMode":"nodeInputBinary","chunkingMode":"simple","chunkSize":2000,"chunkOverlap":50,
		  "options":{"binaryDataKey":"report"}}`, `{}`))
	node := nodeByName(result.Document, "Chain")
	if node.Type != n8n.ChainSummarizationType {
		t.Fatalf("imported as %q, want the chain", node.Type)
	}
	if blocking := blockingFor(result, "Chain"); len(blocking) != 0 {
		t.Fatalf("blocking = %+v, want none", blocking)
	}
	if issue, found := summaryIssue(issuesOn(result, "Chain"), "options.binaryDataKey"); found {
		t.Fatalf("binaryDataKey reported as %+v, want it carried", issue)
	}
	options, _ := node.Parameters["options"].(map[string]any)
	if node.Parameters["operationMode"] != "nodeInputBinary" || options["binaryDataKey"] != "report" ||
		node.Parameters["chunkSize"] != float64(2000) || node.Parameters["chunkOverlap"] != float64(50) {
		t.Fatalf("parameters = %#v, want binary input from report, split at 2000 with 50 overlap", node.Parameters)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, exportedNode := range exported.Document.Nodes {
		if exportedNode.Name != "Chain" {
			continue
		}
		exportedOptions, _ := exportedNode.Parameters["options"].(map[string]any)
		if exportedNode.Parameters["operationMode"] != "nodeInputBinary" || exportedOptions["binaryDataKey"] != "report" ||
			exportedNode.Parameters["chunkSize"] == nil {
			t.Fatalf("exported = %#v, want binary input from report with its chunking", exportedNode.Parameters)
		}
		return
	}
	t.Fatal("the chain did not export")
}
