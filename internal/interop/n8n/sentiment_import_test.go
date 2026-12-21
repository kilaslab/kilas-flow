package n8n_test

// n8n's Sentiment Analysis routes each item to one output per category, and
// templates wire a node to each. Both n8n versions land on this server's
// version 2, whose outputs are built from the same categories, so every wire
// lands on the category it left from and the graph compiles.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// sentimentFixture is the template shape: a trigger, the analyser with its
// model, and one node on each of its outputs.
func sentimentFixture(typeVersion float64, options string, branches []string) string {
	nodeList := []string{
		`{"id":"t","name":"Trigger","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}}`,
		`{"id":"s","name":"Sentiment","type":"@n8n/n8n-nodes-langchain.sentimentAnalysis","typeVersion":` + jsonNumber(typeVersion) +
			`,"position":[220,0],"parameters":{"inputText":"={{ $json.snippet }}","options":` + options + `}}`,
		`{"id":"m","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,220],
		  "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}}`,
	}
	outputs := make([]string, 0, len(branches))
	for index, branch := range branches {
		nodeList = append(nodeList, fmt.Sprintf(`{"id":"b%d","name":%q,"type":"n8n-nodes-base.noOp","typeVersion":1,"position":[440,%d],"parameters":{}}`,
			index, branch, index*160))
		outputs = append(outputs, fmt.Sprintf(`[{"node":%q,"type":"main","index":0}]`, branch))
	}
	return `{
	  "name": "Sentiment",
	  "nodes": [` + strings.Join(nodeList, ",") + `],
	  "connections": {
	    "Trigger": {"main": [[{"node":"Sentiment","type":"main","index":0}]]},
	    "Model": {"ai_languageModel": [[{"node":"Sentiment","type":"ai_languageModel","index":0}]]},
	    "Sentiment": {"main": [` + strings.Join(outputs, ",") + `]}
	  }
	}`
}

// sentimentWires maps each of the analyser's output ports to the node its wire
// reaches, by name.
func sentimentWires(t *testing.T, document workflow.Document) map[string]string {
	t.Helper()
	names := map[string]string{}
	for _, node := range document.Nodes {
		names[node.ID] = node.Name
	}
	wires := map[string]string{}
	for _, connection := range document.Connections {
		if connection.Source.NodeID == "s" && connection.Kind == workflow.ConnectionMain {
			wires[connection.Source.Port] = names[connection.Target.NodeID]
		}
	}
	return wires
}

func TestASentimentTemplateBranchingOnEveryCategoryImportsAndCompiles(t *testing.T) {
	t.Parallel()

	for _, version := range []float64{1, 1.1} {
		result := importFixture(t, sentimentFixture(version, `{}`, []string{"Label Positive", "Label Neutral", "Label Negative"}))
		node := nodeByName(result.Document, "Sentiment")
		if node.Type != n8n.SentimentAnalysisType || node.TypeVersion != nodes.SentimentAnalysisV2Version {
			t.Fatalf("v%v imported as %s v%s, want %s v%s", version, node.Type, node.TypeVersion, n8n.SentimentAnalysisType, nodes.SentimentAnalysisV2Version)
		}
		for _, issue := range result.Unsupported {
			if issue.Field == "topology" || issue.NodeName == "Sentiment" {
				t.Errorf("v%v: issue %#v, want none on the analyser or the graph", version, issue)
			}
		}
		wires := sentimentWires(t, result.Document)
		want := map[string]string{"0": "Label Positive", "1": "Label Neutral", "2": "Label Negative"}
		if fmt.Sprint(wires) != fmt.Sprint(want) {
			t.Fatalf("v%v: wires = %v, want each output on its own category's node %v", version, wires, want)
		}
		// The document the import saves compiles, ports and all.
		if refusals := workflow.ShapeRefusals(result.Document, registry(t)); len(refusals) != 0 {
			t.Fatalf("v%v: the imported graph is refused: %#v", version, refusals)
		}
	}
}

func TestSentimentCategoriesAndOptionsCarry(t *testing.T) {
	t.Parallel()

	options := `{"categories":"Delighted, Furious","includeDetailedResults":true,"enableAutoFixing":false,
	  "systemPromptTemplate":"Sort into {categories}.","batching":{"batchSize":10},"somethingElse":1}`
	result := importFixture(t, sentimentFixture(1.1, options, []string{"Thank", "Escalate"}))
	node := nodeByName(result.Document, "Sentiment")
	carried, _ := node.Parameters["options"].(map[string]any)
	if carried["categories"] != "Delighted, Furious" || carried["includeDetailedResults"] != true ||
		carried["enableAutoFixing"] != false || carried["systemPromptTemplate"] != "Sort into {categories}." {
		t.Fatalf("options = %#v, want the categories, detail, auto-fixing and template carried", carried)
	}
	if _, has := carried["batching"]; has {
		t.Fatalf("options = %#v, want batching left out", carried)
	}
	marker, _ := node.Parameters["inputText"].(map[string]any)
	if marker["value"] != "{{ $json.snippet }}" {
		t.Fatalf("inputText = %#v, want the expression carried", node.Parameters["inputText"])
	}
	if wires := sentimentWires(t, result.Document); wires["0"] != "Thank" || wires["1"] != "Escalate" || len(wires) != 2 {
		t.Fatalf("wires = %v, want Delighted on Thank and Furious on Escalate", wires)
	}
	reported := map[string]n8n.IssueSeverity{}
	for _, issue := range result.Unsupported {
		if issue.Field == "topology" {
			t.Errorf("topology issue %#v, want none", issue)
		}
		if issue.NodeName == "Sentiment" {
			reported[issue.Field] = issue.Severity
		}
	}
	if reported["options.batching"] != n8n.SeverityDropped || reported["options.somethingElse"] != n8n.SeverityDropped || len(reported) != 2 {
		t.Fatalf("reported = %v, want batching and the unknown option named as dropped, nothing else", reported)
	}
}

func TestSentimentCategoriesThatCannotBeOutputsAreRefused(t *testing.T) {
	t.Parallel()

	names := make([]string, 0, nodes.MaxSentimentCategories+1)
	for index := range nodes.MaxSentimentCategories + 1 {
		names = append(names, fmt.Sprintf("mood %d", index))
	}
	atCeiling := strings.Join(names[:nodes.MaxSentimentCategories], ", ")
	overCeiling := strings.Join(names, ", ")

	result := importFixture(t, sentimentFixture(1.1, `{"categories":"`+atCeiling+`"}`, []string{"Only"}))
	if node := nodeByName(result.Document, "Sentiment"); node.Type != n8n.SentimentAnalysisType {
		t.Fatalf("%d categories imported as %q, want the analyser", nodes.MaxSentimentCategories, node.Type)
	}
	for _, test := range []struct {
		name, options, wantNeedle string
	}{
		{"an expression", `{"categories":"={{ $json.moods }}"}`, "expression"},
		{"not text", `{"categories":["a","b"]}`, "not a comma-separated text"},
		{"empty", `{"categories":"  "}`, "names no category"},
		{"a blank entry", `{"categories":"Happy, , Sad"}`, "category 2 is blank"},
		{"a repeat", `{"categories":"Happy, Sad, happy"}`, `"happy" twice`},
		{"over the ceiling", `{"categories":"` + overCeiling + `"}`, fmt.Sprintf("at most %d", nodes.MaxSentimentCategories)},
	} {
		result := importFixture(t, sentimentFixture(1.1, test.options, []string{"Only"}))
		if node := nodeByName(result.Document, "Sentiment"); node.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the placeholder", test.name, node.Type)
		}
		blocking := blockingFor(result, "Sentiment")
		if len(blocking) != 1 || !strings.Contains(blocking[0].Reason, test.wantNeedle) {
			t.Errorf("%s: blocking = %#v, want one naming %q", test.name, blocking, test.wantNeedle)
		}
	}
}

func TestSentimentAnalysisRoundTripsWithItsBranches(t *testing.T) {
	t.Parallel()

	for _, version := range []float64{1, 1.1} {
		result := importFixture(t, sentimentFixture(version, `{"categories":"Delighted, Furious, Confused","includeDetailedResults":true}`,
			[]string{"Thank", "Escalate", "Clarify"}))
		exported, err := n8n.Export(result.Document, registry(t))
		if err != nil {
			t.Fatalf("Export() error = %v", err)
		}
		for _, lossy := range exported.Lossy {
			if lossy.NodeName == "Sentiment" {
				t.Errorf("v%v: lossy %#v, want the analyser to go back out whole", version, lossy)
			}
		}
		var found bool
		for _, node := range exported.Document.Nodes {
			if node.Name != "Sentiment" {
				continue
			}
			found = true
			// Version 1, which runs the items in order as this server does;
			// 1.1 would batch them five at a time in parallel.
			if node.Type != "@n8n/n8n-nodes-langchain.sentimentAnalysis" || node.TypeVersion != 1 {
				t.Fatalf("v%v: exported as %s v%v, want n8n's analyser at 1", version, node.Type, node.TypeVersion)
			}
			options, _ := node.Parameters["options"].(map[string]any)
			if options["categories"] != "Delighted, Furious, Confused" || options["includeDetailedResults"] != true {
				t.Fatalf("v%v: options = %#v, want the categories and detail back", version, options)
			}
			// Absent in n8n, so off there; it went in as false and comes back so.
			if options["enableAutoFixing"] != false {
				t.Fatalf("v%v: enableAutoFixing = %#v, want false, as n8n read the absent option", version, options["enableAutoFixing"])
			}
			if node.Parameters["inputText"] != "={{ $json.snippet }}" {
				t.Fatalf("v%v: inputText = %#v, want the expression back in n8n's spelling", version, node.Parameters["inputText"])
			}
		}
		if !found {
			t.Fatalf("v%v: the analyser was not exported", version)
		}
		outputs := exported.Document.Connections["Sentiment"]["main"]
		if len(outputs) != 3 {
			t.Fatalf("v%v: exported outputs = %#v, want three slots", version, outputs)
		}
		for index, want := range []string{"Thank", "Escalate", "Clarify"} {
			if len(outputs[index]) != 1 || outputs[index][0].Node != want {
				t.Errorf("v%v: output %d = %#v, want %s", version, index, outputs[index], want)
			}
		}
	}
}

// A native workflow saved with version 1 goes out as n8n's analyser, and the
// report says its one wire now leaves the first category only.
func TestAVersionOneSentimentExportsWithItsDifferenceNamed(t *testing.T) {
	t.Parallel()

	document := workflow.Document{
		Nodes: []workflow.Node{
			{ID: "t", Name: "Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "s", Name: "Sentiment", Type: n8n.SentimentAnalysisType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"inputText": "hi", "options": map[string]any{"systemPromptTemplate": "Judge it."}}},
			{ID: "n", Name: "Next", Type: "kilasflow.noOp", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{
			{Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "t", Port: "main"}, Target: workflow.Endpoint{NodeID: "s", Port: "main"}},
			{Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "s", Port: "main"}, Target: workflow.Endpoint{NodeID: "n", Port: "main"}},
		},
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	named := false
	for _, lossy := range exported.Lossy {
		if lossy.NodeName == "Sentiment" && lossy.Field == "outputs" && strings.Contains(lossy.Reason, "first category") {
			named = true
		}
	}
	if !named {
		t.Fatalf("lossy = %#v, want the single output's difference named", exported.Lossy)
	}
	outputs := exported.Document.Connections["Sentiment"]["main"]
	if len(outputs) == 0 || len(outputs[0]) != 1 || outputs[0][0].Node != "Next" {
		t.Fatalf("outputs = %#v, want the one wire on the first slot", outputs)
	}
	for _, node := range exported.Document.Nodes {
		if node.Name == "Sentiment" {
			options, _ := node.Parameters["options"].(map[string]any)
			if options["systemPromptTemplate"] != "Judge it." || options["enableAutoFixing"] != true || node.TypeVersion != 1 {
				t.Fatalf("exported = %#v, want the template, auto-fixing on (as version 1 repairs) and version 1", node)
			}
		}
	}
}

// Auto-fixing is off in n8n when the option is absent (its code reads the
// option as a plain truthy value) and on here, where the field defaults to
// true. Import writes n8n's reading down as false; export writes this
// server's as true. Batching left empty is not reported as dropped.
func TestSentimentAutoFixingIsWrittenExplicitlyEachWay(t *testing.T) {
	t.Parallel()

	for _, options := range []string{`{}`, `{"batching":{}}`, `{"includeDetailedResults":true}`} {
		result := importFixture(t, sentimentFixture(1.1, options, []string{"A", "B", "C"}))
		node := nodeByName(result.Document, "Sentiment")
		carried, _ := node.Parameters["options"].(map[string]any)
		if carried["enableAutoFixing"] != false {
			t.Errorf("%s: options = %#v, want enableAutoFixing false, as n8n read the absent option", options, carried)
		}
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Sentiment" {
				t.Errorf("%s: issue %#v, want none", options, issue)
			}
		}
	}
	// No options at all reads the same.
	fixture := strings.Replace(sentimentFixture(1, `{}`, []string{"A"}), `,"options":{}`, ``, 1)
	node := nodeByName(importFixture(t, fixture).Document, "Sentiment")
	if carried, _ := node.Parameters["options"].(map[string]any); carried["enableAutoFixing"] != false {
		t.Errorf("no options: options = %#v, want enableAutoFixing false", node.Parameters["options"])
	}

	for _, test := range []struct {
		name    string
		options any
		want    any
	}{
		{"absent", map[string]any{"categories": "Up, Down"}, true},
		{"no options at all", nil, true},
		{"set off", map[string]any{"enableAutoFixing": false}, false},
		{"set on", map[string]any{"enableAutoFixing": true}, true},
	} {
		parameters := map[string]any{"inputText": "hi"}
		if test.options != nil {
			parameters["options"] = test.options
		}
		document := workflow.Document{Nodes: []workflow.Node{
			{ID: "s", Name: "Sentiment", Type: n8n.SentimentAnalysisType, TypeVersion: nodes.SentimentAnalysisV2Version, Parameters: parameters},
		}}
		exported, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatalf("%s: Export() error = %v", test.name, err)
		}
		options, _ := exported.Document.Nodes[0].Parameters["options"].(map[string]any)
		if options["enableAutoFixing"] != test.want {
			t.Errorf("%s: exported options = %#v, want enableAutoFixing %v", test.name, options, test.want)
		}
	}
}

// sentimentTrailingFixture is the analyser with its outputs wired as given,
// slot by slot ("" for an unwired slot), and onError set when not empty.
func sentimentTrailingFixture(categories, onError string, slots []string) string {
	nodeList := []string{
		`{"id":"t","name":"Trigger","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}}`,
		`{"id":"s","name":"Sentiment","type":"@n8n/n8n-nodes-langchain.sentimentAnalysis","typeVersion":1.1,"position":[220,0],` +
			`"onError":` + fmt.Sprintf("%q", onError) + `,"parameters":{"inputText":"={{ $json.snippet }}","options":{"categories":` +
			fmt.Sprintf("%q", categories) + `}}}`,
		`{"id":"m","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[220,220],
		  "parameters":{"model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}}`,
	}
	outputs := make([]string, 0, len(slots))
	for index, branch := range slots {
		if branch == "" {
			outputs = append(outputs, `[]`)
			continue
		}
		nodeList = append(nodeList, fmt.Sprintf(`{"id":"b%d","name":%q,"type":"n8n-nodes-base.noOp","typeVersion":1,"position":[440,%d],"parameters":{}}`,
			index, branch, index*160))
		outputs = append(outputs, fmt.Sprintf(`[{"node":%q,"type":"main","index":0}]`, branch))
	}
	return `{
	  "name": "Sentiment",
	  "nodes": [` + strings.Join(nodeList, ",") + `],
	  "connections": {
	    "Trigger": {"main": [[{"node":"Sentiment","type":"main","index":0}]]},
	    "Model": {"ai_languageModel": [[{"node":"Sentiment","type":"ai_languageModel","index":0}]]},
	    "Sentiment": {"main": [` + strings.Join(outputs, ",") + `]}
	  }
	}`
}

// A trailing comma gives n8n's analyser an output named by nothing. With no
// wire on it, it is dropped and reported as lossy, and the node imports and
// compiles; with a wire on it, or a blank in the middle, the list is refused.
// Under continueErrorOutput the error output, in the slot past the blank one
// in n8n, lands on the error port.
func TestSentimentTrailingBlankCategoriesAreDroppedWhenUnwired(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name, categories, onError string
		slots                     []string
		wantCategories            string
		wantWires                 map[string]string
	}{
		{"one trailing comma", "Positive, Neutral, Negative,", "", []string{"P", "U", "N"},
			"Positive, Neutral, Negative", map[string]string{"0": "P", "1": "U", "2": "N"}},
		{"two, with the blank slots written", "Up, Down, , ", "", []string{"U", "D", "", ""},
			"Up, Down", map[string]string{"0": "U", "1": "D"}},
		{"the error output past the blank one", "Positive, Neutral, Negative,", "continueErrorOutput",
			[]string{"P", "", "N", "", "Failed"},
			"Positive, Neutral, Negative", map[string]string{"0": "P", "2": "N", "error": "Failed"}},
	} {
		result := importFixture(t, sentimentTrailingFixture(test.categories, test.onError, test.slots))
		node := nodeByName(result.Document, "Sentiment")
		if node.Type != n8n.SentimentAnalysisType {
			t.Fatalf("%s: imported as %q (%#v), want the analyser", test.name, node.Type, result.Unsupported)
		}
		if options, _ := node.Parameters["options"].(map[string]any); options["categories"] != test.wantCategories {
			t.Errorf("%s: categories = %#v, want %q", test.name, options["categories"], test.wantCategories)
		}
		if wires := sentimentWires(t, result.Document); fmt.Sprint(wires) != fmt.Sprint(test.wantWires) {
			t.Errorf("%s: wires = %v, want %v", test.name, wires, test.wantWires)
		}
		lossy := 0
		for _, issue := range result.Unsupported {
			if issue.NodeName != "Sentiment" {
				continue
			}
			if issue.Field != "options.categories" || issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "trailing comma") {
				t.Errorf("%s: issue %#v, want only the dropped blanks reported as lossy", test.name, issue)
			}
			lossy++
		}
		if lossy != 1 {
			t.Errorf("%s: %d issues on the analyser, want the one lossy note", test.name, lossy)
		}
		if refusals := workflow.ShapeRefusals(result.Document, registry(t)); len(refusals) != 0 {
			t.Errorf("%s: the imported graph is refused: %#v", test.name, refusals)
		}
	}

	for _, test := range []struct {
		name, categories string
		slots            []string
		wantNeedle       string
	}{
		{"a wire on the blank output", "Positive, Neutral, Negative,", []string{"P", "U", "N", "Empty"}, "category 4 is blank"},
		{"a blank in the middle", "Positive, , Negative", []string{"P", "", "N"}, "category 2 is blank"},
	} {
		result := importFixture(t, sentimentTrailingFixture(test.categories, "", test.slots))
		if node := nodeByName(result.Document, "Sentiment"); node.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the placeholder", test.name, node.Type)
		}
		blocking := blockingFor(result, "Sentiment")
		if len(blocking) != 1 || !strings.Contains(blocking[0].Reason, test.wantNeedle) {
			t.Errorf("%s: blocking = %#v, want one naming %q", test.name, blocking, test.wantNeedle)
		}
	}
}
