package cli

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFlagsReachTheirParameter holds the flags that were added when every field
// of an operation got one (TestEveryFieldOfAnOperationHasAFlagOrAReason) to the
// request the API reads.
func TestFlagsReachTheirParameter(t *testing.T) {
	export := filepath.Join(t.TempDir(), "n8n.json")
	if err := os.WriteFile(export, []byte(`{"nodes":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	page := jsonBody(http.StatusOK, `{"items":[]}`)
	queued := jsonBody(http.StatusAccepted, `{"id":"exec_1","status":"queued"}`)

	for name, test := range map[string]struct {
		args   []string
		path   string
		answer http.HandlerFunc
		query  url.Values
		body   string
	}{
		"exec list --custom-data": {
			args: []string{"exec", "list", "--custom-data", "order=42", "--custom-data", "vip"}, path: "/executions", answer: page,
			query: url.Values{"customData": {"order=42", "vip"}},
		},
		"exec get --no-data": {
			args: []string{"exec", "get", "exec_1", "--no-data"}, path: "/executions/exec_1", answer: queued,
			query: url.Values{"data": {"false"}},
		},
		"exec get --max-data": {
			args: []string{"exec", "get", "exec_1", "--max-data", "2048"}, path: "/executions/exec_1", answer: queued,
			query: url.Values{"maxDataBytes": {"2048"}},
		},
		"workflow list --metadata": {
			args: []string{"workflow", "list", "--metadata", "folder=billing", "--metadata", "team"}, path: "/workflows", answer: page,
			query: url.Values{"metadata": {"folder=billing", "team"}},
		},
		"datastore export --system-columns": {
			args: []string{"datastore", "export", "ds_1", "--system-columns"}, path: "/datastores/ds_1/rows/export",
			answer: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("id\n")) },
			query:  url.Values{"includeSystemColumns": {"true"}},
		},
		"run to a node": {
			args: []string{"run", "wf_1", "--destination-node", "set", "--destination-mode", "exclusive", "--test"}, path: "/workflows/wf_1/run", answer: queued,
			body: `{"destinationNodeId":"set","destinationMode":"exclusive","test":true}`,
		},
		"run --test alone": {
			args: []string{"run", "wf_1", "--test"}, path: "/workflows/wf_1/run", answer: queued, body: `{"test":true}`,
		},
		"datastore create --columns": {
			args: []string{"datastore", "create", "orders", "--columns", `[{"name":"sku","type":"string"}]`, "--yes"}, path: "/datastores",
			answer: jsonBody(http.StatusCreated, `{"id":"ds_1"}`), body: `{"name":"orders","columns":[{"name":"sku","type":"string"}]}`,
		},
		"datastore create": {
			args: []string{"datastore", "create", "orders", "--yes"}, path: "/datastores",
			answer: jsonBody(http.StatusCreated, `{"id":"ds_1"}`), body: `{"name":"orders"}`,
		},
		"workflow import --name --workflow": {
			args: []string{"workflow", "import", "--file", export, "--name", "Orders", "--workflow", "12=wf_9", "--yes"}, path: "/workflows/import",
			answer: jsonBody(http.StatusCreated, `{"workflow":{"id":"wf_1","name":"Orders"}}`),
			body:   `{"format":"n8n","workflow":{"nodes":[]},"name":"Orders","workflowIds":{"12":"wf_9"}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{apiPrefix + test.path: test.answer})
			routes := api.routesFor(t)
			// A guarded verb asks who is calling first, which is not what is tested.
			routes[apiPrefix+"/auth/me"] = jsonBody(http.StatusOK, identityWithoutScopes)
			srv := stubAPI(t, routes)

			code, _, stdout, stderr := runCLI(t, Env{Args: append(test.args, "--url", srv.URL), Getenv: homeEnv(t.TempDir(), nil)})
			if code != ExitOK {
				t.Fatalf("exit = %d (stdout=%q stderr=%q)", code, stdout, stderr)
			}
			call := api.last(t)
			if call.Query != test.query.Encode() {
				t.Errorf("query = %q, want %q", call.Query, test.query.Encode())
			}
			if call.Body != test.body {
				t.Errorf("body = %s, want %s", call.Body, test.body)
			}
		})
	}
}

// TestFlagsThatContradictAreRefused covers the combinations the API could only
// answer with something the caller did not mean.
func TestFlagsThatContradictAreRefused(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "one.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args []string
		says string
	}{
		{[]string{"run", "wf_1", "--destination-mode", "exclusive"}, "--destination-node"},
		{[]string{"exec", "get", "exec_1", "--no-data", "--max-data", "10"}, "pass one of them"},
		{[]string{"exec", "get", "exec_1", "--max-data", "-1"}, "0 or more"},
		{[]string{"workflow", "import", "--dir", directory, "--name", "Orders", "--yes"}, "--name names one workflow"},
		{[]string{"datastore", "create", "orders", "--columns", `{"name":"sku"}`, "--yes"}, "JSON array"},
		{[]string{"node", "describe", "httpRequest", "--version", "newest"}, "typeVersion"},
	} {
		t.Run(strings.Join(test.args, " "), func(t *testing.T) {
			srv := stubAPI(t, map[string]http.HandlerFunc{
				apiPrefix + "/auth/me":    jsonBody(http.StatusOK, identityWithoutScopes),
				apiPrefix + "/node-types": jsonBody(http.StatusOK, `{"items":[{"type":"kilasflow.httpRequest","version":1}]}`),
			})
			code, _, _, stderr := runCLI(t, Env{Args: append(test.args, "--url", srv.URL), TTY: true, Getenv: homeEnv(t.TempDir(), nil)})
			if code != ExitUsage || !strings.Contains(stderr, test.says) {
				t.Errorf("exit = %d, stderr = %q; want exit %d and %q", code, stderr, ExitUsage, test.says)
			}
		})
	}
}

// TestNodeDescribeReadsTheVersionAsked: a saved node keeps the version it was
// made with, and its parameters are that version's.
func TestNodeDescribeReadsTheVersionAsked(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{apiPrefix + "/node-types": jsonBody(http.StatusOK,
		`{"items":[{"type":"kilasflow.set","version":1},{"type":"kilasflow.set","version":3.4},{"type":"kilasflow.set","version":2}]}`)})
	for version, want := range map[string]float64{"": 3.4, "1": 1, "2.0": 2, "3.4": 3.4} {
		args := []string{"node", "describe", "set", "--json", "--url", srv.URL}
		if version != "" {
			args = append(args, "--version", version)
		}
		code, _, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
		if code != ExitOK {
			t.Fatalf("--version %q: exit = %d (stderr=%q)", version, code, stderr)
		}
		data, _ := envelope(t, stdout)["data"].(map[string]any)
		if data["version"] != want {
			t.Errorf("--version %q described version %v, want %v", version, data["version"], want)
		}
	}

	code, _, stdout, _ := runCLI(t, Env{Args: []string{"node", "describe", "set", "--version", "9", "--json", "--url", srv.URL}, Getenv: homeEnv(t.TempDir(), nil)})
	if code != ExitNotFound || !strings.Contains(stdout, "only 1, 3.4, 2") {
		t.Errorf("an unknown version: exit = %d, stdout = %s; want exit %d and the versions there are", code, stdout, ExitNotFound)
	}
}
