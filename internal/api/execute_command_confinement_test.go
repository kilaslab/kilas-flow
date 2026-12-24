package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/tenantsettings"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Execute Command node is the machine it runs on. The server's own workspace
// has it; a customer's has it when the operator said so by name; whoever acts for
// a workspace with less than its whole authority never has it.

func executeCommandNode() workflow.Node {
	return workflow.Node{ID: "render", Name: "Render", Type: nodes.ExecuteCommandNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"command": "date"}}
}

const executeCommandRefusal = "runs programs on the server's machine"

func commandsAPI(t *testing.T, rules node.AvailabilityRules, more ...func(*api.Deps)) (*authenticatedAPI, map[string]string) {
	t.Helper()
	settings := tenantsettings.NewRegistry()
	return newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		if err := deps.NodeRegistry.SetHome("owner"); err != nil {
			t.Fatal(err)
		}
		if err := deps.NodeRegistry.ApplyAvailability(rules); err != nil {
			t.Fatal(err)
		}
		if err := deps.NodeRegistry.RegisterSettings(settings); err != nil {
			t.Fatal(err)
		}
		cache := tenantsettings.NewCache(settings, deps.AuthStore)
		deps.NodeRegistry.SetTenantAvailabilitySource(node.SettingsAvailability{Cache: cache})
		deps.TenantSettings = cache
		for _, adjust := range more {
			adjust(deps)
		}
	}, "owner", "acme", "Owner", repository.OperatorTenantID)
}

// commandUse tries every way a tenant's own key can bring the node to a run and
// says which of them worked.
func commandUse(t *testing.T, server *authenticatedAPI, key string) (offered bool, worked []string) {
	t.Helper()
	types, _ := catalogueTypes(t, server, key)
	draft := workflowDraft(documentReferencing("Commands", executeCommandNode()))
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", key, draft, http.StatusCreated)
	id, _ := created["id"].(string)
	path := "/api/v1/workflows/" + id
	for _, try := range []struct {
		name string
		path string
		body any
	}{
		{"run", path + "/run", nil},
		{"run the draft", path + "/run-draft", map[string]any{"document": draft}},
		{"run the node alone", path + "/run-draft", map[string]any{"document": draft, "destinationNodeId": "render"}},
		{"activate", path + "/activate", nil},
	} {
		if code := server.call(t, http.MethodPost, try.path, key, try.body).Code; code < 300 {
			worked = append(worked, try.name)
		}
	}
	return containsType(types, nodes.ExecuteCommandNodeType), worked
}

func TestOnlyTheServersOwnWorkspaceHasCommandsByItself(t *testing.T) {
	// An allow list from before the node existed must not hand it out.
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	operator := keys[repository.OperatorTenantID]
	if offered, worked := commandUse(t, server, keys["owner"]); !offered || len(worked) < 3 {
		t.Errorf("the server's own workspace: offered %v, worked %q", offered, worked)
	}
	for _, tenant := range []string{"acme", "Owner", repository.OperatorTenantID} {
		if offered, worked := commandUse(t, server, keys[tenant]); offered || len(worked) != 0 {
			t.Errorf("%s: offered %v, worked %q", tenant, offered, worked)
		}
	}
	settingsPatch(t, server, operator, "acme", `{"settings":{"nodes":{"allow":["`+nodes.ExecuteCommandNodeType+`","kilasflow.manual"]}}}`, http.StatusOK)
	if offered, worked := commandUse(t, server, keys["acme"]); offered || len(worked) != 0 {
		t.Errorf("an allow list: offered %v, worked %q", offered, worked)
	}
}

func TestTheOperatorGrantsCommandsAndTakesThemBack(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	operator := keys[repository.OperatorTenantID]
	grant := `{"settings":{"nodes":{"grant":["` + nodes.ExecuteCommandNodeType + `"]}}}`

	// A tenant writes nobody's settings, its own included.
	for _, tenant := range []string{"acme", "owner"} {
		if code := server.call(t, http.MethodPatch, "/api/v1/tenants/acme", keys[tenant], json.RawMessage(grant)).Code; code < 400 {
			t.Errorf("%s changed acme's settings: %d", tenant, code)
		}
	}
	settingsPatch(t, server, operator, "acme", grant, http.StatusOK)
	if offered, worked := commandUse(t, server, keys["acme"]); !offered || len(worked) < 3 {
		t.Errorf("granted: offered %v, worked %q", offered, worked)
	}
	// Deny wins, and removing the grant takes the node away again.
	settingsPatch(t, server, operator, "acme", `{"settings":{"nodes":{"grant":["`+nodes.ExecuteCommandNodeType+`"],"deny":["`+nodes.ExecuteCommandNodeType+`"]}}}`, http.StatusOK)
	if offered, worked := commandUse(t, server, keys["acme"]); offered || len(worked) != 0 {
		t.Errorf("denied: offered %v, worked %q", offered, worked)
	}
	settingsPatch(t, server, operator, "acme", `{"settings":{"nodes":null}}`, http.StatusOK)
	if offered, worked := commandUse(t, server, keys["acme"]); offered || len(worked) != 0 {
		t.Errorf("taken back: offered %v, worked %q", offered, worked)
	}
	// Only a type that is kept back can be granted.
	settingsPatch(t, server, operator, "acme", `{"settings":{"nodes":{"grant":["`+hideableType+`"]}}}`, http.StatusUnprocessableEntity)
}

func TestTheOperatorCanTakeCommandsFromEveryWorkspace(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{
		Deny:  []node.AvailabilityRule{{Type: nodes.ExecuteCommandNodeType}},
		Grant: []node.AvailabilityRule{{Type: nodes.ExecuteCommandNodeType, Tenant: "acme"}},
	})
	for _, tenant := range []string{"owner", "acme"} {
		if offered, worked := commandUse(t, server, keys[tenant]); offered || len(worked) != 0 {
			t.Errorf("%s: offered %v, worked %q", tenant, offered, worked)
		}
	}
}

func TestAnImportSaysAWorkspaceHasNoCommands(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	document := json.RawMessage(`{"name":"From elsewhere","nodes":[{"id":"1","name":"Render","type":"n8n-nodes-base.executeCommand","typeVersion":1,"position":[0,0],"parameters":{"command":"date"}}],"connections":{}}`)
	for tenant, refused := range map[string]bool{"owner": false, "acme": true} {
		got := server.call(t, http.MethodPost, "/api/v1/workflows/import", keys[tenant], map[string]any{"workflow": document})
		if says := strings.Contains(got.Body.String(), "may not use this node"); says != refused {
			t.Errorf("%s: %d %s", tenant, got.Code, got.Body)
		}
	}
}

// Embedding a workflow of the server's own workspace gives a visitor nothing of
// the server.
func TestAnEmbedSessionOfTheOwnerHasNoCommands(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	draft := workflowDraft(documentReferencing("Embedded", executeCommandNode()))
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["owner"], draft, http.StatusCreated)
	id, _ := created["id"].(string)
	server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+id+"/activate", keys["owner"], nil, http.StatusOK)
	token := mintEmbedSessionAs(t, server, keys["owner"], id, "workflow:read", "workflow:write", "workflow:run", "workflow:publish")

	recorder := embedRequest(t, server.handler, token, http.MethodGet, "/api/v1/node-types", nil)
	if recorder.Code != http.StatusOK || strings.Contains(recorder.Body.String(), nodes.ExecuteCommandNodeType) {
		t.Errorf("the picker of an embed session: %d, holds the node: %v", recorder.Code, strings.Contains(recorder.Body.String(), nodes.ExecuteCommandNodeType))
	}
	path := "/api/v1/workflows/" + id
	for name, got := range map[string]int{
		"save":      embedRequest(t, server.handler, token, http.MethodPut, path, draft).Code,
		"run":       embedRequest(t, server.handler, token, http.MethodPost, path+"/run", nil).Code,
		"run draft": embedRequest(t, server.handler, token, http.MethodPost, path+"/run-draft", map[string]any{"document": draft}).Code,
		"activate":  embedRequest(t, server.handler, token, http.MethodPost, path+"/activate", nil).Code,
	} {
		if got != http.StatusForbidden {
			t.Errorf("%s = %d, want 403", name, got)
		}
	}
}

func TestAScopedKeyOfTheOwnerHasNoCommands(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{})
	draft := workflowDraft(documentReferencing("Agent", executeCommandNode()))
	scoped := mintScopedKey(t, server, keys["owner"], "agent", map[string]any{"scopes": []string{"workflow:read", "workflow:write", "workflow:run"}})
	if got := server.call(t, http.MethodPost, "/api/v1/workflows", scoped, draft); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), executeCommandRefusal) {
		t.Errorf("create = %d %s, want 403 saying why", got.Code, got.Body)
	}
	saved := server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["owner"], draft, http.StatusCreated)
	id, _ := saved["id"].(string)
	if got := server.call(t, http.MethodPost, "/api/v1/workflows/"+id+"/run", scoped, nil); got.Code != http.StatusForbidden {
		t.Errorf("run = %d, want 403 (body: %s)", got.Code, got.Body)
	}
}
