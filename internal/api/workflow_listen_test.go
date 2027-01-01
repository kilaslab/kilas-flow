package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestAWebhookWaitsForOneTestRequestOverTheAPI(t *testing.T) {
	handler, store := newListenAPI(t)
	created := createWorkflow(t, handler, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Order receiver",
		Nodes: []workflow.Node{
			{ID: "trigger", Name: "Webhook", Type: nodes.WebhookNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"path": "orders", "httpMethod": http.MethodPost, "responseMode": "immediate"}},
			{ID: "off", Name: "Old webhook", Type: nodes.WebhookNodeType, TypeVersion: workflow.V(1), Disabled: true,
				Parameters: map[string]any{"path": "old", "httpMethod": http.MethodPost, "responseMode": "immediate"}},
			{ID: "form", Name: "Form", Type: "kilasflow.formTrigger", TypeVersion: workflow.V(1), Parameters: map[string]any{"path": "form", "formTitle": "Ask", "formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Name"}}}}},
		},
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	})
	path := "/api/v1/workflows/" + created.ID + "/webhooks/trigger/listen"
	type resource = handlers.WebhookListenResource

	if idle := requestJSON[resource](t, handler, http.MethodGet, path, nil, http.StatusOK); idle.State != "none" {
		t.Errorf("before anybody waits = %+v", idle)
	}
	waiting := requestJSON[resource](t, handler, http.MethodPost, path, nil, http.StatusOK)
	if waiting.State != "waiting" || !strings.HasPrefix(waiting.URL, "/webhook/") || len(waiting.Methods) != 1 || waiting.Methods[0] != http.MethodPost || waiting.ExpiresAt == nil {
		t.Fatalf("waiting = %+v, want the address, the method and until when", waiting)
	}

	// The request comes in on the other door, whichever server holds it.
	route := strings.TrimPrefix(waiting.URL, "/webhook/")
	bindings, err := store.ResolveListen(context.Background(), route)
	if err != nil || len(bindings) != 1 {
		t.Fatalf("ResolveListen() = %+v, %v", bindings, err)
	}
	if kept, err := store.KeepListened(context.Background(), bindings[0], json.RawMessage(`{"body":{"id":7}}`), 1); err != nil || !kept {
		t.Fatalf("KeepListened() = %v, %v", kept, err)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		received := requestJSON[resource](t, handler, method, path, nil, http.StatusOK)
		if received.State != "received" || string(received.Request) != `{"body":{"id":7}}` || received.Files != 1 || received.ReceivedAt == nil {
			t.Errorf("%s once it came = %+v %s", method, received, received.Request)
		}
	}
	if again := requestJSON[resource](t, handler, http.MethodPost, path, map[string]any{"restart": true, "seconds": 30}, http.StatusOK); again.State != "waiting" || again.Request != nil || again.URL != waiting.URL {
		t.Errorf("after a restart = %+v, want it to wait at the same address", again)
	}
	if code, body := call(t, handler, http.MethodDelete, path); code != http.StatusNoContent {
		t.Errorf("stop = %d %s", code, body)
	}
	if _, err := store.ResolveListen(context.Background(), route); err == nil {
		t.Error("the address still waits after the stop")
	}

	base := "/api/v1/workflows/" + created.ID + "/webhooks/"
	for node, want := range map[string]int{"off": http.StatusUnprocessableEntity, "form": http.StatusUnprocessableEntity, "nobody": http.StatusNotFound} {
		if code, body := call(t, handler, http.MethodPost, base+node+"/listen"); code != want {
			t.Errorf("%s = %d %s, want %d", node, code, body, want)
		}
	}
	requestJSON[workflowResource](t, handler, http.MethodPost, "/api/v1/workflows/"+created.ID+"/activate", nil, http.StatusOK)
	if code, body := call(t, handler, http.MethodPost, path); code != http.StatusConflict || !strings.Contains(body, "Executions") {
		t.Errorf("on an active workflow = %d %s, want 409 that says where the requests are", code, body)
	}
}

// newListenAPI is newWorkflowAPI with the windows wired as the server wires them.
func newListenAPI(t *testing.T) (http.Handler, *repository.GORMWorkflowStore) {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "listen.db")}, quiet)
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	registry, triggers := node.NewRegistry(), webhook.NewRegistry()
	if err := errors.Join(nodes.RegisterAll(registry), nodes.RegisterTriggerKinds(triggers)); err != nil {
		t.Fatalf("register the nodes: %v", err)
	}
	workflows := repository.NewWorkflowStore(db.DB).WithWebhooks(webhook.Extract(registry, nodes.WebhookPath))
	return newTestServer(t, api.Deps{
		DB: db, NodeRegistry: registry, Workflows: workflows, Executions: repository.NewExecutionStore(db.DB),
		WebhookListens: workflows, CanListen: triggers.Listens,
	}), workflows
}

func call(t *testing.T, handler http.Handler, method, path string) (int, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
	return recorder.Code, recorder.Body.String()
}
