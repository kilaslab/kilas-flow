package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// editedResource is what `workflow get` prints, edited in place: the document
// under latestVersion has a changed node list.
const editedResource = `{"id":"wf_1","name":"Orders","active":true,"latestVersion":{"id":"wfv_7","workflowId":"wf_1","revision":7,` +
	`"document":{"id":"wf_1","schemaVersion":1,"name":"Orders","nodes":[{"id":"n1"}],"connections":[],"settings":{},"tags":["a"]}}}`

const editedDocument = `{"schemaVersion":1,"name":"Orders","nodes":[{"id":"n1"}],"connections":[],"settings":{},"tags":["a"]}`

func writeFixture(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func sameJSON(t *testing.T, got, want string) {
	t.Helper()
	var left, right any
	if err := json.Unmarshal([]byte(got), &left); err != nil {
		t.Fatalf("%q is not JSON: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &right); err != nil {
		t.Fatalf("%q is not JSON: %v", want, err)
	}
	a, _ := json.Marshal(left)
	b, _ := json.Marshal(right)
	if string(a) != string(b) {
		t.Errorf("body = %s\nwant   %s", a, b)
	}
}

// Every shape the CLI prints a document in is one `workflow update` takes back,
// and a shape that says which revision it was read at holds the save to it.
func TestWorkflowUpdateTakesWhatGetPrinted(t *testing.T) {
	for name, test := range map[string]struct {
		file, ifMatch string
		flags         []string
	}{
		"the document alone":               {file: editedDocument},
		"a document with its id":           {file: strings.Replace(editedDocument, "{", `{"id":"wf_1",`, 1)},
		"the workflow":                     {file: editedResource, ifMatch: "wfv_7"},
		"the envelope":                     {file: `{"ok":true,"data":` + editedResource + `,"meta":{"operation":"get-workflow"}}`, ifMatch: "wfv_7"},
		"a revision":                       {file: `{"id":"wfv_3","workflowId":"wf_1","revision":3,"document":` + editedDocument + `}`, ifMatch: "wfv_3"},
		"an explicit base over the file's": {file: editedResource, ifMatch: "wfv_9", flags: []string{"--base-version", "wfv_9"}},
	} {
		t.Run(name, func(t *testing.T) {
			var ifMatch string
			api := newRecordingAPI(map[string]http.HandlerFunc{
				apiPrefix + "/workflows/wf_1": func(w http.ResponseWriter, r *http.Request) {
					ifMatch = r.Header.Get("If-Match")
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"id":"wf_1","name":"Orders","latestVersion":{"id":"wfv_8","revision":8}}`)
				},
			})
			srv := stubAPI(t, api.routesFor(t))

			args := append([]string{"workflow", "update", "wf_1", "--file", writeFixture(t, "wf.json", test.file), "--url", srv.URL, "--quiet"}, test.flags...)
			code, _, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil), TTY: true})
			if code != ExitOK {
				t.Fatalf("exit = %d (stdout=%q stderr=%q)", code, stdout, stderr)
			}
			if stdout != "wfv_8\n" {
				t.Errorf("--quiet printed %q, want the new revision", stdout)
			}
			call := api.last(t)
			if call.Method != http.MethodPut {
				t.Errorf("method = %s, want PUT", call.Method)
			}
			sameJSON(t, call.Body, editedDocument)
			if ifMatch != test.ifMatch {
				t.Errorf("If-Match = %q, want %q", ifMatch, test.ifMatch)
			}
		})
	}
}

func TestWorkflowUpdateRefusesAnEditItWouldLose(t *testing.T) {
	for name, test := range map[string]struct{ id, file, want string }{
		"another workflow's answer": {"wf_2", editedResource, "wf_1"},
	} {
		t.Run(name, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{})
			srv := stubAPI(t, api.routesFor(t))
			code, _, stdout, _ := runCLI(t, Env{
				Args:   []string{"workflow", "update", test.id, "--file", writeFixture(t, "wf.json", test.file), "--url", srv.URL, "--json"},
				Getenv: homeEnv(t.TempDir(), nil),
			})
			if code != ExitUsage || !strings.Contains(stdout, test.want) {
				t.Errorf("exit = %d stdout = %q, want a usage error naming %q", code, stdout, test.want)
			}
			if len(api.calls) != 0 {
				t.Errorf("the refused edit was sent: %+v", api.calls)
			}
		})
	}
}

func TestWorkflowUpdateReportsAStaleEditAsAConflict(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"title":"Conflict","status":409,"detail":"This workflow changed since you loaded it"}`)
		},
	})
	code, _, stdout, _ := runCLI(t, Env{
		Args:   []string{"workflow", "update", "wf_1", "--file", writeFixture(t, "wf.json", editedResource), "--url", srv.URL, "--json"},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitConflict || envelopeFailure(envelope(t, stdout)) != "conflict" {
		t.Errorf("exit = %d stdout = %q, want a conflict", code, stdout)
	}
}

func TestWorkflowUpdateOverMCPTakesTheResourceInline(t *testing.T) {
	srv, api := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1": jsonBody(http.StatusOK, `{"id":"wf_1","latestVersion":{"id":"wfv_8"}}`),
	})
	session := startMCPServe(t, srv.URL)
	session.initialize()
	var resource map[string]any
	if err := json.Unmarshal([]byte(editedResource), &resource); err != nil {
		t.Fatal(err)
	}
	answer := session.call("workflow_update", map[string]any{"workflow_id": "wf_1", "document": resource})
	if answer.isError {
		t.Fatalf("workflow_update failed: %q", answer.text)
	}
	sameJSON(t, api.last(t).Body, editedDocument)
}

func TestWorkflowRestoreAndPublishPostToTheRevision(t *testing.T) {
	for action, quiet := range map[string]string{"restore": "wfv_9\n", "publish": "wf_1\n"} {
		t.Run(action, func(t *testing.T) {
			path := apiPrefix + "/workflows/wf_1/versions/wfv_3/" + action
			for _, reason := range []string{"", "bad mapping"} {
				api := newRecordingAPI(map[string]http.HandlerFunc{
					path: jsonBody(http.StatusOK, `{"id":"wf_1","latestVersion":{"id":"wfv_9"}}`),
				})
				routes := api.routesFor(t)
				routes[apiPrefix+"/auth/me"] = jsonBody(http.StatusOK, identityWithoutScopes)
				srv := stubAPI(t, routes)
				args := []string{"workflow", action, "wf_1", "wfv_3", "--url", srv.URL, "--token", "k", "--quiet"}
				if action == "publish" {
					args = append(args, "--yes")
				}
				want := ""
				if reason != "" {
					args = append(args, "--reason", reason)
					want = `{"reason":"bad mapping"}`
				}
				code, _, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil), TTY: true})
				if code != ExitOK || stdout != quiet {
					t.Fatalf("exit = %d stdout = %q, want %q (stderr=%q)", code, stdout, quiet, stderr)
				}
				if call := api.last(t); call.Method != http.MethodPost || call.Body != want {
					t.Errorf("call = %+v, want POST with body %q", call, want)
				}
			}
		})
	}
}

func TestWorkflowWebhooksListsAddresses(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1/webhooks": jsonBody(http.StatusOK, `[{"nodeId":"hook","method":"POST","path":"/x","url":"https://flow.example/webhook/abc"}]`),
	})
	srv := stubAPI(t, api.routesFor(t))
	code, _, stdout, stderr := runCLI(t, Env{
		Args: []string{"workflow", "webhooks", "wf_1", "--url", srv.URL, "--quiet"}, Getenv: homeEnv(t.TempDir(), nil), TTY: true,
	})
	if code != ExitOK || stdout != "https://flow.example/webhook/abc\n" {
		t.Fatalf("exit = %d stdout = %q stderr = %q", code, stdout, stderr)
	}
}

func TestRunSendsAnIdempotencyKeyOnlyWhenGiven(t *testing.T) {
	for _, key := range []string{"", "order-42"} {
		var sent []string
		srv := stubAPI(t, map[string]http.HandlerFunc{
			apiPrefix + "/workflows/wf_1/run": func(w http.ResponseWriter, r *http.Request) {
				sent = r.Header.Values("Idempotency-Key")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"id":"ex_1","status":"queued"}`)
			},
		})
		args := []string{"run", "wf_1", "--url", srv.URL, "--json"}
		if key != "" {
			args = append(args, "--idempotency-key", key)
		}
		if code, _, stdout, _ := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)}); code != ExitOK {
			t.Fatalf("exit = %d (stdout=%q)", code, stdout)
		}
		if got := strings.Join(sent, ","); got != key {
			t.Errorf("Idempotency-Key = %q, want %q", got, key)
		}
	}
}

// The editor saves by itself while somebody types, so an activation can say
// which revision it means, and so can an agent's save.
func TestAnActivationNamesTheRevisionItMeans(t *testing.T) {
	var ifMatch string
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/workflows/wf_1/activate": func(w http.ResponseWriter, r *http.Request) {
			ifMatch = r.Header.Get("If-Match")
			jsonBody(http.StatusOK, `{"id":"wf_1","active":true}`)(w, r)
		},
	})
	run := func(args ...string) (int, string) {
		code, _, _, stderr := runCLI(t, Env{Args: append([]string{"workflow", "activate", "--yes", "--url", srv.URL}, args...), Getenv: homeEnv(t.TempDir(), nil), TTY: true})

		return code, stderr
	}

	if code, stderr := run("wf_1", "--base-version", "wfv_7"); code != ExitOK || ifMatch != "wfv_7" {
		t.Errorf("exit = %d, If-Match = %q (stderr=%q), want wfv_7 sent", code, ifMatch, stderr)
	}
	if code, stderr := run("wf_1"); code != ExitOK || ifMatch != "" {
		t.Errorf("exit = %d, If-Match = %q (stderr=%q), want none sent", code, ifMatch, stderr)
	}
	for _, args := range [][]string{{"--all", "--base-version", "wfv_7"}, {"wf_1", "--base-version", ""}} {
		if code, _ := run(args...); code != ExitUsage {
			t.Errorf("%v: exit = %d, want %d", args, code, ExitUsage)
		}
	}

	set := agentSet(t)
	for _, name := range []string{"workflow_update", "workflow_activate"} {
		required, _ := set.byName[name].schema["required"].([]string)
		if !slices.Contains(required, "base_version") {
			t.Errorf("%s does not ask an agent for base_version", name)
		}
		// A client that read the tools of an older server sends none.
		call, err := set.byName[name].argv(map[string]any{"workflow_id": "wf_1", "document": map[string]any{}}, nil)
		if name == "workflow_activate" {
			call, err = set.byName[name].argv(map[string]any{"workflow_id": "wf_1", "confirm": true}, nil)
		}
		if err != nil || slices.Contains(call.argv, "--base-version") {
			t.Errorf("%s without base_version = %v (%v), want it accepted as before", name, call.argv, err)
		}
	}
}
