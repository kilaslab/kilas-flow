package api_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// askingChat is a chat that asks for a size, waits, and repeats the answer.
func askingChat(name string) workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: name,
		Nodes: []workflow.Node{
			{ID: "chat", Name: "Chat", Type: nodes.ChatTriggerNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"options": map[string]any{"responseMode": webhook.ChatRespondNodes}}},
			{ID: "ask", Name: "Ask", Type: nodes.RespondToChatNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"operation": "sendAndWait", "message": "Which size?"}},
			{ID: "set", Name: "Picked", Type: "kilasflow.set", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"assignments": map[string]any{"picked": map[string]any{"mode": "expression", "value": "You picked {{ $json.chatInput }}"}}}},
		},
		Connections: []workflow.Connection{
			{ID: "c1", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "chat", Port: "main"}, Target: workflow.Endpoint{NodeID: "ask", Port: "main"}},
			{ID: "c2", Kind: workflow.ConnectionMain, Source: workflow.Endpoint{NodeID: "ask", Port: "main"}, Target: workflow.Endpoint{NodeID: "set", Port: "main"}},
		},
		Settings: map[string]any{},
	}
}

// The whole path a host relies on, over the served API and the engine: its
// user chats in the embedded editor, the run asks, and only that user answers
// it, across the tokens the host mints for them and for as long as one is good.
func TestOnlyTheEmbedUserWhoStartedAChatRunAnswersIt(t *testing.T) {
	ctx := context.Background()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "embed-chat.db")}, discard)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, discard); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executions := repository.NewExecutionStore(db.DB)
	broker := events.NewBroker(events.BrokerOptions{})
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: executions, Catalog: registry, Runner: engine.NewRunner(executors),
		Events: broker, WorkerID: "embed-chat", DefaultTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	issuer, err := auth.NewIssuer(signingKey(1), time.Hour, nil)
	if err != nil {
		t.Fatalf("auth.NewIssuer() error = %v", err)
	}
	now := time.Now().UTC()
	embedIssuer, err := embed.NewIssuer(signingKey(90), []string{embedOrigin}, func() time.Time { return now })
	if err != nil {
		t.Fatalf("embed.NewIssuer() error = %v", err)
	}
	cipher, err := credentials.NewCipher(signingKey(7))
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	authStore := repository.NewAuthStore(db.DB)
	if _, err := authStore.EnsureTenant(ctx, "acme", "acme"); err != nil {
		t.Fatalf("EnsureTenant() error = %v", err)
	}
	_, key, err := authStore.CreateAPIKey(ctx, repository.TenantScope{ID: "acme"}, "host")
	if err != nil {
		t.Fatalf("CreateAPIKey() error = %v", err)
	}
	cfg := config.Default()
	cfg.Auth.Enabled = config.AuthOn
	server := &authenticatedAPI{handler: newTestServer(t, api.Deps{
		Config: cfg, DB: db, NodeRegistry: registry,
		Workflows:           repository.NewWorkflowStore(db.DB).WithWebhooks(webhook.Extract(registry, nodes.WebhookPath)),
		Executions:          executions,
		Credentials:         repository.NewCredentialStore(db.DB, cipher),
		ExecutionController: service, Events: broker, EmbedIssuer: embedIssuer,
		Tenants: handlers.NewPrincipalTenants(""), AuthStore: authStore, AuthIssuer: issuer,
	})}

	create := func(name string) string {
		id, _ := server.callJSON(t, http.MethodPost, "/api/v1/workflows", key, workflowDraft(askingChat(name)), http.StatusCreated)["id"].(string)
		return id
	}
	shop, sibling := create("Shop"), create("Sibling")
	mint := func(workflowID, actor string, scopes ...string) string {
		var named map[string]any
		if actor != "" {
			named = map[string]any{"id": actor}
		}
		return mintEmbedSessionForActor(t, server, key, workflowID, named, scopes...)
	}
	work := func() {
		t.Helper()
		if worked, err := service.RunOnce(ctx); err != nil || !worked {
			t.Fatalf("RunOnce() = (%v, %v)", worked, err)
		}
	}
	start := func(token string) string {
		t.Helper()
		run := embedRequest(t, server.handler, token, http.MethodPost, "/api/v1/workflows/"+shop+"/run",
			map[string]any{"triggerNodeId": "chat", "input": map[string]any{"action": "sendMessage", "sessionId": "s-1", "chatInput": "a shirt"}})
		if run.Code != http.StatusAccepted {
			t.Fatalf("run = %d: %s", run.Code, run.Body)
		}
		var queued struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(run.Body.Bytes(), &queued)
		work()
		return queued.ID
	}
	read := func(id string) map[string]any {
		t.Helper()
		return server.callJSON(t, http.MethodGet, "/api/v1/executions/"+id, key, nil, http.StatusOK)
	}
	answer := map[string]any{"sessionId": "s-1", "chatInput": "Large"}

	adasToken := mint(shop, "ada", "workflow:run")
	id := start(adasToken)
	if asked := read(id); asked["status"] != "waiting" || asked["waitingChatMessage"] != "Which size?" {
		t.Fatalf("run = %v %v, want it waiting on the question (error %v)", asked["status"], asked["waitingChatMessage"], asked["error"])
	}

	path := "/api/v1/executions/" + id + "/chat-reply"
	for _, c := range []struct {
		name, token string
		status      int
	}{
		{"another user of the same workflow", mint(shop, "bob", "workflow:run"), http.StatusForbidden},
		{"a session naming nobody", mint(shop, "", "workflow:run"), http.StatusForbidden},
		{"the same user, who may not run", mint(shop, "ada", "workflow:read", "workflow:write"), http.StatusForbidden},
		{"the same user on another workflow", mint(sibling, "ada", "workflow:run"), http.StatusNotFound},
	} {
		if got := embedRequest(t, server.handler, c.token, http.MethodPost, path, answer); got.Code != c.status {
			t.Errorf("%s: %d, want %d (body: %s)", c.name, got.Code, c.status, got.Body)
		}
	}
	if got := server.call(t, http.MethodPost, path, key, answer); got.Code != http.StatusForbidden {
		t.Errorf("the tenant's API key: %d, want 403 (body: %s)", got.Code, got.Body)
	}

	// The token that started the run runs out while it waits. It answers
	// nothing any more; the one the host mints in its place does.
	now = now.Add(embed.MaxLifetime + time.Second)
	if got := embedRequest(t, server.handler, adasToken, http.MethodPost, path, answer); got.Code != http.StatusUnauthorized {
		t.Errorf("the expired token: %d, want 401 (body: %s)", got.Code, got.Body)
	}
	if status := read(id)["status"]; status != "waiting" {
		t.Fatalf("after the refusals the run is %v, want it still waiting", status)
	}
	// Her host now mints for trials only: that session leaves the real run be.
	trial := server.callJSON(t, http.MethodPost, "/api/v1/embed-sessions", key, map[string]any{
		"workflowId": shop, "scopes": []string{"workflow:run"}, "origin": embedOrigin, "actor": map[string]any{"id": "ada"}, "testRuns": true,
	}, http.StatusCreated)["token"].(string)
	if got := embedRequest(t, server.handler, trial, http.MethodPost, path, answer); got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "not a test run") {
		t.Errorf("a testRuns session on a real run: %d, want 409 (body: %s)", got.Code, got.Body)
	}
	next := mint(shop, "ada", "workflow:run")
	if got := embedRequest(t, server.handler, next, http.MethodPost, path, answer); got.Code != http.StatusAccepted {
		t.Fatalf("the user's next token: %d, want 202 (body: %s)", got.Code, got.Body)
	}
	if got := embedRequest(t, server.handler, next, http.MethodPost, path, answer); got.Code != http.StatusConflict {
		t.Errorf("a second answer: %d, want 409 (body: %s)", got.Code, got.Body)
	}
	work()
	done, _ := json.Marshal(read(id))
	if !strings.Contains(string(done), `"status":"succeeded"`) || !strings.Contains(string(done), "You picked Large") {
		t.Errorf("answered run = %s, want it finished with the answer", done)
	}

	// With nobody named, the question is refused before it is asked.
	refused := read(start(mint(shop, "", "workflow:run")))
	if cause, _ := json.Marshal(refused["error"]); refused["status"] != "failed" || !strings.Contains(string(cause), "names no actor") {
		t.Errorf("a run for nobody = %v %s, want it failed, naming the missing actor", refused["status"], cause)
	}
}
