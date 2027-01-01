package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// workflowBody is one workflow resource as the API returns it.
const workflowBody = `{"id":"wf_1","name":"Orders","active":false,` +
	`"latestVersion":{"id":"wfv_1","workflowId":"wf_1","revision":1,"schemaVersion":1},` +
	`"createdAt":"2026-09-20T10:00:00Z","updatedAt":"2026-09-20T10:00:00Z"}`

// recordingAPI is a stub that records what it was asked, so a test can assert
// the method, the path, the query and the body a verb chose.
type recordingAPI struct {
	calls  []recordedCall
	routes map[string]http.HandlerFunc
}

// recordedCall is one request as the stub saw it.
type recordedCall struct {
	Method string
	Path   string
	Query  string
	Body   string
}

// newRecordingAPI returns a stub whose routes answer canned JSON.
func newRecordingAPI(routes map[string]http.HandlerFunc) *recordingAPI {
	return &recordingAPI{routes: routes}
}

// routesFor renders the stub as the route table stubAPI takes, wrapping each
// handler in the recorder.
func (api *recordingAPI) routesFor(t *testing.T) map[string]http.HandlerFunc {
	t.Helper()

	out := make(map[string]http.HandlerFunc, len(api.routes))
	for path, handler := range api.routes {
		out[path] = func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			api.calls = append(api.calls, recordedCall{
				Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(body),
			})
			handler(w, r)
		}
	}

	return out
}

// last returns the only call the stub saw, failing when there was another.
func (api *recordingAPI) last(t *testing.T) recordedCall {
	t.Helper()

	if len(api.calls) != 1 {
		t.Fatalf("the stub saw %d requests, want exactly one: %+v", len(api.calls), api.calls)
	}

	return api.calls[0]
}

func TestWorkflowListReadsAPageAndReportsTheNextCursor(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Next-Cursor", "cur_2")
			_, _ = io.WriteString(w, `[{"id":"wf_1","name":"Orders","active":false},{"id":"wf_2","name":"Refunds","active":true}]`)
		},
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "list", "--url", srv.URL, "--limit", "2", "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Method != http.MethodGet || call.Path != apiPrefix+"/workflows" || call.Query != "limit=2" {
		t.Fatalf("call = %+v, want GET %s/workflows?limit=2", call, apiPrefix)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["count"] != float64(2) {
		t.Errorf("data.count = %v, want 2", data["count"])
	}
	if data["nextCursor"] != "cur_2" {
		t.Errorf("data.nextCursor = %v, want cur_2", data["nextCursor"])
	}
	items, _ := data["items"].([]any)
	first, _ := items[0].(map[string]any)
	if first["id"] != "wf_1" || first["name"] != "Orders" {
		t.Errorf("data.items[0] = %v, want the server's own fields", first)
	}
	if meta, _ := doc["meta"].(map[string]any); meta["operation"] != "list-workflows" {
		t.Errorf("meta.operation = %v, want list-workflows", meta["operation"])
	}
}

func TestWorkflowListQuietPrintsOneIdPerLine(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows": jsonBody(http.StatusOK, `[{"id":"wf_1"},{"id":"wf_2"}]`),
	})

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "list", "--url", srv.URL, "--quiet"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}
	if stdout != "wf_1\nwf_2\n" {
		t.Fatalf("stdout = %q, want one id per line", stdout)
	}
}

func TestWorkflowGetReadsOneWorkflow(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1": jsonBody(http.StatusOK, workflowBody),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "get", "wf_1", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Method != http.MethodGet || call.Path != apiPrefix+"/workflows/wf_1" {
		t.Fatalf("call = %+v, want GET /workflows/wf_1", call)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["id"] != "wf_1" || data["name"] != "Orders" {
		t.Fatalf("data = %v, want the workflow resource", data)
	}
	if meta, _ := doc["meta"].(map[string]any); meta["operation"] != "get-workflow" {
		t.Fatalf("meta.operation = %v, want get-workflow", meta["operation"])
	}
}

func TestWorkflowGetWithoutAnIdIsAUsageError(t *testing.T) {
	api := newRecordingAPI(nil)
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "get", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitUsage, stdout, stderr)
	}
	if len(api.calls) != 0 {
		t.Fatalf("a missing id sent %d requests, want none", len(api.calls))
	}
}

func TestWorkflowCreatePostsTheDocumentUnchanged(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Location", apiPrefix+"/workflows/wf_new")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, workflowBody)
		},
	})
	srv := stubAPI(t, api.routesFor(t))

	document := `{"schemaVersion":1,"name":"Orders","nodes":[],"connections":[],"settings":{}}`
	path := filepath.Join(t.TempDir(), "workflow.json")
	if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "create", "--file", path, "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Method != http.MethodPost || call.Path != apiPrefix+"/workflows" {
		t.Fatalf("call = %+v, want POST /workflows", call)
	}
	if call.Body != document {
		t.Fatalf("body = %q, want the document unchanged (%q)", call.Body, document)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["id"] != "wf_1" {
		t.Fatalf("data = %v, want the created resource", data)
	}
}

func TestWorkflowCreateQuietPrintsTheNewId(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Location", apiPrefix+"/workflows/wf_from_location")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, workflowBody)
		},
	})

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "create", "--file", "-", "--url", srv.URL, "--quiet"},
		Stdin:  strings.NewReader(`{"schemaVersion":1,"name":"x","nodes":[],"connections":[],"settings":{}}`),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}
	if stdout != "wf_from_location\n" {
		t.Fatalf("stdout = %q, want the id from the Location header", stdout)
	}
}

func TestWorkflowCreateRefusesADocumentThatIsNotJSON(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows": jsonBody(http.StatusCreated, workflowBody),
	})
	srv := stubAPI(t, api.routesFor(t))

	path := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "create", "--file", path, "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitUsage, stdout, stderr)
	}
	if len(api.calls) != 0 {
		t.Fatalf("a malformed document sent %d requests, want none", len(api.calls))
	}
}

func TestWorkflowVersionsReadsARevisionPage(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/versions": jsonBody(http.StatusOK,
			`{"items":[{"id":"wfv_2","workflowId":"wf_1","revision":2,"draft":true,"published":false}],"nextCursor":"cur_2"}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "versions", "wf_1", "--url", srv.URL, "--limit", "5", "--cursor", "cur_1", "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Path != apiPrefix+"/workflows/wf_1/versions" || call.Query != "cursor=cur_1&limit=5" {
		t.Fatalf("call = %+v, want the revision page with both parameters", call)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["nextCursor"] != "cur_2" || data["count"] != float64(1) {
		t.Fatalf("data = %v, want the page and its cursor", data)
	}
	if meta, _ := doc["meta"].(map[string]any); meta["operation"] != "list-workflow-versions" {
		t.Fatalf("meta.operation = %v, want list-workflow-versions", meta["operation"])
	}
}

func TestWorkflowGetVersionReadsOneRevision(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/versions/wfv_2": jsonBody(http.StatusOK,
			`{"id":"wfv_2","workflowId":"wf_1","revision":2,"document":{"name":"Orders"}}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "get-version", "wf_1", "wfv_2", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Path != apiPrefix+"/workflows/wf_1/versions/wfv_2" {
		t.Fatalf("call = %+v, want the revision", call)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["id"] != "wfv_2" {
		t.Fatalf("data = %v, want the revision resource", data)
	}
}

func TestWorkflowGetVersionNeedsBothIdentifiers(t *testing.T) {
	api := newRecordingAPI(nil)
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "get-version", "wf_1", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitUsage, stdout, stderr)
	}
	if len(api.calls) != 0 {
		t.Fatalf("a missing revision id sent %d requests, want none", len(api.calls))
	}
}

func TestWorkflowPublishEventsReadsTheAuditTrail(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/publish-events": jsonBody(http.StatusOK,
			`[{"workflowId":"wf_1","versionId":"wfv_1","action":"published","actor":"k_1","createdAt":"2026-09-20T10:00:00Z"}]`),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "publish-events", "wf_1", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Path != apiPrefix+"/workflows/wf_1/publish-events" {
		t.Fatalf("call = %+v, want the audit trail", call)
	}

	doc := envelope(t, stdout)
	events, _ := doc["data"].([]any)
	if len(events) != 1 {
		t.Fatalf("data = %v, want the audit rows", doc["data"])
	}
}

func TestWorkflowExportAndDiagnosticsReadTheirOperations(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/export": jsonBody(http.StatusOK,
			`{"format":"n8n","workflow":{"name":"Orders"},"lossy":[]}`),
		apiPrefix + "/workflows/wf_1/diagnostics": jsonBody(http.StatusOK,
			`{"workflowId":"wf_1","versionId":"wfv_1","revision":1,"issues":[]}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "export", "wf_1", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("export exit = %d (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	doc := envelope(t, stdout)
	if meta, _ := doc["meta"].(map[string]any); meta["operation"] != "export-workflow" {
		t.Fatalf("export meta.operation = %v, want export-workflow", meta["operation"])
	}

	code, _, stdout, stderr = runCLI(t, Env{
		Args:   []string{"workflow", "diagnostics", "wf_1", "--url", srv.URL, "--version-id", "wfv_1", "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("diagnostics exit = %d (stdout=%q stderr=%q)", code, stdout, stderr)
	}
	doc = envelope(t, stdout)
	if meta, _ := doc["meta"].(map[string]any); meta["operation"] != "workflow-diagnostics" {
		t.Fatalf("diagnostics meta.operation = %v, want workflow-diagnostics", meta["operation"])
	}
	if data, _ := doc["data"].(map[string]any); data["workflowId"] != "wf_1" {
		t.Fatalf("diagnostics data = %v", doc["data"])
	}

	if len(api.calls) != 2 {
		t.Fatalf("the stub saw %d calls, want 2: %+v", len(api.calls), api.calls)
	}
	if api.calls[1].Query != "versionId=wfv_1" {
		t.Fatalf("diagnostics query = %q, want versionId=wfv_1", api.calls[1].Query)
	}
}

func TestWorkflowVerbsCarryAServerRefusalUnchanged(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_missing": problemBody(http.StatusNotFound,
			`{"title":"Not Found","status":404,"detail":"workflow not found"}`),
	})

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "get", "wf_missing", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitNotFound {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitNotFound, stdout, stderr)
	}

	doc := envelope(t, stdout)
	failure, _ := doc["error"].(map[string]any)
	if failure["code"] != "not_found" || failure["status"] != float64(404) {
		t.Fatalf("error = %v, want a not_found carrying the status", failure)
	}
	detail, _ := failure["detail"].(map[string]any)
	problem, _ := json.Marshal(detail["problem"])
	if !strings.Contains(string(problem), "workflow not found") {
		t.Fatalf("the problem document was not carried verbatim: %s", problem)
	}
}

func TestWorkflowValidateReadsTheDocumentFromStdinAndPrintsTheVerdict(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/validate": jsonBody(http.StatusOK,
			`{"valid":true,"diagnostics":[]}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	document := `{"schemaVersion":1,"name":"Orders","nodes":[],"connections":[],"settings":{}}`

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "validate", "--file", "-", "--url", srv.URL, "--quiet"},
		Stdin:  strings.NewReader(document),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Method != http.MethodPost || call.Path != apiPrefix+"/workflows/validate" {
		t.Fatalf("call = %+v, want POST %s/workflows/validate", call, apiPrefix)
	}
	if call.Body != document {
		t.Fatalf("body = %q, want the document unchanged (%q)", call.Body, document)
	}
	// The verdict is what a pipeline branches on, so --quiet prints it.
	if stdout != "true\n" {
		t.Fatalf("stdout = %q, want the verdict", stdout)
	}
}

// get → edit → validate is the loop the CLI is built for, and the document
// get returns carries the workflow's id, which the write schema refuses as
// server-owned ("unexpected property body.id"). The verbs that send a
// workflow document drop it, so the document get printed goes back as it is
// (BUG-6gkd12).
func TestWorkflowValidateSendsADocumentReadBackFromGetWithoutItsID(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/validate": jsonBody(http.StatusOK,
			`{"valid":true,"diagnostics":[]}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	document := `{"id":"wf_1","schemaVersion":1,"name":"Orders","nodes":[{"id":"n1","name":"Start"}],"connections":[],"settings":{}}`

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "validate", "--file", "-", "--url", srv.URL, "--quiet"},
		Stdin:  strings.NewReader(document),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	var sent map[string]any
	if err := json.Unmarshal([]byte(api.last(t).Body), &sent); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if _, kept := sent["id"]; kept {
		t.Errorf("body = %v, want the server-owned id dropped", sent)
	}
	nodes, _ := sent["nodes"].([]any)
	if sent["name"] != "Orders" || len(nodes) != 1 || nodes[0].(map[string]any)["id"] != "n1" {
		t.Errorf("body = %v, want everything else as written, node ids included", sent)
	}
}

func TestWorkflowValidateReportsDiagnosticsWithoutFailing(t *testing.T) {
	// The diagnostics are the import path's own resource, so the reason is
	// under `reason` and the node is under `nodeId`.
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/validate": jsonBody(http.StatusOK,
			`{"valid":false,"diagnostics":[{"severity":"blocking","nodeId":"n1","field":"parameters.url","reason":"unknown node type"}]}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "validate", "--file", "-", "--url", srv.URL, "--json"},
		Stdin:  strings.NewReader(`{"schemaVersion":1,"name":"x","nodes":[],"connections":[],"settings":{}}`),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	// An invalid document is an answer, not a failure: the operation is 200
	// with the verdict, so the verb exits 0 and carries the diagnostics.
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["valid"] != false {
		t.Fatalf("data.valid = %v, want false", data["valid"])
	}
	diagnostics, _ := data["diagnostics"].([]any)
	if len(diagnostics) != 1 {
		t.Fatalf("data.diagnostics = %v, want the one diagnostic", data["diagnostics"])
	}
	// The resource is a passthrough: the API's own keys arrive unchanged.
	diagnostic, _ := diagnostics[0].(map[string]any)
	if diagnostic["severity"] != "blocking" || diagnostic["reason"] != "unknown node type" {
		t.Fatalf("diagnostic = %v, want the server's own keys and text", diagnostic)
	}
	if diagnostic["nodeId"] != "n1" || diagnostic["field"] != "parameters.url" {
		t.Fatalf("diagnostic = %v, want the node and field the server named", diagnostic)
	}
	if meta, _ := doc["meta"].(map[string]any); meta["operation"] != "validate-workflow-document" {
		t.Fatalf("meta.operation = %v, want validate-workflow-document", meta["operation"])
	}
}

// A warning never makes the document invalid, but a person reading the verdict
// by hand still has to see what the server could not check.
func TestWorkflowValidatePrintsWarningsAfterTheVerdict(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/validate": jsonBody(http.StatusOK,
			`{"valid":true,"diagnostics":[],"warnings":[{"nodeId":"code","reason":"node \"code\" was not compiled"}]}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "validate", "--file", "-", "--url", srv.URL},
		TTY:    true,
		Stdin:  strings.NewReader(`{"schemaVersion":1,"name":"x","nodes":[],"connections":[],"settings":{}}`),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}
	if !strings.Contains(stdout, `code: warning: node "code" was not compiled`) {
		t.Fatalf("stdout = %q, want the warning printed with its node", stdout)
	}
}

func TestWorkflowValidateWithoutAFileIsAUsageError(t *testing.T) {
	api := newRecordingAPI(nil)
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "validate", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitUsage, stdout, stderr)
	}
	if len(api.calls) != 0 {
		t.Fatalf("a missing document sent %d requests, want none", len(api.calls))
	}
}

func TestWorkflowDuplicatePostsTheNameAndPrintsTheNewId(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/duplicate": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Location", apiPrefix+"/workflows/wf_copy")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, workflowBody)
		},
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "duplicate", "wf_1", "--name", "Orders (copy)", "--url", srv.URL, "--quiet"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Method != http.MethodPost || call.Path != apiPrefix+"/workflows/wf_1/duplicate" {
		t.Fatalf("call = %+v, want POST %s/workflows/wf_1/duplicate", call, apiPrefix)
	}
	var sent struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(call.Body), &sent); err != nil {
		t.Fatalf("the body is not the duplicate request: %v (%q)", err, call.Body)
	}
	if sent.Name != "Orders (copy)" {
		t.Fatalf("body = %q, want the copy's name", call.Body)
	}
	if stdout != "wf_copy\n" {
		t.Fatalf("stdout = %q, want the id from the Location header", stdout)
	}
}

func TestWorkflowDuplicateWithoutANameSendsNoBody(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/duplicate": jsonBody(http.StatusCreated, workflowBody),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "duplicate", "wf_1", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	if call := api.last(t); call.Body != "" {
		t.Fatalf("body = %q, want an absent body so the server derives the name", call.Body)
	}
}

func TestWorkflowDuplicateOnAMissingWorkflowExitsNotFound(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_missing/duplicate": problemBody(http.StatusNotFound,
			`{"title":"Not Found","status":404,"detail":"workflow not found"}`),
	})

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "duplicate", "wf_missing", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitNotFound {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitNotFound, stdout, stderr)
	}

	failure, _ := envelope(t, stdout)["error"].(map[string]any)
	if failure["code"] != "not_found" || failure["status"] != float64(404) {
		t.Fatalf("error = %v, want not_found carrying the status", failure)
	}
}

// The importer keeps a placeholder's suggested replacement beside its reason,
// so the terminal report prints it under the issue's line instead of losing it.
func TestHumanWorkflowImportPrintsTheReplacementUnderItsIssue(t *testing.T) {
	raw := json.RawMessage(`{"workflow":{"id":"wf_1","name":"Orders"},"unsupported":[` +
		`{"severity":"blocking","nodeName":"Mail","reason":"KilasFlow has no equivalent of the n8n node \"x\".","replacement":"Use the HTTP Request node (kilasflow.httpRequest)."},` +
		`{"severity":"lossy","nodeName":"Manual","reason":"a connection was dropped"}]}`)
	var out strings.Builder
	humanWorkflowImport(&out, raw)
	want := "Mail: blocking: KilasFlow has no equivalent of the n8n node \"x\".\n" +
		"  instead: Use the HTTP Request node (kilasflow.httpRequest).\n" +
		"Manual: lossy: a connection was dropped\n"
	if !strings.HasSuffix(out.String(), want) {
		t.Fatalf("output =\n%s\nwant it to end with\n%s", out.String(), want)
	}
}

// A save answers with what the server says of the document, so that whoever saves
// from a terminal hears of braces that were written as text.
func TestWorkflowCreateSaysWhatTheServerWarnsOf(t *testing.T) {
	const saved = `{"id":"wf_1","latestVersion":{"document":{"schemaVersion":1,"id":"wf_1","name":"x","nodes":[],"connections":[],"settings":{}}}}`
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows":          jsonBody(http.StatusCreated, saved),
		apiPrefix + "/workflows/validate": jsonBody(http.StatusOK, `{"valid":true,"diagnostics":[],"warnings":[{"reason":"holds {{ }} as plain text"}]}`),
	})
	create := func(mode string) (string, string) {
		code, _, stdout, stderr := runCLI(t, Env{
			Args:   []string{"workflow", "create", "--file", "-", "--url", srv.URL, mode},
			Stdin:  strings.NewReader(`{"schemaVersion":1,"name":"x","nodes":[],"connections":[],"settings":{}}`),
			Getenv: homeEnv(t.TempDir(), nil),
		})
		if code != ExitOK {
			t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
		}
		return stdout, stderr
	}

	stdout, stderr := create("--json")
	if meta, _ := envelope(t, stdout)["meta"].(map[string]any); fmt.Sprint(meta["warnings"]) != "[holds {{ }} as plain text]" {
		t.Errorf("meta = %v, want the server's warning", meta)
	}
	if !strings.Contains(stderr, "kilasflow: warning: holds {{ }} as plain text") {
		t.Errorf("stderr = %q, want the server's warning", stderr)
	}
	if stdout, stderr = create("--quiet"); stdout != "wf_1\n" || stderr != "" {
		t.Errorf("--quiet printed %q and %q, want the id alone", stdout, stderr)
	}
}
