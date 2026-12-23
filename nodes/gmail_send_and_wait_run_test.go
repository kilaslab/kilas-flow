package nodes_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Gmail node's send-and-wait, run by a real durable service: the mail's
// links are the run's hosted page, the run parks in storage, and the page
// resumes it with n8n's output.

const sendAndWaitBase = "https://flow.example"

// gmailWithCredentials is the Gmail executor with the fake API's credential,
// standing in for the credential store a deployment resolves it from.
type gmailWithCredentials struct {
	inner *nodes.GmailExecutor
	fake  *fakeGmail
}

func (executor gmailWithCredentials) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	request.Credentials = secretRequest(executor.fake.server, nodes.GmailCredentialType).Credentials
	return executor.inner.Execute(ctx, ir, input, request)
}

type sendAndWaitSite struct {
	ctx     context.Context
	service *engine.Service
	store   *repository.GORMExecutionStore
	catalog *node.Registry
	tenant  repository.TenantScope
	pages   *webhook.FormWaiting
	fake    *fakeGmail
	db      *database.DB
}

// Executors in replaced stand in for the ones a deployment registers.
func newSendAndWaitSite(t *testing.T, replaced ...map[string]engine.Executor) sendAndWaitSite {
	t.Helper()
	ctx := context.Background()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1","threadId":"t-1"}`})
	all := engine.NewRegistry()
	if err := nodes.RegisterExecutors(all, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executors := engine.NewRegistry()
	for _, id := range all.Registered() {
		executor, _ := all.Lookup(id)
		if id == nodes.GmailExecutorID {
			executor = gmailWithCredentials{inner: nodes.NewGmailExecutor(allowing(fake.server)), fake: fake}
		}
		for _, stands := range replaced {
			if stand, found := stands[id]; found {
				executor = stand
			}
		}
		if err := executors.Register(id, executor); err != nil {
			t.Fatalf("Register(%q) error = %v", id, err)
		}
	}
	store := repository.NewExecutionStore(db.DB)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: store, Catalog: catalog, Runner: engine.NewRunner(executors),
		WorkerID: "worker-1", DefaultTimeout: 30 * time.Second, PublicBaseURL: sendAndWaitBase,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return sendAndWaitSite{
		ctx: ctx, service: service, store: store, catalog: catalog, db: db,
		tenant: repository.TenantScope{ID: "tenant-mail"}, fake: fake,
		pages: webhook.NewFormWaiting(service, webhook.Limits{ResponseTimeout: 50 * time.Millisecond}),
	}
}

// start runs Manual → Gmail (send and wait) → Done until it parks, and
// returns the execution and the links the mail carried.
func (site sendAndWaitSite) start(t *testing.T, gmail map[string]any) (string, []string) {
	t.Helper()
	executionID := site.queue(t, gmail, nil)
	site.runUntil(t, executionID, execution.StatusWaiting)
	return executionID, site.mailedLinks(t)
}

// mailedLinks reads the links out of the mail the node sent.
func (site sendAndWaitSite) mailedLinks(t *testing.T) []string {
	t.Helper()
	_, body := sentMail(t, site.fake)
	var links []string
	for _, match := range regexp.MustCompile(`href="([^"]+)"`).FindAllStringSubmatch(body, -1) {
		links = append(links, strings.ReplaceAll(match[1], "&amp;", "&"))
	}
	return links
}

// queue saves Manual → [before] → Gmail → Done and queues one run of it.
func (site sendAndWaitSite) queue(t *testing.T, gmail map[string]any, before *workflow.Node) string {
	t.Helper()
	parameters := map[string]any{"resource": "message", "operation": "sendAndWait", "to": "boss@example.com", "subject": "Approve?"}
	for key, value := range gmail {
		parameters[key] = value
	}
	return site.queueNode(t, workflow.Node{ID: "gmail", Name: "Gmail", Type: nodes.GmailNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
		Credentials: map[string]string{nodes.GmailCredentialType: "cred"}}, before)
}

// queueNode is queue for another node in Gmail's place, under its id.
func (site sendAndWaitSite) queueNode(t *testing.T, asking workflow.Node, before *workflow.Node) string {
	t.Helper()
	link := func(source, target string) workflow.Connection {
		return workflow.Connection{ID: source + "-" + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_mail", Name: "Mail and wait",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			asking,
			{ID: "done", Name: "Done", Type: "kilasflow.noOp", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{link("start", "gmail"), link("gmail", "done")},
		Settings:    map[string]any{},
	}
	if before != nil {
		document.Nodes = append(document.Nodes, *before)
		document.Connections = []workflow.Connection{link("start", before.ID), link(before.ID, "gmail"), link("gmail", "done")}
	}
	saved, err := repository.NewWorkflowStore(site.db.DB).SaveDraft(site.ctx, site.tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queued, err := site.store.QueueManualLatest(site.ctx, site.tenant, saved.ID, site.catalog, "", json.RawMessage(`{"order":7}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	return queued.ID
}

// runUntil works the queue until the execution reaches the status.
func (site sendAndWaitSite) runUntil(t *testing.T, executionID string, want execution.Status) execution.Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, _ = site.service.RunOnce(site.ctx)
		record, err := site.service.Get(site.ctx, site.tenant, executionID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if record.Status == want {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %q (error: %s), want %q", record.Status, record.Error, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// visit answers one request on a mailed link, as the browser makes it.
func (site sendAndWaitSite) visit(t *testing.T, method, link string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	target := strings.TrimPrefix(link, sendAndWaitBase)
	var request *http.Request
	if form != nil {
		request = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		request = httptest.NewRequest(method, target, nil)
	}
	recorder := httptest.NewRecorder()
	site.pages.ServeHTTP(recorder, request)
	return recorder
}

// answer is the output the Gmail node resumed with.
func answer(t *testing.T, site sendAndWaitSite, executionID string) map[string]any {
	t.Helper()
	output := gmailRunOutput(t, site.runUntil(t, executionID, execution.StatusSucceeded))
	if len(output) == 1 && len(output[0]) == 1 {
		data, _ := output[0][0].JSON["data"].(map[string]any)
		if data == nil {
			t.Fatalf("Gmail output = %#v, want n8n's {data: …}", output[0][0].JSON)
		}
		if respondedAt, _ := data["respondedAt"].(string); respondedAt == "" {
			t.Errorf("data = %#v, want respondedAt", data)
		}
		return data
	}
	t.Fatalf("Gmail output = %#v, want one item", output)
	return nil
}

// gmailRunOutput is the Gmail node's completed output in the trace.
func gmailRunOutput(t *testing.T, record execution.Record) workflow.NodeOutput {
	t.Helper()
	for _, run := range record.NodeRuns {
		if run.NodeID != "gmail" || len(run.Output) == 0 {
			continue
		}
		var output workflow.NodeOutput
		if err := json.Unmarshal(run.Output, &output); err != nil {
			t.Fatalf("Gmail output %s: %v", run.Output, err)
		}
		return output
	}
	t.Fatalf("no completed Gmail run in %#v", record.NodeRuns)
	return nil
}

func TestGmailSendAndWaitResumesOnTheRecipientsAnswer(t *testing.T) {
	t.Run("approve", func(t *testing.T) {
		site := newSendAndWaitSite(t)
		executionID, links := site.start(t, map[string]any{"message": "Ship order 7?",
			"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double"}}})
		if len(links) != 2 {
			t.Fatalf("links = %v, want disapprove and approve", links)
		}
		wait, err := site.service.ActiveWait(site.ctx, site.tenant, executionID)
		if err != nil {
			t.Fatalf("ActiveWait() error = %v", err)
		}
		page := sendAndWaitBase + engine.FormWaitingPath(wait.ResumeToken)
		if links[0] != page+"?approved=false" || links[1] != page+"?approved=true" {
			t.Fatalf("links = %v, want the wait's own page %s", links, page)
		}

		// Opening a link records nothing: it shows the one button, which a
		// mail scanner fetching the link never presses.
		shown := site.visit(t, http.MethodGet, links[1], nil)
		if shown.Code != http.StatusOK || !strings.Contains(shown.Body.String(), `name="approved" value="true"`) ||
			strings.Contains(shown.Body.String(), `value="false"`) || !strings.Contains(shown.Body.String(), "Ship order 7?") {
			t.Fatalf("approve link = %d %s, want the approve button alone", shown.Code, shown.Body)
		}
		site.visit(t, http.MethodGet, links[0], nil)
		site.visit(t, http.MethodHead, links[0], nil)
		if record, _ := site.service.Get(site.ctx, site.tenant, executionID); record.Status != execution.StatusWaiting {
			t.Fatalf("status after opening the links = %q, want still waiting", record.Status)
		}

		recorded := site.visit(t, http.MethodPost, links[1], url.Values{"approved": {"true"}})
		if recorded.Code != http.StatusOK || !strings.Contains(recorded.Body.String(), "Your response has been recorded") {
			t.Fatalf("approve = %d %s", recorded.Code, recorded.Body)
		}
		if data := answer(t, site, executionID); data["approved"] != true {
			t.Errorf("data = %#v, want approved", data)
		}

		// The link is spent: a second click, either button, records nothing.
		for _, link := range links {
			if again := site.visit(t, http.MethodPost, link, url.Values{"approved": {"false"}}); again.Code != http.StatusConflict {
				t.Errorf("second answer = %d %s, want 409", again.Code, again.Body)
			}
			if again := site.visit(t, http.MethodGet, link, nil); again.Code != http.StatusConflict ||
				strings.Contains(again.Body.String(), "<form") {
				t.Errorf("spent link = %d %s, want already answered and nothing to press", again.Code, again.Body)
			}
		}
		if data := answer(t, site, executionID); data["approved"] != true {
			t.Errorf("data after the second click = %#v, want the first answer", data)
		}
	})

	t.Run("disapprove", func(t *testing.T) {
		site := newSendAndWaitSite(t)
		executionID, links := site.start(t, map[string]any{"message": "Ship?",
			"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double", "disapproveLabel": "Nope"}}})
		shown := site.visit(t, http.MethodGet, links[0], nil)
		if !strings.Contains(shown.Body.String(), `value="false"`) || strings.Contains(shown.Body.String(), `value="true"`) ||
			!strings.Contains(shown.Body.String(), ">Nope<") {
			t.Fatalf("disapprove link = %s, want the disapprove button alone", shown.Body)
		}
		if recorded := site.visit(t, http.MethodPost, links[0], url.Values{"approved": {"false"}}); recorded.Code != http.StatusOK {
			t.Fatalf("disapprove = %d %s", recorded.Code, recorded.Body)
		}
		if data := answer(t, site, executionID); data["approved"] != false {
			t.Errorf("data = %#v, want approved false", data)
		}
	})

	t.Run("free text", func(t *testing.T) {
		site := newSendAndWaitSite(t)
		executionID, links := site.start(t, map[string]any{"message": "Why?", "responseType": "freeText"})
		if len(links) != 1 || strings.Contains(links[0], "approved") {
			t.Fatalf("links = %v, want the page itself", links)
		}
		form := site.visit(t, http.MethodGet, links[0], nil)
		if !strings.Contains(form.Body.String(), `<textarea id="Response" name="Response" required`) {
			t.Fatalf("free-text page = %s", form.Body)
		}
		if empty := site.visit(t, http.MethodPost, links[0], url.Values{"Response": {"  "}}); empty.Code != http.StatusBadRequest {
			t.Errorf("an empty answer = %d, want refused", empty.Code)
		}
		if recorded := site.visit(t, http.MethodPost, links[0], url.Values{"Response": {"Because <b>"}}); recorded.Code != http.StatusOK {
			t.Fatalf("answer = %d %s", recorded.Code, recorded.Body)
		}
		if data := answer(t, site, executionID); data["text"] != "Because <b>" {
			t.Errorf("data = %#v, want the text as written", data)
		}
	})
}

// A custom form: the link shows the author's fields and records nothing when
// opened, a submission without a required field leaves the run waiting, and
// the answer resumes it with n8n's {data: {<field>: value, respondedAt}},
// once.
func TestGmailSendAndWaitCustomFormResumesWithTheSubmittedFields(t *testing.T) {
	site := newSendAndWaitSite(t)
	executionID, links := site.start(t, map[string]any{"message": "Order details?", "responseType": "customForm",
		"formFields": map[string]any{"values": []any{
			map[string]any{"fieldLabel": "Name", "requiredField": true},
			map[string]any{"fieldLabel": "How many", "fieldName": "quantity", "fieldType": "number"},
			map[string]any{"fieldLabel": "Notes", "fieldType": "textarea"},
		}}})
	if len(links) != 1 || strings.Contains(links[0], "approved") {
		t.Fatalf("links = %v, want the page itself", links)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodGet} {
		shown := site.visit(t, method, links[0], nil)
		if shown.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", method, shown.Code, shown.Body)
		}
		if method == http.MethodGet && (!strings.Contains(shown.Body.String(), `<input type="text" id="Name" name="Name" required>`) ||
			!strings.Contains(shown.Body.String(), `<input type="number" id="How many" name="How many" step="any">`)) {
			t.Fatalf("custom-form page = %s", shown.Body)
		}
	}
	if record, _ := site.service.Get(site.ctx, site.tenant, executionID); record.Status != execution.StatusWaiting {
		t.Fatalf("status after opening the link = %q, want still waiting", record.Status)
	}
	if missing := site.visit(t, http.MethodPost, links[0], url.Values{"How many": {"3"}}); missing.Code != http.StatusBadRequest {
		t.Fatalf("a submission without Name = %d %s, want refused", missing.Code, missing.Body)
	}
	if record, _ := site.service.Get(site.ctx, site.tenant, executionID); record.Status != execution.StatusWaiting {
		t.Fatalf("status after a refused submission = %q, want still waiting", record.Status)
	}
	if recorded := site.visit(t, http.MethodPost, links[0], url.Values{"Name": {"Ada"}, "How many": {"3"}}); recorded.Code != http.StatusOK {
		t.Fatalf("answer = %d %s", recorded.Code, recorded.Body)
	}
	data := answer(t, site, executionID)
	delete(data, "respondedAt")
	if want := map[string]any{"Name": "Ada", "quantity": float64(3), "Notes": nil}; !reflect.DeepEqual(data, want) {
		t.Errorf("data = %#v, want %#v", data, want)
	}
	if again := site.visit(t, http.MethodPost, links[0], url.Values{"Name": {"Eve"}}); again.Code != http.StatusConflict {
		t.Errorf("second answer = %d %s, want 409", again.Code, again.Body)
	}
}

// A link resumes only its own execution, once, and only with a choice its
// page offers.
func TestGmailSendAndWaitRefusesForgedAnswers(t *testing.T) {
	site := newSendAndWaitSite(t)
	executionID, links := site.start(t, map[string]any{"message": "Ship?"})
	if len(links) != 1 {
		t.Fatalf("links = %v, want approve only", links)
	}

	forged := sendAndWaitBase + engine.FormWaitingPath("AAAAAAAAAAAAAAAAAAAAAA") + "?approved=true"
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if recorder := site.visit(t, method, forged, url.Values{"approved": {"true"}}); recorder.Code != http.StatusNotFound {
			t.Errorf("%s on a forged token = %d, want 404", method, recorder.Code)
		}
	}
	// Approve only: a disapproval posted to the page is not a choice it offers.
	if recorder := site.visit(t, http.MethodPost, links[0], url.Values{"approved": {"false"}}); recorder.Code != http.StatusBadRequest {
		t.Errorf("a disapproval on an approve-only page = %d, want refused", recorder.Code)
	}
	if recorder := site.visit(t, http.MethodPost, links[0], url.Values{"approved": {"maybe"}}); recorder.Code != http.StatusBadRequest {
		t.Errorf("a made-up choice = %d, want refused", recorder.Code)
	}
	// The machine resume URL does not take a page's wait: a POST there would
	// resume the run with output of the caller's choosing.
	wait, err := site.service.ActiveWait(site.ctx, site.tenant, executionID)
	if err != nil {
		t.Fatalf("ActiveWait() error = %v", err)
	}
	resume := handlers.NewResume(site.service, nil).Handler()
	recorder := httptest.NewRecorder()
	resume.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, engine.ResumePath(wait.ResumeToken),
		strings.NewReader(`[[{"json":{"data":{"approved":false}}}]]`)))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("POST to the resume URL = %d %s, want the page's wait refused there", recorder.Code, recorder.Body)
	}
	if record, _ := site.service.Get(site.ctx, site.tenant, executionID); record.Status != execution.StatusWaiting {
		t.Fatalf("status after the forgeries = %q, want still waiting", record.Status)
	}
	if recorded := site.visit(t, http.MethodPost, links[0], url.Values{"approved": {"true"}}); recorded.Code != http.StatusOK {
		t.Fatalf("the real answer = %d %s", recorded.Code, recorded.Body)
	}
	if data := answer(t, site, executionID); data["approved"] != true {
		t.Errorf("data = %#v", data)
	}
}

// With a limit, nobody answering ends the wait at the limit: the run goes on
// with the node's input items, as n8n's does, and the link no longer answers.
func TestGmailSendAndWaitLimitPassesTheItemsOn(t *testing.T) {
	site := newSendAndWaitSite(t)
	limit := time.Now().Add(1500 * time.Millisecond).UTC().Format(time.RFC3339Nano)
	executionID, links := site.start(t, map[string]any{"message": "Ship?",
		"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{
			"limitType": "atSpecifiedTime", "maxDateAndTime": limit}}}})
	wait, err := site.service.ActiveWait(site.ctx, site.tenant, executionID)
	if err != nil {
		t.Fatalf("ActiveWait() error = %v", err)
	}
	if wait.Mode != engine.WaitModeUntil {
		t.Fatalf("wait mode = %q, want held as a timer", wait.Mode)
	}
	// Answerable until the limit.
	if shown := site.visit(t, http.MethodGet, links[0], nil); shown.Code != http.StatusOK {
		t.Fatalf("before the limit = %d %s", shown.Code, shown.Body)
	}
	time.Sleep(time.Until(wait.ExpiresAt) + 50*time.Millisecond)
	if late := site.visit(t, http.MethodPost, links[0], url.Values{"approved": {"true"}}); late.Code != http.StatusGone {
		t.Errorf("an answer after the limit = %d %s, want 410", late.Code, late.Body)
	}
	if _, err := site.service.SweepWaits(site.ctx); err != nil {
		t.Fatalf("SweepWaits() error = %v", err)
	}
	output := gmailRunOutput(t, site.runUntil(t, executionID, execution.StatusSucceeded))
	if len(output) != 1 || len(output[0]) != 1 || output[0][0].JSON["order"] != float64(7) {
		t.Fatalf("output at the limit = %#v, want the input item", output)
	}
	if _, answered := output[0][0].JSON["data"]; answered {
		t.Errorf("output at the limit = %#v, want no answer", output[0][0].JSON)
	}
	if late := site.visit(t, http.MethodGet, links[0], nil); late.Code != http.StatusGone {
		t.Errorf("the link after the limit = %d, want 410", late.Code)
	}
}

// A person submitting a form is sent on to the run's next form page, but a
// send-and-wait page is its mail recipient's to answer: the submitter is told
// their answers arrived, never handed the approval page.
func TestAFormSubmitterIsNotSentOnToASendAndWaitPage(t *testing.T) {
	site := newSendAndWaitSite(t)
	ask := workflow.Node{ID: "ask", Name: "Ask", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{
		"resume": "form", "formTitle": "Request", "formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Item"}}},
	}}
	executionID := site.queue(t, map[string]any{"message": "Approve the request?"}, &ask)
	site.runUntil(t, executionID, execution.StatusWaiting)
	formWait, err := site.service.ActiveWait(site.ctx, site.tenant, executionID)
	if err != nil {
		t.Fatalf("ActiveWait() error = %v", err)
	}

	// A worker in the background, as a deployment has, so the submission can
	// follow the run to where it stops next.
	ctx, cancel := context.WithCancel(site.ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if worked, _ := site.service.RunOnce(ctx); !worked {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()
	defer func() { cancel(); <-done }()
	following := webhook.NewFormWaiting(site.service, webhook.Limits{ResponseTimeout: 5 * time.Second})
	request := httptest.NewRequest(http.MethodPost, engine.FormWaitingPath(formWait.ResumeToken), strings.NewReader("Item=laptop"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	following.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || recorder.Header().Get("Location") != "" {
		t.Fatalf("submission = %d (Location %q) %s, want the acknowledgement, not the approval page",
			recorder.Code, recorder.Header().Get("Location"), recorder.Body)
	}
	mailWait, err := site.service.ActiveWait(site.ctx, site.tenant, executionID)
	if err != nil || mailWait.ResumeToken == formWait.ResumeToken {
		t.Fatalf("ActiveWait() = %v, %v, want the run parked on the mail's page", mailWait.ResumeToken, err)
	}
	if links := site.mailedLinks(t); len(links) != 1 || !strings.Contains(links[0], mailWait.ResumeToken) {
		t.Errorf("links = %v, want the mail's own page", links)
	}
}

// Two answers posted at once: the one whose write finds the wait already
// taken by the other is told it was already answered, not that its answer
// was recorded. The other answer is made to land between this POST's read of
// the wait and its write, through that write's own transaction (the one
// connection SQLite has), as a second POST committing in between does on
// PostgreSQL.
func TestGmailSendAndWaitAnswerThatLosesTheRaceIsAConflict(t *testing.T) {
	site := newSendAndWaitSite(t)
	executionID, links := site.start(t, map[string]any{"message": "Ship order 7?"})
	wait, err := site.service.ActiveWait(site.ctx, site.tenant, executionID)
	if err != nil {
		t.Fatalf("ActiveWait() error = %v", err)
	}
	var once sync.Once
	if err := site.db.DB.Callback().Update().Before("gorm:update").Register("test:answer_in_between", func(tx *gorm.DB) {
		if tx.Statement.Table != "execution_waits" {
			return
		}
		once.Do(func() {
			if err := tx.Session(&gorm.Session{NewDB: true}).
				Exec("UPDATE execution_waits SET consumed_at = ?, outcome = ? WHERE id = ?", time.Now().UTC(), repository.WaitOutcomeResumed, wait.ID).Error; err != nil {
				t.Errorf("the answer in between: %v", err)
			}
		})
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	late := site.visit(t, http.MethodPost, links[0], url.Values{"approved": {"true"}})
	if late.Code != http.StatusConflict || !strings.Contains(late.Body.String(), "already been recorded") {
		t.Fatalf("the losing answer = %d %s, want 409 already answered", late.Code, late.Body)
	}
}
