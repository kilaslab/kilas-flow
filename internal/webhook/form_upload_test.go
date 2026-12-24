package webhook_test

// Files sent with a hosted form, from a page of the trigger or of a run that
// waits. As for an endpoint: the workflow gets files, no contents are ever in
// the database, and what is turned away leaves nothing behind.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// uploadForms is a site whose hosted forms take files, with a worker running.
type uploadForms struct {
	endpointSite
	pages *webhook.FormWaiting
}

func (site endpointSite) forms(t *testing.T) uploadForms {
	t.Helper()
	pages := newFormSite(t, site.harness).pages
	return uploadForms{endpointSite: site, pages: pages.WithUploads(site.boundary)}
}

func eachUploadForms(t *testing.T, check func(t *testing.T, site uploadForms)) {
	eachEndpointSite(t, func(t *testing.T, site endpointSite) { check(t, site.forms(t)) })
}

// post sends a form as a browser does.
func (site uploadForms) post(address string, parts ...formPart) *httptest.ResponseRecorder {
	request := formRequest(address, parts...)
	request.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	return site.serve(request)
}

func (site uploadForms) serve(request *http.Request) *httptest.ResponseRecorder {
	if strings.HasPrefix(request.URL.Path, engine.FormWaitingPrefix+"/") {
		return serve(site.pages, request)
	}
	return serve(site.boundary, request)
}

func (site uploadForms) open(t *testing.T, address string) string {
	t.Helper()
	page := site.serve(asBrowser(http.MethodGet, address, "en", nil))
	if page.Code != http.StatusOK {
		t.Fatalf("the page = %d %s", page.Code, page.Body)
	}
	return page.Body.String()
}

func formOf(path string, fields []any, pages ...workflow.Node) workflow.Document {
	document := webhookDocument("Apply", map[string]any{
		"path": path, "formTitle": "Apply", "formFields": map[string]any{"values": fields},
	}, pages...)
	document.Nodes[0].Type = nodes.FormTriggerNodeType
	return document
}

func fileField(label string, more map[string]any) map[string]any {
	field := map[string]any{"fieldLabel": label, "fieldType": nodes.FormFieldUpload}
	maps.Copy(field, more)
	return field
}

func uploadPage(fields ...any) workflow.Node {
	return workflow.Node{ID: "page", Name: "Page", Type: nodes.FormNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"operation": "page", "formFields": map[string]any{"values": fields}}}
}

// item is what a node handed on, and the contents of its files.
func (site uploadForms) item(t *testing.T, executionID, nodeID string) (workflow.Item, map[string]string) {
	t.Helper()
	record := waitForStatus(t, site.harness, executionID, execution.StatusSucceeded)
	for _, run := range record.NodeRuns {
		var ports [][]workflow.Item
		if run.NodeID != nodeID || json.Unmarshal(run.Output, &ports) != nil || len(ports) == 0 || len(ports[0]) != 1 {
			continue
		}
		contents := map[string]string{}
		for property, reference := range ports[0][0].Binary {
			contents[property] = readStored(t, site.files, binary.Scope{TenantID: site.tenant.ID, ExecutionID: executionID}, reference.ID)
		}
		return ports[0][0], contents
	}
	t.Fatalf("%s handed on no item: %s", nodeID, record.Error)
	return workflow.Item{}, nil
}

func readStored(t *testing.T, files binary.Store, scope binary.Scope, id string) string {
	t.Helper()
	body, _, err := files.Get(scope, id)
	if err != nil {
		t.Fatalf("read %s: %v", id, err)
	}
	defer func() { _ = body.Close() }()
	var text strings.Builder
	if _, err := io.Copy(&text, body); err != nil {
		t.Fatal(err)
	}
	return text.String()
}

func TestTheFilesOfAFormReachTheWorkflow(t *testing.T) {
	eachUploadForms(t, func(t *testing.T, site uploadForms) {
		address := site.url(t, site.activate(t, formOf("apply", []any{
			map[string]any{"fieldLabel": "Name"},
			fileField("Your CV", map[string]any{"requiredField": true, "acceptFileTypes": ".pdf, image/*"}),
			map[string]any{"fieldLabel": "Old", "fieldType": nodes.FormFieldFile},
		}, uploadPage(fileField("Photos", map[string]any{"multipleFiles": true}), fileField("Nothing", nil)))))
		if page := site.open(t, address); !strings.Contains(page, `accept=".pdf, image/*"`) || !strings.Contains(page, "Up to 4 KB.") {
			t.Errorf("the page does not say what it takes: %s", page)
		}

		cv := formPart{"Your CV", "invoice.txt", "text/plain", uploadedText}
		second := next(t, site.post(address, formPart{field: "Name", contents: "Ada"}, cv,
			formPart{"Old", "old.txt", "text/plain", "old"}, formPart{"Extra", "extra.txt", "text/plain", "extra"}))
		id := site.lastExecution(t)
		site.databaseIsClean(t, "waiting")
		if page := site.open(t, second); !strings.Contains(page, " multiple>") || !strings.Contains(page, "Up to 4 KB for each file.") {
			t.Errorf("the second page does not say what it takes: %s", page)
		}
		if done := site.post(second, formPart{"Photos", "a.png", "image/png", "\x89a"}, formPart{"Photos", "b.png", "image/png", uploadedText}, formPart{field: "Nothing"}); done.Code != http.StatusOK {
			t.Fatalf("the second page = %d %s", done.Code, done.Body)
		}

		first, contents := site.item(t, id, "trigger")
		if !maps.Equal(contents, map[string]string{"Your_CV": uploadedText}) {
			t.Errorf("the first page's files = %q", contents)
		}
		delete(first.JSON, "submittedAt")
		if got, want := asJSON(first.JSON), asJSON(map[string]any{
			"Name": "Ada", "formMode": "production",
			"Your CV": map[string]any{"fileName": "invoice.txt", "mimeType": "text/plain", "fileSize": len(uploadedText), "binaryKey": "Your_CV"},
			"Old":     map[string]any{"fileName": "old.txt", "mimeType": "text/plain", "fileSize": 3, "data": "b2xk"},
			"Extra":   map[string]any{"fileName": "extra.txt", "mimeType": "text/plain", "fileSize": 5, "data": "ZXh0cmE="},
		}); got != want {
			t.Errorf("the first page is\n%s\nwant\n%s", got, want)
		}
		later, contents := site.item(t, id, "page")
		if !maps.Equal(contents, map[string]string{"Photos_0": "\x89a", "Photos_1": uploadedText}) {
			t.Errorf("the second page's files = %q", contents)
		}
		if photos, _ := later.JSON["Photos"].([]any); len(photos) != 2 || later.JSON["Nothing"] != nil {
			t.Errorf("the second page = %v", later.JSON)
		}
		site.databaseIsClean(t, "finished")
		site.apiIsClean(t, "finished", id)
		if stored := site.storedFiles(t); len(stored) != 3 {
			t.Errorf("binary storage holds %v, want three files and no mark", stored)
		}

		// A retry has files of its own, and starts over at the first page.
		answer := site.api.Post("/executions/"+id+"/retry", map[string]any{})
		var created struct{ ID string }
		if answer.Code != http.StatusCreated || json.Unmarshal(answer.Body.Bytes(), &created) != nil {
			t.Fatalf("retry = %d %s", answer.Code, answer.Body)
		}
		site.deleteRun(t, id)
		waitForStatus(t, site.harness, created.ID, execution.StatusWaiting)
		if stored := site.storedFiles(t); len(stored) != 1 || !strings.Contains(stored[0], created.ID) {
			t.Errorf("after the first run was deleted storage holds %v, want the retry's file", stored)
		}
	})
}

// What a page sends back to be completed, or refuses, was never received.
func TestARefusedFormLeavesNoFile(t *testing.T) {
	eachUploadForms(t, func(t *testing.T, site uploadForms) {
		fields := []any{fileField("CV", map[string]any{"requiredField": true}), map[string]any{"fieldLabel": "Name", "requiredField": true}}
		trigger := site.url(t, site.activate(t, formOf("refused", fields)))
		waiting := site.url(t, site.activate(t, formOf("refused-later", []any{map[string]any{"fieldLabel": "Email"}}, uploadPage(fields...))))
		later := next(t, site.post(waiting, formPart{field: "Email", contents: "ada@example.com"}))
		small, name := formPart{"CV", "cv.txt", "text/plain", "cv"}, formPart{field: "Name", contents: "Ada"}
		many := []formPart{name}
		for range webhook.MaxUploadFiles + 1 {
			many = append(many, small)
		}
		named := []formPart{small, name}
		for range 3 {
			named = append(named, formPart{"Else", strings.Repeat("n", 40<<10), "text/plain", "x"})
		}

		for page, address := range map[string]string{"the first page": trigger, "a later page": later} {
			for what, test := range map[string]struct {
				parts  []formPart
				status int
				says   string
			}{
				"a missing answer":       {[]formPart{small}, http.StatusBadRequest, "Choose the file again."},
				"no file":                {[]formPart{name, {field: "CV"}}, http.StatusBadRequest, "Choose a file."},
				"text instead of a file": {[]formPart{name, {field: "CV", contents: `{"binaryKey":"CV"}`}}, http.StatusBadRequest, "Choose a file."},
				"a file that is large":   {[]formPart{name, {"CV", "cv.txt", "", strings.Repeat("x", 5<<10)}}, http.StatusRequestEntityTooLarge, "One of the files is larger than this form accepts."},
				"text that is large":     {[]formPart{small, {field: "Name", contents: strings.Repeat("x", 1<<20+1)}}, http.StatusRequestEntityTooLarge, "larger than this form accepts."},
				"names that are large":   {named, http.StatusRequestEntityTooLarge, "larger than this form accepts."},
				"too many files":         {many, http.StatusBadRequest, "could not be read."},
			} {
				answer := site.post(address, test.parts...)
				if answer.Code != test.status || !strings.Contains(answer.Body.String(), test.says) {
					t.Errorf("%s with %s = %d, want %d saying %q: %s", page, what, answer.Code, test.status, test.says, answer.Body)
				}
				if left := site.storedFiles(t); len(left) != 0 {
					t.Errorf("%s with %s leaves %v", page, what, left)
				}
			}
			// A program that names a file it did not send.
			forged := httptest.NewRequest(http.MethodPost, address, strings.NewReader(`{"Name":"Ada","CV":{"binaryKey":"CV","fileName":"x"},"$files":[{"id":"bin_1","property":"CV"}]}`))
			forged.Header.Set("Content-Type", "application/json")
			if answer := site.serve(forged); answer.Code != http.StatusBadRequest {
				t.Errorf("%s with a file nobody sent = %d %s", page, answer.Code, answer.Body)
			}
		}
		if runs := site.queuedCount(); runs != 1 {
			t.Errorf("%d runs, want only the one that waits", runs)
		}
		// The page still takes the completed answers.
		if done := site.post(later, name, small); done.Code != http.StatusOK {
			t.Errorf("the completed page = %d %s", done.Code, done.Body)
		}
	})
}

// Only the server says which files a run has: the answers of a form are the
// item itself, and one of them can be called anything.
func TestAFormCannotNameItsRunsFiles(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20).forms(t)
	address := site.url(t, site.activate(t, formOf("forged", []any{map[string]any{"fieldLabel": "Name"}, fileField("CV", nil)})))
	forged := httptest.NewRequest(http.MethodPost, address, strings.NewReader(`{"Name":"Ada","$files":[{"id":"bin_1","property":"CV"}]}`))
	forged.Header.Set("Content-Type", "application/json")
	if answer := site.serve(forged); answer.Code != http.StatusOK {
		t.Fatalf("answer = %d %s", answer.Code, answer.Body)
	}
	item, contents := site.item(t, site.lastExecution(t), "trigger")
	if _, named := item.JSON["$files"]; named || len(contents) != 0 || item.JSON["Name"] != "Ada" {
		t.Errorf("the item = %v with files %v", item.JSON, contents)
	}
}

func TestAFormWithFilesSentTwiceStartsOneRun(t *testing.T) {
	eachUploadForms(t, func(t *testing.T, site uploadForms) {
		address := site.url(t, site.activate(t, formOf("twice", []any{fileField("CV", nil)}, uploadPage(fileField("Photo", nil)))))
		key := sendKeyPattern.FindStringSubmatch(site.open(t, address))[1]
		send := func(contents string) string {
			return next(t, site.post(address, formPart{field: sendKeyField, contents: key}, formPart{"CV", "cv.txt", "text/plain", contents}))
		}
		pages := make([]string, 8)
		var presses sync.WaitGroup
		for press := range pages {
			presses.Go(func() { pages[press] = send("one") })
		}
		presses.Wait()
		if site.queuedCount() != 1 || slices.ContainsFunc(pages, func(page string) bool { return page != pages[0] }) {
			t.Fatalf("eight presses started %d runs and lead to %v", site.queuedCount(), pages)
		}
		if stored := site.storedFiles(t); len(stored) != 1 {
			t.Errorf("eight presses left %v", stored)
		}
		// Another file of the same name and size is another submission.
		if other := send("two"); other == pages[0] || site.queuedCount() != 2 {
			t.Errorf("a corrected file led to %s with %d runs", other, site.queuedCount())
		}

		// The later page is its run's own, and one answer spends it.
		for range 8 {
			presses.Go(func() {
				if answer := site.post(pages[0], formPart{"Photo", "p.png", "image/png", "photo"}); answer.Code != http.StatusOK && answer.Code != http.StatusSeeOther {
					t.Errorf("a press on the later page = %d %s", answer.Code, answer.Body)
				}
			})
		}
		presses.Wait()
		if stored := site.storedFiles(t); len(stored) != 3 {
			t.Errorf("storage holds %v, want two first files and one of the later page", stored)
		}
	})
}

// The server that took the submission is gone before it queued the run. Its
// files went with it, so whoever sends the form again brings the run its own.
func TestAFormWithFilesIsOneAcrossACrash(t *testing.T) {
	eachUploadForms(t, func(t *testing.T, site uploadForms) {
		address := site.url(t, site.activate(t, formOf("crash", []any{fileField("CV", nil)})))
		key := sendKeyPattern.FindStringSubmatch(site.open(t, address))[1]
		send := func() *httptest.ResponseRecorder {
			return site.post(address, formPart{field: sendKeyField, contents: key}, formPart{"CV", "cv.txt", "text/plain", "one"})
		}
		site.runner.fails = errors.New("the server is gone")
		if lost := send(); lost.Code < http.StatusInternalServerError {
			t.Fatalf("a submission that was not queued = %d %s", lost.Code, lost.Body)
		}
		if runs := countRows(t, site.harness, "executions"); runs != 0 {
			t.Fatalf("%d runs before anything was queued", runs)
		}
		var presses sync.WaitGroup
		for press := range 6 {
			presses.Go(func() {
				if answer := send(); answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), "Form submitted") {
					t.Errorf("press %d = %d %s", press, answer.Code, answer.Body)
				}
			})
		}
		presses.Wait()
		if runs := countRows(t, site.harness, "executions"); runs != 1 {
			t.Fatalf("six presses after a crash started %d runs, want 1", runs)
		}
		if _, contents := site.item(t, site.lastExecution(t), "trigger"); !maps.Equal(contents, map[string]string{"CV": "one"}) {
			t.Errorf("the run's files = %q", contents)
		}
	})
}

// stuckClaims is a store whose claims cannot be taken over.
type stuckClaims struct{ *repository.GORMWorkflowStore }

func (stuckClaims) TakeOverDelivery(context.Context, string, string, string, string, string) (bool, error) {
	return false, errors.New("the database is locked")
}

// Nobody is thanked for a submission that no run has. The first try's file stays,
// marked for the sweep, because its run may have been queued after all.
func TestAFormThatCannotBeTakenIsNotThankedFor(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20).forms(t)
	address := site.url(t, site.activate(t, formOf("stuck", []any{fileField("CV", nil)})))
	key := sendKeyPattern.FindStringSubmatch(site.open(t, address))[1]
	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatal(err)
	}
	site.boundary = webhook.NewHandler(stuckClaims{site.workflows}, site.runner, site.credentials, site.broker, webhook.Limits{}).
		WithTriggers(triggers).WithBinaries(site.files)
	cv, sendKey := formPart{"CV", "cv.txt", "text/plain", "one"}, formPart{field: sendKeyField, contents: key}
	site.runner.fails = errors.New("the server is gone")
	site.post(address, sendKey, cv)
	if answer := site.post(address, sendKey, cv); answer.Code != http.StatusServiceUnavailable || answer.Header().Get("Retry-After") == "" ||
		!strings.Contains(answer.Body.String(), "Please try again in a moment.") {
		t.Errorf("the answer = %d %s", answer.Code, answer.Body)
	}
	if left := site.storedFiles(t); countRows(t, site.harness, "executions") != 0 || len(left) != 2 {
		t.Errorf("storage holds %v", left)
	}
}

// refusingWaits answers a resume with an error.
type refusingWaits struct {
	webhook.FormWaits
	err   error
	after bool
}

func (waits refusingWaits) ResumeItems(ctx context.Context, tenant, token string, output workflow.NodeOutput, embed bool) (repository.Wait, execution.Record, error) {
	if waits.after {
		if _, _, err := waits.FormWaits.ResumeItems(ctx, tenant, token, output, embed); err != nil {
			return repository.Wait{}, execution.Record{}, err
		}
	}
	return repository.Wait{}, execution.Record{}, waits.err
}

// Between a page being read and its run going on, the run may be stopped or its
// time may pass. Its files then go. When only the answer to that write was
// lost, the run may have them, and keeps them.
func TestTheFilesOfAPageGoWithItsAnswer(t *testing.T) {
	eachUploadForms(t, func(t *testing.T, site uploadForms) {
		address := site.url(t, site.activate(t, formOf("late", []any{map[string]any{"fieldLabel": "Name"}}, uploadPage(fileField("CV", nil)))))
		cv := formPart{"CV", "cv.txt", "text/plain", "cv"}
		for name, test := range map[string]struct {
			waits  refusingWaits
			status int
			kept   int
		}{
			"answered meanwhile": {refusingWaits{err: repository.ErrWaitConsumed}, http.StatusSeeOther, 0},
			"expired meanwhile":  {refusingWaits{err: engine.ErrWaitExpired}, http.StatusGone, 0},
			"deleted meanwhile":  {refusingWaits{err: repository.ErrWaitNotFound}, http.StatusNotFound, 0},
			"an answer lost":     {refusingWaits{err: errors.New("connection reset"), after: true}, http.StatusInternalServerError, 1},
		} {
			page := next(t, site.post(address, formPart{field: "Name", contents: name}))
			id := site.lastExecution(t)
			test.waits.FormWaits = site.runtime
			before := len(site.storedFiles(t))
			broken := webhook.NewFormWaiting(test.waits, webhook.Limits{}).WithUploads(site.boundary)
			if answer := serve(broken, formRequest(page, cv)); answer.Code != test.status {
				t.Errorf("%s = %d %s, want %d", name, answer.Code, answer.Body, test.status)
			}
			if kept := len(site.storedFiles(t)) - before; kept != test.kept {
				t.Errorf("%s leaves %d files, want %d: %v", name, kept, test.kept, site.storedFiles(t))
			}
			if test.kept == 1 {
				if _, contents := site.item(t, id, "page"); contents["CV"] != "cv" {
					t.Errorf("%s: the run has %q", name, contents)
				}
			}
		}
	})
}

// A program reads a refusal as data, somebody with a browser as a page in their
// language, and a server that stores nothing says so.
func TestAFormSaysWhyItTookNoFile(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{MaxUploadBytes: 2 << 20, MaxBodyBytes: 1 << 10}, 1<<20).forms(t)
	address := site.url(t, site.activate(t, formOf("sizes", []any{fileField("CV", nil)})))
	large := formPart{"CV", "cv.bin", "", strings.Repeat("x", 3<<20)}

	program := site.serve(formRequest(address, large))
	if program.Code != http.StatusRequestEntityTooLarge || !strings.Contains(program.Body.String(), `"detail"`) {
		t.Errorf("a program is told %d %s", program.Code, program.Body)
	}
	request := formRequest(address, large)
	request.Header.Set("Accept", "text/html,application/xhtml+xml")
	request.Header.Set("Accept-Language", "id-ID,id;q=0.9")
	page := site.serve(request)
	if page.Code != http.StatusRequestEntityTooLarge || !strings.Contains(page.Body.String(), "Isian ini lebih besar dari yang bisa diterima formulir.") {
		t.Errorf("a person is told %d %s", page.Code, page.Body)
	}
	// All of it was read: a browser that is cut off shows an error of its own.
	if rest, _ := request.Body.Read(make([]byte, 1)); rest != 0 {
		t.Error("the refused form was not read to its end")
	}

	site.boundary.WithBinaries(nil)
	if answer := site.post(address, formPart{"CV", "cv.txt", "", "cv"}); answer.Code != http.StatusUnsupportedMediaType || !strings.Contains(answer.Body.String(), "This form cannot take files at the moment.") {
		t.Errorf("without storage = %d %s", answer.Code, answer.Body)
	}
	site.nothingLeft(t, "refused", 0)
}

// The page of a sent message hands its files over with its answer, under the
// names the answer has.
func TestASendAndWaitFormTakesFiles(t *testing.T) {
	site := newUploadSite(t, webhook.Limits{}, 1<<20)
	waits := newCustomFormWaits(t, webhook.Form{Title: "Order 7", Fields: []webhook.FormField{
		{Label: "Signed copy", Name: "contract", Kind: nodes.FormFieldUpload, Required: true},
	}})
	waits.wait.TenantID, waits.wait.ExecutionID = "default", "exec_waiting"
	pages := webhook.NewFormWaiting(waits, webhook.Limits{}).WithUploads(site.boundary)
	address := engine.FormWaitingPath("tok")

	if answer := serve(pages, formRequest(address, formPart{field: "Signed copy"})); answer.Code != http.StatusBadRequest || !strings.Contains(answer.Body.String(), "Choose a file.") {
		t.Errorf("without the file = %d %s", answer.Code, answer.Body)
	}
	if answer := serve(pages, formRequest(address, formPart{"Signed copy", "c.pdf", "application/pdf", "%PDF"})); answer.Code != http.StatusOK {
		t.Fatalf("the answer = %d %s", answer.Code, answer.Body)
	}
	item := waits.resumed[0][0][0]
	data, _ := item.JSON["data"].(map[string]any)
	described, _ := data["contract"].(map[string]any)
	if described["binaryKey"] != "contract" || described["fileName"] != "c.pdf" {
		t.Errorf("the answer = %v", item.JSON)
	}
	if contents := readStored(t, site.files, binary.Scope{TenantID: "default", ExecutionID: "exec_waiting"}, item.Binary["contract"].ID); contents != "%PDF" {
		t.Errorf("the file = %q", contents)
	}
	if again := serve(pages, formRequest(address, formPart{"Signed copy", "c.pdf", "application/pdf", "%PDF"})); again.Code != http.StatusConflict {
		t.Errorf("a second answer = %d", again.Code)
	}
	if stored := site.storedFiles(t); len(stored) != 1 {
		t.Errorf("storage holds %v", stored)
	}
}
