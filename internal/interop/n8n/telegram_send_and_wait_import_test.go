package n8n_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// n8n's Telegram "Send and Wait for Response", in the two shapes templates
// carry it: an approval with both buttons and a wait limit, and a free-text
// answer.
const (
	telegramApprovalParameters = `{
  "chatId": "={{ $json.chat_id }}",
  "message": "=Approve the post for {{ $json.topic }}?",
  "operation": "sendAndWait",
  "approvalOptions": {"values": {"approvalType": "double", "approveLabel": "Publish", "disapproveLabel": "Drop"}},
  "options": {
    "limitWaitTime": {"values": {"limitType": "atSpecifiedTime", "maxDateAndTime": "={{ $now.plus(2, 'hours') }}"}},
    "appendAttribution": false
  }
}`
	telegramFreeTextParameters = `{
  "chatId": "123456789",
  "message": "=What should the bot change in draft {{ $json.id }}?",
  "operation": "sendAndWait",
  "responseType": "freeText",
  "options": {"messageButtonLabel": "Reply", "responseFormTitle": "Your edits"}
}`
)

func telegramSendAndWaitFixture(parameters string) string {
	return fmt.Sprintf(`{
  "name": "Ask on Telegram",
  "nodes": [
    {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
    {"id":"b","name":"Ask","type":"n8n-nodes-base.telegram","typeVersion":1.2,"position":[220,0],
     "webhookId":"0b1e3f5c-0000-4000-8000-000000000001",
     "credentials":{"telegramApi":{"id":"3","name":"Telegram account"}},
     "parameters":%s}
  ],
  "connections": {"Manual":{"main":[[{"node":"Ask","type":"main","index":0}]]}}
}`, parameters)
}

func TestTelegramSendAndWaitImportsReadyAndExportsBack(t *testing.T) {
	t.Parallel()
	for name, parameters := range map[string]string{"approval": telegramApprovalParameters, "free text": telegramFreeTextParameters} {
		t.Run(name, func(t *testing.T) {
			catalog := registry(t)
			first := importFixture(t, telegramSendAndWaitFixture(parameters))
			for _, issue := range first.Unsupported {
				// Credentials aside: the template's own credential is not on
				// this server until one is attached. n8n's webhookId, which
				// its send and wait answers on, is noted as dropped: the
				// answer comes to the run's own wait here.
				if issue.Field == "credentials" || (issue.Field == "webhookId" && issue.Severity == n8n.SeverityDropped) {
					continue
				}
				t.Errorf("issue on %s: %s %s: %s", issue.NodeName, issue.Severity, issue.Field, issue.Reason)
			}
			ask := nodeByName(first.Document, "Ask")
			if ask.Type != n8n.TelegramNodeType || ask.Parameters["operation"] != "sendAndWait" {
				t.Fatalf("node = %s %#v, want the pack's sendAndWait", ask.Type, ask.Parameters)
			}
			if message, _ := json.Marshal(ask.Parameters["message"]); !strings.Contains(string(message), "$json.") {
				t.Errorf("message = %s, want the expression carried", message)
			}

			// Compiles once a credential is bound: the pack's own rule accepts it.
			document := first.Document
			document.ID = "wf_telegram"
			for index := range document.Nodes {
				if document.Nodes[index].Type == n8n.TelegramNodeType {
					document.Nodes[index].Credentials = map[string]string{"telegramApi": "cred"}
				}
			}
			if _, err := workflow.Compile(document, catalog); err != nil {
				t.Errorf("Compile() error = %v", err)
			}

			exported := exportFixture(t, first.Document)
			var out n8n.Node
			for _, candidate := range exported.Nodes {
				if candidate.Name == "Ask" {
					out = candidate
				}
			}
			if out.Type != "n8n-nodes-base.telegram" {
				t.Fatalf("exported = %#v", out)
			}
			var want map[string]any
			if err := json.Unmarshal([]byte(parameters), &want); err != nil {
				t.Fatal(err)
			}
			for key, value := range want {
				if !reflect.DeepEqual(out.Parameters[key], value) {
					t.Errorf("exported %s = %#v, want n8n's %#v", key, out.Parameters[key], value)
				}
			}

			encoded, err := json.Marshal(exported)
			if err != nil {
				t.Fatal(err)
			}
			second := importFixture(t, string(encoded))
			if again := nodeByName(second.Document, "Ask"); !reflect.DeepEqual(again.Parameters, ask.Parameters) {
				t.Errorf("second import = %#v\nfirst import  = %#v", again.Parameters, ask.Parameters)
			}
		})
	}
}

func TestTelegramSendAndWaitImportRefusesWhatTheNodeCannotDo(t *testing.T) {
	t.Parallel()

	blockedOn := func(result n8n.ImportResult, node, field string) bool {
		for _, issue := range result.Unsupported {
			if issue.Severity == n8n.SeverityBlocking && issue.Field == field && issue.NodeName == node {
				return true
			}
		}
		return false
	}

	customForm := importFixture(t, telegramSendAndWaitFixture(`{"operation":"sendAndWait","chatId":"1","message":"Fill",
	  "responseType":"customForm","formFields":{"values":[{"fieldLabel":"Name"}]}}`))
	if !blockedOn(customForm, "Ask", "responseType") || !hasReason(customForm.Unsupported, "Telegram send and wait") {
		t.Errorf("a custom form imported with no blocking issue: %#v", customForm.Unsupported)
	}
	if _, carried := nodeByName(customForm.Document, "Ask").Parameters["formFields"]; carried {
		t.Error("the custom form's fields were carried")
	}

	inChat := importFixture(t, telegramSendAndWaitFixture(`{"operation":"sendAndWait","chatId":"1","message":"Go?",
	  "chatApproval":true,"approverIds":"42","postDecisionBehavior":"removeButtons"}`))
	if !blockedOn(inChat, "Ask", "chatApproval") {
		t.Errorf("approve within chat imported with no blocking issue: %#v", inChat.Unsupported)
	}
	// Who may approve is kept, not dropped: a blocking issue is advisory, and
	// a node stripped of chatApproval would activate with link buttons anyone
	// in the chat can press. Kept, the node's own rule refuses it.
	inChatAsk := nodeByName(inChat.Document, "Ask").Parameters
	if inChatAsk["chatApproval"] != true || inChatAsk["approverIds"] != "42" {
		t.Errorf("parameters = %#v, want chatApproval and approverIds kept", inChatAsk)
	}
	if _, carried := inChatAsk["postDecisionBehavior"]; carried {
		t.Error("postDecisionBehavior was carried")
	}
	inChatDocument := inChat.Document
	inChatDocument.ID = "wf_in_chat"
	for index := range inChatDocument.Nodes {
		if inChatDocument.Nodes[index].Type == n8n.TelegramNodeType {
			inChatDocument.Nodes[index].Credentials = map[string]string{"telegramApi": "cred"}
		}
	}
	if _, err := workflow.Compile(inChatDocument, registry(t)); err == nil || !strings.Contains(err.Error(), "chatApproval") {
		t.Errorf("Compile() error = %v, want the in-chat approval refused", err)
	}
	// Switched off in the editor, the same node compiles.
	for index := range inChatDocument.Nodes {
		if inChatDocument.Nodes[index].Type == n8n.TelegramNodeType {
			parameters := map[string]any{}
			for key, value := range inChatDocument.Nodes[index].Parameters {
				parameters[key] = value
			}
			parameters["chatApproval"] = false
			inChatDocument.Nodes[index].Parameters = parameters
		}
	}
	if _, err := workflow.Compile(inChatDocument, registry(t)); err != nil {
		t.Errorf("Compile() with Approve Within Chat off = %v", err)
	}

	css := importFixture(t, telegramSendAndWaitFixture(`{"operation":"sendAndWait","chatId":"1","message":"Why?",
	  "responseType":"freeText","options":{"messageButtonLabel":"Answer","responseFormCustomCss":"body{}"}}`))
	if !hasReason(css.Unsupported, "responseFormCustomCss") || blockedOn(css, "Ask", "options.responseFormCustomCss") {
		t.Errorf("issues = %#v, want the custom CSS reported as dropped", css.Unsupported)
	}
	if options, _ := nodeByName(css.Document, "Ask").Parameters["options"].(map[string]any); options["messageButtonLabel"] != "Answer" ||
		options["responseFormCustomCss"] != nil {
		t.Errorf("options = %#v, want the label carried and the CSS not", options)
	}

	asTool := importFixture(t, agentWithTool(`{"id":"d","name":"Tool","type":"n8n-nodes-base.telegramTool","typeVersion":1.2,"position":[400,200],
	  "credentials":{"telegramApi":{"id":"3","name":"Telegram account"}},
	  "parameters":{"operation":"sendAndWait","chatId":"1","message":"Go?"}}`))
	if !blockedOn(asTool, "Tool", "operation") {
		t.Errorf("a send and wait as an agent's tool imported with no blocking issue: %#v", asTool.Unsupported)
	}
}
