package nodes_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The PostgreSQL node asks for its run to be stored before it sends anything
// that may do more than read tables, and sends nothing when that fails. The
// advisory lock stands for what a READ ONLY transaction lets a view do, such as
// pg_notify.
func TestPostgresAsksBeforeWhatIsMoreThanARead(t *testing.T) {
	resolver := liveCredential(t, "KILASFLOW_TEST_POSTGRES_DSN", "postgres")
	pool := sqlnode.NewPool(2, time.Minute)
	t.Cleanup(pool.Close)
	executor := nodes.NewPostgresV2Executor(sqlnode.Guard{Pool: pool, Tenant: "acme", Policy: safehttp.Policy{
		AllowedPrivateEndpoints: []string{resolver.credential.Fields["host"] + ":" + resolver.credential.Fields["port"]},
	}}, sqlnode.DefaultCeiling())
	send := func(parameters map[string]any, store func(context.Context) error) (workflow.NodeOutput, error) {
		return executor.Execute(context.Background(), databaseNode(t, nodes.PostgresNodeType, "postgres", "cred-db", parameters),
			workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Credentials: resolver, BeforeEffects: store})
	}
	query := func(text string) map[string]any {
		return map[string]any{"operation": nodes.PostgresOperationExecuteQuery, "query": text}
	}
	do := func(text string) {
		t.Helper()
		if _, err := send(query(text), nil); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
	}
	do("DROP VIEW IF EXISTS effects_view")
	do("DROP TABLE IF EXISTS effects_table")
	t.Cleanup(func() { do("DROP VIEW effects_view"); do("DROP TABLE effects_table") })
	do("CREATE TABLE effects_table (n int)")
	do("INSERT INTO effects_table VALUES (1)")
	do("CREATE VIEW effects_view AS SELECT n, pg_try_advisory_xact_lock(470012) AS held FROM effects_table")

	for _, test := range []struct {
		name       string
		parameters map[string]any
		asks       bool
	}{
		{"a query of a table", query("SELECT n FROM effects_table"), false},
		{"a select from a table", map[string]any{"operation": nodes.PostgresOperationSelect, "schema": "public", "table": "effects_table", "returnAll": true}, false},
		{"a query of a view", query("SELECT n FROM effects_view"), true},
		{"a select from a view", map[string]any{"operation": nodes.PostgresOperationSelect, "schema": "public", "table": "effects_view", "returnAll": true}, true},
		{"a function of somebody's own", query("SELECT pg_try_advisory_xact_lock(470012)"), true},
		{"a query of a view, each on its own", map[string]any{"operation": nodes.PostgresOperationExecuteQuery, "query": "SELECT n FROM effects_view", "options": map[string]any{"queryBatching": nodes.BatchingIndependently}}, true},
		{"an update", query("UPDATE effects_table SET n = 1"), true},
	} {
		for range 2 {
			asked := 0
			output, err := send(test.parameters, func(context.Context) error { asked++; return nil })
			if err != nil || len(output) != 1 || len(output[0]) != 1 || (asked > 0) != test.asks {
				t.Errorf("%s = %v, %v and asked %d times, want it to ask: %v", test.name, output, err, asked, test.asks)
			}
			refused := errors.New("no room")
			if _, err := send(test.parameters, func(context.Context) error { return refused }); errors.Is(err, refused) != test.asks {
				t.Errorf("%s where the run cannot be stored: error = %v", test.name, err)
			}
		}
	}
	// So it is for a read that its run has no memory for.
	account := runmemory.New(64<<20, false).Account()
	defer account.Close()
	ctx, step := runmemory.Begin(context.Background(), account)
	defer step.End()
	asked := 0
	_, err := executor.Execute(ctx, databaseNode(t, nodes.PostgresNodeType, "postgres", "cred-db", query("SELECT repeat('x', 500000) AS text FROM generate_series(1, 400)")),
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Credentials: resolver, BeforeEffects: func(context.Context) error { asked++; return nil }})
	if !runmemory.Refused(err) || asked != 0 {
		t.Errorf("a read with no memory for it = %v and asked %d times, want 0", err, asked)
	}
}
