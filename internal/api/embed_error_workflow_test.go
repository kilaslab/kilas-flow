package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// settings.errorWorkflow names a workflow the engine starts when a run fails,
// at its latest revision, active or not. For an embed session it is a
// workflow the document reaches, so it answers to the same confinement as an
// Execute Workflow or Workflow Tool node.

func TestAnEmbedSessionCannotNameASiblingAsItsErrorWorkflow(t *testing.T) {
	handler, _, workflowID := embedServer(t)
	sibling := createWorkflow(t, handler, validManualWorkflow("Sibling, never granted"))
	token := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:write", "workflow:run")

	hostile := validManualWorkflow("Embeddable")
	hostile.Settings = map[string]any{"errorWorkflow": sibling.ID}
	got := embedRequest(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID, workflowDraft(hostile))
	if got.Code != http.StatusForbidden {
		t.Fatalf("save naming a sibling as error workflow = %d, want 403 (body: %s)", got.Code, got.Body)
	}
	if !strings.Contains(got.Body.String(), "settings.errorWorkflow") || !strings.Contains(got.Body.String(), sibling.ID) {
		t.Errorf("the refusal does not name the setting and the workflow: %s", got.Body)
	}
	stored := requestJSON[workflowResource](t, handler, http.MethodGet, "/api/v1/workflows/"+workflowID, nil, http.StatusOK)
	if value := stored.LatestVersion.Document.Settings["errorWorkflow"]; value != nil {
		t.Errorf("a refused save stored errorWorkflow = %v", value)
	}

	// A draft run carries the document in the request, so it is checked too.
	draftRun := embedRequest(t, handler, token, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run",
		map[string]any{"draft": workflowDraft(hostile)})
	if draftRun.Code == http.StatusAccepted {
		t.Errorf("draft run naming a sibling as error workflow = 202, want a refusal (body: %s)", draftRun.Body)
	}
}

func TestAnEmbedSessionCannotRunADraftTheOwnerPointedAtASibling(t *testing.T) {
	handler, _, workflowID := embedServer(t)
	sibling := createWorkflow(t, handler, validManualWorkflow("Sibling"))
	// The session is minted from the published revision, which names no
	// error workflow. The owner then saves a draft that does: the run checks
	// the revision that would execute against the session's grant.
	requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows/"+workflowID+"/activate", nil, http.StatusOK)
	token := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:run")
	draft := validManualWorkflow("Embeddable")
	draft.Settings = map[string]any{"errorWorkflow": sibling.ID}
	requestJSON[workflowResource](t, handler, http.MethodPut, "/api/v1/workflows/"+workflowID, workflowDraft(draft), http.StatusOK)

	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", nil); got.Code != http.StatusForbidden {
		t.Errorf("run of a draft whose error workflow is outside the grant = %d, want 403 (body: %s)", got.Code, got.Body)
	}
}

func TestAnEmbedSessionMayKeepTheErrorWorkflowItsPublishedRevisionNames(t *testing.T) {
	handler, _, workflowID := embedServer(t)
	alerts := createWorkflow(t, handler, validManualWorkflow("Alerts"))
	owner := validManualWorkflow("Embeddable")
	owner.Settings = map[string]any{"errorWorkflow": alerts.ID}
	requestJSON[workflowResource](t, handler, http.MethodPut, "/api/v1/workflows/"+workflowID, workflowDraft(owner), http.StatusOK)
	requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows/"+workflowID+"/activate", nil, http.StatusOK)

	token := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:write", "workflow:run")
	if got := embedRequest(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID, workflowDraft(owner)); got.Code != http.StatusOK {
		t.Fatalf("saving back the published error workflow = %d, want 200 (body: %s)", got.Code, got.Body)
	}
	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/workflows/"+workflowID+"/run", nil); got.Code != http.StatusAccepted {
		t.Errorf("run with the granted error workflow = %d, want 202 (body: %s)", got.Code, got.Body)
	}

	// Naming its own workflow reaches nothing new (the engine refuses to start
	// it), so it is not a confinement question.
	self := validManualWorkflow("Embeddable")
	self.Settings = map[string]any{"errorWorkflow": workflowID}
	if got := embedRequest(t, handler, token, http.MethodPut, "/api/v1/workflows/"+workflowID, workflowDraft(self)); got.Code != http.StatusOK {
		t.Errorf("save naming its own workflow = %d, want 200 (body: %s)", got.Code, got.Body)
	}
}
