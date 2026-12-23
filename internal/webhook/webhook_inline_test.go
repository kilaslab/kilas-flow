package webhook_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func (h harness) deliver(t *testing.T, active workflow.StoredWorkflow) *httptest.ResponseRecorder {
	t.Helper()
	return h.serve(http.MethodPost, h.url(t, active))
}

// The usual webhook is acknowledged and then worked on. Its sender does not
// ask again, so the run is in the database before the acknowledgement.
func TestAWebhookIsStoredBeforeItIsAcknowledged(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 1})
		entered, release := make(chan struct{}, 8), make(chan struct{})
		acts.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
			entered <- struct{}{}
			<-release
			return workflow.NodeOutput{input["main"]}, nil
		}
		active := h.activate(t, webhookDocument("Hook", map[string]any{"httpMethod": "POST", "path": "hook"}, acts.node("act")))
		response := h.deliver(t, active)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Workflow was started") {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if rows := h.rows(t, active.ID); len(rows) != 1 || rows[0].Status != "running" || rows[0].LeaseOwner == "" {
			t.Errorf("when it was acknowledged the run was %+v, want it running under a lease", rows)
		}
		<-entered
		if h.queuedCount() != 0 {
			t.Error("the run passed the queue")
		}
		// The one place is taken, and nobody waits: the queue is as good.
		began := time.Now()
		if second := h.deliver(t, active); second.Code != http.StatusOK || h.queuedCount() != 1 {
			t.Errorf("with no place free it answered %d with %d queued, want it queued", second.Code, h.queuedCount())
		}
		if took := time.Since(began); took > 500*time.Millisecond {
			t.Errorf("the sender waited %v for a place", took)
		}
		close(release)
		for _, record := range h.stored(t, active.ID, 2) {
			if record.Status != "succeeded" || len(record.NodeRuns) != 2 {
				t.Errorf("run %s ended as %s with %d steps", record.ID, record.Status, len(record.NodeRuns))
			}
		}
		if acts.calls.Load() != 2 {
			t.Errorf("the node ran %d times for 2 deliveries", acts.calls.Load())
		}
	})
}

func TestAWebhookThatCannotBeStoredIsNotAcknowledged(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, on harness) {
		for _, stores := range []bool{false, true} {
			h, acts := fastHarness(t, newHarnessConfigured(t, on.db, on.tenant, func(deps *engine.ServiceDeps) {
				deps.Executions = &failingStore{GORMExecutionStore: deps.Executions.(*repository.GORMExecutionStore),
					storing: errors.New("no space left"), stores: stores, unreadable: true}
			}), engine.FastOptions{}, engine.InlineOptions{Concurrency: 1})
			active := h.activate(t, webhookDocument(fmt.Sprint("Hook ", stores), map[string]any{"httpMethod": "POST", "path": fmt.Sprint("hook-", stores)}, acts.node("act")))
			for range 2 { // the place of the first is free again
				if response := h.deliver(t, active); response.Code != http.StatusServiceUnavailable || response.Header().Get("Retry-After") == "" {
					t.Errorf("answered %d %s, want the sender told to come back", response.Code, response.Body)
				}
			}
			// Its row may be there all the same. The sender was told no, so it
			// is taken back.
			eventually(t, "nothing is left of the deliveries", func() bool { return len(h.rows(t, active.ID)) == 0 })
			if executions, _ := h.usage(t); executions != 0 || acts.calls.Load() != 0 {
				t.Errorf("%d runs were counted and the node ran %d times", executions, acts.calls.Load())
			}
		}
	})
}

// A webhook that answers from its run does so from this process as well.
func TestAWebhookAnswersFromItsInlineRun(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, acts := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		for mode, last := range map[string]workflow.Node{"responseNode": respondNode(`{"by":"node"}`, 201), "lastNode": acts.node("last")} {
			acts.do = func(context.Context, workflow.NodeInput) (workflow.NodeOutput, error) {
				return workflow.NodeOutput{{{JSON: map[string]any{"by": "last"}}}}, nil
			}
			active := h.activate(t, webhookDocument("Hook "+mode, map[string]any{"httpMethod": "POST", "path": mode, "responseMode": mode}, last))
			response := h.deliver(t, active)
			want := map[string]string{"responseNode": `{"by":"node"}`, "lastNode": `{"by":"last"}`}[mode]
			if strings.TrimSpace(response.Body.String()) != want || h.queuedCount() != 0 {
				t.Errorf("%s answered %d %s with %d queued, want %s", mode, response.Code, response.Body, h.queuedCount(), want)
			}
			if record := h.stored(t, active.ID, 1)[0]; record.Status != "succeeded" {
				t.Errorf("%s ended as %s", mode, record.Status)
			}
		}
	})
}
