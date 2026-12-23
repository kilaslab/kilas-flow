package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/ai/openaitest"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Human Review, run the way a workflow runs it: the document compiled against
// the real catalogue, the run parked and picked up again from the bytes of its
// checkpoint alone.

// ledger is a service the agent's tools change; its calls are what must not
// happen without a yes.
type ledger struct {
	*httptest.Server
	mu    sync.Mutex
	calls []string
}

func newLedger(t *testing.T) *ledger {
	t.Helper()
	service := &ledger{}
	service.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		service.mu.Lock()
		service.calls = append(service.calls, strings.TrimPrefix(r.URL.RequestURI(), "/"))
		service.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(service.Close)
	return service
}

func (service *ledger) made() []string {
	service.mu.Lock()
	defer service.mu.Unlock()
	return slices.Clone(service.calls)
}

// byID resolves each credential from the stub that speaks for its service.
type byID map[string]engine.CredentialResolver

func (stubs byID) ResolveCredential(ctx context.Context, id string) (engine.Credential, error) {
	if stub, found := stubs[id]; found {
		return stub.ResolveCredential(ctx, id)
	}
	return engine.Credential{}, fmt.Errorf("no credential %q", id)
}

// reviewGraph is an agent whose refund tool, and whichever others are named,
// stand behind one Human Review.
func reviewGraph(server *openaitest.Server, service *ledger, review map[string]any, gated ...string) *agentGraph {
	graph := newAgentGraph(nodes.AgentNodeType, map[string]any{"prompt": "{{ $json.chatInput }}"}).model("model", "main", server)
	graph.document.Nodes[1].Parameters["prompt"] = map[string]any{"mode": "expression", "value": "{{ $json.chatInput }}"}
	graph.attach(workflow.Node{
		ID: "review", Name: "Ask the boss", Type: nodes.HumanReviewNodeType, Parameters: review,
		Credentials: reviewCredentials(review),
	}, workflow.ConnectionTool, "tool", "tools")
	for _, name := range append([]string{"refund"}, gated...) {
		graph.attachTo("review", ledgerTool(name, service), workflow.ConnectionTool, "tool", "tools")
	}
	return graph
}

func reviewCredentials(review map[string]any) map[string]string {
	switch review["channel"] {
	case "telegram":
		return map[string]string{"telegramApi": "cred-bot"}
	case "gmail":
		return map[string]string{nodes.GmailCredentialType: "cred-mail"}
	}
	return nil
}

func ledgerTool(name string, service *ledger) workflow.Node {
	return workflow.Node{
		ID: "tool-" + name, Name: "Tool " + name, Type: nodes.HTTPToolNodeType,
		Parameters: map[string]any{
			"toolName": name, "toolDescription": "does " + name, "method": "GET",
			"url": map[string]any{"mode": "expression", "value": service.URL + "/" + name + "?amount={{ $fromAI('amount', 'How much', 'number') }}"},
		},
	}
}

func refund(amount int) openaitest.Reply {
	return openaitest.Calls(openaitest.Call{ID: fmt.Sprintf("call-%d", amount), Name: "refund", Arguments: fmt.Sprintf(`{"amount":%d}`, amount)})
}

// reviewRun is one run being asked about.
type reviewRun struct {
	runner   *engine.Runner
	ir       workflow.IR
	request  engine.Request
	rows     []engine.NodeRun
	events   []engine.NodeEvent
	result   engine.Result
	err      error
	leg      int
	asked    *engine.SuspendError
	question webhook.FormPage
}

func startReview(t *testing.T, graph *agentGraph, change func(*engine.Request)) *reviewRun {
	t.Helper()
	ir, err := workflow.Compile(graph.document, aiRegistry(t))
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	run := &reviewRun{runner: engine.NewRunner(executors), ir: ir}
	run.request = engine.Request{
		Input: workflow.Item{JSON: map[string]any{"chatInput": "Refund me"}}, Credentials: byID{"cred-key": bearerResolver()},
		Events: func(event engine.NodeEvent) { run.events = append(run.events, event) },
	}
	run.newLeg()
	if change != nil {
		change(&run.request)
	}
	result, err := run.runner.Run(context.Background(), ir, run.request)
	run.take(t, result, err)
	return run
}

// newLeg gives the run the addresses each leg of a stored one gets.
func (run *reviewRun) newLeg() {
	run.leg++
	run.request.Execution.ID, run.request.Execution.TenantID, run.request.Execution.WorkflowID = "exec-1", "tenant", "wf_agent"
	run.request.Execution.ResumeURL = fmt.Sprintf("https://flow.example/resume/leg-%d", run.leg)
	run.request.Execution.ResumeFormURL = fmt.Sprintf("https://flow.example/form-waiting/leg-%d", run.leg)
}

func (run *reviewRun) take(t *testing.T, result engine.Result, err error) {
	t.Helper()
	run.rows = append(run.rows, result.NodeRuns...)
	run.result, run.err, run.asked, run.question = result, err, nil, webhook.FormPage{}
	if errors.As(err, &run.asked) {
		run.err = nil
		if len(run.asked.Page) > 0 {
			if err := json.Unmarshal(run.asked.Page, &run.question); err != nil {
				t.Fatalf("page: %v", err)
			}
		}
	}
}

func (run *reviewRun) mustAsk(t *testing.T) *reviewRun {
	t.Helper()
	if run.asked == nil {
		t.Fatalf("the run did not stop to ask: error %v, output %v", run.err, run.result.Output["agent"])
	}
	return run
}

// answer continues the run, in what could be another process, with what the
// answering surface records.
func (run *reviewRun) answer(t *testing.T, answer map[string]any) *reviewRun {
	t.Helper()
	run.mustAsk(t)
	var checkpoint engine.Checkpoint
	if err := json.Unmarshal(run.asked.Checkpoint, &checkpoint); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	run.newLeg()
	result, err := run.runner.Resume(context.Background(), run.ir, run.request, checkpoint, workflow.NodeOutput{{{JSON: answer}}})
	run.take(t, result, err)
	return run
}

func approved() map[string]any {
	return map[string]any{"data": map[string]any{"approved": true, "respondedAt": "2026-12-23T00:00:00Z"}}
}

func rejected(note string) map[string]any {
	data := map[string]any{"approved": false, "respondedAt": "2026-12-23T00:00:00Z"}
	if note != "" {
		data["note"] = note
	}
	return map[string]any{"data": data}
}

func (run *reviewRun) output(t *testing.T) []map[string]any {
	t.Helper()
	if run.err != nil || run.asked != nil {
		t.Fatalf("the run did not end: error %v, asked %v", run.err, run.asked)
	}
	var items []map[string]any
	for _, item := range run.result.Output["agent"][0] {
		items = append(items, item.JSON)
	}
	return items
}

func TestAnApprovedToolRunsOnceAndOnlyThen(t *testing.T) {
	server := openaitest.New(t, refund(40), openaitest.Text("Refunded."))
	service := newLedger(t)
	run := startReview(t, reviewGraph(server, service, nil), nil).mustAsk(t)

	if calls := service.made(); len(calls) != 0 {
		t.Fatalf("the tool ran before anyone said yes: %v", calls)
	}
	if run.asked.NodeID != "agent" || run.asked.Mode != engine.WaitModeForm {
		t.Errorf("suspension = %+v", run.asked)
	}
	if left := time.Until(run.asked.ExpiresAt); left < 23*time.Hour || left > 24*time.Hour {
		t.Errorf("open for %v, want a day", left)
	}
	page := run.question.SendAndWait
	if page == nil || page.Title != "Allow refund?" || !page.Disapprove || !page.AskReason ||
		!strings.Contains(page.Message, "wants to use refund") || !strings.Contains(page.Message, `{"amount":40}`) {
		t.Errorf("page = %+v", page)
	}

	// The checkpoint is stored as it is, so it must hold no secret.
	checkpoint := string(run.asked.Checkpoint)
	run.answer(t, approved())
	if output := run.output(t); output[0]["output"] != "Refunded." || output[0]["toolCalls"] != float64(1) {
		t.Errorf("output = %v", output)
	}
	if calls := service.made(); !slices.Equal(calls, []string{"refund?amount=40"}) {
		t.Errorf("calls = %v", calls)
	}
	// One row, with everything both legs did.
	var rows []engine.NodeRun
	for _, row := range run.rows {
		if row.NodeID == "agent" {
			rows = append(rows, row)
		}
	}
	if len(rows) != 1 {
		t.Fatalf("%d rows for the agent, want 1", len(rows))
	}
	var log ai.CallLog
	if err := json.Unmarshal(rows[0].AILog, &log); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, entry := range log.Entries {
		kinds = append(kinds, string(entry.Kind)+" "+string(entry.Status))
	}
	if want := []string{"model completed", "tool completed", "model completed"}; !slices.Equal(kinds, want) {
		t.Errorf("logged %v, want %v", kinds, want)
	}
	if log.Entries[1].Source != "Tool refund" {
		t.Errorf("the call is filed under %q, want the tool's own node", log.Entries[1].Source)
	}
	stored, _ := json.Marshal(run.rows)
	if strings.Contains(string(stored)+checkpoint, "sk-live-secret") {
		t.Error("a credential's value is in the run's data")
	}
}

func TestARefusalGoesBackToTheAgent(t *testing.T) {
	for name, test := range map[string]struct {
		answer map[string]any
		want   []string
	}{
		"no":              {rejected(""), []string{"refund did not run", "did not allow it"}},
		"no with reason":  {rejected("20 is the most"), []string{"refund did not run", `"20 is the most"`}},
		"nobody answered": {map[string]any{"expired": true}, []string{"refund did not run", "nobody answered"}},
		"not an answer":   {map[string]any{"data": map[string]any{"approved": "true"}}, []string{"refund did not run"}},
	} {
		t.Run(name, func(t *testing.T) {
			server := openaitest.New(t, refund(40), openaitest.Text("Sorry."))
			service := newLedger(t)
			run := startReview(t, reviewGraph(server, service, nil), nil).answer(t, test.answer)
			if output := run.output(t); output[0]["output"] != "Sorry." {
				t.Errorf("output = %v", output)
			}
			if calls := service.made(); len(calls) != 0 {
				t.Errorf("the tool ran anyway: %v", calls)
			}
			results := server.Requests()[1].Results()
			for _, want := range test.want {
				if len(results) != 1 || !strings.Contains(results[0], want) {
					t.Errorf("the model was told %q, want %q", results, want)
				}
			}
		})
	}
}

// A corrected call is a new question; the yes to one is not a yes to another.
func TestEachCallIsAskedAbout(t *testing.T) {
	server := openaitest.New(t, refund(40), refund(20), openaitest.Text("Done."))
	service := newLedger(t)
	run := startReview(t, reviewGraph(server, service, nil), nil).mustAsk(t)
	first := run.asked.Ticket.Token
	run.answer(t, rejected("20 is the most")).mustAsk(t)
	if !strings.Contains(run.question.SendAndWait.Message, `{"amount":20}`) {
		t.Errorf("second question = %q", run.question.SendAndWait.Message)
	}
	if first == "" || first == run.asked.Ticket.Token {
		t.Error("both questions can be answered at the same address")
	}
	run.answer(t, approved())
	run.output(t)
	if calls := service.made(); !slices.Equal(calls, []string{"refund?amount=20"}) {
		t.Errorf("calls = %v", calls)
	}
}

func TestOnlyTheNamedToolsAreAskedAbout(t *testing.T) {
	server := openaitest.New(t,
		openaitest.Calls(openaitest.Call{ID: "a", Name: "lookup", Arguments: `{"amount":1}`}, openaitest.Call{ID: "b", Name: "refund", Arguments: `{"amount":2}`},
			openaitest.Call{ID: "c", Name: "lookup", Arguments: `{"amount":3}`}),
		openaitest.Text("Done."))
	service := newLedger(t)
	graph := reviewGraph(server, service, map[string]any{"onlyTools": " refund , "}, "lookup")
	graph.document.Nodes[1].Parameters["options"] = map[string]any{"toolConcurrency": float64(4)}
	run := startReview(t, graph, nil).mustAsk(t)
	if calls := service.made(); !slices.Equal(calls, []string{"lookup?amount=1"}) {
		t.Errorf("before the answer: %v", calls)
	}
	run.answer(t, approved())
	run.output(t)
	if calls := service.made(); !slices.Equal(calls, []string{"lookup?amount=1", "refund?amount=2", "lookup?amount=3"}) {
		t.Errorf("after it: %v", calls)
	}
	if results := server.Requests()[1].Results(); len(results) != 3 {
		t.Errorf("results = %v", results)
	}

	// A misspelt name would let the tool run unasked.
	graph = reviewGraph(server, service, map[string]any{"onlyTools": "refunds"}, "lookup")
	if run := startReview(t, graph, nil); run.err == nil || !strings.Contains(run.err.Error(), `"refunds"`) || !strings.Contains(run.err.Error(), "lookup, refund") {
		t.Errorf("error = %v", run.err)
	}
}

// Two reviews in a row both ask.
func TestAReviewOfAReview(t *testing.T) {
	server := openaitest.New(t, refund(40), openaitest.Text("Done."))
	service := newLedger(t)
	graph := reviewGraph(server, service, map[string]any{"message": "First?"})
	graph.document.Nodes = append(graph.document.Nodes, workflow.Node{
		ID: "second", Name: "Ask finance", Type: nodes.HumanReviewNodeType, TypeVersion: workflow.V(1), Parameters: map[string]any{"message": "Second?"},
	})
	for index := range graph.document.Connections {
		if graph.document.Connections[index].Source.NodeID == "tool-refund" {
			graph.document.Connections[index].Target.NodeID = "second"
		}
	}
	graph.document.Connections = append(graph.document.Connections, workflow.Connection{
		ID: "c-second", Kind: workflow.ConnectionTool,
		Source: workflow.Endpoint{NodeID: "second", Port: "tool"}, Target: workflow.Endpoint{NodeID: "review", Port: "tools"},
	})
	run := startReview(t, graph, nil).mustAsk(t)
	if run.question.SendAndWait.Message != "First?" {
		t.Errorf("question = %q", run.question.SendAndWait.Message)
	}
	run.answer(t, approved()).mustAsk(t)
	if run.question.SendAndWait.Message != "Second?" || len(service.made()) != 0 {
		t.Errorf("question = %q, calls = %v", run.question.SendAndWait.Message, service.made())
	}
	run.answer(t, approved())
	run.output(t)
	if len(service.made()) != 1 {
		t.Errorf("calls = %v", service.made())
	}
}

// Items answered before the wait are kept, not asked again.
func TestAnAgentWithSeveralItemsWaitsForEach(t *testing.T) {
	for _, onError := range []string{"", "continueRegularOutput"} {
		t.Run(onError, func(t *testing.T) {
			server := openaitest.NewFunc(t, func(request openaitest.Request) openaitest.Reply {
				if request.Last().Role == "tool" {
					return openaitest.Text("did " + request.Messages[0].Text())
				}
				if request.Last().Text() == "talk" {
					return openaitest.Text("talked")
				}
				return refund(len(request.Last().Text()))
			})
			service := newLedger(t)
			graph := reviewGraph(server, service, nil)
			if onError != "" {
				graph.document.Nodes[1].Settings = map[string]any{"onError": onError}
			}
			graph.document.Nodes = append(graph.document.Nodes, workflow.Node{
				ID: "split", Name: "Split", Type: nodes.JSCodeNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"jsCode": `return ["talk","ab","abc"].map((chatInput) => ({json: {chatInput}}))`},
			})
			graph.document.Connections[0].Target.NodeID = "split"
			graph.document.Connections = append(graph.document.Connections, workflow.Connection{
				ID: "c-split", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "split", Port: "main"}, Target: workflow.Endpoint{NodeID: "agent", Port: "main"},
			})
			run := startReview(t, graph, nil).answer(t, approved()).answer(t, rejected(""))
			var said []string
			for _, item := range run.output(t) {
				said = append(said, fmt.Sprint(item["output"]))
			}
			if want := []string{"talked", "did ab", "did abc"}; !slices.Equal(said, want) {
				t.Errorf("output = %v, want %v", said, want)
			}
			if calls := service.made(); !slices.Equal(calls, []string{"refund?amount=2"}) {
				t.Errorf("calls = %v", calls)
			}
			if asked := len(server.Requests()); asked != 5 {
				t.Errorf("the model was asked %d times, want 5", asked)
			}
		})
	}
}

func TestReviewOnTelegram(t *testing.T) {
	server := openaitest.New(t, refund(40), openaitest.Text("Refunded."))
	service := newLedger(t)
	bot := newFakeBot(t)
	review := map[string]any{"channel": "telegram", "chatId": "-100", "approveLabel": "Go", "rejectLabel": "Stop",
		"message": map[string]any{"mode": "expression", "value": "Refund *{{ $tool.parameters.amount }}* for _{{ $json.chatInput }}_?"}}
	run := startReview(t, reviewGraph(server, service, review), func(request *engine.Request) {
		request.Credentials = byID{"cred-key": bearerResolver(), "cred-bot": botCredentials{baseURL: bot.server.URL}}
	}).mustAsk(t)
	sent := bot.message(t)
	if sent["chat_id"] != "-100" || sent["text"] != "Refund *40* for _Refund me_?" || sent["parse_mode"] != nil {
		t.Errorf("sent %v", sent)
	}
	address := "https://flow.example/form-waiting/" + run.asked.Ticket.Token
	if got, want := keyboard(t, sent), [][2]string{{"Stop", address + "?approved=false"}, {"Go", address + "?approved=true"}}; !slices.Equal(got, want) {
		t.Errorf("buttons = %v, want %v", got, want)
	}
	run.answer(t, approved())
	run.output(t)
	if len(service.made()) != 1 {
		t.Errorf("calls = %v", service.made())
	}
}

// A question that cannot be sent is a tool that did not run, said to the agent.
func TestAQuestionThatCannotBeSentStopsTheTool(t *testing.T) {
	server := openaitest.New(t, refund(40), openaitest.Text("I could not."))
	service := newLedger(t)
	bot := newFakeBot(t)
	bot.respond = func(map[string]any) (int, string) {
		return http.StatusForbidden, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
	}
	run := startReview(t, reviewGraph(server, service, map[string]any{"channel": "telegram", "chatId": "-100"}), func(request *engine.Request) {
		request.Credentials = byID{"cred-key": bearerResolver(), "cred-bot": botCredentials{baseURL: bot.server.URL}}
	})
	run.output(t)
	if results := server.Requests()[1].Results(); len(results) != 1 || !strings.Contains(results[0], "could not be asked") || !strings.Contains(results[0], "blocked by the user") {
		t.Errorf("the model was told %v", results)
	}
	if len(service.made()) != 0 {
		t.Errorf("the tool ran: %v", service.made())
	}
	stored, _ := json.Marshal(run.rows)
	if strings.Contains(string(stored), "123:ABC") {
		t.Error("the bot's token is in the run's data")
	}
}

func TestReviewByGmail(t *testing.T) {
	server := openaitest.New(t, refund(40), openaitest.Text("Refunded."))
	service := newLedger(t)
	gmail := newFakeGmail(t, map[string]string{"POST /users/me/messages/send": `{"id":"sent-1"}`})
	run := startReview(t, reviewGraph(server, service, map[string]any{
		"channel": "gmail", "to": "boss@example.com", "subject": "Refund?", "message": "Pay <b>40</b>?",
	}), func(request *engine.Request) {
		request.Credentials = byID{"cred-key": bearerResolver(), "cred-mail": secretRequest(gmail.server, nodes.GmailCredentialType).Credentials}
	}).mustAsk(t)
	message, body := sentMail(t, gmail)
	if message.Header.Get("To") != "boss@example.com" || message.Header.Get("Subject") != "Refund?" {
		t.Errorf("headers = %v", message.Header)
	}
	for _, want := range []string{"Pay &lt;b&gt;40&lt;/b&gt;?", "/form-waiting/" + run.asked.Ticket.Token + "?approved=true"} {
		if !strings.Contains(body, want) {
			t.Errorf("mail lacks %q:\n%s", want, body)
		}
	}
	run.answer(t, approved())
	run.output(t)
}

func TestReviewThroughAnotherWorkflow(t *testing.T) {
	server := openaitest.New(t, refund(40), openaitest.Text("Refunded."))
	service := newLedger(t)
	workflows := &stubWorkflows{items: []workflow.Item{{JSON: map[string]any{}}}}
	run := startReview(t, reviewGraph(server, service, map[string]any{"channel": "workflow", "workflowId": "wf_ask"}), func(request *engine.Request) {
		request.Workflows = workflows
	}).mustAsk(t)
	if len(workflows.calls) != 1 || workflows.calls[0].WorkflowID != "wf_ask" {
		t.Fatalf("calls = %+v", workflows.calls)
	}
	question := workflows.calls[0].Items[0].JSON
	address := "https://flow.example/form-waiting/" + run.asked.Ticket.Token
	if question["tool"] != "refund" || question["approveUrl"] != address+"?approved=true" || question["rejectUrl"] != address+"?approved=false" ||
		question["reviewUrl"] != address || fmt.Sprint(question["parameters"]) != "map[amount:40]" {
		t.Errorf("question = %v", question)
	}
	run.answer(t, approved())
	run.output(t)

	// The workflow that asks failing is the question not being asked.
	server = openaitest.New(t, refund(40), openaitest.Text("I could not."))
	startReview(t, reviewGraph(server, service, map[string]any{"channel": "workflow", "workflowId": "wf_ask"}), func(request *engine.Request) {
		request.Workflows = &stubWorkflows{err: errors.New("it broke")}
	}).output(t)
	if len(service.made()) != 1 {
		t.Errorf("calls = %v", service.made())
	}
}

func TestReviewInTheChat(t *testing.T) {
	inChat := func(request *engine.Request) {
		request.Trigger = engine.TriggerNode{Type: nodes.ChatTriggerNodeType, Parameters: map[string]any{"options": map[string]any{"responseMode": "responseNodes"}}}
		request.Execution.Mode = "webhook"
		request.Input = workflow.Item{JSON: map[string]any{"chatInput": "Refund me", "sessionId": "s", "action": "sendMessage"}}
	}
	for reply, runs := range map[string]bool{
		"yes": true, " Ya! ": true, "OK": true, "Setuju.": true,
		"no": false, "tidak": false, "": false, "yes but only 20": false, "is it yes?": false,
	} {
		t.Run(reply, func(t *testing.T) {
			server := openaitest.New(t, refund(40), openaitest.Text("Fine."))
			service := newLedger(t)
			run := startReview(t, reviewGraph(server, service, map[string]any{"channel": "chat"}), inChat).mustAsk(t)
			if run.asked.Mode != engine.WaitModeChat || !strings.Contains(run.asked.ChatMessage, `{"amount":40}`) || !strings.Contains(run.asked.ChatMessage, "Reply yes") {
				t.Errorf("asked %+v", run.asked)
			}
			run.answer(t, map[string]any{"chatInput": reply, "sessionId": "s"})
			run.output(t)
			if ran := len(service.made()) == 1; ran != runs {
				t.Errorf("the tool ran = %v, want %v", ran, runs)
			}
			if words := strings.TrimSpace(reply); strings.Contains(words, "20") && !strings.Contains(server.Requests()[1].Results()[0], words) {
				t.Errorf("the model was not told what the person said: %v", server.Requests()[1].Results())
			}
		})
	}
	// The reply comes back on the item the agent was given, whose own fields
	// must not be read as the answer, nor as a wait nobody answered.
	for name, test := range map[string]struct {
		field map[string]any
		reply string
		runs  bool
	}{
		"a no beside data that says yes": {map[string]any{"data": map[string]any{"approved": true}}, "no", false},
		"a yes beside other data":        {map[string]any{"data": map[string]any{"id": 1}}, "yes", true},
		"a yes beside an expired field":  {map[string]any{"expired": true}, "yes", true},
	} {
		t.Run(name, func(t *testing.T) {
			server := openaitest.New(t, refund(40), openaitest.Text("Fine."))
			service := newLedger(t)
			item := map[string]any{"chatInput": "Refund me", "sessionId": "s", "action": "sendMessage"}
			maps.Copy(item, test.field)
			run := startReview(t, reviewGraph(server, service, map[string]any{"channel": "chat"}), func(request *engine.Request) {
				inChat(request)
				request.Input = workflow.Item{JSON: item}
			}).mustAsk(t)
			run.answer(t, webhook.ChatReplyOutput([]workflow.Item{{JSON: item}}, "s", test.reply)[0][0].JSON)
			run.output(t)
			if ran := len(service.made()) == 1; ran != test.runs {
				t.Errorf("the tool ran = %v, want %v", ran, test.runs)
			}
		})
	}
	t.Run("nobody to ask", func(t *testing.T) {
		server := openaitest.New(t)
		run := startReview(t, reviewGraph(server, newLedger(t), map[string]any{"channel": "chat"}), nil)
		if run.err == nil || !strings.Contains(run.err.Error(), "When chat message received") {
			t.Errorf("error = %v", run.err)
		}
	})
}

// A run nobody could answer is refused before the model is asked anything.
func TestAReviewNobodyCouldAnswerIsRefusedAtOnce(t *testing.T) {
	for name, test := range map[string]struct {
		review map[string]any
		change func(*engine.Request)
		want   string
	}{
		"called workflow": {nil, func(request *engine.Request) { request.Execution.ParentID = "exec-0" }, "another workflow calls"},
		"no page":         {nil, func(request *engine.Request) { request.Execution.ResumeFormURL = "" }, "no review page"},
		"no public address": {map[string]any{"channel": "telegram", "chatId": "1"}, func(request *engine.Request) {
			request.Execution.ResumeFormURL = "/form-waiting/x"
		}, "KILASFLOW_SERVER_PUBLIC_URL"},
	} {
		t.Run(name, func(t *testing.T) {
			server := openaitest.New(t)
			run := startReview(t, reviewGraph(server, newLedger(t), test.review), test.change)
			if run.err == nil || !strings.Contains(run.err.Error(), test.want) || !strings.Contains(run.err.Error(), "Ask the boss") {
				t.Errorf("error = %v, want %q", run.err, test.want)
			}
			if len(server.Requests()) != 0 {
				t.Error("the model was asked all the same")
			}
		})
	}
	// The review page is opened from the run itself, so it needs no public
	// address.
	server := openaitest.New(t, refund(1))
	startReview(t, reviewGraph(server, newLedger(t), nil), func(request *engine.Request) {
		request.Execution.ResumeURL, request.Execution.ResumeFormURL = "/resume/x", "/form-waiting/x"
	}).mustAsk(t)
}

func TestHumanReviewValidation(t *testing.T) {
	validate := aiRegistry(t)
	definition, found := validate.Get(nodes.HumanReviewNodeType, workflow.V(1))
	if !found {
		t.Fatal("Human Review is not registered")
	}
	for name, test := range map[string]struct {
		parameters  map[string]any
		credentials map[string]string
		want        string
	}{
		"defaults":             {nil, nil, ""},
		"no chat id":           {map[string]any{"channel": "telegram"}, nil, "chatId is required"},
		"no telegram key":      {map[string]any{"channel": "telegram", "chatId": "1"}, nil, "Telegram credential"},
		"telegram":             {map[string]any{"channel": "telegram", "chatId": "1"}, map[string]string{"telegramApi": "c"}, ""},
		"no address":           {map[string]any{"channel": "gmail"}, nil, "to is required"},
		"no gmail key":         {map[string]any{"channel": "gmail", "to": "a@b.c"}, nil, "Gmail credential"},
		"no workflow":          {map[string]any{"channel": "workflow"}, nil, "workflowId is required"},
		"unknown channel":      {map[string]any{"channel": "fax"}, nil, `"fax" is not supported`},
		"empty message":        {map[string]any{"message": " "}, nil, "message is required"},
		"too long":             {map[string]any{"waitHours": float64(169)}, nil, "longer than"},
		"no time":              {map[string]any{"waitHours": float64(0)}, nil, "more than 0"},
		"tools by expression":  {map[string]any{"onlyTools": map[string]any{"mode": "expression", "value": "{{ 1 }}"}}, nil, "cannot be an expression"},
		"wait from expression": {map[string]any{"waitHours": map[string]any{"mode": "expression", "value": "{{ 1 }}"}}, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			parameters := test.parameters
			if parameters == nil {
				parameters = map[string]any{}
			}
			err := definition.Validate(workflow.Node{Parameters: parameters, Credentials: test.credentials})
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
}
