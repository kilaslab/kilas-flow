package webhook_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A claim is taken before its run is queued, and a server or a database can
// die between the two. These tests are about the sender's retry that follows:
// it must run a delivery that never ran, and must not run one that did.

func claimSender(t *testing.T) (harness, func(id string) *httptest.ResponseRecorder, string) {
	t.Helper()
	h := newHarness(t)
	active := h.activate(t, webhookDocument("Claimed", deliveryParameters("claimed", "immediate")))
	url := h.url(t, active)
	send := func(id string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, url, strings.NewReader(`{"id":7}`))
		request.Header.Set(deliveryHeader, id)
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, request)
		return recorder
	}
	return h, send, strings.TrimPrefix(url, "/webhook/")
}

func duplicateOf(t *testing.T, recorder *httptest.ResponseRecorder) (string, bool) {
	t.Helper()
	var body struct {
		ExecutionID string `json:"executionId"`
		Duplicate   bool   `json:"duplicate"`
	}
	_ = json.Unmarshal(recorder.Body.Bytes(), &body)
	return body.ExecutionID, body.Duplicate
}

func TestARetryRunsADeliveryWhoseServerDiedBeforeItWasQueued(t *testing.T) {
	h, send, route := claimSender(t)
	executionID, err := workflow.NewID("exec")
	if err != nil {
		t.Fatal(err)
	}
	// What such a server leaves behind.
	if _, claimed, err := h.workflows.ClaimDelivery(context.Background(), h.tenant.ID, route, "d-1", repository.PendingDelivery(executionID), time.Minute); err != nil || !claimed {
		t.Fatalf("ClaimDelivery() = %v, %v", claimed, err)
	}

	first := send("d-1")
	if _, duplicate := duplicateOf(t, first); first.Code != http.StatusOK || duplicate {
		t.Fatalf("the retry = %d %s, want it to run", first.Code, first.Body)
	}
	if count := countRows(t, h, "executions"); count != 1 {
		t.Fatalf("the retry queued %d runs, want 1", count)
	}
	if owner, _ := claimOf(t, h, "d-1"); owner != executionID {
		t.Errorf("the claim names %q, want the run %q", owner, executionID)
	}
	second := send("d-1")
	if owner, duplicate := duplicateOf(t, second); !duplicate || owner != executionID {
		t.Errorf("the next retry = %d %s, want a duplicate of %s", second.Code, second.Body, executionID)
	}
	if count := countRows(t, h, "executions"); count != 1 {
		t.Errorf("the next retry queued another run: %d", count)
	}
}

// The run was stored and the claim was not told: the database died after the
// first write, or before its answer arrived.
func TestARetryDoesNotRepeatADeliveryThatWasQueuedAfterAll(t *testing.T) {
	h, send, _ := claimSender(t)
	h.runner.failsAfter = errors.New("the connection broke after the write")
	if first := send("d-1"); first.Code != http.StatusOK {
		t.Fatalf("a delivery that was queued after all = %d %s, want it accepted", first.Code, first.Body)
	}
	owner, _ := claimOf(t, h, "d-1")
	if err := h.db.Exec("UPDATE webhook_deliveries SET execution_id = ?", repository.PendingDelivery(owner)).Error; err != nil {
		t.Fatalf("take the claim back to pending: %v", err)
	}
	retry := send("d-1")
	if executionID, duplicate := duplicateOf(t, retry); !duplicate || executionID != owner {
		t.Errorf("the retry = %d %s, want a duplicate of %s", retry.Code, retry.Body, owner)
	}
	if count := countRows(t, h, "executions"); count != 1 {
		t.Errorf("the delivery ran %d times", count)
	}
}

func TestRetriesThatArriveTogetherQueueOneRun(t *testing.T) {
	h, send, route := claimSender(t)
	executionID, err := workflow.NewID("exec")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.workflows.ClaimDelivery(context.Background(), h.tenant.ID, route, "d-1", repository.PendingDelivery(executionID), time.Minute); err != nil {
		t.Fatalf("ClaimDelivery() error = %v", err)
	}
	var requests sync.WaitGroup
	for range 12 {
		requests.Go(func() {
			if answer := send("d-1"); answer.Code != http.StatusOK {
				t.Errorf("a retry among others = %d %s", answer.Code, answer.Body)
			}
		})
	}
	requests.Wait()
	if count := countRows(t, h, "executions"); count != 1 {
		t.Errorf("twelve retries queued %d runs, want 1", count)
	}
}
