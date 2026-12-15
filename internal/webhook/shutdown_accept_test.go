package webhook_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// The tests in this file cover a delivery the shutdown reaches before it is
// accepted — before its claim and its execution exist — and the one moment it
// can reach it in between. The wait for an accepted delivery's answer is
// shutdown_test.go's.

const deliveryHeader = "X-Delivery-Id"

// deliveryParameters is a trigger that dedupes on deliveryHeader, which is the
// sender whose retries a stray claim would swallow.
func deliveryParameters(path, mode string) map[string]any {
	return map[string]any{
		"path": path, "httpMethod": http.MethodPost, "responseMode": mode, "deliveryIdHeader": deliveryHeader,
	}
}

func withDelivery(id string) http.Header {
	return http.Header{deliveryHeader: []string{id}}
}

// arrived waits, from inside the handler, until what the test just did — a stop
// or a hang-up — has reached the request's own context. A fake calls it so the
// handler goes on only once the request has really ended, whichever goroutine
// net/http or Release ends it on.
func (server stoppableServer) arrived(t *testing.T, released context.Context, what string) {
	select {
	case <-released.Done():
	case <-time.After(10 * time.Second):
		t.Errorf("%s never reached the request", what)
	}
}

// claimHook is the webhook store with a hook after a claim is taken and before
// the handler queues the execution.
type claimHook struct {
	repository.WebhookRepository
	afterClaim func()
}

func (store claimHook) ClaimDelivery(ctx context.Context, tenantID, route, deliveryID, executionID string, window time.Duration) (string, bool, error) {
	owner, claimed, err := store.WebhookRepository.ClaimDelivery(ctx, tenantID, route, deliveryID, executionID, window)
	if err == nil && claimed {
		store.afterClaim()
	}
	return owner, claimed, err
}

// credentialHook is the credential store with hooks around the read basic
// auth makes, which is the request still being checked, before anything is
// accepted.
type credentialHook struct {
	repository.CredentialRepository
	before, after func()
}

func (store credentialHook) Resolve(ctx context.Context, tenant repository.TenantScope, id string) (credentials.Record, map[string]string, error) {
	if store.before != nil {
		store.before()
	}
	record, fields, err := store.CredentialRepository.Resolve(ctx, tenant, id)
	if store.after != nil {
		store.after()
	}
	return record, fields, err
}

func countRows(t *testing.T, h harness, table string) int64 {
	t.Helper()
	var count int64
	if err := h.db.DB.Table(h.db.DB.NamingStrategy.TableName(table)).Count(&count).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return count
}

// claimOf is the execution a delivery's claim points at, and whether the claim
// exists at all.
func claimOf(t *testing.T, h harness, deliveryID string) (string, bool) {
	t.Helper()
	var rows []struct{ ExecutionID string }
	if err := h.db.DB.Table(h.db.DB.NamingStrategy.TableName("webhook_deliveries")).
		Select("execution_id").Where("delivery_id = ?", deliveryID).Scan(&rows).Error; err != nil {
		t.Fatalf("read claim: %v", err)
	}
	if len(rows) == 0 {
		return "", false
	}
	return rows[0].ExecutionID, true
}

// nothingKept fails if a refused delivery left a claim or an execution behind:
// either would make the sender's retry something other than a first delivery.
func nothingKept(t *testing.T, h harness, deliveryID string) {
	t.Helper()
	if owner, found := claimOf(t, h, deliveryID); found {
		t.Errorf("the refused delivery left a claim (execution %q): its retries would be swallowed as duplicates", owner)
	}
	if count := countRows(t, h, "executions"); count != 0 {
		t.Errorf("the refused delivery queued %d executions, want none", count)
	}
}

// retryAfterRestart is the sender's retry reaching a server that is running
// again: the harness's own boundary, on the same store.
func retryAfterRestart(t *testing.T, h harness, path string, header http.Header, basicAuth ...string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"id":7}`))
	request.Header.Set("Content-Type", "application/json")
	for name, values := range header {
		request.Header[name] = values
	}
	if len(basicAuth) == 2 {
		request.SetBasicAuth(basicAuth[0], basicAuth[1])
	}
	drainWhile(t, h, func() { h.handler.ServeHTTP(recorder, request) })
	return recorder
}

// assertRefusedForRetry checks the answer a delivery the server did not accept
// gets: 503, a problem body that says nothing ran, and a retry hint — the one
// 503 that carries one, because nothing exists that a retry could run twice.
func assertRefusedForRetry(t *testing.T, got answer) {
	t.Helper()
	if got.err != nil {
		t.Fatalf("the delivery failed: %v", got.err)
	}
	if got.response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d %q, want 503: the server is stopping, nothing is wrong with the delivery", got.response.StatusCode, got.body)
	}
	if contentType := got.response.Header.Get("Content-Type"); contentType != "application/problem+json" {
		t.Errorf("Content-Type = %q, want a problem body", contentType)
	}
	if retry := got.response.Header.Get("Retry-After"); retry != "5" {
		t.Errorf("Retry-After = %q, want %d: nothing was queued, so a retry is safe", retry, int(shutdown.RetryAfter/time.Second))
	}
	var body struct {
		Status int    `json:"status"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal([]byte(got.body), &body); err != nil {
		t.Fatalf("decode problem body %q: %v", got.body, err)
	}
	if body.Status != http.StatusServiceUnavailable || body.Detail != shutdown.NotAcceptedDetail {
		t.Errorf("problem = %+v, want the not-accepted 503", body)
	}
}

// assertNothingLogged fails if the handler logged a warning or an error: what
// ended the request is the stop or the client doing what they do, not a fault
// for the operator. Call it only after the handler has returned.
func assertNothingLogged(t *testing.T, server stoppableServer, what string) {
	t.Helper()
	if logged := server.logged.String(); logged != "" {
		t.Errorf("%s was logged as a fault:\n%s", what, logged)
	}
}

// A request on a keep-alive connection can reach the handler after the signal.
// It used to be routed on its ended context, fail the lookup, and answer 404
// "No active workflow is bound" — the answer that makes some senders disable
// the webhook — with an error in the log.
func TestADeliveryArrivingAfterTheSignalIsRefusedForRetryAndKeepsNothing(t *testing.T) {
	for name, mode := range map[string]string{
		"acknowledged at once": "immediate",
		"held for the answer":  "lastNode",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			active := h.activate(t, webhookDocument("After "+name, deliveryParameters("after", mode)))
			path := h.url(t, active)
			server := h.stoppable(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 30 * time.Second})

			server.stop(time.Minute)
			got := server.send(context.Background(), path, withDelivery("after-1"), `{"id":7}`)
			server.awaitReturn(t, 10*time.Second)

			assertRefusedForRetry(t, got)
			assertNothingLogged(t, server, "the stop")
			nothingKept(t, h, "after-1")

			// The retry the hint invites is a first delivery, not a duplicate.
			retried := retryAfterRestart(t, h, path, withDelivery("after-1"))
			if retried.Code != http.StatusOK || strings.Contains(retried.Body.String(), `"duplicate"`) {
				t.Fatalf("retry = %d %s, want the delivery accepted as new", retried.Code, retried.Body)
			}
			owner, found := claimOf(t, h, "after-1")
			if !found || owner != h.lastExecution(t) {
				t.Errorf("claim = %q (found %v), want it to point at the retry's execution %s", owner, found, h.lastExecution(t))
			}
			if count := countRows(t, h, "executions"); count != 1 {
				t.Errorf("executions = %d, want the retry's one", count)
			}
		})
	}
}

// A route nothing is bound on is not looked up either: a stopping server says
// so of every request it does not accept, so the answer confirms nothing about
// which workflows exist.
func TestAnUnboundRouteAfterTheSignalGetsTheSame503(t *testing.T) {
	h := newHarness(t)
	server := h.stoppable(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 30 * time.Second})

	server.stop(time.Minute)
	got := server.send(context.Background(), "/webhook/nothing-here", nil, `{"id":7}`)
	server.awaitReturn(t, 10*time.Second)
	assertRefusedForRetry(t, got)
	assertNothingLogged(t, server, "the stop")
}

// The signal lands while the request is still being checked. The check reads
// the store, and a read the signal cut short used to be answered as its
// failure: basic auth answered 500 "credential could not be resolved". The
// checks now finish whatever the signal does, and the stop is answered once,
// where the delivery would be accepted.
func TestADeliveryTheSignalReachesBeforeItIsAcceptedIsRefusedForRetryAndKeepsNothing(t *testing.T) {
	for name, stopBeforeRead := range map[string]bool{
		"before the credential is read": true,
		"after the credential is read":  false,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			credential, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
				Name: "Inbound", Type: "httpBasicAuth", Fields: map[string]string{"user": "ada", "password": "hunter2"},
			})
			if err != nil {
				t.Fatalf("Create() credential error = %v", err)
			}
			parameters := deliveryParameters("checked", "immediate")
			parameters["authentication"] = "basicAuth"
			document := webhookDocument("Checked "+name, parameters)
			document.Nodes[0].Credentials = map[string]string{"httpBasicAuth": credential.ID}
			path := h.url(t, h.activate(t, document))

			server := h.stoppableWith(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 30 * time.Second}, stoppableOptions{
				credentials: func(server stoppableServer, real repository.CredentialRepository) repository.CredentialRepository {
					stopHere := func() {
						released := <-server.requests
						server.stop(time.Minute)
						server.arrived(t, released, "the stop")
					}
					if stopBeforeRead {
						return credentialHook{CredentialRepository: real, before: stopHere}
					}
					return credentialHook{CredentialRepository: real, after: stopHere}
				},
			})

			request, err := http.NewRequest(http.MethodPost, "http://unused", nil)
			if err != nil {
				t.Fatal(err)
			}
			request.SetBasicAuth("ada", "hunter2")
			header := withDelivery("checked-1")
			header.Set("Authorization", request.Header.Get("Authorization"))

			got := server.send(context.Background(), path, header, `{"id":7}`)
			server.awaitReturn(t, 10*time.Second)
			assertRefusedForRetry(t, got)
			assertNothingLogged(t, server, "the stop")
			nothingKept(t, h, "checked-1")

			retried := retryAfterRestart(t, h, path, withDelivery("checked-1"), "ada", "hunter2")
			if retried.Code != http.StatusOK || strings.Contains(retried.Body.String(), `"duplicate"`) {
				t.Fatalf("retry = %d %s, want the delivery accepted as new", retried.Code, retried.Body)
			}
		})
	}
}

// The window the bug report named: the claim taken, the signal, then the
// queue. The queue ran on the request's ended context and failed, so the claim
// stood with no execution, the caller got a 500, and every retry for the next
// five minutes was answered as a duplicate of a run that never existed. The
// claim and the queue now finish together; past them the delivery is accepted
// and answered as any accepted delivery is through a shutdown.
func TestAStopBetweenTheClaimAndTheQueueLeavesNoClaimWithoutAnExecution(t *testing.T) {
	for name, tc := range map[string]struct {
		mode string
		// held is a caller that waits for the run, so the run has to drain
		// before it is answered.
		held bool
	}{
		"acknowledged at once": {mode: "immediate"},
		"held for the answer":  {mode: "lastNode", held: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			path := h.url(t, h.activate(t, webhookDocument("Between "+name, deliveryParameters("between", tc.mode))))
			server := h.stoppableWith(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 30 * time.Second}, stoppableOptions{
				bindings: func(server stoppableServer, real repository.WebhookRepository) repository.WebhookRepository {
					return claimHook{WebhookRepository: real, afterClaim: func() {
						released := <-server.requests
						server.stop(time.Minute)
						server.arrived(t, released, "the stop")
					}}
				},
			})

			executionID, answers := server.postWith(t, context.Background(), path, withDelivery("between-1"))
			if tc.held {
				server.stillWaiting(t, "after the stop, before its run had answered")
				h.drain(t)
			}
			got := awaitAnswer(t, answers)
			if got.response.StatusCode != http.StatusOK {
				t.Fatalf("status = %d %q, want the accepted delivery answered", got.response.StatusCode, got.body)
			}
			assertNothingLogged(t, server, "the stop")

			owner, found := claimOf(t, h, "between-1")
			if !found || owner != executionID {
				t.Fatalf("claim = %q (found %v), want it to point at the execution %s", owner, found, executionID)
			}
			if count := countRows(t, h, "executions"); count != 1 {
				t.Fatalf("executions = %d, want exactly the one the claim points at", count)
			}

			// The retry after the restart is answered with that execution, and
			// runs nothing a second time.
			retried := retryAfterRestart(t, h, path, withDelivery("between-1"))
			var duplicate struct {
				ExecutionID string `json:"executionId"`
				Duplicate   bool   `json:"duplicate"`
			}
			if err := json.Unmarshal(retried.Body.Bytes(), &duplicate); err != nil {
				t.Fatalf("decode retry %s: %v", retried.Body, err)
			}
			if !duplicate.Duplicate || duplicate.ExecutionID != executionID {
				t.Errorf("retry = %d %s, want it answered as a duplicate of %s", retried.Code, retried.Body, executionID)
			}
			if count := countRows(t, h, "executions"); count != 1 {
				t.Errorf("executions after the retry = %d, want still one", count)
			}
		})
	}
}

// A client that hangs up before its delivery is accepted is not the server
// stopping: it is written nothing, and nothing is claimed or queued for it. It
// used to reach the claim on its ended context, fail open past it, fail the
// queue, log the failure as a fault and write a 500 to the closed connection.
func TestAClientThatLeavesBeforeItsDeliveryIsAcceptedIsWrittenNothingAndKeepsNothing(t *testing.T) {
	h := newHarness(t)
	credential, err := h.credentials.Create(context.Background(), h.tenant, credentials.Record{
		Name: "Inbound", Type: "httpBasicAuth", Fields: map[string]string{"user": "ada", "password": "hunter2"},
	})
	if err != nil {
		t.Fatalf("Create() credential error = %v", err)
	}
	parameters := deliveryParameters("leaves", "lastNode")
	parameters["authentication"] = "basicAuth"
	document := webhookDocument("Leaves", parameters)
	document.Nodes[0].Credentials = map[string]string{"httpBasicAuth": credential.ID}
	path := h.url(t, h.activate(t, document))

	client, leave := context.WithCancel(context.Background())
	defer leave()
	server := h.stoppableWith(t, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 30 * time.Second}, stoppableOptions{
		credentials: func(server stoppableServer, real repository.CredentialRepository) repository.CredentialRepository {
			return credentialHook{CredentialRepository: real, after: func() {
				released := <-server.requests
				leave()
				server.arrived(t, released, "the hang-up")
			}}
		},
	})

	request, err := http.NewRequest(http.MethodPost, "http://unused", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.SetBasicAuth("ada", "hunter2")
	header := withDelivery("leaves-1")
	header.Set("Authorization", request.Header.Get("Authorization"))

	// No body: net/http notices a client close only once the body has been
	// read, and this one has none to read, so the hang-up reaches the request
	// while it is still being checked.
	got := server.send(client, path, header, "")
	server.awaitReturn(t, 10*time.Second)
	if got.err == nil {
		t.Errorf("the client that left received an answer: %d %q", got.response.StatusCode, got.body)
	}
	if server.wrote.Load() {
		t.Error("the handler wrote a response to a client that had left")
	}
	assertNothingLogged(t, server, "the hang-up")
	nothingKept(t, h, "leaves-1")
}
