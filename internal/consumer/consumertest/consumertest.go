// Package consumertest is a deployment for tests of consuming triggers: its
// stores on a database of the test's own, an engine that queues runs and does
// not run them, and as many consumer services as the test starts.
package consumertest

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/consumer"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// EachDriver runs a test on SQLite and on PostgreSQL.
func EachDriver(t *testing.T, run func(t *testing.T, fixture *Fixture)) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) { run(t, New(t, driver)) })
	}
}

// Fixture is the deployment.
type Fixture struct {
	t           testing.TB
	Settings    config.Database
	DB          *database.DB
	Catalogue   *node.Registry
	Workflows   *repository.GORMWorkflowStore
	Executions  *repository.GORMExecutionStore
	Credentials *repository.GORMCredentialStore
	Engine      *engine.Service
	Tenant      repository.TenantScope
	Log         *Log
}

// Settings is an empty database that only this test uses.
func Settings(t testing.TB, driver string) config.Database {
	t.Helper()
	if driver == "sqlite" {
		return config.Database{Driver: driver, DSN: filepath.Join(t.TempDir(), "kilasflow.db")}
	}
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run the PostgreSQL half")
	}
	random := make([]byte, 6)
	_, _ = rand.Read(random)
	name := "consumer_test_" + hex.EncodeToString(random)
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatalf("create a database for the test: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		_ = admin.Close()
	})
	address, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("KILASFLOW_TEST_POSTGRES_DSN is not an address")
	}
	address.Path = "/" + name
	return config.Database{Driver: driver, DSN: address.String()}
}

// New opens a deployment on a database of its own.
func New(t testing.TB, driver string, change ...func(*engine.ServiceDeps)) *Fixture {
	t.Helper()
	settings := Settings(t, driver)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), settings, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatal(err)
	}
	catalogue := node.NewRegistry()
	if err := nodes.RegisterAll(catalogue); err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatal(err)
	}
	cipher, err := credentials.NewCipher(bytes.Repeat([]byte{7}, credentials.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	fixture := &Fixture{
		t: t, Settings: settings, DB: db, Catalogue: catalogue, Log: &Log{},
		Workflows:   repository.NewWorkflowStore(db.DB).WithPolls(nodes.ExtractPolls),
		Executions:  repository.NewExecutionStore(db.DB),
		Credentials: repository.NewCredentialStore(db.DB, cipher),
		Tenant:      repository.TenantScope{ID: "acme"},
	}
	deps := engine.ServiceDeps{
		Executions: fixture.Executions, Catalog: catalogue, Runner: engine.NewRunner(executors),
		Credentials: fixture.Credentials, WorkerID: "consumer-test", DefaultTimeout: 5 * time.Second, Logger: quiet,
	}
	for _, apply := range change {
		apply(&deps)
	}
	if fixture.Engine, err = engine.NewService(deps); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// Start runs one process's consumer service with a short interval, and closes
// it when the test ends.
func (fixture *Fixture) Start(handlers map[string]consumer.Handler, change ...func(*consumer.Options)) *consumer.Service {
	fixture.t.Helper()
	options := consumer.Options{
		Store: repository.NewPollCursorStore(fixture.DB.DB), Versions: fixture.Workflows, Handlers: handlers,
		Queue: fixture.Engine, WorkerID: "same-name-everywhere",
		Request: func(tenantID string) engine.Request {
			return engine.Request{
				Credentials: engine.NewTenantCredentials(fixture.Credentials, repository.TenantScope{ID: tenantID}),
				Execution:   engine.ExecutionContext{TenantID: tenantID},
			}
		},
		Logger:   slog.New(slog.NewTextHandler(fixture.Log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Interval: 50 * time.Millisecond, Lease: 3 * time.Second, AskQueueEvery: 50 * time.Millisecond, StopWithin: 20 * time.Second,
	}
	for _, apply := range change {
		apply(&options)
	}
	service, err := consumer.New(options)
	if err != nil {
		fixture.t.Fatal(err)
	}
	service.Start(context.Background())
	fixture.t.Cleanup(service.Close)
	return service
}

// Publish saves a workflow with these nodes and activates it. An empty ID makes
// a new workflow.
func (fixture *Fixture) Publish(tenant repository.TenantScope, id string, nodes ...workflow.Node) workflow.StoredWorkflow {
	fixture.t.Helper()
	stored, err := fixture.Workflows.SaveDraft(context.Background(), tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, ID: id, Name: "Consumer", Nodes: nodes,
		Connections: []workflow.Connection{}, Settings: map[string]any{},
	})
	if err != nil {
		fixture.t.Fatalf("SaveDraft() error = %v", err)
	}
	active, err := fixture.Workflows.Activate(context.Background(), tenant, stored.ID, workflow.CatalogFor(fixture.Catalogue, tenant.ID))
	if err != nil {
		fixture.t.Fatalf("Activate() error = %v", err)
	}
	return active
}

// Credential stores one for a tenant.
func (fixture *Fixture) Credential(tenant repository.TenantScope, record credentials.Record) credentials.Record {
	fixture.t.Helper()
	stored, err := fixture.Credentials.Create(context.Background(), tenant, record)
	if err != nil {
		fixture.t.Fatalf("Create() error = %v", err)
	}
	return stored
}

// Runs are the runs of a tenant in the order they were stored.
func (fixture *Fixture) Runs(tenant repository.TenantScope) []execution.Record {
	fixture.t.Helper()
	var runs []execution.Record
	filter := repository.ExecutionFilter{Limit: repository.MaxExecutionPageSize}
	for {
		page, err := fixture.Executions.List(context.Background(), tenant, filter)
		if err != nil {
			fixture.t.Fatalf("List() error = %v", err)
		}
		for _, summary := range page.Records {
			// A page has no inputs.
			run, err := fixture.Executions.Get(context.Background(), tenant, summary.ID)
			if err != nil {
				fixture.t.Fatalf("Get() error = %v", err)
			}
			runs = append(runs, run)
		}
		if page.NextCursor == "" {
			break
		}
		filter.Cursor = page.NextCursor
	}
	for left, right := 0, len(runs)-1; left < right; left, right = left+1, right-1 {
		runs[left], runs[right] = runs[right], runs[left]
	}
	return runs
}

// Count is how many runs of a tenant wait for a worker, which is all there are
// as long as nobody cancels one.
func (fixture *Fixture) Count(tenant repository.TenantScope) int {
	fixture.t.Helper()
	count, err := fixture.Executions.QueuedFor(context.Background(), tenant)
	if err != nil {
		fixture.t.Fatalf("QueuedFor() error = %v", err)
	}
	return int(count)
}

// Contents are the content field of each run's input, in the order the runs
// were stored.
func (fixture *Fixture) Contents(tenant repository.TenantScope) []string {
	fixture.t.Helper()
	runs := fixture.Runs(tenant)
	contents := make([]string, 0, len(runs))
	for _, run := range runs {
		var input struct {
			Content any `json:"content"`
		}
		if err := json.Unmarshal(run.Input, &input); err != nil {
			fixture.t.Fatalf("input of %s: %v", run.ID, err)
		}
		text, isText := input.Content.(string)
		if !isText {
			encoded, _ := json.Marshal(input.Content)
			text = string(encoded)
		}
		contents = append(contents, text)
	}
	return contents
}

// WaitFor waits for something that takes a moment, and a long one on a slow
// machine.
func (fixture *Fixture) WaitFor(what string, reached func() bool) {
	fixture.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !reached() {
		if time.Now().After(deadline) {
			fixture.t.Fatalf("waited a minute for %s; the log says:\n%s", what, fixture.Log.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Log is what a service wrote.
type Log struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (log *Log) Write(line []byte) (int, error) {
	log.mu.Lock()
	defer log.mu.Unlock()
	return log.text.Write(line)
}

func (log *Log) String() string {
	log.mu.Lock()
	defer log.mu.Unlock()
	return log.text.String()
}

// Shows waits until the one consuming trigger of a workflow is stored as
// connected or not, and with the problem, None for none.
func (fixture *Fixture) Shows(workflowID string, connected bool, problem triggerproblem.Code) {
	fixture.t.Helper()
	store := repository.NewPollCursorStore(fixture.DB.DB)
	fixture.WaitFor(fmt.Sprintf("connected %v with the problem %q to be shown", connected, problem), func() bool {
		statuses, err := store.TriggerStatuses(context.Background(), fixture.Tenant, workflowID)
		if err != nil || len(statuses) != 1 {
			fixture.t.Fatalf("TriggerStatuses() = %+v, %v", statuses, err)
		}
		now := statuses[0]
		return now.Live && now.Consumes && (now.ConnectedAt != nil) == connected && now.Problem == problem
	})
}
