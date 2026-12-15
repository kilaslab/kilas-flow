package nodes_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// A SQL node's WHERE rows list only the operations its builder turns into
// SQL: each declared operation builds, in both dialects, for the filter rows
// the editor writes. An operation listed but refused here would be a choice
// that saves and then fails every run.
func TestSQLWhereListsOnlyOperationsTheBuilderBuilds(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	for _, target := range []struct {
		nodeType string
		version  workflow.TypeVersion
		dialect  sqlbuild.Dialect
	}{
		{nodes.PostgresNodeType, nodes.PostgresV2Version, sqlbuild.Postgres},
		{nodes.MySQLNodeType, nodes.MySQLV2Version, sqlbuild.MySQL},
	} {
		definition, found := registry.Get(target.nodeType, target.version)
		if !found {
			t.Fatalf("%s %s is not registered", target.nodeType, target.version)
		}
		var operations []string
		for _, parameter := range definition.Parameters {
			if parameter.Key == "where" && parameter.TypeOptions != nil {
				operations = parameter.TypeOptions.Operations
			}
		}
		if len(operations) == 0 {
			t.Fatalf("%s: the where field declares no operations, so the editor would offer the whole filter vocabulary", target.nodeType)
		}
		for _, operation := range operations {
			statement, err := nodes.BuildSQLStatementForTest(target.dialect, map[string]any{
				"operation": "select",
				"table":     property.WriteLocator(property.Locator{Mode: "name", Value: "customers"}),
				"where": map[string]any{
					"combinator": "and",
					"conditions": []any{map[string]any{
						"leftValue":  "tier",
						"operator":   map[string]any{"type": "string", "operation": operation},
						"rightValue": "gold",
					}},
				},
			})
			if err != nil {
				t.Errorf("%s: the editor offers %q, which does not build: %v", target.nodeType, operation, err)
				continue
			}
			if !strings.Contains(statement.SQL, "WHERE") {
				t.Errorf("%s %q: SQL = %q, want a WHERE clause", target.nodeType, operation, statement.SQL)
			}
		}
	}
}

// A definition read from the registry is a copy: changing its operations
// list does not change what the next reader is told.
func TestSQLWhereOperationsAreCopiedOnRead(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	read := func() []string {
		definition, _ := registry.Get(nodes.PostgresNodeType, nodes.PostgresV2Version)
		for _, parameter := range definition.Parameters {
			if parameter.Key == "where" {
				return parameter.TypeOptions.Operations
			}
		}
		return nil
	}
	first := read()
	first[0] = "changed"
	if second := read(); second[0] == "changed" {
		t.Fatal("a caller's edit to a read definition reached the registry's copy")
	}
}
