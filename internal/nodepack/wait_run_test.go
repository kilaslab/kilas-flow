package nodepack_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/api/handlers"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/loadoptions"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/routing"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const askPackManifest = `{
	"type": "pack.shop", "version": 1, "displayName": "Shop", "category": "Apps",
	"requestDefaults": {"baseURL": "%BASE%", "idempotencyHeader": "Idempotency-Key"},
	"resources": [{"name": "conversation", "label": "Percakapan", "operations": [
		{"name": "ask", "label": "Tanya lalu tunggu", "method": "POST", "url": "/ask",
		 "sends": [{"from": "question", "type": "body", "property": "question"}],
		 "wait": {"resumeUrl": "resume_url", "seconds": "{{ $parameter.minutes * 60 }}"}},
		{"name": "close", "method": "POST", "url": "/close"}
	]}],
	"parameters": [
		{"key": "question", "label": "Question", "kind": "string", "operations": ["ask"]},
		{"key": "minutes", "label": "Minutes", "kind": "number", "default": 5, "operations": ["ask"]}
	]
}`

type shopTenant repository.TenantScope

func (tenant shopTenant) Resolve(context.Context) repository.TenantScope {
	return repository.TenantScope(tenant)
}

// A pack picker shows the label and stores the name, so a label can be
// translated and reworded without touching a saved workflow.
func TestPickersShowLabelsAndStoreNames(t *testing.T) {
	pack, err := nodepack.Decode([]byte(askPackManifest))
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	definition, _, err := nodepack.Load(pack)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got := definition.Parameters[0].Options[0]; got.Label != "Percakapan" || got.Value != "conversation" {
		t.Errorf("resource option = %+v, want the label over the name", got)
	}
	if want := []node.PropertyOption{{Label: "Tanya lalu tunggu", Value: "ask"}, {Label: "close", Value: "close"}}; !reflect.DeepEqual(definition.Parameters[1].Options, want) {
		t.Errorf("operation options = %+v, want %+v", definition.Parameters[1].Options, want)
	}
	// The editor reads the operations from the loader, not from the list above.
	loaded, err := nodepack.OperationsLoader(pack)(context.Background(), loadoptions.Scope{Dependencies: map[string]string{"resource": "conversation"}})
	if want := []loadoptions.Option{{Label: "Tanya lalu tunggu", Value: "ask"}, {Label: "close", Value: "close"}}; err != nil || !reflect.DeepEqual(loaded.Options, want) {
		t.Errorf("OperationsLoader() = (%+v, %v), want %+v", loaded.Options, err, want)
	}
}

func TestTheValidatorNamesAMisspelledWaitField(t *testing.T) {
	manifest := strings.Replace(askPackManifest, `"seconds":`, `"second":`, 1)
	issues := nodepack.ValidateBytes([]byte(manifest), "pack.json")
	if len(issues) == 0 || issues[0].Path != "$.resources[0].operations[0].wait" {
		t.Errorf("issues = %+v, want one at the wait block", issues)
	}
	manifest = strings.Replace(askPackManifest, `$parameter.minutes`, `$parameter.minuts`, 1)
	issues = nodepack.ValidateBytes([]byte(manifest), "pack.json")
	if joined := strings.Join(issueMessages(issues), " "); !strings.Contains(joined, "$parameter.minuts, which the pack does not declare") {
		t.Errorf("issues = %q, want the parameter that does not exist", joined)
	}
}

// A pack's waiting operation is one request per item: set to continue on an
// error it is asked for each item in turn, and handed several at once it
// refuses. That holds whatever the operation is called.
func TestAPackOperationThatWaitsIsNotRunForTheWholeInput(t *testing.T) {
	for _, name := range []string{"ask", "sendAndWait"} {
		pack, err := nodepack.Decode([]byte(strings.Replace(strings.ReplaceAll(askPackManifest, `"ask"`, `"`+name+`"`), "%BASE%", "https://shop.example", 1)))
		if err != nil {
			t.Fatalf("Decode() error = %v", err)
		}
		definition, _, err := nodepack.Load(pack)
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if whole := definition.WholeBatchFor; definition.WholeBatch || whole != nil && whole(map[string]any{"resource": "conversation", "operation": name}) {
			t.Errorf("%s would be handed the whole input at once", name)
		}
	}
}

// A pack operation that waits, run by the real engine over storage: the
// service is asked with the run's resume URL, the run sleeps, a second worker
// wakes it with the answer, and the next node reads that answer as its item.
func TestAPackOperationAsksAndContinuesWithTheAnswer(t *testing.T) {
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

	// The shop takes the question and fails to say so the first time: the retry
	// has to be the same request, or the shop would hold two questions of which
	// the run waits for one.
	var asked []map[string]any
	var keys []string
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		asked, keys = append(asked, body), append(keys, r.Header.Get("Idempotency-Key"))
		if len(asked) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(shop.Close)

	catalog, routes, executors := node.NewRegistry(), routing.NewRegistry(), engine.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	if _, installed := executors.Lookup(routing.ExecutorID); !installed {
		if err := executors.Register(routing.ExecutorID, routing.NewExecutor(localPolicy(), routes, catalog)); err != nil {
			t.Fatalf("Register(routing) error = %v", err)
		}
	}
	pack, err := nodepack.Decode([]byte(strings.Replace(askPackManifest, "%BASE%", shop.URL, 1)))
	if err != nil {
		t.Fatalf("Decode() error = %v", err)
	}
	if err := nodepack.Register(catalog, routes, executors, nil, pack); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	link := func(source, target string) workflow.Connection {
		return workflow.Connection{ID: source + "-" + target, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: source, Port: "main"}, Target: workflow.Endpoint{NodeID: target, Port: "main"}}
	}
	tenant := repository.TenantScope{ID: "tenant-shop"}
	saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf_ask", Name: "Ask",
		Nodes: []workflow.Node{
			{ID: "start", Name: "Start", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			{ID: "ask", Name: "Ask", Type: "pack.shop", TypeVersion: workflow.V(1),
				Parameters: map[string]any{"resource": "conversation", "operation": "ask", "question": "Name?"},
				Settings:   map[string]any{"retryOnFail": true, "maxTries": 2, "waitBetweenTries": 0}},
			{ID: "done", Name: "Done", Type: "kilasflow.noOp", TypeVersion: workflow.V(1)},
		},
		Connections: []workflow.Connection{link("start", "ask"), link("ask", "done")},
		Settings:    map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	store := repository.NewExecutionStore(db.DB)
	queued, err := store.QueueManualLatest(ctx, tenant, saved.ID, catalog, "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("QueueManualLatest() error = %v", err)
	}
	worker := func(name string) *engine.Service {
		t.Helper()
		service, err := engine.NewService(engine.ServiceDeps{
			Executions: store, Catalog: catalog, Runner: engine.NewRunner(executors),
			WorkerID: name, DefaultTimeout: 30 * time.Second, PublicBaseURL: "https://flow.example",
		})
		if err != nil {
			t.Fatalf("NewService() error = %v", err)
		}
		return service
	}
	if worked, err := worker("worker-1").RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce(ask) = (%v, %v), want (true, nil)", worked, err)
	}
	wait, err := store.FindActiveWait(ctx, tenant, queued.ID)
	if err != nil {
		t.Fatalf("FindActiveWait() error = %v", err)
	}
	if want := map[string]any{"question": "Name?", "resume_url": "https://flow.example/resume/" + wait.ResumeToken}; len(asked) != 2 || !reflect.DeepEqual(asked[1], want) || !reflect.DeepEqual(asked[0], asked[1]) {
		t.Errorf("asked = %v, want %v on both attempts", asked, want)
	}
	if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
		t.Errorf("idempotency keys = %q, want one key for both attempts", keys)
	}
	if left := time.Until(wait.ExpiresAt); left < 4*time.Minute || left > 5*time.Minute {
		t.Errorf("the wait ends in %s, want five minutes", left)
	}

	second := worker("worker-2")
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/resume/"+wait.ResumeToken, strings.NewReader(`{"status":"completed","answers":{"name":"Ada"}}`))
	handlers.NewResume(second, shopTenant(tenant)).Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("resume = %d %s, want 200", recorder.Code, recorder.Body)
	}
	if worked, err := second.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce(answer) = (%v, %v), want (true, nil)", worked, err)
	}
	finished, err := store.Get(ctx, tenant, queued.ID)
	if err != nil || finished.Status != execution.StatusSucceeded {
		t.Fatalf("Get() = (%s %s, %v), want it succeeded", finished.Status, finished.Error, err)
	}
	for _, run := range finished.NodeRuns {
		if run.NodeID != "done" {
			continue
		}
		var output workflow.NodeOutput
		if err := json.Unmarshal(run.Output, &output); err != nil {
			t.Fatalf("decode %s: %v", run.Output, err)
		}
		want := map[string]any{"status": "completed", "answers": map[string]any{"name": "Ada"}}
		if len(output) != 1 || len(output[0]) != 1 || !reflect.DeepEqual(output[0][0].JSON, want) {
			t.Errorf("the next node read %s, want the answer itself", run.Output)
		}
		return
	}
	t.Fatal("the node after the wait never ran")
}
