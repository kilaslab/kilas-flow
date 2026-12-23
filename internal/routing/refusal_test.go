package routing

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The editor shows a refused call as the service's own sentence and folds the
// request under it (web/src/lib/workflow-editor/execution.ts, describeError).
// It reads this shape to tell the two apart, so the shape is pinned here with
// the texts its own test reads. Change one and change the other.
func TestRefusedCallKeepsTheShapeTheEditorReads(t *testing.T) {
	attempt := Request{Method: "post", BaseURL: "https://api.test", URL: "/v1/messages"}
	parameters := map[string]any{"resource": "conversation", "operation": "sendMessage"}
	for _, tc := range []struct{ node, body, want string }{
		{"Send", `{"error":{"message":"This is a trial: nothing is sent."}}`, `node "Send": POST /v1/messages returned 409 (resource conversation, operation sendMessage): This is a trial: nothing is sent.`},
		{`Say "hi"`, `{"message":"Closed"}`, `node "Say \"hi\"": POST /v1/messages returned 409 (resource conversation, operation sendMessage): Closed`},
		{"Save", `{"error":{"code":"VALIDATION","message":"Invalid row","details":{"tanggal":"must be a date","umur":["too small","not whole"]}}}`, `node "Save": POST /v1/messages returned 409 (resource conversation, operation sendMessage): Invalid row (tanggal: must be a date; umur: too small, not whole)`},
		{"Save", `{"message":"Invalid row","errors":[{"column":"email","message":"already used"},{"path":["body","age"],"msg":"required"},"and more"]}`, `node "Save": POST /v1/messages returned 409 (resource conversation, operation sendMessage): Invalid row (email: already used; body, age: required; and more)`},
		{"Save", `{"error":{"message":"No","details":{"nested":{"deep":1},"empty":""}}}`, `node "Save": POST /v1/messages returned 409 (resource conversation, operation sendMessage): No`},
		{"Save", `{"details":"Only this"}`, `node "Save": POST /v1/messages returned 409 (resource conversation, operation sendMessage): Only this`},
		{"Send", `oops`, `node "Send": POST /v1/messages returned 409 (resource conversation, operation sendMessage)`},
	} {
		if got := refusedCall(workflow.IRNode{Name: tc.node}, attempt, 409, parameters, []byte(tc.body)).Error(); got != tc.want {
			t.Errorf("refusedCall() =\n%s\nwant\n%s", got, tc.want)
		}
	}
}
