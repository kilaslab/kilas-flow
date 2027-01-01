package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/agentmcp"
	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/mcp"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/internal/signin"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The address AI agents connect to. A key is asked for before anything is said,
// and a tool does what the key may do over /api/v1 and no more.

var agentScopes = []string{"workflow:read", "workflow:write", "workflow:run"}

func answersAgents(deps *api.Deps) {
	gate, keys := deps.SignIn, deps.AuthStore
	if gate == nil {
		gate = signin.Fixed(deps.Config.Auth.Enabled)
	}
	deps.Agents = func(router http.Handler) http.Handler {
		return agentmcp.New(agentmcp.Options{API: router, SignIn: gate, Keys: keys, Version: "0.0.0-test"})
	}
}

func ask(server http.Handler, key, method string, params any) *httptest.ResponseRecorder {
	return askAt(server, mcp.HTTPPath, key, method, params)
}

func askAt(server http.Handler, address, key, method string, params any) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	request := httptest.NewRequest(http.MethodPost, address, strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)

	return recorder
}

// use calls one tool and returns the text of its answer.
func use(t *testing.T, server http.Handler, key, tool string, arguments map[string]any) (answer string, failed bool) {
	t.Helper()

	return useAt(t, server, mcp.HTTPPath, key, tool, arguments)
}

func useAt(t *testing.T, server http.Handler, address, key, tool string, arguments map[string]any) (answer string, failed bool) {
	t.Helper()
	if arguments == nil {
		arguments = map[string]any{}
	}
	got := askAt(server, address, key, "tools/call", map[string]any{"name": tool, "arguments": arguments})
	var message struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
		Error *struct{ Message string }
	}
	if err := json.Unmarshal(got.Body.Bytes(), &message); err != nil || got.Code != http.StatusOK || message.Error != nil {
		t.Fatalf("%s = %d %s", tool, got.Code, got.Body)
	}
	for _, part := range message.Result.Content {
		answer += part.Text
	}

	return answer, message.Result.IsError
}

func TestAnAgentIsAnsweredOnlyWithAKeyThatSaysWhatItMayDo(t *testing.T) {
	server, keys := newAuthenticatedAPIWith(t, answersAgents, "acme")
	limited := mintScopedKey(t, server, keys["acme"], "agent", map[string]any{"scopes": agentScopes})
	past := time.Now().Add(-time.Minute)
	_, expired, err := server.store.CreateScopedAPIKey(t.Context(), repository.TenantScope{ID: "acme"}, "old", []embed.Scope{embed.ScopeRead}, "", &past)
	if err != nil {
		t.Fatal(err)
	}

	for name, try := range map[string]struct {
		key  string
		want int
	}{
		"no key":                    {"", http.StatusUnauthorized},
		"not a key":                 {"abc", http.StatusUnauthorized},
		"a key nobody made":         {limited + "x", http.StatusUnauthorized},
		"an expired key":            {expired, http.StatusUnauthorized},
		"the workspace's whole key": {keys["acme"], http.StatusForbidden},
		"a key with scopes":         {limited, http.StatusOK},
	} {
		got := ask(server.handler, try.key, "tools/list", nil)
		if got.Code != try.want {
			t.Errorf("%s = %d %s, want %d", name, got.Code, got.Body, try.want)
		}
		if challenge := got.Header().Get("WWW-Authenticate"); (try.want == http.StatusUnauthorized) != (challenge != "") {
			t.Errorf("%s: WWW-Authenticate = %q", name, challenge)
		}
		if try.want != http.StatusOK && strings.Contains(got.Body.String(), "workflow_create") {
			t.Errorf("%s was told the tools", name)
		}
	}

	// People type a slash at the end.
	slash := httptest.NewRequest(http.MethodPost, mcp.HTTPPath+"/", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	slash.Header.Set("Content-Type", "application/json")
	slash.Header.Set("Authorization", "Bearer "+limited)
	answered := httptest.NewRecorder()
	server.handler.ServeHTTP(answered, slash)
	if answered.Code != http.StatusOK {
		t.Errorf("/mcp/ = %d %s", answered.Code, answered.Body)
	}

	// The browser's own sign-in opens nothing here, so a page can't borrow it.
	request := httptest.NewRequest(http.MethodPost, mcp.HTTPPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(signInAs(t, server, "acme", "owner@acme.example"))
	recorder := httptest.NewRecorder()
	server.handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("a session cookie = %d %s, want 401", recorder.Code, recorder.Body)
	}
}

func TestAServerWithoutSignInAnswersNoAgent(t *testing.T) {
	// Everyone who reaches such a server is its owner. An agent would be too.
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		deps.SignIn = signin.Fixed(config.AuthOff)
		answersAgents(deps)
	}, "acme")
	for _, key := range []string{"", keys["acme"]} {
		got := ask(server.handler, key, "tools/list", nil)
		if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "owner account") {
			t.Errorf("= %d %s, want a refusal that says why", got.Code, got.Body)
		}
	}
}

func TestAgentsCanBeTurnedOff(t *testing.T) {
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		answersAgents(deps)
		deps.Config.MCP.Enabled = false
	}, "acme")
	key := mintScopedKey(t, server, keys["acme"], "agent", map[string]any{"scopes": agentScopes})
	got := ask(server.handler, key, "tools/list", nil)
	if got.Code != http.StatusNotImplemented || !strings.Contains(got.Body.String(), "mcp.enabled") {
		t.Errorf("= %d %s, want 501 naming the setting", got.Code, got.Body)
	}
}

func TestAnAgentWorksInItsOwnWorkspaceOnly(t *testing.T) {
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		answersAgents(deps)
		deps.Workflows = deps.Workflows.(*repository.GORMWorkflowStore).WithSchedules(scheduler.Extract(nodes.ScheduleType), scheduler.Next)
	}, "acme", "globex")
	acme := mintScopedKey(t, server, keys["acme"], "agent", map[string]any{"scopes": agentScopes})
	globex := mintScopedKey(t, server, keys["globex"], "agent", map[string]any{"scopes": agentScopes})
	reader := mintScopedKey(t, server, keys["acme"], "reader", map[string]any{"scopes": []string{"workflow:read"}})

	document := workflowDraft(documentReferencing("Daily post"))
	created, failed := use(t, server.handler, acme, "workflow_create", map[string]any{"document": document})
	if failed {
		t.Fatalf("workflow_create = %s", created)
	}
	var answer struct{ Data struct{ ID string } }
	if err := json.Unmarshal([]byte(created), &answer); err != nil || answer.Data.ID == "" {
		t.Fatalf("workflow_create = %s", created)
	}
	id := answer.Data.ID

	if got, failed := use(t, server.handler, acme, "context", nil); failed || !strings.Contains(got, "run workflows") {
		t.Errorf("context = %s", got)
	}
	if got, failed := use(t, server.handler, acme, "workflow_get", map[string]any{"workflow_id": id}); failed || !strings.Contains(got, "Daily post") {
		t.Errorf("its own workflow = %s", got)
	}
	if got, failed := use(t, server.handler, globex, "workflow_get", map[string]any{"workflow_id": id}); !failed || strings.Contains(got, "Daily post") {
		t.Errorf("another workspace read it: %s", got)
	}
	if got, _ := use(t, server.handler, globex, "workflow_list", nil); strings.Contains(got, id) {
		t.Errorf("another workspace lists it: %s", got)
	}
	// A run links the run, and the workflow a person switches on.
	if got, _ := use(t, server.handler, acme, "run", map[string]any{"workflow_id": id}); !strings.Contains(got, "/app/workflows/"+id) || !strings.Contains(got, "/executions/exec_") {
		t.Errorf("run links %s", got)
	}
	// Reading is all a reader does, whatever tools it is offered.
	if got, failed := use(t, server.handler, reader, "workflow_create", map[string]any{"document": document}); !failed {
		t.Errorf("a reader created a workflow: %s", got)
	}
	// Making a workflow live is a person's decision.
	if got, failed := use(t, server.handler, acme, "workflow_activate", map[string]any{"workflow_id": id, "confirm": true}); !failed {
		t.Errorf("the key switched a workflow on: %s", got)
	}

	// Unless the owner let the agent switch what it makes.
	trusted := mintScopedKey(t, server, keys["acme"], "trusted", map[string]any{"scopes": append([]string{"workflow:activate"}, agentScopes...)})
	created, _ = use(t, server.handler, trusted, "workflow_create", map[string]any{"document": document})
	if err := json.Unmarshal([]byte(created), &answer); err != nil {
		t.Fatal(err)
	}
	if got, failed := use(t, server.handler, trusted, "workflow_activate", map[string]any{"workflow_id": answer.Data.ID, "confirm": true}); failed || !strings.Contains(got, `"active":true`) {
		t.Errorf("a key that may switch its own workflow on = %s", got)
	}
	// The answer says when it runs, and what would stop it.
	scheduled := map[string]any{
		"schemaVersion": 1, "name": "Every morning", "settings": map[string]any{"timezone": "Asia/Jakarta"},
		"nodes": []any{
			map[string]any{"id": "start", "name": "At nine", "type": "kilasflow.schedule", "typeVersion": 1, "position": map[string]any{"x": 0, "y": 0},
				"parameters": map[string]any{"rule": map[string]any{"interval": []any{map[string]any{"field": "cronExpression", "expression": "0 9 * * *"}}}}},
			map[string]any{"id": "post", "name": "Post it", "type": "kilasflow.httpRequest", "typeVersion": 1, "position": map[string]any{"x": 240, "y": 0},
				"parameters": map[string]any{"method": "POST", "url": "https://example.com/posts", "authentication": "genericCredentialType", "genericAuthType": "httpHeaderAuth"}},
		},
		"connections": []any{map[string]any{"id": "c1", "kind": "main", "source": map[string]any{"nodeId": "start", "port": "main"}, "target": map[string]any{"nodeId": "post", "port": "main"}}},
	}
	created, _ = use(t, server.handler, trusted, "workflow_create", map[string]any{"document": scheduled})
	if err := json.Unmarshal([]byte(created), &answer); err != nil || !strings.Contains(created, "has none, so a run stops there") {
		t.Fatalf("a save says nothing of the missing credential: %s", created)
	}
	live, _ := use(t, server.handler, trusted, "workflow_activate", map[string]any{"workflow_id": answer.Data.ID, "confirm": true})
	for _, want := range []string{`"nextRuns":[{"at":"`, "T09:00:00+07:00", "has none, so a run stops there"} {
		if !strings.Contains(live, want) {
			t.Errorf("switching it on doesn't say %q: %s", want, live)
		}
	}
	if got, _ := use(t, server.handler, trusted, "workflow_activate", map[string]any{"workflow_id": answer.Data.ID}); !strings.Contains(got, "confirm: true") || strings.Contains(got, "--yes") {
		t.Errorf("without consent = %s", got)
	}
	if got, failed := use(t, server.handler, trusted, "workflow_activate", map[string]any{"workflow_id": id, "confirm": true}); !failed || !strings.Contains(got, "made itself") {
		t.Errorf("it switched on a workflow it did not make: %s", got)
	}

	// A key held to one workflow stays held to it.
	other := server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["acme"], workflowDraft(documentReferencing("Other")), http.StatusCreated)["id"].(string)
	bound := mintScopedKey(t, server, keys["acme"], "bound", map[string]any{"scopes": []string{"workflow:read"}, "workflowId": id})
	if got, failed := use(t, server.handler, bound, "workflow_get", map[string]any{"workflow_id": id}); failed {
		t.Errorf("the bound workflow = %s", got)
	}
	if got, failed := use(t, server.handler, bound, "workflow_get", map[string]any{"workflow_id": other}); !failed {
		t.Errorf("a bound key read another workflow: %s", got)
	}

	// A revoked key ends at once.
	listed, err := server.store.ListAPIKeys(t.Context(), repository.TenantScope{ID: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range listed {
		if key.Label == "agent" {
			if _, err := server.store.RevokeAPIKey(t.Context(), repository.TenantScope{ID: "acme"}, key.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := ask(server.handler, acme, "tools/list", nil); got.Code != http.StatusUnauthorized {
		t.Errorf("a revoked key = %d %s", got.Code, got.Body)
	}
}

// /mcp?tools=all is every command a key with scopes may run. The key does no
// more with it than it does over /api/v1.
func TestAKeyCanAskForEveryToolItMayUse(t *testing.T) {
	const everything = mcp.HTTPPath + "?tools=all"
	server, keys := newAuthenticatedAPIWith(t, answersAgents, "acme")
	writer := mintScopedKey(t, server, keys["acme"], "agent", map[string]any{"scopes": agentScopes})
	reader := mintScopedKey(t, server, keys["acme"], "reader", map[string]any{"scopes": []string{"workflow:read"}})

	few, all := ask(server.handler, writer, "tools/list", nil).Body.String(), askAt(server.handler, everything, writer, "tools/list", nil).Body.String()
	for _, tool := range []string{`"variable_create"`, `"schedule_create"`, `"workflow_restore"`, `"node_schema"`, `"endpoint_list"`} {
		if strings.Contains(few, tool) || !strings.Contains(all, tool) {
			t.Errorf("%s: in the short list %t, in the whole one %t", tool, strings.Contains(few, tool), strings.Contains(all, tool))
		}
	}
	for _, tool := range []string{`"workflow_delete"`, `"credential_create"`, `"api_key_create"`, `"tenant_list"`, `"pack_install"`, `"auth_login"`, `"auth_logout"`} {
		if strings.Contains(all, tool) {
			t.Errorf("%s is offered, and no key with scopes may do it", tool)
		}
	}

	variable := map[string]any{"variable_key": "REGION", "value": "id-jkt", "confirm": true}
	if got, failed := useAt(t, server.handler, everything, writer, "variable_create", variable); failed {
		t.Errorf("variable_create = %s", got)
	}
	if got, failed := useAt(t, server.handler, everything, reader, "variable_create", variable); !failed {
		t.Errorf("a reader made a variable: %s", got)
	}

	hook := workflow.Node{ID: "hook", Name: "Hook", Type: "kilasflow.webhook", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"path": "orders", "httpMethod": "POST"}}
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", writer, workflowDraft(documentReferencing("Orders", hook)), http.StatusCreated)
	for _, address := range []string{mcp.HTTPPath, everything} {
		if got, failed := useAt(t, server.handler, address, writer, "workflow_webhooks", map[string]any{"workflow_id": created["id"]}); failed || !strings.Contains(got, `"url":"http`) {
			t.Errorf("%s: a webhook is not given with its whole address: %s", address, got)
		}
	}

	if got := askAt(server.handler, mcp.HTTPPath+"?tools=some", writer, "tools/list", nil); got.Code != http.StatusBadRequest {
		t.Errorf("tools=some = %d %s, want 400", got.Code, got.Body)
	}
	if got := askAt(server.handler, everything, keys["acme"], "tools/list", nil); got.Code != http.StatusForbidden {
		t.Errorf("the workspace's whole key = %d, want 403", got.Code)
	}
}

func TestAnAgentOfATenantKeepsTheTenantsLimits(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{}, answersAgents)
	settingsPatch(t, server, keys[repository.OperatorTenantID], "acme", `{"settings":{"nodes":{"deny":["`+hideableType+`"]}}}`, http.StatusOK)

	owner := mintScopedKey(t, server, keys["owner"], "agent", map[string]any{"scopes": agentScopes})
	tenant := mintScopedKey(t, server, keys["acme"], "agent", map[string]any{"scopes": agentScopes})

	// What was turned off for the tenant isn't described to it.
	if got, failed := use(t, server.handler, owner, "node_describe", map[string]any{"node_type": hideableType}); failed {
		t.Fatalf("the owner's workspace has the node: %s", got)
	}
	if got, failed := use(t, server.handler, tenant, "node_describe", map[string]any{"node_type": hideableType}); !failed {
		t.Errorf("the tenant was described a node it doesn't have: %s", got)
	}
	// Execute Command runs programs on the server, and no limited key saves
	// one: not a tenant's, and not the server's own workspace's either.
	document := workflowDraft(documentReferencing("Commands", executeCommandNode()))
	for name, key := range map[string]string{"owner": owner, "tenant": tenant} {
		if got, failed := use(t, server.handler, key, "workflow_create", map[string]any{"document": document}); !failed {
			t.Errorf("%s: an agent saved %s: %s", name, nodes.ExecuteCommandNodeType, got)
		}
	}
}

func TestNobodyCanHoldEveryCall(t *testing.T) {
	release, entered := make(chan struct{}), make(chan struct{}, 64)
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[]}`))
	})
	server, keys := newAuthenticatedAPIWith(t, nil, "acme", "globex")
	agent := mintScopedKey(t, server, keys["acme"], "agent", map[string]any{"scopes": agentScopes})
	second := mintScopedKey(t, server, keys["acme"], "second", map[string]any{"scopes": agentScopes})
	third := mintScopedKey(t, server, keys["acme"], "third", map[string]any{"scopes": agentScopes})
	other := mintScopedKey(t, server, keys["globex"], "other", map[string]any{"scopes": agentScopes})
	handler := agentmcp.New(agentmcp.Options{API: slow, Keys: server.store, Version: "0.0.0-test"})

	call := map[string]any{"name": "workflow_list", "arguments": map[string]any{}}
	var waiting sync.WaitGroup
	for range 8 {
		waiting.Go(func() { ask(handler, agent, "tools/call", call) })
	}
	for range 8 {
		<-entered
	}
	got := ask(handler, agent, "tools/call", call)
	if got.Code != http.StatusTooManyRequests || got.Header().Get("Retry-After") == "" {
		t.Errorf("the ninth call = %d %s", got.Code, got.Body)
	}
	// Another key works meanwhile, though not as many as a workspace likes.
	for range 8 {
		waiting.Go(func() { ask(handler, second, "tools/call", call) })
	}
	for range 8 {
		<-entered
	}
	if got := ask(handler, third, "ping", nil); got.Code != http.StatusTooManyRequests || !strings.Contains(got.Body.String(), "workspace") {
		t.Errorf("the seventeenth call of a workspace = %d %s", got.Code, got.Body)
	}
	if got := ask(handler, other, "ping", nil); got.Code != http.StatusOK {
		t.Errorf("another workspace = %d %s", got.Code, got.Body)
	}
	close(release)
	waiting.Wait()
	if got := ask(handler, agent, "ping", nil); got.Code != http.StatusOK {
		t.Errorf("afterwards = %d %s", got.Code, got.Body)
	}
}

func TestAKeyRevokedDuringACallEndsThere(t *testing.T) {
	var requests atomic.Int32
	var revoke func()
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		keys := deps.AuthStore
		deps.Agents = func(router http.Handler) http.Handler {
			counted := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				router.ServeHTTP(w, r)
				if requests.Add(1) == 1 {
					revoke()
				}
			})

			return agentmcp.New(agentmcp.Options{API: counted, Keys: keys, Version: "0.0.0-test"})
		}
	}, "acme")
	agent := mintScopedKey(t, server, keys["acme"], "agent", map[string]any{"scopes": agentScopes})
	revoke = func() {
		listed, err := server.store.ListAPIKeys(t.Context(), repository.TenantScope{ID: "acme"})
		if err != nil {
			t.Error(err)
		}
		for _, key := range listed {
			if key.Label == "agent" {
				if _, err := server.store.RevokeAPIKey(t.Context(), repository.TenantScope{ID: "acme"}, key.ID); err != nil {
					t.Error(err)
				}
			}
		}
	}

	// context reads several things, one request each.
	got, _ := use(t, server.handler, agent, "context", nil)
	if requests.Load() != 1 || !strings.Contains(got, "revoked or has expired") {
		t.Errorf("after %d requests: %s", requests.Load(), got)
	}
}

func TestHealthSaysWhetherAgentsAreAnswered(t *testing.T) {
	open := func(deps *api.Deps) { deps.SignIn = signin.Fixed(config.AuthOff) }
	off := func(deps *api.Deps) { deps.Config.MCP.Enabled = false }
	for name, try := range map[string]struct {
		adjust func(*api.Deps)
		want   bool
	}{
		"on":                 {func(*api.Deps) {}, true},
		"turned off":         {off, false},
		"nobody signs in":    {open, false},
		"neither of the two": {func(deps *api.Deps) { open(deps); off(deps) }, false},
	} {
		server, _ := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
			try.adjust(deps)
			answersAgents(deps)
		}, "acme")
		got := server.call(t, http.MethodGet, "/api/v1/health", "", nil)
		var health struct{ AnswersAgents *bool }
		if err := json.Unmarshal(got.Body.Bytes(), &health); err != nil || health.AnswersAgents == nil || *health.AnswersAgents != try.want {
			t.Errorf("%s = %d %s, want answersAgents %v", name, got.Code, got.Body, try.want)
		}
	}
}
