package nodes

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/sqlbuild"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Delete with a pattern that an expression left with % alone took every row with a value.
func TestASQLDeleteRefusesAPatternWhoseExpressionCameToNothing(t *testing.T) {
	marker := func(template string) any { return map[string]any{"mode": "expression", "value": template} }
	row := func(operator string, value any) any {
		return []any{map[string]any{"field": "city", "operator": "equals", "value": "Solo"},
			map[string]any{"field": "name", "operator": operator, "value": value}}
	}
	editor := func(value any) any {
		return map[string]any{"combinator": "and", "conditions": []any{map[string]any{
			"leftValue": "name", "operator": map[string]any{"operation": "ilike"}, "rightValue": value}}}
	}
	for name, test := range map[string]struct {
		where   any
		refused bool
	}{
		"nothing":                    {row("like", marker("%{{ $json.name }}%")), true},
		"an empty text, ilike":       {row("ilike", marker("%{{ $json.empty }}%")), true},
		"two parts":                  {row("like", marker("%{{ $json.name }} {{ $json.last }}%")), true},
		"the editor's rows":          {editor(marker("{{ $json.name }}%")), true},
		"the whole list":             {marker("{{ [{field: 'name', operator: 'like', value: '%'}] }}"), true},
		"a name":                     {row("like", marker("%{{ $json.city }}%")), false},
		"typed":                      {row("like", "%"), false},
		"typed, the editor's rows":   {editor("%%"), false},
		"nothing at all":             {row("like", marker("{{ $json.name }}")), false},
		"another operator":           {row("equals", marker("%{{ $json.name }}%")), false},
		"a star is a letter in SQL":  {row("like", marker("*{{ $json.name }}%")), false},
		"a percent sign, as a value": {row("like", marker(`\%{{ $json.name }}`)), false},
	} {
		for _, dialect := range []sqlbuild.Dialect{sqlbuild.Postgres, sqlbuild.MySQL} {
			parameters := map[string]any{"deleteCommand": "delete", "where": test.where,
				"table": property.WriteLocator(property.Locator{Mode: "name", Value: "customers"})}
			resolved, err := expression.Resolve(parameters, expression.Context{JSON: map[string]any{"city": "Solo", "empty": ""}})
			if err != nil {
				t.Fatal(name, err)
			}
			for operation, refused := range map[string]bool{PostgresOperationDeleteTable: test.refused, PostgresOperationSelect: false} {
				resolved["operation"] = operation
				statement, err := buildSQLStatement(dialect, resolved, parameters, workflow.Item{}, sqlOptions{})
				if refused != (err != nil && strings.Contains(err.Error(), "left only wildcards")) || !refused && err != nil {
					t.Errorf("%s, %s: %q, error = %v, want refused = %v", name, operation, statement.SQL, err, refused)
				}
			}
			resolved["operation"], resolved["deleteCommand"] = PostgresOperationDeleteTable, "truncate"
			if _, err := buildSQLStatement(dialect, resolved, parameters, workflow.Item{}, sqlOptions{}); err != nil {
				t.Errorf("%s, truncate reads no conditions: %v", name, err)
			}
		}
	}
}

// The form the Session keys' texts give: without a phone number it is nothing, and is
// refused. 'wa-' + $json.phone would be "wa-undefined" for everyone.
func TestASessionKeyWithoutItsPartIsRefusedInTheFormTheTextGives(t *testing.T) {
	for name, test := range map[string]struct {
		json map[string]any
		want string
	}{
		"there":   {map[string]any{"phone": "628123"}, "wa-628123"},
		"missing": {map[string]any{}, ""},
		"null":    {map[string]any{"phone": nil}, ""},
		"empty":   {map[string]any{"phone": ""}, ""},
	} {
		template := "{{ $json.phone && 'wa-' + $json.phone }}"
		if !strings.Contains(sessionKeyDescription, template) {
			t.Fatalf("the text does not give %s", template)
		}
		for _, mode := range []string{sessionIDTypeCustomKey, sessionIDTypeFromInput} {
			resolved, err := expression.Resolve(map[string]any{"sessionIdType": mode,
				"sessionKey": map[string]any{"mode": "expression", "value": template}}, expression.Context{JSON: test.json})
			if err != nil {
				t.Fatal(name, err)
			}
			key, err := resolveSessionKey("Memory", resolved)
			if key, _, _ = strings.Cut(key, "__"); key != test.want || (err == nil) != (test.want != "") {
				t.Errorf("%s, %s: %q, %v, want %q", name, mode, key, err, test.want)
			}
		}
	}
}
