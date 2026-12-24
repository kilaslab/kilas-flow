package n8n_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// importedStatement is the SQL and the bound values an imported database node
// sends for one item: its parameters evaluated as the executor evaluates them.
func importedStatement(t *testing.T, imported workflow.Node, item map[string]any) (string, []any) {
	t.Helper()
	definition, found := registry(t).Lookup(imported.Type, imported.TypeVersion)
	if !found {
		t.Fatalf("%s %s is not registered", imported.Type, imported.TypeVersion)
	}
	if err := definition.Validate(imported); err != nil {
		t.Fatalf("the node refuses the imported configuration: %v", err)
	}
	resolved, err := expression.Resolve(imported.Parameters, expression.Context{JSON: item})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	dialect := sqlbuild.Postgres
	if imported.Type == nodes.MySQLNodeType {
		dialect = sqlbuild.MySQL
	}
	statement, err := nodes.BuildSQLStatementForTest(dialect, resolved)
	if err != nil {
		t.Fatalf("building the imported node's SQL: %v", err)
	}
	return statement.SQL, statement.Parameters
}

// Each way n8n's database nodes have named the columns of a write ends in the
// statement n8n would have run, with the item's values bound and not the text
// of the expressions that read them.
func TestEveryVersionOfADatabaseWriteSendsTheItemsValues(t *testing.T) {
	t.Parallel()

	item := map[string]any{"id": 7.0, "name": "Ani", "e-mail": "ani@example.com"}
	const (
		postgres = "n8n-nodes-base.postgres"
		mysql    = "n8n-nodes-base.mySql"
	)
	for name, test := range map[string]struct {
		nodeType   string
		version    float64
		parameters string
		sql        string
		bound      []any
	}{
		"postgres mapper insert": {postgres, 2.5, `{"operation":"insert","table":{"__rl":true,"mode":"list","value":"people"},
		  "columns":{"mappingMode":"defineBelow","value":{"id":"={{ $json.id }}","note":"for {{ $json.name }}","name":"={{ $json.name }}!"},"matchingColumns":[],
		  "schema":[{"id":"id"},{"id":"name"},{"id":"note"}]}}`,
			`INSERT INTO "public"."people" ("id", "name", "note")`, []any{7.0, "Ani!", "for {{ $json.name }}"}},
		"postgres mapper with an old column list": {postgres, 2.6, `{"operation":"insert","table":"people",
		  "columns":{"mappingMode":"defineBelow","value":{"id":"={{ $json.id }}","name":"={{ $json.name }}"},"schema":[{"id":"id"}]}}`,
			`INSERT INTO "public"."people" ("id", "name")`, []any{7.0, "Ani"}},
		"postgres mapper upsert": {postgres, 2.4, `{"operation":"upsert","table":"people",
		  "columns":{"mappingMode":"defineBelow","value":{"id":"={{ $json.id }}","name":"={{ $json.name }}"},"matchingColumns":["id"],"schema":[{"id":"id"},{"id":"name"}]}}`,
			`ON CONFLICT ("id")`, []any{7.0, "Ani"}},
		"postgres 2.1 insert": {postgres, 2.1, `{"operation":"insert","table":"people","dataMode":"defineBelow",
		  "valuesToSend":{"values":[{"column":"id","value":"={{ $json.id }}"},{"column":"name","value":"={{ $json.name }}"}]}}`,
			`INSERT INTO "public"."people" ("id", "name")`, []any{7.0, "Ani"}},
		"postgres 2 update": {postgres, 2, `{"operation":"update","table":"people","dataMode":"defineBelow","columnToMatchOn":"id","valueToMatchOn":"={{ $json.id }}",
		  "valuesToSend":{"values":[{"column":"name","value":"={{ $json.name }}"}]}}`,
			`UPDATE "public"."people" SET "name" = $1 WHERE "id" = $2`, []any{"Ani", 7.0}},
		"mysql 2.4 insert": {mysql, 2.4, `{"table":{"__rl":true,"mode":"name","value":"people"},"dataMode":"defineBelow",
		  "valuesToSend":{"values":[{"column":"id","value":"={{ $json.id }}"},{"column":"name","value":"fixed"}]}}`,
			"INSERT INTO `people` (`id`, `name`)", []any{7.0, "fixed"}},
		"mysql 2.4 upsert": {mysql, 2.4, `{"operation":"upsert","table":"people","dataMode":"defineBelow","columnToMatchOn":"id","valueToMatchOn":"={{ $json.id }}",
		  "valuesToSend":{"values":[{"column":"name","value":"={{ $json.name }}"}]}}`,
			"INSERT INTO `people` (`id`, `name`)", []any{7.0, "Ani"}},
		"postgres 1 insert": {postgres, 1, `{"table":"people","columns":"id, name,e-mail,missing"}`,
			`INSERT INTO "public"."people" ("e-mail", "id", "missing", "name")`, []any{"ani@example.com", 7.0, nil, "Ani"}},
		"postgres 1 update": {postgres, 1, `{"operation":"update","schema":"crm","table":"people","columns":"name"}`,
			`UPDATE "crm"."people" SET "name" = $1 WHERE "id" = $2`, []any{"Ani", 7.0}},
		"postgres 1 query": {postgres, 1, `{"operation":"executeQuery","query":"=SELECT * FROM people WHERE id = $1 AND name = $2","additionalFields":{"queryParams":"id,name"}}`,
			`SELECT * FROM people WHERE id = $1 AND name = $2`, []any{7.0, "Ani"}},
		"mysql 1 insert": {mysql, 1, `{"table":"people","columns":"id,name","options":{"ignore":true}}`,
			"INSERT IGNORE INTO `people` (`id`, `name`)", []any{7.0, "Ani"}},
		"mysql 1 update": {mysql, 1, `{"operation":"update","table":"people","updateKey":"id","columns":"name"}`,
			"UPDATE `people` SET `name` = ? WHERE `id` = ?", []any{"Ani", 7.0}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(test.nodeType, test.version, test.parameters))
			noBlockingIssues(t, result)
			imported := nodeByName(result.Document, "Legacy")
			sql, bound := importedStatement(t, imported, item)
			if !strings.Contains(sql, test.sql) {
				t.Errorf("SQL = %q, want it to contain %q", sql, test.sql)
			}
			if !reflect.DeepEqual(bound, test.bound) {
				t.Errorf("bound = %#v, want %#v", bound, test.bound)
			}
		})
	}
}

// Version 1 of the PostgreSQL node keeps its settings under additionalFields,
// where nothing read the ones that are options here.
func TestAVersionOneDatabaseNodeKeepsItsAdditionalFields(t *testing.T) {
	t.Parallel()
	result := importFixture(t, legacyNodeFixture("n8n-nodes-base.postgres", 1, `{"operation":"executeQuery","query":"SELECT 1",
	  "additionalFields":{"mode":"transaction","largeNumbersOutput":"numbers","newerThanThis":true}}`))
	noBlockingIssues(t, result)
	options, _ := nodeByName(result.Document, "Legacy").Parameters["options"].(map[string]any)
	want := map[string]any{nodes.SQLOptionQueryBatching: nodes.BatchingTransaction, nodes.SQLOptionLargeNumbersOutput: "numbers"}
	if !reflect.DeepEqual(options, want) {
		t.Errorf("options = %#v, want %#v", options, want)
	}
	if issue, found := issueOn(result, "options"); !found || issue.Severity != n8n.SeverityDropped || !strings.Contains(issue.Reason, "newerThanThis") {
		t.Errorf("issues = %+v, want one that says newerThanThis was dropped", result.Unsupported)
	}
}

// What cannot be carried is named, on the parameter its author set, and stops
// the import from looking finished.
func TestADatabaseWriteThatCannotBeMappedIsBlocked(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		nodeType   string
		version    float64
		parameters string
		field      string
		says       string
	}{
		"mysql by name":           {"n8n-nodes-base.mySql", 2.4, `{"table":"people"}`, "dataMode", "load them"},
		"postgres 2.1 by name":    {"n8n-nodes-base.postgres", 2.1, `{"operation":"update","table":"people","columnToMatchOn":"id"}`, "dataMode", "load them"},
		"mapper by name":          {"n8n-nodes-base.postgres", 2.5, `{"operation":"insert","table":"people","columns":{"mappingMode":"autoMapInputData","value":{},"schema":[]}}`, "columns", "load them"},
		"computed column":         {"n8n-nodes-base.mySql", 2, `{"table":"people","dataMode":"defineBelow","valuesToSend":{"values":[{"column":"={{ $json.c }}","value":"1"}]}}`, "valuesToSend.values[0].column", "{{ $json.c }}"},
		"computed match":          {"n8n-nodes-base.postgres", 2, `{"operation":"update","table":"people","columnToMatchOn":"={{ $json.k }}"}`, "columnToMatchOn", "{{ $json.k }}"},
		"version 1 computed list": {"n8n-nodes-base.postgres", 1, `{"table":"people","columns":"={{ $json.columns }}"}`, "columns", "{{ $json.columns }}"},
		"version 1 no columns":    {"n8n-nodes-base.mySql", 1, `{"table":"people"}`, "columns", "names no columns"},
		"query from expression":   {"n8n-nodes-base.postgres", 2.5, `{"operation":"executeQuery","query":"=SELECT * FROM {{ $json.table }}"}`, "query", "placeholders"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(test.nodeType, test.version, test.parameters))
			issue, found := issueOn(result, test.field)
			if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, test.says) {
				t.Fatalf("issues = %+v, want a blocking one on %s that says %q", result.Unsupported, test.field, test.says)
			}
			if count := len(blockingFor(result, "Legacy")); count != 1 {
				t.Errorf("%d blocking issues, want the one: %+v", count, result.Unsupported)
			}
		})
	}
}

// The rest of a select travels too: a limit, a sort and an output column an
// expression decides.
func TestASelectsExpressionsCross(t *testing.T) {
	t.Parallel()
	result := importFixture(t, sqlNodeFixture(`{"operation":"select","table":"people","limit":"={{ $json.n }}",
	  "sort":{"values":[{"column":"={{ $json.by }}","direction":"DESC"}]},"options":{"outputColumns":["={{ $json.by }}"]}}`))
	noBlockingIssues(t, result)
	sql, _ := importedStatement(t, nodeByName(result.Document, "Postgres"), map[string]any{"n": 3.0, "by": "age"})
	for _, want := range []string{`SELECT "age"`, `ORDER BY "age" DESC`, "LIMIT 3"} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL = %q, want %q", sql, want)
		}
	}
}

// A mapping goes back to n8n where that node, at the version written, reads it.
func TestAColumnMappingExportsInTheVersionsOwnShape(t *testing.T) {
	t.Parallel()
	document := func(nodeType string, version float64) n8n.Node {
		result := importFixture(t, legacyNodeFixture(nodeType, version, `{"operation":"update","table":"people","dataMode":"defineBelow",
		  "columnToMatchOn":"id","valueToMatchOn":"={{ $json.id }}","valuesToSend":{"values":[{"column":"name","value":"={{ $json.name }}"}]}}`))
		exported, err := n8n.Export(result.Document, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		return exportedNode(t, exported.Document, "Legacy")
	}
	mysql := document("n8n-nodes-base.mySql", 2.4)
	want := map[string]any{"values": []any{map[string]any{"column": "name", "value": "={{ $json.name }}"}}}
	if mysql.Parameters["valueToMatchOn"] != "={{ $json.id }}" || mysql.Parameters["columnToMatchOn"] != "id" || !reflect.DeepEqual(mysql.Parameters["valuesToSend"], want) {
		t.Errorf("MySQL parameters = %#v", mysql.Parameters)
	}
	postgres := document("n8n-nodes-base.postgres", 2.1)
	columns, _ := postgres.Parameters["columns"].(map[string]any)
	if postgres.TypeVersion < 2.2 || fmt.Sprint(columns["value"]) != "map[id:={{ $json.id }} name:={{ $json.name }}]" {
		t.Errorf("PostgreSQL went out at %v with columns %#v, want a version that has the mapper", postgres.TypeVersion, columns)
	}
}
