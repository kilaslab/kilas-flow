package nodes_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// template19147ChatShape has the chat half of n8n template 19147 as it was
// read on 2026-12-02: a Slack node at version 2.5 posting to a channel named
// by an expression inside a name-mode locator, with the attribution option
// set, and a WhatsApp Business Cloud node at version 1.1 sending a template
// whose name, language, sender, recipient and three body variables all come
// from earlier nodes. Written here rather than copied, since the template
// itself may not be in the repository; its Google Calendar and HubSpot nodes
// are left out, because this server has neither.
const template19147ChatShape = `{
  "name": "Offer viewing slots",
  "nodes": [
    {"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
    {"id":"b","name":"Office Settings","type":"n8n-nodes-base.set","typeVersion":3.4,"position":[200,0],"parameters":{
      "assignments":{"assignments":[
        {"id":"1","name":"alertChannel","type":"string","value":"#viewings"},
        {"id":"2","name":"senderId","type":"string","value":"106540352242922"},
        {"id":"3","name":"templateName","type":"string","value":"viewing_slots"},
        {"id":"4","name":"templateLanguage","type":"string","value":"en_GB"}
      ]},"options":{}}},
    {"id":"c","name":"Pick Two Slots","type":"n8n-nodes-base.set","typeVersion":3.4,"position":[400,0],"parameters":{
      "assignments":{"assignments":[
        {"id":"1","name":"first_name","type":"string","value":"Ada"},
        {"id":"2","name":"phone","type":"string","value":"+44 7700 900123"},
        {"id":"3","name":"slot_one","type":"string","value":"Monday 10:00"},
        {"id":"4","name":"slot_two","type":"string","value":"Tuesday 15:30"}
      ]},"options":{}}},
    {"id":"d","name":"Offer On WhatsApp","type":"n8n-nodes-base.whatsApp","typeVersion":1.1,"position":[600,0],
     "webhookId":"0c1f","onError":"continueRegularOutput","parameters":{
      "resource":"message","operation":"sendTemplate",
      "phoneNumberId":"={{ $('Office Settings').item.json.senderId }}",
      "recipientPhoneNumber":"={{ $('Pick Two Slots').item.json.phone }}",
      "template":"={{ $('Office Settings').item.json.templateName }}|{{ $('Office Settings').item.json.templateLanguage }}",
      "components":{"component":[{"type":"body","bodyParameters":{"parameter":[
        {"type":"text","text":"={{ $('Pick Two Slots').item.json.first_name || \"there\" }}"},
        {"type":"text","text":"={{ $('Pick Two Slots').item.json.slot_one }}"},
        {"type":"text","text":"={{ $('Pick Two Slots').item.json.slot_two }}"}
      ]}}]}}},
    {"id":"e","name":"Tell The Team","type":"n8n-nodes-base.slack","typeVersion":2.5,"position":[800,0],
     "webhookId":"9d2e","parameters":{
      "authentication":"accessToken","resource":"message","operation":"post","select":"channel",
      "channelId":{"__rl":true,"mode":"name","value":"={{ $('Office Settings').item.json.alertChannel }}"},
      "messageType":"text",
      "text":"=*Slots offered to {{ $('Pick Two Slots').item.json.first_name }}*\n{{ $('Pick Two Slots').item.json.slot_one }} or {{ $('Pick Two Slots').item.json.slot_two }}",
      "otherOptions":{"includeLinkToWorkflow":true}}}
  ],
  "connections": {
    "Start": {"main": [[{"node":"Office Settings","type":"main","index":0}]]},
    "Office Settings": {"main": [[{"node":"Pick Two Slots","type":"main","index":0}]]},
    "Pick Two Slots": {"main": [[{"node":"Offer On WhatsApp","type":"main","index":0}]]},
    "Offer On WhatsApp": {"main": [[{"node":"Tell The Team","type":"main","index":0}]]}
  }
}`

// FEAT-wzfz3d: the chat nodes of template 19147's shape import with nothing
// blocking, compile, and run as imported: the whole workflow runs through the
// engine, and the two stand-ins receive the messages n8n would have sent.
//
// It sits beside google_sheets_template_run_test.go, the closest existing
// test, and is not a case of it: that one reads a fetched template from a path
// and asserts one Sheets step, while this runs a written fixture end to end.
func TestTemplate19147ChatShapeImportsAndRuns(t *testing.T) {
	t.Parallel()

	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	imported, err := n8n.Import([]byte(template19147ChatShape), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, issue := range imported.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue on %q (%s): %s", issue.NodeName, issue.Field, issue.Reason)
		}
	}
	document := imported.Document
	document.ID = "wf_19147_shape"
	for index, candidate := range document.Nodes {
		switch candidate.Name {
		case "Offer On WhatsApp":
			if candidate.Type != nodes.WhatsAppNodeType {
				t.Fatalf("the WhatsApp node imported as %q", candidate.Type)
			}
			document.Nodes[index].Credentials = map[string]string{nodes.WhatsAppCredentialType: "meta"}
		case "Tell The Team":
			if candidate.Type != nodes.SlackNodeType {
				t.Fatalf("the Slack node imported as %q", candidate.Type)
			}
			document.Nodes[index].Credentials = map[string]string{nodes.SlackCredentialType: "slack"}
		}
	}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	meta := newChatStub(t, func(chatCall) (int, string) {
		return http.StatusOK, `{"messaging_product":"whatsapp","messages":[{"id":"wamid.1"}]}`
	})
	slack := newChatStub(t, slackOK)
	policy := meta.policy(t)
	policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, slack.policy(t).AllowedPrivateEndpoints...)

	// Composition's own executors, with the two chat nodes aimed at the
	// stand-ins instead of the vendors' fixed addresses.
	composed := engine.NewRegistry()
	if err := nodes.RegisterExecutors(composed, policy, sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executors := engine.NewRegistry()
	for _, id := range composed.Registered() {
		executor, _ := composed.Lookup(id)
		switch id {
		case nodes.SlackExecutorID:
			executor = nodes.NewSlackExecutorAt(policy, slack.URL+"/api")
		case nodes.WhatsAppExecutorID:
			executor = nodes.NewWhatsAppExecutorAt(policy, meta.URL+"/v21.0")
		}
		if err := executors.Register(id, executor); err != nil {
			t.Fatalf("Register(%s) error = %v", id, err)
		}
	}

	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{}},
		Credentials: chatCredentials{
			"meta":  scopedTo(meta, nodes.WhatsAppCredentialType, map[string]string{"accessToken": "meta-token", "businessAccountId": "9"}),
			"slack": scopedTo(slack, nodes.SlackCredentialType, map[string]string{"accessToken": "xoxb-1"}),
		},
	})
	if err != nil {
		for _, run := range result.NodeRuns {
			if run.Error != nil {
				t.Logf("node %s failed: %v", run.NodeID, run.Error)
			}
		}
		t.Fatalf("Run() error = %v", err)
	}

	sent := meta.received()
	if len(sent) != 1 || sent[0].Path != "/v21.0/106540352242922/messages" || sent[0].Authorization != "Bearer meta-token" {
		t.Fatalf("WhatsApp calls = %#v, want one template send from the configured number", sent)
	}
	template, _ := sent[0].Body["template"].(map[string]any)
	if sent[0].Body["to"] != "447700900123" || sent[0].Body["type"] != "template" ||
		template["name"] != "viewing_slots" || template["language"].(map[string]any)["code"] != "en_GB" {
		t.Errorf("WhatsApp body = %#v", sent[0].Body)
	}
	components, _ := template["components"].([]any)
	if len(components) != 1 {
		t.Fatalf("components = %#v, want the body component", template["components"])
	}
	variables, _ := components[0].(map[string]any)["parameters"].([]any)
	if len(variables) != 3 || variables[0].(map[string]any)["text"] != "Ada" ||
		variables[1].(map[string]any)["text"] != "Monday 10:00" || variables[2].(map[string]any)["text"] != "Tuesday 15:30" {
		t.Errorf("template variables = %#v, want the three resolved in order", variables)
	}

	posted := slack.received()
	if len(posted) != 1 || posted[0].Path != "/api/chat.postMessage" || posted[0].Authorization != "Bearer xoxb-1" {
		t.Fatalf("Slack calls = %#v, want one post", posted)
	}
	if posted[0].Body["channel"] != "#viewings" || posted[0].Body["text"] != "*Slots offered to Ada*\nMonday 10:00 or Tuesday 15:30" {
		t.Errorf("Slack body = %#v", posted[0].Body)
	}
}
