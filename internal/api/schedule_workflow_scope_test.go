package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A schedule names a workflow of its own tenant. Any other is not found, the
// same as one that does not exist.
func TestAScheduleNamesAWorkflowOfItsTenant(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme", "birch")
	birchWorkflow := server.createWorkflowAs(t, keys["birch"], "Birch only")
	acmeWorkflow := server.createWorkflowAs(t, keys["acme"], "Acme own")

	for name, workflowID := range map[string]string{
		"another tenant's workflow":      birchWorkflow,
		"a workflow that does not exist": "wf_01a2b3c4d5e6f70809a0b1c2d3e4f5",
	} {
		recorder := server.call(t, http.MethodPost, "/api/v1/schedules", keys["acme"], map[string]any{
			"workflowId": workflowID, "nodeId": "manual", "cron": "0 0 1 1 *", "active": true,
		})
		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s: create status = %d, want 404 (body: %s)", name, recorder.Code, recorder.Body)
		}
	}

	// The caller's own workflow is scheduled as before.
	own := server.call(t, http.MethodPost, "/api/v1/schedules", keys["acme"], map[string]any{
		"workflowId": acmeWorkflow, "nodeId": "manual", "cron": "0 0 1 1 *", "active": true,
	})
	if own.Code != http.StatusCreated {
		t.Fatalf("scheduling the caller's own workflow: status = %d, want 201 (body: %s)", own.Code, own.Body)
	}

	// An update never moves a schedule to another workflow, whatever it names.
	var created struct{ ID string }
	if err := json.Unmarshal(own.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	updated := server.call(t, http.MethodPut, "/api/v1/schedules/"+created.ID, keys["acme"], map[string]any{
		"workflowId": birchWorkflow, "cron": "0 1 1 1 *", "active": false,
	})
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), acmeWorkflow) {
		t.Errorf("an update answers %d %s, want 200 and the workflow as it was", updated.Code, updated.Body)
	}
}
