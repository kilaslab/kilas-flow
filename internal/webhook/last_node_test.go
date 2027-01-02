package webhook_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A chat model below everything else on the canvas runs last, and it runs even
// when nothing reaches the node it serves. Its settings were then what the
// caller got: the provider's address and the credential's id.
func TestTheLastNodeIsNeverTheModelOfABranchNobodyTook(t *testing.T) {
	const provider = "http://models.internal:11434/v1"
	document := func(name, triggerType string, parameters map[string]any) workflow.Document {
		link := func(kind workflow.ConnectionKind, source, sourcePort, target, targetPort string) workflow.Connection {
			return workflow.Connection{ID: source + "-" + target, Kind: kind,
				Source: workflow.Endpoint{NodeID: source, Port: sourcePort}, Target: workflow.Endpoint{NodeID: target, Port: targetPort}}
		}
		// Below the branch nobody takes, so it is the last step that ran.
		reply := replyNode("hours", "We open at nine")
		reply.Position.Y = 300
		return workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, Name: name, Settings: map[string]any{},
			Nodes: []workflow.Node{
				{ID: "trigger", Name: "Trigger", Type: triggerType, TypeVersion: workflow.V(1), Parameters: parameters},
				reply,
				{ID: "never", Name: "Never", Type: nodes.FilterNodeType, TypeVersion: workflow.V(1),
					Parameters: map[string]any{"conditions": []any{map[string]any{"field": "absent", "operator": "equals", "value": "yes"}}}},
				{ID: "chain", Name: "Chain", Type: nodes.ChainNodeType, TypeVersion: workflow.V(1),
					Parameters: map[string]any{"promptType": "define", "text": "Say hello"}},
				{ID: "model", Name: "Model", Type: nodes.ChatModelNodeType, TypeVersion: workflow.V(1), Position: workflow.Position{Y: 900},
					Parameters: map[string]any{"model": "test-model", "baseUrl": provider}},
			},
			Connections: []workflow.Connection{
				link(workflow.ConnectionMain, "trigger", "main", "hours", "main"),
				link(workflow.ConnectionMain, "trigger", "main", "never", "main"),
				link(workflow.ConnectionMain, "never", "main", "chain", "main"),
				link(workflow.ConnectionLanguageModel, "model", "model", "chain", "model"),
			},
		}
	}
	check := func(t *testing.T, answer *httptest.ResponseRecorder) {
		t.Helper()
		if body := answer.Body.String(); answer.Code != http.StatusOK || !strings.Contains(body, "We open at nine") || strings.Contains(body, "$ai") || strings.Contains(body, provider) {
			t.Errorf("answered %d %s, want the reply and nothing of the model's settings", answer.Code, body)
		}
	}
	// The chain itself fails, and is told to go on: nothing but the model
	// succeeded, and neither its settings nor the caller's own request is an
	// answer.
	failing := document("Fails", nodes.WebhookNodeType, map[string]any{"httpMethod": http.MethodPost, "path": "fails", "responseMode": "lastNode"})
	failing.Nodes = append(failing.Nodes[:1:1], failing.Nodes[3:]...)
	failing.Nodes[1].Settings = map[string]any{"onError": "continueRegularOutput"}
	failing.Nodes[2].Parameters["baseUrl"] = "http://127.0.0.1:1/v1"
	failing.Connections = []workflow.Connection{failing.Connections[3], {ID: "trigger-chain", Kind: workflow.ConnectionMain,
		Source: workflow.Endpoint{NodeID: "trigger", Port: "main"}, Target: workflow.Endpoint{NodeID: "chain", Port: "main"}}}
	onEachDatabase(t, func(t *testing.T, h harness) {
		h, _ = fastHarness(t, h, engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
		for _, all := range []string{"firstEntryJson", "allEntries"} {
			check(t, h.deliver(t, h.activate(t, document("Hook "+all, nodes.WebhookNodeType, map[string]any{
				"httpMethod": http.MethodPost, "path": "hours-" + all, "responseMode": "lastNode", "responseData": all}))))
		}
		if answer := h.deliver(t, h.activate(t, failing)); answer.Code != http.StatusInternalServerError || !strings.Contains(answer.Body.String(), "No item to return was found") {
			t.Errorf("answered %d %s, want it to say that there is no item", answer.Code, answer.Body)
		}
	})
	t.Run("chat", func(t *testing.T) {
		site := newChatSite(t, nil, webhook.Limits{})
		check(t, site.serve(chatPost(site.url(t, site.activate(t, document("Chat", nodes.ChatTriggerNodeType, publicChat(nil, nil)))), helloMessage)))
	})
}

// A last step set to continue that failed on one item of several was passed over with all
// of them, so the caller got the data of the step before it.
func TestTheLastNodeAnswersWithTheItemsItDidNotFailOn(t *testing.T) {
	step := func(id, mode, code, onError string) workflow.Node {
		return workflow.Node{ID: id, Name: id, Type: nodes.JSCodeNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"mode": mode, "jsCode": code}, Settings: map[string]any{"onError": onError}}
	}
	three := step("rows", "runOnceForAllItems", "return [1, 2, 3].map((n) => ({ json: { n } }));", "stopWorkflow")
	const all = "throw new Error('password of db.internal');"
	const second = "if ($json.n === 2) " + all + " return { json: { saved: $json.n } };"
	h, _ := fastHarness(t, newHarness(t), engine.FastOptions{}, engine.InlineOptions{Concurrency: 2})
	for name, test := range map[string]struct{ code, onError, want string }{
		"one item, as an item":   {second, "continueRegularOutput", `[{"saved":1},{"error":"Error in workflow"},{"saved":3}]`},
		"one item, by the error": {second, "continueErrorOutput", `[{"saved":1},{"saved":3},{"error":"Error in workflow","n":2}]`},
		"every item":             {all, "continueRegularOutput", `[{"n":1},{"n":2},{"n":3}]`},
	} {
		answer := h.deliver(t, h.activate(t, webhookDocument(name, map[string]any{
			"path": "rows", "httpMethod": http.MethodPost, "responseMode": "lastNode", "responseData": "allEntries",
		}, three, step("save", "runOnceForEachItem", test.code, test.onError))))
		if got := strings.TrimSpace(answer.Body.String()); answer.Code != http.StatusOK || got != test.want {
			t.Errorf("%s: answered %d %s, want %s", name, answer.Code, got, test.want)
		}
	}
}
