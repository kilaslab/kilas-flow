package nodes_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// What the database said about a failed statement reaches the workflow through
// both versions of the node and every way of sending several statements, not
// only out of the connection that ran it.
func TestAWorkflowReadsWhichRuleAStatementBroke(t *testing.T) {
	resolver := liveCredential(t, "KILASFLOW_TEST_POSTGRES_DSN", "postgres")
	endpoint := resolver.credential.Fields["host"] + ":" + resolver.credential.Fields["port"]
	guard := sqlnode.Guard{Policy: safehttp.Policy{AllowedPrivateEndpoints: []string{endpoint}}}
	first := nodes.NewDatabaseExecutor(sqlnode.DriverPostgres, "postgres", guard, sqlnode.DefaultCeiling())
	second := nodes.NewPostgresV2Executor(guard, sqlnode.DefaultCeiling())
	run := func(executor engine.Executor, version workflow.TypeVersion, parameters map[string]any) (workflow.NodeOutput, error) {
		ir := databaseNode(t, nodes.PostgresNodeType, "postgres", "cred-db", parameters)
		ir.TypeVersion = version
		return executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Credentials: resolver})
	}
	ddl := func(statement string) {
		t.Helper()
		if _, err := run(first, workflow.V(1), map[string]any{"operation": "execute", "executeStatement": statement}); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	ddl(`DROP TABLE IF EXISTS sql_answers`)
	ddl(`CREATE TABLE sql_answers (email text CONSTRAINT sql_answers_email_taken UNIQUE)`)
	t.Cleanup(func() { ddl(`DROP TABLE IF EXISTS sql_answers`) })
	ddl(`INSERT INTO sql_answers VALUES ('a@example.com')`)

	const again = `INSERT INTO sql_answers VALUES ('a@example.com') RETURNING email`
	broken := func(name string, said map[string]any) {
		t.Helper()
		if said["code"] != "23505" || said["constraint"] != "sql_answers_email_taken" || said["table"] != "sql_answers" {
			t.Errorf("%s says %v", name, said)
		}
	}
	for name, attempt := range map[string]func() (workflow.NodeOutput, error){
		"version 1 query": func() (workflow.NodeOutput, error) {
			return run(first, workflow.V(1), map[string]any{"operation": "query", "statement": again})
		},
		"version 1 execute": func() (workflow.NodeOutput, error) {
			return run(first, workflow.V(1), map[string]any{"operation": "execute", "executeStatement": again})
		},
		"version 2": func() (workflow.NodeOutput, error) {
			return run(second, workflow.V(2), map[string]any{"operation": "executeQuery", "query": again})
		},
		"version 2 together": func() (workflow.NodeOutput, error) {
			return run(second, workflow.V(2), map[string]any{"operation": "executeQuery", "query": again, "options": map[string]any{"queryBatching": "transaction"}})
		},
	} {
		_, err := attempt()
		var said interface{ ItemErrorFields() map[string]any }
		if !errors.As(err, &said) {
			t.Errorf("%s: %v says nothing", name, err)
			continue
		}
		broken(name, said.ItemErrorFields())
	}
	output, err := run(second, workflow.V(2), map[string]any{"operation": "executeQuery", "query": again, "options": map[string]any{"queryBatching": "independently"}})
	if err != nil || len(output[0]) != 1 {
		t.Fatalf("one by one: %v, %v", output, err)
	}
	item, _ := output[0][0].JSON[engine.ErrorItemKey].(map[string]any)
	broken("one by one", item)
	if item["message"] == nil || item["node"] != "Database" || item["item"] != float64(1) {
		t.Errorf("one by one lost its own words: %v", item)
	}
}
