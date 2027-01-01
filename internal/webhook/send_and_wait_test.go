package webhook_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// The approval page shows the question again and the buttons the link asks
// for, with every author value escaped: the subject and message are usually
// expressions over data that came from outside.
func TestASendAndWaitApprovalPageEscapesAndShowsTheChosenButton(t *testing.T) {
	page := webhook.SendAndWaitPage{ResponseType: webhook.SendAndWaitApproval, Title: "Order <7>",
		Message: "From <script>x</script>\nTotal 40", ApproveLabel: "Yes \"now\"", DisapproveLabel: "No", Disapprove: true}

	all := string(webhook.RenderSendAndWaitApproval(page, ""))
	for _, expected := range []string{"<h1>Order &lt;7&gt;</h1>", "From &lt;script&gt;x&lt;/script&gt;\nTotal 40",
		`value="false"`, `value="true"`, ">Yes &#34;now&#34;</button>", ">No</button>"} {
		if !strings.Contains(all, expected) {
			t.Errorf("page is missing %q:\n%s", expected, all)
		}
	}
	if strings.Contains(all, "<script>") || strings.Contains(all, "sent automatically") {
		t.Errorf("page carries unescaped text or an attribution it was not asked for:\n%s", all)
	}
	if approve := string(webhook.RenderSendAndWaitApproval(page, "true")); strings.Contains(approve, `value="false"`) {
		t.Errorf("approve link page offers disapprove:\n%s", approve)
	}
	if disapprove := string(webhook.RenderSendAndWaitApproval(page, "false")); strings.Contains(disapprove, `value="true"`) {
		t.Errorf("disapprove link page offers approve:\n%s", disapprove)
	}
	// Approve only: a link asking for a disapproval still gets only approve.
	page.Disapprove = false
	if single := string(webhook.RenderSendAndWaitApproval(page, "false")); strings.Contains(single, `value="false"`) || !strings.Contains(single, `value="true"`) {
		t.Errorf("approve-only page = %s", single)
	}
}

func TestOnlyFormPagesAreFollowedByForms(t *testing.T) {
	encode := func(page webhook.FormPage) json.RawMessage {
		raw, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if !webhook.FollowedByForms(encode(webhook.FormPage{Form: webhook.Form{Title: "Next"}})) {
		t.Error("a form page is not followed")
	}
	if !webhook.FollowedByForms(encode(webhook.FormPage{Ending: &webhook.FormEnding{RespondWith: webhook.FormEndingText}})) {
		t.Error("a form ending is not followed")
	}
	if webhook.FollowedByForms(encode(webhook.FormPage{SendAndWait: &webhook.SendAndWaitPage{ResponseType: webhook.SendAndWaitFreeText}})) {
		t.Error("a send-and-wait page is followed")
	}
	if webhook.FollowedByForms(json.RawMessage(`not json`)) {
		t.Error("an unreadable page is followed")
	}
}

// approvalPage serves one waiting approval page.
func approvalPage(t *testing.T, page webhook.SendAndWaitPage) (*customFormWaits, *webhook.FormWaiting) {
	t.Helper()
	page.ResponseType = webhook.SendAndWaitApproval
	encoded, err := json.Marshal(webhook.FormPage{SendAndWait: &page})
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := json.Marshal(map[string]any{"version": 1, "suspendNode": "agent", "page": json.RawMessage(encoded)})
	if err != nil {
		t.Fatal(err)
	}
	waits := &customFormWaits{wait: repository.Wait{
		ExecutionID: "exec-1", NodeID: "agent", Mode: engine.WaitModeForm, Checkpoint: checkpoint, ExpiresAt: time.Now().Add(time.Hour),
	}}
	return waits, webhook.NewFormWaiting(waits, webhook.Limits{})
}

// A page that asks for a reason offers it beside the refusal, and only a
// refusal records one: a page that did not ask keeps none, whatever is posted.
func TestARefusalCarriesItsReasonWhenThePageAsksForOne(t *testing.T) {
	long := strings.Repeat("é", 2500)
	for name, test := range map[string]struct {
		asks     bool
		approved string
		note     string
		want     any
	}{
		"a reason":               {asks: true, approved: "false", note: "  Too much. <b>Ask me first</b> ", want: "Too much. <b>Ask me first</b>"},
		"no reason":              {asks: true, approved: "false", note: "  "},
		"an approval":            {asks: true, approved: "true", note: "fine"},
		"a page that asked none": {approved: "false", note: "smuggled"},
		"a very long one":        {asks: true, approved: "false", note: long, want: strings.Repeat("é", 2000)},
	} {
		t.Run(name, func(t *testing.T) {
			waits, pages := approvalPage(t, webhook.SendAndWaitPage{Title: "Refund?", Disapprove: true, AskReason: test.asks})
			shown := customFormRequest(t, pages, http.MethodGet, nil, nil).Body.String()
			if got := strings.Count(shown, "<textarea"); (got == 1) != test.asks {
				t.Errorf("the page shows %d reason boxes, asks = %v", got, test.asks)
			}
			if test.asks && (!strings.Contains(shown, `name="note" form="refusal"`) ||
				!strings.Contains(shown, "id=\"refusal\">\n<input type=\"hidden\" name=\"approved\" value=\"false\">")) {
				t.Errorf("the reason box does not belong to the refusal: %s", shown)
			}
			answered := customFormRequest(t, pages, http.MethodPost, url.Values{"approved": {test.approved}, "note": {test.note}}, nil)
			if answered.Code != http.StatusOK || len(waits.resumed) != 1 {
				t.Fatalf("answer = %d, resumed %d times", answered.Code, len(waits.resumed))
			}
			data, _ := waits.resumed[0][0][0].JSON["data"].(map[string]any)
			if data["approved"] != (test.approved == "true") {
				t.Errorf("approved = %v", data["approved"])
			}
			if data["note"] != test.want {
				t.Errorf("note = %v, want %v", data["note"], test.want)
			}
		})
	}
}

// Nobody answered a message whose run was stopped, so the page doesn't say that somebody did.
func TestAnApprovalOfARunThatWasStoppedSaysSo(t *testing.T) {
	const want = "The workflow that sent this message was stopped. No response is needed."
	waits, pages := approvalPage(t, webhook.SendAndWaitPage{Title: "Refund?"})
	// Stopped between the page and the press of its button.
	waits.resumeErr = repository.ErrWaitCancelled
	if answer := customFormRequest(t, pages, http.MethodPost, url.Values{"approved": {"true"}}, nil); answer.Code != http.StatusGone || !strings.Contains(answer.Body.String(), want) {
		t.Errorf("an answer = %d %s", answer.Code, answer.Body)
	}
	now := time.Now()
	waits.wait.ConsumedAt, waits.wait.Outcome = &now, repository.WaitOutcomeCancelled
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if answer := customFormRequest(t, pages, method, nil, nil); answer.Code != http.StatusGone || !strings.Contains(answer.Body.String(), want) {
			t.Errorf("%s = %d %s", method, answer.Code, answer.Body)
		}
	}
}
