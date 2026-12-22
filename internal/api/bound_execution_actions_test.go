package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A caller held to one workflow (a scoped key minted for it, or an embed
// session) may READ a sub-workflow run its own run started, so an embedded
// editor can show why a child failed. It may not ACT on that run: a retry of a
// sub-workflow run queues a top-level run of the child's workflow, which
// POST /workflows/{child}/run refuses the same caller. These tests hold both
// halves, and the tenant key's unchanged reach.

// seedSubworkflowRun writes a sub-workflow run of childWorkflowID whose parent
// is parentID, with the given status, as StartChild leaves it.
func seedSubworkflowRun(t *testing.T, executions *repository.GORMExecutionStore, tenantID, childWorkflowID, childVersionID, parentID string, status execution.Status) execution.Record {
	t.Helper()
	startedAt := time.Now().UTC().Add(-time.Second)
	record := execution.Record{
		WorkflowID: childWorkflowID, WorkflowVersionID: childVersionID, ParentExecutionID: parentID,
		Status: status, Trigger: execution.TriggerSubworkflow, StartedAt: startedAt,
	}
	if status != execution.StatusRunning && status != execution.StatusQueued {
		finishedAt := time.Now().UTC()
		record.FinishedAt = &finishedAt
	}
	created, err := executions.Create(context.Background(), repository.TenantScope{ID: tenantID}, record)
	if err != nil {
		t.Fatalf("seed a sub-workflow execution: %v", err)
	}
	return created
}

func latestVersionOf(t *testing.T, server *authenticatedAPI, key, workflowID string) string {
	t.Helper()
	stored := server.callJSON(t, http.MethodGet, "/api/v1/workflows/"+workflowID, key, nil, http.StatusOK)
	latest, _ := stored["latestVersion"].(map[string]any)
	versionID, _ := latest["id"].(string)
	if versionID == "" {
		t.Fatalf("workflow %q has no latest version", workflowID)
	}
	return versionID
}

func TestABoundKeyReadsButCannotRetryCancelOrDeleteAChildRunOfAnotherWorkflow(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	tenantKey := keys["acme"]
	mine := server.createWorkflowAs(t, tenantKey, "Bound parent")
	sibling := server.createWorkflowAs(t, tenantKey, "Sibling, never granted")
	siblingVersion := latestVersionOf(t, server, tenantKey, sibling)

	parent := server.seedExecution(t, "acme", tenantKey, mine)
	finishedChild := seedSubworkflowRun(t, server.executions, "acme", sibling, siblingVersion, parent.ID, execution.StatusFailed)
	runningChild := seedSubworkflowRun(t, server.executions, "acme", sibling, siblingVersion, parent.ID, execution.StatusRunning)

	bound := mintScopedKey(t, server, tenantKey, "bound runner", map[string]any{
		"scopes": []string{"workflow:read", "workflow:run"}, "workflowId": mine,
	})

	// Reading through ancestry stays allowed.
	server.callJSON(t, http.MethodGet, "/api/v1/executions/"+finishedChild.ID, bound, nil, http.StatusOK)

	for name, body := range map[string]any{"pinned revision": nil, "current revision": map[string]any{"useCurrentRevision": true}} {
		got := server.call(t, http.MethodPost, "/api/v1/executions/"+finishedChild.ID+"/retry", bound, body)
		if got.Code != http.StatusNotFound {
			t.Errorf("retry of a child run (%s) = %d, want 404 (body: %s)", name, got.Code, got.Body)
		}
	}
	if got := server.call(t, http.MethodPost, "/api/v1/executions/"+runningChild.ID+"/cancel", bound, nil); got.Code != http.StatusNotFound {
		t.Errorf("cancel of a running child run = %d, want 404 (body: %s)", got.Code, got.Body)
	}
	if got := server.call(t, http.MethodDelete, "/api/v1/executions/"+finishedChild.ID, bound, nil); got.Code < 400 {
		t.Errorf("delete of a child run = %d, want a refusal (body: %s)", got.Code, got.Body)
	}

	// Nothing was started, stopped or removed.
	still, err := server.executions.Get(context.Background(), repository.TenantScope{ID: "acme"}, runningChild.ID)
	if err != nil || still.Status != execution.StatusRunning {
		t.Errorf("running child after the refused cancel: status %q, err %v; want running", still.Status, err)
	}
	if _, err := server.executions.Get(context.Background(), repository.TenantScope{ID: "acme"}, finishedChild.ID); err != nil {
		t.Errorf("finished child after the refused delete: %v, want it kept", err)
	}
	listed := server.callJSON(t, http.MethodGet, "/api/v1/executions?workflowId="+sibling, tenantKey, nil, http.StatusOK)
	if items, _ := listed["items"].([]any); len(items) != 2 {
		t.Errorf("sibling runs after the refused calls = %d, want the 2 seeded (no retry queued)", len(items))
	}

	// The key's own runs are still its to retry.
	server.callJSON(t, http.MethodPost, "/api/v1/executions/"+parent.ID+"/retry", bound, nil, http.StatusCreated)
}

func TestTheTenantKeyCanStillRetryAChildRun(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	tenantKey := keys["acme"]
	mine := server.createWorkflowAs(t, tenantKey, "Parent")
	sibling := server.createWorkflowAs(t, tenantKey, "Child")
	parent := server.seedExecution(t, "acme", tenantKey, mine)
	child := seedSubworkflowRun(t, server.executions, "acme", sibling, latestVersionOf(t, server, tenantKey, sibling), parent.ID, execution.StatusFailed)

	// An unbound key is the tenant itself: nothing here narrows it.
	server.callJSON(t, http.MethodPost, "/api/v1/executions/"+child.ID+"/retry", tenantKey, nil, http.StatusCreated)
}

func TestAnEmbedSessionReadsButCannotRetryOrCancelASiblingsChildRun(t *testing.T) {
	handler, _, workflowID, executions := embedServerWithExecutions(t)
	sibling := createWorkflow(t, handler, validManualWorkflow("Sibling"))
	tenant := repository.TenantScope{ID: repository.DefaultTenantID}

	finishedAt := time.Now().UTC()
	parent, err := executions.Create(context.Background(), tenant, execution.Record{
		WorkflowID: workflowID, WorkflowVersionID: mustVersionID(t, handler, workflowID),
		Status: execution.StatusSucceeded, Trigger: execution.TriggerManual,
		StartedAt: finishedAt.Add(-time.Minute), FinishedAt: &finishedAt,
	})
	if err != nil {
		t.Fatalf("seed the parent: %v", err)
	}
	child := seedSubworkflowRun(t, executions, repository.DefaultTenantID, sibling.ID, sibling.LatestVersion.ID, parent.ID, execution.StatusFailed)
	running := seedSubworkflowRun(t, executions, repository.DefaultTenantID, sibling.ID, sibling.LatestVersion.ID, parent.ID, execution.StatusRunning)

	token := mintEmbedSession(t, handler, workflowID, "workflow:read", "workflow:run")
	if got := embedRequest(t, handler, token, http.MethodGet, "/api/v1/executions/"+child.ID, nil); got.Code != http.StatusOK {
		t.Fatalf("embed read of its own child run = %d, want 200 (body: %s)", got.Code, got.Body)
	}
	for name, body := range map[string]any{"pinned revision": nil, "current revision": map[string]any{"useCurrentRevision": true}} {
		if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/executions/"+child.ID+"/retry", body); got.Code != http.StatusNotFound {
			t.Errorf("embed retry of a sibling's child run (%s) = %d, want 404 (body: %s)", name, got.Code, got.Body)
		}
	}
	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/executions/"+running.ID+"/cancel", nil); got.Code != http.StatusNotFound {
		t.Errorf("embed cancel of a sibling's running child run = %d, want 404 (body: %s)", got.Code, got.Body)
	}
	if still, err := executions.Get(context.Background(), tenant, running.ID); err != nil || still.Status != execution.StatusRunning {
		t.Errorf("running child after the refused cancel: status %q, err %v; want running", still.Status, err)
	}

	// Its own run is still its to retry.
	if got := embedRequest(t, handler, token, http.MethodPost, "/api/v1/executions/"+parent.ID+"/retry", nil); got.Code != http.StatusCreated {
		t.Errorf("embed retry of its own run = %d, want 201 (body: %s)", got.Code, got.Body)
	}
}

// A run started in the background names the workflow and run that started it.
// A caller held to the started workflow is told that a workflow did, not which.
func TestABoundKeyDoesNotLearnWhichWorkflowStartedItsRun(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	tenantKey := keys["acme"]
	mine := server.createWorkflowAs(t, tenantKey, "Job")
	caller := server.createWorkflowAs(t, tenantKey, "Payroll")
	run, _, err := server.executions.StartChild(context.Background(), repository.TenantScope{ID: "acme"}, repository.ChildExecution{
		WorkflowID: mine, LatestRevision: true, ParentExecutionID: "exec_caller", ParentWorkflowID: caller, Queued: true, Input: []byte(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	bound := mintScopedKey(t, server, tenantKey, "bound reader", map[string]any{"scopes": []string{"workflow:read"}, "workflowId": mine})
	for key, want := range map[string][]any{tenantKey: {"workflow", "exec_caller", "Payroll"}, bound: {"workflow", nil, nil}} {
		listed := server.callJSON(t, http.MethodGet, "/api/v1/executions?workflowId="+mine, key, nil, http.StatusOK)["items"].([]any)
		if len(listed) != 1 {
			t.Fatalf("listed %d runs, want 1", len(listed))
		}
		single := server.callJSON(t, http.MethodGet, "/api/v1/executions/"+run.ID, key, nil, http.StatusOK)
		for where, got := range map[string]map[string]any{"list": listed[0].(map[string]any), "detail": single} {
			if got["actorKind"] != want[0] || got["actorId"] != want[1] || got["actorLabel"] != want[2] {
				t.Errorf("%s: %v by %v (%v), want %v", where, got["actorKind"], got["actorId"], got["actorLabel"], want)
			}
		}
	}
}
