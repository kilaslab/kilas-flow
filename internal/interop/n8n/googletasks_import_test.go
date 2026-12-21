package n8n_test

// n8n's Google Tasks node and its agent tool import onto the native node and
// its tool form with nothing to replace but the credential, a configuration
// the node does not apply arrives as the placeholder naming it, and each goes
// back out as n8n's node. Every fixture here is a synthetic workflow written
// for these tests.

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestGoogleTasksImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()

	if n8n.GoogleTasksNodeType != nodes.GoogleTasksNodeType || n8n.GoogleTasksToolNodeType != nodes.GoogleTasksToolNodeType {
		t.Fatalf("the adapter names %q and %q, the node pack %q and %q",
			n8n.GoogleTasksNodeType, n8n.GoogleTasksToolNodeType, nodes.GoogleTasksNodeType, nodes.GoogleTasksToolNodeType)
	}
	if nodes.GoogleTasksCredentialType != credentials.GoogleTasksOAuthType {
		t.Fatalf("the node asks for %q and the credential type is %q", nodes.GoogleTasksCredentialType, credentials.GoogleTasksOAuthType)
	}
	for _, resource := range []string{"task", "taskList"} {
		for _, operation := range []string{"create", "get", "getAll", "update", "delete", "clear", "move"} {
			parameters := `{"resource":"` + resource + `","operation":"` + operation + `","task":"@default"}`
			imported, _ := importNode(t, "n8n-nodes-base.googleTasks", 1, parameters)
			if got, want := imported.Type != n8n.UnsupportedNodeType, nodes.GoogleTasksSupports(resource, operation); got != want {
				t.Errorf("%s: %s imports as the node = %v, and the node runs it = %v", resource, operation, got, want)
			}
		}
	}
}

// One field set for each operation, as an n8n export writes it (the create
// leaves resource and operation out at their defaults).
const googleTasksCreateParameters = `{
  "task": "MDk2NjQ4ODk1",
  "title": "={{ $json.title }}",
  "additionalFields": {"dueDate": "={{ $json.due }}", "notes": "From the form", "status": "needsAction", "parent": "abc"}
}`

func TestAGoogleTasksNodeImportsWithItsCredentialAndGoesBackOutAsWritten(t *testing.T) {
	t.Parallel()

	fixture := strings.Replace(legacyNodeFixture("n8n-nodes-base.googleTasks", 1, googleTasksCreateParameters),
		`"position":[220,0],"parameters":`, `"position":[220,0],"credentials":{"googleTasksOAuth2Api":{"id":"7","name":"Tasks account"}},"parameters":`, 1)
	result := importFixture(t, fixture)
	imported := nodeByName(result.Document, "Legacy")
	if imported.Type != nodes.GoogleTasksNodeType || imported.TypeVersion != workflow.V(1) {
		t.Fatalf("imported as %s v%s, want the native node; issues = %#v", imported.Type, imported.TypeVersion, result.Unsupported)
	}
	if imported.Parameters["resource"] != "task" || imported.Parameters["operation"] != "create" || imported.Parameters["task"] != "MDk2NjQ4ODk1" {
		t.Errorf("parameters = %#v, want n8n's defaults written down and the list kept", imported.Parameters)
	}
	if got := expressionTemplate(t, imported.Parameters["title"]); !strings.Contains(got, "$json.title") {
		t.Errorf("title = %q, want the expression", got)
	}
	fields, _ := imported.Parameters["additionalFields"].(map[string]any)
	if fields["notes"] != "From the form" || fields["parent"] != "abc" || fields["status"] != "needsAction" {
		t.Errorf("additionalFields = %#v", fields)
	}
	// The one blocking issue is the credential to attach, and it names a type
	// this server has and the node accepts.
	blocking := blockingFor(result, "Legacy")
	if len(blocking) != 1 || blocking[0].Field != "credentials" ||
		!strings.Contains(blocking[0].Reason, `googleTasksOAuth2Api "Tasks account"`) ||
		!slices.Equal(blocking[0].CredentialTypes, []string{credentials.GoogleTasksOAuthType}) {
		t.Fatalf("blocking issues = %#v, want only the attachable credential", blocking)
	}

	exported := exportedLegacyNode(t, result)
	if exported.Type != "n8n-nodes-base.googleTasks" || exported.TypeVersion != 1 {
		t.Fatalf("exported as %s %v", exported.Type, exported.TypeVersion)
	}
	var original map[string]any
	if err := json.Unmarshal([]byte(googleTasksCreateParameters), &original); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"task", "title", "additionalFields"} {
		if !reflect.DeepEqual(exported.Parameters[key], original[key]) {
			t.Errorf("exported %s = %#v, want %#v", key, exported.Parameters[key], original[key])
		}
	}
}

func TestAGoogleTasksNodeWithAFieldItDoesNotApplyArrivesAsThePlaceholder(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]string{
		// A create's field is not a listing's filter, and the other way round.
		"filter on a create":   `{"task":"@default","title":"x","additionalFields":{"showHidden":true}}`,
		"field on a listing":   `{"operation":"getAll","task":"@default","additionalFields":{"notes":"x"}}`,
		"parent on an update":  `{"operation":"update","task":"@default","taskId":"t1","updateFields":{"parent":"p1"}}`,
		"unknown update field": `{"operation":"update","task":"@default","taskId":"t1","updateFields":{"links":[]}}`,
		"unknown operation":    `{"operation":"clear","task":"@default"}`,
		"another resource":     `{"resource":"taskList","operation":"getAll"}`,
	} {
		imported, result := importNode(t, "n8n-nodes-base.googleTasks", 1, parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the placeholder", name, imported.Type)
			continue
		}
		named := false
		for _, issue := range result.Unsupported {
			named = named || strings.Contains(issue.Reason, "Google Tasks")
		}
		if !named {
			t.Errorf("%s: issues = %#v, want the reason to name the node", name, result.Unsupported)
		}
	}
	// An operation chosen by an expression is the node's to judge at run time.
	imported, _ := importNode(t, "n8n-nodes-base.googleTasks", 1, `{"operation":"={{ $json.op }}","task":"@default"}`)
	if imported.Type != nodes.GoogleTasksNodeType {
		t.Errorf("an operation from data imported as %q, want the node", imported.Type)
	}
}

// The shapes a Google Tasks tool arrives in, as the most-viewed templates use
// it: each operation, the model filling the task's values.
var tasksToolShapes = []struct {
	name      string
	operation string
	params    string
}{
	{"create by default", "create", `{"task":"MDk2NjQ4ODk1",
	  "title":"={{ $fromAI('title', 'what to do', 'string') }}",
	  "additionalFields":{"dueDate":"={{ $fromAI('due', 'the day it is due', 'string') }}","notes":"={{ $fromAI('notes', '', 'string') }}"}}`},
	{"get many", "getAll", `{"operation":"getAll","task":"MDk2NjQ4ODk1",
	  "returnAll":true,"additionalFields":{"showCompleted":false}}`},
	{"get", "get", `{"operation":"get","task":"MDk2NjQ4ODk1","taskId":"={{ $fromAI('task', 'the task ID', 'string') }}"}`},
	{"update", "update", `{"operation":"update","task":"MDk2NjQ4ODk1",
	  "taskId":"={{ $fromAI('task', 'the task ID', 'string') }}",
	  "updateFields":{"status":"={{ $fromAI('status', 'needsAction or completed', 'string') }}","title":"={{ $fromAI('title', '', 'string') }}"}}`},
	{"delete", "delete", `{"operation":"delete","task":"MDk2NjQ4ODk1","taskId":"={{ $fromAI('task', 'the task ID', 'string') }}",
	  "descriptionType":"manual","toolDescription":"Removes a to-do"}`},
}

func TestAGoogleTasksToolImportsAsTheTasksToolFormAndCompiles(t *testing.T) {
	t.Parallel()

	catalogue := registry(t)
	for _, shape := range tasksToolShapes {
		t.Run(shape.name, func(t *testing.T) {
			t.Parallel()
			tool, result := importWorkspaceTool(t, "googleTasksTool", 1, shape.params)
			if tool.Type != n8n.GoogleTasksToolNodeType || tool.TypeVersion != workflow.V(1) {
				t.Fatalf("imported as %s v%s, want %s v1; issues = %#v", tool.Type, tool.TypeVersion, n8n.GoogleTasksToolNodeType, result.Unsupported)
			}
			if tool.Parameters["operation"] != shape.operation || tool.Parameters["resource"] != "task" {
				t.Errorf("selection = %#v / %#v, want task / %s written down", tool.Parameters["resource"], tool.Parameters["operation"], shape.operation)
			}
			if tool.Parameters["toolName"] != "Tool" || tool.Parameters["toolDescription"] == "" {
				t.Errorf("tool naming = %#v / %#v", tool.Parameters["toolName"], tool.Parameters["toolDescription"])
			}
			if _, kept := tool.Parameters["descriptionType"]; kept {
				t.Error("descriptionType is n8n's own and was carried")
			}
			if blocking := blockingApartFromCredentials(result); len(blocking) != 0 {
				t.Fatalf("blocking issues apart from credentials: %#v", blocking)
			}
			compileImported(t, result.Document, catalogue)
		})
	}

	// The model's values arrive as expressions, nested ones included, so the
	// agent offers them as arguments.
	tool, _ := importWorkspaceTool(t, "googleTasksTool", 1, tasksToolShapes[0].params)
	fields, _ := tool.Parameters["additionalFields"].(map[string]any)
	if got := expressionTemplate(t, fields["dueDate"]); !strings.Contains(got, "$fromAI('due'") {
		t.Errorf("dueDate = %q, want the model's value", got)
	}
}

func TestAGoogleTasksToolCarriesItsCredentialAsAttachable(t *testing.T) {
	t.Parallel()

	tool := `{"id":"d","name":"Tool","type":"n8n-nodes-base.googleTasksTool","typeVersion":1,"position":[400,200],` +
		`"credentials":{"googleTasksOAuth2Api":{"id":"9","name":"My tasks"}},"parameters":` + tasksToolShapes[2].params + `}`
	result := importFixture(t, agentWithTool(tool))
	blocking := blockingFor(result, "Tool")
	if len(blocking) != 1 || blocking[0].Field != "credentials" ||
		!slices.Equal(blocking[0].CredentialTypes, []string{credentials.GoogleTasksOAuthType}) {
		t.Fatalf("blocking issues = %#v, want only the attachable Google Tasks credential", blocking)
	}
}

func TestAGoogleTasksToolGoesBackOutAsN8NsTasksTool(t *testing.T) {
	t.Parallel()

	for _, shape := range tasksToolShapes {
		_, result := importWorkspaceTool(t, "googleTasksTool", 1, shape.params)
		exported := exportedTool(t, result)
		if exported.Type != "n8n-nodes-base.googleTasksTool" || exported.TypeVersion != 1 {
			t.Errorf("%s: exported as %s v%v, want n8n-nodes-base.googleTasksTool v1", shape.name, exported.Type, exported.TypeVersion)
		}
		var original map[string]any
		if err := json.Unmarshal([]byte(shape.params), &original); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"task", "taskId", "title", "additionalFields", "updateFields", "returnAll"} {
			if !reflect.DeepEqual(exported.Parameters[key], original[key]) {
				t.Errorf("%s: exported %s = %#v, want %#v", shape.name, key, exported.Parameters[key], original[key])
			}
		}
	}
}

// Which fields the call sends and what kind of call it makes are the author's:
// a model or an expression there is blocked at import, on the key it is in.
func TestATasksToolWhoseModelChoosesTheKindOfCallIsBlocked(t *testing.T) {
	t.Parallel()

	for field, parameters := range map[string]string{
		"operation":    `{"operation":"={{ $fromAI('operation', 'what to do', 'string') }}","task":"@default","taskId":"t1"}`,
		"updateFields": `{"operation":"update","task":"@default","taskId":"t1","updateFields":"={{ $fromAI('fields', 'what to change', 'json') }}"}`,
	} {
		tool, result := importWorkspaceTool(t, "googleTasksTool", 1, parameters)
		if tool.Type != n8n.GoogleTasksToolNodeType {
			t.Errorf("%s: imported as %q, want the tool form with a blocking issue", field, tool.Type)
			continue
		}
		blocked := false
		for _, issue := range blockingApartFromCredentials(result) {
			blocked = blocked || issue.Field == field
		}
		if !blocked {
			t.Errorf("%s: issues = %#v, want a blocking issue on it", field, result.Unsupported)
		}
	}
	// A field the node does not apply arrives as the placeholder, as the
	// node would.
	tool, _ := importWorkspaceTool(t, "googleTasksTool", 1, `{"operation":"update","task":"@default","taskId":"t1","updateFields":{"parent":"p1"}}`)
	if tool.Type != n8n.UnsupportedNodeType {
		t.Errorf("an update moving under a parent imported as %q, want the placeholder", tool.Type)
	}
}
