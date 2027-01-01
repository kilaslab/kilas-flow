package api_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/hostevents"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/tenantlimits"
	"github.com/kilaslab/kilas-flow/internal/tenantsettings"
	"github.com/kilaslab/kilas-flow/internal/tools"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// connectedTrigger says that the trigger of one workflow holds a connection open.
type connectedTrigger struct {
	repository.TriggerStatusReader
	workflowID string
}

func (reader *connectedTrigger) TriggerStatuses(_ context.Context, _ repository.TenantScope, workflowID string) ([]repository.TriggerStatus, error) {
	if workflowID != reader.workflowID {
		return nil, nil
	}
	now := time.Now()
	return []repository.TriggerStatus{{NodeID: "in", NodeType: nodes.HostEventNodeType, Consumes: true, Live: true, Place: 1, ConnectedAt: &now, Problem: triggerproblem.PartitionOffline}}, nil
}

// monthlyServer is an API whose runtime reads the limit the operator sets, as the
// composition root wires it. Its workflows start from an event, a tool call, a
// schedule and by hand.
func monthlyServer(t *testing.T) (server *authenticatedAPI, keys map[string]string, flows map[string]string) {
	t.Helper()
	connected := &connectedTrigger{}
	server, keys = newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		deps.TriggerStatus = connected
		wireHostEvents(t, deps, &recordingPublisher{})
		db := deps.DB.(*database.DB).DB
		registry := tenantsettings.NewRegistry()
		if err := tenantlimits.RegisterSettings(registry); err != nil {
			t.Fatal(err)
		}
		deps.TenantSettings = tenantsettings.NewCache(registry, deps.AuthStore)
		runtime, err := engine.NewService(engine.ServiceDeps{
			Executions: repository.NewExecutionStore(db), Catalog: deps.NodeRegistry, Runner: engine.NewRunner(engine.NewRegistry()),
			Events: deps.Events, WorkerID: "monthly", DefaultTimeout: time.Second,
			RunsPerMonth: tenantlimits.PerMonth(deps.TenantSettings, slog.New(slog.DiscardHandler)),
		})
		if err != nil {
			t.Fatal(err)
		}
		workflows := deps.Workflows.(*repository.GORMWorkflowStore).
			WithHostEvents(hostevents.Extract(deps.NodeRegistry)).WithTools(nodes.ExtractTools)
		deps.ExecutionController, deps.Usage = runtime, repository.NewUsageStore(db)
		deps.HostEvents = hostevents.NewService(workflows, workflows, runtime, 0)
		deps.Tools = tools.NewService(workflows, runtime, webhook.NewAnswers(runtime, deps.Events), 50*time.Millisecond)
	}, "acme", "globex", repository.OperatorTenantID)

	flows = map[string]string{}
	for name, triggers := range map[string][]workflow.Node{
		"Events": {{ID: "in", Name: "In", Type: nodes.HostEventNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"events": "booking.created"}}},
		"Tool": {{ID: "in", Name: "In", Type: nodes.ToolTriggerNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"name": "check_status", "description": "Looks up a repair."}}},
		"Several": {
			{ID: "hook", Name: "Hook", Type: nodes.WebhookNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"path": "hook"}},
			{ID: "hand", Name: "Hand", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "called", Name: "Called", Type: nodes.ExecuteWorkflowTriggerType, TypeVersion: workflow.V(1), Parameters: map[string]any{"inputSource": "passthrough"}},
		},
	} {
		document := validManualWorkflow(name)
		document.Nodes, document.Connections = triggers, []workflow.Connection{}
		created := server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["acme"], workflowDraft(document), http.StatusCreated)
		flows[name] = created["id"].(string)
		server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+flows[name]+"/activate", keys["acme"], nil, http.StatusOK)
	}
	connected.workflowID = flows["Events"]
	return server, keys, flows
}

// limitReached fails unless a call was refused for the month, and says how many
// runs it was told of.
func limitReached(t *testing.T, label string, answer *httptest.ResponseRecorder) (limit, used float64) {
	t.Helper()
	var problem struct {
		Errors []struct{ Value map[string]any }
	}
	if err := json.Unmarshal(answer.Body.Bytes(), &problem); err != nil || len(problem.Errors) != 1 {
		t.Fatalf("%s = %d %s", label, answer.Code, answer.Body)
	}
	if answer.Code != http.StatusTooManyRequests || answer.Header().Get("Retry-After") != "" {
		t.Fatalf("%s = %d with Retry-After %q: %s", label, answer.Code, answer.Header().Get("Retry-After"), answer.Body)
	}
	value := problem.Errors[0].Value
	resets, err := time.Parse(time.RFC3339, value["resetsAt"].(string))
	if _, next := execution.MonthOf(time.Now()); value["code"] != "monthly_execution_limit_reached" || err != nil || !resets.Equal(next) {
		t.Errorf("%s: %v, want the code and when the month ends", label, value)
	}
	return value["limit"].(float64), value["used"].(float64)
}

func TestACustomersPlanLimitsItsRunsOfTheMonth(t *testing.T) {
	server, keys, flows := monthlyServer(t)
	key, operator := keys["acme"], keys[repository.OperatorTenantID]
	publish := func(id string) *httptest.ResponseRecorder {
		return server.call(t, http.MethodPost, "/api/v1/events", key, map[string]any{"type": "booking.created", "eventId": id})
	}
	usage := func() map[string]any {
		limit, _ := server.callJSON(t, http.MethodGet, "/api/v1/usage", key, nil, http.StatusOK)["monthlyLimit"].(map[string]any)
		return limit
	}
	if limit := usage(); limit != nil {
		t.Errorf("monthlyLimit = %v without one", limit)
	}
	if listed := server.callArray(t, "/api/v1/workflows/"+flows["Several"]+"/triggers", key); len(listed) != 0 {
		t.Errorf("triggers = %v, want none that is asked about", listed)
	}

	settingsPatch(t, server, operator, "acme", `{"settings":{"limits":{"maxExecutionsPerMonth":2}}}`, http.StatusOK)
	first := publish("e-1")
	if first.Code != http.StatusAccepted {
		t.Fatalf("the first event = %d %s", first.Code, first.Body)
	}
	if called, _ := server.callTool(t, key, "", `{}`); called.Code != http.StatusAccepted {
		t.Fatalf("the tool call = %d %s", called.Code, called.Body)
	}
	if limit, used := limitReached(t, "an event", publish("e-2")); limit != 2 || used != 2 {
		t.Errorf("told of %v of %v runs, want 2 of 2", used, limit)
	}
	called, _ := server.callTool(t, key, "", `{}`)
	limitReached(t, "a tool call", called)
	keyed, _ := server.callTool(t, key, "call-1", `{}`)
	limitReached(t, "a tool call with a key", keyed)

	// What starts nothing is answered as ever: a repeat, and an event nobody
	// listens for.
	if again := publish("e-1"); again.Code != http.StatusAccepted || again.Body.String() != first.Body.String() {
		t.Errorf("the first event again = %d %s", again.Code, again.Body)
	}
	if other := server.call(t, http.MethodPost, "/api/v1/events", key, map[string]any{"type": "nobody.listens"}); other.Code != http.StatusAccepted {
		t.Errorf("an event nobody listens for = %d %s", other.Code, other.Body)
	}
	if limit := usage(); limit["limit"] != 2.0 || limit["used"] != 2.0 || limit["reached"] != true || limit["resetsAt"] == nil {
		t.Errorf("monthlyLimit = %v, want 2 of 2", limit)
	}
	// The operator reads the same of its customer.
	if report := server.callJSON(t, http.MethodGet, "/api/v1/tenants/acme/usage", operator, nil, http.StatusOK); report["monthlyLimit"].(map[string]any)["used"] != 2.0 {
		t.Errorf("the operator's report = %v", report["monthlyLimit"])
	}
	if missing := server.call(t, http.MethodGet, "/api/v1/tenants/amce/usage", operator, nil); missing.Code != http.StatusNotFound {
		t.Errorf("the usage of a tenant that does not exist = %d %s, want 404", missing.Code, missing.Body)
	}
	// The editor is told of each trigger that starts nothing now.
	listed := server.callArray(t, "/api/v1/workflows/"+flows["Several"]+"/triggers", key)
	if len(listed) != 1 {
		t.Fatalf("triggers = %v, want the webhook alone", listed)
	}
	if hook := listed[0].(map[string]any); hook["nodeId"] != "hook" || hook["problem"] != "monthly_limit" || hook["state"] != "failing" || hook["kind"] != "call" || hook["nextCheckAt"] == nil {
		t.Errorf("trigger = %v", hook)
	}
	// One that is asked or connected keeps its kind, and the problem it has of its own.
	listed = server.callArray(t, "/api/v1/workflows/"+flows["Events"]+"/triggers", key)
	if len(listed) != 1 || listed[0].(map[string]any)["kind"] != "connection" || listed[0].(map[string]any)["problem"] != "monthly_limit" || listed[0].(map[string]any)["ownProblem"] != "partition_offline" {
		t.Errorf("a connected trigger = %v", listed)
	}
	// A run by hand is nobody's plan.
	manual := server.callJSON(t, http.MethodPost, "/api/v1/workflows/"+flows["Several"]+"/run", key, map[string]any{"triggerNodeId": "hand"}, http.StatusAccepted)
	if manual["trigger"] != "manual" {
		t.Errorf("the run by hand = %v", manual["trigger"])
	}

	// Raised, it counts at once, and what was refused is a first try.
	settingsPatch(t, server, operator, "acme", `{"settings":{"limits":{"maxExecutionsPerMonth":3}}}`, http.StatusOK)
	if retried := publish("e-2"); retried.Code != http.StatusAccepted {
		t.Errorf("the refused event after the limit was raised = %d %s", retried.Code, retried.Body)
	}
	limitReached(t, "an event past the raised limit", publish("e-3"))
	settingsPatch(t, server, operator, "acme", `{"settings":{"limits":{"maxExecutionsPerMonth":null}}}`, http.StatusOK)
	if free := publish("e-3"); free.Code != http.StatusAccepted {
		t.Errorf("an event without a limit = %d %s", free.Code, free.Body)
	}
}

// A retry of a run that started by itself is counted as one more, as in the usage,
// and one of a manual run is not.
func TestARetryKeepsToTheMonthLikeItsRunDid(t *testing.T) {
	server, keys, flows := monthlyServer(t)
	key := keys["acme"]
	settingsPatch(t, server, keys[repository.OperatorTenantID], "acme", `{"settings":{"limits":{"maxExecutionsPerMonth":1}}}`, http.StatusOK)
	manual := server.seedExecution(t, "acme", key, flows["Events"])
	started, err := server.executions.Create(t.Context(), repository.TenantScope{ID: "acme"}, execution.Record{
		WorkflowID: manual.WorkflowID, WorkflowVersionID: manual.WorkflowVersionID, Status: execution.StatusFailed,
		Trigger: execution.TriggerHostEvent, TriggerNodeID: "in", StartedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	server.callJSON(t, http.MethodPost, "/api/v1/executions/"+started.ID+"/retry", key, nil, http.StatusCreated)
	limitReached(t, "another retry", server.call(t, http.MethodPost, "/api/v1/executions/"+started.ID+"/retry", key, nil))
	server.callJSON(t, http.MethodPost, "/api/v1/executions/"+manual.ID+"/retry", key, nil, http.StatusCreated)
}
