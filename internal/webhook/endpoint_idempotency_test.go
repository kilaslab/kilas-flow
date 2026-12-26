package webhook_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/paced"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// keyedServer is a server of POST /v1/orders and whatever else a test
// activates, with a pool of workers and the inline and fast paths on, as the
// process that serves the API has them.
type keyedServer struct {
	harness
	step   *step
	router http.Handler
	base   string
}

func newKeyedServer(t *testing.T, h harness) keyedServer {
	t.Helper()
	h, driven := fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 4})
	router, base := h.endpointServer(t)
	return keyedServer{harness: h, step: driven, router: router, base: base}
}

func keyedEndpoint(path string, more map[string]any) map[string]any {
	parameters := map[string]any{"method": http.MethodPost, "version": "v1", "path": path}
	for name, value := range more {
		parameters[name] = value
	}
	return parameters
}

// orders activates POST /v1/orders: a node that acts, and an answer that no two
// runs share.
func (s keyedServer) orders(t *testing.T, more map[string]any) workflow.StoredWorkflow {
	t.Helper()
	return s.activate(t, endpointDocument("Orders", keyedEndpoint("/orders", more), s.step.node("charge"),
		respondNode(`{{ JSON.stringify({ order: $execution.id, token: "s3cret-token" }) }}`, 201)))
}

func (s keyedServer) request(method, target, key, body string, headers ...string) *http.Request {
	request := httptest.NewRequest(method, s.base+target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}
	for index := 0; index+1 < len(headers); index += 2 {
		request.Header.Set(headers[index], headers[index+1])
	}
	return request
}

func (s keyedServer) post(target, key, body string, headers ...string) *httptest.ResponseRecorder {
	return serve(s.router, s.request(http.MethodPost, target, key, body, headers...))
}

// repeats fails unless again is first's answer, given again.
func repeats(t *testing.T, label string, first, again *httptest.ResponseRecorder) {
	t.Helper()
	if first.Header().Get("Idempotent-Replayed") != "" {
		t.Errorf("%s: the first answer calls itself a repeat", label)
	}
	if again.Header().Get("Idempotent-Replayed") != "true" {
		t.Errorf("%s: the repeat = %d %s, not marked as one", label, again.Code, again.Body)
	}
	if again.Code != first.Code || !bytes.Equal(again.Body.Bytes(), first.Body.Bytes()) {
		t.Errorf("%s: the repeat = %d %.300s, want %d %.300s", label, again.Code, again.Body, first.Code, first.Body)
	}
	for name, values := range first.Header() {
		if strings.Join(again.Header()[name], "|") != strings.Join(values, "|") {
			t.Errorf("%s: the repeat's %s = %q, want %q", label, name, again.Header()[name], values)
		}
	}
}

func refusedWith(t *testing.T, label string, recorder *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if recorder.Code != status || problemDetail(t, recorder)["code"] != code {
		t.Errorf("%s = %d %s, want %d with code %q", label, recorder.Code, recorder.Body, status, code)
	}
	if recorder.Header().Get("Idempotent-Replayed") != "" {
		t.Errorf("%s calls itself a repeat", label)
	}
}

// forget has the answers' table hold what it does when a server dies before it
// kept any.
func (h harness) forget(t *testing.T) {
	t.Helper()
	if err := h.db.Exec("UPDATE endpoint_answers SET status_code = 0, headers = NULL, body = NULL WHERE tenant_id = ?", h.tenant.ID).Error; err != nil {
		t.Fatal(err)
	}
}

func (h harness) deleteRuns(t *testing.T) {
	t.Helper()
	settled()
	for _, table := range []string{"execution_node_runs", "executions"} {
		if err := h.db.Exec("DELETE FROM "+table+" WHERE tenant_id = ?", h.tenant.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// Whatever way the workflow answers, and however its runs are kept, the same
// request sent again gets the same answer, and the workflow has run once.
func TestARequestSentAgainWithItsKeyGetsTheFirstAnswer(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		last := workflow.Node{ID: "last", Name: "Last", Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: map[string]any{"assignments": map[string]any{"run": map[string]any{"mode": "expression", "value": "{{ $execution.id }}"}}, "include": "none"}}
		cookie := respondNode(`{{ JSON.stringify({ run: $execution.id, token: "s3cret-token" }) }}`, 201)
		cookie.Parameters["responseHeaders"] = map[string]any{"Set-Cookie": "sid=s3cret; HttpOnly", "X-Order": "7"}
		workflows := map[string]struct {
			parameters map[string]any
			after      []workflow.Node
			settings   map[string]any
			status     int
		}{
			"respond node":         {after: []workflow.Node{cookie}, status: http.StatusCreated},
			"last node":            {parameters: map[string]any{"responseMode": "lastNode"}, after: []workflow.Node{last}, status: http.StatusOK},
			"immediately":          {parameters: map[string]any{"responseMode": "immediate", "options": map[string]any{"responseCode": float64(202), "responseData": "taken"}}, status: http.StatusAccepted},
			"no answer at all":     {parameters: map[string]any{"responseMode": "responseNode"}, status: http.StatusOK},
			"a run that fails":     {after: []workflow.Node{cookie}, status: http.StatusInternalServerError},
			"chosen to be fast":    {parameters: map[string]any{"options": map[string]any{"execution": "fast"}}, after: []workflow.Node{cookie}, status: http.StatusCreated},
			"chosen to be durable": {parameters: map[string]any{"options": map[string]any{"execution": "durable"}}, after: []workflow.Node{cookie}, status: http.StatusCreated},
			"runs that are not kept": {after: []workflow.Node{cookie}, status: http.StatusCreated,
				settings: map[string]any{"saveDataSuccessExecution": "none", "saveDataErrorExecution": "none"}},
		}
		for name, test := range workflows {
			t.Run(name, func(t *testing.T) {
				failing := name == "a run that fails"
				s.step.do = func(_ context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
					if failing {
						return nil, errors.New("halfway")
					}
					return workflow.NodeOutput{input["main"]}, nil
				}
				parameters := keyedEndpoint("", test.parameters)
				target := "/" + strings.ReplaceAll(name, " ", "-")
				parameters["path"] = target
				document := endpointDocument(name, parameters, append([]workflow.Node{s.step.node("charge")}, test.after...)...)
				if test.settings != nil {
					document.Settings = test.settings
				}
				s.activate(t, document)
				ran := s.step.calls.Load()
				const key = "7a1c9f0e-2f5b-4c3d-9e10-4b2f8d6a1c33"
				target = "/v1" + target
				first := s.post(target+"?b=2&a=1", key, `{"sku":"A-1","qty":2}`, "Origin", "https://shop.example")
				if first.Code != test.status {
					t.Fatalf("the first request = %d %s, want %d", first.Code, first.Body, test.status)
				}
				// Written anew, as a client's second try is.
				again := s.post(target+"?a=1&b=2", key, "{ \"qty\": 2,\n \"sku\": \"A-1\" }", "Origin", "https://shop.example")
				if got := again.Header().Get("Access-Control-Expose-Headers"); got != "Idempotent-Replayed" {
					t.Errorf("Access-Control-Expose-Headers = %q", got)
				}
				repeats(t, "the retry", first, again)
				// The answer does not hang on the run's record.
				s.deleteRuns(t)
				repeats(t, "the retry after the run was deleted", first, s.post(target+"?a=1&b=2", key, `{"qty":2,"sku":"A-1"}`, "Origin", "https://shop.example"))
				if calls := s.step.calls.Load() - ran; calls != 1 {
					t.Errorf("the workflow ran %d times, want once", calls)
				}
			})
		}
	})
}

// The key names one request. Another one under it is refused, whatever part of
// it differs, and is not run.
func TestAKeyIsForOneRequest(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.activate(t, endpointDocument("Ship", keyedEndpoint("/orders/:id/ship", nil), s.step.node("ship"), respondNode(`{{ $execution.id }}`, 200)))
		s.orders(t, nil)
		first := s.post("/v1/orders/1/ship?fast=1", "k-1", `{"n":9007199254740993}`)
		if first.Code != http.StatusOK {
			t.Fatalf("the first request = %d %s", first.Code, first.Body)
		}
		for label, request := range map[string]*http.Request{
			"another path parameter": s.request(http.MethodPost, "/v1/orders/2/ship?fast=1", "k-1", `{"n":9007199254740993}`),
			"another query":          s.request(http.MethodPost, "/v1/orders/1/ship?fast=2", "k-1", `{"n":9007199254740993}`),
			"another body":           s.request(http.MethodPost, "/v1/orders/1/ship?fast=1", "k-1", `{"n":9007199254740992}`),
			"no body":                s.request(http.MethodPost, "/v1/orders/1/ship?fast=1", "k-1", ``),
			"another kind of body":   s.request(http.MethodPost, "/v1/orders/1/ship?fast=1", "k-1", `{"n":9007199254740993}`, "Content-Type", "text/plain"),
		} {
			refusedWith(t, label, serve(s.router, request), http.StatusConflict, "idempotency_key_reused")
		}
		if calls := s.step.calls.Load(); calls != 1 {
			t.Errorf("the workflow ran %d times, want once", calls)
		}
		// The same key means something else on another endpoint.
		if other := s.post("/v1/orders", "k-1", `{"n":9007199254740993}`); other.Code != http.StatusCreated || other.Header().Get("Idempotent-Replayed") != "" {
			t.Errorf("the key on another endpoint = %d %s, want a run of its own", other.Code, other.Body)
		}
	})
}

// A form's boundary is drawn anew for every try, and is no part of what was
// asked for. What the fields say is. TestAnUploadSentAgainWithItsKeyRunsOnce has
// the files.
func TestAFormSentAgainIsTheSameRequest(t *testing.T) {
	s := newKeyedServer(t, newHarness(t))
	s.orders(t, nil)
	form := func(boundary, value string) *httptest.ResponseRecorder {
		body := fmt.Sprintf("--%[1]s\r\nContent-Disposition: form-data; name=\"n\"\r\n\r\n1\r\n--%[1]s\r\nContent-Disposition: form-data; name=\"f\"\r\n\r\n%[2]s\r\n--%[1]s--\r\n", boundary, value)
		return s.post("/v1/orders", "form", body, "Content-Type", "multipart/form-data; boundary="+boundary)
	}
	first := form("one", "a")
	repeats(t, "the form sent again", first, form("two", "a"))
	refusedWith(t, "another value", form("three", "b"), http.StatusConflict, "idempotency_key_reused")
}

// Two callers may well pick the same key. Neither may ever read what the other
// was told.
func TestAnAnswerIsOnlyForItsCaller(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		keys := s.withEndpointKeys(t)
		s.orders(t, map[string]any{"authentication": nodes.EndpointAuthAPIKey})
		first, second := s.mintKey(t, keys, s.tenant, repository.EndpointKeySpec{Name: "A"}), s.mintKey(t, keys, s.tenant, repository.EndpointKeySpec{Name: "B"})
		as := func(token string) *httptest.ResponseRecorder {
			return s.post("/v1/orders", "same", `{}`, "X-API-Key", token)
		}
		mine, theirs := as(first), as(second)
		if mine.Code != http.StatusCreated || theirs.Code != http.StatusCreated || mine.Body.String() == theirs.Body.String() || theirs.Header().Get("Idempotent-Replayed") != "" {
			t.Errorf("two callers with one key got %d %s and %d %s, want a run each", mine.Code, mine.Body, theirs.Code, theirs.Body)
		}
		repeats(t, "the first caller again", mine, as(first))
		repeats(t, "the second caller again", theirs, as(second))
		if stranger := as("kfk1_unknown_key"); stranger.Code != http.StatusUnauthorized {
			t.Errorf("a caller without a key = %d %s, want 401", stranger.Code, stranger.Body)
		}
	})
}

// A token is renewed between a request and its retry, and still speaks for the
// same caller.
func TestATokensCallerIsWhomItSpeaksFor(t *testing.T) {
	s := newKeyedServer(t, newHarness(t))
	const secret = "a-shared-secret-of-some-length-00"
	record, err := s.credentials.Create(context.Background(), s.tenant, credentials.Record{
		Name: "Tokens", Type: "jwtAuth", Fields: map[string]string{"keyType": "passphrase", "algorithm": "HS256", "secret": secret},
	})
	if err != nil {
		t.Fatal(err)
	}
	document := endpointDocument("Orders", keyedEndpoint("/orders", map[string]any{"authentication": nodes.WebhookAuthJWT}),
		s.step.node("charge"), respondNode(`{{ $execution.id }}`, 201))
	document.Nodes[0].Credentials = map[string]string{"jwtAuth": record.ID}
	s.activate(t, document)
	as := func(claims jwt.MapClaims) *httptest.ResponseRecorder {
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
		if err != nil {
			t.Fatal(err)
		}
		return s.post("/v1/orders", "same", `{}`, "Authorization", "Bearer "+token)
	}
	now := time.Now().Unix()
	ana := as(jwt.MapClaims{"iss": "shop", "sub": "ana", "iat": now, "exp": now + 60, "jti": "1", "scope": "a"})
	if ana.Code != http.StatusCreated {
		t.Fatalf("the first request = %d %s", ana.Code, ana.Body)
	}
	repeats(t, "with a new token", ana, as(jwt.MapClaims{"iss": "shop", "sub": "ana", "iat": now + 1, "exp": now + 90, "jti": "2", "scope": "a b"}))
	unnamed := as(jwt.MapClaims{"user": "ana", "exp": now + 60})
	repeats(t, "without a subject, with a new token", unnamed, as(jwt.MapClaims{"user": "ana", "exp": now + 90}))
	for label, claims := range map[string]jwt.MapClaims{
		"another subject":                    {"iss": "shop", "sub": "ben", "exp": now + 60},
		"the same subject of another issuer": {"iss": "other", "sub": "ana", "exp": now + 60},
		"without a subject, another user":    {"user": "ben", "exp": now + 60},
	} {
		if other := as(claims); other.Code != http.StatusCreated || other.Header().Get("Idempotent-Replayed") != "" {
			t.Errorf("%s = %d %s, want a run of their own", label, other.Code, other.Body)
		}
	}
}

// blocked has the acting node wait, until release, once it is entered.
func (s keyedServer) blocked(t *testing.T) (entered chan struct{}, release func()) {
	t.Helper()
	entered, hold := make(chan struct{}, 16), make(chan struct{})
	release = sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	s.step.do = func(ctx context.Context, input workflow.NodeInput) (workflow.NodeOutput, error) {
		entered <- struct{}{}
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return workflow.NodeOutput{input["main"]}, nil
	}
	return entered, release
}

func reached(t *testing.T, what string, happened <-chan struct{}) {
	t.Helper()
	select {
	case <-happened:
	case <-time.After(10 * time.Second):
		t.Fatalf("never happened: %s", what)
	}
}

// Of equal requests at the same moment one runs, on whichever of two servers
// they arrive, and the others are told to come back for its answer.
func TestEqualRequestsAtTheSameMomentRunOnce(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		other, _ := newHarnessOn(t, h.db, h.tenant).endpointServer(t)
		_, release := s.blocked(t)
		const senders = 12
		var answers [senders]*httptest.ResponseRecorder
		var conflicts atomic.Int64
		var requests sync.WaitGroup
		for index := range senders {
			requests.Go(func() {
				router := s.router
				if index%2 == 1 {
					router = other
				}
				for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
					answer := serve(router, s.request(http.MethodPost, "/v1/orders", "race", `{}`))
					if answer.Code != http.StatusConflict {
						answers[index] = answer
						return
					}
					if answer.Header().Get("Retry-After") == "" || problemDetail(t, answer)["code"] != "idempotency_key_in_flight" {
						t.Errorf("a request beside the first = %d %s", answer.Code, answer.Body)
						return
					}
					if conflicts.Add(1) == senders-1 {
						release()
					}
				}
				t.Error("a request never got the answer")
			})
		}
		requests.Wait()
		firsts := 0
		for index, answer := range answers {
			if answer == nil {
				continue
			}
			if answer.Header().Get("Idempotent-Replayed") == "" {
				firsts++
			}
			if answer.Code != http.StatusCreated || answer.Body.String() != answers[0].Body.String() {
				t.Errorf("request %d = %d %s, want everybody to get %s", index, answer.Code, answer.Body, answers[0].Body)
			}
		}
		if calls := s.step.calls.Load(); calls != 1 || firsts != 1 {
			t.Errorf("%d requests ran the workflow %d times, and %d of them were the first", senders, calls, firsts)
		}
	})
}

// What is refused before a run exists has not used the key.
func TestARefusedRequestLeavesItsKeyUnused(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		keys := s.withEndpointKeys(t)
		s.orders(t, map[string]any{"authentication": nodes.EndpointAuthAPIKey, "options": map[string]any{
			"bodySchema": `{"type":"object","required":["sku"]}`,
		}})
		token := s.mintKey(t, keys, s.tenant, repository.EndpointKeySpec{Name: "A"})
		if answer := s.post("/v1/orders", "k", `{}`, "X-API-Key", token); answer.Code != http.StatusBadRequest {
			t.Errorf("a request without its sku = %d %s", answer.Code, answer.Body)
		}
		if answer := s.post("/v1/orders", "k", `{"sku":"A"}`); answer.Code != http.StatusUnauthorized {
			t.Errorf("a request without a key = %d %s", answer.Code, answer.Body)
		}
		s.runner.fails = errors.New("the queue is unavailable")
		if answer := s.post("/v1/orders", "k", `{"sku":"B"}`, "X-API-Key", token); answer.Code != http.StatusInternalServerError {
			t.Errorf("a request that could not be queued = %d %s", answer.Code, answer.Body)
		}
		s.runner.fails = fmt.Errorf("%w: away", repository.ErrUnavailable)
		if answer := s.post("/v1/orders", "k", `{"sku":"C"}`, "X-API-Key", token); answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") == "" {
			t.Errorf("a request while the database is away = %d %s", answer.Code, answer.Body)
		}
		if rows := countRows(t, s.harness, "endpoint_answers"); rows != 0 {
			t.Errorf("the refused requests left %d keys", rows)
		}
		first := s.post("/v1/orders", "k", `{"sku":"D"}`, "X-API-Key", token)
		if first.Code != http.StatusCreated || first.Header().Get("Idempotent-Replayed") != "" || s.step.calls.Load() != 1 {
			t.Errorf("the corrected request = %d %s after %d runs, want it to run", first.Code, first.Body, s.step.calls.Load())
		}
	})
}

func TestAFullQueueTurnsAwayAFirstRequestAndNotItsRepeat(t *testing.T) {
	h := newHarnessWith(t, func(deps *engine.ServiceDeps) { deps.MaxQueuedPerTenant = 1 })
	s := newKeyedServer(t, h)
	s.orders(t, nil)
	first := s.post("/v1/orders", "k-1", `{}`)
	if first.Code != http.StatusCreated {
		t.Fatalf("the first request = %d %s", first.Code, first.Body)
	}
	// The one worker is busy and one more run waits: the queue is full.
	entered, release := s.blocked(t)
	var waiting sync.WaitGroup
	waiting.Go(func() { s.post("/v1/orders", "busy", `{}`) })
	reached(t, "the worker is busy", entered)
	waiting.Go(func() { s.post("/v1/orders", "queued", `{}`) })
	eventually(t, "a run waits", func() bool { return s.queuedCount() == 3 })

	refused := s.post("/v1/orders", "k-2", `{}`)
	if refused.Code != http.StatusTooManyRequests {
		t.Errorf("a first request to a full queue = %d %s, want 429", refused.Code, refused.Body)
	}
	repeats(t, "a repeat while the queue is full", first, s.post("/v1/orders", "k-1", `{}`))
	release()
	waiting.Wait()
	if later := s.post("/v1/orders", "k-2", `{}`); later.Code != http.StatusCreated || later.Header().Get("Idempotent-Replayed") != "" {
		t.Errorf("the refused request later = %d %s, want it to run", later.Code, later.Body)
	}
}

// A server that dies between the claim and the run leaves a key that is held
// for a moment and a request that never ran.
func TestARetryRunsWhatAServerClaimedAndNeverRan(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		s.runner.panics = "the server died"
		func() {
			defer func() { _ = recover() }()
			s.post("/v1/orders", "k", `{}`)
			t.Error("the request did not die")
		}()
		refusedWith(t, "a retry while the claim stands", s.post("/v1/orders", "k", `{}`), http.StatusConflict, "idempotency_key_in_flight")
		var held []struct{ ExpiresAt time.Time }
		if err := s.db.Raw("SELECT expires_at FROM endpoint_answers WHERE tenant_id = ?", s.tenant.ID).Scan(&held).Error; err != nil || len(held) != 1 || time.Until(held[0].ExpiresAt) > 15*time.Second {
			t.Fatalf("the key is held until %+v (%v), want a few seconds", held, err)
		}
		s.expireAnswers(t)
		first := s.post("/v1/orders", "k", `{}`)
		if first.Code != http.StatusCreated || first.Header().Get("Idempotent-Replayed") != "" {
			t.Fatalf("the retry = %d %s, want it to run", first.Code, first.Body)
		}
		repeats(t, "the retry after that", first, s.post("/v1/orders", "k", `{}`))
		if calls := s.step.calls.Load(); calls != 1 {
			t.Errorf("the workflow ran %d times", calls)
		}
	})
}

func (h harness) expireAnswers(t *testing.T) {
	t.Helper()
	if err := h.db.Exec("UPDATE endpoint_answers SET expires_at = ? WHERE tenant_id = ?", time.Now().UTC().Add(-time.Second), h.tenant.ID).Error; err != nil {
		t.Fatal(err)
	}
}

// A request that stands still for longer than its claim must not run beside the
// retry that took the key over.
func TestARequestThatLostItsClaimDoesNotRun(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		var retry *httptest.ResponseRecorder
		s.runner.before = func() {
			s.expireAnswers(t)
			retry = s.post("/v1/orders", "k", `{}`)
		}
		slow := s.post("/v1/orders", "k", `{}`)
		if retry == nil || retry.Code != http.StatusCreated {
			t.Fatalf("the retry = %+v, want it to run", retry)
		}
		repeats(t, "the request that stood still", retry, slow)
		if calls := s.step.calls.Load(); calls != 1 {
			t.Errorf("the workflow ran %d times", calls)
		}
	})
}

// The run was stored and the server was not told.
func TestARunThatWasStoredAfterAllKeepsItsKey(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		s.runner.failsAfter = errors.New("the connection broke after the write")
		first := s.post("/v1/orders", "k", `{}`)
		if first.Code != http.StatusCreated {
			t.Fatalf("the request = %d %s, want its run's answer", first.Code, first.Body)
		}
		repeats(t, "the retry", first, s.post("/v1/orders", "k", `{}`))
	})
}

// The server dies after the run answered and before the answer was kept. The
// run still has it, and once the run is gone nobody makes one up.
func TestAnAnswerThatWasNotKeptIsReadFromTheRun(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		s.activate(t, endpointDocument("Last", keyedEndpoint("/last", map[string]any{"responseMode": "lastNode"}), s.step.node("charge")))
		for _, target := range []string{"/v1/orders", "/v1/last"} {
			first := s.post(target, "k", `{"n":1}`)
			settled()
			s.forget(t)
			repeats(t, target+" from the run", first, s.post(target, "k", `{"n":1}`))
			// Kept by the repeat, for the ones after the run is gone.
			s.deleteRuns(t)
			repeats(t, target+" once the run is gone", first, s.post(target, "k", `{"n":1}`))
			s.forget(t)
			refusedWith(t, target+" with nothing left", s.post(target, "k", `{"n":1}`), http.StatusGone, "idempotency_answer_gone")
		}
		if calls := s.step.calls.Load(); calls != 2 {
			t.Errorf("two requests ran %d times", calls)
		}
	})
}

// A Respond node answers long before a run may end, and a repeat gets that
// answer without waiting for the rest.
func TestAnAnswerIsReadFromARunThatGoesOn(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.activate(t, endpointDocument("Orders", keyedEndpoint("/orders", nil), respondNode(`{{ $execution.id }}`, 201), s.step.node("later")))
		entered, release := s.blocked(t)
		first := s.post("/v1/orders", "k", `{}`)
		reached(t, "the run goes on", entered)
		s.forget(t)
		var again *httptest.ResponseRecorder
		eventually(t, "the node's answer is stored", func() bool {
			again = s.post("/v1/orders", "k", `{}`)
			return again.Code != http.StatusConflict
		})
		repeats(t, "while the run goes on", first, again)
		release()
	})
}

// The first caller waited too long, or left. The run went on, so a retry is
// neither a second run nor told that the time is over.
func TestARetryGetsTheAnswerItsFirstCallerDidNot(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		for name, leaves := range map[string]bool{"the wait was over": false, "the caller left": true} {
			t.Run(name, func(t *testing.T) {
				h := newHarnessOn(t, h.db, h.tenant)
				s := newKeyedServer(t, h)
				active := s.orders(t, nil)
				defer func() { _, _ = s.workflows.Deactivate(context.Background(), s.tenant, active.ID) }()
				entered, release := s.blocked(t)
				key := strings.ReplaceAll(name, " ", "-")
				request := s.request(http.MethodPost, "/v1/orders", key, `{}`)
				ctx, leave := context.WithCancel(request.Context())
				defer leave()
				first := make(chan *httptest.ResponseRecorder, 1)
				go func() { first <- serve(s.router, request.WithContext(ctx)) }()
				reached(t, "the run goes on", entered)
				if leaves {
					leave()
				}
				answer := <-first
				if !leaves && answer.Code != http.StatusGatewayTimeout {
					t.Errorf("the first caller got %d %s, want 504", answer.Code, answer.Body)
				}
				refusedWith(t, "a retry while it runs", s.post("/v1/orders", key, `{}`), http.StatusConflict, "idempotency_key_in_flight")
				release()
				var retry *httptest.ResponseRecorder
				eventually(t, "the retry is answered", func() bool {
					retry = s.post("/v1/orders", key, `{}`)
					return retry.Code != http.StatusConflict
				})
				if retry.Code != http.StatusCreated || retry.Header().Get("Idempotent-Replayed") != "true" || !strings.Contains(retry.Body.String(), "s3cret-token") {
					t.Errorf("the retry = %d %s, want the run's answer", retry.Code, retry.Body)
				}
				if calls := s.step.calls.Load(); calls != 1 {
					t.Errorf("the workflow ran %d times", calls)
				}
			})
		}
	})
}

// A server that stops takes no new request, and the words it takes its leave of
// a waiting caller with are not the workflow's answer.
func TestAStoppingServersOwnWordsAreNotKept(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		entered, release := s.blocked(t)
		stopping, stop := context.WithCancelCause(context.Background())
		defer stop(context.Canceled)
		leaving := shutdown.Release(stopping, s.router)
		first := make(chan *httptest.ResponseRecorder, 1)
		go func() { first <- serve(leaving, s.request(http.MethodPost, "/v1/orders", "k", `{}`)) }()
		reached(t, "the run goes on", entered)
		stop(shutdown.Cause(time.Now(), 200*time.Millisecond))
		if answer := <-first; answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") != "" {
			t.Errorf("the waiting caller got %d %s, want 503", answer.Code, answer.Body)
		}
		if late := serve(leaving, s.request(http.MethodPost, "/v1/orders", "late", `{}`)); late.Code != http.StatusServiceUnavailable || late.Header().Get("Retry-After") == "" {
			t.Errorf("a request to a stopping server = %d %s, want it sent elsewhere", late.Code, late.Body)
		}
		if rows := countRows(t, s.harness, "endpoint_answers"); rows != 1 {
			t.Errorf("%d keys are used, want the first request's alone", rows)
		}
		release()
		var retry *httptest.ResponseRecorder
		eventually(t, "the retry is answered", func() bool {
			retry = s.post("/v1/orders", "k", `{}`)
			return retry.Code != http.StatusConflict
		})
		if retry.Code != http.StatusCreated || s.step.calls.Load() != 1 {
			t.Errorf("the retry = %d %s after %d runs, want the run's answer", retry.Code, retry.Body, s.step.calls.Load())
		}
	})
}

// An answer too large to keep reaches its caller whole, and a repeat as long as
// the run is there.
func TestAnAnswerTooLargeToKeepIsReadFromTheRun(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.activate(t, endpointDocument("Large", keyedEndpoint("/large/:size", nil), s.step.node("make"),
			respondNode(`{{ $execution.id + "x".repeat(Number($json.params.size)) }}`, 200)))
		for size, kept := range map[int]bool{1<<20 - 1000: true, 1<<20 + 1: false} {
			target, key := "/v1/large/"+strconv.Itoa(size), strconv.Itoa(size)
			first := s.post(target, key, `{}`)
			if first.Code != http.StatusOK || first.Body.Len() < size {
				t.Fatalf("an answer of %d bytes = %d with %d bytes: %.200s", size, first.Code, first.Body.Len(), first.Body)
			}
			settled()
			repeats(t, key+" bytes", first, s.post(target, key, `{}`))
			s.deleteRuns(t)
			again := s.post(target, key, `{}`)
			if kept {
				repeats(t, key+" bytes once the run is gone", first, again)
			} else {
				refusedWith(t, key+" bytes once the run is gone", again, http.StatusGone, "idempotency_answer_gone")
			}
		}
		if calls := s.step.calls.Load(); calls != 2 {
			t.Errorf("two requests ran %d times", calls)
		}
	})
}

// A repeat reads the run back, and takes its turn among the readers of large
// runs: one that there is no memory for is refused, and not run again.
func TestARepeatDoesNotReadMoreThanTheServerHasMemoryFor(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.activate(t, endpointDocument("Huge", keyedEndpoint("/huge", nil), s.step.node("make"),
			respondNode(`{{ "x".repeat(6000000) }}`, 200)))
		first := s.post("/v1/huge", "once", `{}`)
		if first.Code != http.StatusOK || first.Body.Len() < 6000000 {
			t.Fatalf("the first answer = %d with %d bytes: %.200s", first.Code, first.Body.Len(), first.Body)
		}
		settled()
		done, err := h.runtime.ReadMemory(t.Context(), testReadMemory/2)
		if err != nil {
			t.Fatal(err)
		}
		again := s.post("/v1/huge", "once", `{}`)
		if again.Code != http.StatusServiceUnavailable || again.Header().Get("Retry-After") == "" {
			t.Errorf("the repeat = %d with %d bytes: %.200s", again.Code, again.Body.Len(), again.Body)
		}
		done()
		repeats(t, "once there is room", first, s.post("/v1/huge", "once", `{}`))
		if calls := s.step.calls.Load(); calls != 1 {
			t.Errorf("one request ran %d times", calls)
		}
	})
}

// Whoever repeats a request and takes nothing holds what is still to be sent, for
// a while, and not the run it is from for as long as they like.
func TestARepeatThatNobodyTakesLetsGoOfTheMemory(t *testing.T) {
	defer func(within time.Duration) { paced.HeldWithin = within }(paced.HeldWithin)
	paced.HeldWithin = 2 * time.Second
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.activate(t, endpointDocument("Large", keyedEndpoint("/large", nil), s.step.node("make"), respondNode(`{{ "x".repeat(5000000) }}`, 200)))
		first := s.post("/v1/large", "once", `{}`)
		if first.Code != http.StatusOK || first.Body.Len() != 5000000 {
			t.Fatalf("the first answer = %d with %d bytes", first.Code, first.Body.Len())
		}
		settled()
		repeats(t, "in full", first, s.post("/v1/large", "once", `{}`))
		server := httptest.NewServer(s.router)
		defer server.Close()
		connection, err := net.Dial("tcp", server.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer connection.Close()
		_ = connection.(*net.TCPConn).SetReadBuffer(64 << 10)
		if err := s.request(http.MethodPost, "/v1/large", "once", `{}`).Write(connection); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(connection, make([]byte, 1000)); err != nil {
			t.Fatal(err)
		}
		others := func(bytes int64) error {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			done, err := h.runtime.ReadMemory(ctx, bytes)
			if err == nil {
				done()
			}
			return err
		}
		began := time.Now()
		if err := others(48 << 20); err != nil || time.Since(began) > 5*time.Second {
			t.Errorf("while it is sent, others get %v after %s", err, time.Since(began))
		}
		if err := others(56 << 20); err != nil || time.Since(began) > 10*time.Second {
			t.Errorf("a caller who takes nothing keeps the memory: %v after %s", err, time.Since(began))
		}
		rest, err := io.Copy(io.Discard, connection)
		if err == nil && rest >= 5000000 {
			t.Error("the caller got it all after all: this test says nothing")
		}
	})
}

// A file is an answer like any other: its bytes are kept, and not only the
// name of a file that is deleted with its run.
func TestAFileAnswerIsKeptAsItsBytes(t *testing.T) {
	h, store := harnessWithFiles(t)
	h.handler.(*webhook.Handler).WithBinaries(store)
	payload := filePayload()
	document := fileResponder(t, "file", upstreamFile(t, payload), map[string]any{"respondWith": "binary", "responseCode": float64(201)})
	document.Nodes[0] = workflow.Node{ID: "trigger", Name: "API Endpoint", Type: nodes.APIEndpointNodeType, TypeVersion: workflow.V(1), Parameters: keyedEndpoint("/report", nil)}
	s := newKeyedServer(t, h)
	s.activate(t, document)
	first := s.post("/v1/report", "k", `{}`)
	if first.Code != http.StatusCreated || !bytes.Equal(first.Body.Bytes(), payload) {
		t.Fatalf("the first request = %d with %d bytes", first.Code, first.Body.Len())
	}
	settled()
	s.forget(t)
	repeats(t, "from the run's file", first, s.post("/v1/report", "k", `{}`))
	if _, err := store.DeleteTenant(s.tenant.ID); err != nil {
		t.Fatal(err)
	}
	s.deleteRuns(t)
	repeats(t, "once the file is gone", first, s.post("/v1/report", "k", `{}`))
}

// The text of a stream is a preview of its result. A repeat gets the result.
func TestARepeatedStreamIsItsResult(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		provider := streamingProvider(t, []string{"Halo", " kabar"})
		s := newKeyedServer(t, h)
		s.activate(t, chatEndpointDocument("Chat", map[string]any{"responseMode": "streaming"}, provider.URL))
		first := s.post("/v1/chat", "k", `{}`)
		deltas, last, result := streamedEvents(t, first.Body.String())
		if len(deltas) == 0 || last != "done" {
			t.Fatalf("the first stream = %d %s", first.Code, first.Body)
		}
		for _, step := range []struct {
			name   string
			before func()
		}{
			{"as it was kept", func() {}},
			{"from the run", func() { settled(); s.forget(t) }},
			{"once the run is gone", func() { s.deleteRuns(t) }},
		} {
			step.before()
			again := s.post("/v1/chat", "k", `{}`)
			deltas, last, repeated := streamedEvents(t, again.Body.String())
			if again.Code != first.Code || again.Header().Get("Idempotent-Replayed") != "true" || again.Header().Get("Content-Type") != first.Header().Get("Content-Type") ||
				len(deltas) != 0 || last != "done" || repeated != result {
				t.Errorf("%s: the repeat = %d %s, want only the result %s", step.name, again.Code, again.Body, result)
			}
		}
		if runs := s.queuedCount(); runs != 1 {
			t.Errorf("the stream was run %d times", runs)
		}
	})
}

// After its time a key is new again, whether or not the sweep has come by, and
// the sweep takes only what is over.
func TestAKeyIsForgottenAfterItsTime(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		first := s.post("/v1/orders", "k", `{}`)
		var until []struct{ ExpiresAt time.Time }
		if err := s.db.Raw("SELECT expires_at FROM endpoint_answers WHERE tenant_id = ?", s.tenant.ID).Scan(&until).Error; err != nil || len(until) != 1 ||
			time.Until(until[0].ExpiresAt) < 23*time.Hour || time.Until(until[0].ExpiresAt) > 24*time.Hour {
			t.Errorf("the answer is kept until %+v (%v), want a day", until, err)
		}
		// The answer comes before the run has ended, and the key stands until then.
		settled()
		s.expireAnswers(t)
		second := s.post("/v1/orders", "k", `{}`)
		if second.Code != http.StatusCreated || second.Body.String() == first.Body.String() || s.step.calls.Load() != 2 {
			t.Errorf("a day later = %d %s, want a new run", second.Code, second.Body)
		}
		settled()
		s.expireAnswers(t)
		kept := s.post("/v1/orders", "other", `{}`)
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			webhook.SweepEndpointAnswers(ctx, repository.NewEndpointAnswerStore(s.db.DB), time.Hour, nil, nil)
		}()
		eventually(t, "the sweep", func() bool { return countRows(t, s.harness, "endpoint_answers") == 1 })
		stop()
		<-done
		repeats(t, "a key whose time is not over", kept, s.post("/v1/orders", "other", `{}`))
	})
}

func TestWhatAnEndpointDoesWithAKeyIsItsAuthorsChoice(t *testing.T) {
	s := newKeyedServer(t, newHarness(t))
	option := func(method, choice string) map[string]any {
		return map[string]any{"method": method, "path": "/" + strings.ToLower(method) + choice, "options": map[string]any{"idempotencyKey": choice}}
	}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		for _, choice := range []string{"", "accept", "require", "ignore"} {
			t.Run(method+" "+choice, func(t *testing.T) {
				s.activate(t, endpointDocument(method+choice, keyedEndpoint("", option(method, choice)), s.step.node("act"),
					respondNode(`{{ JSON.stringify({ run: $execution.id, key: $json.headers['idempotency-key'] }) }}`, 200)))
				target := "/v1/" + strings.ToLower(method) + choice
				send := func(key string) *httptest.ResponseRecorder {
					return serve(s.router, s.request(method, target, key, ""))
				}
				honoured := method != http.MethodGet && choice != "ignore"

				first := send("k")
				if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), `"key":"k"`) {
					t.Fatalf("a request with a key = %d %s", first.Code, first.Body)
				}
				if again := send("k"); honoured {
					repeats(t, "the retry", first, again)
				} else if again.Code != http.StatusOK || again.Body.String() == first.Body.String() || again.Header().Get("Idempotent-Replayed") != "" {
					t.Errorf("the second request = %d %s, want a run of its own", again.Code, again.Body)
				}
				calls := s.step.calls.Load()
				if without := send(""); honoured && choice == "require" {
					refusedWith(t, "a request without a key", without, http.StatusBadRequest, "idempotency_key_required")
				} else if without.Code != http.StatusOK || without.Body.String() == first.Body.String() {
					t.Errorf("a request without a key = %d %s, want it to run", without.Code, without.Body)
				} else {
					calls++
				}
				for _, key := range []string{"two words", strings.Repeat("k", 256), "kunci-é"} {
					if malformed := send(key); honoured {
						refusedWith(t, "a malformed key", malformed, http.StatusUnprocessableEntity, "idempotency_key_invalid")
					} else if malformed.Code != http.StatusOK {
						t.Errorf("a key that means nothing here = %d %s", malformed.Code, malformed.Body)
					} else {
						calls++
					}
				}
				if got := s.step.calls.Load(); got != calls {
					t.Errorf("the refused requests ran: %d runs, want %d", got, calls)
				}
			})
		}
	}
}

// countingAnswers counts what is asked of the store.
type countingAnswers struct {
	webhook.EndpointAnswers
	asked atomic.Int64
	fails error
}

func (store *countingAnswers) Find(ctx context.Context, tenantID, key string) (repository.EndpointAnswer, error) {
	store.asked.Add(1)
	if store.fails != nil {
		return repository.EndpointAnswer{}, store.fails
	}
	return store.EndpointAnswers.Find(ctx, tenantID, key)
}

// A request without the header costs what it did: no question to the database,
// and no way through the queue.
func TestARequestWithoutAKeyPaysNothingForIt(t *testing.T) {
	s := newKeyedServer(t, newHarness(t))
	store := &countingAnswers{EndpointAnswers: repository.NewEndpointAnswerStore(s.db.DB)}
	s.handler.(*webhook.Handler).WithEndpointAnswers(store, 0)
	s.orders(t, nil)
	if answer := s.post("/v1/orders", "", `{}`); answer.Code != http.StatusCreated {
		t.Fatalf("a request without a key = %d %s", answer.Code, answer.Body)
	}
	if asked := store.asked.Load(); asked != 0 || s.queuedCount() != 0 {
		t.Errorf("it asked for an answer %d times and queued %d runs", asked, s.queuedCount())
	}
	if answer := s.post("/v1/orders", "k", `{}`); answer.Code != http.StatusCreated || store.asked.Load() == 0 || s.queuedCount() != 1 {
		t.Errorf("a request with one = %d %s", answer.Code, answer.Body)
	}
}

// Its sender takes a retry to be safe, so a request whose key cannot be looked
// after is not run at all.
func TestARequestWhoseKeyCannotBeCheckedIsNotRun(t *testing.T) {
	s := newKeyedServer(t, newHarness(t))
	s.orders(t, nil)
	for name, answers := range map[string]webhook.EndpointAnswers{
		"the store fails": &countingAnswers{fails: errors.New("no connection")}, "there is no store": nil,
	} {
		s.handler.(*webhook.Handler).WithEndpointAnswers(answers, 0)
		if answer := s.post("/v1/orders", "k", `{}`); answer.Code != http.StatusServiceUnavailable || strings.Contains(answer.Body.String(), "connection") {
			t.Errorf("%s: %d %s, want 503", name, answer.Code, answer.Body)
		}
	}
	if calls := s.step.calls.Load(); calls != 0 {
		t.Errorf("the workflow ran %d times", calls)
	}
}

// The key does not weaken the guard against a signed request that was caught
// and sent again: it runs once whatever key it comes with, and never yields the
// workflow's answer. A sender that signs its retry anew gets it.
func TestAKeyDoesNotLiftTheReplayGuard(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		const secret = "signed-and-keyed-secret-1"
		document := endpointDocument("Orders", keyedEndpoint("/orders", map[string]any{"authentication": nodes.WebhookAuthHMAC}),
			s.step.node("charge"), respondNode(`{{ JSON.stringify({ order: $execution.id, token: "s3cret-token" }) }}`, 201))
		document.Nodes[0].Credentials = map[string]string{"hmacAuth": s.hmacCredential(t, s.tenant, secret)}
		s.activate(t, document)
		send := func(stamp, key string) *httptest.ResponseRecorder {
			return s.post("/v1/orders", key, `{"n":1}`, "X-Signature", signBody(secret, stamp, `{"n":1}`), "X-Signature-Timestamp", stamp)
		}
		now := time.Now().Unix()
		stamp, later, latest := strconv.FormatInt(now, 10), strconv.FormatInt(now+1, 10), strconv.FormatInt(now+2, 10)
		first := send(stamp, "k")
		if first.Code != http.StatusCreated {
			t.Fatalf("the first request = %d %s", first.Code, first.Body)
		}
		guarded := func(label string, answer *httptest.ResponseRecorder) {
			t.Helper()
			if _, duplicate := duplicateOf(t, answer); !duplicate || strings.Contains(answer.Body.String(), "s3cret") {
				t.Errorf("%s = %d %s, want a duplicate without the answer", label, answer.Code, answer.Body)
			}
		}
		guarded("the caught request", send(stamp, "k"))
		guarded("the caught request without its key", send(stamp, ""))
		guarded("the caught request under another key", send(stamp, "mine"))
		repeats(t, "a retry signed anew", first, send(later, "k"))
		guarded("that retry, caught", send(later, "k"))
		if fresh := send(latest, "mine"); fresh.Code != http.StatusCreated || fresh.Header().Get("Idempotent-Replayed") != "" {
			t.Errorf("a request of its own = %d %s: a caught one took its key", fresh.Code, fresh.Body)
		}
		if calls := s.step.calls.Load(); calls != 2 {
			t.Errorf("the workflow ran %d times, want 2", calls)
		}

		// The server died after both claims, and the retry is signed the same.
		stamp = strconv.FormatInt(now+3, 10)
		s.runner.panics = "the server died"
		func() {
			defer func() { _ = recover() }()
			send(stamp, "died")
		}()
		s.expireAnswers(t)
		if retry := send(stamp, "died"); retry.Code != http.StatusCreated {
			t.Errorf("the retry of a request that never ran = %d %s, want it to run", retry.Code, retry.Body)
		}
		guarded("and once more", send(stamp, "died"))
	})
}

// Two workspaces with the same endpoint and the same key have nothing to do
// with each other.
func TestAnotherWorkspacesAnswerIsNotFound(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		first := s.post("/v1/orders", "k", `{}`)
		neighbour := newHarnessOn(t, h.db, repository.TenantScope{ID: "idempotency-neighbour"})
		other := newKeyedServer(t, neighbour)
		active := other.orders(t, nil)
		defer func() {
			_, _ = other.workflows.Deactivate(context.Background(), other.tenant, active.ID)
			settled()
			for _, table := range []string{"endpoint_answers", "execution_node_runs", "executions"} {
				other.db.Exec("DELETE FROM "+table+" WHERE tenant_id = ?", other.tenant.ID)
			}
		}()
		if theirs := other.post("/v1/orders", "k", `{}`); theirs.Code != http.StatusCreated || theirs.Header().Get("Idempotent-Replayed") != "" || theirs.Body.String() == first.Body.String() {
			t.Errorf("the neighbour got %d %s", theirs.Code, theirs.Body)
		}
		var names []string
		if err := s.db.Raw("SELECT key_hash FROM endpoint_answers WHERE tenant_id = ?", s.tenant.ID).Scan(&names).Error; err != nil || len(names) != 1 || strings.Contains(names[0], "k") {
			t.Fatalf("the stored keys are %q (%v), want one digest", names, err)
		}
		store := repository.NewEndpointAnswerStore(s.db.DB)
		if _, err := store.Find(context.Background(), other.tenant.ID, names[0]); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("Find() by the neighbour = %v, want not found", err)
		}
	})
}

// A browser on another origin may send the header and read what comes back.
func TestABrowserMaySendAKey(t *testing.T) {
	s := newKeyedServer(t, newHarness(t))
	s.orders(t, nil)
	preflight := s.request(http.MethodOptions, "/v1/orders", "", "", "Origin", "https://shop.example",
		"Access-Control-Request-Method", http.MethodPost, "Access-Control-Request-Headers", "content-type,idempotency-key")
	answer := serve(s.router, preflight)
	if answer.Code != http.StatusNoContent || !strings.Contains(answer.Header().Get("Access-Control-Allow-Headers"), "idempotency-key") ||
		answer.Header().Get("Access-Control-Allow-Origin") != "https://shop.example" {
		t.Errorf("the preflight = %d %v", answer.Code, answer.Header())
	}
	s.post("/v1/orders", "k", `{}`, "Origin", "https://shop.example")
	if again := s.post("/v1/orders", "k", `{}`, "Origin", "https://admin.example"); again.Header().Get("Access-Control-Allow-Origin") != "https://admin.example" {
		t.Errorf("the repeat allows %q, want the origin it came from", again.Header().Get("Access-Control-Allow-Origin"))
	}
}

// A run that somebody cancelled may have done half of its work, so its request
// is not run again either.
func TestACancelledRunIsAnsweredAgain(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		entered, _ := s.blocked(t)
		answered := make(chan *httptest.ResponseRecorder, 1)
		go func() { answered <- s.post("/v1/orders", "k", `{}`) }()
		reached(t, "the run goes on", entered)
		var id string
		if err := s.db.Raw("SELECT id FROM executions WHERE tenant_id = ?", s.tenant.ID).Scan(&id).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := s.runtime.Cancel(context.Background(), s.tenant, id); err != nil {
			t.Fatal(err)
		}
		first := <-answered
		if first.Code != http.StatusInternalServerError {
			t.Errorf("the caller of the cancelled run got %d %s", first.Code, first.Body)
		}
		repeats(t, "the retry", first, s.post("/v1/orders", "k", `{}`))
		if calls := s.step.calls.Load(); calls != 1 {
			t.Errorf("the workflow ran %d times", calls)
		}
	})
}

// signedOrders activates POST /v1/orders for signed requests and returns what
// sends one.
func (s keyedServer) signedOrders(t *testing.T) func(stamp int64, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	const secret = "signed-and-keyed-secret-2"
	document := endpointDocument("Orders", keyedEndpoint("/orders", map[string]any{"authentication": nodes.WebhookAuthHMAC}),
		s.step.node("charge"), respondNode(`{{ JSON.stringify({ order: $execution.id, token: "s3cret-token" }) }}`, 201))
	document.Nodes[0].Credentials = map[string]string{"hmacAuth": s.hmacCredential(t, s.tenant, secret)}
	s.activate(t, document)
	return func(stamp int64, key, body string) *httptest.ResponseRecorder {
		signedAt := strconv.FormatInt(stamp, 10)
		return s.post("/v1/orders", key, body, "X-Signature", signBody(secret, signedAt, body), "X-Signature-Timestamp", signedAt)
	}
}

func duplicateWithoutAnswer(t *testing.T, label string, answer *httptest.ResponseRecorder) {
	t.Helper()
	if executionID, duplicate := duplicateOf(t, answer); !duplicate || !strings.HasPrefix(executionID, "exec_") || strings.Contains(answer.Body.String(), "s3cret") {
		t.Errorf("%s = %d %s, want a duplicate of the run, without its answer", label, answer.Code, answer.Body)
	}
}

// A signed retry that is told to come back, or to take another key, can do so
// with the bytes it has: what was refused has not used the signature up.
func TestARefusedRepeatLeavesItsSignatureUnused(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		send := s.signedOrders(t)
		now := time.Now().Unix()

		s.runner.panics = "the server died"
		func() {
			defer func() { _ = recover() }()
			send(now, "died", `{"n":1}`)
		}()
		refusedWith(t, "a retry while the claim stands", send(now+1, "died", `{"n":1}`), http.StatusConflict, "idempotency_key_in_flight")
		s.expireAnswers(t)
		first := send(now+1, "died", `{"n":1}`)
		if first.Code != http.StatusCreated || s.step.calls.Load() != 1 {
			t.Fatalf("the same bytes once the claim is over = %d %s, want the run that never was", first.Code, first.Body)
		}

		refusedWith(t, "the key for another request", send(now+2, "died", `{"n":2}`), http.StatusConflict, "idempotency_key_reused")
		if fresh := send(now+2, "fresh", `{"n":2}`); fresh.Code != http.StatusCreated || s.step.calls.Load() != 2 {
			t.Errorf("the same bytes under a key of their own = %d %s, want them to run", fresh.Code, fresh.Body)
		}

		entered, release := s.blocked(t)
		answered := make(chan *httptest.ResponseRecorder, 1)
		go func() { answered <- send(now+3, "slow", `{"n":3}`) }()
		reached(t, "the run goes on", entered)
		refusedWith(t, "a retry while the run goes on", send(now+4, "slow", `{"n":3}`), http.StatusConflict, "idempotency_key_in_flight")
		refusedWith(t, "the same bytes a moment later", send(now+4, "slow", `{"n":3}`), http.StatusConflict, "idempotency_key_in_flight")
		// Whoever caught that retry has no second run from it.
		duplicateWithoutAnswer(t, "the caught retry under another key", send(now+4, "mine", `{"n":3}`))
		duplicateWithoutAnswer(t, "the caught retry without its key", send(now+4, "", `{"n":3}`))
		release()
		slow := <-answered
		repeats(t, "the same bytes once the run has answered", slow, send(now+4, "slow", `{"n":3}`))
		duplicateWithoutAnswer(t, "and once more", send(now+4, "slow", `{"n":3}`))
		if calls := s.step.calls.Load(); calls != 3 {
			t.Errorf("the workflow ran %d times, want 3", calls)
		}
	})
}

// One signed request sent twice at the same moment, under two keys, is one run.
// The one that comes second is a duplicate, and its key is still unused.
func TestOneSignatureUnderTwoKeysIsOneRun(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		send := s.signedOrders(t)
		now := time.Now().Unix()
		var inner *httptest.ResponseRecorder
		s.runner.before = func() { inner = send(now, "b", `{}`) }
		outer := send(now, "a", `{}`)
		if inner == nil || inner.Code != http.StatusCreated {
			t.Fatalf("the request that was quicker = %+v, want it to run", inner)
		}
		duplicateWithoutAnswer(t, "the other one", outer)
		if fresh := send(now+1, "a", `{}`); fresh.Code != http.StatusCreated || fresh.Header().Get("Idempotent-Replayed") != "" || s.step.calls.Load() != 2 {
			t.Errorf("a new request under its key = %d %s after %d runs, want it to run", fresh.Code, fresh.Body, s.step.calls.Load())
		}
	})
}

// An endpoint without authentication may still have a workflow that looks at a
// token or a cookie, so an answer is never given to a request with another one.
func TestAnOpenEndpointTellsItsCallersApart(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.activate(t, endpointDocument("Me", keyedEndpoint("/me", nil), s.step.node("charge"),
			respondNode(`{{ $execution.id + " for " + $json.headers['authorization'] + $json.headers['cookie'] }}`, 200)))
		as := func(key string, headers ...string) *httptest.ResponseRecorder {
			return s.post("/v1/me", key, `{}`, headers...)
		}

		ana := as("1", "Authorization", "Bearer ana")
		for label, other := range map[string]*httptest.ResponseRecorder{
			"another token": as("1", "Authorization", "Bearer ben"), "no token": as("1"),
		} {
			if other.Code != http.StatusOK || other.Header().Get("Idempotent-Replayed") != "" || strings.Contains(other.Body.String(), "ana") {
				t.Errorf("%s = %d %s, want a run of its own", label, other.Code, other.Body)
			}
		}
		repeats(t, "the same token", ana, as("1", "Authorization", "Bearer ana"))

		cookies := as("2", "Cookie", "sid=ana; theme=dark")
		calls := s.step.calls.Load()
		const code = "idempotency_key_other_cookies"
		refusedWith(t, "another cookie", as("2", "Cookie", "sid=ben; theme=dark"), http.StatusConflict, code)
		refusedWith(t, "no cookie", as("2"), http.StatusConflict, code)
		refusedWith(t, "a cookie where there was none", as("1", "Cookie", "sid=ben", "Authorization", "Bearer ana"), http.StatusConflict, code)
		refusedWith(t, "another request with another cookie", s.post("/v1/me", "2", `{"n":1}`, "Cookie", "sid=ben"), http.StatusConflict, "idempotency_key_reused")
		repeats(t, "the same cookies", cookies, as("2", "Cookie", "sid=ana; theme=dark"))
		if ran := s.step.calls.Load() - calls; ran != 0 {
			t.Errorf("the repeats ran the workflow %d times", ran)
		}
		var kept []string
		if err := s.db.Raw("SELECT cookies_hash FROM endpoint_answers WHERE tenant_id = ?", s.tenant.ID).Scan(&kept).Error; err != nil || len(kept) == 0 || strings.Contains(strings.Join(kept, " "), "sid") {
			t.Errorf("the cookies are kept as %q (%v), want digests", kept, err)
		}
	})
}

// Where the endpoint checks its callers itself, a cookie says nothing about
// who they are.
func TestCookiesDoNotMatterWhereTheEndpointKnowsItsCallers(t *testing.T) {
	s := newKeyedServer(t, newHarness(t))
	keys := s.withEndpointKeys(t)
	s.orders(t, map[string]any{"authentication": nodes.EndpointAuthAPIKey})
	token := s.mintKey(t, keys, s.tenant, repository.EndpointKeySpec{Name: "A"})
	first := s.post("/v1/orders", "k", `{}`, "X-API-Key", token, "Cookie", "seen=1")
	repeats(t, "with another cookie", first, s.post("/v1/orders", "k", `{}`, "X-API-Key", token, "Cookie", "seen=2"))
}

// A run may take longer than its key is remembered. Until it ends, no second
// one starts under the key, and the sweep leaves the key alone.
func TestAKeyStandsForAsLongAsItsRunGoesOn(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		s := newKeyedServer(t, h)
		s.orders(t, nil)
		over := s.post("/v1/orders", "over", `{}`)
		if over.Code != http.StatusCreated {
			t.Fatalf("a request = %d %s", over.Code, over.Body)
		}
		entered, release := s.blocked(t)
		first := make(chan *httptest.ResponseRecorder, 1)
		go func() { first <- s.post("/v1/orders", "k", `{}`) }()
		reached(t, "the run goes on", entered)

		s.expireAnswers(t)
		refusedWith(t, "a retry after the key's time", s.post("/v1/orders", "k", `{}`), http.StatusConflict, "idempotency_key_in_flight")
		s.expireAnswers(t)
		store := repository.NewEndpointAnswerStore(s.db.DB)
		// One at a time, so that a key that stays is not met again and again.
		if _, err := store.PruneExpired(context.Background(), time.Now(), 1); err != nil {
			t.Fatal(err)
		}
		if rows := countRows(t, s.harness, "endpoint_answers"); rows != 1 {
			t.Errorf("%d keys are left after the sweep, want that of the run that goes on", rows)
		}
		refusedWith(t, "a retry after the sweep", s.post("/v1/orders", "k", `{}`), http.StatusConflict, "idempotency_key_in_flight")
		release()
		repeats(t, "a retry once the run ended", <-first, s.post("/v1/orders", "k", `{}`))
		if calls := s.step.calls.Load(); calls != 2 {
			t.Errorf("two requests ran %d times", calls)
		}
		// Then it is forgotten like any other.
		settled()
		s.expireAnswers(t)
		if swept, err := store.PruneExpired(context.Background(), time.Now(), 1); err != nil || swept == 0 || countRows(t, s.harness, "endpoint_answers") != 0 {
			t.Errorf("PruneExpired() after the run = %d, %v, want the key gone", swept, err)
		}
	})
}

// cuttingStore gives only the start of a file while cut is set, as a disk that
// fails does.
type cuttingStore struct {
	binary.Store
	cut bool
}

type cutFile struct {
	io.Reader
	io.Closer
}

func (store *cuttingStore) Get(scope binary.Scope, id string) (io.ReadCloser, workflow.BinaryRef, error) {
	contents, reference, err := store.Store.Get(scope, id)
	if err != nil || !store.cut {
		return contents, reference, err
	}
	return cutFile{io.MultiReader(io.LimitReader(contents, 10), iotest.ErrReader(errors.New("the disk failed"))), contents}, reference, nil
}

// A file that broke off on its way is not the answer, and a retry gets all of
// it.
func TestAFileThatBrokeOffIsNotKept(t *testing.T) {
	h, files := harnessWithFiles(t)
	store := &cuttingStore{Store: files, cut: true}
	h.handler.(*webhook.Handler).WithBinaries(store)
	payload := filePayload()
	document := fileResponder(t, "file", upstreamFile(t, payload), map[string]any{"respondWith": "binary", "responseCode": float64(201)})
	document.Nodes[0] = workflow.Node{ID: "trigger", Name: "API Endpoint", Type: nodes.APIEndpointNodeType, TypeVersion: workflow.V(1), Parameters: keyedEndpoint("/report", nil)}
	s := newKeyedServer(t, h)
	s.activate(t, document)
	if first := s.post("/v1/report", "k", `{}`); first.Body.Len() >= len(payload) {
		t.Fatalf("the first request = %d with %d bytes, want it cut off", first.Code, first.Body.Len())
	}
	settled()
	store.cut = false
	for range 2 {
		again := s.post("/v1/report", "k", `{}`)
		if again.Code != http.StatusCreated || again.Header().Get("Idempotent-Replayed") != "true" || !bytes.Equal(again.Body.Bytes(), payload) {
			t.Errorf("the retry = %d with %d bytes, want the file's %d", again.Code, again.Body.Len(), len(payload))
		}
		// The second time from what the first repeat kept.
		s.deleteRuns(t)
	}
}

// A login that is sent again gets every cookie of the first answer, from what
// was kept and from the run alike.
func TestARepeatedLoginGetsEveryCookie(t *testing.T) {
	s := newKeyedServer(t, newHarness(t))
	respond := respondNode(`{{ JSON.stringify({ ok: true }) }}`, 200)
	respond.Parameters["responseHeaders"] = map[string]any{"Set-Cookie": []any{sessionCookie, refreshCookie}}
	s.activate(t, endpointDocument("Login", keyedEndpoint("/login", nil), respond))
	first := s.post("/v1/login", "login-1", `{"user":"ada"}`)
	if got := first.Header().Values("Set-Cookie"); len(got) != 2 {
		t.Fatalf("the first answer = %d with Set-Cookie = %q, want two", first.Code, got)
	}
	repeats(t, "what was kept", first, s.post("/v1/login", "login-1", `{"user":"ada"}`))
	settled()
	s.forget(t)
	repeats(t, "what the run says", first, s.post("/v1/login", "login-1", `{"user":"ada"}`))
}
