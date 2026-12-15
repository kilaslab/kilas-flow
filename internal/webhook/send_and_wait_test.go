package webhook_test

import (
	"encoding/json"
	"strings"
	"testing"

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
