package engine_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// meteringCredentials is the tenant's credential store, holding one key per
// credential id.
type meteringCredentials map[string]credentials.Record

func (store meteringCredentials) Resolve(_ context.Context, _ repository.TenantScope, id string) (credentials.Record, map[string]string, error) {
	record, found := store[id]
	if !found {
		return credentials.Record{}, nil, repository.ErrNotFound
	}
	return record, record.Fields, nil
}

// TestAChainsAndTheOpenAINodesTokensReachTheUsageLedger runs a chain and the
// OpenAI app node through the worker, the way a host's tenant would, and reads
// the usage ledger the host bills from. Metering counts model calls from each
// node run's call log, so before FEAT-vdkkjx these two nodes ran, spent tokens
// and metered none of them.
//
// The closest existing test, TestUsageIsMeteredOnceWhenAnExecutionEnds in
// internal/repository, meters a hand-written log; this one meters the log the
// nodes themselves write.
func TestAChainsAndTheOpenAINodesTokensReachTheUsageLedger(t *testing.T) {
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

	// One provider for both nodes, answering each by the model it was asked
	// for, with token counts that cannot be confused with each other.
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if body.Model == "gpt-test" {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"{\"sentiment\":\"positive\",\"score\":0.9}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":10,"total_tokens":40}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"42"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
	}))
	defer provider.Close()
	address, err := url.Parse(provider.URL)
	if err != nil {
		t.Fatal(err)
	}
	// The deployment's real posture with the one stub endpoint named.
	policy := safehttp.DefaultPolicy()
	policy.AllowedPrivateEndpoints = []string{address.Host}

	tenant := repository.TenantScope{ID: "tenant-metered"}
	stored, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_metered_ai", Name: "Metered AI",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "model", Name: "Chat Model", Type: nodes.ChatModelNodeType, TypeVersion: workflow.V(1),
				Parameters:  map[string]any{"model": "gpt-test", "baseUrl": provider.URL, "stream": false},
				Credentials: map[string]string{"httpBearerAuth": "cred-bearer"}},
			{ID: "sentiment", Name: "Sentiment", Type: nodes.SentimentAnalysisNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"inputText": "The release is wonderful."}},
			{ID: "openai", Name: "OpenAI", Type: nodes.OpenAIAppNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{
					"modelId": map[string]any{property.LocatorSentinel: true, "mode": "id", "value": "gpt-4o-mini"},
					"baseUrl": provider.URL,
					"messages": map[string]any{"messageValues": []any{
						map[string]any{"role": "user", "content": "What is 6x7?"},
					}},
				},
				Credentials: map[string]string{nodes.OpenAICredentialType: "cred-openai"}},
		},
		Connections: []workflow.Connection{
			{ID: "c-sentiment", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "manual", Port: "main"}, Target: workflow.Endpoint{NodeID: "sentiment", Port: "main"}},
			{ID: "c-model", Kind: workflow.ConnectionLanguageModel,
				Source: workflow.Endpoint{NodeID: "model", Port: "model"}, Target: workflow.Endpoint{NodeID: "sentiment", Port: "model"}},
			{ID: "c-openai", Kind: workflow.ConnectionMain,
				Source: workflow.Endpoint{NodeID: "manual", Port: "main"}, Target: workflow.Endpoint{NodeID: "openai", Port: "main"}},
		},
		Settings: map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	executions := repository.NewExecutionStore(db.DB)
	queued, err := executions.QueueManualLatest(ctx, tenant, stored.ID, catalog, "", nil)
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, policy, sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	service, err := engine.NewService(engine.ServiceDeps{
		Executions: executions, Catalog: catalog, Runner: engine.NewRunner(executors),
		WorkerID: "metering-worker", DefaultTimeout: 10 * time.Second,
		Credentials: meteringCredentials{
			"cred-bearer": {ID: "cred-bearer", TenantID: tenant.ID, Name: "Provider", Type: "httpBearerAuth",
				Fields: map[string]string{"token": "sk-bearer-secret"}},
			"cred-openai": {ID: "cred-openai", TenantID: tenant.ID, Name: "OpenAI", Type: nodes.OpenAICredentialType,
				Fields: map[string]string{"apiKey": "sk-openai-secret", "url": provider.URL}},
		},
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	if worked, err := service.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce() = (%v, %v), want the queued run worked", worked, err)
	}
	persisted, err := executions.Get(ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if persisted.Status != execution.StatusSucceeded {
		t.Fatalf("execution status = %q (%s), want succeeded", persisted.Status, persisted.Error)
	}
	for _, run := range persisted.NodeRuns {
		if (run.NodeID == "sentiment" || run.NodeID == "openai") && len(run.AILog) == 0 {
			t.Errorf("%s's stored run carries no call log", run.NodeID)
		}
	}

	now := time.Now().UTC()
	got, err := repository.NewUsageStore(db.DB).Usage(ctx, tenant, repository.UsageQuery{
		From: now.Add(-48 * time.Hour).Format(repository.UsageDayLayout), To: now.Add(48 * time.Hour).Format(repository.UsageDayLayout),
		Granularity: repository.UsageTotal,
	})
	if err != nil {
		t.Fatalf("Usage() error = %v", err)
	}
	want := map[string]repository.UsageModelRow{
		"gpt-4o-mini": {Period: "total", Model: "gpt-4o-mini", Calls: 1, PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5},
		"gpt-test":    {Period: "total", Model: "gpt-test", Calls: 1, PromptTokens: 30, CompletionTokens: 10, TotalTokens: 40},
	}
	if len(got.Models) != len(want) {
		t.Fatalf("Usage().Models = %+v, want the chain's and the OpenAI node's calls: %+v", got.Models, want)
	}
	for _, row := range got.Models {
		if row != want[row.Model] {
			t.Errorf("Usage() row for %q = %+v, want %+v", row.Model, row, want[row.Model])
		}
	}
}
