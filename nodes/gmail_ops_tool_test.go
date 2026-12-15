package nodes_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func gmailToolCredentials(fake *gmailFake) credentialMap {
	return credentialMap{
		"cred-key": modelCredential(),
		"cred-gmail": {
			ID: "cred-gmail", Name: "Mailbox", Type: nodes.GmailCredentialType,
			Fields: map[string]string{"access_token": "token"}, AllowedDomains: []string{httptestHost(fake.server.URL)},
		},
	}
}

// The model names the message and the labels; the author chose the operation.
func TestTheGmailToolAddsTheLabelsTheModelNames(t *testing.T) {
	fake := newGmailFake(t, func(gmailCall) (int, string) {
		return http.StatusOK, `{"id":"m 1/x","labelIds":["Label_1","INBOX"]}`
	})
	model := newRecordingModel(t,
		toolCall("Label_Mail", map[string]any{"id": "m 1/x", "labels": "Label_1, INBOX"}),
		assistantAnswer("labelled"),
	)
	harness := newFormHarness(t, allowing(model.server, fake.server))
	tool := harness.descriptor(t, nodes.GmailToolNodeType, workflow.V(1), "Label Mail", map[string]any{
		"toolDescription": "Labels a message.", "resource": "message", "operation": "addLabels",
		"messageId": formExpression("{{ $fromAI('id', 'the message id') }}"),
		"labelIds":  formExpression("{{ $fromAI('labels', 'label ids, comma separated') }}"),
	}, map[string]string{nodes.GmailCredentialType: "cred-gmail"})

	if _, err := runFormAgent(t, harness.agent, model, []workflow.Item{tool}, gmailToolCredentials(fake)); err != nil {
		t.Fatalf("agent Execute() error = %v", err)
	}
	call := fake.only(t)
	if call.Method != http.MethodPost || call.Path != gmailPrefix+"/messages/m%201%2Fx/modify" {
		t.Errorf("request = %s %s, want the model's id as one escaped segment", call.Method, call.Path)
	}
	if call.Body != `{"addLabelIds":["Label_1","INBOX"]}` {
		t.Errorf("body = %s", call.Body)
	}
	if turns := model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "Label_1") {
		t.Errorf("tool turns = %v, want Gmail's answer", turns)
	}
}

// A reply the model writes is sent as text, never evaluated, and threaded
// under the message it names.
func TestTheGmailToolRepliesWithTheModelsTextAsText(t *testing.T) {
	fake := replyFake(t, `[{"name":"From","value":"alice@example.com"},{"name":"Subject","value":"Hello"},{"name":"Message-ID","value":"<a@x>"}]`)
	model := newRecordingModel(t,
		toolCall("Answer", map[string]any{"id": "m1", "text": modelTemplate}),
		assistantAnswer("answered"),
	)
	harness := newFormHarness(t, allowing(model.server, fake.server))
	tool := harness.descriptor(t, nodes.GmailToolNodeType, workflow.V(1), "Answer", map[string]any{
		"toolDescription": "Answers a message.", "operation": "reply", "replyToSenderOnly": true,
		"messageId": formExpression("{{ $fromAI('id') }}"),
		"message":   formExpression("{{ $fromAI('text') }}"),
	}, map[string]string{nodes.GmailCredentialType: "cred-gmail"})

	if _, err := runFormAgent(t, harness.agent, model, []workflow.Item{tool}, gmailToolCredentials(fake)); err != nil {
		t.Fatalf("agent Execute() error = %v", err)
	}
	send := lastSend(t, fake)
	if !strings.HasPrefix(send.Mail, "To: alice@example.com\r\nSubject: Re: Hello\r\nIn-Reply-To: <a@x>\r\n") {
		t.Errorf("reply =\n%s", send.Mail)
	}
	if strings.Contains(send.Mail, secretValue) || !strings.HasSuffix(send.Mail, "\r\n\r\n"+modelTemplate) {
		t.Errorf("the model's text was evaluated rather than sent as text:\n%s", send.Mail)
	}
	if !strings.Contains(send.Body, `"threadId":"t1"`) {
		t.Errorf("send body = %s, want the original's thread", send.Body)
	}
}

// A tool reads only what its author configured: the agent's input item, which
// may carry an id and a threadId, never picks the message or thread a tool
// changes.
func TestTheGmailToolNeverActsOnTheAgentsItem(t *testing.T) {
	fake := newGmailFake(t, nil)
	model := newRecordingModel(t,
		toolCall("Mark_Read", map[string]any{}),
		assistantAnswer("done"),
		toolCall("Trash_Thread", map[string]any{}),
		assistantAnswer("done"),
	)
	harness := newFormHarness(t, allowing(model.server, fake.server))
	markRead := harness.descriptor(t, nodes.GmailToolNodeType, workflow.V(1), "Mark Read", map[string]any{
		"toolDescription": "Marks mail read.", "operation": "markAsRead",
	}, map[string]string{nodes.GmailCredentialType: "cred-gmail"})
	trash := harness.descriptor(t, nodes.GmailToolNodeType, workflow.V(1), "Trash Thread", map[string]any{
		"toolDescription": "Trashes a thread.", "resource": "thread", "operation": "trash",
	}, map[string]string{nodes.GmailCredentialType: "cred-gmail"})
	for _, tool := range []workflow.Item{markRead, trash} {
		_, err := harness.agent.Execute(context.Background(), agentIR(t, map[string]any{"prompt": "Do."}), workflow.NodeInput{
			"main":  {{JSON: map[string]any{"id": "m-from-item", "threadId": "t-from-item"}}},
			"model": {modelItem(model.server.URL)},
			"tools": {tool},
		}, engine.Request{Credentials: gmailToolCredentials(fake), Execution: agentExecution()})
		if err != nil {
			t.Fatalf("agent Execute() error = %v", err)
		}
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("Gmail was called: %+v; want both calls refused for want of an id", calls)
	}
	// The last turn is the thread tool's: it was called, and refused.
	if turns := model.toolTurns(t); len(turns) != 1 || !strings.Contains(turns[0], "tool failed") || !strings.Contains(turns[0], "threadId") {
		t.Errorf("tool turns = %v, want the refusal naming threadId", turns)
	}
}

// The operation is the author's: a tool whose operation the model could set
// does not validate.
func TestTheGmailToolRefusesAnOperationTheModelChooses(t *testing.T) {
	harness := newFormHarness(t, allowing())
	definition, found := harness.definitions.Lookup(nodes.GmailToolNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Gmail tool is not registered")
	}
	err := definition.Validate(workflow.Node{Parameters: map[string]any{
		"toolDescription": "Deletes.", "resource": "thread",
		"operation": formExpression("{{ $fromAI('op') }}"), "threadId": "t1",
	}})
	if err == nil || !strings.Contains(err.Error(), "operation") {
		t.Fatalf("error = %v, want operation refused", err)
	}
	err = definition.Validate(workflow.Node{Parameters: map[string]any{
		"toolDescription": "Sends and waits.", "resource": "message", "operation": "sendAndWait",
	}})
	if err == nil || !strings.Contains(err.Error(), "sendAndWait") {
		t.Fatalf("error = %v, want the unknown operation named", err)
	}
}

// Whether a list reads everything is the author's choice: a model filling
// Return All would ask for a whole mailbox. A limit it fills is capped.
func TestTheGmailToolKeepsListSizeTheAuthors(t *testing.T) {
	harness := newFormHarness(t, allowing())
	definition, found := harness.definitions.Lookup(nodes.GmailToolNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Gmail tool is not registered")
	}
	err := definition.Validate(workflow.Node{Parameters: map[string]any{
		"toolDescription": "Lists mail.", "operation": "getAll",
		"returnAll": formExpression("{{ $fromAI('all', 'whether to list everything', 'boolean') }}"),
	}})
	if err == nil || !strings.Contains(err.Error(), "returnAll") {
		t.Fatalf("error = %v, want returnAll refused", err)
	}

	t.Cleanup(nodes.SetGmailListCapForTest(2))
	fake := newGmailFake(t, func(call gmailCall) (int, string) {
		if call.Path == gmailPrefix+"/messages" {
			return http.StatusOK, `{"messages":[{"id":"a"},{"id":"b"},{"id":"c"}]}`
		}
		return http.StatusOK, `{"id":"x"}`
	})
	model := newRecordingModel(t,
		toolCall("List_Mail", map[string]any{"limit": 1000000}),
		assistantAnswer("listed"),
	)
	harness = newFormHarness(t, allowing(model.server, fake.server))
	tool := harness.descriptor(t, nodes.GmailToolNodeType, workflow.V(1), "List Mail", map[string]any{
		"toolDescription": "Lists mail.", "operation": "getAll",
		"limit": formExpression("{{ $fromAI('limit', 'how many', 'number') }}"),
	}, map[string]string{nodes.GmailCredentialType: "cred-gmail"})
	if _, err := runFormAgent(t, harness.agent, model, []workflow.Item{tool}, gmailToolCredentials(fake)); err != nil {
		t.Fatalf("agent Execute() error = %v", err)
	}
	reads := 0
	for _, call := range fake.recorded() {
		if call.Path == gmailPrefix+"/messages" && call.Query.Get("maxResults") != "2" {
			t.Errorf("list = %s, want the cap of 2", call.Query.Encode())
		}
		if strings.HasPrefix(call.Path, gmailPrefix+"/messages/") {
			reads++
		}
	}
	if reads != 2 {
		t.Errorf("read %d messages, want the cap of 2", reads)
	}
}
