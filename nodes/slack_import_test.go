package nodes_test

// A version 1 Slack node, imported from n8n, sends what version 1 sent: the
// import rewrites its names, and this runs the result against a stand-in.

import (
	"context"
	"net/http"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func importedSlack(t *testing.T, version string, parameters string) workflow.Node {
	t.Helper()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	fixture := `{"name":"Slack","nodes":[
	  {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"b","name":"Slack","type":"n8n-nodes-base.slack","typeVersion":` + version + `,"position":[220,0],"parameters":` + parameters + `}],
	  "connections":{"Manual":{"main":[[{"node":"Slack","type":"main","index":0}]]}}}`
	result, err := n8n.Import([]byte(fixture), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, imported := range result.Document.Nodes {
		if imported.Name == "Slack" {
			if imported.Type != nodes.SlackNodeType {
				t.Fatalf("imported as %q with %#v", imported.Type, result.Unsupported)
			}
			return imported
		}
	}
	t.Fatal("the import has no Slack node")
	return workflow.Node{}
}

func TestAnImportedVersion1SlackPostSendsWhatVersion1Sent(t *testing.T) {
	t.Parallel()

	imported := importedSlack(t, "1", `{"channel":"general","text":"Build failed",
		"attachments":[{"color":"#ff0000","fields":{"item":[{"title":"Branch","value":"main","short":true}]}}],
		"otherOptions":{"thread_ts":"1663233118.856619","reply_broadcast":true,"icon_emoji":":fire:","username":"CI","unfurl_links":false}}`)
	stub := newChatStub(t, slackOK)
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	if _, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, imported.Parameters), oneItem(), slackBot(stub)); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	call := stub.received()[0]
	if call.Method != http.MethodPost || call.Path != "/chat.postMessage" || call.Authorization != "Bearer xoxb-1" {
		t.Fatalf("called %s %s with %q", call.Method, call.Path, call.Authorization)
	}
	want := map[string]any{
		"channel": "general", "text": "Build failed", "thread_ts": "1663233118.856619", "reply_broadcast": true,
		"icon_emoji": ":fire:", "username": "CI", "unfurl_links": false,
	}
	for key, value := range want {
		if call.Body[key] != value {
			t.Errorf("%s = %#v, want %#v", key, call.Body[key], value)
		}
	}
	attachments, _ := call.Body["attachments"].([]any)
	first, _ := attachments[0].(map[string]any)
	if fields, _ := first["fields"].([]any); len(fields) != 1 || first["color"] != "#ff0000" {
		t.Errorf("attachments = %#v, want the attachment with its fields as a list", call.Body["attachments"])
	}
}

func TestAnImportedVersion1MemberReadCallsUsersInfo(t *testing.T) {
	t.Parallel()

	imported := importedSlack(t, "1", `{"resource":"user","user":"U0123456789"}`)
	stub := newChatStub(t, func(chatCall) (int, string) { return http.StatusOK, `{"ok":true,"user":{"id":"U0123456789"}}` })
	executor := nodes.NewSlackExecutorAt(stub.policy(t), stub.URL)
	output, err := executor.Execute(context.Background(), chatIR(nodes.SlackNodeType, nodes.SlackCredentialType, imported.Parameters), oneItem(), slackBot(stub))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if call := stub.received()[0]; call.Path != "/users.info" || call.Query.Get("user") != "U0123456789" || output[0][0].JSON["id"] != "U0123456789" {
		t.Errorf("called %s %v and returned %#v", call.Path, call.Query, output[0][0].JSON)
	}
}
