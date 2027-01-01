package cli

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// runWithVerbs drives run() against an explicit verb list, the way runCLI drives
// Run against the binary's own registry. The guard's tests use it for a fixture
// registered inside the test, so the --yes contract can be driven without
// naming a verb in the real tree.
func runWithVerbs(t *testing.T, verbs []Verb, env Env) (code int, handled bool, stdout, stderr string) {
	t.Helper()

	var out, errOut bytes.Buffer
	env.Stdout, env.Stderr = &out, &errOut
	if env.Getenv == nil {
		env.Getenv = func(string) string { return "" }
	}
	if env.Version == "" {
		env.Version = "0.0.0-test"
	}
	if env.Stdin == nil {
		env.Stdin = strings.NewReader("")
	}

	code, handled = run(verbs, env)

	return code, handled, out.String(), errOut.String()
}

// guardedFixture is the verb the guard's tests refuse: it publishes a public
// endpoint, which is what the refusal sentence has to say.
//
// It is registered by the test rather than taken from the tree so the refusal
// can be driven against a verb that does nothing, but it is guarded, so the run
// that passes --yes still reads the caller's identity first: the cases below
// serve a tenant-wide key for exactly that reason.
func guardedFixture(ran *bool) Verb {
	return Verb{
		Path:    "fixture destroy",
		Summary: "a guarded verb registered by the guard's own test",
		Guarded: true,
		Refusal: "publishes a public endpoint",
		Run: func(ctx *Context, _ []string) error {
			*ran = true
			ctx.Data = map[string]any{"destroyed": true}
			ctx.Primary = "fixture-ran"

			return nil
		},
	}
}

// TestGuardedVerbRequiresYes proves the whole refusal contract: the exit code,
// the error code, the message, and that nothing but the literal flag implies
// consent.
func TestGuardedVerbRequiresYes(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
	})

	cases := []struct {
		name       string
		args       []string
		tty        bool
		wantJSON   bool
		wantRefuse bool
	}{
		{name: "no confirmation", args: []string{"fixture", "destroy"}, tty: true, wantRefuse: true},
		{name: "--json alone", args: []string{"fixture", "destroy", "--json"}, tty: true, wantJSON: true, wantRefuse: true},
		{name: "--quiet alone", args: []string{"fixture", "destroy", "--quiet"}, tty: true, wantRefuse: true},
		{name: "stdout is not a terminal", args: []string{"fixture", "destroy"}, tty: false, wantJSON: true, wantRefuse: true},
		{name: "--json and stdout is not a terminal", args: []string{"fixture", "destroy", "--json"}, tty: false, wantJSON: true, wantRefuse: true},
		{name: "--yes confirms it", args: []string{"fixture", "destroy", "--yes"}, tty: true},
		{name: "--yes in JSON mode runs it", args: []string{"fixture", "destroy", "--yes", "--json"}, tty: true, wantJSON: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ran bool
			verbs := append(registry(), guardedFixture(&ran))

			args := append(append([]string{}, tc.args...), "--url", srv.URL)

			code, handled, stdout, stderr := runWithVerbs(t, verbs, Env{Args: args, TTY: tc.tty})
			if !handled {
				t.Fatalf("the guarded verb fell through to the server path (stdout=%q stderr=%q)", stdout, stderr)
			}

			if !tc.wantRefuse {
				if code != ExitOK {
					t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
				}
				if !ran {
					t.Fatal("the verb did not run even though --yes was passed")
				}

				return
			}

			if code != ExitRefused {
				t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitRefused, stdout, stderr)
			}
			if ran {
				t.Fatal("the guarded verb ran without --yes")
			}

			if tc.wantJSON {
				doc := envelope(t, stdout)
				failure := envelopeFailure(doc)
				if doc["ok"] != false {
					t.Fatalf("ok = %v, want false", doc["ok"])
				}
				if failure != confirmationCode {
					t.Fatalf("error.code = %q, want %q", failure, confirmationCode)
				}
				message, _ := doc["error"].(map[string]any)["message"].(string)
				if !strings.Contains(message, "publishes a public endpoint") {
					t.Errorf("error.message %q does not name what the verb does", message)
				}
				if !strings.Contains(message, "--yes") {
					t.Errorf("error.message %q does not say how to confirm", message)
				}

				return
			}

			// Without --json and on a terminal the refusal is a stderr line, so
			// it must say the same thing there.
			if !strings.Contains(stderr, "publishes a public endpoint") || !strings.Contains(stderr, "--yes") {
				t.Fatalf("stderr = %q, want the refusal and the way to confirm", stderr)
			}
			if stdout != "" {
				t.Fatalf("stdout = %q, want nothing", stdout)
			}
		})
	}
}

// TestUnguardedVerbIgnoresYes: an agent may always pass --yes, so a verb with
// nothing to confirm must run and must not report anything about confirmation.
func TestUnguardedVerbIgnoresYes(t *testing.T) {
	var ran bool
	verbs := append(registry(), Verb{
		Path:    "fixture read",
		Summary: "an unguarded verb registered by the guard's own test",
		Run: func(ctx *Context, _ []string) error {
			ran = true
			ctx.Primary = "fixture-read"

			return nil
		},
	})

	code, _, stdout, stderr := runWithVerbs(t, verbs, Env{
		Args: []string{"fixture", "read", "--yes", "--json"},
		TTY:  true,
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}
	if !ran {
		t.Fatal("--yes suppressed an unguarded verb")
	}

	if doc := envelope(t, stdout); doc["ok"] != true {
		t.Fatalf("ok = %v, want true", doc["ok"])
	}
}

// TestConfirmationCodeIsDistinctFromScopeDenied drives all three refusals
// through the CLI and asserts what the contract promises: one exit code, three
// error codes, so an agent can tell "I cannot do this" from "I was not
// confirmed" from "I am not authenticated".
func TestConfirmationCodeIsDistinctFromScopeDenied(t *testing.T) {
	envelopes := map[string]string{}

	var ran bool
	guarded := append(registry(), guardedFixture(&ran))
	code, _, stdout, stderr := runWithVerbs(t, guarded, Env{
		Args: []string{"fixture", "destroy", "--json"},
		TTY:  true,
	})
	if code != ExitRefused {
		t.Fatalf("the guard refusal exited %d, want %d (stderr=%q)", code, ExitRefused, stderr)
	}
	envelopes["guard"] = envelopeFailure(envelope(t, stdout))

	for name, status := range map[string]int{"scope_denied": http.StatusForbidden, "unauthenticated": http.StatusUnauthorized} {
		srv := stubAPI(t, map[string]http.HandlerFunc{
			apiPrefix + "/health": problemBody(status, `{"title":"refused","status":`+strconv.Itoa(status)+`}`),
		})
		code, _, stdout, stderr := runCLI(t, Env{
			Args:   []string{"health", "--url", srv.URL, "--json"},
			Getenv: homeEnv(t.TempDir(), nil),
		})
		if code != ExitRefused {
			t.Fatalf("%s exited %d, want %d (stderr=%q)", name, code, ExitRefused, stderr)
		}
		envelopes[name] = envelopeFailure(envelope(t, stdout))
	}

	if envelopes["guard"] != confirmationCode {
		t.Errorf("the guard refusal reported %q, want %q", envelopes["guard"], confirmationCode)
	}

	seen := map[string]string{}
	for source, failure := range envelopes {
		if other, duplicate := seen[failure]; duplicate {
			t.Errorf("%s and %s both report %q; the three refusals must be distinguishable", source, other, failure)
		}
		seen[failure] = source
	}
	if len(seen) != 3 {
		t.Fatalf("the three refusals report %d distinct codes, want 3: %v", len(seen), envelopes)
	}
}

// guardedInvocation is how a test drives one real guarded verb: the operation
// its metadata must name, the arguments that follow the verb's own words, and
// the request the verb makes once both gates let it through.
type guardedInvocation struct {
	operation string
	args      []string
	method    string
	path      string
}

// guardedInvocations is the design's §4.2 guarded set — every operation whose
// verb exists today — written out rather than derived from the registry, because
// it is what checks the registry: a verb that gained Guarded, lost the mark, or
// was registered with the wrong operation fails against this table. It is also
// the table the three gate tests below drive, so every guarded verb is proven
// against a real socket rather than one of them standing in for the rest.
//
// The guarded verbs that change this machine instead of driving an operation are
// in localGuardedVerbs: there is no request to prove anything about.
func guardedInvocations(t *testing.T) map[string]guardedInvocation {
	t.Helper()

	document := filepath.Join(t.TempDir(), "credential.json")
	if err := os.WriteFile(document, []byte(`{"name":"SMTP","type":"smtp","fields":{}}`), 0o600); err != nil {
		t.Fatalf("could not write the credential document: %v", err)
	}

	n8nDocument := filepath.Join(t.TempDir(), "n8n.json")
	if err := os.WriteFile(n8nDocument, []byte(`{"name":"Imported","nodes":[],"connections":{}}`), 0o600); err != nil {
		t.Fatalf("could not write the n8n document: %v", err)
	}

	n8nCredentials := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(n8nCredentials, []byte(`[{"name":"One","type":"httpBearerAuth","data":{"token":"t"}}]`), 0o600); err != nil {
		t.Fatalf("could not write the credentials export: %v", err)
	}

	return map[string]guardedInvocation{
		"workflow activate": {
			operation: "activate-workflow", args: []string{"wf_1"},
			method: http.MethodPost, path: apiPrefix + "/workflows/wf_1/activate",
		},
		"workflow import": {
			operation: "import-workflow", args: []string{"--file", n8nDocument},
			method: http.MethodPost, path: apiPrefix + "/workflows/import",
		},
		"workflow import-all": {
			operation: "import-workflows", args: []string{"--file", n8nDocument},
			method: http.MethodPost, path: apiPrefix + "/workflows/import-all",
		},
		"workflow deactivate": {
			operation: "deactivate-workflow", args: []string{"wf_1"},
			method: http.MethodPost, path: apiPrefix + "/workflows/wf_1/deactivate",
		},
		"workflow delete": {
			operation: "delete-workflow", args: []string{"wf_1"},
			method: http.MethodDelete, path: apiPrefix + "/workflows/wf_1",
		},
		"exec delete": {
			operation: "delete-execution", args: []string{"exec_1"},
			method: http.MethodDelete, path: apiPrefix + "/executions/exec_1",
		},
		"credential create": {
			operation: "create-credential", args: []string{"--file", document},
			method: http.MethodPost, path: apiPrefix + "/credentials",
		},
		"credential import-n8n": {
			operation: "create-credential", args: []string{"--file", n8nCredentials},
			method: http.MethodPost, path: apiPrefix + "/credentials",
		},
		"credential update": {
			operation: "update-credential", args: []string{"cred_1", "--file", document},
			method: http.MethodPut, path: apiPrefix + "/credentials/cred_1",
		},
		"credential delete": {
			operation: "delete-credential", args: []string{"cred_1"},
			method: http.MethodDelete, path: apiPrefix + "/credentials/cred_1",
		},
		"datastore create": {
			operation: "create-datastore", args: []string{"orders"},
			method: http.MethodPost, path: apiPrefix + "/datastores",
		},
		"datastore rename": {
			operation: "rename-datastore", args: []string{"ds_1", "orders-2026"},
			method: http.MethodPut, path: apiPrefix + "/datastores/ds_1",
		},
		"datastore delete": {
			operation: "delete-datastore", args: []string{"ds_1"},
			method: http.MethodDelete, path: apiPrefix + "/datastores/ds_1",
		},
		"datastore clear": {
			operation: "clear-datastore", args: []string{"ds_1"},
			method: http.MethodPost, path: apiPrefix + "/datastores/ds_1/clear",
		},
		"datastore columns add": {
			operation: "add-datastore-column", args: []string{"ds_1", "note", "--type", "string"},
			method: http.MethodPost, path: apiPrefix + "/datastores/ds_1/columns",
		},
		"datastore columns rename": {
			operation: "rename-datastore-column", args: []string{"ds_1", "note", "memo"},
			method: http.MethodPut, path: apiPrefix + "/datastores/ds_1/columns/note",
		},
		"datastore columns drop": {
			operation: "delete-datastore-column", args: []string{"ds_1", "note"},
			method: http.MethodDelete, path: apiPrefix + "/datastores/ds_1/columns/note",
		},
		"workflow publish": {
			operation: "publish-workflow-version", args: []string{"wf_1", "wfv_1"},
			method: http.MethodPost, path: apiPrefix + "/workflows/wf_1/versions/wfv_1/publish",
		},
		"workflow staging set": {
			operation: "stage-workflow", args: []string{"wf_1", "--credential", "cred_1=cred_2"},
			method: http.MethodPut, path: apiPrefix + "/workflows/wf_1/staging",
		},
		"workflow staging stop": {
			operation: "unstage-workflow", args: []string{"wf_1"},
			method: http.MethodDelete, path: apiPrefix + "/workflows/wf_1/staging",
		},
		"workflow staging promote": {
			operation: "promote-workflow-staging", args: []string{"wf_1"},
			method: http.MethodPost, path: apiPrefix + "/workflows/wf_1/staging/promote",
		},
		"workflow rollback": {
			operation: "rollback-workflow", args: []string{"wf_1"},
			method: http.MethodPost, path: apiPrefix + "/workflows/wf_1/rollback",
		},
		"datastore rows delete": {
			operation: "delete-datastore-rows", args: []string{"ds_1", "--where", "id=1"},
			method: http.MethodDelete, path: apiPrefix + "/datastores/ds_1/rows",
		},
		"schedule create": {
			operation: "create-schedule", args: []string{"wf_1", "--cron", "0 9 * * *"},
			method: http.MethodPost, path: apiPrefix + "/schedules",
		},
		"schedule update": {
			operation: "update-schedule", args: []string{"sch_1", "--cron", "0 9 * * *", "--active", "true"},
			method: http.MethodPut, path: apiPrefix + "/schedules/sch_1",
		},
		"schedule delete": {
			operation: "delete-schedule", args: []string{"sch_1"},
			method: http.MethodDelete, path: apiPrefix + "/schedules/sch_1",
		},
		"datastore columns unique": {
			operation: "set-datastore-column-unique", args: []string{"ds_1", "note", "--unique", "true"},
			method: http.MethodPut, path: apiPrefix + "/datastores/ds_1/columns/note/unique",
		},
		"datastore files clear": {
			operation: "clear-datastore-file", args: []string{"ds_1", "7", "invoice"},
			method: http.MethodDelete, path: apiPrefix + "/datastores/ds_1/rows/7/files/invoice",
		},
		"variable create": {
			operation: "create-variable", args: []string{"REGION", "--value", "jakarta"},
			method: http.MethodPost, path: apiPrefix + "/variables",
		},
		"variable update": {
			operation: "update-variable", args: []string{"var_1", "--key", "REGION", "--value", "bandung"},
			method: http.MethodPut, path: apiPrefix + "/variables/var_1",
		},
		"variable delete": {
			operation: "delete-variable", args: []string{"var_1"},
			method: http.MethodDelete, path: apiPrefix + "/variables/var_1",
		},
		"tenant create": {
			operation: "create-tenant", args: []string{"globex"},
			method: http.MethodPost, path: apiPrefix + "/tenants",
		},
		"tenant update": {
			operation: "update-tenant", args: []string{"acme", "--settings", `{"limits":null}`},
			method: http.MethodPatch, path: apiPrefix + "/tenants/acme",
		},
		"tenant create-key": {
			operation: "create-tenant-api-key", args: []string{"acme", "--label", "backend"},
			method: http.MethodPost, path: apiPrefix + "/tenants/acme/api-keys",
		},
		"tenant users create": {
			operation: "create-tenant-user", args: []string{"acme", "--file", document},
			method: http.MethodPost, path: apiPrefix + "/tenants/acme/users",
		},
		"tenant users disable": {
			operation: "disable-tenant-user", args: []string{"acme", "usr_1"},
			method: http.MethodPost, path: apiPrefix + "/tenants/acme/users/usr_1/disable",
		},
		"tenant users enable": {
			operation: "enable-tenant-user", args: []string{"acme", "usr_1"},
			method: http.MethodPost, path: apiPrefix + "/tenants/acme/users/usr_1/enable",
		},
		"tenant users set-password": {
			operation: "set-tenant-user-password", args: []string{"acme", "usr_1", "--file", document},
			method: http.MethodPost, path: apiPrefix + "/tenants/acme/users/usr_1/password",
		},
		"api-key create": {
			operation: "create-api-key", args: []string{"--label", "agent"},
			method: http.MethodPost, path: apiPrefix + "/api-keys",
		},
		"api-key revoke": {
			operation: "revoke-api-key", args: []string{"key_9"},
			method: http.MethodDelete, path: apiPrefix + "/api-keys/key_9",
		},
		"endpoint keys create": {
			operation: "create-endpoint-key", args: []string{"--name", "partner"},
			method: http.MethodPost, path: apiPrefix + "/endpoint-keys",
		},
		"endpoint keys delete": {
			operation: "delete-endpoint-key", args: []string{"ek_1"},
			method: http.MethodDelete, path: apiPrefix + "/endpoint-keys/ek_1",
		},
		"endpoint host set": {
			operation: "set-endpoint-host", args: []string{"api.acme.com"},
			method: http.MethodPut, path: apiPrefix + "/endpoints/host",
		},
		"tenant hosts remove": {
			operation: "remove-endpoint-host", args: []string{"api.acme.com"},
			method: http.MethodDelete, path: apiPrefix + "/endpoint-hosts/api.acme.com",
		},
		"endpoint host clear": {
			operation: "delete-endpoint-host",
			method:    http.MethodDelete, path: apiPrefix + "/endpoints/host",
		},
		"embed create-session": {
			operation: "create-embed-session", args: []string{"--file", document},
			method: http.MethodPost, path: apiPrefix + "/embed-sessions",
		},
		"tenant delete": {
			operation: "delete-tenant", args: []string{"acme"},
			method: http.MethodDelete, path: apiPrefix + "/tenants/acme",
		},
	}
}

// localGuardedVerbs are guarded and call no server. verbs_pack_install_test.go
// drives them.
var localGuardedVerbs = map[string]bool{"pack install": true, "pack uninstall": true}

// guardedRegistryVerbs returns the guarded verbs the binary actually registers,
// and fails when the set is not the one the test table describes.
func guardedRegistryVerbs(t *testing.T, want map[string]guardedInvocation) map[string]Verb {
	t.Helper()

	guarded := map[string]Verb{}
	for _, verb := range registry() {
		if verb.Local != localGuardedVerbs[verb.Path] {
			t.Errorf("verb %q Local = %v: a local verb skips the authority gate, so the list is spelled out here", verb.Path, verb.Local)
		}
		if !verb.Guarded {
			continue
		}
		if localGuardedVerbs[verb.Path] {
			if !verb.Local || verb.Operation != "" || verb.Refusal == "" {
				t.Errorf("local guarded verb %q: Local = %v, operation %q, refusal %q; want true, none and a sentence", verb.Path, verb.Local, verb.Operation, verb.Refusal)
			}

			continue
		}
		guarded[verb.Path] = verb
		if _, expected := want[verb.Path]; !expected {
			t.Errorf("verb %q is marked guarded but is not in the design's guarded set", verb.Path)
		}
	}
	for path := range want {
		if _, present := guarded[path]; !present {
			t.Errorf("verb %q is in the guarded set but the registry does not mark it guarded", path)
		}
	}

	return guarded
}

// identityWithoutScopes is a tenant-wide key: /auth/me reports a key with no
// scope list, which is the legacy shape the migration leaves untouched.
const identityWithoutScopes = `{"tenantId":"acme","kind":"api_key","keyId":"key_1"}`

// identityWithScopes is an agent token: the same principal with a scope list,
// which is what the authority gate turns on.
const identityWithScopes = `{"tenantId":"acme","kind":"api_key","keyId":"key_2","scopes":["workflow:read"]}`

// authOff401 is the problem document Auth.Me sends when the middleware stored
// no principal — auth off, every credential, the same shape server-side
// (handlers/auth.go) and it is also what auth-on sends for a bad credential.
const authOff401 = `{"title":"Unauthorized","status":401,"detail":"this request is not authenticated"}`

// openAPIWithoutSecurity is the document a server publishes with auth off: no
// root `security` requirement (server.go only attaches one when auth is on).
// It needs at least one operation, or indexOperations refuses it as empty.
const openAPIWithoutSecurity = `{"paths":{"/api/v1/health":{"get":{"operationId":"get-health"}}}}`

// openAPIWithSecurity is the same document with auth on: a root `security`
// requirement is what confirms a bare 401 was a bad credential, not an
// auth-disabled instance.
const openAPIWithSecurity = `{"paths":{"/api/v1/health":{"get":{"operationId":"get-health"}}},` +
	`"security":[{"apiKey":[]}]}`

// TestGuardedVerbSetMatchesTheRegistryAndTheServer is the registry-level gate:
// each guarded verb carries the operation the design's tree names, and the
// running server serves that operation — the same check TestPhaseOneCommandTree
// makes for the unguarded tree, applied to the guarded one.
func TestGuardedVerbSetMatchesTheRegistryAndTheServer(t *testing.T) {
	want := guardedInvocations(t)
	guarded := guardedRegistryVerbs(t, want)

	srv := bootContractServer(t)
	client := &Client{BaseURL: srv.URL, HTTP: &http.Client{Timeout: 30 * time.Second}}

	index, err := client.Operations(context.Background())
	if err != nil {
		t.Fatalf("read the served operation index: %v", err)
	}
	if len(guarded) != len(want) {
		t.Fatalf("the registry marks %d verbs guarded, the design names %d", len(guarded), len(want))
	}

	for path, invocation := range want {
		verb, present := guarded[path]
		if !present {
			continue
		}
		if verb.Operation != invocation.operation {
			t.Errorf("verb %q drives %q, want %q", path, verb.Operation, invocation.operation)
		}
		if verb.Refusal == "" {
			t.Errorf("guarded verb %q has no refusal sentence to print", path)
		}
		if _, served := index[invocation.operation]; !served {
			t.Errorf("verb %q drives %q, which the running server does not serve", path, invocation.operation)
		}
	}
	t.Logf("%d guarded verbs, %d served operations", len(guarded), len(index))
}

// TestGuardedVerbWithoutYesSendsNothing: consent comes first and it costs
// nothing. The stub is a catch-all, so any request the invocation made — the
// identity probe included — would be recorded and fail the test.
func TestGuardedVerbWithoutYesSendsNothing(t *testing.T) {
	want := guardedInvocations(t)
	guarded := guardedRegistryVerbs(t, want)

	for _, path := range sortedGuardedPaths(want) {
		invocation := want[path]

		t.Run(path, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{
				"/": jsonBody(http.StatusOK, `{"id":"never"}`),
			})
			srv := stubAPI(t, api.routesFor(t))

			args := append(strings.Fields(path), invocation.args...)
			args = append(args, "--url", srv.URL, "--json")

			code, handled, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
			if !handled {
				t.Fatalf("the verb fell through to the server path (stdout=%q stderr=%q)", stdout, stderr)
			}
			if code != ExitRefused {
				t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitRefused, stdout, stderr)
			}

			doc := envelope(t, stdout)
			if failure := envelopeFailure(doc); failure != confirmationCode {
				t.Fatalf("error.code = %q, want %q", failure, confirmationCode)
			}
			message, _ := doc["error"].(map[string]any)["message"].(string)
			if !strings.Contains(message, guarded[path].Refusal) {
				t.Errorf("error.message %q does not name what the verb does", message)
			}
			if len(api.calls) != 0 {
				t.Fatalf("the refusal sent %d request(s): %+v, want none", len(api.calls), api.calls)
			}
		})
	}
}

// TestGuardedVerbRefusesAScopedTokenEvenWithYes is the second gate: --yes is
// consent, not authority. A key whose identity carries scopes may not run a
// guarded verb, so the invocation is refused before the operation — the only
// request that leaves the CLI is the identity read that made the refusal
// possible.
func TestGuardedVerbRefusesAScopedTokenEvenWithYes(t *testing.T) {
	want := guardedInvocations(t)
	guarded := guardedRegistryVerbs(t, want)

	for _, path := range sortedGuardedPaths(want) {
		if guarded[path].ConsentOnly {
			// The server lets a scoped token do it, so only consent is asked;
			// TestConsentOnlyVerbsAreTheOnesAScopedTokenMayDo names them.
			continue
		}
		invocation := want[path]

		t.Run(path, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{
				apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithScopes),
				"/":                    jsonBody(http.StatusOK, `{"id":"should-not-happen"}`),
			})
			srv := stubAPI(t, api.routesFor(t))

			args := append(strings.Fields(path), invocation.args...)
			args = append(args, "--yes", "--url", srv.URL, "--json")

			code, handled, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
			if !handled {
				t.Fatalf("the verb fell through to the server path (stdout=%q stderr=%q)", stdout, stderr)
			}
			if code != ExitRefused {
				t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitRefused, stdout, stderr)
			}

			doc := envelope(t, stdout)
			if failure := envelopeFailure(doc); failure != scopeDeniedCode {
				t.Fatalf("error.code = %q, want %q", failure, scopeDeniedCode)
			}
			message, _ := doc["error"].(map[string]any)["message"].(string)
			if !strings.Contains(message, guarded[path].Refusal) {
				t.Errorf("error.message %q does not name what the verb does", message)
			}
			if !strings.Contains(message, "tenant-wide key") {
				t.Errorf("error.message %q does not say what would be allowed", message)
			}

			if len(api.calls) != 1 || api.calls[0].Method != http.MethodGet || api.calls[0].Path != apiPrefix+"/auth/me" {
				t.Fatalf("the refusal sent %+v, want exactly the identity read", api.calls)
			}
		})
	}
}

// TestGuardedVerbWithATenantWideKeyReachesTheServer: both gates passed, the verb
// sends the operation it names. The mutating request is asserted by method and
// path, because "it exited 0" alone would not tell a verb that reached the
// server from one that quietly did nothing.
func TestGuardedVerbWithATenantWideKeyReachesTheServer(t *testing.T) {
	want := guardedInvocations(t)
	guardedRegistryVerbs(t, want)

	for _, path := range sortedGuardedPaths(want) {
		invocation := want[path]

		t.Run(path, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{
				apiPrefix + "/auth/me":          jsonBody(http.StatusOK, identityWithoutScopes),
				apiPrefix + "/credential-types": jsonBody(http.StatusOK, `[{"id":"httpBearerAuth","fields":[{"key":"token"}]}]`),
				"/":                             jsonBody(http.StatusOK, `{"id":"ok_1","name":"ok"}`),
			})
			srv := stubAPI(t, api.routesFor(t))

			args := append(strings.Fields(path), invocation.args...)
			args = append(args, "--yes", "--url", srv.URL, "--json")

			code, handled, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
			if !handled {
				t.Fatalf("the verb fell through to the server path (stdout=%q stderr=%q)", stdout, stderr)
			}
			if code != ExitOK {
				t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
			}

			if doc := envelope(t, stdout); doc["ok"] != true {
				t.Fatalf("ok = %v, want true", doc["ok"])
			}

			calls := mutatingCalls(api.calls)
			if len(calls) != 1 {
				t.Fatalf("the verb made %d requests beyond the identity read: %+v, want one", len(calls), calls)
			}
			if calls[0].Method != invocation.method || calls[0].Path != invocation.path {
				t.Fatalf("the verb sent %s %s, want %s %s", calls[0].Method, calls[0].Path, invocation.method, invocation.path)
			}
		})
	}
}

// TestGuardedVerbWithAuthOffReachesTheServer: with auth off — the default —
// /auth/me has no principal to describe and answers 401 for every credential,
// the same 401 Auth.Me sends when the middleware stored none. That 401 alone
// is ambiguous (BUG-y38bss's follow-up: it is also what auth-on answers to a
// bad credential), so requireAuthority confirms it against the OpenAPI
// document; here that document declares no root security requirement, which is
// the confirmation, so the authority gate lets the operation through and the
// verb's own response decides, exactly as it would with a tenant-wide key.
func TestGuardedVerbWithAuthOffReachesTheServer(t *testing.T) {
	want := guardedInvocations(t)
	guardedRegistryVerbs(t, want)

	for _, path := range sortedGuardedPaths(want) {
		invocation := want[path]

		t.Run(path, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{
				apiPrefix + "/auth/me":          problemBody(http.StatusUnauthorized, authOff401),
				operationsPath:                  jsonBody(http.StatusOK, openAPIWithoutSecurity),
				apiPrefix + "/credential-types": jsonBody(http.StatusOK, `[{"id":"httpBearerAuth","fields":[{"key":"token"}]}]`),
				"/":                             jsonBody(http.StatusOK, `{"id":"ok_1","name":"ok"}`),
			})
			srv := stubAPI(t, api.routesFor(t))

			args := append(strings.Fields(path), invocation.args...)
			args = append(args, "--yes", "--url", srv.URL, "--json")

			code, handled, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
			if !handled {
				t.Fatalf("the verb fell through to the server path (stdout=%q stderr=%q)", stdout, stderr)
			}
			if code != ExitOK {
				t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
			}

			if doc := envelope(t, stdout); doc["ok"] != true {
				t.Fatalf("ok = %v, want true", doc["ok"])
			}

			calls := mutatingCalls(api.calls)
			if len(calls) != 1 {
				t.Fatalf("the verb made %d requests beyond the identity and document reads: %+v, want one", len(calls), calls)
			}
			if calls[0].Method != invocation.method || calls[0].Path != invocation.path {
				t.Fatalf("the verb sent %s %s, want %s %s", calls[0].Method, calls[0].Path, invocation.method, invocation.path)
			}
		})
	}
}

// TestGuardedVerbKeepsThe401WhenAuthIsOn: the same bare 401 from /auth/me, but
// this server's OpenAPI document declares a root security requirement — auth
// is on, so the 401 was a bad credential, and requireAuthority must not treat
// it as "auth is off". The refusal is the original 401, and the operation
// itself is never reached: a confirmed "auth is off" is required, not merely a
// plausible one.
func TestGuardedVerbKeepsThe401WhenAuthIsOn(t *testing.T) {
	invocation := guardedInvocations(t)["workflow activate"]

	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": problemBody(http.StatusUnauthorized, authOff401),
		operationsPath:         jsonBody(http.StatusOK, openAPIWithSecurity),
		"/":                    jsonBody(http.StatusOK, `{"id":"should-not-happen"}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	args := append(strings.Fields("workflow activate"), invocation.args...)
	args = append(args, "--yes", "--url", srv.URL, "--json")

	code, handled, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
	if !handled {
		t.Fatalf("the verb fell through to the server path (stdout=%q stderr=%q)", stdout, stderr)
	}
	if code != ExitRefused {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitRefused, stdout, stderr)
	}

	doc := envelope(t, stdout)
	if failure := envelopeFailure(doc); failure != "unauthenticated" {
		t.Fatalf("error.code = %q, want %q", failure, "unauthenticated")
	}

	if calls := mutatingCalls(api.calls); len(calls) != 0 {
		t.Fatalf("the refusal sent %d request(s) beyond the identity and document reads: %+v, want none", len(calls), calls)
	}
}

// TestGuardedVerbKeepsThe401WhenTheDocumentCannotBeConfirmed: the OpenAPI
// document itself fails to answer. Without a confirmed "auth is off", the gate
// fails closed and keeps the original 401 rather than guessing.
func TestGuardedVerbKeepsThe401WhenTheDocumentCannotBeConfirmed(t *testing.T) {
	invocation := guardedInvocations(t)["workflow activate"]

	api := newRecordingAPI(map[string]http.HandlerFunc{
		apiPrefix + "/auth/me": problemBody(http.StatusUnauthorized, authOff401),
		operationsPath:         problemBody(http.StatusInternalServerError, `{"title":"error","status":500}`),
		"/":                    jsonBody(http.StatusOK, `{"id":"should-not-happen"}`),
	})
	srv := stubAPI(t, api.routesFor(t))

	args := append(strings.Fields("workflow activate"), invocation.args...)
	args = append(args, "--yes", "--url", srv.URL, "--json")

	code, handled, stdout, stderr := runCLI(t, Env{Args: args, Getenv: homeEnv(t.TempDir(), nil)})
	if !handled {
		t.Fatalf("the verb fell through to the server path (stdout=%q stderr=%q)", stdout, stderr)
	}
	if code != ExitRefused {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitRefused, stdout, stderr)
	}

	doc := envelope(t, stdout)
	if failure := envelopeFailure(doc); failure != "unauthenticated" {
		t.Fatalf("error.code = %q, want %q", failure, "unauthenticated")
	}

	if calls := mutatingCalls(api.calls); len(calls) != 0 {
		t.Fatalf("the refusal sent %d request(s) beyond the identity and document reads: %+v, want none", len(calls), calls)
	}
}

// mutatingCalls drops the identity read and the OpenAPI document read, which
// are the requests a guarded verb makes before the operation it was asked for:
// the identity read always, and the document read only when the identity read
// came back 401 and requireAuthority went to confirm whether auth is off.
func mutatingCalls(calls []recordedCall) []recordedCall {
	out := make([]recordedCall, 0, len(calls))
	for _, call := range calls {
		if call.Method == http.MethodGet && slices.Contains([]string{apiPrefix + "/auth/me", operationsPath,
			apiPrefix + "/credential-types", apiPrefix + "/credentials"}, call.Path) {
			continue
		}
		out = append(out, call)
	}

	return out
}

// sortedGuardedPaths keeps the subtests deterministic.
func sortedGuardedPaths(want map[string]guardedInvocation) []string {
	paths := make([]string, 0, len(want))
	for path := range want {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	return paths
}

// TestConsentOnlyVerbsAreTheOnesAScopedTokenMayDo pins the exception to the
// authority gate. Adding a verb here is a decision about what an agent token may
// do, so the list is spelled out rather than read from the registry.
func TestConsentOnlyVerbsAreTheOnesAScopedTokenMayDo(t *testing.T) {
	want := map[string]bool{
		"datastore rows delete": true, "datastore files clear": true,
		"schedule create": true, "schedule update": true, "schedule delete": true,
		"variable create": true, "variable update": true, "variable delete": true,
	}
	for _, verb := range registry() {
		if verb.ConsentOnly != want[verb.Path] {
			t.Errorf("verb %q ConsentOnly = %v, want %v", verb.Path, verb.ConsentOnly, want[verb.Path])
		}
		if verb.ConsentOnly && !verb.Guarded {
			t.Errorf("verb %q asks for consent only, but is not guarded, so it asks for nothing", verb.Path)
		}
	}
}
