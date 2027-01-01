package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// The Overview page's figures (FEAT-a3dwj2). Standalone rather than a case of
// TestTwoTenantsCannotReachEachOthersData, which holds the overview's tenant
// isolation: this one needs executions seeded at chosen times and in chosen
// statuses, which that test's single finished run cannot stand in for.
func TestTheOverviewCountsTheTenantAndTheLastDayOfExecutions(t *testing.T) {
	server, keys := newAuthenticatedAPI(t, "acme")
	key := keys["acme"]

	// A new install is all zeroes, with an empty list rather than a null.
	empty := server.callJSON(t, http.MethodGet, "/api/v1/overview", key, nil, http.StatusOK)
	runs, _ := empty["executions"].(map[string]any)
	if failures, present := runs["recentFailures"].([]any); !present || len(failures) != 0 {
		t.Errorf("recentFailures on a new install = %#v, want an empty array", runs["recentFailures"])
	}
	if runs["total"] != float64(0) || runs["windowHours"] != float64(24) {
		t.Errorf("executions on a new install = %#v, want none over a 24-hour window", runs)
	}

	active := server.createWorkflowAs(t, key, "Nightly sync")
	server.createWorkflowAs(t, key, "Draft")
	server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+active+"/activate", key, nil, http.StatusOK)
	server.callJSON(t, http.MethodPost, "/api/v1/schedules", key, map[string]any{
		"workflowId": active, "nodeId": "a", "cron": "0 9 * * *", "active": true,
	}, http.StatusCreated)
	server.callJSON(t, http.MethodPost, "/api/v1/schedules", key, map[string]any{
		"workflowId": active, "nodeId": "b", "cron": "0 10 * * *", "active": false,
	}, http.StatusCreated)

	versionID := server.seedExecution(t, "acme", key, active).WorkflowVersionID
	now := time.Now().UTC()
	seed := func(status execution.Status, startedAt time.Time) string {
		t.Helper()
		record := execution.Record{
			WorkflowID: active, WorkflowVersionID: versionID, Status: status,
			Trigger: execution.TriggerSchedule, StartedAt: startedAt,
		}
		if status == execution.StatusFailed || status == execution.StatusSucceeded {
			finishedAt := startedAt.Add(time.Second)
			record.FinishedAt = &finishedAt
		}
		if status == execution.StatusFailed {
			record.Error = json.RawMessage(`{"code":"execution.failed","message":"the shop answered 500` + strings.Repeat("!", 600) + `"}`)
		}
		stored, err := server.executions.Create(context.Background(), repository.TenantScope{ID: "acme"}, record)
		if err != nil {
			t.Fatalf("seed a %s execution: %v", status, err)
		}
		return stored.ID
	}
	olderFailure := seed(execution.StatusFailed, now.Add(-3*time.Hour))
	newerFailure := seed(execution.StatusFailed, now.Add(-2*time.Hour))
	seed(execution.StatusQueued, now.Add(-time.Minute))
	// Outside the window: neither counted nor listed, however it ended.
	seed(execution.StatusFailed, now.Add(-25*time.Hour))
	seed(execution.StatusSucceeded, now.Add(-48*time.Hour))

	overview := server.callJSON(t, http.MethodGet, "/api/v1/overview", key, nil, http.StatusOK)
	section := func(name string) map[string]any {
		values, _ := overview[name].(map[string]any)
		return values
	}
	if got := section("workflows"); got["total"] != float64(2) || got["active"] != float64(1) {
		t.Errorf("workflows = %#v, want 2 with 1 active", got)
	}
	if got := section("schedules"); got["total"] != float64(2) || got["active"] != float64(1) {
		t.Errorf("schedules = %#v, want 2 with 1 active", got)
	}
	if got := section("credentials"); got["total"] != float64(0) {
		t.Errorf("credentials = %#v, want none", got)
	}
	runs = section("executions")
	for field, want := range map[string]float64{"total": 4, "succeeded": 1, "failed": 2, "running": 1, "waiting": 0, "cancelled": 0} {
		if runs[field] != want {
			t.Errorf("executions.%s = %v, want %v (%#v)", field, runs[field], want, runs)
		}
	}
	failures, _ := runs["recentFailures"].([]any)
	if len(failures) != 2 {
		t.Fatalf("recentFailures = %#v, want the window's two", failures)
	}
	first, _ := failures[0].(map[string]any)
	second, _ := failures[1].(map[string]any)
	if first["id"] != newerFailure || second["id"] != olderFailure {
		t.Errorf("recentFailures are %v then %v, want newest first (%s, %s)", first["id"], second["id"], newerFailure, olderFailure)
	}
	if first["workflowName"] != "Nightly sync" || first["workflowId"] != active || first["trigger"] != "schedule" {
		t.Errorf("a recent failure = %#v, want it to name its workflow and trigger", first)
	}
	// Why it failed is in the row, one line of it and not a page.
	if why, _ := first["error"].(string); !strings.HasPrefix(why, "the shop answered 500") || len([]rune(why)) != 501 {
		t.Errorf("a recent failure's error = %q, want the recorded sentence cut off at 500 characters", why)
	}
}
