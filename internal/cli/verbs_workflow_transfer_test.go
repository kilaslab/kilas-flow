package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The n8n import/export verbs: n8n's CLI forms — a file, a directory, --all —
// on this server's operations, with the JSON envelope and the exit-code
// contract every other verb follows.

// importResponse is the import operation's answer, as the stub serves it.
const importResponse = `{"workflow":{"id":"wf_9","name":"Imported","active":false},` +
	`"unsupported":[{"severity":"blocking","nodeName":"Legacy","reason":"KilasFlow has no equivalent of the n8n node \"n8n-nodes-base.mandrill\"."}],` +
	`"webhooks":[{"nodeId":"t","method":"POST","path":"hook","url":"/webhook/r_1"}]}`

// exportResponse is the export operation's answer, as the stub serves it: the
// server's own envelope around the bare n8n document.
const exportResponse = `{"format":"n8n","workflow":{"name":"Orders","nodes":[{"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"parameters":{}}],"connections":{}},` +
	`"lossy":[{"severity":"lossy","nodeName":"Set","reason":"a note n8n has no field for was dropped"}],` +
	`"supportedMappings":["n8n-nodes-base.manualTrigger ↔ kilasflow.manual"]}`

// bareExportDocument is the bare n8n document inside exportResponse: the
// bytes --out must write and nothing else.
const bareExportDocument = `{"name":"Orders","nodes":[{"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"parameters":{}}],"connections":{}}`

// workflowSummaryRow is one row of the workflow listing, as the stub serves it.
func workflowSummaryRow(id, name string, active bool) string {
	encoded, _ := json.Marshal(map[string]any{"id": id, "name": name, "active": active})
	return string(encoded)
}

// tenantWideKey routes the identity read every guarded verb's authority gate
// makes, answering a key with no scope list.
func tenantWideKey() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
	}
}

// usageMessage runs an invocation the verb must refuse as a usage error and
// returns the envelope's error message, because a non-terminal invocation
// reports failures in the JSON envelope rather than on stderr.
func usageMessage(t *testing.T, args []string) string {
	t.Helper()

	code, _, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitUsage, stdout, stderr)
	}
	doc := envelope(t, stdout)
	failure, _ := doc["error"].(map[string]any)
	message, _ := failure["message"].(string)

	return message
}

// n8nDocument writes one n8n export to a temporary file and returns its path.
func n8nDocument(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "n8n.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("could not write the n8n document: %v", err)
	}

	return path
}

// TestWorkflowImportSendsOneFileUnderTheImportEnvelope: the file n8n wrote
// needs no editing — the CLI wraps it in {format, workflow} itself — and the
// envelope carries the import's own response, report and all.
func TestWorkflowImportSendsOneFileUnderTheImportEnvelope(t *testing.T) {
	const written = `{"name":"Imported","nodes":[],"connections":{}}`
	t.Run("as n8n writes it", func(t *testing.T) { importsOneFile(t, written) })
	t.Run("saved by a Windows editor", func(t *testing.T) { importsOneFile(t, "\ufeff"+written) })
}

func importsOneFile(t *testing.T, contents string) {
	t.Helper()
	document := n8nDocument(t, contents)

	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/auth/me":          jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/workflows/import": jsonBody(http.StatusCreated, importResponse),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "import", "--file", document, "--yes", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	var call recordedCall
	for _, seen := range api.calls {
		if seen.Method == http.MethodPost {
			call = seen
		}
	}
	if call.Method != http.MethodPost || call.Path != apiPrefix+"/workflows/import" {
		t.Fatalf("calls = %+v, want POST %s/workflows/import among them", api.calls, apiPrefix)
	}
	var sent struct {
		Format   string          `json:"format"`
		Workflow json.RawMessage `json:"workflow"`
	}
	if err := json.Unmarshal([]byte(call.Body), &sent); err != nil {
		t.Fatalf("the request body is not the import envelope: %v\n%s", err, call.Body)
	}
	if sent.Format != "n8n" || strings.TrimSpace(string(sent.Workflow)) != `{"name":"Imported","nodes":[],"connections":{}}` {
		t.Fatalf("the request carried format=%q and workflow=%s, want n8n and the document as it was read", sent.Format, sent.Workflow)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["workflow"] == nil || data["unsupported"] == nil || data["webhooks"] == nil {
		t.Fatalf("data = %v, want the import's own response with workflow, unsupported and webhooks", data)
	}
	if meta, _ := doc["meta"].(map[string]any); meta["operation"] != "import-workflow" {
		t.Errorf("meta.operation = %v, want import-workflow", meta["operation"])
	}
}

// TestWorkflowImportLeavesOutPinsTooLargeToSend: the API reads 1 MiB, and an export
// with much pinned data was refused although the workflow itself is small.
func TestWorkflowImportLeavesOutPinsTooLargeToSend(t *testing.T) {
	sent := map[string]json.RawMessage{}
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/workflows/import": func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Workflow map[string]json.RawMessage `json:"workflow"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
				t.Errorf("the request does not fit: %v", err)
			}
			sent = body.Workflow
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"workflow":{"id":"wf_1","name":"Orders"},"unsupported":[{"field":"pinData"}],"webhooks":[]}`)
		},
	})
	run := func(pinned int) {
		export := `{"name":"Orders","nodes":[{"name":"Edit"}],"connections":{"B":{},"A":{}},"pinData":{"Edit":[{"json":{"text":"` +
			strings.Repeat("x", pinned) + `"}}]}}`
		code, _, stdout, stderr := runCLI(t, Env{
			Args: []string{"workflow", "import", "--file", "-", "--url", srv.URL, "--yes", "--json"}, Stdin: strings.NewReader(export),
			Getenv: homeEnv(t.TempDir(), nil),
		})
		if code != ExitOK {
			t.Fatalf("exit = %d (stdout=%q stderr=%q)", code, stdout, stderr)
		}
	}

	run(1 << 20)
	if got := string(sent["pinData"]); got != `{"Edit":null}` {
		t.Errorf("pinData = %.80s, want the node's name alone", got)
	}
	// The order of the connections means something, so the rest is sent as written.
	if string(sent["nodes"]) != `[{"name":"Edit"}]` || string(sent["connections"]) != `{"B":{},"A":{}}` {
		t.Errorf("sent %s and %s, want what the file holds", sent["nodes"], sent["connections"])
	}
	run(10)
	if got := string(sent["pinData"]); got != `{"Edit":[{"json":{"text":"xxxxxxxxxx"}}]}` {
		t.Errorf("pinData = %.80s, want it as it is in a file that fits", got)
	}
}

// TestWorkflowImportQuietPrintsTheNewId pins the line an agent pipes onward.
func TestWorkflowImportQuietPrintsTheNewId(t *testing.T) {
	document := n8nDocument(t, `{"name":"Imported","nodes":[],"connections":{}}`)

	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/auth/me":          jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/workflows/import": jsonBody(http.StatusCreated, importResponse),
	})

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "import", "--file", document, "--yes", "--url", srv.URL, "--quiet"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}
	if stdout != "wf_9\n" {
		t.Fatalf("stdout = %q, want the imported id", stdout)
	}
}

// TestWorkflowImportFromADirectoryImportsEveryJSONFile: n8n's --separate
// form. Only .json files, in name order; a directory named *.json is not a
// file and a .txt is not a workflow.
func TestWorkflowImportFromADirectoryImportsEveryJSONFile(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"a.json": `{"name":"A","nodes":[],"connections":{}}`,
		"b.json": `{"name":"B","nodes":[],"connections":{}}`,
		"c.txt":  "not a workflow",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("could not write %s: %v", name, err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "nested.json"), 0o755); err != nil {
		t.Fatalf("could not create the nested directory: %v", err)
	}

	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/auth/me":          jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/workflows/import": jsonBody(http.StatusCreated, importResponse),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "import", "--dir", dir, "--yes", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}
	imports := 0
	var bodies []string
	for _, call := range api.calls {
		if call.Method == http.MethodPost && call.Path == apiPrefix+"/workflows/import" {
			imports++
			bodies = append(bodies, call.Body)
		}
	}
	if imports != 2 {
		t.Fatalf("the stub saw %d imports, want one per .json file: %+v", imports, api.calls)
	}
	if bodies[0] == bodies[1] {
		t.Errorf("both imports sent the same document; want a.json then b.json, distinct")
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["count"] != float64(2) {
		t.Errorf("data.count = %v, want 2", data["count"])
	}
	imported, _ := data["imported"].([]any)
	if len(imported) != 2 {
		t.Fatalf("data.imported has %d rows, want 2", len(imported))
	}
	first, _ := imported[0].(map[string]any)
	if first["file"] != filepath.Join(dir, "a.json") || first["id"] != "wf_9" {
		t.Errorf("data.imported[0] = %v, want file a.json and the imported id", first)
	}
}

// TestWorkflowImportGoesOnAfterABrokenFile: the other files of a directory are
// imported, and the answer says which were not and why. What is no file's fault, such
// as a server that breaks down, stops the run.
func TestWorkflowImportGoesOnAfterABrokenFile(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"a.json": `{not json`, "b.json": `{"name":"Good"}`, "c.json": `{"name":"Refused"}`, "d.json": `{"name":"Good too"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	down := false
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/workflows/import": func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			switch {
			case strings.Contains(string(body), "Refused"):
				problemBody(http.StatusUnprocessableEntity, `{"title":"Unprocessable Entity","status":422,"detail":"the workflow contains no nodes"}`)(w, r)
			case down:
				problemBody(http.StatusInternalServerError, `{"title":"Internal Server Error","status":500}`)(w, r)
			default:
				jsonBody(http.StatusCreated, importResponse)(w, r)
			}
		},
	})
	run := func(mode ...string) (int, string, string) {
		code, _, stdout, stderr := runCLI(t, Env{
			Args: append([]string{"workflow", "import", "--dir", dir, "--yes", "--url", srv.URL}, mode...), TTY: true,
			Getenv: homeEnv(t.TempDir(), nil),
		})
		return code, stdout, stderr
	}

	code, stdout, stderr := run("--json")
	var answer struct {
		OK    bool
		Data  importBatch
		Error struct{ Message string }
	}
	if err := json.Unmarshal([]byte(stdout), &answer); err != nil || code != ExitUsage || answer.OK {
		t.Fatalf("exit = %d, %v (stdout=%q stderr=%q)", code, err, stdout, stderr)
	}
	if !strings.HasPrefix(answer.Error.Message, "2 of 4 files were not imported; the first: "+filepath.Join(dir, "a.json")) {
		t.Errorf("message = %q", answer.Error.Message)
	}
	if len(answer.Data.Imported) != 2 || answer.Data.Imported[0].File != filepath.Join(dir, "b.json") || answer.Data.Imported[1].File != filepath.Join(dir, "d.json") {
		t.Errorf("imported = %+v, want b.json and d.json", answer.Data.Imported)
	}
	if failed := answer.Data.Failed; len(failed) != 2 || failed[1].File != filepath.Join(dir, "c.json") || !strings.Contains(failed[1].Error, "contains no nodes") {
		t.Errorf("failed = %+v, want a.json and c.json with the server's reason", failed)
	}

	if code, stdout, stderr = run(); code != ExitUsage || !strings.Contains(stdout, "not imported: "+filepath.Join(dir, "c.json")) ||
		!strings.Contains(stdout, "wf_9") || !strings.Contains(stderr, "2 of 4 files were not imported") {
		t.Errorf("a person reads %q and %q (exit %d), want the imported files and the others", stdout, stderr, code)
	}
	if code, stdout, _ = run("--quiet"); code != ExitUsage || stdout != "wf_9\nwf_9\n" {
		t.Errorf("--quiet printed %q (exit %d), want the two ids", stdout, code)
	}

	down = true
	if code, stdout, _ = run("--json"); code != ExitFailure && code != ExitUsage || strings.Count(stdout, `"not tried"`) != 2 {
		t.Errorf("a server that is down: exit %d, %q, want c.json and d.json not tried", code, stdout)
	}
}

// TestWorkflowImportNamesTheFileTheServerRefused: the message names the first
// file, keeping the server's own exit code for the status.
func TestWorkflowImportNamesTheFileTheServerRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "good.json"), []byte(`{"name":"Good","nodes":[],"connections":{}}`), 0o600); err != nil {
		t.Fatalf("could not write good.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "z-bad.json"), []byte(`{"name":"Bad","nodes":[]}`), 0o600); err != nil {
		t.Fatalf("could not write z-bad.json: %v", err)
	}
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/workflows/import": problemBody(http.StatusUnprocessableEntity,
			`{"title":"Unprocessable Entity","status":422,"detail":"this is not valid n8n workflow JSON: the workflow contains no connections"}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "import", "--dir", dir, "--yes", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitUsage {
		t.Fatalf("exit = %d, want %d: the server's 422 is the invocation's to fix (stdout=%q stderr=%q)", code, ExitUsage, stdout, stderr)
	}
	doc := envelope(t, stdout)
	failure, _ := doc["error"].(map[string]any)
	message, _ := failure["message"].(string)
	if !strings.Contains(message, "good.json") {
		t.Fatalf("error.message = %q, want the refused file named", message)
	}
}

// TestWorkflowImportUsageErrors: the argument shapes the verb refuses before
// it reads anything.
func TestWorkflowImportUsageErrors(t *testing.T) {
	document := n8nDocument(t, `{}`)
	empty := t.TempDir()

	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "no document at all",
			args: []string{"workflow", "import", "--yes"},
			want: "no document",
		},
		{
			name: "both a file and a directory",
			args: []string{"workflow", "import", "--file", document, "--dir", filepath.Dir(document), "--yes"},
			want: "mutually exclusive",
		},
		{
			name: "a directory with no workflow in it",
			args: []string{"workflow", "import", "--dir", empty, "--yes"},
			want: "no .json workflow",
		},
		{
			name: "a positional argument the verb does not take",
			args: []string{"workflow", "import", "wf_1", "--file", document, "--yes"},
			want: "workflow import takes no arguments",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if message := usageMessage(t, test.args); !strings.Contains(message, test.want) {
				t.Fatalf("error.message = %q, want it to say %q", message, test.want)
			}
		})
	}
}

// TestWorkflowExportOutWritesTheBareN8NDocument: --out writes the file n8n's
// own import reads — no format, no lossy, no supportedMappings around it —
// and the lossy report travels in this CLI's envelope.
func TestWorkflowExportOutWritesTheBareN8NDocument(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/export": jsonBody(http.StatusOK, exportResponse),
	})
	srv := stubAPI(t, api.routesFor(t))

	out := filepath.Join(t.TempDir(), "orders.json")
	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "export", "wf_1", "--out", out, "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	call := api.last(t)
	if call.Method != http.MethodGet || call.Path != apiPrefix+"/workflows/wf_1/export" {
		t.Fatalf("call = %+v, want GET the export operation", call)
	}

	written, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("could not read the export: %v", err)
	}
	if strings.TrimSpace(string(written)) != bareExportDocument {
		t.Fatalf("file = %s, want the bare n8n document and nothing else", written)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["path"] != out {
		t.Errorf("data.path = %v, want %q", data["path"], out)
	}
	lossy, _ := data["lossy"].([]any)
	if len(lossy) != 1 {
		t.Fatalf("data.lossy = %v, want the report the envelope promised", data["lossy"])
	}
}

// TestWorkflowExportOutDashStreamsTheDocumentAndPutsLossyOnStderr: the bytes
// being piped stay pure n8n, and the report a person needs goes where it
// cannot corrupt them.
func TestWorkflowExportOutDashStreamsTheDocumentAndPutsLossyOnStderr(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/export": jsonBody(http.StatusOK, exportResponse),
	})

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "export", "wf_1", "--out", "-", "--url", srv.URL},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}
	if strings.TrimSpace(stdout) != bareExportDocument {
		t.Fatalf("stdout = %q, want the bare n8n document", stdout)
	}
	if !strings.Contains(stderr, "a note n8n has no field for") {
		t.Fatalf("stderr = %q, want the lossy report there", stderr)
	}
}

// TestWorkflowExportAllWritesOneBareDocumentPerWorkflow: n8n's --all form.
// Files are named by workflow id, the listing's pages are followed, and two
// workflows never share a file.
func TestWorkflowExportAllWritesOneBareDocumentPerWorkflow(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("cursor") == "" {
				w.Header().Set("X-Next-Cursor", "cur_2")
				_, _ = io.WriteString(w, "["+workflowSummaryRow("wf_1", "Orders", true)+"]")

				return
			}
			_, _ = io.WriteString(w, "["+workflowSummaryRow("wf_2", "Refunds", false)+"]")
		},
		apiPrefix + "/workflows/wf_1/export": jsonBody(http.StatusOK, exportResponse),
		apiPrefix + "/workflows/wf_2/export": jsonBody(http.StatusOK, exportResponse),
	})
	srv := stubAPI(t, api.routesFor(t))

	dir := t.TempDir()
	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "export", "--all", "--out-dir", dir, "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	for _, id := range []string{"wf_1", "wf_2"} {
		written, err := os.ReadFile(filepath.Join(dir, id+".json"))
		if err != nil {
			t.Fatalf("could not read %s.json: %v", id, err)
		}
		if strings.TrimSpace(string(written)) != bareExportDocument {
			t.Errorf("%s.json = %s, want the bare n8n document", id, written)
		}
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["count"] != float64(2) {
		t.Fatalf("data.count = %v, want 2", data["count"])
	}
}

// TestWorkflowExportUsageErrors: the --out/--all shapes the verb refuses
// before it reads anything.
func TestWorkflowExportUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "--all without a directory",
			args: []string{"workflow", "export", "--all"},
			want: "--out-dir",
		},
		{
			name: "--out-dir without --all",
			args: []string{"workflow", "export", "wf_1", "--out-dir", t.TempDir()},
			want: "--out-dir is for --all",
		},
		{
			name: "no workflow id at all",
			args: []string{"workflow", "export"},
			want: "no workflow id",
		},
		{
			name: "--all with a positional argument",
			args: []string{"workflow", "export", "wf_1", "--all", "--out-dir", t.TempDir()},
			want: "workflow export --all takes no arguments",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if message := usageMessage(t, test.args); !strings.Contains(message, test.want) {
				t.Fatalf("error.message = %q, want it to say %q", message, test.want)
			}
		})
	}
}

// TestWorkflowListFiltersByNameAndActiveAcrossPages: the filters are the
// CLI's, not the server's — the requests carry no name or active parameter —
// and the walk follows the cursor until the filters are satisfied.
func TestWorkflowListFiltersByNameAndActiveAcrossPages(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("cursor") == "" {
				w.Header().Set("X-Next-Cursor", "cur_2")
				_, _ = io.WriteString(w, "["+
					workflowSummaryRow("wf_1", "Orders", true)+","+
					workflowSummaryRow("wf_2", "Refunds", false)+"]")

				return
			}
			_, _ = io.WriteString(w, "["+
				workflowSummaryRow("wf_3", "orders archive", false)+","+
				workflowSummaryRow("wf_4", "Billing", true)+"]")
		},
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "list", "--name", "orders", "--active", "false", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	if len(api.calls) != 2 {
		t.Fatalf("the stub saw %d requests, want both pages walked: %+v", len(api.calls), api.calls)
	}
	for _, call := range api.calls {
		if strings.Contains(call.Query, "name") || strings.Contains(call.Query, "active") {
			t.Errorf("query %q carried a filter parameter the server does not read", call.Query)
		}
	}
	if api.calls[1].Query != "cursor=cur_2" {
		t.Errorf("second page query = %q, want the cursor and nothing else", api.calls[1].Query)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	items, _ := data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("data.items = %v, want only the inactive orders archive", data["items"])
	}
	only, _ := items[0].(map[string]any)
	if only["id"] != "wf_3" {
		t.Errorf("data.items[0] = %v, want wf_3", only)
	}
}

// TestWorkflowListRejectsABadActiveFlag: --active is tri-state and only
// true/false are its spellings.
func TestWorkflowListRejectsABadActiveFlag(t *testing.T) {
	message := usageMessage(t, []string{"workflow", "list", "--active", "yes"})
	if !strings.Contains(message, "--active") {
		t.Fatalf("error.message = %q, want the flag named", message)
	}
}

// TestWorkflowActivateAllChangesEveryInactiveWorkflow: the bulk form is one
// POST per workflow whose state would change, and nothing for the rest.
func TestWorkflowActivateAllChangesEveryInactiveWorkflow(t *testing.T) {
	api := newRecordingAPI(tenantWideKey())
	api.routes[apiPrefix+"/workflows"] = jsonBody(http.StatusOK,
		"["+workflowSummaryRow("wf_1", "Orders", true)+","+workflowSummaryRow("wf_2", "Refunds", false)+"]")
	api.routes[apiPrefix+"/workflows/wf_2/activate"] = jsonBody(http.StatusOK, workflowBody)
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "activate", "--all", "--yes", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	posts := 0
	for _, call := range api.calls {
		if call.Method == http.MethodPost {
			posts++
			if call.Path != apiPrefix+"/workflows/wf_2/activate" {
				t.Errorf("POST %s, want only the inactive workflow activated", call.Path)
			}
		}
	}
	if posts != 1 {
		t.Fatalf("the verb made %d POSTs, want one: %+v", posts, api.calls)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["count"] != float64(1) {
		t.Fatalf("data.count = %v, want 1", data["count"])
	}
	if changed, _ := data["changed"].([]any); len(changed) != 1 || changed[0] != "wf_2" {
		t.Errorf("data.changed = %v, want [wf_2]", data["changed"])
	}
}

// What a switched-on workflow still needs is said by the server alone, so a
// person at a terminal has to see it, for one workflow and for all of them.
func TestWorkflowActivatePrintsWhatTheWorkflowStillNeeds(t *testing.T) {
	api := newRecordingAPI(tenantWideKey())
	api.routes[apiPrefix+"/workflows"] = jsonBody(http.StatusOK, "["+workflowSummaryRow("wf_2", "Refunds", false)+"]")
	body := strings.TrimSuffix(strings.TrimSpace(workflowBody), "}") + `,"notices":[{"nodeId":"save","nodeType":"kilasflow.datastore","message":"the column does not fit"}]}`
	api.routes[apiPrefix+"/workflows/wf_2/activate"] = jsonBody(http.StatusOK, body)
	srv := stubAPI(t, api.routesFor(t))

	for name, args := range map[string][]string{
		"notice (save): the column does not fit":      {"workflow", "activate", "wf_2"},
		"notice (wf_2 save): the column does not fit": {"workflow", "activate", "--all"},
	} {
		code, _, stdout, stderr := runCLI(t, Env{
			Args:   append(args, "--yes", "--url", srv.URL),
			Getenv: homeEnv(t.TempDir(), nil),
			TTY:    true,
		})
		if code != ExitOK || !strings.Contains(stdout, name) {
			t.Errorf("%v = %d, stdout %q, stderr %q, want the line %q", args, code, stdout, stderr, name)
		}
	}
}

// TestWorkflowDeactivateAllChangesEveryActiveWorkflow is the same rule from
// the other side.
func TestWorkflowDeactivateAllChangesEveryActiveWorkflow(t *testing.T) {
	api := newRecordingAPI(tenantWideKey())
	api.routes[apiPrefix+"/workflows"] = jsonBody(http.StatusOK,
		"["+workflowSummaryRow("wf_1", "Orders", true)+","+workflowSummaryRow("wf_2", "Refunds", false)+"]")
	api.routes[apiPrefix+"/workflows/wf_1/deactivate"] = jsonBody(http.StatusOK, workflowBody)
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "deactivate", "--all", "--yes", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}

	for _, call := range api.calls {
		if call.Method == http.MethodPost && call.Path != apiPrefix+"/workflows/wf_1/deactivate" {
			t.Errorf("POST %s, want only the active workflow deactivated", call.Path)
		}
	}
	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if changed, _ := data["changed"].([]any); len(changed) != 1 || changed[0] != "wf_1" {
		t.Errorf("data.changed = %v, want [wf_1]", data["changed"])
	}
}

// A workflow that calls another is refused until that one is active, whichever
// the listing names first.
func TestWorkflowActivateAllComesBackToACaller(t *testing.T) {
	for name, test := range map[string]struct {
		broken bool
		code   int
		want   string
	}{
		"the other follows":       {false, ExitOK, "wf_called\nwf_caller\n"},
		"the other can't be made": {true, ExitUsage, "wf_caller"},
	} {
		t.Run(name, func(t *testing.T) {
			active := false
			refuse := func(w http.ResponseWriter, detail string) {
				jsonBody(http.StatusUnprocessableEntity, `{"status":422,"detail":"`+detail+`"}`)(w, nil)
			}
			routes := tenantWideKey()
			routes[apiPrefix+"/workflows"] = jsonBody(http.StatusOK,
				"["+workflowSummaryRow("wf_caller", "Orders", false)+","+workflowSummaryRow("wf_called", "Customer", false)+"]")
			routes[apiPrefix+"/workflows/wf_caller/activate"] = func(w http.ResponseWriter, r *http.Request) {
				if !active {
					refuse(w, "activate the other first")
					return
				}
				jsonBody(http.StatusOK, workflowBody)(w, r)
			}
			routes[apiPrefix+"/workflows/wf_called/activate"] = func(w http.ResponseWriter, r *http.Request) {
				if test.broken {
					refuse(w, "it has no trigger")
					return
				}
				active = true
				jsonBody(http.StatusOK, workflowBody)(w, r)
			}
			srv := stubAPI(t, routes)
			code, _, stdout, stderr := runCLI(t, Env{
				Args:   []string{"workflow", "activate", "--all", "--yes", "--url", srv.URL, "--quiet"},
				Getenv: homeEnv(t.TempDir(), nil),
			})
			if code != test.code || !strings.Contains(stdout+stderr, test.want) {
				t.Errorf("exit = %d, stdout=%q stderr=%q, want exit %d with %q", code, stdout, stderr, test.code, test.want)
			}
		})
	}
}

// TestWorkflowActivateAllStillNeedsTheConfirmation: the bulk form is the same
// guarded verb, so a missing --yes sends nothing at all.
func TestWorkflowActivateAllStillNeedsTheConfirmation(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		"/": jsonBody(http.StatusOK, `{"id":"never"}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "activate", "--all", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitRefused {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitRefused, stdout, stderr)
	}
	if len(api.calls) != 0 {
		t.Fatalf("the refusal sent %+v, want nothing", api.calls)
	}
}
