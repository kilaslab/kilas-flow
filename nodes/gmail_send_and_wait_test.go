package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const sendAndWaitPageURL = "https://flow.example/form-waiting/tok-123"

// sendAndWait runs the Gmail node's sendAndWait with the run's page address
// set, as a stored execution has it, over the given items.
func (fake *fakeGmail) sendAndWait(parameters map[string]any, items []workflow.Item) (workflow.NodeOutput, error) {
	executor := nodes.NewGmailExecutor(allowing(fake.server))
	merged := map[string]any{"resource": "message", "operation": "sendAndWait"}
	for key, value := range parameters {
		merged[key] = value
	}
	ir := workflow.IRNode{
		ID: "gmail", Name: "Gmail", Type: nodes.GmailNodeType, TypeVersion: workflow.V(1),
		Parameters: merged, Credentials: map[string]string{nodes.GmailCredentialType: "cred"},
	}
	request := secretRequest(fake.server, nodes.GmailCredentialType)
	request.Execution.ResumeFormURL = sendAndWaitPageURL
	return executor.Execute(context.Background(), ir, workflow.NodeInput{"main": items}, request)
}

// suspended asserts the node suspended and returns how, with its page.
func suspended(t *testing.T, err error) (*engine.SuspendError, webhook.FormPage) {
	t.Helper()
	var suspend *engine.SuspendError
	if !errors.As(err, &suspend) {
		t.Fatalf("error = %v, want the run to suspend", err)
	}
	var page webhook.FormPage
	if err := json.Unmarshal(suspend.Page, &page); err != nil {
		t.Fatalf("page %s: %v", suspend.Page, err)
	}
	if page.SendAndWait == nil {
		t.Fatalf("page = %s, want a send-and-wait page", suspend.Page)
	}
	return suspend, page
}

// sentMail decodes the one mail the node sent.
func sentMail(t *testing.T, fake *fakeGmail) (*mail.Message, string) {
	t.Helper()
	sent := fake.last(t, "POST", "/users/me/messages/send")
	message, err := mail.ReadMessage(strings.NewReader(decodedRaw(t, sent.body)))
	if err != nil {
		t.Fatalf("the sent mail does not parse: %v", err)
	}
	var body strings.Builder
	buffer := make([]byte, 4096)
	for {
		n, err := message.Body.Read(buffer)
		body.Write(buffer[:n])
		if err != nil {
			break
		}
	}
	return message, body.String()
}

func TestGmailSendAndWaitMailsApproveAndDisapproveLinksToTheRunsPage(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1","threadId":"t-1"}`})
	_, err := fake.sendAndWait(map[string]any{
		"to": "boss@example.com", "subject": "Approve <order> #7",
		"message":         "Order from <script>alert(1)</script> & co\nTotal: 40",
		"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double", "approveLabel": "Yes <b>", "disapproveLabel": "No"}},
		"options":         map[string]any{"appendAttribution": false},
	}, []workflow.Item{{JSON: map[string]any{"order": 7}}})
	suspend, page := suspended(t, err)
	if suspend.Mode != engine.WaitModeForm || suspend.ExpiresAt.IsZero() {
		t.Errorf("suspension = %s until %v, want a form wait held for the longest allowed", suspend.Mode, suspend.ExpiresAt)
	}
	want := webhook.SendAndWaitPage{ResponseType: "approval", Title: "Approve <order> #7", Message: "Order from <script>alert(1)</script> & co\nTotal: 40",
		ApproveLabel: "Yes <b>", DisapproveLabel: "No", Disapprove: true, Attribution: false}
	if *page.SendAndWait != want {
		t.Errorf("page = %+v, want %+v", *page.SendAndWait, want)
	}

	message, body := sentMail(t, fake)
	if got := message.Header.Get("To"); got != "boss@example.com" {
		t.Errorf("To = %q", got)
	}
	if got := message.Header.Get("Subject"); got != "Approve <order> #7" {
		t.Errorf("Subject = %q, want the subject as written (a header is not HTML)", got)
	}
	if media, params, _ := mime.ParseMediaType(message.Header.Get("Content-Type")); media != "text/html" || params["charset"] != "utf-8" {
		t.Errorf("Content-Type = %q, want utf-8 HTML", message.Header.Get("Content-Type"))
	}
	for _, expected := range []string{
		`href="` + sendAndWaitPageURL + `?approved=false"`,
		`href="` + sendAndWaitPageURL + `?approved=true"`,
		`>Yes &lt;b&gt;</a>`, `>No</a>`,
		"Order from &lt;script&gt;alert(1)&lt;/script&gt; &amp; co<br>\nTotal: 40",
	} {
		if !strings.Contains(body, expected) {
			t.Errorf("mail body is missing %q:\n%s", expected, body)
		}
	}
	if strings.Contains(body, "<script>") || strings.Contains(body, "Yes <b>") {
		t.Errorf("mail body carries author text unescaped:\n%s", body)
	}
	if strings.Index(body, "approved=false") > strings.Index(body, "approved=true") {
		t.Errorf("the disapprove button should come first, as n8n's does:\n%s", body)
	}
	if strings.Contains(body, "KilasFlow") {
		t.Errorf("appendAttribution false still appended a line:\n%s", body)
	}
}

func TestGmailSendAndWaitApproveOnlyOffersNoDisapproveLink(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1"}`})
	_, err := fake.sendAndWait(map[string]any{"to": "Boss <boss@example.com>", "subject": "Go?", "message": "Ship it?"},
		[]workflow.Item{{JSON: map[string]any{}}})
	_, page := suspended(t, err)
	if page.SendAndWait.Disapprove || page.SendAndWait.ApproveLabel != "Approve" || !page.SendAndWait.Attribution {
		t.Errorf("page = %+v, want approve only, n8n's label, attribution on by default", *page.SendAndWait)
	}
	_, body := sentMail(t, fake)
	if !strings.Contains(body, `?approved=true"`) || strings.Contains(body, "approved=false") {
		t.Errorf("approve-only mail = %s, want exactly the approve link", body)
	}
	if !strings.Contains(body, "sent automatically with KilasFlow") {
		t.Errorf("mail is missing the attribution n8n appends by default:\n%s", body)
	}
}

func TestGmailSendAndWaitFreeTextLinksTheResponseForm(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1"}`})
	_, err := fake.sendAndWait(map[string]any{
		"to": "ops@example.com", "subject": "Why?", "message": "Tell us why", "responseType": "freeText",
		"options": map[string]any{"messageButtonLabel": "Answer", "responseFormTitle": "Your reason", "responseFormButtonLabel": "Send"},
	}, []workflow.Item{{JSON: map[string]any{}}})
	_, page := suspended(t, err)
	if page.SendAndWait.ResponseType != "freeText" {
		t.Errorf("response type = %q", page.SendAndWait.ResponseType)
	}
	if page.Form.Title != "Your reason" || page.Form.Description != "Tell us why" || page.Form.ButtonLabel != "Send" {
		t.Errorf("form = %+v", page.Form)
	}
	if len(page.Form.Fields) != 1 || page.Form.Fields[0].Label != webhook.SendAndWaitResponseField ||
		page.Form.Fields[0].Kind != "textarea" || !page.Form.Fields[0].Required {
		t.Errorf("fields = %+v, want one required text box", page.Form.Fields)
	}
	_, body := sentMail(t, fake)
	if !strings.Contains(body, `href="`+sendAndWaitPageURL+`"`) || !strings.Contains(body, ">Answer</a>") || strings.Contains(body, "approved=") {
		t.Errorf("free-text mail = %s, want one Answer link to the page itself", body)
	}
}

// A custom form mails one link to the page, which is the hosted form with the
// author's fields, defined by rows or by JSON.
func TestGmailSendAndWaitCustomFormLinksTheFormPage(t *testing.T) {
	for name, define := range map[string]map[string]any{
		"fields": {"formFields": map[string]any{"values": []any{
			map[string]any{"fieldLabel": "Name", "requiredField": true},
			map[string]any{"fieldLabel": "Size", "fieldType": "dropdown", "fieldOptions": map[string]any{"values": []any{map[string]any{"option": "S"}, map[string]any{"option": "M"}}}},
		}}},
		"json": {"defineForm": "json", "jsonOutput": `[{"fieldLabel":"Name","requiredField":true},{"fieldLabel":"Size","fieldType":"dropdown","fieldOptions":{"values":[{"option":"S"},{"option":"M"}]}}]`},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1"}`})
			parameters := map[string]any{
				"to": "ops@example.com", "subject": "Order 7", "message": "Fill this in", "responseType": "customForm",
				"options": map[string]any{"messageButtonLabel": "Open form", "responseFormButtonLabel": "Send"},
			}
			for key, value := range define {
				parameters[key] = value
			}
			_, err := fake.sendAndWait(parameters, []workflow.Item{{JSON: map[string]any{}}})
			_, page := suspended(t, err)
			if page.SendAndWait.ResponseType != webhook.SendAndWaitCustomForm {
				t.Errorf("response type = %q", page.SendAndWait.ResponseType)
			}
			if page.Form.Title != "Order 7" || page.Form.Description != "Fill this in" || page.Form.ButtonLabel != "Send" {
				t.Errorf("form = %+v", page.Form)
			}
			if len(page.Form.Fields) != 2 || page.Form.Fields[0].Label != "Name" || !page.Form.Fields[0].Required ||
				page.Form.Fields[1].Kind != "dropdown" || strings.Join(page.Form.Fields[1].Options, ",") != "S,M" {
				t.Errorf("fields = %+v, want the author's two", page.Form.Fields)
			}
			_, body := sentMail(t, fake)
			if !strings.Contains(body, `href="`+sendAndWaitPageURL+`"`) || !strings.Contains(body, ">Open form</a>") || strings.Contains(body, "approved=") {
				t.Errorf("custom-form mail = %s, want one link to the page itself", body)
			}
		})
	}
}

// The limit is n8n's options.limitWaitTime, held as a timer so the input
// items pass on when it is reached, as a limited Wait does.
func TestGmailSendAndWaitHoldsItsLimitAsATimer(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1"}`})
	before := time.Now()
	_, err := fake.sendAndWait(map[string]any{"to": "a@example.com", "message": "ok?",
		"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{
			"limitType": "afterTimeInterval", "resumeAmount": float64(30), "resumeUnit": "minutes"}}},
	}, []workflow.Item{{JSON: map[string]any{}}})
	suspend, _ := suspended(t, err)
	if suspend.Mode != engine.WaitModeInterval {
		t.Errorf("mode = %q, want an interval timer", suspend.Mode)
	}
	if got := suspend.ExpiresAt.Sub(before); got < 30*time.Minute || got > 31*time.Minute {
		t.Errorf("limit = %v after the run, want 30 minutes", got)
	}

	at := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	_, err = fake.sendAndWait(map[string]any{"to": "a@example.com", "message": "ok?",
		"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{
			"limitType": "atSpecifiedTime", "maxDateAndTime": at.Format(time.RFC3339)}}},
	}, []workflow.Item{{JSON: map[string]any{}}})
	suspend, _ = suspended(t, err)
	if suspend.Mode != engine.WaitModeUntil || !suspend.ExpiresAt.Equal(at) {
		t.Errorf("suspension = %s until %v, want until %v", suspend.Mode, suspend.ExpiresAt, at)
	}

	// Values with only a type take n8n's field defaults: one hour.
	_, err = fake.sendAndWait(map[string]any{"to": "a@example.com", "message": "ok?",
		"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"limitType": "afterTimeInterval"}}},
	}, []workflow.Item{{JSON: map[string]any{}}})
	suspend, _ = suspended(t, err)
	if got := time.Until(suspend.ExpiresAt); got < 59*time.Minute || got > time.Hour {
		t.Errorf("defaulted limit = %v, want an hour", got)
	}
}

// One recipient answers once: many items send one mail, read against the
// first item.
func TestGmailSendAndWaitSendsOneMailForTheNode(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1"}`})
	_, err := fake.sendAndWait(map[string]any{"to": "a@example.com", "message": "={{ 'Approve ' + $json.name }}"},
		[]workflow.Item{{JSON: map[string]any{"name": "first"}}, {JSON: map[string]any{"name": "second"}}})
	_, _ = suspended(t, err)
	fake.mu.Lock()
	sends := len(fake.requests)
	fake.mu.Unlock()
	if sends != 1 {
		t.Fatalf("sent %d mails, want one for the node", sends)
	}
	if _, body := sentMail(t, fake); !strings.Contains(body, "Approve first") || strings.Contains(body, "second") {
		t.Errorf("mail = %s, want it read against the first item", body)
	}
}

// Everything that can refuse refuses before the mail goes: a mail whose
// links could never be answered is never sent.
func TestGmailSendAndWaitRefusesBeforeSending(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{})
	base := func(extra map[string]any) map[string]any {
		parameters := map[string]any{"to": "a@example.com", "message": "ok?"}
		for key, value := range extra {
			parameters[key] = value
		}
		return parameters
	}
	for name, parameters := range map[string]map[string]any{
		"two recipients": base(map[string]any{"to": "a@example.com, b@example.com"}),
		"no recipient":   base(map[string]any{"to": ""}),
		"no message":     base(map[string]any{"message": ""}),
		"a custom form":  base(map[string]any{"responseType": "customForm"}),
		"a form with a field it cannot show": base(map[string]any{"responseType": "customForm",
			"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "When", "fieldType": "time"}}}}),
		"a form whose JSON is not fields": base(map[string]any{"responseType": "customForm", "defineForm": "json", "jsonOutput": `{"fieldLabel":"Name"}`}),
		"a limit passed":                  base(map[string]any{"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"limitType": "atSpecifiedTime", "maxDateAndTime": "2001-01-01T00:00:00Z"}}}}),
		"a limit of zero":                 base(map[string]any{"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"resumeAmount": float64(0)}}}}),
		"a limit too far":                 base(map[string]any{"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"resumeAmount": float64(30), "resumeUnit": "days"}}}}),
		"a header break":                  base(map[string]any{"subject": "Hi\r\nBcc: x@evil.example"}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := fake.sendAndWait(parameters, []workflow.Item{{JSON: map[string]any{}}})
			var suspend *engine.SuspendError
			if err == nil || errors.As(err, &suspend) {
				t.Fatalf("error = %v, want a refusal", err)
			}
			if name == "a limit passed" && !strings.Contains(err.Error(), "so the mail could never be answered") {
				t.Errorf("error = %v, want Gmail's own words for the mail", err)
			}
		})
	}

	executor := nodes.NewGmailExecutor(allowing(fake.server))
	ir := workflow.IRNode{ID: "gmail", Name: "Gmail", Type: nodes.GmailNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"operation": "sendAndWait", "to": "a@example.com", "message": "ok?"},
		Credentials: map[string]string{nodes.GmailCredentialType: "cred"}}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}}}}

	noPage := secretRequest(fake.server, nodes.GmailCredentialType)
	if _, err := executor.Execute(context.Background(), ir, input, noPage); err == nil || !strings.Contains(err.Error(), "resumeFormUrl") {
		t.Errorf("a run with no page = %v, want a refusal naming the page", err)
	}
	asTool := secretRequest(fake.server, nodes.GmailCredentialType)
	asTool.Execution.ResumeFormURL = sendAndWaitPageURL
	asTool.FromAIArguments = map[string]any{}
	if _, err := executor.Execute(context.Background(), ir, input, asTool); err == nil || !strings.Contains(err.Error(), "tool") {
		t.Errorf("an agent's tool call = %v, want a refusal", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.requests) != 0 {
		t.Errorf("refusals still called Gmail: %#v", fake.requests)
	}
}

func TestGmailValidatesSendAndWait(t *testing.T) {
	definition := findDefinition(t, nodes.GmailNodeType)
	for name, parameters := range map[string]map[string]any{
		"a custom form": {"operation": "sendAndWait", "responseType": "customForm"},
		"an unshown field": {"operation": "sendAndWait", "responseType": "customForm",
			"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "When", "fieldType": "time"}}}},
		"JSON with no fields":  {"operation": "sendAndWait", "responseType": "customForm", "defineForm": "json"},
		"unparsable JSON":      {"operation": "sendAndWait", "responseType": "customForm", "defineForm": "json", "jsonOutput": "[{"},
		"an unknown define":    {"operation": "sendAndWait", "responseType": "customForm", "defineForm": "xml"},
		"a negative limit":     {"operation": "sendAndWait", "options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"resumeAmount": float64(-1)}}}},
		"a time limit no time": {"operation": "sendAndWait", "options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"limitType": "atSpecifiedTime"}}}},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err == nil {
			t.Errorf("%s validated", name)
		}
	}
	for name, parameters := range map[string]map[string]any{
		"approval":  {"operation": "sendAndWait"},
		"free text": {"operation": "sendAndWait", "responseType": "freeText"},
		"a custom form's fields": {"operation": "sendAndWait", "responseType": "customForm",
			"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Name", "requiredField": true}}}},
		"a custom form's JSON": {"operation": "sendAndWait", "responseType": "customForm", "defineForm": "json",
			"jsonOutput": `[{"fieldLabel":"Name","fieldType":"email"}]`},
		"a custom form's JSON expression": {"operation": "sendAndWait", "responseType": "customForm", "defineForm": "json",
			"jsonOutput": map[string]any{"mode": "expression", "value": "{{ $json.fields }}"}},
		"an expression":    {"operation": "sendAndWait", "responseType": map[string]any{"mode": "expression", "value": "{{ $json.kind }}"}},
		"another operator": {"operation": "send", "responseType": "customForm"},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("%s: Validate() = %v", name, err)
		}
	}
}

func findDefinition(t *testing.T, nodeType string) workflow.NodeDefinition {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Lookup(nodeType, workflow.V(1))
	if !found || definition.Validate == nil {
		t.Fatalf("%s is not registered with a validator", nodeType)
	}
	return definition
}

// With no public URL the run's page is a bare path: a mail of links that
// name no server opens nothing, so none is sent.
func TestGmailSendAndWaitRefusesAPageAddressWithNoServer(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1"}`})
	executor := nodes.NewGmailExecutor(allowing(fake.server))
	ir := workflow.IRNode{ID: "gmail", Name: "Gmail", Type: nodes.GmailNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"operation": "sendAndWait", "to": "a@example.com", "message": "ok?"},
		Credentials: map[string]string{nodes.GmailCredentialType: "cred"}}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}}}}
	for _, page := range []string{"/form-waiting/tok-123", "flow.example/form-waiting/tok-123", "ftp://flow.example/form-waiting/tok-123", "https:///form-waiting/tok-123"} {
		request := secretRequest(fake.server, nodes.GmailCredentialType)
		request.Execution.ResumeFormURL = page
		_, err := executor.Execute(context.Background(), ir, input, request)
		var suspend *engine.SuspendError
		if err == nil || errors.As(err, &suspend) || !strings.Contains(err.Error(), "public URL") ||
			!strings.Contains(err.Error(), "approval links in the mail") {
			t.Errorf("page %q: error = %v, want a refusal naming the public URL and the mail's links", page, err)
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.requests) != 0 {
		t.Errorf("a page with no server still mailed its links: %#v", fake.requests)
	}
}

// A called workflow is refused when it suspends; the node refuses first, so
// no mail goes out with links to a wait that is never made.
func TestGmailSendAndWaitRefusesInACalledWorkflowBeforeSending(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1"}`})
	executor := nodes.NewGmailExecutor(allowing(fake.server))
	ir := workflow.IRNode{ID: "gmail", Name: "Gmail", Type: nodes.GmailNodeType, TypeVersion: workflow.V(1),
		Parameters:  map[string]any{"operation": "sendAndWait", "to": "a@example.com", "message": "ok?"},
		Credentials: map[string]string{nodes.GmailCredentialType: "cred"}}
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}}}}
	for name, execution := range map[string]engine.ExecutionContext{
		"a caller's ID": {ID: "child", WorkflowID: "wf_child", ParentID: "parent", Stack: []string{"wf_child"}},
		"a call stack":  {ID: "child", WorkflowID: "wf_child", Stack: []string{"wf_parent", "wf_child"}},
	} {
		request := secretRequest(fake.server, nodes.GmailCredentialType)
		execution.ResumeFormURL = sendAndWaitPageURL
		request.Execution = execution
		_, err := executor.Execute(context.Background(), ir, input, request)
		var suspend *engine.SuspendError
		if err == nil || errors.As(err, &suspend) || !strings.Contains(err.Error(), "called workflow") {
			t.Errorf("%s: error = %v, want the called-workflow refusal", name, err)
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.requests) != 0 {
		t.Errorf("a called workflow still mailed its links: %#v", fake.requests)
	}
}

// n8n waits for ever when no limit is set. Here a wait is held at most
// MaxWaitDuration, and an unlimited one is given all of it, not the engine's
// one-day default.
func TestGmailSendAndWaitWithNoLimitWaitsTheLongestAllowed(t *testing.T) {
	fake := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1"}`})
	before := time.Now()
	_, err := fake.sendAndWait(map[string]any{"to": "a@example.com", "message": "ok?"}, []workflow.Item{{JSON: map[string]any{}}})
	suspend, _ := suspended(t, err)
	if suspend.Mode != engine.WaitModeForm {
		t.Errorf("mode = %q, want a form wait", suspend.Mode)
	}
	if got := suspend.ExpiresAt.Sub(before); got < nodes.MaxWaitDuration || got > nodes.MaxWaitDuration+time.Minute {
		t.Errorf("an unlimited wait ends %v after the run, want %v", got, nodes.MaxWaitDuration)
	}
}
