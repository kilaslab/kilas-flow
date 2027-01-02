package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Python is an experiment of the server's owner: whoever a workflow of theirs is
// embedded for has none of it, switched on or not.
func TestAnEmbedSessionOfTheOwnerHasNoPython(t *testing.T) {
	server, keys := commandsAPI(t, node.AvailabilityRules{}, func(deps *api.Deps) {
		if err := deps.NodeRegistry.SwitchOn(nodes.PyCodeNodeType); err != nil {
			t.Fatal(err)
		}
	})
	python := workflow.Node{ID: "py", Name: "Sum", Type: nodes.PyCodeNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"mode": nodes.CodeModeAllItems, "pythonCode": "return _items"}}
	draft := workflowDraft(documentReferencing("Embedded", python))
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["owner"], draft, http.StatusCreated)
	id, _ := created["id"].(string)
	path := "/api/v1/workflows/" + id
	server.callJSON(t, http.MethodPost, path+"/activate", keys["owner"], nil, http.StatusOK)
	token := mintEmbedSessionAs(t, server, keys["owner"], id, "workflow:read", "workflow:write", "workflow:run", "workflow:publish")

	picker := embedRequest(t, server.handler, token, http.MethodGet, "/api/v1/node-types", nil)
	if picker.Code != http.StatusOK || strings.Contains(picker.Body.String(), nodes.PyCodeNodeType) {
		t.Errorf("the picker of an embed session: %d, holds the node: %v", picker.Code, strings.Contains(picker.Body.String(), nodes.PyCodeNodeType))
	}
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
	for _, tenant := range []string{"acme", "Owner"} {
		if types, _ := catalogueTypes(t, server, keys[tenant]); containsType(types, nodes.PyCodeNodeType) {
			t.Errorf("%s is offered Python", tenant)
		}
	}
}
