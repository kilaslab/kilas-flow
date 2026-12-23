package nodes_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Send Email node's send and wait: Gmail's, over SMTP. The page, the limit
// and the answer are shared and tested with Gmail's; what is tested here is
// the mail, and that the node waits instead of sending and going on.

// emailWithCredentials is the Send Email executor with the fake server's
// credential, standing in for the credential store.
type emailWithCredentials struct {
	inner  *nodes.EmailSendExecutor
	server *fakeMailSMTP
}

func (executor emailWithCredentials) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	request.Credentials = smtpCredential(plainSMTP(executor.server))
	return executor.inner.Execute(ctx, ir, input, request)
}

func plainSMTP(server *fakeMailSMTP) map[string]string {
	fields := server.hostPort()
	fields["secure"], fields["disableStartTls"] = "false", "true"
	return fields
}

func emailQuestion(extra map[string]any) map[string]any {
	parameters := map[string]any{"operation": "sendAndWait", "fromEmail": "Ops <ops@example.test>", "toEmail": "boss@example.test",
		"subject": "Refund?", "message": "Refund <b>40</b>?"}
	for key, value := range extra {
		parameters[key] = value
	}
	return parameters
}

func askByEmail(t *testing.T, server *fakeMailSMTP, parameters map[string]any, items ...workflow.Item) (workflow.NodeOutput, error) {
	t.Helper()
	request := engine.Request{}
	request.Execution.ResumeFormURL = sendAndWaitPageURL
	return runEmailSend(t, parameters, smtpCredential(plainSMTP(server)), workflow.NodeInput{"main": items}, request)
}

// question is the one mail the server took, and its HTML.
func question(t *testing.T, server *fakeMailSMTP) (string, string) {
	t.Helper()
	sent := server.delivered()
	if len(sent) != 1 {
		t.Fatalf("sent %d mails, want one", len(sent))
	}
	body, err := decodeMailBase64(sent[0], "text/html")
	if err != nil {
		t.Fatalf("the mail holds no HTML: %v\n%s", err, sent[0])
	}
	return sent[0], body
}

func TestSendEmailAsksOnceAndWaits(t *testing.T) {
	t.Parallel()

	server := startFakeMailSMTP(t)
	output, err := askByEmail(t, server, emailQuestion(map[string]any{
		"toEmail": "boss@example.test, deputy@example.test",
		"message": map[string]any{"mode": "expression", "value": "Refund <b>{{ $json.amount }}</b>?"},
		// Left behind from when the node was a plain send: not mailed.
		"html":            "<p>the old body</p>",
		"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double", "disapproveLabel": "No"}},
	}), workflow.Item{JSON: map[string]any{"amount": 40}}, workflow.Item{JSON: map[string]any{"amount": 50}})
	suspend, page := suspended(t, err)
	if output != nil {
		t.Errorf("output = %#v, want nothing passed on before the answer", output)
	}
	if left := time.Until(suspend.ExpiresAt); suspend.Mode != engine.WaitModeForm || left < 6*24*time.Hour {
		t.Errorf("suspension = %s for %v, want a form wait held for the longest allowed", suspend.Mode, left)
	}
	want := webhook.SendAndWaitPage{ResponseType: "approval", Title: "Refund?", Message: "Refund <b>40</b>?",
		ApproveLabel: "Approve", DisapproveLabel: "No", Disapprove: true, Attribution: true}
	if *page.SendAndWait != want {
		t.Errorf("page = %+v, want %+v", *page.SendAndWait, want)
	}

	message, body := question(t, server)
	for _, expected := range []string{"From: Ops <ops@example.test>", "To: boss@example.test, deputy@example.test", "Subject: Refund?"} {
		if !strings.Contains(message, expected) {
			t.Errorf("the mail is missing %q:\n%s", expected, message)
		}
	}
	for _, expected := range []string{
		`href="` + sendAndWaitPageURL + `?approved=false"`, `href="` + sendAndWaitPageURL + `?approved=true"`,
		"Refund &lt;b&gt;40&lt;/b&gt;?", ">No</a>",
	} {
		if !strings.Contains(body, expected) {
			t.Errorf("the mail is missing %q:\n%s", expected, body)
		}
	}
	if strings.Contains(body, "the old body") {
		t.Errorf("the mail carries the plain send's body:\n%s", body)
	}
}

// A mail whose links could never be answered is never sent.
func TestSendEmailRefusesAQuestionBeforeSending(t *testing.T) {
	t.Parallel()

	server := startFakeMailSMTP(t)
	for name, parameters := range map[string]map[string]any{
		"no recipient":   emailQuestion(map[string]any{"toEmail": map[string]any{"mode": "expression", "value": "{{ '' }}"}}),
		"no message":     emailQuestion(map[string]any{"message": map[string]any{"mode": "expression", "value": "{{ '' }}"}}),
		"an empty form":  emailQuestion(map[string]any{"responseType": "customForm"}),
		"a limit passed": emailQuestion(map[string]any{"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"limitType": "atSpecifiedTime", "maxDateAndTime": "2001-01-01T00:00:00Z"}}}}),
		"a header break": emailQuestion(map[string]any{"subject": map[string]any{"mode": "expression", "value": "{{ 'Hi\\r\\nBcc: x@evil.example' }}"}}),
	} {
		_, err := askByEmail(t, server, parameters, workflow.Item{JSON: map[string]any{}})
		var suspend *engine.SuspendError
		if err == nil || errors.As(err, &suspend) {
			t.Errorf("%s: error = %v, want a refusal", name, err)
		}
	}
	// A run with no answer page, such as one that is not stored.
	if _, err := runEmailSend(t, emailQuestion(nil), smtpCredential(plainSMTP(server)), nil, engine.Request{}); err == nil || !strings.Contains(err.Error(), "resumeFormUrl") {
		t.Errorf("a run with no page = %v, want a refusal naming the page", err)
	}
	if sent := server.delivered(); len(sent) != 0 {
		t.Errorf("refusals still sent %d mails", len(sent))
	}
}

// Run by the durable service, the run parks on the mail and the answer is the
// node's output, as Gmail's is.
func TestSendEmailResumesOnTheAnswer(t *testing.T) {
	for _, test := range []struct {
		name       string
		parameters map[string]any
		link       int
		answer     url.Values
		key        string
		want       any
	}{
		{"approve", map[string]any{"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double"}}}, 1, url.Values{"approved": {"true"}}, "approved", true},
		{"disapprove", map[string]any{"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double"}}}, 0, url.Values{"approved": {"false"}}, "approved", false},
		{"free text", map[string]any{"responseType": "freeText"}, 0, url.Values{"Response": {"Half of it"}}, "text", "Half of it"},
		{"custom form", map[string]any{"responseType": "customForm", "formFields": map[string]any{"values": []any{
			map[string]any{"fieldLabel": "Amount"}}}}, 0, url.Values{"Amount": {"20"}}, "Amount", "20"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := startFakeMailSMTP(t)
			site := newSendAndWaitSite(t, map[string]engine.Executor{
				nodes.EmailSendExecutorID: emailWithCredentials{inner: nodes.NewEmailSendExecutor(localPolicy()), server: server},
			})
			executionID := site.queueNode(t, workflow.Node{ID: "gmail", Name: "Send Email", Type: nodes.EmailSendNodeType, TypeVersion: workflow.V(1),
				Parameters: emailQuestion(test.parameters), Credentials: map[string]string{nodes.SMTPCredentialType: "cred"}}, nil)
			site.runUntil(t, executionID, execution.StatusWaiting)

			_, body := question(t, server)
			var links []string
			for _, match := range regexp.MustCompile(`href="([^"]+)"`).FindAllStringSubmatch(body, -1) {
				links = append(links, match[1])
			}
			if len(links) <= test.link || !strings.HasPrefix(links[test.link], sendAndWaitBase) {
				t.Fatalf("links = %v, want the run's own page", links)
			}
			if recorded := site.visit(t, http.MethodPost, links[test.link], test.answer); recorded.Code != http.StatusOK {
				t.Fatalf("answer = %d %s", recorded.Code, recorded.Body)
			}
			if data := answer(t, site, executionID); data[test.key] != test.want {
				t.Errorf("data = %#v, want %s %v", data, test.key, test.want)
			}
			if sent := server.delivered(); len(sent) != 1 {
				t.Errorf("sent %d mails, want the question once", len(sent))
			}
		})
	}
}

// What the node does not do must not activate as a send: that fails on its
// first run, or mails a body the node still holds from an earlier setting.
func TestSendEmailRefusesWhatItCannotRun(t *testing.T) {
	t.Parallel()

	definition, _ := aiRegistry(t).Lookup(nodes.EmailSendNodeType, workflow.V(1))
	validate := func(parameters map[string]any) error {
		merged := map[string]any{"fromEmail": "ops@example.test", "toEmail": "a@example.test", "text": "hi", "message": "ok?"}
		for key, value := range parameters {
			merged[key] = value
		}
		return definition.Validate(workflow.Node{Credentials: map[string]string{nodes.SMTPCredentialType: "cred-mail"}, Parameters: merged})
	}
	for _, refused := range []struct {
		parameters map[string]any
		named      string
	}{
		{map[string]any{"operation": "reply"}, "operation reply"},
		{map[string]any{"operation": true}, "operation true"},
		{map[string]any{"operation": map[string]any{"mode": "expression", "value": "{{ $json.operation }}"}}, "operation cannot be an expression"},
		{map[string]any{"resource": "draft"}, "resource draft"},
		{map[string]any{"operation": "sendAndWait", "responseType": "smoke"}, "smoke"},
		{map[string]any{"operation": "sendAndWait", "responseType": "customForm"}, "no fields"},
		{map[string]any{"operation": "sendAndWait", "options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"resumeAmount": float64(-1)}}}}, "limit"},
	} {
		if err := validate(refused.parameters); err == nil || !strings.Contains(err.Error(), refused.named) {
			t.Errorf("%v: Validate() = %v, want it refused by name", refused.parameters, err)
		}
	}
	for _, accepted := range []map[string]any{
		{}, {"operation": ""}, {"operation": "send"}, {"resource": "email"}, {"operation": "sendAndWait"},
		{"operation": "sendAndWait", "responseType": "freeText"},
	} {
		if err := validate(accepted); err != nil {
			t.Errorf("%v: Validate() = %v, want it accepted", accepted, err)
		}
	}
}
