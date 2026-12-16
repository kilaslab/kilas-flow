package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const kilasFlowN8NType = "n8n-nodes-base.n8n"

// The importer mirrors the node's type and passes only what the node runs.
func TestKilasFlowImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.KilasFlowNodeType != nodes.KilasFlowNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.KilasFlowNodeType, nodes.KilasFlowNodeType)
	}
	for _, pair := range []string{"workflow.getAll", "workflow.get", "workflow.activate", "workflow.deactivate", "execution.getAll", "execution.get", "execution.delete"} {
		resource, operation, _ := strings.Cut(pair, ".")
		if !nodes.KilasFlowSupports(resource, operation) {
			t.Errorf("the importer passes %s, which the node does not run", pair)
		}
	}
	for _, status := range []string{"success", "error", "waiting"} {
		if !nodes.KilasFlowSupportsStatus(status) {
			t.Errorf("the importer passes status %q, which the node does not filter by", status)
		}
	}
	for _, pair := range []string{"workflow.create", "workflow.update", "workflow.delete", "workflow.getVersion"} {
		resource, operation, _ := strings.Cut(pair, ".")
		if nodes.KilasFlowSupports(resource, operation) {
			t.Errorf("the node now runs %s: let the importer pass it, and say why it is safe", pair)
		}
	}
}

func kilasFlowValidate(t *testing.T, imported workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.KilasFlowNodeType, workflow.V(1))
	if !found {
		t.Fatal("the KilasFlow node is not registered")
	}
	return definition.Validate(imported)
}

func idLocator(value any) map[string]any {
	return property.WriteLocator(property.Locator{Mode: "id", Value: value})
}

// Every operation version 1 offers that the node runs imports as the native
// node, writes down what an export left out, and goes back out as it came.
// The shapes are those the template corpus holds: a listing with filters, a
// workflow get, and an execution get with its details.
func TestKilasFlowShapesImportAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		want             map[string]any
		blocking         string
		exported         string
	}{
		{
			name:       "every workflow, as n8n's default lists them",
			parameters: `{"filters":{},"requestOptions":{}}`,
			want:       map[string]any{"resource": "workflow", "operation": "getAll", "returnAll": true, "filters": map[string]any{}},
			exported:   `{"filters":{}}`,
		},
		{
			name:       "active workflows by tag and name",
			parameters: `{"filters":{"activeWorkflows":true,"tags":"nightly,sales","name":"={{ $json.name }}"},"requestOptions":{}}`,
			want: map[string]any{"filters": map[string]any{
				"activeWorkflows": true, "tags": "nightly,sales", "name": outlookExpression("{{ $json.name }}"),
			}},
			exported: `{"filters":{"activeWorkflows":true,"tags":"nightly,sales","name":"={{ $json.name }}"}}`,
		},
		{
			name:       "a limited listing",
			parameters: `{"returnAll":false,"limit":20,"filters":{"activeWorkflows":false}}`,
			want:       map[string]any{"returnAll": false, "limit": 20.0},
		},
		{
			name:       "the workflow itself",
			parameters: `{"operation":"get","workflowId":{"__rl":true,"value":"={{ $workflow.id }}","mode":"id"},"requestOptions":{}}`,
			want:       map[string]any{"operation": "get", "workflowId": idLocator(outlookExpression("{{ $workflow.id }}"))},
			exported:   `{"operation":"get","workflowId":{"__rl":true,"value":"={{ $workflow.id }}","mode":"id"}}`,
		},
		{
			name:       "a workflow by an item's ID",
			parameters: `{"operation":"deactivate","workflowId":{"__rl":true,"value":"={{ $json.id }}","mode":"id"}}`,
			want:       map[string]any{"operation": "deactivate", "workflowId": idLocator(outlookExpression("{{ $json.id }}"))},
		},
		{
			name:       "a workflow by its n8n ID",
			parameters: `{"operation":"activate","workflowId":{"__rl":true,"value":"Ab12Cd34","mode":"list","cachedResultName":"Orders"},"additionalFields":{}}`,
			want:       map[string]any{"operation": "activate", "workflowId": idLocator("Ab12Cd34")},
			blocking:   "n8n workflow ID",
			exported:   `{"operation":"activate","workflowId":{"__rl":true,"value":"Ab12Cd34","mode":"id"}}`,
		},
		{
			name:       "an execution with its details",
			parameters: `{"resource":"execution","operation":"get","executionId":"={{ $json.executionId }}","options":{"activeWorkflows":true},"requestOptions":{}}`,
			want: map[string]any{
				"resource": "execution", "operation": "get",
				"executionId": outlookExpression("{{ $json.executionId }}"), "options": map[string]any{"includeData": true},
			},
			exported: `{"resource":"execution","operation":"get","executionId":"={{ $json.executionId }}","options":{"activeWorkflows":true}}`,
		},
		{
			name:       "failed executions of this workflow",
			parameters: `{"resource":"execution","returnAll":true,"filters":{"workflowId":{"__rl":true,"value":"={{ $workflow.id }}","mode":"id"},"status":"error"}}`,
			want: map[string]any{"operation": "getAll", "returnAll": true, "filters": map[string]any{
				"workflowId": outlookExpression("{{ $workflow.id }}"), "status": "error",
			}},
		},
		{
			name:       "executions of a workflow named by URL",
			parameters: `{"resource":"execution","limit":5,"filters":{"workflowId":{"__rl":true,"value":"https://n8n.example.com/workflow/Zz99","mode":"url"}}}`,
			want:       map[string]any{"filters": map[string]any{"workflowId": "Zz99"}},
			blocking:   "n8n workflow ID",
			exported:   `{"resource":"execution","limit":5,"filters":{"workflowId":{"__rl":true,"value":"Zz99","mode":"id"}}}`,
		},
		{
			name:       "delete an execution",
			parameters: `{"resource":"execution","operation":"delete","executionId":"123"}`,
			want:       map[string]any{"operation": "delete", "executionId": "123"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, kilasFlowN8NType, 1, test.parameters)
			if imported.Type != nodes.KilasFlowNodeType || imported.TypeVersion.Float() != 1 {
				t.Fatalf("imported as %s@%v, want %s@1: %+v", imported.Type, imported.TypeVersion, nodes.KilasFlowNodeType, result.Unsupported)
			}
			blocking := blockingFor(result, "Legacy")
			if test.blocking == "" && len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			if test.blocking != "" && (len(blocking) != 1 || !strings.Contains(blocking[0].Reason, test.blocking)) {
				t.Errorf("blocking issues = %+v, want one naming %q", blocking, test.blocking)
			}
			if _, carried := imported.Parameters["requestOptions"]; carried {
				t.Errorf("requestOptions was carried: %#v", imported.Parameters)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if err := kilasFlowValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != kilasFlowN8NType || exported.TypeVersion != 1 {
				t.Errorf("exported as %s@%v, want @1", exported.Type, exported.TypeVersion)
			}
			wantBack := test.exported
			if wantBack == "" {
				wantBack = test.parameters
			}
			if want := decodeParameters(t, wantBack); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v\nwant %#v", exported.Parameters, want)
			}
		})
	}
}

// The n8nApi credential is left behind with a note rather than a blocking
// issue: the node needs none, because it acts on this workspace. Request
// options a user set are reported one by one.
func TestKilasFlowImportReleasesTheN8NCredential(t *testing.T) {
	t.Parallel()
	result := importFixture(t, `{
	  "name": "Backup",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Legacy","type":"n8n-nodes-base.n8n","typeVersion":1,"position":[220,0],
	     "parameters":{"filters":{},"requestOptions":{"timeout":5000,"allowUnauthorizedCerts":false,"proxy":""}},
	     "credentials":{"n8nApi":{"id":"7","name":"n8n account"}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Legacy","type":"main","index":0}]]}}
	}`)
	imported := nodeByName(result.Document, "Legacy")
	if imported.Type != nodes.KilasFlowNodeType || len(imported.Credentials) != 0 {
		t.Fatalf("imported as %s with credentials %v", imported.Type, imported.Credentials)
	}
	if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
		t.Errorf("blocking issues: %+v", blocking)
	}
	var credential, timeout bool
	for _, issue := range result.Unsupported {
		switch {
		case issue.Field == "credentials":
			credential = issue.Severity == n8n.SeverityLossy && strings.Contains(issue.Reason, "acts on this workspace")
		case issue.Field == "requestOptions.timeout":
			timeout = issue.Severity == n8n.SeverityDropped
		case strings.HasPrefix(issue.Field, "requestOptions."):
			t.Errorf("an unset request option was reported: %+v", issue)
		}
	}
	if !credential || !timeout {
		t.Errorf("issues = %+v, want a lossy note on the credential and the timeout dropped", result.Unsupported)
	}
}

// What the node does not do arrives as the placeholder, with a blocking issue
// that names it, never as a node that would act differently.
func TestKilasFlowRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		version          float64
		reason           string
	}{
		{"a security audit", `{"resource":"audit","operation":"generate"}`, 1, "security audit"},
		{"a credential", `{"resource":"credential","operation":"create","name":"x","credentialTypeName":"githubApi","data":"{}"}`, 1, "manage credentials"},
		{"a workflow from JSON", `{"operation":"create","workflowObject":"{}"}`, 1, "workflow: create"},
		{"a workflow update", `{"operation":"update","workflowId":{"__rl":true,"value":"1","mode":"id"},"workflowObject":"{}"}`, 1, "workflow: update"},
		{"a workflow delete", `{"operation":"delete","workflowId":{"__rl":true,"value":"1","mode":"id"}}`, 1, "tenant-wide key"},
		{"a workflow version", `{"operation":"getVersion","workflowId":{"__rl":true,"value":"1","mode":"id"},"versionId":"v"}`, 1, "workflow: getVersion"},
		{"a project's workflows", `{"filters":{"projectId":"p1"}}`, 1, "no projects"},
		{"a chosen version activated", `{"operation":"activate","workflowId":{"__rl":true,"value":"1","mode":"id"},"additionalFields":{"versionId":"v2"}}`, 1, "additionalFields.versionId"},
		{"a status the node lacks", `{"resource":"execution","filters":{"status":"crashed"}}`, 1, `status "crashed"`},
		{"a parameter it does not read", `{"operation":"get","workflowId":"1","includeTags":true}`, 1, "sets includeTags"},
		{"an operation by expression", `{"operation":"={{ $json.op }}"}`, 1, "by expression"},
		{"another version", `{}`, 2, "version 2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, kilasFlowN8NType, test.version, test.parameters)
			if imported.Type == nodes.KilasFlowNodeType {
				t.Fatalf("imported as the native node: %#v", imported.Parameters)
			}
			found := false
			for _, issue := range blockingFor(result, "Legacy") {
				found = found || strings.Contains(issue.Reason, test.reason)
			}
			if !found {
				t.Errorf("no blocking issue names %q: %+v", test.reason, result.Unsupported)
			}
		})
	}
}

// A workflow the node names by its n8n ID is offered for mapping like a
// sub-workflow call, and a mapped ID imports as the KilasFlow workflow with
// its blocking issue gone.
func TestKilasFlowWorkflowIDsAreMappedOnImport(t *testing.T) {
	t.Parallel()
	fixture := `{
	  "name": "Manager",
	  "nodes": [
	    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Switch on","type":"n8n-nodes-base.n8n","typeVersion":1,"position":[220,0],
	     "parameters":{"operation":"activate","workflowId":{"__rl":true,"value":"Ab12","mode":"list"}}},
	    {"id":"c","name":"Its runs","type":"n8n-nodes-base.n8n","typeVersion":1,"position":[440,0],
	     "parameters":{"resource":"execution","filters":{"workflowId":{"__rl":true,"value":"Ab12","mode":"id"}}}}
	  ],
	  "connections": {"Manual": {"main": [[{"node":"Switch on","type":"main","index":0}]]},
	                  "Switch on": {"main": [[{"node":"Its runs","type":"main","index":0}]]}}
	}`
	unmapped, err := n8n.ImportWith([]byte(fixture), registry(t), n8n.ImportOptions{})
	if err != nil {
		t.Fatalf("ImportWith() error = %v", err)
	}
	if len(unmapped.WorkflowReferences) != 1 || unmapped.WorkflowReferences[0].N8NWorkflowID != "Ab12" || len(unmapped.WorkflowReferences[0].Nodes) != 2 {
		t.Fatalf("WorkflowReferences = %+v, want Ab12 named by both nodes", unmapped.WorkflowReferences)
	}
	if len(blockingFor(unmapped, "Switch on")) != 1 || len(blockingFor(unmapped, "Its runs")) != 1 {
		t.Errorf("unmapped issues = %+v, want each node blocked on the n8n ID", unmapped.Unsupported)
	}

	mapped, err := n8n.ImportWith([]byte(fixture), registry(t), n8n.ImportOptions{WorkflowIDs: map[string]string{"Ab12": "wf_orders"}})
	if err != nil {
		t.Fatalf("ImportWith() error = %v", err)
	}
	if blocking := append(blockingFor(mapped, "Switch on"), blockingFor(mapped, "Its runs")...); len(blocking) > 0 {
		t.Errorf("blocking issues after mapping: %+v", blocking)
	}
	switchOn := nodeByName(mapped.Document, "Switch on")
	if locator, _ := property.ReadLocator(switchOn.Parameters["workflowId"]); locator.Value != "wf_orders" {
		t.Errorf("workflowId = %#v, want wf_orders", switchOn.Parameters["workflowId"])
	}
	runs := nodeByName(mapped.Document, "Its runs")
	if filters, _ := runs.Parameters["filters"].(map[string]any); filters["workflowId"] != "wf_orders" {
		t.Errorf("filters = %#v, want the workflow filter mapped", runs.Parameters["filters"])
	}
}
