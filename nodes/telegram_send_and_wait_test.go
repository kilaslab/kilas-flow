package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
	"github.com/kilaslab/kilas-flow/packs/telegram"
)

// The Telegram pack's send and wait: the one operation of a declarative node
// the server's own Go runs, because it suspends the run.

// fakeBot is a stub Bot API that records every call.
type fakeBot struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []botCall
	answer string
	// respond, when set, answers each call in place of answer, with the
	// HTTP status the Bot API would use.
	respond func(body map[string]any) (int, string)
}

type botCall struct {
	path string
	body map[string]any
}

func newFakeBot(t *testing.T) *fakeBot {
	t.Helper()
	bot := &fakeBot{answer: `{"ok":true,"result":{"message_id":5}}`}
	bot.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		bot.mu.Lock()
		bot.calls = append(bot.calls, botCall{path: r.URL.Path, body: body})
		answer, status := bot.answer, http.StatusOK
		if bot.respond != nil {
			status, answer = bot.respond(body)
		}
		bot.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(bot.server.Close)
	return bot
}

func (bot *fakeBot) sent(t *testing.T) []botCall {
	t.Helper()
	bot.mu.Lock()
	defer bot.mu.Unlock()
	return append([]botCall(nil), bot.calls...)
}

// the one sendMessage the node made.
func (bot *fakeBot) message(t *testing.T) map[string]any {
	t.Helper()
	calls := bot.sent(t)
	if len(calls) != 1 || calls[0].path != "/bot123:ABC/sendMessage" {
		t.Fatalf("calls = %#v, want one sendMessage", calls)
	}
	return calls[0].body
}

// keyboard reads the message's one row of buttons as label → url pairs.
func keyboard(t *testing.T, body map[string]any) [][2]string {
	t.Helper()
	markup, _ := body["reply_markup"].(map[string]any)
	rows, _ := markup["inline_keyboard"].([]any)
	if len(rows) != 1 {
		t.Fatalf("reply_markup = %#v, want one row of buttons", body["reply_markup"])
	}
	var buttons [][2]string
	for _, entry := range rows[0].([]any) {
		button := entry.(map[string]any)
		if len(button) != 2 {
			t.Errorf("button = %#v, want text and url only", button)
		}
		buttons = append(buttons, [2]string{button["text"].(string), button["url"].(string)})
	}
	return buttons
}

type botCredentials struct{ baseURL string }

func (stub botCredentials) ResolveCredential(context.Context, string) (engine.Credential, error) {
	return engine.Credential{
		ID: "cred-bot", Name: "Bot", Type: telegram.CredentialType,
		Fields: map[string]string{"accessToken": "123:ABC", "baseUrl": stub.baseURL},
	}, nil
}

type telegramPack struct {
	definitions *node.Registry
	executor    engine.Executor
}

// installTelegram registers the pack on the interpreter as the server
// composes it, with its native operation installed.
func installTelegram(t *testing.T) telegramPack {
	t.Helper()
	definitions := node.NewRegistry()
	routes := routing.NewRegistry()
	executors := engine.NewRegistry()
	if err := nodes.RegisterRoutingExecutor(executors, localPolicy(), routes, definitions); err != nil {
		t.Fatalf("RegisterRoutingExecutor() error = %v", err)
	}
	if err := telegram.Register(definitions, routes, executors, loadoptions.NewResolver(localPolicy(), 0)); err != nil {
		t.Fatalf("telegram.Register() error = %v", err)
	}
	executor, _ := executors.Lookup(routing.ExecutorID)
	return telegramPack{definitions: definitions, executor: executor}
}

func (pack telegramPack) node(t *testing.T, parameters map[string]any) workflow.IRNode {
	t.Helper()
	definition, found := pack.definitions.Lookup(telegram.NodeType, workflow.V(1))
	if !found {
		t.Fatal("the Telegram pack did not register")
	}
	merged := map[string]any{"resource": "message", "operation": "sendAndWait", "chatId": "-100200"}
	for key, value := range parameters {
		merged[key] = value
	}
	return workflow.IRNode{
		ID: "telegram", Name: "Telegram", Type: telegram.NodeType, TypeVersion: workflow.V(1),
		Parameters: merged, Credentials: map[string]string{telegram.CredentialType: "cred-bot"}, Definition: definition,
	}
}

// sendAndWait runs the node with the run's page address set, as a stored
// execution has it.
func (pack telegramPack) sendAndWait(t *testing.T, bot *fakeBot, parameters map[string]any) error {
	t.Helper()
	request := engine.Request{Credentials: botCredentials{baseURL: bot.server.URL}}
	request.Execution.ResumeFormURL = sendAndWaitPageURL
	_, err := pack.executor.Execute(context.Background(), pack.node(t, parameters),
		workflow.NodeInput{"main": {{JSON: map[string]any{"order": 7}}, {JSON: map[string]any{"order": 8}}}}, request)
	return err
}

func TestTelegramSendAndWaitSendsDeclineAndApproveButtonsToTheRunsPage(t *testing.T) {
	t.Parallel()
	bot := newFakeBot(t)
	err := installTelegram(t).sendAndWait(t, bot, map[string]any{
		"message":         map[string]any{"mode": "expression", "value": "Ship order {{ $json.order }}?"},
		"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double"}},
	})
	suspend, page := suspended(t, err)
	if suspend.Mode != engine.WaitModeForm || suspend.ExpiresAt.IsZero() {
		t.Errorf("suspension = %s until %v, want a form wait held for the longest allowed", suspend.Mode, suspend.ExpiresAt)
	}
	want := webhook.SendAndWaitPage{ResponseType: "approval", Message: "Ship order 7?",
		ApproveLabel: "✅ Approve", DisapproveLabel: "❌ Decline", Disapprove: true, Attribution: true}
	if *page.SendAndWait != want {
		t.Errorf("page = %+v, want %+v", *page.SendAndWait, want)
	}

	// Once for the node, read against the first item: two items, one message.
	body := bot.message(t)
	if body["chat_id"] != "-100200" || body["parse_mode"] != "Markdown" || body["disable_web_page_preview"] != true {
		t.Errorf("body = %#v, want n8n's sendMessage shape", body)
	}
	if body["text"] != "Ship order 7?\n\n_This message was sent automatically with KilasFlow_" {
		t.Errorf("text = %q, want the message and the attribution line", body["text"])
	}
	buttons := keyboard(t, body)
	wantButtons := [][2]string{{"❌ Decline", sendAndWaitPageURL + "?approved=false"}, {"✅ Approve", sendAndWaitPageURL + "?approved=true"}}
	if len(buttons) != 2 || buttons[0] != wantButtons[0] || buttons[1] != wantButtons[1] {
		t.Errorf("buttons = %v, want %v (decline first, as n8n orders them)", buttons, wantButtons)
	}
}

func TestTelegramSendAndWaitApproveOnlyAndItsLabels(t *testing.T) {
	t.Parallel()
	t.Run("no approval options", func(t *testing.T) {
		bot := newFakeBot(t)
		_, page := suspended(t, installTelegram(t).sendAndWait(t, bot, map[string]any{"message": "Go?"}))
		if page.SendAndWait.Disapprove || page.SendAndWait.ApproveLabel != "Approve" {
			t.Errorf("page = %+v, want approve only, n8n's bare label", *page.SendAndWait)
		}
		if buttons := keyboard(t, bot.message(t)); len(buttons) != 1 || buttons[0] != [2]string{"Approve", sendAndWaitPageURL + "?approved=true"} {
			t.Errorf("buttons = %v, want the approve link alone", buttons)
		}
	})
	t.Run("labels set, attribution off", func(t *testing.T) {
		bot := newFakeBot(t)
		_, page := suspended(t, installTelegram(t).sendAndWait(t, bot, map[string]any{"message": "Go?",
			"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double", "approveLabel": "Yes", "disapproveLabel": "No"}},
			"options":         map[string]any{"appendAttribution": false}}))
		if page.SendAndWait.ApproveLabel != "Yes" || page.SendAndWait.DisapproveLabel != "No" || page.SendAndWait.Attribution {
			t.Errorf("page = %+v", *page.SendAndWait)
		}
		body := bot.message(t)
		if body["text"] != "Go?" {
			t.Errorf("text = %q, want no attribution line", body["text"])
		}
		if buttons := keyboard(t, body); buttons[0][0] != "No" || buttons[1][0] != "Yes" {
			t.Errorf("buttons = %v", buttons)
		}
	})
}

func TestTelegramSendAndWaitFreeTextLinksTheResponseForm(t *testing.T) {
	t.Parallel()
	bot := newFakeBot(t)
	_, page := suspended(t, installTelegram(t).sendAndWait(t, bot, map[string]any{
		"message": "Why?", "responseType": "freeText",
		"options": map[string]any{"messageButtonLabel": "Answer", "responseFormTitle": "Your reason"},
	}))
	if page.SendAndWait.ResponseType != "freeText" || page.Form.Title != "Your reason" ||
		len(page.Form.Fields) != 1 || page.Form.Fields[0].Label != webhook.SendAndWaitResponseField {
		t.Errorf("page = %+v", page)
	}
	if buttons := keyboard(t, bot.message(t)); len(buttons) != 1 || buttons[0] != [2]string{"Answer", sendAndWaitPageURL} {
		t.Errorf("buttons = %v, want the page itself", buttons)
	}
}

func TestTelegramSendAndWaitWaitLimitIsATimer(t *testing.T) {
	t.Parallel()
	bot := newFakeBot(t)
	before := time.Now()
	suspend, _ := suspended(t, installTelegram(t).sendAndWait(t, bot, map[string]any{"message": "Go?",
		"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"resumeAmount": float64(2), "resumeUnit": "hours"}}}}))
	if suspend.Mode == engine.WaitModeForm || suspend.ExpiresAt.Before(before.Add(2*time.Hour-time.Minute)) ||
		suspend.ExpiresAt.After(time.Now().Add(2*time.Hour)) {
		t.Errorf("suspension = %s until %v, want a timer two hours out", suspend.Mode, suspend.ExpiresAt)
	}
}

// Nothing is sent for a question that could never be answered.
func TestTelegramSendAndWaitRefusesBeforeSending(t *testing.T) {
	t.Parallel()
	pack := installTelegram(t)
	for name, parameters := range map[string]map[string]any{
		"no message":    {"message": "  "},
		"no chat":       {"message": "Go?", "chatId": ""},
		"custom form":   {"message": "Go?", "responseType": "customForm"},
		"chat approval": {"message": "Go?", "chatApproval": true},
		"limit passed": {"message": "Go?", "options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{
			"limitType": "atSpecifiedTime", "maxDateAndTime": "2001-01-01T00:00:00Z"}}}},
	} {
		bot := newFakeBot(t)
		err := pack.sendAndWait(t, bot, parameters)
		var suspend *engine.SuspendError
		if err == nil || errors.As(err, &suspend) {
			t.Errorf("%s: error = %v, want refused", name, err)
		}
		if calls := bot.sent(t); len(calls) != 0 {
			t.Errorf("%s: sent %#v, want nothing", name, calls)
		}
	}

	bot := newFakeBot(t)
	request := engine.Request{Credentials: botCredentials{baseURL: bot.server.URL}}
	request.Execution.ResumeFormURL = "/form-waiting/tok-123"
	if _, err := pack.executor.Execute(context.Background(), pack.node(t, map[string]any{"message": "Go?"}), workflow.NodeInput{}, request); err == nil ||
		!strings.Contains(err.Error(), "public URL") || !strings.Contains(err.Error(), "approval links in the message") {
		t.Errorf("a page with no server = %v, want the public URL and the message's links named", err)
	}
	request.Execution.ResumeFormURL = sendAndWaitPageURL
	request.FromAIArguments = map[string]any{}
	if _, err := pack.executor.Execute(context.Background(), pack.node(t, map[string]any{"message": "Go?"}), workflow.NodeInput{}, request); err == nil ||
		!strings.Contains(err.Error(), "agent's tool") {
		t.Errorf("as a tool = %v, want refused", err)
	}
	if calls := bot.sent(t); len(calls) != 0 {
		t.Errorf("sent %#v, want nothing", calls)
	}

	// The Bot API's refusal fails the node; the run does not park on a
	// message that never went.
	bot.answer = `{"ok":false,"description":"Bad Request: chat not found"}`
	request.FromAIArguments = nil
	if _, err := pack.executor.Execute(context.Background(), pack.node(t, map[string]any{"message": "Go?"}), workflow.NodeInput{}, request); err == nil ||
		!strings.Contains(err.Error(), "chat not found") || strings.Contains(err.Error(), "123:ABC") {
		t.Errorf("a refused send = %v, want the API's reason without the token", err)
	}
}

// The interpreter alone does not run a native operation: with no handler
// installed, the node fails by name rather than making some other request.
func TestTelegramSendAndWaitNeedsItsNativeExecutor(t *testing.T) {
	t.Parallel()
	definitions := node.NewRegistry()
	routes := routing.NewRegistry()
	executors := engine.NewRegistry()
	if err := executors.Register(routing.ExecutorID, routing.NewExecutor(localPolicy(), routes, definitions)); err != nil {
		t.Fatal(err)
	}
	if err := telegram.Register(definitions, routes, executors, nil); err != nil {
		t.Fatal(err)
	}
	executor, _ := executors.Lookup(routing.ExecutorID)
	bot := newFakeBot(t)
	pack := telegramPack{definitions: definitions, executor: executor}
	err := pack.sendAndWait(t, bot, map[string]any{"message": "Go?"})
	if err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("error = %v, want the missing native executor named", err)
	}
	if calls := bot.sent(t); len(calls) != 0 {
		t.Errorf("sent %#v, want nothing", calls)
	}
}

func TestTelegramSendAndWaitValidation(t *testing.T) {
	t.Parallel()
	pack := installTelegram(t)
	definition, _ := pack.definitions.Get(telegram.NodeType, workflow.V(1))
	if definition.Validate == nil {
		t.Fatal("the Telegram pack registered no rule of its own")
	}
	validate := func(parameters map[string]any) error {
		merged := map[string]any{"resource": "message", "operation": "sendAndWait", "chatId": "1", "message": "Go?"}
		for key, value := range parameters {
			merged[key] = value
		}
		return definition.Validate(workflow.Node{Parameters: merged})
	}
	if err := validate(nil); err != nil {
		t.Errorf("a plain send and wait = %v", err)
	}
	if err := validate(map[string]any{"responseType": "freeText", "options": map[string]any{"limitWaitTime": map[string]any{
		"values": map[string]any{"resumeAmount": float64(3)}}}}); err != nil {
		t.Errorf("free text with a limit = %v", err)
	}
	for name, parameters := range map[string]map[string]any{
		"custom form":    {"responseType": "customForm"},
		"chat approval":  {"chatApproval": true},
		"empty message":  {"message": ""},
		"negative limit": {"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"resumeAmount": float64(-1)}}}},
		"limit, no time": {"options": map[string]any{"limitWaitTime": map[string]any{"values": map[string]any{"limitType": "atSpecifiedTime"}}}},
	} {
		if err := validate(parameters); err == nil {
			t.Errorf("%s: validated, want refused", name)
		}
	}
	// Other operations are not the rule's business.
	if err := definition.Validate(workflow.Node{Parameters: map[string]any{"resource": "message", "operation": "sendMessage", "chatApproval": true}}); err != nil {
		t.Errorf("sendMessage = %v", err)
	}
}

func TestTelegramToolRefusesSendAndWait(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	routes := routing.NewRegistry()
	executors := engine.NewRegistry()
	if err := nodes.RegisterRoutingExecutor(executors, localPolicy(), routes, catalog); err != nil {
		t.Fatal(err)
	}
	if err := telegram.Register(catalog, routes, executors, nil); err != nil {
		t.Fatal(err)
	}
	if err := nodes.RegisterPackToolForms(catalog); err != nil {
		t.Fatal(err)
	}
	tool, found := catalog.Get(nodes.TelegramToolNodeType, workflow.V(1))
	if !found || tool.Validate == nil {
		t.Fatal("the Telegram tool is not registered with a rule")
	}
	err := tool.Validate(workflow.Node{Parameters: map[string]any{
		"toolDescription": "Asks for approval", "resource": "message", "operation": "sendAndWait", "chatId": "1", "message": "Go?",
	}})
	if err == nil || !strings.Contains(err.Error(), "agent's tool") {
		t.Errorf("error = %v, want a send and wait refused as a tool", err)
	}
}

// --- run by a real durable service -------------------------------------

// credentialed hands the bot's credential to the interpreter, standing in
// for the credential store a deployment resolves it from.
type credentialed struct {
	inner   engine.Executor
	baseURL string
}

func (executor credentialed) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	request.Credentials = botCredentials{baseURL: executor.baseURL}
	return executor.inner.Execute(ctx, ir, input, request)
}

type telegramSite struct {
	ctx     context.Context
	service *engine.Service
	store   *repository.GORMExecutionStore
	catalog *node.Registry
	tenant  repository.TenantScope
	pages   *webhook.FormWaiting
	bot     *fakeBot
	db      *database.DB
}

func newTelegramSite(t *testing.T) telegramSite {
	t.Helper()
	ctx := context.Background()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	bot := newFakeBot(t)
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	routes := routing.NewRegistry()
	interpreter := engine.NewRegistry()
	if err := nodes.RegisterRoutingExecutor(interpreter, localPolicy(), routes, catalog); err != nil {
		t.Fatal(err)
	}
	inner, _ := interpreter.Lookup(routing.ExecutorID)
	if err := executors.Register(routing.ExecutorID, credentialed{inner: inner, baseURL: bot.server.URL}); err != nil {
		t.Fatal(err)
	}
	if err := telegram.Register(catalog, routes, executors, nil); err != nil {
		t.Fatalf("telegram.Register() error = %v", err)
	}
	store := repository.NewExecutionStore(db.DB)
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: store, Catalog: catalog, Runner: engine.NewRunner(executors),
		WorkerID: "worker-1", DefaultTimeout: 30 * time.Second, PublicBaseURL: sendAndWaitBase,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return telegramSite{
		ctx: ctx, service: service, store: store, catalog: catalog, db: db, bot: bot,
		tenant: repository.TenantScope{ID: "tenant-bot"},
		pages:  webhook.NewFormWaiting(service, webhook.Limits{ResponseTimeout: 50 * time.Millisecond}),
	}
}

// start saves Manual → Telegram (send and wait) → Done, runs it until it
// parks, and returns the execution and the buttons' links.
func (site telegramSite) start(t *testing.T, parameters map[string]any) (string, []string) {
	t.Helper()
	merged := map[string]any{"resource": "message", "operation": "sendAndWait", "chatId": "42"}
	for key, value := range parameters {
		merged[key] = value
	}
	link := func(source, target string) workflow.Connection {
		return workflow.Connection{ID: source + "-" + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	document := workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_bot", Name: "Ask in Telegram",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "telegram", Name: "Telegram", Type: telegram.NodeType, TypeVersion: workflow.V(1), Parameters: merged,
				Credentials: map[string]string{telegram.CredentialType: "cred-bot"}},
			{ID: "done", Name: "Done", Type: "kilasflow.noOp", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{link("start", "telegram"), link("telegram", "done")},
		Settings:    map[string]any{},
	}
	saved, err := repository.NewWorkflowStore(site.db.DB).SaveDraft(site.ctx, site.tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	queued, err := site.store.QueueManualLatest(site.ctx, site.tenant, saved.ID, site.catalog, "", json.RawMessage(`{"order":7}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	site.runUntil(t, queued.ID, execution.StatusWaiting)
	var links []string
	for _, button := range keyboard(t, site.bot.message(t)) {
		links = append(links, button[1])
	}
	return queued.ID, links
}

func (site telegramSite) runUntil(t *testing.T, executionID string, want execution.Status) execution.Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, _ = site.service.RunOnce(site.ctx)
		record, err := site.service.Get(site.ctx, site.tenant, executionID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if record.Status == want {
			return record
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %q (error: %s), want %q", record.Status, record.Error, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (site telegramSite) visit(t *testing.T, method, link string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	target := strings.TrimPrefix(link, sendAndWaitBase)
	var request *http.Request
	if form != nil {
		request = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		request = httptest.NewRequest(method, target, nil)
	}
	recorder := httptest.NewRecorder()
	site.pages.ServeHTTP(recorder, request)
	return recorder
}

// answered is the data the Telegram node resumed with.
func (site telegramSite) answered(t *testing.T, executionID string) map[string]any {
	t.Helper()
	record := site.runUntil(t, executionID, execution.StatusSucceeded)
	for _, run := range record.NodeRuns {
		if run.NodeID != "telegram" || len(run.Output) == 0 {
			continue
		}
		var output workflow.NodeOutput
		if err := json.Unmarshal(run.Output, &output); err != nil {
			t.Fatalf("output %s: %v", run.Output, err)
		}
		if len(output) != 1 || len(output[0]) != 1 {
			t.Fatalf("output = %#v, want one item", output)
		}
		data, _ := output[0][0].JSON["data"].(map[string]any)
		if respondedAt, _ := data["respondedAt"].(string); respondedAt == "" || len(output[0][0].JSON) != 1 {
			t.Fatalf("item = %#v, want n8n's {data: {…, respondedAt}}", output[0][0].JSON)
		}
		return data
	}
	t.Fatalf("no completed Telegram run in %#v", record.NodeRuns)
	return nil
}

func TestTelegramSendAndWaitResumesOnTheAnswer(t *testing.T) {
	t.Run("approve", func(t *testing.T) {
		site := newTelegramSite(t)
		executionID, links := site.start(t, map[string]any{"message": map[string]any{"mode": "expression", "value": "Ship order {{ $json.order }}?"},
			"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double"}}})
		wait, err := site.service.ActiveWait(site.ctx, site.tenant, executionID)
		if err != nil {
			t.Fatalf("ActiveWait() error = %v", err)
		}
		page := sendAndWaitBase + engine.FormWaitingPath(wait.ResumeToken)
		if len(links) != 2 || links[0] != page+"?approved=false" || links[1] != page+"?approved=true" {
			t.Fatalf("links = %v, want the wait's own page %s", links, page)
		}

		// Opening a button's link records nothing: Telegram's link preview
		// and any scanner fetch it, and neither presses the page's button.
		shown := site.visit(t, http.MethodGet, links[1], nil)
		if shown.Code != http.StatusOK || !strings.Contains(shown.Body.String(), `name="approved" value="true"`) ||
			!strings.Contains(shown.Body.String(), "Ship order 7?") {
			t.Fatalf("approve link = %d %s", shown.Code, shown.Body)
		}
		site.visit(t, http.MethodGet, links[0], nil)
		if record, _ := site.service.Get(site.ctx, site.tenant, executionID); record.Status != execution.StatusWaiting {
			t.Fatalf("status after opening the links = %q, want still waiting", record.Status)
		}

		if recorded := site.visit(t, http.MethodPost, links[1], url.Values{"approved": {"true"}}); recorded.Code != http.StatusOK {
			t.Fatalf("approve = %d %s", recorded.Code, recorded.Body)
		}
		if data := site.answered(t, executionID); data["approved"] != true {
			t.Errorf("data = %#v, want approved", data)
		}
		// Spent: a second answer, either button, records nothing.
		for _, link := range links {
			if again := site.visit(t, http.MethodPost, link, url.Values{"approved": {"false"}}); again.Code != http.StatusConflict {
				t.Errorf("second answer = %d %s, want 409", again.Code, again.Body)
			}
		}
		if data := site.answered(t, executionID); data["approved"] != true {
			t.Errorf("data after the second answer = %#v, want the first", data)
		}
	})

	t.Run("decline", func(t *testing.T) {
		site := newTelegramSite(t)
		executionID, links := site.start(t, map[string]any{"message": "Ship?",
			"approvalOptions": map[string]any{"values": map[string]any{"approvalType": "double"}}})
		shown := site.visit(t, http.MethodGet, links[0], nil)
		if !strings.Contains(shown.Body.String(), ">❌ Decline<") || strings.Contains(shown.Body.String(), `value="true"`) {
			t.Fatalf("decline link = %s, want the decline button alone", shown.Body)
		}
		if recorded := site.visit(t, http.MethodPost, links[0], url.Values{"approved": {"false"}}); recorded.Code != http.StatusOK {
			t.Fatalf("decline = %d %s", recorded.Code, recorded.Body)
		}
		if data := site.answered(t, executionID); data["approved"] != false {
			t.Errorf("data = %#v, want approved false", data)
		}
	})

	t.Run("approve only refuses a decline", func(t *testing.T) {
		site := newTelegramSite(t)
		executionID, links := site.start(t, map[string]any{"message": "Ship?"})
		if refused := site.visit(t, http.MethodPost, links[0], url.Values{"approved": {"false"}}); refused.Code != http.StatusBadRequest {
			t.Errorf("a decline on an approve-only page = %d, want refused", refused.Code)
		}
		if record, _ := site.service.Get(site.ctx, site.tenant, executionID); record.Status != execution.StatusWaiting {
			t.Errorf("status = %q, want still waiting", record.Status)
		}
	})

	t.Run("free text", func(t *testing.T) {
		site := newTelegramSite(t)
		executionID, links := site.start(t, map[string]any{"message": "Why?", "responseType": "freeText"})
		if len(links) != 1 || strings.Contains(links[0], "approved") {
			t.Fatalf("links = %v, want the page itself", links)
		}
		if form := site.visit(t, http.MethodGet, links[0], nil); !strings.Contains(form.Body.String(), `name="Response" required`) {
			t.Fatalf("free-text page = %s", form.Body)
		}
		if recorded := site.visit(t, http.MethodPost, links[0], url.Values{"Response": {"Because"}}); recorded.Code != http.StatusOK {
			t.Fatalf("answer = %d %s", recorded.Code, recorded.Body)
		}
		if data := site.answered(t, executionID); data["text"] != "Because" {
			t.Errorf("data = %#v, want the text", data)
		}
		if again := site.visit(t, http.MethodPost, links[0], url.Values{"Response": {"Again"}}); again.Code != http.StatusConflict {
			t.Errorf("second answer = %d, want 409", again.Code)
		}
	})
}

// The boot check: every native operation the registered packs declare has a
// handler. Telegram's does; a pack marking one this build never installed is
// refused by name.
func TestCheckRoutingNativesRefusesAnUninstalledNativeOperation(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	routes := routing.NewRegistry()
	executors := engine.NewRegistry()
	if err := nodes.RegisterRoutingExecutor(executors, localPolicy(), routes, catalog); err != nil {
		t.Fatal(err)
	}
	if err := telegram.Register(catalog, routes, executors, nil); err != nil {
		t.Fatal(err)
	}
	if err := nodes.CheckRoutingNatives(executors); err != nil {
		t.Fatalf("CheckRoutingNatives() with the shipped packs = %v", err)
	}
	if err := routes.Register(&routing.Node{Type: "pack.elsewhere", Version: workflow.V(1),
		Cascade: &routing.Cascade{Routes: map[string]map[string]routing.Routing{"message": {"ask": {Native: true}}}}}); err != nil {
		t.Fatal(err)
	}
	err := nodes.CheckRoutingNatives(executors)
	if err == nil || !strings.Contains(err.Error(), "pack.elsewhere") || !strings.Contains(err.Error(), "message/ask") {
		t.Fatalf("CheckRoutingNatives() = %v, want pack.elsewhere message/ask named", err)
	}
	if err := nodes.CheckRoutingNatives(engine.NewRegistry()); err == nil {
		t.Error("CheckRoutingNatives() with no routing executor = nil")
	}
}

// markdownBot answers as the Bot API does for legacy Markdown: an odd number
// of underscores, asterisks or backticks, or an unclosed bracket, is a 400
// "can't parse entities"; anything else is sent.
func markdownBot(t *testing.T) *fakeBot {
	t.Helper()
	bot := newFakeBot(t)
	bot.respond = func(body map[string]any) (int, string) {
		text, _ := body["text"].(string)
		if body["parse_mode"] == "Markdown" {
			for _, marker := range []string{"_", "*", "`"} {
				if strings.Count(text, marker)%2 == 1 {
					return http.StatusBadRequest, `{"ok":false,"error_code":400,` +
						`"description":"Bad Request: can't parse entities: Can't find end of the entity starting at byte offset 9"}`
				}
			}
			if strings.Count(text, "[") != strings.Count(text, "]") {
				return http.StatusBadRequest, `{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities: unclosed bracket"}`
			}
		}
		return http.StatusOK, `{"ok":true,"result":{"message_id":5}}`
	}
	return bot
}

// A message Telegram's Markdown cannot parse (snake_case, an email, a URL)
// is refused whole by the Bot API: it goes once more as plain text, with the
// attribution line unformatted, and the run still parks on it.
func TestTelegramSendAndWaitResendsUnparseableMarkdownAsPlainText(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		attribution bool
		want        string
	}{
		"with attribution":    {true, "Ship order_123?\n\n" + "This message was sent automatically with KilasFlow"},
		"without attribution": {false, "Ship order_123?"},
	} {
		t.Run(name, func(t *testing.T) {
			bot := markdownBot(t)
			_, _ = suspended(t, installTelegram(t).sendAndWait(t, bot, map[string]any{"message": "Ship order_123?",
				"options": map[string]any{"appendAttribution": test.attribution}}))
			calls := bot.sent(t)
			if len(calls) != 2 {
				t.Fatalf("calls = %#v, want the Markdown send and one plain resend", calls)
			}
			if calls[0].body["parse_mode"] != "Markdown" {
				t.Errorf("first send = %#v, want Markdown first, as n8n sends it", calls[0].body)
			}
			plain := calls[1].body
			if _, set := plain["parse_mode"]; set || plain["text"] != test.want {
				t.Errorf("resend = %#v, want no parse mode and text %q", plain, test.want)
			}
			if len(keyboard(t, plain)) != 1 || plain["disable_web_page_preview"] != true {
				t.Errorf("resend = %#v, want the same buttons and link previews off", plain)
			}
		})
	}

	// Markdown that parses is sent once, formatted.
	bot := markdownBot(t)
	_, _ = suspended(t, installTelegram(t).sendAndWait(t, bot, map[string]any{"message": "Ship *order* 123?"}))
	if body := bot.message(t); body["parse_mode"] != "Markdown" {
		t.Errorf("body = %#v, want one Markdown send", body)
	}

	// Any other refusal is not retried, and a resend that is refused too
	// fails the node rather than parking it.
	for name, respond := range map[string]func(map[string]any) (int, string){
		"another 400": func(map[string]any) (int, string) {
			return http.StatusBadRequest, `{"ok":false,"description":"Bad Request: chat not found"}`
		},
		"refused twice": func(map[string]any) (int, string) {
			return http.StatusBadRequest, `{"ok":false,"description":"Bad Request: can't parse entities: no"}`
		},
	} {
		bot := newFakeBot(t)
		bot.respond = respond
		err := installTelegram(t).sendAndWait(t, bot, map[string]any{"message": "Ship order_123?"})
		var suspend *engine.SuspendError
		if err == nil || errors.As(err, &suspend) {
			t.Errorf("%s: error = %v, want the node failed", name, err)
		}
		wantCalls := 1
		if name == "refused twice" {
			wantCalls = 2
		}
		if calls := bot.sent(t); len(calls) != wantCalls {
			t.Errorf("%s: %d calls, want %d", name, len(calls), wantCalls)
		}
	}
}
