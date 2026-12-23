package webhook_test

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// asBrowser is a request the way a browser makes it when a person opens an
// address or sends a form.
func asBrowser(method, target, language string, form url.Values) *http.Request {
	request := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	request.Header.Set("Accept-Language", language)
	return request
}

func serve(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func assertShows(t *testing.T, body string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q:\n%s", want, body)
		}
	}
}

func orderForm(path string, extra map[string]any) workflow.Document {
	parameters := map[string]any{
		"path": path, "formTitle": "Order", "responseMode": "immediate",
		"formFields": map[string]any{"values": []any{
			map[string]any{"fieldLabel": "Name", "requiredField": true},
			map[string]any{"fieldLabel": "Kilos", "fieldType": "number"},
			map[string]any{"fieldLabel": "Note", "fieldType": "textarea"},
			map[string]any{"fieldLabel": "City", "fieldType": "dropdown", "fieldOptions": map[string]any{"values": []any{"Jakarta", "Bandung"}}},
			map[string]any{"fieldLabel": "Days", "fieldType": "checkbox", "requiredField": true, "fieldOptions": map[string]any{"values": []any{"Mon", "Tue"}}},
			map[string]any{"fieldLabel": "Pay by", "fieldType": "radio", "fieldOptions": map[string]any{"values": []any{"Cash", "Card"}}},
			map[string]any{"fieldLabel": "Pin", "fieldType": "password"},
			map[string]any{"fieldLabel": "Photo", "fieldType": "file"},
		}},
	}
	for key, value := range extra {
		parameters[key] = value
	}
	return formDocument(parameters)
}

// A browser cannot check "at least one" itself, so this is the refusal people
// meet: the form comes back as they filled it in, with the field marked, and
// nothing runs.
func TestAnIncompleteFormComesBackWithItsAnswers(t *testing.T) {
	h := newHarness(t)
	address := h.url(t, h.activate(t, orderForm("again", nil)))
	refused := serve(h.handler, asBrowser(http.MethodPost, address, "en", url.Values{
		"Name": {`Ayu "Sari" <b>`}, "Kilos": {"2.5"}, "Note": {"Ring <the> bell"}, "City": {"Bandung"}, "Pay by": {"Card"}, "Pin": {"1234"},
	}))
	if refused.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", refused.Code)
	}
	body := refused.Body.String()
	assertShows(t, body,
		`role="alert">Nothing has been sent yet. Please check: <a href="#field-4">Days</a>.`,
		`<fieldset class="field" id="field-4" aria-describedby="problem-4">`,
		`<p class="problem" id="problem-4">Choose at least one.</p>`,
		`value="Ayu &#34;Sari&#34; &lt;b&gt;"`, `value="2.5"`, `>Ring &lt;the&gt; bell</textarea>`,
		`<option value="Bandung" selected>`, `value="Card" checked>`,
		`action="http://example.com/webhook/`,
	)
	if strings.Contains(body, "Choose the file again.") {
		t.Error("the page asks for a file again that nobody chose")
	}
	if strings.Contains(body, "1234") {
		t.Error("the page repeats the password it was sent")
	}
	if strings.Contains(body, `value="Mon" checked`) {
		t.Error("the page ticks a choice nobody made")
	}
	if queued := h.queuedCount(); queued != 0 {
		t.Errorf("%d runs were queued by a refused submission", queued)
	}
	// Said first by a screen reader, before the heading, which stays as it is.
	assertShows(t, refused.Body.String(), "<title>Please check: Order</title>", "<h1>Order</h1>")

	complete := serve(h.handler, asBrowser(http.MethodPost, address, "en", url.Values{"Name": {"Ayu"}, "Days": {"Mon", "Tue"}}))
	if complete.Code != http.StatusOK || h.queuedCount() != 1 {
		t.Errorf("the completed form = %d with %d runs, want it accepted once", complete.Code, h.queuedCount())
	}
}

// The same for a form posted with a file, which arrives as multipart, and for
// a field that is simply empty.
func TestAnIncompleteMultipartFormComesBackWithItsAnswers(t *testing.T) {
	h := newHarness(t)
	address := h.url(t, h.activate(t, orderForm("again-multipart", nil)))
	var content bytes.Buffer
	form := multipart.NewWriter(&content)
	_ = form.WriteField("Name", " ")
	_ = form.WriteField("Days", "Tue")
	file, _ := form.CreateFormFile("Photo", "a.txt")
	_, _ = file.Write([]byte("hello"))
	_ = form.Close()
	request := httptest.NewRequest(http.MethodPost, address, &content)
	request.Header.Set("Content-Type", form.FormDataContentType())
	refused := serve(h.handler, request)
	if refused.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", refused.Code)
	}
	assertShows(t, refused.Body.String(), `aria-invalid="true" aria-describedby="problem-0"`, "Fill in this field.", `value="Tue" checked`, "Choose the file again.")
}

// What the star says to the eye is said in words where no attribute can: a
// group of boxes has no "required" of its own.
func TestARequiredGroupOfBoxesSaysSoInWords(t *testing.T) {
	field := webhook.FormField{Label: "Days", Kind: "checkbox", Required: true, Options: []string{"Mon", "Tue"}}
	page := string(webhook.RenderForm(webhook.Form{Title: "T", Fields: []webhook.FormField{field}}, ""))
	assertShows(t, page, `<span class="unseen"> (required)</span></legend>`)
	field.Required = false
	if page = string(webhook.RenderForm(webhook.Form{Title: "T", Fields: []webhook.FormField{field}}, "")); strings.Contains(page, "(required)") {
		t.Error("an optional group says it is required")
	}
}

// A browser takes whole numbers only unless the box says otherwise.
func TestANumberFieldTakesDecimals(t *testing.T) {
	page := string(webhook.RenderForm(webhook.Form{Title: "T", Fields: []webhook.FormField{{Label: "Kilos", Kind: "number"}}}, ""))
	assertShows(t, page, `type="number" id="Kilos" name="Kilos" step="any"`)
}

// A block of HTML shows as text, one line per block, with no space put where
// the markup had none.
func TestAnHTMLFieldKeepsItsLines(t *testing.T) {
	page := string(webhook.RenderForm(webhook.Form{Title: "T", Fields: []webhook.FormField{{Label: "x", Kind: "html",
		HTML: "<p>We only use this to <b>answer you</b>.</p>\n<p>Read the\nterms first.</p>"}}}, ""))
	assertShows(t, page, ">We only use this to answer you.\nRead the terms first.</div>")
}

// The author's own words stay as written; the server's follow the browser.
func TestHostedPagesSpeakTheBrowsersLanguage(t *testing.T) {
	h := newHarness(t)
	address := h.url(t, h.activate(t, orderForm("language", nil)))
	for language, want := range map[string][]string{
		"id-ID,id;q=0.9,en;q=0.8": {`<html lang="id">`, "<h1>Order</h1>", ">Kirim</span>", "Pilih…", "Formulir ini dibuat dengan KilasFlow."},
		"fr-FR,id;q=0.7,en;q=0.3": {`<html lang="id">`},
		"en-US,en;q=0.9,id;q=0.8": {`<html lang="en">`, ">Submit</span>", "Choose…"},
		"de":                      {`<html lang="en">`},
		"":                        {`<html lang="en">`},
	} {
		assertShows(t, serve(h.handler, asBrowser(http.MethodGet, address, language, nil)).Body.String(), want...)
	}
	refused := serve(h.handler, asBrowser(http.MethodPost, address, "id", url.Values{"Name": {"Ayu"}})).Body.String()
	assertShows(t, refused, "Belum ada yang terkirim.", "Pilih minimal satu.")
	thanks := serve(h.handler, asBrowser(http.MethodPost, address, "id", url.Values{"Name": {"Ayu"}, "Days": {"Mon"}})).Body.String()
	assertShows(t, thanks, "<h1>Formulir terkirim</h1>", "Jawaban Anda sudah tersimpan.")
}

// The author's choice to leave KilasFlow's name off holds for the thank-you
// page too, not only for the form.
func TestTheThankYouPageHonoursTheAttributionSetting(t *testing.T) {
	h := newHarness(t)
	for path, shown := range map[string]bool{"named": true, "unnamed": false} {
		address := h.url(t, h.activate(t, orderForm(path, map[string]any{"appendAttribution": shown})))
		body := serve(h.handler, asBrowser(http.MethodPost, address, "en", url.Values{"Name": {"Ayu"}, "Days": {"Mon"}})).Body.String()
		assertShows(t, body, "Form submitted")
		if strings.Contains(body, "KilasFlow") != shown {
			t.Errorf("%s: attribution shown = %v, want %v:\n%s", path, !shown, shown, body)
		}
	}
}

// A form answered "when the last node finishes" tells the person how it went.
// A program posting the same form still reads the last node's data.
func TestAFormAnsweredByItsLastNodeShowsAPageToAPerson(t *testing.T) {
	h := newHarness(t)
	site := newFormSite(t, h)
	finishing := h.url(t, h.activate(t, orderForm("last-node", map[string]any{"responseMode": "lastNode"})))
	answers := url.Values{"Name": {"Ayu"}, "Days": {"Mon"}}

	thanks := serve(h.handler, asBrowser(http.MethodPost, finishing, "en", answers))
	if thanks.Code != http.StatusOK || !strings.HasPrefix(thanks.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("answer = %d %s, want a page", thanks.Code, thanks.Header().Get("Content-Type"))
	}
	assertShows(t, thanks.Body.String(), "Form submitted", "Your response has been recorded.")
	data := site.do(t, http.MethodPost, finishing, answers)
	if data.Code != http.StatusOK || !strings.HasPrefix(data.Header().Get("Content-Type"), "application/json") || !strings.Contains(data.Body.String(), "Ayu") {
		t.Errorf("a program's answer = %d %s, want the last node's item", data.Code, data.Body)
	}

	failing := orderForm("last-node-fails", map[string]any{"responseMode": "lastNode"})
	failing.Nodes = append(failing.Nodes, workflow.Node{
		ID: "stop", Name: "Stop", Type: nodes.StopAndErrorNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"errorMessage": "Stock is empty"},
	})
	failing.Connections = append(failing.Connections, workflow.Connection{ID: "to-stop", Kind: workflow.ConnectionMain,
		Source: workflow.Endpoint{NodeID: "trigger", Port: "main"}, Target: workflow.Endpoint{NodeID: "stop", Port: "main"}})
	problem := serve(h.handler, asBrowser(http.MethodPost, h.url(t, h.activate(t, failing)), "en", answers))
	if problem.Code != http.StatusInternalServerError {
		t.Fatalf("a failed run answered %d, want 500", problem.Code)
	}
	assertShows(t, problem.Body.String(), "Problem submitting response")
	if strings.Contains(problem.Body.String(), "Stock is empty") {
		t.Error("the page tells a stranger what the workflow's error was")
	}
	waitForStatus(t, h, h.lastExecution(t), execution.StatusFailed)
}

// A Respond to Webhook node is the author's own answer: a page, or the address
// of one. The person gets it as a program does, at once and not after whatever
// the workflow still has to do.
func TestARespondNodeAnswersAFormThatWaitsForItsLastNode(t *testing.T) {
	onEachDatabase(t, func(t *testing.T, h harness) {
		newFormSite(t, h)
		answers := url.Values{"Name": {"Ayu"}, "Days": {"Mon"}}
		form := func(path string, steps ...workflow.Node) string {
			document := orderForm(path, map[string]any{"responseMode": "lastNode"})
			from := "trigger"
			for _, step := range steps {
				document.Nodes = append(document.Nodes, step)
				document.Connections = append(document.Connections, workflow.Connection{ID: "to-" + step.ID, Kind: workflow.ConnectionMain,
					Source: workflow.Endpoint{NodeID: from, Port: "main"}, Target: workflow.Endpoint{NodeID: step.ID, Port: "main"}})
				from = step.ID
			}
			return h.url(t, h.activate(t, document))
		}
		redirect := workflow.Node{ID: "respond", Name: "Respond", Type: nodes.RespondNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"respondWith": "redirect", "redirectURL": "https://pay.example.test/42"}}
		wait := workflow.Node{ID: "wait", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"resume": "timeInterval", "amount": float64(1), "unit": "hours"}}
		stop := workflow.Node{ID: "stop", Name: "Stop", Type: nodes.StopAndErrorNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"errorMessage": "Stock is empty"}}

		created := serve(h.handler, asBrowser(http.MethodPost, form("respond", respondNode(`{"by":"respond"}`, 201)), "en", answers))
		if created.Code != http.StatusCreated || strings.TrimSpace(created.Body.String()) != `{"by":"respond"}` {
			t.Errorf("answer = %d %s, want the node's own", created.Code, created.Body)
		}
		for name, after := range map[string]workflow.Node{"a wait": wait, "a failure": stop} {
			sent := serve(h.handler, asBrowser(http.MethodPost, form("respond-"+after.ID, redirect, after), "en", answers))
			if sent.Code < 300 || sent.Code > 399 || sent.Header().Get("Location") != "https://pay.example.test/42" {
				t.Errorf("before %s: answer = %d to %q, want the node's redirect", name, sent.Code, sent.Header().Get("Location"))
			}
		}

		// Another process runs the workflow: no event with the answer arrives.
		triggers := webhook.NewRegistry()
		if err := nodes.RegisterTriggerKinds(triggers); err != nil {
			t.Fatal(err)
		}
		apart := webhook.NewHandler(h.workflows, h.runner, h.credentials, nil, webhook.Limits{MaxBodyBytes: 512, ResponseTimeout: 5 * time.Second}).WithTriggers(triggers)
		read := serve(apart, asBrowser(http.MethodPost, form("respond-apart", respondNode(`{"by":"respond"}`, 201)), "en", answers))
		if read.Code != http.StatusCreated {
			t.Errorf("without events: answer = %d %s, want the node's own", read.Code, read.Body)
		}
	})
}

// Java's own HTTP client names text/html by default, for a program that reads
// JSON. Every browser names XHTML beside it, or says that it navigates.
func TestOnlyABrowserReadsAPage(t *testing.T) {
	h := newHarness(t)
	newFormSite(t, h)
	address := h.url(t, h.activate(t, orderForm("negotiated", map[string]any{"responseMode": "lastNode"})))
	for name, test := range map[string]struct {
		accept, mode string
		page         bool
	}{
		"Chrome":              {"text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8", "navigate", true},
		"an old Safari":       {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", "", true},
		"a short navigation":  {"text/html", "navigate", true},
		"Java":                {"text/html, image/gif, image/jpeg, *; q=.2, */*; q=.2", "", false},
		"fetch on a web page": {"*/*", "cors", false},
		"nothing":             {"", "", false},
	} {
		request := asBrowser(http.MethodPost, address, "en", url.Values{"Name": {"Ayu"}, "Days": {"Mon"}})
		request.Header.Set("Accept", test.accept)
		if test.mode != "" {
			request.Header.Set("Sec-Fetch-Mode", test.mode)
		}
		answer := serve(h.handler, request)
		if got := strings.HasPrefix(answer.Header().Get("Content-Type"), "text/html"); got != test.page || answer.Code != http.StatusOK {
			t.Errorf("%s: %d %s, want a page: %v", name, answer.Code, answer.Header().Get("Content-Type"), test.page)
		}
	}
}

// The link of a form whose workflow was switched off opens a page. A program
// still gets the problem document it got before.
func TestAnAddressNothingAnswersShowsAPageToAPerson(t *testing.T) {
	h := newHarness(t)
	address := "/webhook/" + strings.Repeat("0", 32)
	page := serve(h.handler, asBrowser(http.MethodGet, address, "en", nil))
	if page.Code != http.StatusNotFound || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("answer = %d %s, want a 404 page", page.Code, page.Header().Get("Content-Type"))
	}
	assertShows(t, page.Body.String(), "Nothing here right now", "switched off")
	assertSandboxed(t, page)
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodGet, address, nil),
		asBrowser(http.MethodPost, address, "en", url.Values{"a": {"b"}}),
	} {
		if data := serve(h.handler, request); data.Code != http.StatusNotFound || data.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s = %d %s, want the problem document", request.Method, data.Code, data.Header().Get("Content-Type"))
		}
	}
}

// Approving is the filled button and comes first; declining is the quiet one.
func TestTheApprovalButtonsAreNotAlike(t *testing.T) {
	page := string(webhook.RenderSendAndWaitApproval(webhook.SendAndWaitPage{Message: "Ship it?", Disapprove: true}, ""))
	approve, decline := strings.Index(page, `<button type="submit">Approve</button>`), strings.Index(page, `<button type="submit" class="quiet">Disapprove</button>`)
	if approve < 0 || decline < 0 || approve > decline {
		t.Errorf("approve at %d, decline at %d:\n%s", approve, decline, page)
	}
}
