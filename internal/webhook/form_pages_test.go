package webhook_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// formSite is the hosted surface of a harness: the trigger's own page under
// /webhook and the pages of waiting runs under /form-waiting, served side by
// side as the API router mounts them.
type formSite struct {
	h     harness
	pages *webhook.FormWaiting
}

func newFormSite(t *testing.T, h harness) formSite {
	t.Helper()
	// A background worker, as a deployment has: the trigger's POST waits for
	// the run to reach its first page, so the run has to make progress while
	// the request is open.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if worked, _ := h.runtime.RunOnce(ctx); !worked {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	return formSite{h: h, pages: webhook.NewFormWaiting(h.runtime, webhook.Limits{ResponseTimeout: 5 * time.Second})}
}

func (site formSite) do(t *testing.T, method, target string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	var request *http.Request
	if form != nil {
		request = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		request = httptest.NewRequest(method, target, nil)
	}
	recorder := httptest.NewRecorder()
	if strings.HasPrefix(target, engine.FormWaitingPrefix+"/") {
		site.pages.ServeHTTP(recorder, request)
	} else {
		site.h.handler.ServeHTTP(recorder, request)
	}
	return recorder
}

// next reads the page a submission sent the browser on to.
func next(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	if recorder.Code != http.StatusSeeOther {
		t.Fatalf("status = %d (body: %s), want a redirect to the next page", recorder.Code, recorder.Body)
	}
	location := recorder.Header().Get("Location")
	if !strings.HasPrefix(location, engine.FormWaitingPrefix+"/") {
		t.Fatalf("Location = %q, want a form page of the run", location)
	}
	return location
}

func importForm2878(t *testing.T, h harness) workflow.StoredWorkflow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "interop", "n8n", "testdata", "n8n_form_multipage_2878.json"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	result, err := n8n.Import(raw, h.registry)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Fatalf("blocking issue on %q (%s): %s", issue.NodeName, issue.Field, issue.Reason)
		}
	}
	return h.activate(t, result.Document)
}

func waitForStatus(t *testing.T, h harness, executionID string, want execution.Status) execution.Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		record, err := h.runtime.Get(context.Background(), h.tenant, executionID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if record.Status == want {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatalf("execution status = %q, want %q (error: %s)", record.Status, want, record.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The template 2878 shape, end to end over HTTP: the trigger's page, two
// further pages and the ending, walked by one browser in one execution.
func TestAMultiPageFormRunsEndToEndInOneExecution(t *testing.T) {
	h := newHarness(t)
	site := newFormSite(t, h)
	trigger := h.url(t, importForm2878(t, h))

	first := site.do(t, http.MethodGet, trigger, nil)
	if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), "Event sign-up") {
		t.Fatalf("trigger page = %d %s", first.Code, first.Body)
	}

	// Submitting the first page sends the browser to the second, which the run
	// rendered: its hidden field carries a value read from the first page.
	second := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada <b>"}, "Email": {"ada@example.com"}}))
	page := site.do(t, http.MethodGet, second, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("second page = %d %s", page.Code, page.Body)
	}
	body := page.Body.String()
	for _, expected := range []string{"Pick a session", "Morning", `type="hidden"`, `value="Ada &lt;b&gt;"`, ">Next<"} {
		if !strings.Contains(body, expected) {
			t.Errorf("second page is missing %q:\n%s", expected, body)
		}
	}
	if strings.Contains(body, "Ada <b>") {
		t.Errorf("second page carries the submitted text unescaped:\n%s", body)
	}
	if policy := page.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'none'") {
		t.Errorf("Content-Security-Policy = %q, want the hosted-page policy", policy)
	}
	executionID := h.lastExecution(t)
	if h.queuedCount() != 1 {
		t.Fatalf("queued %d executions, want the one run the whole form belongs to", h.queuedCount())
	}

	// A required field left empty is refused without spending the page.
	if refused := site.do(t, http.MethodPost, second, url.Values{"Attendee": {"Ada"}}); refused.Code != http.StatusBadRequest {
		t.Fatalf("incomplete submission = %d %s, want a refusal", refused.Code, refused.Body)
	}

	third := next(t, site.do(t, http.MethodPost, second, url.Values{"Session": {"Morning"}, "Attendee": {"Ada <b>"}}))
	if third == second {
		t.Fatal("the third page reused the second page's token")
	}
	if page := site.do(t, http.MethodGet, third, nil); !strings.Contains(page.Body.String(), "Anything we should know?") {
		t.Fatalf("third page = %d %s", page.Code, page.Body)
	}

	// A spent page cannot be submitted twice: it sends the browser on to
	// where the run is now, and resumes nothing.
	if replay := site.do(t, http.MethodPost, second, url.Values{"Session": {"Afternoon"}}); replay.Code != http.StatusSeeOther {
		t.Fatalf("replay = %d %s, want a redirect", replay.Code, replay.Body)
	}

	ending := next(t, site.do(t, http.MethodPost, third, url.Values{"Dietary needs": {"none"}}))
	shown := site.do(t, http.MethodGet, ending, nil)
	if shown.Code != http.StatusOK {
		t.Fatalf("ending = %d %s", shown.Code, shown.Body)
	}
	for _, expected := range []string{"All set", "See you in the Morning session."} {
		if !strings.Contains(shown.Body.String(), expected) {
			t.Errorf("ending is missing %q:\n%s", expected, shown.Body)
		}
	}

	record := waitForStatus(t, h, executionID, execution.StatusSucceeded)
	trace, _ := json.Marshal(record)
	for _, expected := range []string{`"Session":"Morning"`, `"Dietary needs":"none"`} {
		if !strings.Contains(string(trace), expected) {
			t.Errorf("execution is missing %s: %s", expected, trace)
		}
	}
	if h.queuedCount() != 1 {
		t.Errorf("queued %d executions, want one", h.queuedCount())
	}
}

// A token that never named a form page is not one: a form-waiting URL is not
// a way to look up any other kind of wait.
func TestAFormPageURLServesOnlyFormPages(t *testing.T) {
	h := newHarness(t)
	site := newFormSite(t, h)
	for _, target := range []string{engine.FormWaitingPrefix + "/not-a-token", engine.FormWaitingPrefix + "/"} {
		if recorder := site.do(t, http.MethodGet, target, nil); recorder.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, recorder.Code)
		}
	}
}

// A Wait set to resume on a form renders its declared fields at
// $execution.resumeFormUrl, and the submission is the items it hands on.
func TestAWaitForAFormRendersItsFieldsAndPassesTheSubmissionOn(t *testing.T) {
	h := newHarness(t)
	site := newFormSite(t, h)
	document := webhookDocument("Wait for a form",
		map[string]any{"path": "start", "httpMethod": http.MethodPost, "responseMode": "immediate"},
		workflow.Node{
			ID: "wait", Name: "Ask", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{
				"resume": "form", "formTitle": "Approve the order?",
				"formFields": map[string]any{"values": []any{
					map[string]any{"fieldLabel": "Decision", "fieldType": "radio", "requiredField": true,
						"fieldOptions": map[string]any{"values": []any{"Approve", "Reject"}}},
				}},
			},
		})
	trigger := h.url(t, h.activate(t, document))
	if started := site.do(t, http.MethodPost, trigger, nil); started.Code >= 300 {
		t.Fatalf("start = %d %s", started.Code, started.Body)
	}
	executionID := h.lastExecution(t)
	waitForStatus(t, h, executionID, execution.StatusWaiting)

	wait, err := h.runtime.ActiveWait(context.Background(), h.tenant, executionID)
	if err != nil {
		t.Fatalf("ActiveWait() error = %v", err)
	}
	if wait.Mode != engine.WaitModeForm {
		t.Fatalf("wait mode = %q, want a form", wait.Mode)
	}
	pageURL := engine.FormWaitingPath(wait.ResumeToken)
	page := site.do(t, http.MethodGet, pageURL, nil)
	for _, expected := range []string{"Approve the order?", `type="radio"`, `value="Reject"`} {
		if !strings.Contains(page.Body.String(), expected) {
			t.Errorf("page is missing %q:\n%s", expected, page.Body)
		}
	}

	answer := site.do(t, http.MethodPost, pageURL, url.Values{"Decision": {"Reject"}})
	if answer.Code != http.StatusOK {
		t.Fatalf("submission = %d %s, want the run's finished page", answer.Code, answer.Body)
	}
	record := waitForStatus(t, h, executionID, execution.StatusSucceeded)
	if !strings.Contains(string(record.Output), `"Decision":"Reject"`) {
		t.Errorf("output = %s, want the submission as the items", record.Output)
	}
}

// waitingFormToken starts a run that parks on a form Wait (or, with no
// fields, on the approval page) and returns the wait's token.
func waitingFormToken(t *testing.T, h harness, site formSite, fields []any) (string, string) {
	t.Helper()
	parameters := map[string]any{"resume": "form", "formTitle": "Edge"}
	if len(fields) > 0 {
		parameters["formFields"] = map[string]any{"values": fields}
	}
	document := webhookDocument("Edge", map[string]any{"path": "edge", "httpMethod": http.MethodPost, "responseMode": "immediate"},
		workflow.Node{ID: "wait", Name: "Ask", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1), Parameters: parameters})
	trigger := h.url(t, h.activate(t, document))
	if started := site.do(t, http.MethodPost, trigger, nil); started.Code >= 300 {
		t.Fatalf("start = %d %s", started.Code, started.Body)
	}
	executionID := h.lastExecution(t)
	waitForStatus(t, h, executionID, execution.StatusWaiting)
	wait, err := h.runtime.ActiveWait(context.Background(), h.tenant, executionID)
	if err != nil {
		t.Fatalf("ActiveWait() error = %v", err)
	}
	return wait.ResumeToken, executionID
}

// The edges of a form page: an approval token is not a form page, an expired
// page is gone, an embed session is refused, an oversized body is refused,
// and none of those spends the wait.
func TestAFormPageRefusesWhatItMustNotAnswer(t *testing.T) {
	h := newHarness(t)
	site := newFormSite(t, h)

	approval, _ := waitingFormToken(t, h, site, nil)
	if recorder := site.do(t, http.MethodGet, engine.FormWaitingPath(approval), nil); recorder.Code != http.StatusNotFound {
		t.Errorf("approval token = %d, want 404: a form page URL is not a way to reach another kind of wait", recorder.Code)
	}

	token, executionID := waitingFormToken(t, h, site, []any{map[string]any{"fieldLabel": "Note"}})
	path := engine.FormWaitingPath(token)

	expired := webhook.NewFormWaiting(h.runtime, webhook.Limits{}).
		WithClockForTest(func() time.Time { return time.Now().Add(365 * 24 * time.Hour) })
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		recorder := httptest.NewRecorder()
		expired.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader("Note=x")))
		if recorder.Code != http.StatusGone {
			t.Errorf("%s after the deadline = %d, want 410", method, recorder.Code)
		}
	}

	embedded := webhook.NewFormWaiting(h.runtime, webhook.Limits{}).
		WithEmbedCheck(func(context.Context) bool { return true })
	recorder := httptest.NewRecorder()
	embedded.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader("Note=x")))
	if recorder.Code != http.StatusForbidden {
		t.Errorf("embed session = %d, want 403", recorder.Code)
	}

	small := webhook.NewFormWaiting(h.runtime, webhook.Limits{MaxBodyBytes: 8})
	oversized := httptest.NewRequest(http.MethodPost, path, strings.NewReader("Note="+strings.Repeat("x", 64)))
	oversized.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder = httptest.NewRecorder()
	small.ServeHTTP(recorder, oversized)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized = %d, want 413", recorder.Code)
	}

	disallowed := httptest.NewRecorder()
	site.pages.ServeHTTP(disallowed, httptest.NewRequest(http.MethodDelete, path, nil))
	if disallowed.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE = %d, want 405", disallowed.Code)
	}

	// Every refusal left the page answerable.
	if record := waitForStatus(t, h, executionID, execution.StatusWaiting); record.Status != execution.StatusWaiting {
		t.Fatalf("status = %q", record.Status)
	}
	if page := site.do(t, http.MethodGet, path, nil); page.Code != http.StatusOK {
		t.Errorf("page after the refusals = %d %s, want it still served", page.Code, page.Body)
	}
}

// A hidden field's value is the one the run rendered, not the one the browser
// posts back: the page is stored with its wait, so a person editing the
// markup cannot rewrite a value the workflow put there. Every answer of the
// surface also tells the next page nothing of the address it came from.
func TestAFormPageKeepsItsHiddenValuesAndSendsNoReferrer(t *testing.T) {
	h := newHarness(t)
	site := newFormSite(t, h)
	token, executionID := waitingFormToken(t, h, site, []any{
		map[string]any{"fieldLabel": "Note", "requiredField": true},
		map[string]any{"fieldType": "hiddenField", "fieldName": "Price", "fieldValue": "42"},
	})
	path := engine.FormWaitingPath(token)

	page := site.do(t, http.MethodGet, path, nil)
	if !strings.Contains(page.Body.String(), `type="hidden" name="Price" value="42"`) {
		t.Fatalf("page does not carry the hidden field:\n%s", page.Body)
	}
	if policy := page.Header().Get("Referrer-Policy"); policy != "no-referrer" {
		t.Errorf("GET Referrer-Policy = %q, want no-referrer", policy)
	}

	answer := site.do(t, http.MethodPost, path, url.Values{"Note": {"hello"}, "Price": {"0"}})
	if answer.Code != http.StatusOK {
		t.Fatalf("submission = %d %s", answer.Code, answer.Body)
	}
	if policy := answer.Header().Get("Referrer-Policy"); policy != "no-referrer" {
		t.Errorf("POST Referrer-Policy = %q, want no-referrer", policy)
	}
	record := waitForStatus(t, h, executionID, execution.StatusSucceeded)
	output := string(record.Output)
	if !strings.Contains(output, `"Price":"42"`) || strings.Contains(output, `"Price":"0"`) {
		t.Errorf("output = %s, want the hidden field's own value, not the posted one", output)
	}
	if !strings.Contains(output, `"Note":"hello"`) {
		t.Errorf("output = %s, want the visible field as submitted", output)
	}
}

// formTriggerThenWait is a form trigger followed by a Wait set to resume on
// a form: n8n's own two-page form, from before its Form node existed.
func formTriggerThenWait(path string, waitFields []any) workflow.Document {
	waitParameters := map[string]any{"resume": "form", "formTitle": "Second page"}
	if len(waitFields) > 0 {
		waitParameters["formFields"] = map[string]any{"values": waitFields}
	}
	document := webhookDocument("Trigger then wait", map[string]any{
		"path": path, "formTitle": "First page",
		"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Name"}}},
	}, workflow.Node{ID: "wait", Name: "Ask", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1), Parameters: waitParameters})
	document.Nodes[0].Type = nodes.FormTriggerNodeType
	return document
}

// n8n's form trigger counts a Wait that resumes on a form as its next page,
// as it does a Form node, so the person who submitted the first page is sent
// on to the Wait's form in the same browser and the submission is the Wait's
// output. A form Wait with no fields is the approval page, somebody else's to
// answer: the trigger acknowledges and sends nobody there.
func TestAFormTriggerSendsThePersonOnToAFormWait(t *testing.T) {
	h := newHarness(t)
	site := newFormSite(t, h)

	trigger := h.url(t, h.activate(t, formTriggerThenWait("two-pages", []any{map[string]any{"fieldLabel": "Age", "requiredField": true}})))
	second := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}}))
	page := site.do(t, http.MethodGet, second, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Second page") {
		t.Fatalf("wait page = %d %s", page.Code, page.Body)
	}
	executionID := h.lastExecution(t)
	if answer := site.do(t, http.MethodPost, second, url.Values{"Age": {"36"}}); answer.Code != http.StatusOK {
		t.Fatalf("second submission = %d %s, want the finished page", answer.Code, answer.Body)
	}
	record := waitForStatus(t, h, executionID, execution.StatusSucceeded)
	if !strings.Contains(string(record.Output), `"Age":"36"`) {
		t.Errorf("output = %s, want the Wait's form submission", record.Output)
	}

	approval := h.url(t, h.activate(t, formTriggerThenWait("approval-after", nil)))
	answered := site.do(t, http.MethodPost, approval, url.Values{"Name": {"Ada"}})
	if answered.Code == http.StatusSeeOther {
		t.Fatalf("trigger before an approval Wait = 303 to %q, want an acknowledgement", answered.Header().Get("Location"))
	}
	if answered.Code >= 300 {
		t.Fatalf("trigger before an approval Wait = %d %s", answered.Code, answered.Body)
	}
}

// A spent page follows to the run's next page only while the spent page itself
// would still have been answerable: past its deadline the link leads nowhere,
// so an address left in a browser history is not a standing way into the
// run's later pages.
func TestASpentPageFollowsOnlyUntilItsOwnDeadline(t *testing.T) {
	h := newHarness(t)
	site := newFormSite(t, h)
	trigger := h.url(t, importForm2878(t, h))

	second := next(t, site.do(t, http.MethodPost, trigger, url.Values{"Name": {"Ada"}, "Email": {"ada@example.com"}}))
	third := next(t, site.do(t, http.MethodPost, second, url.Values{"Session": {"Morning"}, "Attendee": {"Ada"}}))

	if followed := next(t, site.do(t, http.MethodGet, second, nil)); followed != third {
		t.Fatalf("spent page followed to %q, want the run's current page %q", followed, third)
	}

	later := webhook.NewFormWaiting(h.runtime, webhook.Limits{}).
		WithClockForTest(func() time.Time { return time.Now().Add(8 * 24 * time.Hour) })
	recorder := httptest.NewRecorder()
	later.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, second, nil))
	if recorder.Code != http.StatusNotFound || recorder.Header().Get("Location") != "" {
		t.Fatalf("spent page past its deadline = %d (Location %q), want 404 and no way on",
			recorder.Code, recorder.Header().Get("Location"))
	}
	if strings.Contains(recorder.Body.String(), strings.TrimPrefix(third, engine.FormWaitingPrefix+"/")) {
		t.Errorf("the refusal carries the next page's token: %s", recorder.Body)
	}
	// The run's current page is untouched by the refusal.
	if page := site.do(t, http.MethodGet, third, nil); page.Code != http.StatusOK {
		t.Errorf("current page = %d %s, want it still served", page.Code, page.Body)
	}
}
