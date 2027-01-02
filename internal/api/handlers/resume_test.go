package handlers

// Resume HTTP surface proof: distinct refusals (unknown 404, answered 409,
// expired 410, embed-denied 403), a second call refused with its own message,
// and an info surface that never serves the checkpoint or the token.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

type stubResumeService struct {
	info      repository.Wait
	infoErr   error
	wait      repository.Wait
	record    execution.Record
	resumeErr error
	calls     int
	decision  engine.ApprovalDecision
	call      engine.WebhookCall
	answer    map[string]any
}

func (stub *stubResumeService) WaitInfo(context.Context, string, string) (repository.Wait, error) {
	return stub.info, stub.infoErr
}

func (stub *stubResumeService) ResumeApproval(_ context.Context, _, _ string, decision engine.ApprovalDecision, _ bool) (repository.Wait, execution.Record, error) {
	stub.calls++
	stub.decision = decision
	return stub.wait, stub.record, stub.resumeErr
}

func (stub *stubResumeService) ResumeCall(_ context.Context, _, _ string, call engine.WebhookCall, _ bool) (repository.Wait, execution.Record, error) {
	stub.calls++
	stub.call = call
	return stub.wait, stub.record, stub.resumeErr
}

func (stub *stubResumeService) ResumeCallback(_ context.Context, _, _ string, answer map[string]any, _ bool) (repository.Wait, execution.Record, error) {
	stub.calls++
	stub.answer = answer
	return stub.wait, stub.record, stub.resumeErr
}

func resumeTestWait() repository.Wait {
	return repository.Wait{
		TenantID: "default", ExecutionID: "exec_1", WorkflowID: "wf_1",
		NodeID: "hold", Mode: engine.WaitModeApproval, ResumeToken: "token-1",
		Checkpoint: json.RawMessage(`{"version":1}`), ExpiresAt: time.Now().Add(time.Hour),
	}
}

func resumeServe(handler http.Handler, method, target, body string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, target, reader)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func decodeRefusal(t *testing.T, recorder *httptest.ResponseRecorder) (int, map[string]any) {
	t.Helper()
	var problem map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &problem); err != nil {
		t.Fatalf("decode refusal: %v (%q)", err, recorder.Body.String())
	}
	return recorder.Code, problem
}

func TestResumeInfoServesLinksWithoutRunData(t *testing.T) {
	stub := &stubResumeService{info: resumeTestWait()}
	handler := NewResume(stub, nil).Handler()
	recorder := resumeServe(handler, http.MethodGet, "/resume/token-1", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200 (%s)", recorder.Code, recorder.Body.String())
	}
	var info map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode info: %v", err)
	}
	for _, key := range []string{"executionId", "workflowId", "nodeId", "mode", "expiresAt"} {
		if _, found := info[key]; !found {
			t.Errorf("info lacks %q: %v", key, info)
		}
	}
	// The token travels in the URL and the checkpoint never leaves storage:
	// neither may appear in the body under any spelling.
	lowered := strings.ToLower(recorder.Body.String())
	for _, forbidden := range []string{"token-1", "checkpoint", "version"} {
		if strings.Contains(lowered, forbidden) {
			t.Errorf("info body leaks %q: %s", forbidden, recorder.Body.String())
		}
	}
}

func TestResumeRefusalsAreDistinctAndStable(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	now := time.Now()
	cases := []struct {
		name       string
		info       repository.Wait
		infoErr    error
		method     string
		wantStatus int
		wantCode   string
	}{
		{"unknown info", repository.Wait{}, repository.ErrWaitNotFound, http.MethodGet, http.StatusNotFound, "wait.not_found"},
		{"unknown resume", repository.Wait{}, repository.ErrWaitNotFound, http.MethodPost, http.StatusNotFound, "wait.not_found"},
		{"answered info", repository.Wait{ConsumedAt: &now, ExpiresAt: now.Add(time.Hour)}, nil, http.MethodGet, http.StatusConflict, "wait.answered"},
		{"cancelled info", repository.Wait{ConsumedAt: &now, Outcome: repository.WaitOutcomeCancelled, ExpiresAt: past}, nil, http.MethodGet, http.StatusConflict, "wait.cancelled"},
		{"cancelled resume", repository.Wait{Mode: engine.WaitModeApproval}, nil, http.MethodPost, http.StatusConflict, "wait.cancelled"},
		{"over at its limit info", repository.Wait{ConsumedAt: &now, ExpiresAt: past}, nil, http.MethodGet, http.StatusGone, "wait.expired"},
		{"expired info", repository.Wait{ExpiresAt: past}, nil, http.MethodGet, http.StatusGone, "wait.expired"},
		{"answered resume", repository.Wait{Mode: engine.WaitModeApproval}, nil, http.MethodPost, http.StatusConflict, "wait.answered"},
		{"expired resume", repository.Wait{Mode: engine.WaitModeApproval}, nil, http.MethodPost, http.StatusGone, "wait.expired"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &stubResumeService{info: tc.info, infoErr: tc.infoErr}
			if tc.method == http.MethodPost {
				switch tc.wantCode {
				case "wait.cancelled":
					stub.resumeErr = repository.ErrWaitCancelled
				case "wait.answered":
					stub.resumeErr = repository.ErrWaitConsumed
				case "wait.expired":
					stub.resumeErr = repository.ErrWaitExpired
				}
				stub.wait = tc.info
			}
			handler := NewResume(stub, nil).Handler()
			body := ""
			if tc.method == http.MethodPost {
				body = `{"approved":true,"decidedBy":"tester"}`
			}
			first := resumeServe(handler, tc.method, "/resume/token-1", body)
			status, problem := decodeRefusal(t, first)
			if status != tc.wantStatus || problem["code"] != tc.wantCode {
				t.Fatalf("status/code = (%d, %v), want (%d, %q)", status, problem["code"], tc.wantStatus, tc.wantCode)
			}
			// Stable: asking again gets the same answer, not the next error.
			second := resumeServe(handler, tc.method, "/resume/token-1", body)
			restatus, reproblem := decodeRefusal(t, second)
			if restatus != status || reproblem["code"] != problem["code"] {
				t.Fatalf("repeat = (%d, %v), want the same (%d, %v)", restatus, reproblem["code"], status, problem["code"])
			}
		})
	}
}

func TestResumeApprovalRecordsTheDecision(t *testing.T) {
	stub := &stubResumeService{
		info:   resumeTestWait(),
		wait:   resumeTestWait(),
		record: execution.Record{ID: "exec_1", Status: execution.StatusQueued},
	}
	handler := NewResume(stub, nil).Handler()
	recorder := resumeServe(handler, http.MethodPost, "/resume/token-1", `{"approved":true,"decidedBy":"tester","note":"ok"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST status = %d, want 200 (%s)", recorder.Code, recorder.Body.String())
	}
	if stub.calls != 1 {
		t.Fatalf("resume calls = %d, want 1", stub.calls)
	}
	if !stub.decision.Approved || stub.decision.DecidedBy != "tester" || stub.decision.Note != "ok" {
		t.Errorf("decision = %+v, want the posted approval", stub.decision)
	}
	if stub.decision.RespondedAt.IsZero() {
		t.Error("decision carries no timestamp")
	}
}

func TestResumeDeniedToEmbedSessionsBeforeConsuming(t *testing.T) {
	stub := &stubResumeService{
		info:   resumeTestWait(),
		wait:   resumeTestWait(),
		record: execution.Record{ID: "exec_1", Status: execution.StatusQueued},
	}
	handler := NewResume(stub, nil).Handler()
	issuer, err := embed.NewIssuer([]byte("0123456789abcdef0123456789abcdef"), []string{"https://host.example"}, nil)
	if err != nil {
		t.Fatalf("NewIssuer() error = %v", err)
	}
	_, token, err := issuer.Issue(embed.Request{
		TenantID: "default", WorkflowID: "wf_1",
		Scopes: []embed.Scope{embed.ScopeRead}, Origin: "https://host.example",
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	stack := middleware.EmbedAuth(issuer, "")(handler)
	request := httptest.NewRequest(http.MethodPost, "/resume/token-1", strings.NewReader(`{"approved":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-KilasFlow-Embed", token)
	recorder := httptest.NewRecorder()
	stack.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("embed POST status = %d, want 403 (%s)", recorder.Code, recorder.Body.String())
	}
	if stub.calls != 0 {
		t.Fatalf("resume calls = %d, want none: a denied call must never consume", stub.calls)
	}
}

func TestWaitingStatusFlowsThroughListAndStream(t *testing.T) {
	if status, ok := parseExecutionStatus("waiting"); !ok || status != execution.StatusWaiting {
		t.Fatalf("parseExecutionStatus(waiting) = (%q, %v), want (waiting, true)", status, ok)
	}
	if _, ok := parseExecutionStatus("suspended"); ok {
		t.Error("parseExecutionStatus(suspended) = true, want false")
	}
	event, ok := typedEvent(ExecutionEvent{ExecutionID: "exec_1"}, engine.EventExecutionWaiting).(ExecutionWaitingEvent)
	if !ok {
		t.Fatalf("typedEvent(waiting) = %T, want ExecutionWaitingEvent", typedEvent(ExecutionEvent{}, engine.EventExecutionWaiting))
	}
	if event.ExecutionID != "exec_1" {
		t.Errorf("typed event lost the execution ID: %+v", event)
	}
	if engine.EventExecutionWaiting.Terminal() {
		t.Error("execution.waiting is terminal: the live feed would close across the wait")
	}
	if !events.ExecutionCancelled.Terminal() {
		t.Error("sanity: execution.cancelled must stay terminal")
	}
}

// A wait that serves a hosted form page is resumed only by submitting that
// page. Its token is handed to whoever fills the form in, so the resume URL
// takes nothing from it: no info (the ids the page keeps from the person) and
// no resume, whatever the wait's mode — a form page, a form Wait held as a
// timer by its limit, or a form ending whose items a caller would otherwise
// replace. Nothing is consumed by the refusal.
func TestResumeRefusesAWaitThatServesAFormPage(t *testing.T) {
	page := json.RawMessage(`{"version":2,"suspendNode":"page","page":{"form":{"title":"Next","fields":[{"label":"Name","kind":"text","required":true}]}}}`)
	for _, mode := range []string{engine.WaitModeForm, engine.WaitModeInterval, engine.WaitModeUntil} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			t.Run(mode+" "+method, func(t *testing.T) {
				wait := resumeTestWait()
				wait.Mode = mode
				wait.Checkpoint = page
				stub := &stubResumeService{info: wait, wait: wait}
				handler := NewResume(stub, nil).Handler()
				recorder := resumeServe(handler, method, "/resume/token-1", `[[{"json":{"Name":"forged"}}]]`)
				status, problem := decodeRefusal(t, recorder)
				if status != http.StatusNotFound || problem["code"] != "wait.form_page" {
					t.Fatalf("status/code = (%d, %v), want (404, wait.form_page): %s", status, problem["code"], recorder.Body)
				}
				if stub.calls != 0 {
					t.Errorf("resume calls = %d, want none", stub.calls)
				}
				for _, leaked := range []string{"exec_1", "wf_1", "hold"} {
					if strings.Contains(recorder.Body.String(), leaked) {
						t.Errorf("refusal leaks %q: %s", leaked, recorder.Body)
					}
				}
			})
		}
	}

	// A timer with no page is still resumable here, as before.
	timer := resumeTestWait()
	timer.Mode = engine.WaitModeInterval
	timer.Checkpoint = json.RawMessage(`{"version":2,"suspendNode":"hold"}`)
	stub := &stubResumeService{info: timer, wait: timer, record: execution.Record{ID: "exec_1", Status: execution.StatusQueued}}
	recorder := resumeServe(NewResume(stub, nil).Handler(), http.MethodPost, "/resume/token-1", `[[{"json":{}}]]`)
	if recorder.Code != http.StatusOK || stub.calls != 1 {
		t.Fatalf("timer resume = %d (%d calls) %s, want it resumed", recorder.Code, stub.calls, recorder.Body)
	}
}

// A chat wait is answered only by the chat's next message. Its token is the
// run's $execution.resumeUrl, which a workflow may have shown anyone, so the
// resume URL answers it exactly as a token that names nothing, GET and POST,
// waiting, answered or expired, and nothing is consumed.
func TestResumeAnswersAChatWaitAsNotFound(t *testing.T) {
	unknown := resumeServe(NewResume(&stubResumeService{infoErr: repository.ErrWaitNotFound}, nil).Handler(), http.MethodGet, "/resume/nothing", "")
	consumed := time.Now().Add(-time.Minute)
	for name, change := range map[string]func(*repository.Wait){
		"waiting":  func(*repository.Wait) {},
		"answered": func(wait *repository.Wait) { wait.ConsumedAt = &consumed },
		"expired":  func(wait *repository.Wait) { wait.ExpiresAt = time.Now().Add(-time.Minute) },
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			t.Run(name+" "+method, func(t *testing.T) {
				wait := resumeTestWait()
				wait.Mode = engine.WaitModeChat
				wait.Checkpoint = json.RawMessage(`{"version":2,"mode":"chat","suspendNode":"ask","chatMessage":"Your name?"}`)
				change(&wait)
				stub := &stubResumeService{info: wait, wait: wait, record: execution.Record{ID: "exec_1", Status: execution.StatusQueued}}
				recorder := resumeServe(NewResume(stub, nil).Handler(), method, "/resume/token-1", `{"chatInput":"forged"}`)
				if recorder.Code != unknown.Code || recorder.Body.String() != unknown.Body.String() {
					t.Fatalf("answered %d %s, want exactly the unknown token's %d %s", recorder.Code, recorder.Body, unknown.Code, unknown.Body)
				}
				if stub.calls != 0 {
					t.Errorf("resume calls = %d, want none", stub.calls)
				}
			})
		}
	}
}

func webhookResumeWait() repository.Wait {
	wait := resumeTestWait()
	wait.Mode = engine.WaitModeWebhook
	wait.Checkpoint = json.RawMessage(`{"version":2,"suspendNode":"hold"}`)
	return wait
}

// A webhook wait's resume call hands the service the call itself — the
// decoded body, the query and the headers — never items read out of the body.
func TestResumeCallPassesTheWebhookCall(t *testing.T) {
	wait := webhookResumeWait()
	stub := &stubResumeService{info: wait, wait: wait, record: execution.Record{ID: "exec_1", Status: execution.StatusQueued}}
	request := httptest.NewRequest(http.MethodPost, "/resume/token-1?ref=42", strings.NewReader(`[[{"json":{"forged":true}}]]`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Cookie", "kf_session=abc")
	request.Header.Set("X-Caller", "billing")
	recorder := httptest.NewRecorder()
	NewResume(stub, nil).Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || stub.calls != 1 {
		t.Fatalf("resume = %d (%d calls) %s, want it resumed", recorder.Code, stub.calls, recorder.Body)
	}
	want := []any{[]any{map[string]any{"json": map[string]any{"forged": true}}}}
	if !reflect.DeepEqual(stub.call.Body, want) {
		t.Errorf("body = %#v, want the posted value as a body", stub.call.Body)
	}
	if stub.call.Query["ref"] != "42" || stub.call.Headers["x-caller"] != "billing" {
		t.Errorf("call = %+v, want the query and the lower-cased headers", stub.call)
	}
	if stub.call.Headers["cookie"] != execution.RedactedValue {
		t.Errorf("cookie = %#v, want it withheld", stub.call.Headers["cookie"])
	}
}

// A wait that asks for no method, as one of a server before the setting, answers GET and
// POST only: any other method is refused before anything is consumed.
func TestResumeCallRefusesAnotherMethod(t *testing.T) {
	wait := webhookResumeWait()
	stub := &stubResumeService{info: wait, wait: wait}
	recorder := resumeServe(NewResume(stub, nil).Handler(), http.MethodPut, "/resume/token-1", `{"ok":1}`)
	status, problem := decodeRefusal(t, recorder)
	if status != http.StatusMethodNotAllowed || problem["code"] != "wait.method_not_allowed" || stub.calls != 0 {
		t.Fatalf("PUT = (%d, %v, %d calls), want (405, wait.method_not_allowed, 0)", status, problem["code"], stub.calls)
	}
	if allow := recorder.Header().Get("Allow"); allow != "GET, POST" {
		t.Errorf("Allow = %q, want GET, POST", allow)
	}
}

// Of a wait for a call, a GET is the call or nothing: it never shows what waits.
func TestResumeTakesTheMethodTheWaitAsksFor(t *testing.T) {
	for _, test := range []struct {
		asked, method string
		mode          string
		want, calls   int
	}{
		{"GET", http.MethodGet, engine.WaitModeWebhook, http.StatusOK, 1},
		{"GET", http.MethodGet, engine.WaitModeInterval, http.StatusOK, 1},
		{"GET", http.MethodPost, engine.WaitModeWebhook, http.StatusMethodNotAllowed, 0},
		{"GET", http.MethodHead, engine.WaitModeWebhook, http.StatusMethodNotAllowed, 0},
		{"ANY", http.MethodPatch, engine.WaitModeWebhook, http.StatusOK, 1},
		{"ANY", http.MethodOptions, engine.WaitModeWebhook, http.StatusMethodNotAllowed, 0},
		{"POST", http.MethodGet, engine.WaitModeWebhook, http.StatusMethodNotAllowed, 0},
	} {
		wait := webhookResumeWait()
		wait.Mode = test.mode
		wait.Checkpoint = json.RawMessage(`{"version":2,"suspendNode":"hold","resumeMethod":"` + test.asked + `"}`)
		stub := &stubResumeService{info: wait, wait: wait, record: execution.Record{ID: "exec_1", Status: execution.StatusQueued}}
		recorder := resumeServe(NewResume(stub, nil).Handler(), test.method, "/resume/token-1?a=1", "")
		if recorder.Code != test.want || stub.calls != test.calls {
			t.Errorf("%s on a wait for %s = %d (%d calls) %s, want %d", test.method, test.asked, recorder.Code, stub.calls, recorder.Body, test.want)
		}
		if test.calls == 1 && (stub.call.Query["a"] != "1" || stub.call.Body != nil) {
			t.Errorf("%s: call = %+v, want its query and no body", test.method, stub.call)
		}
	}
}

// A body past the Webhook trigger's limit is refused as too large, and the
// wait stays resumable.
func TestResumeCallRefusesABodyPastTheLimit(t *testing.T) {
	wait := webhookResumeWait()
	stub := &stubResumeService{info: wait, wait: wait}
	handler := NewResume(stub, nil).WithMaxBodyBytes(8).Handler()
	recorder := resumeServe(handler, http.MethodPost, "/resume/token-1", `{"ok":"123456789"}`)
	status, problem := decodeRefusal(t, recorder)
	if status != http.StatusRequestEntityTooLarge || problem["code"] != "wait.too_large" || stub.calls != 0 {
		t.Fatalf("oversize = (%d, %v, %d calls), want (413, wait.too_large, 0)", status, problem["code"], stub.calls)
	}
	// Exactly at the limit still resumes.
	recorder = resumeServe(handler, http.MethodPost, "/resume/token-1", `{"ok":1}`)
	if recorder.Code != http.StatusOK || stub.calls != 1 {
		t.Fatalf("at the limit = %d (%d calls) %s, want it resumed", recorder.Code, stub.calls, recorder.Body)
	}
}

// An output the service cannot store is the caller's to fix (400); any other
// failure is a server fault (500) that no longer claims to be an approval.
func TestResumeCallMapsFailures(t *testing.T) {
	for _, test := range []struct {
		err    error
		status int
		code   string
	}{
		{err: fmt.Errorf("%w: unsupported value", engine.ErrWaitBadOutput), status: http.StatusBadRequest, code: "wait.bad_request"},
		{err: errors.New("database is gone"), status: http.StatusInternalServerError, code: "wait.failed"},
	} {
		wait := webhookResumeWait()
		stub := &stubResumeService{info: wait, wait: wait, resumeErr: test.err}
		recorder := resumeServe(NewResume(stub, nil).Handler(), http.MethodPost, "/resume/token-1", `{"ok":1}`)
		status, problem := decodeRefusal(t, recorder)
		if status != test.status || problem["code"] != test.code {
			t.Errorf("%v = (%d, %v), want (%d, %s)", test.err, status, problem["code"], test.status, test.code)
		}
		if message, _ := problem["message"].(string); strings.Contains(message, "approval") {
			t.Errorf("%v message = %q, want it not to name an approval", test.err, message)
		}
	}
}

// A callback wait takes the answer's own object. Anything else is refused
// before the token is spent, so the service can send the right thing.
func TestResumeOfACallbackWaitTakesOneObject(t *testing.T) {
	wait := webhookResumeWait()
	wait.Mode = engine.WaitModeCallback
	stub := &stubResumeService{info: wait, wait: wait, record: execution.Record{ID: "exec_1", Status: execution.StatusQueued}}
	handler := NewResume(stub, nil).Handler()
	for _, body := range []string{``, `null`, `[1]`, `"yes"`, `{"ok":`, `status=completed`,
		`{"a":` + strings.Repeat("[", 2000) + strings.Repeat("]", 2000) + `}`} {
		status, problem := decodeRefusal(t, resumeServe(handler, http.MethodPost, "/resume/token-1", body))
		if status != http.StatusBadRequest || problem["code"] != "wait.bad_request" {
			t.Errorf("%q = (%d, %v), want (400, wait.bad_request)", body, status, problem["code"])
		}
	}
	if stub.calls != 0 {
		t.Fatalf("a refused answer reached the service %d times", stub.calls)
	}
	recorder := resumeServe(handler, http.MethodPost, "/resume/token-1", `{"status":"completed","answers":{"name":"Ada"}}`)
	want := map[string]any{"status": "completed", "answers": map[string]any{"name": "Ada"}}
	if recorder.Code != http.StatusOK || !reflect.DeepEqual(stub.answer, want) {
		t.Fatalf("resume = %d %s with %#v, want it resumed with the object", recorder.Code, recorder.Body, stub.answer)
	}

	stub.resumeErr = engine.ErrWaitConsumed
	if status, problem := decodeRefusal(t, resumeServe(handler, http.MethodPost, "/resume/token-1", `{}`)); status != http.StatusConflict || problem["code"] != "wait.answered" {
		t.Errorf("a second answer = (%d, %v), want (409, wait.answered)", status, problem["code"])
	}
}

// busyResumeService has no memory to read a large body, until it has.
type busyResumeService struct {
	*stubResumeService
	pool *runmemory.Pool
}

func (service busyResumeService) RequestBody(tenantID string, drop func()) *runmemory.Body {
	return service.pool.Body(tenantID, drop)
}

func TestALargeResumeCallWaitsForItsTurn(t *testing.T) {
	defer func(wait time.Duration) { runmemory.BodyWait = wait }(runmemory.BodyWait)
	runmemory.BodyWait = 50 * time.Millisecond
	wait := resumeTestWait()
	wait.Mode = engine.WaitModeWebhook
	stub := busyResumeService{&stubResumeService{info: wait, wait: wait, record: execution.Record{ID: "exec_1"}}, runmemory.New(32<<20, false)}
	handler := NewResume(stub, nil).Handler()
	body := `{"text":"` + strings.Repeat("x", 200_000) + `"}`

	other := stub.pool.Body("other", nil)
	if err := other.Read(t.Context(), 32<<20); err != nil {
		t.Fatal(err)
	}
	code, problem := decodeRefusal(t, resumeServe(handler, http.MethodPost, "/resume/token-1", body))
	if code != http.StatusServiceUnavailable || problem["code"] != "wait.body_refused" || stub.calls != 0 {
		t.Errorf("without a turn it got %d %v, and resumed %d runs", code, problem, stub.calls)
	}
	if answer := resumeServe(handler, http.MethodPost, "/resume/token-1", `{"a":1}`); answer.Code != http.StatusOK {
		t.Errorf("a small call beside it got %d %s", answer.Code, answer.Body)
	}
	other.Close()
	if answer := resumeServe(handler, http.MethodPost, "/resume/token-1", body); answer.Code != http.StatusOK || stub.calls != 2 {
		t.Errorf("with a turn it got %d %s", answer.Code, answer.Body)
	}
	if stub.pool.Taken() != 0 {
		t.Errorf("%d bytes are left", stub.pool.Taken())
	}
}

// The approval page looks before anybody presses a button. Its look ends no wait, whatever
// the method that the wait goes on with.
func TestResumeInfoEndsNoWait(t *testing.T) {
	for _, asked := range []string{"GET", "ANY", "POST", ""} {
		for _, mode := range []string{engine.WaitModeWebhook, engine.WaitModeInterval, engine.WaitModeCallback, engine.WaitModeApproval} {
			wait := webhookResumeWait()
			wait.Mode = mode
			wait.Checkpoint = json.RawMessage(`{"version":2,"suspendNode":"hold","resumeMethod":"` + asked + `"}`)
			stub := &stubResumeService{info: wait, wait: wait, record: execution.Record{ID: "exec_1", Status: execution.StatusQueued}}
			handler := NewResume(stub, nil).Handler()
			recorder := resumeServe(handler, http.MethodGet, "/resume/token-1/info", "")
			var info struct{ ExecutionID, Mode, ResumeMethod string }
			if err := json.Unmarshal(recorder.Body.Bytes(), &info); err != nil || recorder.Code != http.StatusOK || info.ExecutionID != "exec_1" || info.Mode != mode || info.ResumeMethod != asked {
				t.Errorf("info of a %s wait for %q = %d %s, want what waits", mode, asked, recorder.Code, recorder.Body)
			}
			if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodHead} {
				if recorder := resumeServe(handler, method, "/resume/token-1/info", `{"approved":true}`); recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != http.MethodGet {
					t.Errorf("%s = %d, Allow %q, want 405 and GET", method, recorder.Code, recorder.Header().Get("Allow"))
				}
			}
			if stub.calls != 0 {
				t.Errorf("a %s wait for %q went on %d times", mode, asked, stub.calls)
			}
		}
	}

	stub := &stubResumeService{infoErr: repository.ErrWaitNotFound}
	for _, path := range []string{"/resume/info", "/resume//info", "/resume/token-1/info/info", "/resume/token-1/other"} {
		if status, problem := decodeRefusal(t, resumeServe(NewResume(stub, nil).Handler(), http.MethodGet, path, "")); status != http.StatusNotFound || problem["code"] != "wait.not_found" {
			t.Errorf("%s = %d %v, want 404", path, status, problem)
		}
	}
}

// Waits that are answered elsewhere say nothing here either.
func TestResumeInfoKeepsFormAndChatWaitsToThemselves(t *testing.T) {
	for want, wait := range map[string]repository.Wait{
		"wait.form_page": {Mode: engine.WaitModeForm, Checkpoint: json.RawMessage(`{"version":2,"suspendNode":"page","page":{"form":{"title":"Next"}}}`)},
		"wait.not_found": {Mode: engine.WaitModeChat, Checkpoint: json.RawMessage(`{"version":2,"mode":"chat","suspendNode":"ask"}`)},
	} {
		wait.ExecutionID, wait.ExpiresAt = "exec_1", time.Now().Add(time.Hour)
		status, problem := decodeRefusal(t, resumeServe(NewResume(&stubResumeService{info: wait}, nil).Handler(), http.MethodGet, "/resume/token-1/info", ""))
		if status != http.StatusNotFound || problem["code"] != want {
			t.Errorf("info = %d %v, want 404 %s", status, problem, want)
		}
	}
}

// Somebody who clicks a link reads a page, with nothing of the run in it. A program gets
// JSON, also one that names text/html without being a browser.
func TestResumeAnswersABrowserWithAPage(t *testing.T) {
	const browser = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	now := time.Now()
	link := webhookResumeWait()
	link.Checkpoint = json.RawMessage(`{"version":2,"suspendNode":"hold","resumeMethod":"GET"}`)
	posted := webhookResumeWait()
	posted.Checkpoint = json.RawMessage(`{"version":2,"suspendNode":"hold","resumeMethod":"POST"}`)
	used := webhookResumeWait()
	used.ConsumedAt = &now
	late := webhookResumeWait()
	late.ExpiresAt = now.Add(-time.Minute)
	for name, test := range map[string]struct {
		stub   stubResumeService
		status int
		page   string
		calls  int
	}{
		"received":       {stubResumeService{info: link}, http.StatusOK, "Received", 1},
		"a second click": {stubResumeService{info: used}, http.StatusConflict, "Already received", 0},
		"a lost race":    {stubResumeService{info: link, resumeErr: repository.ErrWaitConsumed}, http.StatusConflict, "Already received", 1},
		"too late":       {stubResumeService{info: late}, http.StatusGone, "No longer waiting", 0},
		"cut off":        {stubResumeService{infoErr: repository.ErrWaitNotFound}, http.StatusNotFound, "This link does not work", 0},
		"for a program":  {stubResumeService{info: posted}, http.StatusMethodNotAllowed, "Not a link to open", 0},
	} {
		for accept, wantPage := range map[string]bool{browser: true, "application/json": false, "*/*": false, "text/html, image/gif, *; q=.2": false} {
			stub := test.stub
			stub.record = execution.Record{ID: "exec_1", Status: execution.StatusQueued}
			request := httptest.NewRequest(http.MethodGet, "/resume/token-1", nil)
			request.Header.Set("Accept", accept)
			recorder := httptest.NewRecorder()
			NewResume(&stub, nil).Handler().ServeHTTP(recorder, request)
			body := recorder.Body.String()
			isPage := strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/html") && strings.Contains(body, "<h1>"+test.page+"</h1>")
			if recorder.Code != test.status || isPage != wantPage || stub.calls != test.calls {
				t.Errorf("%s, Accept %q = %d (%d calls) %s %s", name, accept, recorder.Code, stub.calls, recorder.Header().Get("Content-Type"), body)
			}
			if !wantPage && !json.Valid(recorder.Body.Bytes()) {
				t.Errorf("%s, Accept %q is no JSON: %s", name, accept, body)
			}
			if wantPage && (strings.Contains(body, "exec_1") || strings.Contains(body, "wf_1") || strings.Contains(body, "token-1") || recorder.Header().Get("Cache-Control") != "no-store") {
				t.Errorf("%s: the page tells of the run, or may be cached: %s", name, body)
			}
		}
	}
}

// The approval page of this version asks with /info. Whoever moves one moves the other.
func TestTheApprovalPageAsksForTheInfo(t *testing.T) {
	page, err := os.ReadFile("../../../web/src/routes/approve/[token]/+page.svelte")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "fetch(`/resume/${encodeURIComponent(activeToken)}/info`") {
		t.Error("the approval page does not look with /info: a GET without it ends a wait for a GET call")
	}
}
