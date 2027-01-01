package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/nodes"
)

type importAllResponse struct {
	Preview                                   bool
	Found, Imported, Blocked, Failed, Skipped int
	Workflows                                 []struct {
		File, N8NWorkflowID, Name, Status, Reason, WorkflowID string
		ActiveInN8N, NameTaken                                bool
		Blocking, Lossy, Dropped                              int
		Issues                                                []importIssueResponse
		Webhooks                                              []struct{ URL string }
	}
	Credentials []struct {
		Type, Name      string
		LocalTypes      []string
		Nodes, Attached int
		Workflows       []string
		SameName        []struct{ ID, Type string }
	}
	DataTables []struct {
		Name             string
		Nodes, Connected int
		Workflows        []string
	}
	UnsupportedNodes []struct {
		Type      string
		Nodes     int
		Workflows []string
	}
	MissingWorkflows []struct {
		N8NWorkflowID, Name string
		CalledBy            []string
	}
	WorkflowIDs map[string]string
}

func (answer importAllResponse) named(t *testing.T, name string) int {
	t.Helper()
	for index, one := range answer.Workflows {
		if one.Name == name {
			return index
		}
	}
	t.Fatalf("no workflow %q in %+v", name, answer.Workflows)
	return 0
}

// An export as `n8n export:workflow --all` writes it: callers come before what
// they call, two call each other, one names an error workflow, one is archived
// and one can't be read.
const n8nWholeExport = `[
 {"id":"orders1","name":"Orders","active":true,"isArchived":false,"nodes":[
   {"id":"a","name":"Order in","type":"n8n-nodes-base.webhook","typeVersion":2,"position":[0,0],"webhookId":"w1","parameters":{"path":"orders","httpMethod":"POST","options":{}}},
   {"id":"b","name":"Enrich","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[200,0],"parameters":{"workflowId":{"__rl":true,"mode":"list","value":"enrich1","cachedResultName":"Enrich"},"options":{}}},
   {"id":"c","name":"Tell the shop","type":"n8n-nodes-base.telegram","typeVersion":1.2,"position":[400,0],"parameters":{"chatId":"1","text":"new","additionalFields":{}},"credentials":{"telegramApi":{"id":"c9","name":"Shop bot"}}},
   {"id":"d","name":"Old one","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[600,0],"parameters":{"workflowId":{"__rl":true,"mode":"list","value":"old1"},"options":{}}}],
  "connections":{"Order in":{"main":[[{"node":"Enrich","type":"main","index":0}]]},"Enrich":{"main":[[{"node":"Tell the shop","type":"main","index":0}]]},"Tell the shop":{"main":[[{"node":"Old one","type":"main","index":0}]]}},
  "settings":{"executionOrder":"v1","errorWorkflow":"alarm1"}},
 {"id":"enrich1","name":"Enrich","active":false,"nodes":[
   {"id":"a","name":"Called","type":"n8n-nodes-base.executeWorkflowTrigger","typeVersion":1.1,"position":[0,0],"parameters":{"inputSource":"passthrough"}},
   {"id":"b","name":"Back to orders","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[200,0],"parameters":{"workflowId":{"__rl":true,"mode":"id","value":"orders1"},"options":{}}}],
  "connections":{"Called":{"main":[[{"node":"Back to orders","type":"main","index":0}]]}},"settings":{}},
 {"id":"alarm1","name":"Alarm","active":false,"nodes":[
   {"id":"a","name":"On error","type":"n8n-nodes-base.errorTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
   {"id":"b","name":"Say it","type":"n8n-nodes-base.telegram","typeVersion":1.2,"position":[200,0],"parameters":{"chatId":"1","text":"broken","additionalFields":{}},"credentials":{"telegramApi":{"id":"c9","name":"Shop bot"}}}],
  "connections":{"On error":{"main":[[{"node":"Say it","type":"main","index":0}]]}},"settings":{"errorWorkflow":"alarm1"}},
 {"id":"broken1","name":"Broken","active":true,"nodes":[],"connections":{}},
 {"id":"old1","name":"Old","active":false,"isArchived":true,"nodes":[
   {"id":"a","name":"Go","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}}],"connections":{}},
 {"id":"caller2","name":"Calls the broken one","active":false,"nodes":[
   {"id":"a","name":"Go","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
   {"id":"b","name":"Call","type":"n8n-nodes-base.executeWorkflow","typeVersion":1.2,"position":[200,0],"parameters":{"workflowId":{"__rl":true,"mode":"id","value":"broken1"},"options":{}}},
   {"id":"c","name":"Odd","type":"n8n-nodes-nowhere.odd","typeVersion":1,"position":[400,0],"parameters":{}}],
  "connections":{"Go":{"main":[[{"node":"Call","type":"main","index":0}]]},"Call":{"main":[[{"node":"Odd","type":"main","index":0}]]}}}
]`

func importAll(t *testing.T, handler http.Handler, body map[string]any) importAllResponse {
	t.Helper()
	return requestJSON[importAllResponse](t, handler, http.MethodPost, "/api/v1/workflows/import-all", body, http.StatusOK)
}

func wholeExport(extra map[string]any) map[string]any {
	body := map[string]any{"files": []any{map[string]any{"name": "export.json", "content": json.RawMessage(n8nWholeExport)}}}
	for key, value := range extra {
		body[key] = value
	}
	return body
}

type storedImport struct {
	Active        bool
	LatestVersion struct {
		Document struct {
			Settings map[string]any
			Nodes    []struct {
				Name        string
				Parameters  map[string]any
				Credentials map[string]string
			}
		}
	}
}

func (stored storedImport) calls(name string) string {
	for _, node := range stored.LatestVersion.Document.Nodes {
		if node.Name == name {
			locator, _ := node.Parameters["workflowId"].(map[string]any)
			value, _ := locator["value"].(string)
			return value
		}
	}
	return ""
}

func TestImportAllConnectsTheWorkflowsOfAnExport(t *testing.T) {
	t.Parallel()
	handler, _, _ := newWorkflowAPI(t)
	answer := importAll(t, handler, wholeExport(nil))
	if answer.Found != 6 || answer.Imported != 4 || answer.Failed != 1 || answer.Skipped != 1 || answer.Blocked != 3 {
		t.Fatalf("counts = %+v", answer)
	}
	if first := answer.Workflows[0]; first.Name != "Broken" || first.Status != "failed" || !strings.Contains(first.Reason, "no nodes") || !first.ActiveInN8N {
		t.Errorf("first = %+v, want the one that failed, with its reason", first)
	}
	if last := answer.Workflows[5]; last.Name != "Old" || last.Status != "skipped" || last.Reason == "" {
		t.Errorf("last = %+v, want the archived one", last)
	}

	get := func(name string) storedImport {
		one := answer.Workflows[answer.named(t, name)]
		if one.Status != "imported" || one.WorkflowID == "" || answer.WorkflowIDs[one.N8NWorkflowID] != one.WorkflowID {
			t.Fatalf("%s = %+v, want it imported under the ID of workflowIds", name, one)
		}
		stored := requestJSON[storedImport](t, handler, http.MethodGet, "/api/v1/workflows/"+one.WorkflowID, nil, http.StatusOK)
		if stored.Active {
			t.Errorf("%s was activated", name)
		}
		return stored
	}
	orders, enrich := get("Orders"), get("Enrich")
	if got := orders.calls("Enrich"); got != answer.WorkflowIDs["enrich1"] {
		t.Errorf("Orders calls %q, want the imported Enrich", got)
	}
	if got := enrich.calls("Back to orders"); got != answer.WorkflowIDs["orders1"] {
		t.Errorf("Enrich calls %q, want the imported Orders", got)
	}
	if got := orders.LatestVersion.Document.Settings["errorWorkflow"]; got != answer.WorkflowIDs["alarm1"] {
		t.Errorf("error workflow = %v, want the imported Alarm", got)
	}
	if got, there := get("Alarm").LatestVersion.Document.Settings["errorWorkflow"]; there {
		t.Errorf("Alarm is its own error workflow: %v", got)
	}

	report := answer.Workflows[answer.named(t, "Orders")]
	if len(report.Webhooks) != 1 || !strings.Contains(report.Webhooks[0].URL, "/webhook/") || !report.ActiveInN8N {
		t.Errorf("Orders = %+v, want its webhook address and that it was active", report)
	}
	for _, issue := range report.Issues {
		if issue.Field == "settings.errorWorkflow" || (issue.Field == "workflowId" && issue.NodeName == "Enrich") {
			t.Errorf("still reported: %+v", issue)
		}
	}
	diagnostics := requestJSON[struct{ Issues []importIssueResponse }](t, handler, http.MethodGet, "/api/v1/workflows/"+report.WorkflowID+"/diagnostics", nil, http.StatusOK)
	if len(diagnostics.Issues) != len(report.Issues) {
		t.Errorf("the saved report has %d issues, the answer %d", len(diagnostics.Issues), len(report.Issues))
	}

	missing := map[string]string{}
	for _, one := range answer.MissingWorkflows {
		missing[one.N8NWorkflowID] = one.Name + " by " + strings.Join(one.CalledBy, ", ")
	}
	if want := map[string]string{"old1": "Old by Orders", "broken1": "Broken by Calls the broken one"}; fmt.Sprint(missing) != fmt.Sprint(want) {
		t.Errorf("missing = %v, want %v", missing, want)
	}
	if answer.WorkflowIDs["old1"] != "" || answer.WorkflowIDs["broken1"] != "" {
		t.Errorf("workflowIds = %v names a workflow that was not imported", answer.WorkflowIDs)
	}
	if len(answer.Credentials) != 1 || answer.Credentials[0].Name != "Shop bot" || answer.Credentials[0].Nodes != 2 || answer.Credentials[0].Attached != 0 ||
		!slices.Contains(answer.Credentials[0].LocalTypes, "telegramApi") {
		t.Errorf("credentials = %+v, want the Telegram one of two nodes", answer.Credentials)
	}
	if len(answer.UnsupportedNodes) != 1 || answer.UnsupportedNodes[0].Type != "n8n-nodes-nowhere.odd" || answer.UnsupportedNodes[0].Nodes != 1 {
		t.Errorf("unsupported nodes = %+v", answer.UnsupportedNodes)
	}

	// The answer's map goes on where the import ended: what is here is skipped,
	// and what is new is connected to it.
	again := importAll(t, handler, wholeExport(map[string]any{"workflowIds": answer.WorkflowIDs, "includeArchived": true}))
	if again.Imported != 1 || again.Skipped != 4 || again.Failed != 1 {
		t.Fatalf("second import = %+v, want only the archived one added", again)
	}
	if one := again.Workflows[again.named(t, "Orders")]; one.Status != "skipped" || one.WorkflowID != answer.WorkflowIDs["orders1"] {
		t.Errorf("Orders the second time = %+v", one)
	}
}

func TestImportAllPreviewSavesNothing(t *testing.T) {
	t.Parallel()
	handler, _, _ := newWorkflowAPI(t)
	answer := importAll(t, handler, wholeExport(map[string]any{"preview": true}))
	if !answer.Preview || answer.Imported != 4 || len(answer.WorkflowIDs) != 0 || len(answer.MissingWorkflows) != 2 {
		t.Fatalf("preview = %+v", answer)
	}
	for _, one := range answer.Workflows {
		if one.WorkflowID != "" || one.Status == "imported" || one.NameTaken {
			t.Errorf("preview says %+v", one)
		}
	}
	if listed := requestJSON[[]any](t, handler, http.MethodGet, "/api/v1/workflows", nil, http.StatusOK); len(listed) != 0 {
		t.Errorf("a preview saved %d workflows", len(listed))
	}
	importAll(t, handler, wholeExport(nil))
	if answer = importAll(t, handler, wholeExport(map[string]any{"preview": true})); !answer.Workflows[answer.named(t, "Orders")].NameTaken {
		t.Error("the second preview doesn't say that the name is taken")
	}
}

func TestImportAllReadsEveryFormOfFile(t *testing.T) {
	t.Parallel()
	handler, _, _ := newWorkflowAPI(t)
	plain := json.RawMessage(n8nSubWorkflow)
	nameless := json.RawMessage(strings.Replace(n8nSubWorkflow, `"name": "Enrich",`, "", 1))
	answer := importAll(t, handler, map[string]any{"preview": true, "files": []any{
		map[string]any{"name": "one.json", "content": plain},
		map[string]any{"name": "api.json", "content": map[string]any{"data": []any{plain, plain}, "nextCursor": nil}},
		map[string]any{"name": "several.json", "content": map[string]any{"workflows": []any{plain}}},
		map[string]any{"name": "template.json", "content": map[string]any{"id": 7, "name": "A template", "workflow": nameless}},
		map[string]any{"name": "text.json", "content": n8nSubWorkflow},
		map[string]any{"name": "cut.json", "content": n8nSubWorkflow[:80]},
		map[string]any{"name": "other.json", "content": map[string]any{"hello": "world"}},
		map[string]any{"name": "null.json", "content": nil},
	}})
	if answer.Found != 9 || answer.Imported != 6 || answer.Failed != 3 {
		t.Fatalf("answer = %+v", answer)
	}
	answer.named(t, "A template")
	for _, one := range answer.Workflows[:3] {
		if one.Status != "failed" || one.Reason == "" || one.File == "" {
			t.Errorf("unreadable file = %+v, want its name and the reason", one)
		}
	}
	for _, body := range []map[string]any{
		{}, {"files": []any{}},
		wholeExport(map[string]any{"workflowIds": map[string]string{"x": "wf_nowhere"}}),
	} {
		requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/workflows/import-all", body, http.StatusUnprocessableEntity)
	}
}

func TestImportAllAttachesTheWorkspacesCredentials(t *testing.T) {
	t.Parallel()
	handler, _, _ := newWorkflowAPIWithEmbedConfig(t, nil, config.Config{})
	create := func(kind, name string, fields map[string]any) string {
		return requestJSON[struct{ ID string }](t, handler, http.MethodPost, "/api/v1/credentials",
			map[string]any{"type": kind, "name": name, "fields": fields}, http.StatusCreated).ID
	}
	create("httpHeaderAuth", "Shop bot", map[string]any{"name": "X", "value": "y"})
	bot := create("telegramApi", "Shop bot", map[string]any{"accessToken": "1:a"})

	answer := importAll(t, handler, wholeExport(map[string]any{"preview": true}))
	if len(answer.Credentials) != 1 || answer.Credentials[0].Attached != 0 || len(answer.Credentials[0].SameName) != 1 || answer.Credentials[0].SameName[0].ID != bot {
		t.Fatalf("credentials = %+v, want the Telegram one offered and not attached", answer.Credentials)
	}
	for name, extra := range map[string]map[string]any{
		"by name": {"connectByName": true},
		"chosen":  {"credentials": []any{map[string]any{"type": "telegramApi", "name": "Shop bot", "credentialId": bot}}},
	} {
		answer := importAll(t, handler, wholeExport(extra))
		if answer.Credentials[0].Attached != 2 {
			t.Errorf("%s: credentials = %+v, want both nodes to have it", name, answer.Credentials)
		}
		alarm := answer.Workflows[answer.named(t, "Alarm")]
		if alarm.Blocking != 0 {
			t.Errorf("%s: Alarm still waits for %+v", name, alarm.Issues)
		}
		stored := requestJSON[storedImport](t, handler, http.MethodGet, "/api/v1/workflows/"+alarm.WorkflowID, nil, http.StatusOK)
		if got := stored.LatestVersion.Document.Nodes[1].Credentials["telegramApi"]; got != bot {
			t.Errorf("%s: the node has %q, want %q", name, got, bot)
		}
	}
	// Neither a wrong type nor an unknown ID goes through.
	header := create("httpHeaderAuth", "Other", map[string]any{"name": "X", "value": "y"})
	wrong := importAll(t, handler, wholeExport(map[string]any{"preview": true, "credentials": []any{map[string]any{"type": "telegramApi", "name": "Shop bot", "credentialId": header}}}))
	if wrong.Credentials[0].Attached != 0 {
		t.Error("a header credential was attached to a Telegram node")
	}
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/workflows/import-all",
		wholeExport(map[string]any{"credentials": []any{map[string]any{"type": "telegramApi", "name": "Shop bot", "credentialId": "cred_x"}}}), http.StatusUnprocessableEntity)
}

// n8n's data tables are not in an export either, so a node finds the one here that
// has the same name, whatever its case.
func TestImportAllConnectsDataTablesByName(t *testing.T) {
	t.Parallel()
	db, engine := sharedDatastoreDB(t)
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	handler := newTestServer(t, api.Deps{
		DB: db, Datastores: engine, NodeRegistry: registry, Workflows: repository.NewWorkflowStore(db.DB), Tenants: fixedTenant{id: "tenant-a"},
	})
	const export = `{"id":"log1","name":"Log","nodes":[
	  {"id":"a","name":"Go","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"b","name":"Row","type":"n8n-nodes-base.dataTable","typeVersion":1,"position":[200,0],"parameters":{"operation":"insert","dataTableId":{"__rl":true,"mode":"list","value":"dt1","cachedResultName":"audit"},"columns":{"mappingMode":"autoMapInputData","value":{}},"options":{}}},
	  {"id":"c","name":"Other","type":"n8n-nodes-base.dataTable","typeVersion":1,"position":[400,0],"parameters":{"operation":"insert","dataTableId":{"__rl":true,"mode":"id","value":"dt2"},"columns":{"mappingMode":"autoMapInputData","value":{}},"options":{}}}],
	  "connections":{"Go":{"main":[[{"node":"Row","type":"main","index":0}]]},"Row":{"main":[[{"node":"Other","type":"main","index":0}]]}}}`
	table := requestJSON[struct{ ID string }](t, handler, http.MethodPost, "/api/v1/datastores", map[string]any{"name": "Audit"}, http.StatusCreated).ID
	body := map[string]any{"files": []any{map[string]any{"content": json.RawMessage(export)}}}
	if answer := importAll(t, handler, body); len(answer.DataTables) != 2 || answer.DataTables[0].Connected+answer.DataTables[1].Connected != 0 || answer.Workflows[0].Blocking != 2 {
		t.Fatalf("without connectByName = %+v", answer)
	}
	body["connectByName"] = true
	answer := importAll(t, handler, body)
	if len(answer.DataTables) != 2 || answer.DataTables[0].Name != "dt2" || answer.DataTables[1].Name != "audit" || answer.DataTables[1].Connected != 1 || answer.Workflows[0].Blocking != 1 {
		t.Fatalf("answer = %+v, want audit connected and dt2 listed", answer)
	}
	stored := requestJSON[storedImport](t, handler, http.MethodGet, "/api/v1/workflows/"+answer.Workflows[0].WorkflowID, nil, http.StatusOK)
	locator, _ := stored.LatestVersion.Document.Nodes[1].Parameters["dataTableId"].(map[string]any)
	if locator["value"] != table || locator["mode"] != "list" || locator["cachedResultName"] != "Audit" {
		t.Errorf("the node has %v, want the table here", locator)
	}
}

// The import of one workflow says where a list of them goes.
func TestImportPointsAListAtImportAll(t *testing.T) {
	t.Parallel()
	handler, _, _ := newWorkflowAPI(t)
	problem := requestJSON[struct{ Detail string }](t, handler, http.MethodPost, "/api/v1/workflows/import",
		map[string]any{"workflow": json.RawMessage(n8nWholeExport)}, http.StatusUnprocessableEntity)
	if !strings.Contains(problem.Detail, "import-all") {
		t.Errorf("detail = %q", problem.Detail)
	}
}
