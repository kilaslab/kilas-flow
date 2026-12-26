package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A flag that narrows what a command does is refused when it was given but holds
// nothing: an unset shell variable must not turn "these rows" into "every row",
// or a key for one workflow into a key for all of them.
func TestABlankNarrowingFlagIsRefusedBeforeAnythingIsSent(t *testing.T) {
	api := newRecordingAPI(nil)
	srv := stubAPI(t, api.routesFor(t))
	for _, args := range [][]string{
		{"datastore", "rows", "ds_1", "--filter", ""},
		{"datastore", "rows", "count", "ds_1", "--filter", " "},
		{"datastore", "rows", "update", "ds_1", "--where", "id=1", "--values", `{"a":1}`, "--if-updated-at", ""},
		{"datastore", "rows", "insert", "ds_1", "--values", `{"a":1}`, "--idempotency-key", ""},
		{"run", "wf_1", "--idempotency-key", ""},
		{"run", "wf_1", "--trigger", ""},
		{"run", "wf_1", "--revision", ""},
		{"exec", "list", "--workflow", ""},
		{"schedule", "create", "wf_1", "--cron", "0 9 * * *", "--active", "", "--yes"},
		{"api-key", "create", "--label", "x", "--scope", "workflow:run", "--workflow", "", "--yes"},
		{"api-key", "create", "--label", "x", "--expires-at", " ", "--yes"},
	} {
		code, _, stdout, _ := runCLI(t, Env{
			Args: append(args, "--url", srv.URL, "--json"), Getenv: homeEnv(t.TempDir(), nil),
		})
		if code != ExitUsage || !strings.Contains(stdout, "was given but is empty") {
			t.Errorf("%v: exit %d, %q; want a usage error about the empty flag", args, code, stdout)
		}
	}
	if len(api.calls) != 0 {
		t.Errorf("a refused command reached the API: %+v", api.calls)
	}
}

// Every name in NotBlank is a flag of its verb, or the check guards nothing.
func TestNotBlankNamesFlagsTheVerbHas(t *testing.T) {
	for _, verb := range registry() {
		for _, name := range verb.NotBlank {
			if !verbFlagNames(verb)[name] {
				t.Errorf("verb %q lists --%s in NotBlank and does not register it", verb.Path, name)
			}
		}
	}
}

// Groups that hold no condition at any depth narrow nothing.
func TestAFilterWithoutAConditionIsRefused(t *testing.T) {
	for filter, want := range map[string]bool{
		`{"type":"and","filters":[],"groups":[{"type":"and","filters":[]}]}`:                                    false,
		`{"type":"and","groups":[{"type":"or","groups":[{"type":"and","filters":[]}]}]}`:                        false,
		`{"type":"and","filters":[],"groups":[{"type":"and","filters":[{"columnName":"a","condition":"eq"}]}]}`: true,
	} {
		_, err := (&rowFilterFlags{filter: filter}).render()
		if (err == nil) != want {
			t.Errorf("render(%s) error = %v, want accepted = %v", filter, err, want)
		}
	}
}

func TestMCPAnEmptyListDoesNotWidenAKey(t *testing.T) {
	srv, api := mcpStub(t, map[string]http.HandlerFunc{})
	session := startMCPServe(t, srv.URL)
	session.initialize()
	for tool, arguments := range map[string]map[string]any{
		"api_key_create":       {"label": "x", "scope": []any{}, "confirm": true},
		"endpoint_keys_create": {"name": "x", "endpoint": []any{}, "confirm": true},
		"datastore_rows":       {"datastore_id": "ds_1", "where": []any{}},
	} {
		answer := session.request("tools/call", map[string]any{"name": tool, "arguments": arguments})
		if answer["error"] == nil {
			t.Errorf("%s with an empty list was accepted: %v", tool, answer)
		}
	}
	if len(api.calls) != 0 {
		t.Errorf("a refused call reached the API: %+v", api.calls)
	}
}

// Over MCP a long number keeps its digits, and JSON a tool takes as text may be
// sent as the object it is.
func TestMCPKeepsNumbersAndTakesObjects(t *testing.T) {
	srv, api := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/datastores/ds_1/rows/import": jsonBody(http.StatusOK, `{"inserted":1}`),
		apiPrefix + "/datastores/ds_1/rows":        jsonBody(http.StatusCreated, `{"id":7}`),
	})
	session := startMCPServe(t, srv.URL)
	session.initialize()

	const long = "12345678901234567.89"
	row := map[string]any{"amount": json.Number(long)}
	if answer := session.call("datastore_rows_import", map[string]any{"datastore_id": "ds_1", "document": []any{row}}); answer.isError {
		t.Fatalf("import failed: %s", answer.text)
	}
	if answer := session.call("datastore_rows_insert", map[string]any{"datastore_id": "ds_1", "values": row}); answer.isError {
		t.Fatalf("insert failed: %s", answer.text)
	}
	if len(api.calls) != 2 {
		t.Fatalf("calls = %+v, want two", api.calls)
	}
	for _, call := range api.calls {
		if !strings.Contains(call.Body, long) {
			t.Errorf("%s sent %s, want %s kept", call.Path, call.Body, long)
		}
	}
}

// Raw bytes do not survive a tool result, so `-` answers the envelope there.
func TestMCPAFileIsNeverStreamedRaw(t *testing.T) {
	srv, _ := mcpStub(t, map[string]http.HandlerFunc{
		apiPrefix + "/datastores/ds_1/rows/1/files/scan": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte{0xff, 0x00, 0xfe})
		},
	})
	session := startMCPServe(t, srv.URL)
	session.initialize()
	answer := session.call("datastore_files_download", map[string]any{
		"datastore_id": "ds_1", "row_id": "1", "column_name": "scan", "out": "-",
	})
	if data, _ := envelope(t, answer.text)["data"].(map[string]any); data["base64"] != "/wD+" {
		t.Errorf("answer = %s, want the bytes as base64", answer.text)
	}
}

// The escape hatch reaches the same files, so it keeps the same promise.
func TestMCPTheAPIToolNeverStreamsRaw(t *testing.T) {
	srv, _ := mcpStub(t, map[string]http.HandlerFunc{
		operationsPath: jsonBody(http.StatusOK, servedDocument([3]string{http.MethodGet, "/api/v1/file", "download-datastore-file"})),
		apiPrefix + "/file": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte{0xff, 0x00, 0xfe})
		},
	})
	session := startMCPServe(t, srv.URL)
	session.initialize()
	answer := session.call("api", map[string]any{"operation_id": "download-datastore-file", "out": "-"})
	if data, _ := envelope(t, answer.text)["data"].(map[string]any); data["raw"] != "/wD+" {
		t.Errorf("answer = %s, want the bytes as base64", answer.text)
	}
}

func TestPasswordBodiesAreRecognised(t *testing.T) {
	for path, want := range map[string]bool{
		apiPrefix + "/tenants/acme/users":                true,
		apiPrefix + "/tenants/acme/users?x=1":            true,
		apiPrefix + "/tenants/acme/users/usr_1/password": true,
		apiPrefix + "/auth/login":                        true,
		apiPrefix + "/tenants/acme":                      false,
		apiPrefix + "/workflows":                         false,
	} {
		if got := carriesPassword(path); got != want {
			t.Errorf("carriesPassword(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestAWorkflowRenameInTheDocumentIsSaved(t *testing.T) {
	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/workflows/wf_1": jsonBody(http.StatusOK, `{"id":"wf_1","latestVersion":{"id":"wfv_2"}}`),
	})
	srv := stubAPI(t, api.routesFor(t))
	file := writeFixture(t, "wf.json", `{"id":"wf_1","name":"old","latestVersion":{"id":"wfv_1","workflowId":"wf_1","document":{"name":"new","nodes":[]}}}`)
	code, _, stdout, stderr := runCLI(t, Env{
		Args: []string{"workflow", "update", "wf_1", "--file", file, "--url", srv.URL, "--json"}, Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK || !strings.Contains(stderr, "the document's name is the one used") {
		t.Fatalf("exit = %d, stdout=%q stderr=%q; want a save with a warning", code, stdout, stderr)
	}
	if body := api.last(t).Body; !strings.Contains(body, `"new"`) || strings.Contains(body, `"old"`) {
		t.Errorf("sent %s, want the document's own name", body)
	}
}

// Redaction goes by key name, so a misspelt key would print the password.
func TestVerboseNeverPrintsAPasswordDocument(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/tenants/acme/users/usr_1/password": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"title":"Unprocessable Entity","status":422}`)
		},
	})
	file := writeFixture(t, "pw.json", `{"pasword":"hunter2-secret"}`)
	_, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"tenant", "users", "set-password", "acme", "usr_1", "--file", file, "--yes", "--verbose", "--url", srv.URL},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if strings.Contains(stdout+stderr, "hunter2-secret") {
		t.Errorf("the password was printed: %q %q", stdout, stderr)
	}
}

func TestANotFoundPointsAtTheNearestListing(t *testing.T) {
	for path, want := range map[string]string{
		"endpoint keys delete": "`kilasflow endpoint keys list`",
		"schedule create":      "`kilasflow workflow list`",
		"tenant users disable": "`kilasflow tenant users <tenant id>`",
		"workflow get":         "`kilasflow workflow list`",
	} {
		if next := nextAction(&ExitError{ErrCode: "not_found"}, registryVerb(t, path)); !strings.Contains(next, want) {
			t.Errorf("%s: %q, want it to name %s", path, next, want)
		}
	}
}
