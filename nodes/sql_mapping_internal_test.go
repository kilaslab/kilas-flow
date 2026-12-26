package nodes

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The copy of the table's columns is the editor's. A workflow written over the
// API or by an agent names its columns and holds no copy.
func TestAMappingWithoutTheTablesColumnsWritesWhatItNames(t *testing.T) {
	item := workflow.Item{JSON: map[string]any{"email": "a@example.com", "tier": "gold"}}
	for name, columns := range map[string]map[string]any{
		"by hand":   {"mappingMode": "defineBelow", "value": item.JSON, "matchingColumns": []any{"email"}},
		"automatic": {"mappingMode": "autoMapInputData", "matchingColumns": []any{"email"}},
	} {
		for operation, want := range map[string]string{
			"insert": `INSERT INTO "customers" ("email", "tier")`,
			"upsert": `ON CONFLICT ("email") DO UPDATE SET "tier"`,
			"update": `UPDATE "customers" SET "tier" = $1`,
		} {
			statement, err := buildSQLStatement(sqlbuild.Postgres, map[string]any{
				"operation": operation, "columns": columns,
				"table": property.WriteLocator(property.Locator{Mode: "name", Value: "customers"}),
			}, nil, item, sqlOptions{})
			if err != nil || !strings.Contains(statement.SQL, want) {
				t.Errorf("%s, %s: %q, %v; want %q in it", operation, name, statement.SQL, err, want)
			}
		}
	}
}
