package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A called workflow's run names the files its caller handed it. A retry of it gets
// copies of its own, and so does a retry of that one. In the input of a run by hand the
// same key is only what the person put there.
func TestARetryOfACalledWorkflowHasItsFiles(t *testing.T) {
	files, err := binary.NewFileStore(t.TempDir(), 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	server, keys := newAuthenticatedAPIWith(t, func(deps *api.Deps) { deps.Binaries = files }, "acme")
	called := server.callJSON(t, http.MethodPost, "/api/v1/workflows", keys["acme"], map[string]any{
		"schemaVersion": 1, "name": "Called", "settings": map[string]any{}, "connections": []any{},
		"nodes": []any{map[string]any{"id": "start", "name": "Start", "type": "kilasflow.executeWorkflowTrigger", "typeVersion": 1,
			"position": map[string]any{"x": 0, "y": 0}, "parameters": map[string]any{}}},
	}, http.StatusCreated)
	workflowID, _ := called["id"].(string)
	tenant := repository.TenantScope{ID: "acme"}
	for _, start := range []struct {
		trigger execution.Trigger
		copies  bool
	}{{execution.TriggerSubworkflow, true}, {execution.TriggerManual, false}} {
		stored, err := files.Put(binary.Scope{TenantID: "acme", ExecutionID: "exec_caller"}, "a.txt", "text/plain", strings.NewReader("hello"))
		if err != nil {
			t.Fatal(err)
		}
		finished := time.Now().UTC()
		run, err := server.executions.Create(context.Background(), tenant, execution.Record{
			WorkflowID: workflowID, WorkflowVersionID: latestVersionOf(t, server, keys["acme"], workflowID), TriggerNodeID: "start",
			Status: execution.StatusFailed, Trigger: start.trigger, StartedAt: finished, FinishedAt: &finished,
			Input: json.RawMessage(`{"items":[{},{}],"$files":[{"id":"` + stored.ID + `","fileName":"a.txt","mimeType":"text/plain","fileSize":5,"property":"data","item":1}]}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := files.Share(binary.Scope{TenantID: "acme", ExecutionID: "exec_caller"}, stored.ID, binary.Scope{TenantID: "acme", ExecutionID: run.ID}); err != nil {
			t.Fatal(err)
		}
		before := run.ID
		for _, retry := range []string{"the retry", "the retry of the retry"} {
			created := server.callJSON(t, http.MethodPost, "/api/v1/executions/"+before+"/retry", keys["acme"], nil, http.StatusCreated)
			id, _ := created["id"].(string)
			record, err := server.executions.Get(context.Background(), tenant, id)
			if err != nil {
				t.Fatal(err)
			}
			var named struct {
				Files []struct {
					ID       string `json:"id"`
					Property string `json:"property"`
					Item     int    `json:"item"`
				} `json:"$files"`
			}
			if err := json.Unmarshal(record.Input, &named); err != nil || len(named.Files) != 1 || named.Files[0].Property != "data" || named.Files[0].Item != 1 {
				t.Fatalf("%s of a %s run has the input %s, %v", retry, start.trigger, record.Input, err)
			}
			body, _, err := files.Get(binary.Scope{TenantID: "acme", ExecutionID: id}, named.Files[0].ID)
			if start.copies != (err == nil) {
				t.Errorf("%s of a %s run: its file = %v, want one of its own: %v", retry, start.trigger, err, start.copies)
			}
			if err == nil {
				if text, _ := io.ReadAll(body); string(text) != "hello" {
					t.Errorf("the file of %s reads %q", retry, text)
				}
				_ = body.Close()
			}
			if !start.copies {
				break
			}
			if err := files.DeleteExecution(binary.Scope{TenantID: "acme", ExecutionID: before}); err != nil {
				t.Fatal(err)
			}
			// Only a run that is over can be retried.
			server.callJSON(t, http.MethodPost, "/api/v1/executions/"+id+"/cancel", keys["acme"], nil, http.StatusAccepted)
			before = id
		}
	}
}
