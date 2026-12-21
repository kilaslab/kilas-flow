package webhook_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// customFormWaits is one waiting run's custom-form page: it serves the page
// and records the one resume it takes, spending the wait as storage does.
type customFormWaits struct {
	mu      sync.Mutex
	wait    repository.Wait
	resumed []workflow.NodeOutput
}

func newCustomFormWaits(t *testing.T, form webhook.Form) *customFormWaits {
	t.Helper()
	page, err := json.Marshal(webhook.FormPage{Form: form, SendAndWait: &webhook.SendAndWaitPage{ResponseType: webhook.SendAndWaitCustomForm}})
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := json.Marshal(map[string]any{"version": 1, "suspendNode": "gmail", "page": json.RawMessage(page)})
	if err != nil {
		t.Fatal(err)
	}
	return &customFormWaits{wait: repository.Wait{
		ExecutionID: "exec-1", NodeID: "gmail", Mode: engine.WaitModeForm, Checkpoint: checkpoint,
		ExpiresAt: time.Now().Add(time.Hour),
	}}
}

func (waits *customFormWaits) WaitInfo(_ context.Context, _, token string) (repository.Wait, error) {
	if token != "tok" {
		return repository.Wait{}, repository.ErrWaitNotFound
	}
	waits.mu.Lock()
	defer waits.mu.Unlock()
	return waits.wait, nil
}

func (waits *customFormWaits) ResumeItems(_ context.Context, _, _ string, output workflow.NodeOutput, _ bool) (repository.Wait, execution.Record, error) {
	waits.mu.Lock()
	defer waits.mu.Unlock()
	if waits.wait.ConsumedAt != nil {
		return repository.Wait{}, execution.Record{}, repository.ErrWaitConsumed
	}
	now := time.Now()
	waits.wait.ConsumedAt = &now
	waits.resumed = append(waits.resumed, output)
	return waits.wait, execution.Record{}, nil
}

func (waits *customFormWaits) ResumePassthrough(context.Context, string, string, bool) (repository.Wait, execution.Record, error) {
	return repository.Wait{}, execution.Record{}, repository.ErrWaitConsumed
}

func (waits *customFormWaits) ExecutionState(context.Context, repository.TenantScope, string) (execution.Status, bool, error) {
	return execution.StatusRunning, false, nil
}

func (waits *customFormWaits) ActiveWait(context.Context, repository.TenantScope, string) (repository.Wait, error) {
	return repository.Wait{}, repository.ErrWaitNotFound
}

func customFormRequest(t *testing.T, pages *webhook.FormWaiting, method string, form url.Values, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	var request *http.Request
	if form != nil {
		request = httptest.NewRequest(method, engine.FormWaitingPath("tok"), strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		request = httptest.NewRequest(method, engine.FormWaitingPath("tok"), nil)
	}
	for key, values := range header {
		request.Header[key] = values
	}
	recorder := httptest.NewRecorder()
	pages.ServeHTTP(recorder, request)
	return recorder
}

// A custom form's page is the hosted form with the author's fields; opening
// it records nothing, however often and by whom; a submission missing a
// required field is refused and leaves the wait open; the answer resumes the
// run once with n8n's shape, and the spent page takes no second answer.
func TestASendAndWaitCustomFormPageRecordsOnlyItsSubmission(t *testing.T) {
	waits := newCustomFormWaits(t, webhook.Form{Title: "Order 7", Fields: []webhook.FormField{
		{Label: "Name", Kind: "text", Required: true},
		{Label: "Quantity", Kind: "number"},
		{Label: "Colour", Kind: "radio", Options: []string{"red", "blue"}},
		{Label: "Extras", Kind: "checkbox", Options: []string{"gift", "rush"}},
		{Label: "Secret", Kind: "hiddenField", Value: "pinned"},
	}})
	pages := webhook.NewFormWaiting(waits, webhook.Limits{})

	scanner := http.Header{"User-Agent": {"Mozilla/5.0 (compatible; SafeLinks scanner)"}}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		shown := customFormRequest(t, pages, method, nil, scanner)
		if shown.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", method, shown.Code, shown.Body)
		}
		if method == http.MethodGet {
			body := shown.Body.String()
			for _, want := range []string{`<input type="text" id="Name" name="Name" required>`, `<input type="number" id="Quantity"`,
				`type="radio" id="Colour-0" name="Colour" value="red"`, `type="checkbox" id="Extras-1" name="Extras" value="rush"`,
				`<input type="hidden" name="Secret" value="pinned">`} {
				if !strings.Contains(body, want) {
					t.Errorf("page is missing %q:\n%s", want, body)
				}
			}
		}
	}
	if len(waits.resumed) != 0 {
		t.Fatalf("opening the page resumed the run: %#v", waits.resumed)
	}

	if refused := customFormRequest(t, pages, http.MethodPost, url.Values{"Quantity": {"2"}}, nil); refused.Code != http.StatusBadRequest ||
		!strings.Contains(refused.Body.String(), "Name") {
		t.Fatalf("a submission without the required field = %d %s, want refused by name", refused.Code, refused.Body)
	}
	if len(waits.resumed) != 0 {
		t.Fatalf("a refused submission resumed the run: %#v", waits.resumed)
	}

	recorded := customFormRequest(t, pages, http.MethodPost, url.Values{
		"Name": {"  Ada  "}, "Quantity": {"2.5"}, "Colour": {"blue"}, "Extras": {"gift"}, "Secret": {"forged"},
		"respondedAt": {"1999"}, "Unasked": {"x"},
	}, nil)
	if recorded.Code != http.StatusOK || !strings.Contains(recorded.Body.String(), "Your response has been recorded") {
		t.Fatalf("answer = %d %s", recorded.Code, recorded.Body)
	}
	if len(waits.resumed) != 1 || len(waits.resumed[0]) != 1 || len(waits.resumed[0][0]) != 1 {
		t.Fatalf("resumed = %#v, want one item", waits.resumed)
	}
	data, _ := waits.resumed[0][0][0].JSON["data"].(map[string]any)
	respondedAt, _ := data["respondedAt"].(string)
	if _, err := time.Parse(time.RFC3339, respondedAt); err != nil {
		t.Errorf("respondedAt = %#v, want the server's own time", data["respondedAt"])
	}
	delete(data, "respondedAt")
	want := map[string]any{"Name": "Ada", "Quantity": 2.5, "Colour": "blue", "Extras": []any{"gift"}, "Secret": "pinned"}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("data = %#v, want %#v", data, want)
	}

	if again := customFormRequest(t, pages, http.MethodPost, url.Values{"Name": {"Eve"}}, nil); again.Code != http.StatusConflict {
		t.Errorf("second answer = %d %s, want 409", again.Code, again.Body)
	}
	if spent := customFormRequest(t, pages, http.MethodGet, nil, nil); spent.Code != http.StatusConflict || strings.Contains(spent.Body.String(), "<form") {
		t.Errorf("spent page = %d %s, want already answered with nothing to fill in", spent.Code, spent.Body)
	}
	if len(waits.resumed) != 1 {
		t.Errorf("resumed %d times, want once", len(waits.resumed))
	}
}

// The answer holds one key per declared field, under its custom name when it
// has one, null for what was not sent, and nothing for a block of HTML.
func TestSendAndWaitFormDataIsN8NsShape(t *testing.T) {
	form := webhook.Form{Fields: []webhook.FormField{
		{Label: "Your email", Name: "email", Kind: "email"},
		{Label: "Count", Kind: "number"},
		{Label: "Intro", Kind: "html", HTML: "<p>Hi</p>"},
		{Label: "Tags", Kind: "dropdown", Multiple: true},
		{Label: "One", Kind: "dropdown"},
		{Label: "Pick", Kind: "radio"},
		{Label: "Notes", Kind: "textarea"},
	}}
	data := webhook.SendAndWaitFormData(form, map[string]any{
		"Your email": " a@example.com ", "Count": "", "Tags": "x", "One": "y", "Pick": []any{"p", "q"}, "Notes": "  keep  ",
	})
	want := map[string]any{"email": "a@example.com", "Count": nil, "Tags": []any{"x"}, "One": "y", "Pick": "p", "Notes": "  keep  "}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("data = %#v, want %#v", data, want)
	}
	if empty := webhook.SendAndWaitFormData(form, map[string]any{}); empty["email"] != nil || len(empty) != 6 {
		t.Errorf("empty submission = %#v, want every field null", empty)
	}
}

func TestUnrenderedFormFieldsNamesOnlyTheFieldsTheFormCannotDraw(t *testing.T) {
	fields := webhook.FormFieldsFromRows([]any{
		map[string]any{"fieldLabel": "A"},
		map[string]any{"fieldLabel": "B", "fieldType": "time"},
		map[string]any{"fieldLabel": "C", "fieldType": "radio"},
	})
	if got := webhook.UnrenderedFormFields(fields); !reflect.DeepEqual(got, []string{"B (time)"}) {
		t.Errorf("UnrenderedFormFields() = %#v", got)
	}
}
