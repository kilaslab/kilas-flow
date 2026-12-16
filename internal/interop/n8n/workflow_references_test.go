package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/property"
)

// A caller that calls three sub-workflows, each named its own way, a tool
// that calls a fourth, a self-reference, and a call whose workflow is typed
// into the node.
const subWorkflowCallerFixture = `{
  "name": "Caller",
  "nodes": [
    {"id":"t","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
    {"id":"a","name":"By ID","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[200,0],"parameters":{
      "workflowId":{"__rl":true,"mode":"id","value":"n8nAAA"},"options":{}}},
    {"id":"b","name":"From list","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[400,0],"parameters":{
      "workflowId":{"__rl":true,"mode":"list","value":"n8nBBB","cachedResultName":"Enrich"},"options":{}}},
    {"id":"c","name":"By URL","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[600,0],"parameters":{
      "workflowId":{"__rl":true,"mode":"url","value":"https://n8n.example/workflow/n8nCCC?tab=x"},"options":{}}},
    {"id":"d","name":"Unmapped","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[800,0],"parameters":{
      "workflowId":{"__rl":true,"mode":"id","value":"n8nZZZ"},"options":{}}},
    {"id":"e","name":"Inline","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[1000,0],"parameters":{
      "source":"parameter","workflowJson":"{}","options":{}}},
    {"id":"m","name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1.2,"position":[0,300],"parameters":{
      "model":{"__rl":true,"mode":"list","value":"gpt-4o-mini"},"options":{}}},
    {"id":"g","name":"Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":1.7,"position":[1200,0],"parameters":{"options":{}}},
    {"id":"w","name":"Lookup tool","type":"@n8n/n8n-nodes-langchain.toolWorkflow","typeVersion":2,"position":[1200,300],"parameters":{
      "name":"lookup","description":"Looks a customer up.",
      "workflowId":{"__rl":true,"mode":"id","value":"n8nDDD"},
      "workflowInputs":{"mappingMode":"defineBelow","value":{},"matchingColumns":[],"schema":[],"attemptToConvertTypes":false,"convertFieldsToString":false}}},
    {"id":"s","name":"Self tool","type":"@n8n/n8n-nodes-langchain.toolWorkflow","typeVersion":2,"position":[1400,300],"parameters":{
      "name":"again","description":"Calls this workflow.",
      "workflowId":{"__rl":true,"mode":"id","value":"={{ $workflow.id }}"},
      "workflowInputs":{"mappingMode":"defineBelow","value":{},"matchingColumns":[],"schema":[],"attemptToConvertTypes":false,"convertFieldsToString":false}}}
  ],
  "connections": {
    "Start": {"main": [[{"node":"By ID","type":"main","index":0}]]},
    "By ID": {"main": [[{"node":"From list","type":"main","index":0}]]},
    "From list": {"main": [[{"node":"By URL","type":"main","index":0}]]},
    "By URL": {"main": [[{"node":"Unmapped","type":"main","index":0}]]},
    "Unmapped": {"main": [[{"node":"Inline","type":"main","index":0}]]},
    "Inline": {"main": [[{"node":"Agent","type":"main","index":0}]]},
    "Model": {"ai_languageModel": [[{"node":"Agent","type":"ai_languageModel","index":0}]]},
    "Lookup tool": {"ai_tool": [[{"node":"Agent","type":"ai_tool","index":0}]]},
    "Self tool": {"ai_tool": [[{"node":"Agent","type":"ai_tool","index":0}]]}
  }
}`

func workflowIDIssues(result n8n.ImportResult) map[string][]n8n.ImportIssue {
	issues := map[string][]n8n.ImportIssue{}
	for _, issue := range result.Unsupported {
		if issue.Field == "workflowId" || issue.Field == "source" {
			issues[issue.NodeName] = append(issues[issue.NodeName], issue)
		}
	}
	return issues
}

func calledWorkflow(t *testing.T, result n8n.ImportResult, name string) any {
	t.Helper()
	locator, ok := property.ReadLocator(nodeByName(result.Document, name).Parameters["workflowId"])
	if !ok {
		return nil
	}
	return locator.Value
}

// Without a map, every call to an n8n workflow ID says, as a blocking issue,
// that the ID means nothing here: the tool too, which imported clean and
// failed only when the agent picked it.
func TestSubWorkflowCallsToN8NIDsBlockWithoutAMap(t *testing.T) {
	t.Parallel()
	result := importFixture(t, subWorkflowCallerFixture)
	issues := workflowIDIssues(result)
	for _, name := range []string{"By ID", "From list", "By URL", "Unmapped", "Lookup tool", "Inline"} {
		blocking := false
		for _, issue := range issues[name] {
			blocking = blocking || issue.Severity == n8n.SeverityBlocking
		}
		if !blocking {
			t.Errorf("%s: issues %v, want a blocking one about the workflow it calls", name, issues[name])
		}
	}
	if len(issues["Self tool"]) != 0 {
		t.Errorf("Self tool: issues %v, want none for $workflow.id", issues["Self tool"])
	}
	if got := calledWorkflow(t, result, "By ID"); got != "n8nAAA" {
		t.Errorf("By ID calls %v, want the n8n ID kept for the author to replace", got)
	}
}

// With a map, each mapped call points at its KilasFlow workflow, whether n8n
// named it by ID, from its list or by URL, and its report goes. What the map
// does not name keeps its report, and so does a workflow typed into the node.
func TestMappedSubWorkflowCallsPointAtTheirKilasFlowWorkflows(t *testing.T) {
	t.Parallel()
	result, err := n8n.ImportWith([]byte(subWorkflowCallerFixture), registry(t), n8n.ImportOptions{
		WorkflowIDs: map[string]string{"n8nAAA": "kf-a", "n8nBBB": "kf-b", "n8nCCC": "kf-c", "n8nDDD": "kf-d"},
	})
	if err != nil {
		t.Fatalf("ImportWith() error = %v", err)
	}
	for name, want := range map[string]string{"By ID": "kf-a", "From list": "kf-b", "By URL": "kf-c", "Lookup tool": "kf-d"} {
		if got := calledWorkflow(t, result, name); got != want {
			t.Errorf("%s calls %v, want %s", name, got, want)
		}
		locator, _ := property.ReadLocator(nodeByName(result.Document, name).Parameters["workflowId"])
		if locator.Mode != "id" {
			t.Errorf("%s locator mode = %q, want id", name, locator.Mode)
		}
	}
	issues := workflowIDIssues(result)
	for _, name := range []string{"By ID", "From list", "By URL", "Lookup tool", "Self tool"} {
		if len(issues[name]) != 0 {
			t.Errorf("%s: issues %v, want none once mapped", name, issues[name])
		}
	}
	if len(issues["Unmapped"]) == 0 || calledWorkflow(t, result, "Unmapped") != "n8nZZZ" {
		t.Errorf("Unmapped: issues %v calling %v, want it left as imported", issues["Unmapped"], calledWorkflow(t, result, "Unmapped"))
	}
	if len(issues["Inline"]) == 0 {
		t.Error("Inline: no issue, want the typed-in workflow reported")
	}
	if inner, _ := calledWorkflow(t, result, "Self tool").(map[string]any); inner["value"] != "{{ $workflow.id }}" {
		t.Errorf("Self tool calls %v, want the $workflow.id expression untouched", calledWorkflow(t, result, "Self tool"))
	}
}

// An empty map is Import.
func TestImportWithNoMapIsImport(t *testing.T) {
	t.Parallel()
	plain := importFixture(t, subWorkflowCallerFixture)
	with, err := n8n.ImportWith([]byte(subWorkflowCallerFixture), registry(t), n8n.ImportOptions{})
	if err != nil {
		t.Fatalf("ImportWith() error = %v", err)
	}
	if len(plain.Unsupported) != len(with.Unsupported) {
		t.Fatalf("issues: %d with no map, %d from Import", len(with.Unsupported), len(plain.Unsupported))
	}
}

// A paste maps the same way.
func TestPastedSubWorkflowCallsMapToo(t *testing.T) {
	t.Parallel()
	result, err := n8n.ImportFragmentWith([]byte(subWorkflowCallerFixture), registry(t), n8n.ImportOptions{
		WorkflowIDs: map[string]string{"n8nAAA": "kf-a"},
	})
	if err != nil {
		t.Fatalf("ImportFragmentWith() error = %v", err)
	}
	if got := calledWorkflow(t, result, "By ID"); got != "kf-a" {
		t.Errorf("By ID calls %v, want kf-a", got)
	}
	if issues := workflowIDIssues(result); len(issues["By ID"]) != 0 {
		t.Errorf("By ID: issues %v, want none once mapped", issues["By ID"])
	}
}

// The calls a map could change are listed before it is applied: each n8n ID
// once, in the order it first appears, with every node that calls it, however
// n8n named it. A self-reference, an expression and a workflow typed into the
// node name no ID, so none is listed.
func TestWorkflowReferencesListEachCalledN8NIDOnce(t *testing.T) {
	t.Parallel()
	fixture := strings.Replace(subWorkflowCallerFixture, `{"id":"m",`, `{"id":"x","name":"Again by ID","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[200,200],"parameters":{
      "workflowId":"n8nAAA","options":{}}},
    {"id":"y","name":"From expression","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[400,200],"parameters":{
      "workflowId":{"__rl":true,"mode":"id","value":"={{ $json.target }}"},"options":{}}},
    {"id":"m",`, 1)
	result, err := n8n.ImportFragmentWith([]byte(fixture), registry(t), n8n.ImportOptions{
		WorkflowIDs: map[string]string{"n8nBBB": "kf-b"},
	})
	if err != nil {
		t.Fatalf("ImportFragmentWith() error = %v", err)
	}
	type row struct{ id, target, nodes string }
	got := []row{}
	for _, reference := range result.WorkflowReferences {
		names := []string{}
		for _, node := range reference.Nodes {
			names = append(names, node.Name)
		}
		got = append(got, row{reference.N8NWorkflowID, reference.WorkflowID, strings.Join(names, ",")})
	}
	want := []row{
		{"n8nAAA", "", "By ID,Again by ID"},
		{"n8nBBB", "kf-b", "From list"},
		{"n8nCCC", "", "By URL"},
		{"n8nZZZ", "", "Unmapped"},
		{"n8nDDD", "", "Lookup tool"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WorkflowReferences =\n%v\nwant\n%v", got, want)
	}
	// Read before the map rewrote the call, which now names kf-b.
	if got := calledWorkflow(t, result, "From list"); got != "kf-b" {
		t.Errorf("From list calls %v, want kf-b", got)
	}
}

// A whole-workflow import lists them too, and a document that calls nothing
// lists none.
func TestWorkflowReferencesOnImport(t *testing.T) {
	t.Parallel()
	result, err := n8n.ImportWith([]byte(subWorkflowCallerFixture), registry(t), n8n.ImportOptions{})
	if err != nil {
		t.Fatalf("ImportWith() error = %v", err)
	}
	if len(result.WorkflowReferences) != 5 {
		t.Errorf("WorkflowReferences = %v, want 5 IDs", result.WorkflowReferences)
	}
	none, err := n8n.ImportWith([]byte(`{"name":"Plain","nodes":[{"id":"t","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}}],"connections":{}}`), registry(t), n8n.ImportOptions{})
	if err != nil {
		t.Fatalf("ImportWith() error = %v", err)
	}
	if none.WorkflowReferences == nil || len(none.WorkflowReferences) != 0 {
		t.Errorf("WorkflowReferences = %#v, want an empty list", none.WorkflowReferences)
	}
}
