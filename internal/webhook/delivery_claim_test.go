package webhook_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	if _, claimed, err := h.workflows.ClaimDelivery(context.Background(), h.tenant.ID, route, "d-1", repository.PendingDelivery(executionID), 10*time.Second); err != nil || !claimed {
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
	if left := claimLeft(t, h, "d-1"); left < 4*time.Minute {
		t.Errorf("the claim stands for another %s, want a full window from when its run was queued", left)
	}
	second := send("d-1")
	if owner, duplicate := duplicateOf(t, second); !duplicate || owner != executionID {
		t.Errorf("the next retry = %d %s, want a duplicate of %s", second.Code, second.Body, executionID)
	}
	if count := countRows(t, h, "executions"); count != 1 {
		t.Errorf("the next retry queued another run: %d", count)
	}
}

// claimLeft is how long a delivery's claim still stands.
func claimLeft(t *testing.T, h harness, deliveryID string) time.Duration {
	t.Helper()
	var rows []struct{ ExpiresAt time.Time }
	if err := h.db.DB.Table(h.db.DB.NamingStrategy.TableName("webhook_deliveries")).
		Select("expires_at").Where("delivery_id = ?", deliveryID).Scan(&rows).Error; err != nil || len(rows) != 1 {
		t.Fatalf("read the claim's expiry: %d rows, %v", len(rows), err)
	}
	return time.Until(rows[0].ExpiresAt)
}

// The run was stored and the server was not told: the database went away
// before its answer arrived. The run may also be gone by the time of the
// retry, deleted by its owner or by the retention, and has still run.
func TestARetryDoesNotRepeatADeliveryThatWasQueuedAfterAll(t *testing.T) {
	h, send, _ := claimSender(t)
	h.runner.failsAfter = errors.New("the connection broke after the write")
	if first := send("d-1"); first.Code != http.StatusOK {
		t.Fatalf("a delivery that was queued after all = %d %s, want it accepted", first.Code, first.Body)
	}
	owner, _ := claimOf(t, h, "d-1")
	for _, gone := range []bool{false, true} {
		if gone {
			if err := h.db.Exec("DELETE FROM executions").Error; err != nil {
				t.Fatalf("delete the run: %v", err)
			}
		}
		retry := send("d-1")
		if executionID, duplicate := duplicateOf(t, retry); !duplicate || executionID != owner {
			t.Errorf("run deleted %v: the retry = %d %s, want a duplicate of %s", gone, retry.Code, retry.Body, owner)
		}
	}
	if count := countRows(t, h, "executions"); count != 0 {
		t.Errorf("the delivery ran again: %d runs", count)
	}
}

// A request that failed to queue leaves its claim to the retry. Were it to take
// the claim away, it could take one that a retry has just settled, and the
// retry after that would run the delivery again.
func TestADeliveryThatCouldNotBeQueuedLeavesItsClaimToTheRetry(t *testing.T) {
	h, send, _ := claimSender(t)
	h.runner.fails = errors.New("the queue is unavailable")
	if first := send("d-1"); first.Code < http.StatusInternalServerError {
		t.Fatalf("a delivery that could not be queued = %d %s, want a server error", first.Code, first.Body)
	}
	owner, _ := claimOf(t, h, "d-1")
	executionID, pending := repository.DeliveryExecution(owner)
	if !pending || executionID == "" {
		t.Fatalf("the claim names %q, want the run that is still to be queued", owner)
	}
	if retry := send("d-1"); retry.Code != http.StatusOK {
		t.Fatalf("the retry = %d %s, want it to run", retry.Code, retry.Body)
	}
	if owner, _ := claimOf(t, h, "d-1"); owner != executionID || countRows(t, h, "executions") != 1 {
		t.Errorf("the claim names %q over %d runs, want %q over 1", owner, countRows(t, h, "executions"), executionID)
	}
}

// While the database's disk is full the sender is asked to send again, which many
// do only after a 503, and the delivery runs once there is room.
func TestADeliveryIsAskedForAgainWhileTheDiskIsFull(t *testing.T) {
	h := newHarness(t)
	url := h.url(t, h.activate(t, webhookDocument("Full", map[string]any{"path": "full", "httpMethod": http.MethodPost, "responseMode": "immediate"})))
	send := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		h.handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, url, strings.NewReader(`{"text":"`+strings.Repeat("x", 400)+`"}`)))
		return recorder
	}
	// SQLite answers a database at its page limit, which is the size it has, as
	// it answers a full disk.
	if err := h.db.Exec("PRAGMA max_page_count = 1").Error; err != nil {
		t.Fatal(err)
	}
	refused, stored := send(), int64(0)
	for ; refused.Code == http.StatusOK && stored < 1000; refused = send() {
		stored++
	}
	if refused.Code != http.StatusServiceUnavailable || refused.Header().Get("Retry-After") == "" {
		t.Errorf("a delivery to a full disk = %d %s, want 503 with Retry-After", refused.Code, refused.Body)
	}
	if count := countRows(t, h, "executions"); count != stored {
		t.Errorf("%d runs are stored, want the %d that were accepted", count, stored)
	}
	if err := h.db.Exec("PRAGMA max_page_count = 1000000").Error; err != nil {
		t.Fatal(err)
	}
	if again := send(); again.Code != http.StatusOK || countRows(t, h, "executions") != stored+1 {
		t.Errorf("the delivery sent again = %d %s, with %d runs, want %d", again.Code, again.Body, countRows(t, h, "executions"), stored+1)
	}
}

// A request that stands still between reading a pending claim and queueing must
// not trust what it read: by then a retry may have run the delivery and the run
// may be deleted, or the claim may have expired and been taken anew.
func TestADeliveryReadsItsClaimAgainWhenAnotherRequestHadIt(t *testing.T) {
	for name, meanwhile := range map[string]string{
		"the run was deleted": "DELETE FROM executions",
		"the claim expired":   "",
	} {
		t.Run(name, func(t *testing.T) {
			h, send, _ := claimSender(t)
			h.runner.before = func() {
				if meanwhile == "" {
					if err := h.db.Exec("UPDATE webhook_deliveries SET expires_at = ?", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
						t.Fatalf("expire the claim: %v", err)
					}
				}
				if retry := send("d-1"); retry.Code != http.StatusOK {
					t.Errorf("the retry = %d %s", retry.Code, retry.Body)
				}
				if meanwhile != "" {
					if err := h.db.Exec(meanwhile).Error; err != nil {
						t.Fatalf("%s: %v", meanwhile, err)
					}
				}
			}
			first := send("d-1")
			if _, duplicate := duplicateOf(t, first); first.Code >= http.StatusMultipleChoices || !duplicate {
				t.Errorf("the request that stood still = %d %s, want a duplicate", first.Code, first.Body)
			}
			if ran := h.queuedCount(); ran != 1 {
				t.Errorf("the delivery ran %d times", ran)
			}
		})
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

// A server that did not get to it in time says so, and when to come back. It does not
// say that nothing was run: that is not certain.
func TestARequestThatCouldNotBeQueuedInTimeMayComeBack(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.activate(t, endpointDocument("Busy", keyedEndpoint("/busy", map[string]any{"options": map[string]any{"execution": workflow.EndpointExecutionDurable}}), respondNode(`ok`, 200)))
		hook := h.url(t, h.activate(t, webhookDocument("Hook", deliveryParameters("busy", "immediate"))))
		for name, send := range map[string]func() *httptest.ResponseRecorder{
			"an endpoint":            func() *httptest.ResponseRecorder { return s.post("/v1/busy", "", `{}`) },
			"an endpoint with a key": func() *httptest.ResponseRecorder { return s.post("/v1/busy", "key", `{}`) },
			"a webhook": func() *httptest.ResponseRecorder {
				request := chatPost(hook, `{}`)
				request.Header.Set(deliveryHeader, "one")
				return serve(h.handler, request)
			},
		} {
			h.runner.fails = fmt.Errorf("queue the run: %w", context.DeadlineExceeded)
			answer := send()
			if answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") != "5" || strings.Contains(answer.Body.String(), "othing was") {
				t.Errorf("%s: %d, to come back after %q, %s", name, answer.Code, answer.Header().Get("Retry-After"), answer.Body)
			}
			if again := send(); again.Code != http.StatusOK {
				t.Errorf("%s: a moment later it is %d %s", name, again.Code, again.Body)
			}
		}
	})
}
