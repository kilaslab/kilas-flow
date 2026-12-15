package nodes_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// facebookGraphRunShape is written for this test, in the shape n8n exports:
// three post IDs split into items, each read through the Graph API with its
// comments' fields, the node's ID from an expression, and Continue on fail
// set as n8n 1.x writes it.
const facebookGraphRunShape = `{
  "name": "Read post comments",
  "nodes": [
    {"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
    {"id":"b","name":"Posts","type":"n8n-nodes-base.set","typeVersion":3.4,"position":[200,0],"parameters":{
      "assignments":{"assignments":[{"id":"1","name":"ids","type":"array","value":"[\"111_1\",\"gone\",\"333_3\"]"}]},"options":{}}},
    {"id":"c","name":"One Per Post","type":"n8n-nodes-base.splitOut","typeVersion":1,"position":[400,0],"parameters":{"fieldToSplitOut":"ids","options":{}}},
    {"id":"d","name":"Comments","type":"n8n-nodes-base.facebookGraphApi","typeVersion":1,"position":[600,0],"onError":"continueRegularOutput",
     "parameters":{"edge":"comments","graphApiVersion":"v20.0","node":"={{ $json.ids }}",
       "options":{"fields":{"field":[{"name":"id"},{"name":"message"}]},"queryParameters":{"parameter":[{"name":"limit","value":"=2"}]}}}}
  ],
  "connections": {
    "Start": {"main": [[{"node":"Posts","type":"main","index":0}]]},
    "Posts": {"main": [[{"node":"One Per Post","type":"main","index":0}]]},
    "One Per Post": {"main": [[{"node":"Comments","type":"main","index":0}]]}
  }
}`

// An imported Graph read runs once per item through the engine, and under
// Continue on fail the item Graph refuses becomes an error item with Graph's
// status and code while the items before and after it are read.
func TestAnImportedFacebookGraphReadContinuesPastARefusedItem(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	imported, err := n8n.Import([]byte(facebookGraphRunShape), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, issue := range imported.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue on %q (%s): %s", issue.NodeName, issue.Field, issue.Reason)
		}
	}
	document := imported.Document
	document.ID = "wf_facebook_graph"
	for index, candidate := range document.Nodes {
		if candidate.Name == "Comments" {
			if candidate.Type != nodes.FacebookGraphAPINodeType {
				t.Fatalf("the Graph node imported as %q", candidate.Type)
			}
			document.Nodes[index].Credentials = map[string]string{nodes.FacebookGraphAPICredentialType: "meta"}
		}
	}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	setup := newGraphSetup(t, func(call graphCall) (int, string) {
		if strings.Contains(call.RawPath, "gone") {
			return http.StatusNotFound, `{"error":{"message":"Unsupported get request. Object with ID 'gone' does not exist","type":"GraphMethodException","code":100,"error_subcode":33,"fbtrace_id":"Zz9"}}`
		}
		return http.StatusOK, `{"data":[{"id":"c","message":"hello"}],"read":"` + call.RawPath + `"}`
	})
	composed := engine.NewRegistry()
	if err := nodes.RegisterExecutors(composed, setup.policy, sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executors := engine.NewRegistry()
	for _, id := range composed.Registered() {
		executor, _ := composed.Lookup(id)
		if id == nodes.FacebookGraphAPIExecutorID {
			executor = setup.executor
		}
		if err := executors.Register(id, executor); err != nil {
			t.Fatalf("Register(%s) error = %v", id, err)
		}
	}
	request := setup.request
	request.Input = workflow.Item{JSON: map[string]any{}}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, request)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	calls := setup.graph.received()
	if len(calls) != 3 {
		t.Fatalf("the Graph stand-in received %d calls, want one per post", len(calls))
	}
	for index, want := range []string{"/v20.0/111_1/comments", "/v20.0/gone/comments", "/v20.0/333_3/comments"} {
		if calls[index].RawPath != want || calls[index].Query.Get("fields") != "id,message" || calls[index].Query.Get("limit") != "2" {
			t.Errorf("call %d = %s?%s, want %s with the fields and limit 2", index, calls[index].RawPath, calls[index].Query.Encode(), want)
		}
	}

	var commentsID string
	for _, candidate := range ir.Nodes {
		if candidate.Name == "Comments" {
			commentsID = candidate.ID
		}
	}
	items := result.Output[commentsID][0]
	if len(items) != 3 {
		t.Fatalf("Comments gave %d items, want three: two answers and one error item", len(items))
	}
	if items[0].JSON["read"] != "/v20.0/111_1/comments" || items[2].JSON["read"] != "/v20.0/333_3/comments" {
		t.Errorf("first and last items = %#v, %#v, want the two answers in order", items[0].JSON, items[2].JSON)
	}
	failure, _ := items[1].JSON[engine.ErrorItemKey].(map[string]any)
	if failure["httpCode"] != "404" || failure["code"] != float64(100) || failure["error_subcode"] != float64(33) || failure["type"] != "GraphMethodException" ||
		!strings.Contains(graphText(failure["message"]), "does not exist") {
		t.Errorf("middle item = %#v, want an error item with Graph's status, code, type and message", items[1].JSON)
	}
}

func graphText(value any) string {
	text, _ := value.(string)
	return text
}
