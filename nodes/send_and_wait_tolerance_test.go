package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
	"github.com/kilaslab/kilas-flow/packs/telegram"
)

// credentialsByID resolves each credential through a resolver of its own.
type credentialsByID map[string]engine.CredentialResolver

func (byID credentialsByID) ResolveCredential(ctx context.Context, id string) (engine.Credential, error) {
	return byID[id].ResolveCredential(ctx, id)
}

// A node that pauses the run for its whole input does so once, also when it is
// set to continue on an error. Run for each item, as a tolerant node is, it
// sent the question once per item and wanted an answer to every one of them.
func TestATolerantNodeThatPausesForItsWholeInputPausesOnce(t *testing.T) {
	smtp, bot := startFakeMailSMTP(t), newFakeBot(t)
	gmail := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1","threadId":"t-1"}`})
	credentials := credentialsByID{
		"smtp":  smtpCredential(plainSMTP(smtp)),
		"gmail": secretRequest(gmail.server, nodes.GmailCredentialType).Credentials,
		"bot":   botCredentials{baseURL: bot.server.URL},
	}
	catalog, routes, executors := aiRegistry(t), routing.NewRegistry(), engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	if err := nodes.RegisterRoutingExecutor(executors, localPolicy(), routes, catalog); err != nil {
		t.Fatalf("RegisterRoutingExecutor() error = %v", err)
	}
	if err := telegram.Register(catalog, routes, executors, nil); err != nil {
		t.Fatalf("telegram.Register() error = %v", err)
	}

	for _, test := range []struct {
		name  string
		node  workflow.Node
		asked func() int
	}{
		{"Send Email", workflow.Node{Type: nodes.EmailSendNodeType, Parameters: emailQuestion(nil),
			Credentials: map[string]string{nodes.SMTPCredentialType: "smtp"}}, func() int { return len(smtp.delivered()) }},
		{"Gmail", workflow.Node{Type: nodes.GmailNodeType, Parameters: map[string]any{"resource": "message", "operation": "sendAndWait", "to": "boss@example.test", "message": "Go?"},
			Credentials: map[string]string{nodes.GmailCredentialType: "gmail"}}, func() int { return len(gmail.requests) }},
		{"Telegram", workflow.Node{Type: telegram.NodeType, Parameters: map[string]any{"resource": "message", "operation": "sendAndWait", "chatId": "42", "message": "Go?"},
			Credentials: map[string]string{telegram.CredentialType: "bot"}}, func() int { return len(bot.sent(t)) }},
		{"Wait", workflow.Node{Type: nodes.WaitNodeType, Parameters: map[string]any{"amount": float64(1), "unit": "hours"}}, nil},
	} {
		for _, onError := range []string{"continueRegularOutput", "continueErrorOutput"} {
			t.Run(test.name+" "+onError, func(t *testing.T) {
				asking := test.node
				asking.ID, asking.Name, asking.TypeVersion = "ask", "Ask", workflow.V(1)
				asking.Settings = map[string]any{"onError": onError}
				ir, err := workflow.Compile(workflow.Document{
					SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_ask", Name: "Ask",
					Nodes: []workflow.Node{{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}, asking},
					Connections: []workflow.Connection{{ID: "c1", Kind: workflow.ConnectionMain,
						Source: workflow.Endpoint{NodeID: "start", Port: "main"}, Target: workflow.Endpoint{NodeID: "ask", Port: "main"}}},
					PinData:  map[string][]workflow.Item{"Start": {{JSON: map[string]any{"n": 1}}, {JSON: map[string]any{"n": 2}}, {JSON: map[string]any{"n": 3}}}},
					Settings: map[string]any{},
				}, catalog)
				if err != nil {
					t.Fatalf("Compile() error = %v", err)
				}
				request := engine.Request{Credentials: credentials}
				request.Execution.ResumeFormURL = sendAndWaitPageURL
				before := 0
				if test.asked != nil {
					before = test.asked()
				}
				_, err = engine.NewRunner(executors).Run(context.Background(), ir, request)
				var suspend *engine.SuspendError
				if !errors.As(err, &suspend) {
					t.Fatalf("Run() error = %v, want the run paused", err)
				}
				var checkpoint engine.Checkpoint
				if err := json.Unmarshal(suspend.Checkpoint, &checkpoint); err != nil {
					t.Fatalf("checkpoint: %v", err)
				}
				if waiting := len(checkpoint.Input["main"]); waiting != 3 || checkpoint.Partial != nil {
					t.Errorf("paused for %d items (one item at a time: %v), want once for the three", waiting, checkpoint.Partial != nil)
				}
				if test.asked != nil && test.asked()-before != 1 {
					t.Errorf("asked %d times, want once", test.asked()-before)
				}
			})
		}
	}
}

// The mail is out once the server has taken it, so a server that then hangs up
// without a goodbye is no failure: failing the node threw the run away behind
// the link in the mail, a retry asked again, and a node that continues on an
// error went on with nobody asked. The one answer ends the node, however many
// items it was given.
func TestAQuestionTheServerTookIsAskedOnce(t *testing.T) {
	for name, settings := range map[string]map[string]any{
		"as it is":              nil,
		"retries":               {"retryOnFail": true, "maxTries": float64(3), "waitBetweenTries": float64(0)},
		"continues on an error": {"onError": "continueRegularOutput"},
	} {
		t.Run(name, func(t *testing.T) {
			server := startFakeMailSMTP(t)
			server.hangsUp.Store(true)
			site := newSendAndWaitSite(t, map[string]engine.Executor{
				nodes.EmailSendExecutorID: emailWithCredentials{inner: nodes.NewEmailSendExecutor(localPolicy()), server: server},
				nodes.SplitOutExecutorID: engine.ExecutorFunc(func(context.Context, workflow.IRNode, workflow.NodeInput, engine.Request) (workflow.NodeOutput, error) {
					return workflow.NodeOutput{{{JSON: map[string]any{"n": 1}}, {JSON: map[string]any{"n": 2}}, {JSON: map[string]any{"n": 3}}}}, nil
				}),
			})
			executionID := site.queueNode(t, workflow.Node{ID: "gmail", Name: "Send Email", Type: nodes.EmailSendNodeType, TypeVersion: workflow.V(1),
				Parameters: emailQuestion(nil), Settings: settings, Credentials: map[string]string{nodes.SMTPCredentialType: "cred"}},
				&workflow.Node{ID: "items", Name: "Items", Type: nodes.SplitOutNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"fieldToSplitOut": "x"}})
			site.runUntil(t, executionID, execution.StatusWaiting)

			_, body := question(t, server)
			_, link, _ := strings.Cut(body, `href="`)
			link, _, _ = strings.Cut(link, `"`)
			if recorded := site.visit(t, http.MethodPost, link, url.Values{"approved": {"true"}}); recorded.Code != http.StatusOK {
				t.Fatalf("answer = %d %s", recorded.Code, recorded.Body)
			}
			if data := answer(t, site, executionID); data["approved"] != true {
				t.Errorf("data = %#v, want approved", data)
			}
			if sent := server.delivered(); len(sent) != 1 {
				t.Errorf("sent %d mails, want the question once", len(sent))
			}
		})
	}
}
