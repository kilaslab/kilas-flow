package nodes

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A limit of 0, such as what is left of a quota, read every row of the table.
func TestASQLSelectTakesTheLimitItsExpressionGives(t *testing.T) {
	marker := func(template string) any { return map[string]any{"mode": "expression", "value": template} }
	for name, test := range map[string]struct {
		limit     any
		all       bool
		want, err string
	}{
		"nothing left":             {marker("{{ $json.quota - $json.sent }}"), false, " LIMIT 0", ""},
		"some left":                {marker("{{ $json.quota - $json.sent + 7 }}"), false, " LIMIT 7", ""},
		"a text":                   {marker("{{ '7' }}"), false, " LIMIT 7", ""},
		"more than an int32 holds": {marker("{{ 1e12 }}"), false, " LIMIT 2147483647", ""},
		"below 0":                  {marker("{{ $json.sent - 101 }}"), false, "", `"Limit" must be a number of 0 or more, not "-1"`},
		"not there":                {marker("{{ $json.gone }}"), false, "", `"Limit" must be a number of 0 or more, not empty`},
		"an empty text":            {marker("{{ '' }}"), false, "", `"Limit" must be a number of 0 or more, not ""`},
		"a word":                   {marker("{{ 'ten' }}"), false, "", `"Limit" must be a number of 0 or more, not "ten"`},
		"return all":               {marker("{{ $json.gone }}"), true, `"customers"`, ""},
		"typed":                    {7.0, false, " LIMIT 7", ""},
		"typed 0":                  {0.0, false, `"customers"`, ""},
		"typed -1":                 {-1.0, false, `"customers"`, ""},
		"typed -1, a text":         {"-1", false, `"customers"`, ""},
		"an empty box":             {"", false, `"customers"`, ""},
		"no limit stored":          {nil, false, `"customers"`, ""},
	} {
		for _, dialect := range []sqlbuild.Dialect{sqlbuild.Postgres, sqlbuild.MySQL} {
			parameters := map[string]any{"operation": PostgresOperationSelect, "limit": test.limit, "returnAll": test.all,
				"table": property.WriteLocator(property.Locator{Mode: "name", Value: "customers"})}
			resolved, err := expression.Resolve(parameters, expression.Context{JSON: map[string]any{"quota": 100.0, "sent": 100.0}})
			if err != nil {
				t.Fatal(name, err)
			}
			statement, err := buildSQLStatement(dialect, resolved, parameters, workflow.Item{}, sqlOptions{})
			if test.err != "" {
				if err == nil || !strings.Contains(err.Error(), test.err) {
					t.Errorf("%s: %q, error = %v, want %s", name, statement.SQL, err, test.err)
				}
				continue
			}
			if got := strings.ReplaceAll(statement.SQL, "`", `"`); err != nil || !strings.HasSuffix(got, test.want) {
				t.Errorf("%s: %q, error = %v, want it to end with %s", name, statement.SQL, err, test.want)
			}
		}
	}
}
