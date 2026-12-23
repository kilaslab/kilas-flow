package webhook_test

import (
	"bytes"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const sendKeyField = "kilasflow-send-key"

var sendKeyPattern = regexp.MustCompile(`<input type="hidden" name="` + sendKeyField + `" value="([^"]+)"`)

// openForm loads a form's page and answers the one-time value it carries.
func (site formSite) openForm(t *testing.T, address string) string {
	t.Helper()
	page := site.do(t, http.MethodGet, address, nil)
	found := sendKeyPattern.FindStringSubmatch(page.Body.String())
	if page.Code != http.StatusOK || found == nil {
		t.Fatalf("the page = %d without a one-time value: %s", page.Code, page.Body)
	}
	return found[1]
}

func onePageForm(path string, options map[string]any) workflow.Document {
	parameters := map[string]any{
		"path": path, "formTitle": "Sign up",
		"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Name", "requiredField": true}}},
	}
	for name, value := range options {
		parameters[name] = value
	}
	document := webhookDocument("Sign up", parameters)
	document.Nodes[0].Type = nodes.FormTriggerNodeType
	return document
}

func TestTheSameSubmissionTwiceStartsOneRunAndReadsTheSamePage(t *testing.T) {
	onEachDatabase(t, theSameSubmissionTwiceStartsOneRunAndReadsTheSamePage)
}

func theSameSubmissionTwiceStartsOneRunAndReadsTheSamePage(t *testing.T, h harness) {
	site := newFormSite(t, h)
	address := h.url(t, h.activate(t, onePageForm("sign-up", nil)))

	key := site.openForm(t, address)
	answers := url.Values{"Name": {"Ada"}, sendKeyField: {key}}
	first := site.do(t, http.MethodPost, address, answers)
	if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), "Form submitted") {
		t.Fatalf("the submission = %d %s", first.Code, first.Body)
	}
	record := waitForStatus(t, h, h.lastExecution(t), execution.StatusSucceeded)
	if strings.Contains(string(record.Input)+string(record.Output), sendKeyField) {
		t.Errorf("the run was given the page's own value: %s %s", record.Input, record.Output)
	}

	again := site.do(t, http.MethodPost, address, answers)
	if again.Code != first.Code || again.Body.String() != first.Body.String() {
		t.Errorf("the repeat = %d %s, want the first one's page", again.Code, again.Body)
	}
	if runs := countRows(t, h, "executions"); runs != 1 {
		t.Fatalf("a submission sent twice started %d runs, want 1", runs)
	}

	// Opening the form again is how somebody sends the same answers on
	// purpose, and going back to correct one is a new submission too.
	if other := site.openForm(t, address); other == key {
		t.Fatal("two copies of the page carry the same value")
	} else {
		site.do(t, http.MethodPost, address, url.Values{"Name": {"Ada"}, sendKeyField: {other}})
	}
	site.do(t, http.MethodPost, address, url.Values{"Name": {"Grace"}, sendKeyField: {key}})
	if runs := countRows(t, h, "executions"); runs != 3 {
		t.Errorf("a second sign-up and a corrected one made it %d runs, want 3", runs)
	}

	// A program that posts to the form names no copy of the page, and is
	// taken at its word, as before.
	for range 2 {
		site.do(t, http.MethodPost, address, url.Values{"Name": {"Ada"}})
	}
	if runs := countRows(t, h, "executions"); runs != 5 {
		t.Errorf("two posts without the page made it %d runs, want 5", runs)
	}
}

// A double press sends two requests that overlap, and a browser writes each
// as a multipart body with a boundary of its own.
func TestADoublePressStartsOneRun(t *testing.T) { onEachDatabase(t, aDoublePressStartsOneRun) }

func aDoublePressStartsOneRun(t *testing.T, h harness) {
	site := newFormSite(t, h)
	address := h.url(t, h.activate(t, onePageForm("double", map[string]any{"responseMode": "lastNode"})))
	key := site.openForm(t, address)

	var presses sync.WaitGroup
	for press := range 8 {
		presses.Go(func() {
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			_ = form.SetBoundary(fmt.Sprintf("press-%d", press))
			_ = form.WriteField(sendKeyField, key)
			_ = form.WriteField("Name", "Ada")
			file, _ := form.CreateFormFile("Photo", "ada.png")
			_, _ = file.Write([]byte{0x89, 'P', 'N', 'G', 0, 1, 2})
			_ = form.Close()
			request := httptest.NewRequest(http.MethodPost, address, &body)
			request.Header.Set("Content-Type", form.FormDataContentType())
			request.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
			answer := httptest.NewRecorder()
			h.handler.ServeHTTP(answer, request)
			if answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), "Form submitted") {
				t.Errorf("press %d = %d %s, want the thank-you page", press, answer.Code, answer.Body)
			}
		})
	}
	presses.Wait()
	if runs := countRows(t, h, "executions"); runs != 1 {
		t.Errorf("eight presses started %d runs, want 1", runs)
	}
}

func TestAFormOfSeveralPagesSentTwiceGoesOnWithTheSameRun(t *testing.T) {
	onEachDatabase(t, aFormOfSeveralPagesSentTwiceGoesOnWithTheSameRun)
}

func aFormOfSeveralPagesSentTwiceGoesOnWithTheSameRun(t *testing.T, h harness) {
	site := newFormSite(t, h)
	address := h.url(t, h.activate(t, formTriggerThenWait("pages-twice", []any{map[string]any{"fieldLabel": "Age"}})))
	answers := url.Values{"Name": {"Ada"}, sendKeyField: {site.openForm(t, address)}}

	second := next(t, site.do(t, http.MethodPost, address, answers))
	if again := next(t, site.do(t, http.MethodPost, address, answers)); again != second {
		t.Errorf("the repeat leads to %s, want the run's own next page %s", again, second)
	}
	if runs := countRows(t, h, "executions"); runs != 1 {
		t.Errorf("a first page sent twice started %d runs, want 1", runs)
	}
}

// A page that comes back because an answer is missing was never sent, so it
// claims nothing: the completed one runs.
func TestAnIncompleteSubmissionClaimsNothing(t *testing.T) {
	h := newHarness(t)
	site := newFormSite(t, h)
	address := h.url(t, h.activate(t, onePageForm("incomplete", nil)))
	refused := site.do(t, http.MethodPost, address, url.Values{sendKeyField: {site.openForm(t, address)}})
	found := sendKeyPattern.FindStringSubmatch(refused.Body.String())
	if refused.Code != http.StatusBadRequest || found == nil {
		t.Fatalf("the incomplete submission = %d %s, want the page again", refused.Code, refused.Body)
	}
	if done := site.do(t, http.MethodPost, address, url.Values{"Name": {"Ada"}, sendKeyField: {found[1]}}); done.Code != http.StatusOK {
		t.Fatalf("the completed submission = %d %s", done.Code, done.Body)
	}
	if runs := countRows(t, h, "executions"); runs != 1 {
		t.Errorf("the completed submission started %d runs, want 1", runs)
	}
}

// sendFrom posts a form as one visitor's browser does.
func (site formSite) sendFrom(address, network, forwarded, browser string, answers url.Values) *httptest.ResponseRecorder {
	request := asBrowser(http.MethodPost, address, "en", answers)
	request.RemoteAddr = network
	request.Header.Set("User-Agent", browser)
	if forwarded != "" {
		request.Header.Set("X-Forwarded-For", forwarded)
	}
	return serve(site.h.handler, request)
}

// A cache that ignores no-store hands one copy of the page to everybody, and
// two people often give the same answers. Neither may be taken for the other:
// one would be thanked for nothing, or sent on into the other's run.
func TestTwoPeopleWithOneCopyOfAPageAreTwoSubmissions(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		site := newFormSite(t, h)
		address := h.url(t, h.activate(t, formTriggerThenWait("shared-copy", []any{map[string]any{"fieldLabel": "Age"}})))
		answers := url.Values{"Name": {"Yes"}, sendKeyField: {site.openForm(t, address)}}

		pages := map[string]string{}
		for index, visitor := range []struct{ network, forwarded, browser string }{
			{"203.0.113.7:1000", "", "Phone"},
			{"203.0.113.8:1000", "", "Phone"},
			{"203.0.113.7:1000", "", "Desktop"},
			{"10.0.0.1:1000", "198.51.100.1", "Phone"},
			{"10.0.0.1:1000", "198.51.100.2, 10.0.0.9", "Phone"},
		} {
			first := next(t, site.sendFrom(address, visitor.network, visitor.forwarded, visitor.browser, answers))
			if other, taken := pages[first]; taken {
				t.Fatalf("visitor %d was sent on into the run of %s", index, other)
			}
			pages[first] = fmt.Sprintf("visitor %d", index)
			// The port is another one for every connection.
			again := next(t, site.sendFrom(address, strings.Replace(visitor.network, ":1000", ":2000", 1), visitor.forwarded, visitor.browser, answers))
			if again != first {
				t.Errorf("visitor %d pressed twice and was sent to %s, want %s", index, again, first)
			}
		}
		if runs := h.queuedCount(); runs != len(pages) {
			t.Errorf("%d visitors started %d runs", len(pages), runs)
		}
	})
}

// A form's thank-you page is reloaded and nothing runs again. The page that
// says the workflow failed is the other way round: sending the same answers
// again is what it leads to.
func TestAFormWhoseRunFailedCanBeSentAgain(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		site := newFormSite(t, h)
		failing := func(path string, before ...workflow.Node) string {
			document := onePageForm(path, map[string]any{"responseMode": "lastNode"})
			from := "trigger"
			for _, step := range append(before, workflow.Node{
				ID: "stop", Name: "Stop", Type: nodes.StopAndErrorNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"errorMessage": "Stock is empty"},
			}) {
				document.Nodes = append(document.Nodes, step)
				document.Connections = append(document.Connections, workflow.Connection{ID: "to-" + step.ID, Kind: workflow.ConnectionMain,
					Source: workflow.Endpoint{NodeID: from, Port: "main"}, Target: workflow.Endpoint{NodeID: step.ID, Port: "main"}})
				from = step.ID
			}
			return h.url(t, h.activate(t, document))
		}
		read := func() {
			if err := h.db.Exec("UPDATE executions SET finished_at = ? WHERE tenant_id = ? AND finished_at IS NOT NULL",
				time.Now().UTC().Add(-time.Minute), h.tenant.ID).Error; err != nil {
				t.Fatal(err)
			}
		}
		send := func(address string, answers url.Values) int {
			return site.sendFrom(address, "203.0.113.7:1", "", "Phone", answers).Code
		}

		address := failing("fails")
		answers := url.Values{"Name": {"Ada"}, sendKeyField: {site.openForm(t, address)}}
		for try := 1; try <= 3; try++ {
			if code := send(address, answers); code != http.StatusInternalServerError || h.queuedCount() != try {
				t.Fatalf("try %d = %d with %d runs, want 500 and a run of its own", try, code, h.queuedCount())
			}
			// A second press of the same button: nobody has read the page yet.
			if send(address, answers); h.queuedCount() != try {
				t.Fatalf("a double press on try %d made it %d runs", try, h.queuedCount())
			}
			waitForStatus(t, h, h.lastExecution(t), execution.StatusFailed)
			read()
		}

		// Somebody the workflow answered before it failed was not told so.
		address = failing("fails-after-answer", respondNode(`{"thanks":true}`, 201))
		answers = url.Values{"Name": {"Ada"}, sendKeyField: {site.openForm(t, address)}}
		for range 2 {
			if code := send(address, answers); code != http.StatusCreated || h.queuedCount() != 4 {
				t.Fatalf("an answered submission = %d with %d runs, want 201 and one run", code, h.queuedCount()-3)
			}
			waitForStatus(t, h, h.lastExecution(t), execution.StatusFailed)
			read()
		}
	})
}

// Each press may reach another server process, and the one that took the
// submission may be gone before it queued the run.
func TestASubmissionIsOneAcrossServersAndACrash(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		address := h.url(t, h.activate(t, onePageForm("servers", nil)))
		others := []formSite{{h: h}, {h: newHarnessOn(t, h.db, h.tenant)}, {h: newHarnessOn(t, h.db, h.tenant)}}
		answers := url.Values{"Name": {"Ada"}, sendKeyField: {others[0].openForm(t, address)}}

		h.runner.fails = errors.New("the server is gone")
		if lost := others[0].do(t, http.MethodPost, address, answers); lost.Code < http.StatusInternalServerError {
			t.Fatalf("a submission that was not queued = %d %s", lost.Code, lost.Body)
		}
		if runs := countRows(t, h, "executions"); runs != 0 {
			t.Fatalf("%d runs before anything was queued", runs)
		}
		var presses sync.WaitGroup
		for press := range 12 {
			presses.Go(func() {
				if answer := others[press%len(others)].do(t, http.MethodPost, address, answers); answer.Code != http.StatusOK {
					t.Errorf("press %d = %d %s", press, answer.Code, answer.Body)
				}
			})
		}
		presses.Wait()
		if runs := countRows(t, h, "executions"); runs != 1 {
			t.Errorf("twelve presses on three servers started %d runs, want 1", runs)
		}
	})
}
