package webhook_test

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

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
	h := newHarness(t)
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
func TestADoublePressStartsOneRun(t *testing.T) {
	h := newHarness(t)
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
			request.Header.Set("Accept", "text/html")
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
	h := newHarness(t)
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
