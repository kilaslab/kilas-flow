package expression_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func marker(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

// Inspect lists the node names a template reads by a literal, in every
// spelling a workflow uses, and nothing it does not read.
func TestInspectListsTheNodesATemplateNamesLiterally(t *testing.T) {
	for _, row := range []struct {
		name     string
		template string
		want     []string
	}{
		{"single quotes", `{{ $('Fetch orders').item.json.id }}`, []string{"Fetch orders"}},
		{"double quotes", `{{ $("Fetch orders").first().json }}`, []string{"Fetch orders"}},
		{"a backtick with no placeholder", "{{ $(`Fetch orders`).all() }}", []string{"Fetch orders"}},
		{"legacy $node index", `{{ $node["Webhook"].json.body }}`, []string{"Webhook"}},
		{"legacy $node index, single quotes", `{{ $node['Webhook'].json }}`, []string{"Webhook"}},
		{"legacy $node member", `{{ $node.Webhook.json }}`, []string{"Webhook"}},
		{"$items", `{{ $items('Split').length }}`, []string{"Split"}},
		{"$items with an output", `{{ $items("Split", 1)[0].json }}`, []string{"Split"}},
		{"an escaped quote in the name", `{{ $('Ann\'s list').item.json }}`, []string{"Ann's list"}},
		{"a double quote in the name", `{{ $("Say \"hi\"").item.json }}`, []string{`Say "hi"`}},
		{"unicode", `{{ $('Café ☕ 注文').item.json }}`, []string{"Café ☕ 注文"}},
		{"a unicode escape", `{{ $('Café').item.json }}`, []string{"Café"}},
		{"several segments, each name once, in order", `{{ $('B').item.json.x }}-{{ $('A').item.json.y }}-{{ $('B').first().json }}`, []string{"B", "A"}},
		{"inside an arrow function", `{{ $input.all().map(i => $('Lookup').first().json[i.json.id]) }}`, []string{"Lookup"}},
		{"inside a ternary, a template placeholder and an object", "{{ $json.ok ? `${$('A').item.json.v}` : {x: $node['B'].json} }}", []string{"A", "B"}},
		{"inside a call's argument", `{{ JSON.stringify($('Payload').item.json) }}`, []string{"Payload"}},
		{"a name built at run time is not a literal", `{{ $('Row ' + $json.n).item.json }}`, nil},
		{"a template with a placeholder is not a literal", "{{ $(`Row ${$json.n}`).item.json }}", nil},
		{"a $node index that is not a literal", `{{ $node[$json.source].json }}`, nil},
		{"$items with no name reads the input", `{{ $items().length }}`, nil},
		{"a reference inside a string literal is text", `{{ "$('Nope')" + $json.x }}`, nil},
		{"a reference outside {{ }} is text", `see $('Nope') and {{ $json.x }}`, nil},
		{"a fixed string", `$('Nope')`, nil},
		{"a $json read named like a node is not a node", `{{ $json.node }}`, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			inspection, err := expression.Inspect(row.template)
			if err != nil {
				t.Fatalf("Inspect(%q) error = %v", row.template, err)
			}
			if !slices.Equal(inspection.NodeNames, row.want) {
				t.Errorf("Inspect(%q).NodeNames = %q, want %q", row.template, inspection.NodeNames, row.want)
			}
		})
	}
}

// An arrow parameter spelled `$node` shadows the root inside the arrow, as it
// does when the template runs: `$node.json` there reads the item the arrow
// was given. `$('Name')` and `$items('Name')` read a node whatever is bound,
// in the evaluator and so here. Each row is also evaluated, so Inspect agrees
// with the run: a shadowed read runs, `$('Missing')` and `$items('Missing')`
// fail on the name, and `$node.Missing` reads nothing, which validate reports
// all the same.
func TestInspectFollowsArrowParametersThatShadowNodeRoots(t *testing.T) {
	ctx := testContext()
	ctx.Input = map[string][]map[string]any{"main": {{"a": "x"}, {"a": "y"}}}
	ctx.NodeItems = map[string]expression.NodeItem{
		"Real": {JSON: map[string]any{"v": "r"}, Items: []map[string]any{{"v": "r"}}, Paired: map[string]any{"v": "r"}},
	}
	ctx.Workflow = expression.WorkflowContext{NodeNames: []string{"Real"}}
	for _, row := range []struct {
		name     string
		template string
		want     []string
		fails    bool
	}{
		{"a $node parameter's member", `{{ $input.all().map($node => $node.json.a) }}`, nil, false},
		{"a $node parameter's index", `{{ $input.all().map($node => $node["json"].a) }}`, nil, false},
		{"a $node parameter among several", `{{ $input.all().map((item, $node) => $node.json.a) }}`, nil, false},
		{"a $node parameter seen from a nested arrow", `{{ $input.all().map($node => ["n"].map(n => $node.json.a + n)) }}`, nil, false},
		{"a $node parameter of a nested arrow", `{{ $input.all().map(item => ["n"].map($node => $node.length)) }}`, nil, false},
		{"the root again after the arrow", `{{ $input.all().map($node => $node.json.a).length + $node.Missing.json.v }}`, []string{"Missing"}, false},
		{"the root in an arrow with another parameter", `{{ $input.all().map(item => $node.Missing.json.v) }}`, []string{"Missing"}, false},
		{"the root beside a nested arrow that shadows it", `{{ $input.all().map(item => ["n"].map($node => $node.length).length + $node["Missing"].json.v) }}`, []string{"Missing"}, false},
		{"$items reads a node whatever is bound", `{{ $input.all().map($items => $items('Missing').length) }}`, []string{"Missing"}, true},
		{"$( reads a node whatever is bound", `{{ $input.all().map($ => $('Missing').first().json.v) }}`, []string{"Missing"}, true},
		{"a node that exists, after a shadowing arrow", `{{ $input.all().map($node => $node.json.a).join() + $node.Real.json.v }}`, []string{"Real"}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			inspection, err := expression.Inspect(row.template)
			if err != nil {
				t.Fatalf("Inspect(%q) error = %v", row.template, err)
			}
			if !slices.Equal(inspection.NodeNames, row.want) {
				t.Errorf("Inspect(%q).NodeNames = %q, want %q", row.template, inspection.NodeNames, row.want)
			}
			_, err = expression.Evaluate(row.template, ctx)
			if row.fails {
				if err == nil || !strings.Contains(err.Error(), `no node named "Missing"`) {
					t.Errorf("Evaluate(%q) error = %v, want it to fail on the node Inspect listed", row.template, err)
				}
			} else if err != nil {
				t.Errorf("Evaluate(%q) error = %v, want it to run", row.template, err)
			}
		})
	}
}

// A template that does not parse is reported with the error evaluation
// returns, so the dry run and the run say the same thing.
func TestInspectReportsWhatEvaluationWouldFailOnEveryItem(t *testing.T) {
	for _, row := range []struct {
		name     string
		template string
		want     string
	}{
		{"a dangling operator", `{{ $json.path + }}`, "expression ends where a value is expected"},
		{"an unclosed call", `{{ $('A' }}`, `expression ends where "," is expected`},
		{"a missing closing brace pair", `{{ $json.x`, "expression is missing its closing }}"},
		{"a function that is not on the allowlist", `{{ require('fs') }}`, "require(), which is not an allowed function"},
		{"an empty body", `{{ }}`, "expression is empty"},
		{"the second segment", `{{ $json.ok }} and {{ $json. }}`, "expression"},
		{"a bare $", `{{ $.x }}`, "$ needs a node name"},
	} {
		t.Run(row.name, func(t *testing.T) {
			_, err := expression.Inspect(row.template)
			if err == nil {
				t.Fatalf("Inspect(%q) parsed; want an error", row.template)
			}
			if !strings.Contains(err.Error(), row.want) {
				t.Errorf("Inspect(%q) error = %q, want it to contain %q", row.template, err, row.want)
			}
			// The same text the run would fail with.
			_, evaluated := expression.Evaluate(row.template, expression.Context{JSON: map[string]any{}})
			if evaluated == nil || evaluated.Error() != err.Error() {
				t.Errorf("Evaluate(%q) error = %v, want the same as Inspect's %q", row.template, evaluated, err)
			}
		})
	}
}

// Only expression markers are read, wherever they sit in the tree, and in an
// order that does not depend on map iteration.
func TestParameterExpressionsReadsEveryMarkerAndNothingElse(t *testing.T) {
	parameters := map[string]any{
		"url": marker(`{{ $('A').item.json.url }}`),
		// A fixed string that happens to hold {{ }} is data.
		"note": `{{ $('Fixed').item.json }}`,
		// So is a Code node's source, whatever it contains.
		"code": "return $('Code ref').all().map(i => i.json) // {{ $('Also code') }}",
		"assignments": map[string]any{"assignments": []any{
			map[string]any{"name": "x", "value": marker(`{{ $('B').item.json.x }}`)},
			map[string]any{"name": "y", "value": "fixed"},
			map[string]any{"name": "z", "value": marker(`{{ $json.z + }}`)},
		}},
		"options": map[string]any{
			"headers": map[string]any{"parameters": []any{
				map[string]any{"name": "Authorization", "value": marker(`Bearer {{ $node["Auth"].json.token }}`)},
			}},
		},
		"timeout": 30,
		"empty":   nil,
	}
	sites := expression.ParameterExpressions(parameters)
	type got struct {
		path  string
		names []string
		err   bool
	}
	var found []got
	for _, site := range sites {
		found = append(found, got{expression.PathString(site.Path), site.NodeNames, site.Err != nil})
	}
	want := []got{
		{"assignments.assignments[0].value", []string{"B"}, false},
		{"assignments.assignments[2].value", nil, true},
		{"options.headers.parameters[0].value", []string{"Auth"}, false},
		{"url", []string{"A"}, false},
	}
	if len(found) != len(want) {
		t.Fatalf("ParameterExpressions() = %+v, want %+v", found, want)
	}
	for index := range want {
		if found[index].path != want[index].path || !slices.Equal(found[index].names, want[index].names) || found[index].err != want[index].err {
			t.Errorf("site %d = %+v, want %+v", index, found[index], want[index])
		}
	}
	if sites[0].Template != `{{ $('B').item.json.x }}` {
		t.Errorf("site 0 template = %q", sites[0].Template)
	}
}

// A failing expression names the parameter it sits in: by its label when the
// context can say, by its stored path when it cannot.
func TestResolveNamesTheParameterAnExpressionFailedIn(t *testing.T) {
	parameters := map[string]any{"assignments": map[string]any{"assignments": []any{
		map[string]any{"name": "ok", "value": marker("{{ 1 }}")},
		map[string]any{"name": "x", "value": marker(`{{ $('Nope').item.json.x }}`)},
	}}}

	_, err := expression.Resolve(parameters, expression.Context{})
	var failure *expression.ParameterError
	if !errors.As(err, &failure) {
		t.Fatalf("Resolve() error = %#v, want a *ParameterError", err)
	}
	if got := expression.PathString(failure.Path); got != "assignments.assignments[1].value" {
		t.Errorf("path = %q", got)
	}
	if want := `parameter "assignments.assignments[1].value": $('Nope') names a node that has not produced output in this run`; err.Error() != want {
		t.Errorf("Resolve() error = %q, want %q", err, want)
	}

	var asked []any
	var askedTemplate string
	labelled := expression.Context{ParameterLabel: func(path []any, template string) string {
		asked, askedTemplate = path, template
		return "Fields to set → x"
	}}
	_, err = expression.Resolve(parameters, labelled)
	if want := `parameter "Fields to set → x": $('Nope') names a node that has not produced output in this run`; err == nil || err.Error() != want {
		t.Errorf("Resolve() with labels error = %v, want %q", err, want)
	}
	if expression.PathString(asked) != "assignments.assignments[1].value" || askedTemplate != `{{ $('Nope').item.json.x }}` {
		t.Errorf("the labeller was asked for %v / %q", asked, askedTemplate)
	}

	// A labeller that declines keeps the stored path.
	declining := expression.Context{ParameterLabel: func([]any, string) string { return "" }}
	if _, err := expression.Resolve(parameters, declining); err == nil || !strings.HasPrefix(err.Error(), `parameter "assignments.assignments[1].value": `) {
		t.Errorf("Resolve() with a declining labeller error = %v", err)
	}
}

// A labeller that panics costs the label, not the run: Resolve still returns
// the expression's own failure, at the stored path.
func TestAPanickingLabellerKeepsTheStoredPath(t *testing.T) {
	marker := func(template string) map[string]any { return map[string]any{"mode": "expression", "value": template} }
	parameters := map[string]any{"assignments": map[string]any{"assignments": marker(`{{ $('Nope').all() }}`)}}
	panicking := expression.Context{ParameterLabel: func([]any, string) string { panic("labeller bug") }}

	_, err := expression.Resolve(parameters, panicking)
	want := `parameter "assignments.assignments": $('Nope') names a node that has not produced output in this run`
	if err == nil || err.Error() != want {
		t.Errorf("Resolve() with a panicking labeller error = %v, want %q", err, want)
	}
}

// A read of a node with no output says which mistake it is once the
// workflow's node names are known: a name the workflow does not have, or a
// node that did not run before this one.
func TestANodeWithNoOutputIsToldApartFromANodeThatDoesNotExist(t *testing.T) {
	ran := expression.NodeItem{JSON: map[string]any{"v": "a"}, Items: []map[string]any{{"v": "a"}}}
	known := expression.Context{
		JSON:      map[string]any{},
		NodeItems: map[string]expression.NodeItem{"Ran": ran},
		Workflow:  expression.WorkflowContext{NodeNames: []string{"Ran", "Yes", "Ann's list"}},
	}
	unknown := known
	unknown.Workflow.NodeNames = nil
	for _, row := range []struct {
		name     string
		ctx      expression.Context
		template string
		want     string
	}{
		{"$() of a name the workflow does not have", known, `{{ $('Nope').item.json.x }}`, `$('Nope'): no node named "Nope" in this workflow`},
		{"$() of a node that did not run", known, `{{ $('Yes').first().json }}`, `$('Yes'): node "Yes" did not run before this one in this execution, so it has no output to read`},
		{"$() of a quoted name that did not run", known, `{{ $("Ann's list").item.json }}`, `$('Ann's list'): node "Ann's list" did not run before this one in this execution, so it has no output to read`},
		{"$items of a name the workflow does not have", known, `{{ $items('Nope') }}`, `$items('Nope'): no node named "Nope" in this workflow`},
		{"$items of a node that did not run", known, `{{ $items('Yes') }}`, `$items('Yes'): node "Yes" did not run before this one in this execution, so it has no output to read`},
		{"names not known keep the one message", unknown, `{{ $('Nope').item.json.x }}`, `$('Nope') names a node that has not produced output in this run`},
	} {
		t.Run(row.name, func(t *testing.T) {
			_, err := expression.Evaluate(row.template, row.ctx)
			if err == nil || err.Error() != row.want {
				t.Errorf("Evaluate(%q) error = %v, want %q", row.template, err, row.want)
			}
		})
	}
	// A node that ran still reads, whatever the list says.
	if value, err := expression.Evaluate(`{{ $('Ran').first().json.v }}`, known); err != nil || value != "a" {
		t.Errorf("$('Ran').first().json.v = %v, %v; want a", value, err)
	}
}

func TestPathStringWritesAPathAsAJSONReaderWould(t *testing.T) {
	for _, row := range []struct {
		path []any
		want string
	}{
		{[]any{"url"}, "url"},
		{[]any{"a", "b", 0, "c"}, "a.b[0].c"},
		{[]any{"rows", 2, 0}, "rows[2][0]"},
		{nil, ""},
	} {
		if got := expression.PathString(row.path); got != row.want {
			t.Errorf("PathString(%v) = %q, want %q", row.path, got, row.want)
		}
	}
}
