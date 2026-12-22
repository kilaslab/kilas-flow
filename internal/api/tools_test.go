package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/apischema"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/tools"
)

// scriptedTools answers every call from a script and records what it was
// asked. Each run it starts has an id of its own, so a second run shows.
type scriptedTools struct {
	bindings []repository.ToolBinding
	outcome  tools.Outcome
	err      error
	// now is what a started run has come to since; readErr fails the read.
	now     tools.Outcome
	readErr error
	calls   []tools.Call
	tenants []string
	names   []string
}

func (script *scriptedTools) List(_ context.Context, tenant repository.TenantScope) ([]repository.ToolBinding, error) {
	script.tenants = append(script.tenants, tenant.ID)
	return script.bindings, script.err
}

func (script *scriptedTools) Call(_ context.Context, tenant repository.TenantScope, name string, call tools.Call) (tools.Outcome, error) {
	script.tenants, script.names, script.calls = append(script.tenants, tenant.ID), append(script.names, name), append(script.calls, call)
	if script.err != nil {
		return tools.Outcome{}, script.err
	}
	outcome := script.outcome
	outcome.ExecutionID = fmt.Sprintf("exec_%d", len(script.calls))
	return outcome, nil
}

func (script *scriptedTools) Outcome(_ context.Context, _ repository.TenantScope, executionID string) (tools.Outcome, error) {
	outcome := script.now
	outcome.ExecutionID = executionID
	return outcome, script.readErr
}

func toolServer(t *testing.T, script *scriptedTools) (*authenticatedAPI, string) {
	t.Helper()
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		wireHostEvents(t, deps, &recordingPublisher{})
		deps.Tools = script
	}, "acme")
	return server, keys["acme"]
}

// callTool sends one call with an idempotency key.
func (server *authenticatedAPI) callTool(t *testing.T, key, idempotencyKey, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/tools/check_status/call", bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+key)
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	recorder := httptest.NewRecorder()
	server.handler.ServeHTTP(recorder, request)
	var decoded map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode the answer: %v (%d %s)", err, recorder.Code, recorder.Body)
	}
	return recorder, decoded
}

func TestTheToolListIsWhatAModelNeeds(t *testing.T) {
	script := &scriptedTools{bindings: []repository.ToolBinding{{
		Name: "check_status", Description: "Looks up a repair.", InputSchema: map[string]any{"type": "object"},
		WorkflowID: "wf_1", WorkflowVersionID: "ver_1", WorkflowName: "Status", NodeID: "tool", Metadata: map[string]string{"agent": "mira"},
	}}}
	server, key := toolServer(t, script)
	body := server.callJSON(t, http.MethodGet, "/api/v1/tools", key, nil, http.StatusOK)
	want := []any{map[string]any{
		"name": "check_status", "description": "Looks up a repair.", "inputSchema": map[string]any{"type": "object"},
		"workflowId": "wf_1", "workflowName": "Status", "nodeId": "tool", "metadata": map[string]any{"agent": "mira"},
	}}
	if !reflect.DeepEqual(body["tools"], want) {
		t.Fatalf("tools = %v, want %v", body["tools"], want)
	}
	script.bindings = nil
	if body := server.callJSON(t, http.MethodGet, "/api/v1/tools", key, nil, http.StatusOK); !reflect.DeepEqual(body["tools"], []any{}) {
		t.Errorf("tools with none published = %v, want an empty list", body["tools"])
	}
	if script.tenants[0] != "acme" {
		t.Errorf("listed the tools of %q, want the key's tenant", script.tenants[0])
	}
}

func TestAToolCallAnswersWithItsOutcome(t *testing.T) {
	for name, test := range map[string]struct {
		outcome tools.Outcome
		status  int
		body    map[string]any
	}{
		"succeeded": {tools.Outcome{Status: tools.StatusSucceeded, Result: map[string]any{"ready": true}}, http.StatusOK,
			map[string]any{"status": "succeeded", "executionId": "exec_1", "result": map[string]any{"ready": true}}},
		"failed": {tools.Outcome{Status: tools.StatusFailed, Error: "it failed"}, http.StatusOK,
			map[string]any{"status": "failed", "executionId": "exec_1", "error": "it failed"}},
		"running": {tools.Outcome{Status: tools.StatusRunning}, http.StatusAccepted,
			map[string]any{"status": "running", "executionId": "exec_1"}},
	} {
		t.Run(name, func(t *testing.T) {
			script := &scriptedTools{outcome: test.outcome}
			server, key := toolServer(t, script)
			recorder, body := server.callTool(t, key, "", `{"input":{"receipt":"SRV-1"},"context":{"contact":{"id":"c1"}}}`)
			delete(body, "$schema")
			if recorder.Code != test.status || !reflect.DeepEqual(body, test.body) {
				t.Fatalf("answer = %d %v, want %d %v", recorder.Code, body, test.status, test.body)
			}
			want := tools.Call{Input: map[string]any{"receipt": "SRV-1"}, Context: map[string]any{"contact": map[string]any{"id": "c1"}}}
			if script.names[0] != "check_status" || script.tenants[0] != "acme" || !reflect.DeepEqual(script.calls[0], want) {
				t.Errorf("called %v as %v with %+v", script.names, script.tenants, script.calls)
			}
		})
	}
}

// The same key never runs the workflow twice, and asks again what became of
// the first run: that is how a host follows a call that was still running.
func TestARepeatedToolCallAsksWhatBecameOfTheFirst(t *testing.T) {
	script := &scriptedTools{outcome: tools.Outcome{Status: tools.StatusRunning}, now: tools.Outcome{Status: tools.StatusRunning}}
	server, key := toolServer(t, script)
	const body = `{"input":{"receipt":"SRV-1"}}`

	if first, answer := server.callTool(t, key, "call-1", body); first.Code != http.StatusAccepted || answer["executionId"] != "exec_1" || first.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("first = %d %v", first.Code, answer)
	}
	if second, answer := server.callTool(t, key, "call-1", body); second.Code != http.StatusAccepted || answer["status"] != "running" || second.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("second = %d %v, want it still running", second.Code, answer)
	}
	script.now = tools.Outcome{Status: tools.StatusSucceeded, Result: "Ready"}
	third, answer := server.callTool(t, key, "call-1", body)
	if third.Code != http.StatusOK || answer["status"] != "succeeded" || answer["result"] != "Ready" || answer["executionId"] != "exec_1" {
		t.Fatalf("third = %d %v, want the first run's answer", third.Code, answer)
	}
	// The run is no longer kept: what is known is what was recorded.
	script.readErr = repository.ErrNotFound
	if fourth, answer := server.callTool(t, key, "call-1", body); fourth.Code != http.StatusAccepted || answer["executionId"] != "exec_1" {
		t.Fatalf("fourth = %d %v", fourth.Code, answer)
	}
	if len(script.calls) != 1 {
		t.Fatalf("the tool ran %d times, want once", len(script.calls))
	}
	if reused, _ := server.callTool(t, key, "call-1", `{"input":{"receipt":"SRV-2"}}`); reused.Code != http.StatusConflict {
		t.Errorf("the key with another request = %d, want 409", reused.Code)
	}
	if other, answer := server.callTool(t, key, "call-2", body); other.Code != http.StatusAccepted || answer["executionId"] != "exec_2" {
		t.Errorf("another key = %d %v, want a second run", other.Code, answer)
	}
}

// The recorded outcome never holds the answer, which may be a customer's data
// and would outlive the run it came from.
func TestAToolCallsAnswerIsNotKeptWithItsKey(t *testing.T) {
	script := &scriptedTools{outcome: tools.Outcome{Status: tools.StatusSucceeded, Result: "0812-secret"}, readErr: repository.ErrNotFound}
	server, key := toolServer(t, script)
	if _, answer := server.callTool(t, key, "call-1", `{}`); answer["result"] != "0812-secret" {
		t.Fatalf("first = %v", answer)
	}
	replay, _ := server.callTool(t, key, "call-1", `{}`)
	if replay.Code != http.StatusOK || strings.Contains(replay.Body.String(), "0812-secret") {
		t.Fatalf("replay past the run = %d %s, want the status without the answer", replay.Code, replay.Body)
	}
}

func TestAToolCallsRefusals(t *testing.T) {
	invalid := &tools.InputError{Fields: []apischema.FieldError{{Location: "body.input.receipt", Message: "is required"}}}
	for name, test := range map[string]struct {
		err    error
		status int
		says   string
	}{
		"input the schema refuses": {invalid, http.StatusUnprocessableEntity, `"location":"body.input.receipt"`},
		"an unknown tool":          {fmt.Errorf("tool: %w", repository.ErrNotFound), http.StatusNotFound, "check_status"},
		"a full queue":             {fmt.Errorf("full: %w", execution.ErrTenantQueueFull), http.StatusTooManyRequests, "rate_limited"},
		"a server fault":           {errors.New("disk on fire"), http.StatusInternalServerError, "could not be called"},
	} {
		t.Run(name, func(t *testing.T) {
			script := &scriptedTools{err: test.err}
			server, key := toolServer(t, script)
			for _, idempotencyKey := range []string{"", "call-1"} {
				refused, _ := server.callTool(t, key, idempotencyKey, `{"input":{}}`)
				if refused.Code != test.status || !strings.Contains(refused.Body.String(), test.says) || strings.Contains(refused.Body.String(), "disk on fire") {
					t.Fatalf("answer = %d %s, want %d saying %s", refused.Code, refused.Body, test.status, test.says)
				}
			}
			// A refusal frees the key: the corrected retry runs.
			script.err, script.outcome = nil, tools.Outcome{Status: tools.StatusSucceeded}
			if retried, _ := server.callTool(t, key, "call-1", `{"input":{"receipt":"SRV-1"}}`); retried.Code != http.StatusOK {
				t.Errorf("the corrected retry = %d %s", retried.Code, retried.Body)
			}
		})
	}
}

func TestToolCallsSpendTheRunAllowance(t *testing.T) {
	script := &scriptedTools{outcome: tools.Outcome{Status: tools.StatusSucceeded}}
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {
		deps.Tools, deps.RateLimiter = script, &refusingLimiter{}
	}, "acme")
	if first, _ := server.callTool(t, keys["acme"], "", `{}`); first.Code != http.StatusOK {
		t.Fatalf("first = %d", first.Code)
	}
	if second, _ := server.callTool(t, keys["acme"], "", `{}`); second.Code != http.StatusTooManyRequests || second.Header().Get("Retry-After") != "9" {
		t.Fatalf("second = %d, want 429 with the limiter's wait", second.Code)
	}
	if len(script.calls) != 1 {
		t.Fatalf("the tool ran %d times, want once", len(script.calls))
	}
}

func TestToolsAreUnavailableWithoutAService(t *testing.T) {
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) {}, "acme")
	server.callJSON(t, http.MethodGet, "/api/v1/tools", keys["acme"], nil, http.StatusServiceUnavailable)
	if call, _ := server.callTool(t, keys["acme"], "", `{}`); call.Code != http.StatusServiceUnavailable {
		t.Fatalf("call = %d, want 503", call.Code)
	}
	if anonymous := server.call(t, http.MethodGet, "/api/v1/tools", "", nil); anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("no key = %d, want 401", anonymous.Code)
	}
}
