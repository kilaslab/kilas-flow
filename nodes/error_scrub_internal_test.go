package nodes

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// cutSecret is a secret a vendor's error body might echo, such as a webhook
// token. The tests place it where the 500-byte cut would split it.
const cutSecret = "tok-ABCDEFGHIJKLMNOPQRSTUVWX"

func withholdingRequest() engine.Request {
	return engine.Request{ScrubSecrets: func(text string) string {
		return strings.ReplaceAll(text, cutSecret, "[withheld]")
	}}
}

// A chat-ops refusal is scrubbed before it is cut. Cut first, the secret's
// first part survives the cut, and the run's exact-match scrubbing, which
// sees only that part, never removes it.
func TestChatOpsStatusErrorScrubsBeforeTheCut(t *testing.T) {
	t.Parallel()

	ir := workflow.IRNode{Name: "Slack"}
	for _, pad := range []int{470, 480, 490, 499} {
		body := []byte(strings.Repeat("x", pad) + " " + cutSecret + " trailing words")
		err := (&chatAPI{vendor: "Slack"}).statusError(ir, withholdingRequest(), "chat.postMessage",
			&http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{}}, body)
		if err == nil {
			t.Fatalf("pad %d: statusError() = nil", pad)
		}
		if strings.Contains(err.Error(), cutSecret[:6]) {
			t.Errorf("pad %d: statusError() = %q, keeps part of the secret", pad, err)
		}
		if !strings.Contains(err.Error(), "answered 400 to chat.postMessage") {
			t.Errorf("pad %d: statusError() = %q, want the status and the action", pad, err)
		}
	}
	// A short explanation with the secret in it is still withheld whole.
	err := (&chatAPI{vendor: "Slack"}).statusError(ir, withholdingRequest(), "chat.postMessage",
		&http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{}}, []byte("bad token "+cutSecret))
	if err == nil || !strings.HasSuffix(err.Error(), "bad token [withheld]") {
		t.Errorf("statusError() = %v, want the explanation with the secret withheld", err)
	}
}
