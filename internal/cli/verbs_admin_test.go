package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/embed"
)

// The tests here cover the tenant, key, endpoint and workspace verbs beyond
// what the shared tables prove: guard_test.go already drives every guarded one
// without --yes, with a scoped token and with a tenant-wide key.

// adminCall is one verb invocation and the request it must make.
type adminCall struct {
	name   string
	args   []string
	stdin  string
	method string
	path   string
	query  string
	// body is the JSON the server must receive; "" is no body.
	body string
	// quiet is what --quiet prints for the answer below.
	quiet string
}

// adminAnswer is what the stub answers every operation with: enough of each
// resource for --quiet to choose from.
const adminAnswer = `{"id":"res_1","token":"kfa1_minted-once","items":[{"id":"item_1"}]}`

func TestAdminVerbsSendTheRequestTheyDescribe(t *testing.T) {
	account := `{"email":"ana@acme.test","name":"Ana","password":"correct horse battery"}`
	calls := []adminCall{
		{name: "tenant create named", args: []string{"tenant", "create", "globex", "--name", "Globex Ltd"}, method: "POST", path: "/tenants", body: `{"id":"globex","name":"Globex Ltd"}`, quiet: "globex"},
		{name: "tenant create unnamed takes its id", args: []string{"tenant", "create", "globex"}, method: "POST", path: "/tenants", body: `{"id":"globex","name":"globex"}`, quiet: "globex"},
		{name: "tenant update", args: []string{"tenant", "update", "acme", "--settings", `{"limits":{"maxDatastores":null}}`}, method: "PATCH", path: "/tenants/acme", body: `{"settings":{"limits":{"maxDatastores":null}}}`, quiet: "acme"},
		{name: "tenant update from stdin", args: []string{"tenant", "update", "acme", "--settings", "-"}, stdin: `{"limits":null}`, method: "PATCH", path: "/tenants/acme", body: `{"settings":{"limits":null}}`, quiet: "acme"},
		{name: "tenant usage", args: []string{"tenant", "usage", "acme", "--from", "2026-09-01", "--to", "2026-09-30", "--granularity", "month"}, method: "GET", path: "/tenants/acme/usage", query: "from=2026-09-01&granularity=month&to=2026-09-30", quiet: "acme"},
		{name: "tenant create-key", args: []string{"tenant", "create-key", "acme", "--label", "backend"}, method: "POST", path: "/tenants/acme/api-keys", body: `{"label":"backend"}`, quiet: "kfa1_minted-once"},
		{name: "tenant users create", args: []string{"tenant", "users", "create", "acme", "--file", "-"}, stdin: account, method: "POST", path: "/tenants/acme/users", body: account, quiet: "res_1"},
		{name: "tenant users disable", args: []string{"tenant", "users", "disable", "acme", "usr_1"}, method: "POST", path: "/tenants/acme/users/usr_1/disable", quiet: "usr_1"},
		{name: "tenant users enable", args: []string{"tenant", "users", "enable", "acme", "usr_1"}, method: "POST", path: "/tenants/acme/users/usr_1/enable", quiet: "usr_1"},
		{name: "tenant users set-password", args: []string{"tenant", "users", "set-password", "acme", "usr_1", "--file", "-"}, stdin: `{"password":"correct horse battery"}`, method: "POST", path: "/tenants/acme/users/usr_1/password", body: `{"password":"correct horse battery"}`, quiet: "usr_1"},
		{name: "api-key list", args: []string{"api-key", "list", "--limit", "5", "--cursor", "cur_1"}, method: "GET", path: "/api-keys", query: "cursor=cur_1&limit=5", quiet: "item_1"},
		{name: "api-key create tenant-wide", args: []string{"api-key", "create", "--label", "backend"}, method: "POST", path: "/api-keys", body: `{"label":"backend"}`, quiet: "kfa1_minted-once"},
		{name: "api-key create scoped", args: []string{"api-key", "create", "--label", "agent", "--scope", "workflow:read", "--scope", "workflow:run", "--workflow", "wf_1", "--expires-at", "2027-01-01T00:00:00Z"}, method: "POST", path: "/api-keys", body: `{"label":"agent","scopes":["workflow:read","workflow:run"],"workflowId":"wf_1","expiresAt":"2027-01-01T00:00:00Z"}`, quiet: "kfa1_minted-once"},
		{name: "api-key revoke", args: []string{"api-key", "revoke", "key_9"}, method: "DELETE", path: "/api-keys/key_9", quiet: "key_9"},
		{name: "endpoint list", args: []string{"endpoint", "list"}, method: "GET", path: "/endpoints", quiet: "res_1"},
		{name: "endpoint openapi", args: []string{"endpoint", "openapi"}, method: "GET", path: "/endpoints/openapi.json", quiet: "res_1"},
		{name: "endpoint requests", args: []string{"endpoint", "requests", "--method", "GET", "--pattern", "/v1/orders/:id", "--outcome", "serverError", "--before", "41", "--limit", "10"}, method: "GET", path: "/endpoints/requests", query: "before=41&limit=10&method=GET&outcome=serverError&pattern=%2Fv1%2Forders%2F%3Aid", quiet: "res_1"},
		{name: "endpoint stats", args: []string{"endpoint", "stats", "--window", "7d"}, method: "GET", path: "/endpoints/stats", query: "window=7d", quiet: "res_1"},
		{name: "endpoint keys list", args: []string{"endpoint", "keys", "list"}, method: "GET", path: "/endpoint-keys", quiet: "item_1"},
		{name: "endpoint keys create", args: []string{"endpoint", "keys", "create", "--name", "partner", "--endpoint", "GET /v1/orders", "--rate-limit", "60"}, method: "POST", path: "/endpoint-keys", body: `{"name":"partner","endpoints":["GET /v1/orders"],"rateLimitPerMinute":60}`, quiet: "kfa1_minted-once"},
		{name: "endpoint keys delete", args: []string{"endpoint", "keys", "delete", "ek_1"}, method: "DELETE", path: "/endpoint-keys/ek_1", quiet: "ek_1"},
		{name: "endpoint list on staging", args: []string{"endpoint", "list", "--environment", "staging"}, method: "GET", path: "/endpoints", query: "environment=staging", quiet: "res_1"},
		{name: "endpoint openapi on staging", args: []string{"endpoint", "openapi", "--environment", "staging"}, method: "GET", path: "/endpoints/openapi.json", query: "environment=staging", quiet: "res_1"},
		{name: "endpoint requests on staging", args: []string{"endpoint", "requests", "--environment", "staging"}, method: "GET", path: "/endpoints/requests", query: "environment=staging", quiet: "res_1"},
		{name: "endpoint stats on staging", args: []string{"endpoint", "stats", "--environment", "staging"}, method: "GET", path: "/endpoints/stats", query: "environment=staging", quiet: "res_1"},
		{name: "endpoint keys create for staging", args: []string{"endpoint", "keys", "create", "--name", "tests", "--environment", "staging"}, method: "POST", path: "/endpoint-keys", body: `{"name":"tests","environment":"staging"}`, quiet: "kfa1_minted-once"},
		{name: "exec list on staging", args: []string{"exec", "list", "--workflow", "wf_1", "--environment", "staging"}, method: "GET", path: "/executions", query: "environment=staging&workflowId=wf_1", quiet: "item_1"},
		{name: "workflow staging get", args: []string{"workflow", "staging", "get", "wf_1"}, method: "GET", path: "/workflows/wf_1/staging", quiet: "wf_1"},
		{name: "workflow staging set", args: []string{
			"workflow", "staging", "set", "wf_1", "--revision", "wfv_2", "--credential", "live=test", "--credential", "mail=mail", "--data-table", "ds_1=ds_2",
			"--workflow", "wf_8=wf_9", "--collection", "docs=docs-test", "--collection", "old=", "--allow", "files", "--reason", "try it",
		}, method: "PUT", path: "/workflows/wf_1/staging", body: `{"versionId":"wfv_2","credentials":{"live":"test","mail":"mail"},"dataTables":{"ds_1":"ds_2"},"workflows":{"wf_8":"wf_9"},"collections":{"docs":"docs-test","old":""},"allow":["files"],"reason":"try it"}`, quiet: "wf_1"},
		{name: "workflow staging set as before", args: []string{"workflow", "staging", "set", "wf_1"}, method: "PUT", path: "/workflows/wf_1/staging", body: `{}`, quiet: "wf_1"},
		{name: "workflow staging set allows nothing", args: []string{"workflow", "staging", "set", "wf_1", "--allow", "none"}, method: "PUT", path: "/workflows/wf_1/staging", body: `{"allow":[]}`, quiet: "wf_1"},
		{name: "workflow staging stop", args: []string{"workflow", "staging", "stop", "wf_1"}, method: "DELETE", path: "/workflows/wf_1/staging", quiet: "wf_1"},
		{name: "workflow staging promote", args: []string{"workflow", "staging", "promote", "wf_1", "--revision", "wfv_2", "--reason", "tried"}, method: "POST", path: "/workflows/wf_1/staging/promote", body: `{"versionId":"wfv_2","reason":"tried"}`, quiet: "wf_1"},
		{name: "workflow rollback", args: []string{"workflow", "rollback", "wf_1"}, method: "POST", path: "/workflows/wf_1/rollback", body: `{}`, quiet: "wf_1"},
		{name: "overview", args: []string{"overview"}, method: "GET", path: "/overview", quiet: "res_1"},
		{name: "usage", args: []string{"usage", "--granularity", "total"}, method: "GET", path: "/usage", query: "granularity=total", quiet: "res_1"},
		{name: "usage with no flags leaves the defaults to the server", args: []string{"usage"}, method: "GET", path: "/usage", quiet: "res_1"},
		{name: "notification deliveries", args: []string{"notification", "deliveries", "--status", "dead", "--limit", "3"}, method: "GET", path: "/notifications/deliveries", query: "limit=3&status=dead", quiet: "item_1"},
		{name: "embed create-session", args: []string{"embed", "create-session", "--file", "-"}, stdin: `{"workflowId":"wf_1","scopes":["workflow:read"],"origin":"https://app.example.com"}`, method: "POST", path: "/embed-sessions", body: `{"workflowId":"wf_1","scopes":["workflow:read"],"origin":"https://app.example.com"}`, quiet: "kfa1_minted-once"},
	}

	for _, call := range calls {
		t.Run(call.name, func(t *testing.T) {
			api := newRecordingAPI(map[string]http.HandlerFunc{apiPrefix + call.path: jsonBody(http.StatusOK, adminAnswer)})
			routes := api.routesFor(t)
			// Outside the recorder: the guard's identity read is not the
			// verb's request.
			routes[apiPrefix+"/auth/me"] = jsonBody(http.StatusOK, identityWithoutScopes)
			srv := stubAPI(t, routes)

			code, _, stdout, stderr := runCLI(t, Env{
				Args:   append(append([]string{}, call.args...), "--yes", "--quiet", "--url", srv.URL),
				Stdin:  strings.NewReader(call.stdin),
				Getenv: homeEnv(t.TempDir(), nil),
			})
			if code != ExitOK {
				t.Fatalf("exit = %d (stdout=%q stderr=%q)", code, stdout, stderr)
			}

			got := api.last(t)
			if got.Method != call.method || got.Path != apiPrefix+call.path || got.Query != call.query {
				t.Errorf("request = %s %s?%s, want %s %s?%s", got.Method, got.Path, got.Query, call.method, apiPrefix+call.path, call.query)
			}
			if !equalJSON(t, got.Body, call.body) {
				t.Errorf("body = %s, want %s", got.Body, call.body)
			}
			if printed := strings.TrimSpace(stdout); printed != call.quiet {
				t.Errorf("--quiet printed %q, want %q", printed, call.quiet)
			}
		})
	}
}

func equalJSON(t *testing.T, got, want string) bool {
	t.Helper()
	if got == "" || want == "" {
		return got == want
	}
	var left, right any
	if err := json.Unmarshal([]byte(got), &left); err != nil {
		t.Fatalf("the request body is not JSON: %q", got)
	}
	if err := json.Unmarshal([]byte(want), &right); err != nil {
		t.Fatal(err)
	}

	return reflect.DeepEqual(left, right)
}

// What a caller got wrong is told before anything is sent to the operation.
func TestAdminVerbsRefuseAnIncompleteInvocation(t *testing.T) {
	for name, test := range map[string]struct {
		args []string
		want string
	}{
		"tenant create without an id":        {[]string{"tenant", "create"}, "new tenant id"},
		"tenant update without settings":     {[]string{"tenant", "update", "acme"}, "--settings"},
		"tenant update with an array":        {[]string{"tenant", "update", "acme", "--settings", "[]"}, "JSON object"},
		"tenant update with null":            {[]string{"tenant", "update", "acme", "--settings", "null"}, "JSON object"},
		"tenant update with broken JSON":     {[]string{"tenant", "update", "acme", "--settings", "{limits"}, "not valid JSON"},
		"tenant create-key without a label":  {[]string{"tenant", "create-key", "acme"}, "--label"},
		"tenant users create without a file": {[]string{"tenant", "users", "create", "acme"}, "--file"},
		"tenant users disable without user":  {[]string{"tenant", "users", "disable", "acme"}, "user id"},
		"api-key create without a label":     {[]string{"api-key", "create"}, "--label"},
		"api-key create with a stray word":   {[]string{"api-key", "create", "agent"}, "agent"},
		"endpoint keys create without name":  {[]string{"endpoint", "keys", "create"}, "--name"},
		"endpoint keys create below zero":    {[]string{"endpoint", "keys", "create", "--name", "x", "--rate-limit", "-1"}, "--rate-limit"},
		"staging with one thing twice":       {[]string{"workflow", "staging", "set", "wf_1", "--credential", "a=b", "--credential", "a=c"}, "twice"},
		"staging with half a choice":         {[]string{"workflow", "staging", "set", "wf_1", "--credential", "a"}, "name=value"},
		"staging allows none and files":      {[]string{"workflow", "staging", "set", "wf_1", "--allow", "none", "--allow", "files"}, "none"},
		"overview with an argument":          {[]string{"overview", "acme"}, "acme"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := stubAPI(t, map[string]http.HandlerFunc{
				apiPrefix + "/auth/me": jsonBody(http.StatusOK, identityWithoutScopes),
			})
			code, _, stdout, _ := runCLI(t, Env{
				Args:   append(append([]string{}, test.args...), "--yes", "--json", "--url", srv.URL),
				Getenv: homeEnv(t.TempDir(), nil),
			})
			if code != ExitUsage {
				t.Fatalf("exit = %d, want %d (stdout=%q)", code, ExitUsage, stdout)
			}
			if !strings.Contains(stdout, test.want) {
				t.Errorf("message does not name %q: %s", test.want, stdout)
			}
		})
	}
}

// A tenant listing keeps working beside the verbs that share its words, and a
// tenant named like one of them is still reachable after "--".
func TestTenantUsersStillListsBesideItsOwnVerbs(t *testing.T) {
	for _, test := range []struct {
		args []string
		path string
	}{
		{[]string{"tenant", "users", "acme"}, "/tenants/acme/users"},
		{[]string{"tenant", "users", "--", "create"}, "/tenants/create/users"},
	} {
		api := newRecordingAPI(map[string]http.HandlerFunc{apiPrefix + test.path: jsonBody(http.StatusOK, `{"items":[{"id":"usr_1"}]}`)})
		srv := stubAPI(t, api.routesFor(t))
		code, _, stdout, stderr := runCLI(t, Env{
			Args:   append(append([]string{}, test.args...), "--json", "--url", srv.URL),
			Getenv: homeEnv(t.TempDir(), nil),
		})
		if code != ExitOK || api.last(t).Path != apiPrefix+test.path {
			t.Errorf("%v: exit %d, calls %+v (stdout=%q stderr=%q)", test.args, code, api.calls, stdout, stderr)
		}
	}
}

// A password reaches the server and nothing else: not a trace, and not the
// error when the server echoes the body it refused.
func TestAPasswordIsNeverPrinted(t *testing.T) {
	const password = "correct-horse-battery"
	document := filepath.Join(t.TempDir(), "account.json")
	if err := os.WriteFile(document, []byte(`{"email":"ana@acme.test","name":"Ana","password":"`+password+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	refusal := problemBody(http.StatusUnprocessableEntity, `{"title":"Unprocessable Entity","status":422,"detail":"validation failed",`+
		`"errors":[{"location":"body","message":"expected required property email","value":{"password":"`+password+`"}}]}`)

	for _, args := range [][]string{
		{"tenant", "users", "create", "acme", "--file", document},
		{"tenant", "users", "set-password", "acme", "usr_1", "--file", document},
	} {
		srv := stubAPI(t, map[string]http.HandlerFunc{
			apiPrefix + "/auth/me":                           jsonBody(http.StatusOK, identityWithoutScopes),
			apiPrefix + "/tenants/acme/users":                refusal,
			apiPrefix + "/tenants/acme/users/usr_1/password": refusal,
		})
		code, _, stdout, stderr := runCLI(t, Env{
			Args:   append(append([]string{}, args...), "--yes", "--json", "--verbose", "--url", srv.URL),
			Getenv: homeEnv(t.TempDir(), nil),
		})
		if code != ExitUsage {
			t.Fatalf("%v: exit = %d, want %d (stdout=%q)", args, code, ExitUsage, stdout)
		}
		if strings.Contains(stdout, password) || strings.Contains(stderr, password) {
			t.Errorf("%v printed the password: stdout=%q stderr=%q", args, stdout, stderr)
		}
	}
}

// A minted secret is in the envelope, which is the one time it can be read, and
// not in the request trace.
func TestAMintedKeyIsPrintedOnceAndNotTraced(t *testing.T) {
	srv := stubAPI(t, map[string]http.HandlerFunc{
		apiPrefix + "/auth/me":  jsonBody(http.StatusOK, identityWithoutScopes),
		apiPrefix + "/api-keys": jsonBody(http.StatusCreated, `{"id":"key_9","label":"agent","token":"kfa1_minted-once"}`),
	})
	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"api-key", "create", "--label", "agent", "--yes", "--json", "--verbose", "--url", srv.URL},
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK || strings.Count(stdout, "kfa1_minted-once") != 1 {
		t.Fatalf("exit = %d, stdout = %q, want the key once", code, stdout)
	}
	if strings.Contains(stderr, "kfa1_minted-once") {
		t.Errorf("the trace carries the key: %q", stderr)
	}
}

// The scopes the flag offers are the ones the server mints a key with.
func TestAPIKeyScopesMatchTheServer(t *testing.T) {
	offered := map[string]bool{}
	for _, scope := range apiKeyScopes {
		offered[scope] = true
	}
	for _, scope := range []embed.Scope{
		embed.ScopeRead, embed.ScopeWrite, embed.ScopeRun, embed.ScopePublish, embed.ScopeActivate,
		embed.ScopeDatastoreRead, embed.ScopeDatastoreWrite,
	} {
		_, err := embed.NormalizeKeyScopes([]embed.Scope{scope})
		if (err == nil) != offered[string(scope)] {
			t.Errorf("scope %q: the server mints it = %v, --scope offers it = %v", scope, err == nil, offered[string(scope)])
		}
	}
}
