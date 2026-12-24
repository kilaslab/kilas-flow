package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A step that can only fail switched on without a word, and the first person to
// learn of it was a customer. Activating and publishing both say it now, and
// both still switch the workflow on: the table can be put right on its own.
func TestSwitchingOnNamesTheDataTableStepThatCannotWork(t *testing.T) {
	_, engine := sharedDatastoreDB(t)
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		deps.Datastores = engine
		deps.ActivationAdvisor = nodes.DatastoreAdvice(engine)
	}, "acme")
	key := keys["acme"]
	table := server.callJSON(t, http.MethodPost, "/api/v1/datastores", key, map[string]any{
		"name": "Bookings", "columns": []any{map[string]any{"name": "day", "type": "dateOnly"}},
	}, http.StatusCreated)["id"].(string)

	booking := func(day string) workflow.Document {
		document := validManualWorkflow("Bookings")
		start := document.Nodes[0]
		document.Nodes = append(document.Nodes, workflow.Node{
			ID: "save", Name: "Save booking", Type: nodes.DatastoreNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{
				"resource": "row", "operation": "insert",
				"dataTableId": property.WriteLocator(property.Locator{Mode: "id", Value: table}),
				"columns":     map[string]any{"mappingMode": property.MappingManual, "value": map[string]any{"day": day}},
			},
		})
		document.Connections = append(document.Connections, workflow.Connection{
			ID: "start-save", Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: start.ID, Port: "main"}, Target: workflow.Endpoint{NodeID: "save", Port: "main"},
		})
		return document
	}
	created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", key, workflowDraft(booking("besok")), http.StatusCreated)
	path := "/api/v1/workflows/" + created["id"].(string)
	wrong, _ := firstVersion(t, server, key, created["id"].(string))["id"].(string)

	says := func(answer map[string]any) string {
		t.Helper()
		if active, _ := answer["active"].(bool); !active {
			t.Fatalf("answer = %v, want the workflow active", answer)
		}
		notices, isList := answer["notices"].([]any)
		if !isList {
			t.Fatalf("notices = %#v, want a list", answer["notices"])
		}
		var said []string
		for _, notice := range notices {
			said = append(said, notice.(map[string]any)["nodeId"].(string)+": "+notice.(map[string]any)["message"].(string))
		}
		return strings.Join(said, "\n")
	}
	const want = `save: the column "day" takes a date, and the text "besok" is not that: change it, or this step fails each time it runs`

	if got := says(server.callJSON(t, http.MethodPost, path+"/activate", key, nil, http.StatusOK)); got != want {
		t.Errorf("activate says %q, want %q", got, want)
	}
	server.callJSON(t, http.MethodPut, path, key, workflowDraft(booking("2026-12-24")), http.StatusOK)
	right, _ := firstVersion(t, server, key, created["id"].(string))["id"].(string)
	if got := says(server.callJSON(t, http.MethodPost, path+"/versions/"+right+"/publish", key, nil, http.StatusOK)); got != "" {
		t.Errorf("publishing the version that works says %q, want nothing", got)
	}
	// The advice is about the version that runs, not the one saved last.
	if got := says(server.callJSON(t, http.MethodPost, path+"/versions/"+wrong+"/publish", key, nil, http.StatusOK)); got != want {
		t.Errorf("publishing the older version says %q, want %q", got, want)
	}
}
