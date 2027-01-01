package cli

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests in this file cover the verbs added over operations that only the
// escape hatch reached: each sends the request its operation takes, and refuses
// an invocation that could not be one before anything is sent.

// echoAPI answers every request with one body and records it.
func echoAPI(t *testing.T, contentType, body string) (string, *recordingAPI, *http.Header) {
	t.Helper()
	header := &http.Header{}
	api := newRecordingAPI(map[string]http.HandlerFunc{"/": func(w http.ResponseWriter, r *http.Request) {
		*header = r.Header.Clone()
		w.Header().Set("Content-Type", contentType)
		_, _ = io.WriteString(w, body)
	}})

	return stubAPI(t, api.routesFor(t)).URL, api, header
}

// lastCall is the newest request, past the reads a verb makes on the way: the
// caller's identity, or the resource an update keeps half of.
func lastCall(t *testing.T, api *recordingAPI) recordedCall {
	t.Helper()
	if len(api.calls) == 0 {
		t.Fatal("no request was sent")
	}

	return api.calls[len(api.calls)-1]
}

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestRemainingVerbsSendTheirOperationsRequest(t *testing.T) {
	document := writeTemp(t, "wf.json", `{"id":"wf_9","name":"Draft"}`)
	n8n := writeTemp(t, "n8n.json", `{"nodes":[]}`)
	payload := writeTemp(t, "payload.json", `{"fields":{"value":"<api-key>"}}`)

	for _, test := range []struct {
		args         []string
		method, path string
		query, body  string
		quiet        string
	}{
		{
			args:   []string{"workflow", "run-draft", "wf_1", "--file", document, "--input", `{"n":1}`, "--trigger", "manual", "--destination-node", "set", "--destination-mode", "exclusive", "--test"},
			method: "POST", path: "/workflows/wf_1/run-draft", quiet: "x_1",
			// The id the document carries is dropped: the path names the workflow.
			body: `{"document":{"name":"Draft"},"input":{"n":1},"triggerNodeId":"manual","destinationNodeId":"set","destinationMode":"exclusive","test":true}`,
		},
		{args: []string{"workflow", "run-draft", "wf_1", "--file", document}, method: "POST", path: "/workflows/wf_1/run-draft", quiet: "x_1", body: `{"document":{"name":"Draft"}}`},
		{args: []string{"workflow", "convert", "--file", n8n, "--workflow", "12=wf_1"}, method: "POST", path: "/workflows/convert", quiet: "x_1", body: `{"format":"n8n","workflow":{"nodes":[]},"workflowIds":{"12":"wf_1"}}`},
		{args: []string{"workflow", "contract", "wf_1"}, method: "GET", path: "/workflows/wf_1/contract", quiet: "wf_1"},
		{args: []string{"workflow", "set-metadata", "wf_1", "--metadata", `{"folder":"billing"}`}, method: "PUT", path: "/workflows/wf_1/metadata", quiet: "wf_1", body: `{"metadata":{"folder":"billing"}}`},
		{args: []string{"workflow", "set-metadata", "wf_1", "--metadata", `{}`}, method: "PUT", path: "/workflows/wf_1/metadata", quiet: "wf_1", body: `{"metadata":{}}`},
		{args: []string{"exec", "document", "exec_1"}, method: "GET", path: "/executions/exec_1/document", quiet: "exec_1"},
		{args: []string{"exec", "chat-reply", "exec_1", "--session", "s", "--message", "yes"}, method: "POST", path: "/executions/exec_1/chat-reply", quiet: "exec_1", body: `{"chatInput":"yes","sessionId":"s"}`},
		{args: []string{"event", "publish", "order.paid"}, method: "POST", path: "/events", quiet: "x_1", body: `{"type":"order.paid"}`},
		{
			args:   []string{"event", "publish", "order.paid", "--payload", `[1]`, "--event-id", "e1", "--occurred-at", "2026-12-22T09:00:00Z"},
			method: "POST", path: "/events", quiet: "x_1", body: `{"type":"order.paid","payload":[1],"eventId":"e1","occurredAt":"2026-12-22T09:00:00Z"}`,
		},
		{args: []string{"event", "subscriptions"}, method: "GET", path: "/events/subscriptions", quiet: "x_1"},
		{args: []string{"tool", "list"}, method: "GET", path: "/tools", quiet: "x_1"},
		{args: []string{"tool", "call", "check_status"}, method: "POST", path: "/tools/check_status/call", quiet: "x_1", body: `{}`},
		{
			args:   []string{"tool", "call", "check_status", "--input", `{"receipt":"SRV-1"}`, "--context", `{"test":true}`},
			method: "POST", path: "/tools/check_status/call", quiet: "x_1", body: `{"context":{"test":true},"input":{"receipt":"SRV-1"}}`,
		},
		{args: []string{"node", "schema", "kilasflow.datastore", "--property", "columns", "--param", "dataTableId=ds_1"}, method: "POST", path: "/node-types/kilasflow.datastore/load-schema", body: `{"property":"columns","parameters":{"dataTableId":"ds_1"}}`},
		{args: []string{"node", "grammar"}, method: "GET", path: "/expression-grammar", quiet: "x_1"},
		{args: []string{"credential", "test-payload", "httpHeaderAuth", "--file", payload}, method: "POST", path: "/credential-types/httpHeaderAuth/test", quiet: "true", body: `{"fields":{"value":"<api-key>"}}`},
		{args: []string{"datastore", "columns", "unique", "ds_1", "sku", "--unique", "false", "--yes"}, method: "PUT", path: "/datastores/ds_1/columns/sku/unique", quiet: "sku", body: `{"unique":false}`},
		{
			args:   []string{"datastore", "columns", "add", "ds_1", "status", "--type", "options", "--option", "open", "--option", "closed", "--default", "open", "--required", "--yes"},
			method: "POST", path: "/datastores/ds_1/columns", quiet: "status",
			body: `{"name":"status","type":"options","required":true,"default":"open","options":["open","closed"]}`,
		},
		{args: []string{"datastore", "columns", "add", "ds_1", "qty", "--type", "number", "--default", "3", "--yes"}, method: "POST", path: "/datastores/ds_1/columns", quiet: "qty", body: `{"name":"qty","type":"number","default":3}`},
		{args: []string{"datastore", "endpoint-workflow", "ds_1", "--resource", "orders", "--operations", "list,get"}, method: "GET", path: "/datastores/ds_1/endpoint-workflow", query: "operations=list%2Cget&resource=orders", quiet: "ds_1"},
		{args: []string{"datastore", "files", "clear", "ds_1", "7", "invoice", "--yes"}, method: "DELETE", path: "/datastores/ds_1/rows/7/files/invoice", quiet: "7"},
		{args: []string{"variable", "create", "REGION", "--value", "", "--yes"}, method: "POST", path: "/variables", quiet: "x_1", body: `{"key":"REGION","value":""}`},
	} {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			url, api, _ := echoAPI(t, "application/json", `{"id":"x_1","ok":true}`)
			code, _, stdout, stderr := runCLI(t, Env{
				Args: append(test.args, "--url", url, "--quiet"), Getenv: homeEnv(t.TempDir(), nil), TTY: true,
			})
			if code != ExitOK {
				t.Fatalf("exit = %d (stdout=%q stderr=%q)", code, stdout, stderr)
			}
			call := lastCall(t, api)
			if call.Method != test.method || call.Path != apiPrefix+test.path || call.Query != test.query {
				t.Errorf("call = %s %s?%s, want %s %s?%s", call.Method, call.Path, call.Query, test.method, test.path, test.query)
			}
			if call.Body != test.body {
				t.Errorf("body = %s, want %s", call.Body, test.body)
			}
			if got := strings.TrimSpace(stdout); got != test.quiet {
				t.Errorf("--quiet printed %q, want %q", got, test.quiet)
			}
		})
	}
}

func TestRemainingVerbsRefuseAMalformedInvocation(t *testing.T) {
	document := writeTemp(t, "wf.json", `{"name":"Draft"}`)
	for _, test := range []struct {
		args []string
		says string
	}{
		{[]string{"workflow", "run-draft", "wf_1"}, "--file"},
		{[]string{"workflow", "run-draft", "wf_1", "--file", document, "--destination-mode", "inclusive"}, "--destination-node"},
		{[]string{"workflow", "run-draft", "wf_1", "--file", "-", "--input-file", "-"}, "stdin"},
		{[]string{"workflow", "convert"}, "--file"},
		{[]string{"workflow", "set-metadata", "wf_1"}, "--metadata"},
		{[]string{"workflow", "set-metadata", "wf_1", "--metadata", `["a"]`}, "JSON object"},
		{[]string{"workflow", "set-metadata", "wf_1", "--metadata", `null`}, "JSON object"},
		{[]string{"exec", "chat-reply", "exec_1", "--message", "hi"}, "--session"},
		{[]string{"exec", "chat-reply", "exec_1", "--session", "s"}, "--message"},
		{[]string{"event", "publish", "a", "--payload", "{"}, "not valid JSON"},
		{[]string{"tool", "call"}, "tool name"},
		{[]string{"tool", "call", "check_status", "--input", `["a"]`}, "JSON object"},
		{[]string{"event", "publish", "a", "--occurred-at", "yesterday"}, "RFC 3339"},
		{[]string{"node", "schema", "kilasflow.datastore"}, "--property"},
		{[]string{"credential", "test-payload", "httpHeaderAuth"}, "--file"},
		{[]string{"datastore", "columns", "unique", "ds_1", "sku", "--yes"}, "true or false"},
		{[]string{"datastore", "files", "upload", "ds_1", "1", "f"}, "one way"},
		{[]string{"datastore", "files", "upload", "ds_1", "1", "f", "--text", "a", "--base64", "YQ=="}, "one way"},
		{[]string{"datastore", "files", "upload", "ds_1", "1", "f", "--base64", "%"}, "not base64"},
		{[]string{"datastore", "files", "download", "ds_1", "one", "f"}, "is a number"},
		{[]string{"variable", "create", "REGION", "--yes"}, "--value"},
		{[]string{"variable", "update", "var_1", "--yes"}, "nothing to change"},
	} {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			// A guarded verb reads who is calling before it runs, so only a
			// request beyond that read counts.
			api := newRecordingAPI(map[string]http.HandlerFunc{
				apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes), "/": jsonBody(http.StatusOK, `{}`),
			})
			srv := stubAPI(t, api.routesFor(t))
			code, _, _, stderr := runCLI(t, Env{Args: append(test.args, "--url", srv.URL), Getenv: homeEnv(t.TempDir(), nil), TTY: true})
			if code != ExitUsage || !strings.Contains(stderr, test.says) {
				t.Errorf("exit = %d, stderr = %q; want %d naming %q", code, stderr, ExitUsage, test.says)
			}
			for _, call := range api.calls {
				if call.Path != apiPrefix+"/auth/me" {
					t.Errorf("a malformed invocation sent %+v", call)
				}
			}
		})
	}
}

// A draft run waits the way `run --wait` does, on the execution it started.
func TestWorkflowRunDraftWaitsForTheRun(t *testing.T) {
	stub := &executionStub{statuses: []string{"running", "failed"}}
	routes := stub.routes()
	routes[apiPrefix+"/workflows/wf_1/run-draft"] = jsonBody(http.StatusAccepted, `{"id":"exec_1","status":"queued"}`)
	srv := stubAPI(t, routes)
	code, _, stdout, _ := runCLI(t, Env{
		Args:   []string{"workflow", "run-draft", "wf_1", "--file", writeTemp(t, "wf.json", `{"name":"d"}`), "--wait", "--poll", "1ms", "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitFailure || envelopeFailure(envelope(t, stdout)) != "execution_failed" {
		t.Fatalf("exit = %d, stdout = %q; want the failed run reported", code, stdout)
	}
	if stub.readCount() < 2 {
		t.Errorf("the run was read %d times, want it polled to its end", stub.readCount())
	}
}

// The key travels as the header the server reads, and only when it was given.
func TestEventPublishSendsItsIdempotencyKey(t *testing.T) {
	url, _, header := echoAPI(t, "application/json", `{"matched":[]}`)
	for _, test := range []struct {
		args []string
		want string
	}{{[]string{"--idempotency-key", "order-1"}, "order-1"}, {nil, ""}} {
		runCLI(t, Env{Args: append([]string{"event", "publish", "a", "--url", url}, test.args...), Getenv: homeEnv(t.TempDir(), nil)})
		if got := header.Get("Idempotency-Key"); got != test.want {
			t.Errorf("Idempotency-Key = %q, want %q", got, test.want)
		}
	}
}

// A file comes back whole whatever it holds: text as text, anything else as
// base64, and --out saves the exact bytes.
func TestFileVerbsCarryAnyBytes(t *testing.T) {
	binary := "\x00\xff\xfePNG"
	for _, args := range [][]string{
		{"exec", "binary", "exec_1", "bin_1"},
		{"node", "icon", "kilasflow.httpRequest", "--theme", "dark"},
		{"datastore", "files", "download", "ds_1", "1", "photo"},
	} {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			run := func(contentType, body string, extra ...string) (int, string) {
				url, _, _ := echoAPI(t, contentType, body)
				code, _, stdout, stderr := runCLI(t, Env{
					Args: append(append(append([]string{}, args...), "--url", url), extra...), Getenv: homeEnv(t.TempDir(), nil),
				})
				if code != ExitOK {
					t.Fatalf("exit = %d (stderr=%q)", code, stderr)
				}

				return code, stdout
			}

			_, stdout := run("application/octet-stream", binary, "--json")
			data, _ := envelope(t, stdout)["data"].(map[string]any)
			encoded, _ := data["base64"].(string)
			if decoded, _ := base64.StdEncoding.DecodeString(encoded); string(decoded) != binary || data["bytes"] != float64(len(binary)) {
				t.Errorf("data = %v, want the bytes as base64", data)
			}

			_, stdout = run("text/plain; charset=utf-8", "héllo", "--json")
			if data, _ := envelope(t, stdout)["data"].(map[string]any); data["text"] != "héllo" || data["base64"] != nil {
				t.Errorf("data = %v, want the text", data)
			}
			// A body that calls itself text and is not stays base64.
			_, stdout = run("text/plain", binary, "--json")
			if data, _ := envelope(t, stdout)["data"].(map[string]any); data["text"] != nil || data["base64"] == nil {
				t.Errorf("data = %v, want base64 for bytes that are not UTF-8", data)
			}

			if _, stdout = run("image/png", binary, "--out", "-"); stdout != binary {
				t.Errorf("--out - wrote %q, want the raw bytes", stdout)
			}
			path := filepath.Join(t.TempDir(), "saved")
			run("image/png", binary, "--out", path)
			if saved, _ := os.ReadFile(path); string(saved) != binary {
				t.Errorf("--out saved %q, want the raw bytes", saved)
			}
		})
	}
}

func TestDatastoreFileUploadSendsTheBytesItWasGiven(t *testing.T) {
	path := writeTemp(t, "report.pdf", "%PDF-1")
	for _, test := range []struct {
		args              []string
		stdin             string
		body, query, kind string
	}{
		{args: []string{"--from", path}, body: "%PDF-1", query: "name=report.pdf", kind: "application/pdf"},
		{args: []string{"--from", path, "--name", "q4.pdf"}, body: "%PDF-1", query: "name=q4.pdf", kind: "application/pdf"},
		{args: []string{"--from", "-"}, stdin: "\x00\x01", body: "\x00\x01", kind: "application/octet-stream"},
		{args: []string{"--text", "paid"}, body: "paid", kind: "application/octet-stream"},
		{args: []string{"--base64", "AAE="}, body: "\x00\x01", kind: "application/octet-stream"},
	} {
		url, api, header := echoAPI(t, "application/json", `{"id":1}`)
		code, _, _, stderr := runCLI(t, Env{
			Args:   append([]string{"datastore", "files", "upload", "ds_1", "1", "doc", "--url", url}, test.args...),
			Getenv: homeEnv(t.TempDir(), nil), Stdin: strings.NewReader(test.stdin),
		})
		if code != ExitOK {
			t.Fatalf("%v: exit = %d (stderr=%q)", test.args, code, stderr)
		}
		call := lastCall(t, api)
		if call.Method != http.MethodPut || call.Path != apiPrefix+"/datastores/ds_1/rows/1/files/doc" || call.Body != test.body || call.Query != test.query {
			t.Errorf("%v: call = %+v, want body %q and query %q", test.args, call, test.body, test.query)
		}
		if got := header.Get("Content-Type"); got != test.kind {
			t.Errorf("%v: Content-Type = %q, want %q", test.args, got, test.kind)
		}
	}
}

// An update replaces both of a variable's fields, so the one left out is sent
// as it stands rather than emptied.
func TestVariableUpdateKeepsWhatWasLeftOut(t *testing.T) {
	list := jsonBody(http.StatusOK, `[{"id":"var_0","key":"OTHER","value":"x"},{"id":"var_1","key":"REGION","value":"jakarta"}]`)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"--value", "bandung"}, `{"key":"REGION","value":"bandung"}`},
		{[]string{"--value", ""}, `{"key":"REGION","value":""}`},
		{[]string{"--key", "CITY"}, `{"key":"CITY","value":"jakarta"}`},
		{[]string{"--staging-value", "test"}, `{"key":"REGION","value":"jakarta","stagingValue":"test"}`},
		{[]string{"--value", "bandung", "--staging-value", ""}, `{"key":"REGION","value":"bandung","stagingValue":""}`},
	} {
		api := newRecordingAPI(map[string]http.HandlerFunc{
			apiPrefix + "/variables": list, apiPrefix + "/variables/var_1": jsonBody(http.StatusOK, `{"id":"var_1"}`),
		})
		srv := stubAPI(t, api.routesFor(t))
		code, _, _, stderr := runCLI(t, Env{
			Args: append([]string{"variable", "update", "var_1", "--yes", "--url", srv.URL}, test.args...), Getenv: homeEnv(t.TempDir(), nil),
		})
		if call := lastCall(t, api); code != ExitOK || call.Method != http.MethodPut || call.Body != test.want {
			t.Errorf("%v: exit %d, sent %+v, want PUT %s (stderr=%q)", test.args, code, call, test.want, stderr)
		}
	}

	srv := stubAPI(t, map[string]http.HandlerFunc{apiPrefix + "/variables": list})
	code, _, _, _ := runCLI(t, Env{Args: []string{"variable", "update", "var_9", "--value", "a", "--yes", "--url", srv.URL}, Getenv: homeEnv(t.TempDir(), nil)})
	if code != ExitNotFound {
		t.Errorf("an unknown variable exits %d, want %d", code, ExitNotFound)
	}
}

// A consent-only verb still needs --yes, and with it a scoped token reaches the
// server, by the verb's name and by its operation id: the server is what lets
// that token do it.
func TestAConsentOnlyVerbLetsAScopedTokenThrough(t *testing.T) {
	want := guardedInvocations(t)
	checked := 0
	for _, verb := range registry() {
		if !verb.ConsentOnly {
			continue
		}
		checked++
		if !verb.Guarded {
			t.Errorf("%s is ConsentOnly and not Guarded, so nothing asks for the consent", verb.Path)
		}
		invocation := want[verb.Path]
		api := newRecordingAPI(map[string]http.HandlerFunc{
			apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithScopes), "/": jsonBody(http.StatusOK, `{"id":"x"}`),
		})
		srv := stubAPI(t, api.routesFor(t))
		args := append(append(strings.Fields(verb.Path), invocation.args...), "--yes", "--url", srv.URL, "--json")
		code, _, stdout, _ := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
		if code != ExitOK {
			t.Errorf("%s with a scoped token exits %d (stdout=%q)", verb.Path, code, stdout)

			continue
		}
		if call := lastCall(t, api); call.Method != invocation.method || call.Path != invocation.path {
			t.Errorf("%s sent %s %s, want %s %s", verb.Path, call.Method, call.Path, invocation.method, invocation.path)
		}
		if guard := apiGuardVerb(verb.Operation, verb); !guard.Guarded || !guard.ConsentOnly {
			t.Errorf("api %s guards as %+v, want the verb's own rule", verb.Operation, guard)
		}
	}
	if checked == 0 {
		t.Fatal("no verb is ConsentOnly; the test checks nothing")
	}
}

func TestMCPAnnotationsOfTheRemainingVerbs(t *testing.T) {
	for path, want := range map[string]verbEffect{
		"workflow run-draft":     {serverWrite: true},
		"workflow convert":       {readOnly: true},
		"workflow set-metadata":  {serverWrite: true, destructive: true, idempotent: true},
		"event publish":          {serverWrite: true},
		"tool list":              {readOnly: true},
		"tool call":              {serverWrite: true},
		"node schema":            {readOnly: true},
		"exec document":          {readOnly: true},
		"exec binary":            {destructive: true, idempotent: true},
		"datastore files upload": {serverWrite: true, destructive: true, idempotent: true},
		"datastore files clear":  {serverWrite: true, destructive: true, idempotent: true},
		"variable create":        {serverWrite: true, destructive: true},
	} {
		if got := effectOf(registryVerb(t, path)); got != want {
			t.Errorf("%s effect = %+v, want %+v", path, got, want)
		}
	}
}

// Over MCP the draft goes inline, and a file that is not text survives the
// JSON the protocol wraps it in.
func TestMCPRemainingToolsCarryDocumentsAndFiles(t *testing.T) {
	binary := "\x89PNG\x00\xff"
	srv, api := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/run-draft": jsonBody(http.StatusAccepted, `{"id":"exec_1"}`),
		apiPrefix + "/executions/exec_1/binary/bin_1": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = io.WriteString(w, binary)
		},
	})
	session := startMCPServe(t, srv.URL)
	session.initialize()

	started := session.call("workflow_run_draft", map[string]any{"workflow_id": "wf_1", "document": map[string]any{"id": "wf_1", "name": "Inline"}})
	if started.isError || lastCall(t, api).Body != `{"document":{"name":"Inline"}}` {
		t.Fatalf("workflow_run_draft = %q, sent %q", started.text, lastCall(t, api).Body)
	}

	file := session.call("exec_binary", map[string]any{"execution_id": "exec_1", "binary_id": "bin_1"})
	var answer struct {
		Data struct {
			Base64 []byte `json:"base64"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(file.text), &answer); err != nil || string(answer.Data.Base64) != binary {
		t.Errorf("exec_binary = %q (%v), want the bytes as base64", file.text, err)
	}
}
