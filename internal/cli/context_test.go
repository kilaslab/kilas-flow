package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/skills"
)

// contextStub is the read surface `context` briefs from, with every section's
// answer overridable so one test can fail a single section.
type contextStub struct {
	ready       http.HandlerFunc
	health      http.HandlerFunc
	me          http.HandlerFunc
	workflows   http.HandlerFunc
	datastores  http.HandlerFunc
	credentials http.HandlerFunc
	nodeTypes   http.HandlerFunc
	// limits records the limit each listing was asked for.
	limits map[string]string
}

func newContextStub() *contextStub {
	return &contextStub{
		ready:      jsonBody(http.StatusOK, `{"status":"ready"}`),
		health:     jsonBody(http.StatusOK, `{"status":"ok","version":"9.9.9"}`),
		me:         jsonBody(http.StatusOK, `{"tenantId":"t_1","kind":"api_key","label":"agent","keyId":"k_1"}`),
		workflows:  jsonBody(http.StatusOK, `[{"id":"wf_1","name":"Manual","active":true,"latestRevision":1}]`),
		datastores: jsonBody(http.StatusOK, `{"items":[{"id":"ds_1","name":"Orders","columns":[]}]}`),
		credentials: jsonBody(http.StatusOK,
			`[{"id":"cred_1","name":"Stripe","type":"httpHeaderAuth","fields":{"name":"Authorization","value":"[redacted]"}}]`),
		nodeTypes: jsonBody(http.StatusOK, `[{},{},{}]`),
		limits:    map[string]string{},
	}
}

// routes renders the stub's handlers under a recording wrapper.
func (s *contextStub) routes(t *testing.T) map[string]http.HandlerFunc {
	t.Helper()

	record := func(name string, handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.limits[name] = r.URL.Query().Get("limit")
			handler(w, r)
		}
	}

	return map[string]http.HandlerFunc{
		apiPrefix + "/ready":       s.ready,
		apiPrefix + "/health":      s.health,
		apiPrefix + "/auth/me":     s.me,
		apiPrefix + "/workflows":   record("workflows", s.workflows),
		apiPrefix + "/datastores":  record("datastores", s.datastores),
		apiPrefix + "/credentials": record("credentials", s.credentials),
		apiPrefix + "/node-types":  s.nodeTypes,
	}
}

func TestContextBriefsAnAgentFromTheReadOperations(t *testing.T) {
	stub := newContextStub()
	stub.workflows = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Next-Cursor", "cur_2")
		_, _ = w.Write([]byte(`[{"id":"wf_1","name":"Manual","active":true,"latestRevision":3}]`))
	}
	srv := stubAPI(t, stub.routes(t))

	code, _, stdout, stderr := runCLI(t, Env{
		Args:    []string{"context", "--url", srv.URL, "--json"},
		TTY:     true,
		Version: "1.2.3",
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stderr=%q)", code, ExitOK, stderr)
	}

	doc := envelope(t, stdout)
	if doc["ok"] != true {
		t.Fatalf("envelope = %v, want ok", doc)
	}
	meta, _ := doc["meta"].(map[string]any)
	if meta["operation"] != "context" {
		t.Fatalf("meta.operation = %v, want context", meta["operation"])
	}

	data, _ := doc["data"].(map[string]any)
	cli, _ := data["cli"].(map[string]any)
	if cli["version"] != "1.2.3" {
		t.Fatalf("data.cli = %v, want the binary version", data["cli"])
	}

	server, _ := data["server"].(map[string]any)
	if server["url"] != srv.URL {
		t.Fatalf("data.server.url = %v, want %s", server["url"], srv.URL)
	}
	if server["ready"] != true {
		t.Fatalf("data.server.ready = %v, want true", server["ready"])
	}
	health, _ := server["health"].(map[string]any)
	if health["status"] != "ok" {
		t.Fatalf("data.server.health = %v, want the get-health body", server["health"])
	}

	identity, _ := data["identity"].(map[string]any)
	for field, want := range map[string]any{"tenantId": "t_1", "kind": "api_key", "label": "agent", "keyId": "k_1"} {
		if identity[field] != want {
			t.Errorf("data.identity.%s = %v, want %v", field, identity[field], want)
		}
	}
	if _, present := identity["error"]; present {
		t.Errorf("data.identity = %v, want no error section", identity)
	}

	// A listing the server cut short says its count is a lower bound, so the
	// page size is not read as the total (CLI-13).
	workflows, _ := data["workflows"].(map[string]any)
	if workflows["count"] != float64(1) || workflows["truncated"] != true || workflows["approximate"] != true {
		t.Fatalf("data.workflows = %v, want one item, truncated and approximate", workflows)
	}
	items, _ := workflows["items"].([]any)
	first, _ := items[0].(map[string]any)
	if first["id"] != "wf_1" || first["name"] != "Manual" || first["active"] != true {
		t.Fatalf("data.workflows.items[0] = %v, want id, name and active", items[0])
	}
	if _, present := first["latestRevision"]; present {
		t.Fatalf("data.workflows.items[0] = %v, want only id, name and active", first)
	}

	datastores, _ := data["datastores"].(map[string]any)
	if datastores["count"] != float64(1) || datastores["truncated"] != false || datastores["approximate"] != false {
		t.Fatalf("data.datastores = %v, want one item, the whole listing", datastores)
	}

	// Credentials are named so a node can be wired to one, and nothing of
	// what one holds is carried.
	credentials, _ := data["credentials"].(map[string]any)
	held, _ := credentials["items"].([]any)
	if credentials["count"] != float64(1) || len(held) != 1 {
		t.Fatalf("data.credentials = %v, want one credential", data["credentials"])
	}
	if credential, _ := held[0].(map[string]any); len(credential) != 3 ||
		credential["id"] != "cred_1" || credential["name"] != "Stripe" || credential["type"] != "httpHeaderAuth" {
		t.Fatalf("data.credentials.items[0] = %v, want only id, name and type", held[0])
	}
	nodeTypes, _ := data["nodeTypes"].(map[string]any)
	if nodeTypes["count"] != float64(3) {
		t.Fatalf("data.nodeTypes = %v, want the catalogue size", data["nodeTypes"])
	}

	if stub.limits["workflows"] != "20" || stub.limits["datastores"] != "20" || stub.limits["credentials"] != "20" {
		t.Fatalf("limits = %v, want every listing capped at 20", stub.limits)
	}
}

func TestContextRecordsASectionFailureWithoutFailingTheVerb(t *testing.T) {
	stub := newContextStub()
	stub.workflows = problemBody(http.StatusServiceUnavailable, `{"title":"Unavailable","status":503,"detail":"workflow storage unavailable"}`)
	srv := stubAPI(t, stub.routes(t))

	code, _, stdout, stderr := runCLI(t, Env{Args: []string{"context", "--url", srv.URL, "--json"}, TTY: true})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d: one section failing is not the briefing failing (stderr=%q)", code, ExitOK, stderr)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	workflows, _ := data["workflows"].(map[string]any)
	failure, _ := workflows["error"].(map[string]any)
	if failure["code"] != "not_ready" {
		t.Fatalf("data.workflows.error = %v, want the section's error code", workflows["error"])
	}
	if failure["message"] == nil || failure["message"] == "" {
		t.Fatalf("data.workflows.error = %v, want a message", workflows["error"])
	}

	// The sections that did answer are still there: that is the point of
	// failing one section rather than the verb.
	nodeTypes, _ := data["nodeTypes"].(map[string]any)
	if nodeTypes["count"] != float64(3) {
		t.Fatalf("data.nodeTypes = %v, want the sections that answered", data["nodeTypes"])
	}
}

func TestContextTreatsAnUnauthenticatedIdentityAsASection(t *testing.T) {
	stub := newContextStub()
	stub.me = problemBody(http.StatusUnauthorized, `{"title":"Unauthorized","status":401,"detail":"this request is not authenticated"}`)
	srv := stubAPI(t, stub.routes(t))

	code, _, stdout, stderr := runCLI(t, Env{Args: []string{"context", "--url", srv.URL, "--json"}, TTY: true})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d: an auth-disabled server has no identity (stderr=%q)", code, ExitOK, stderr)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	identity, _ := data["identity"].(map[string]any)
	failure, _ := identity["error"].(map[string]any)
	if failure["code"] != "unauthenticated" {
		t.Fatalf("data.identity = %v, want an unauthenticated section", identity)
	}
}

func TestContextTreatsAnUnreadableListingAsASectionFailure(t *testing.T) {
	stub := newContextStub()
	stub.workflows = jsonBody(http.StatusOK, `{"items":[]}`)
	srv := stubAPI(t, stub.routes(t))

	code, _, stdout, stderr := runCLI(t, Env{Args: []string{"context", "--url", srv.URL, "--json"}, TTY: true})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stderr=%q)", code, ExitOK, stderr)
	}

	doc := envelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	workflows, _ := data["workflows"].(map[string]any)
	if workflows["error"] == nil {
		t.Fatalf("data.workflows = %v, want a section error: an unreadable page is not an empty one", workflows)
	}
	if workflows["count"] != float64(0) {
		t.Fatalf("data.workflows.count = %v, want 0", workflows["count"])
	}
}

func TestContextFailsWhenReadinessFails(t *testing.T) {
	stub := newContextStub()
	stub.ready = problemBody(http.StatusServiceUnavailable, `{"title":"Unavailable","status":503,"detail":"migrations are outstanding"}`)
	srv := stubAPI(t, stub.routes(t))

	code, _, stdout, _ := runCLI(t, Env{Args: []string{"context", "--url", srv.URL, "--json"}, TTY: true})
	if code != ExitNotReady {
		t.Fatalf("exit = %d, want %d", code, ExitNotReady)
	}

	doc := envelope(t, stdout)
	failure, _ := doc["error"].(map[string]any)
	if failure["code"] != "not_ready" {
		t.Fatalf("error.code = %v, want not_ready", failure["code"])
	}
}

func TestContextRefusesToBriefWithoutAServerURL(t *testing.T) {
	code, handled, stdout, _ := runCLI(t, Env{
		Args: []string{"context", "--json", "--url", ""},
		TTY:  true,
	})
	if !handled || code != ExitUsage {
		t.Fatalf("exit = %d handled = %v, want %d", code, handled, ExitUsage)
	}

	doc := envelope(t, stdout)
	failure, _ := doc["error"].(map[string]any)
	if failure["code"] != "usage" {
		t.Fatalf("error.code = %v, want usage", failure["code"])
	}
}

// The briefing lifts whether authentication is on, and a scoped key's
// permissions and binding, to fields an agent reads without parsing the
// health body or calling whoami.
func TestContextReportsAuthAndTheCallersScopes(t *testing.T) {
	stub := newContextStub()
	stub.health = jsonBody(http.StatusOK, `{"status":"ok","version":"9.9.9","authEnabled":true}`)
	stub.me = jsonBody(http.StatusOK, `{"tenantId":"t_1","kind":"api_key","label":"agent","keyId":"k_1","scopes":["workflow:read","workflow:run"],"workflowId":"wf_1"}`)
	srv := stubAPI(t, stub.routes(t))

	code, _, stdout, stderr := runCLI(t, Env{Args: []string{"context", "--url", srv.URL, "--json"}, TTY: true})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stderr=%q)", code, ExitOK, stderr)
	}
	data, _ := envelope(t, stdout)["data"].(map[string]any)
	server, _ := data["server"].(map[string]any)
	if server["authEnabled"] != true {
		t.Fatalf("data.server.authEnabled = %v, want true", server["authEnabled"])
	}
	identity, _ := data["identity"].(map[string]any)
	scopes, _ := identity["scopes"].([]any)
	if len(scopes) != 2 || scopes[0] != "workflow:read" || identity["workflowId"] != "wf_1" {
		t.Fatalf("data.identity = %v, want the key's two scopes and its workflow", identity)
	}

	// A health answer that does not say leaves the flag null, not false.
	stub = newContextStub()
	srv = stubAPI(t, stub.routes(t))
	_, _, stdout, _ = runCLI(t, Env{Args: []string{"context", "--url", srv.URL, "--json"}, TTY: true})
	data, _ = envelope(t, stdout)["data"].(map[string]any)
	server, _ = data["server"].(map[string]any)
	if value, present := server["authEnabled"]; !present || value != nil {
		t.Fatalf("data.server.authEnabled = %v (present %v), want null", value, present)
	}

	// With authentication off nobody is signed in and nobody can be, so the
	// identity says that instead of reporting a 401 that reads as "log in"
	// (CLI-13). The human view says the same.
	stub = newContextStub()
	stub.health = jsonBody(http.StatusOK, `{"status":"ok","version":"9.9.9","authEnabled":false}`)
	stub.me = problemBody(http.StatusUnauthorized, `{"title":"Unauthorized","status":401,"detail":"this request is not authenticated"}`)
	srv = stubAPI(t, stub.routes(t))
	_, _, stdout, _ = runCLI(t, Env{Args: []string{"context", "--url", srv.URL, "--json"}, TTY: true})
	data, _ = envelope(t, stdout)["data"].(map[string]any)
	identity, _ = data["identity"].(map[string]any)
	if _, failed := identity["error"]; failed || identity["authDisabled"] != true {
		t.Fatalf("data.identity = %v, want authDisabled and no error", identity)
	}
	_, _, stdout, _ = runCLI(t, Env{Args: []string{"context", "--url", srv.URL}, TTY: true})
	for _, want := range []string{"auth         off", "identity     none: authentication is off", "wf_1  Manual  true", "cred_1  Stripe  httpHeaderAuth"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the human briefing has no %q:\n%s", want, stdout)
		}
	}
}

// Standalone rather than a case of TestSkillsCheckReportsDriftWhenAStampChanges:
// that test checks a dir: target with no server, and the briefing looks in the
// harness directories and needs the read surface stubbed.
func TestContextReportsInstalledSkillsAndTheirDrift(t *testing.T) {
	work, home := skillsTestEnv(t)
	srv := stubAPI(t, newContextStub().routes(t))

	briefing := func() map[string]any {
		t.Helper()
		code, stdout, stderr := skillsCLI(t, home, "context", "--url", srv.URL, "--json")
		if code != ExitOK {
			t.Fatalf("context exited %d: %s%s", code, stdout, stderr)
		}
		section, _ := envelopeData(t, stdout)["skills"].(map[string]any)

		return section
	}

	// Another tool's skill in a harness directory is not this bundle.
	if err := os.MkdirAll(filepath.Join(work, ".claude", "skills", "pine"), 0o755); err != nil {
		t.Fatalf("make a foreign skill directory: %v", err)
	}
	section := briefing()
	if section["installed"] != false || section["drift"] != false || section["bundleVersion"] != float64(skills.SkillsVersion) {
		t.Fatalf("data.skills = %v, want the bundle version and nothing installed", section)
	}
	if installations, _ := section["installations"].([]any); len(installations) != 0 {
		t.Fatalf("data.skills.installations = %v, want none", installations)
	}

	if code, stdout, stderr := skillsCLI(t, home, "skills", "install", "--target", "claude", "--json"); code != ExitOK {
		t.Fatalf("install exited %d: %s%s", code, stdout, stderr)
	}
	section = briefing()
	installations, _ := section["installations"].([]any)
	if section["installed"] != true || section["drift"] != false || len(installations) != 1 {
		t.Fatalf("data.skills = %v, want one installation in sync", section)
	}
	installed, _ := installations[0].(map[string]any)
	if installed["target"] != "claude" || installed["scope"] != "project" || installed["ok"] != true || installed["differences"] != float64(0) {
		t.Fatalf("data.skills.installations[0] = %v, want the claude project copy, in sync", installed)
	}

	// An edited file is the drift `skills check` reports, counted here.
	_, loaded, err := readBundle()
	if err != nil {
		t.Fatalf("read the binary's bundle: %v", err)
	}
	body := filepath.Join(work, ".claude", "skills", loaded[0].Name, "SKILL.md")
	if err := os.WriteFile(body, []byte("edited\n"), 0o644); err != nil {
		t.Fatalf("edit %s: %v", body, err)
	}
	section = briefing()
	installations, _ = section["installations"].([]any)
	installed, _ = installations[0].(map[string]any)
	if section["drift"] != true || installed["ok"] != false || installed["differences"] != float64(1) {
		t.Fatalf("data.skills = %v, want the edited copy reported as one difference", section)
	}
}
