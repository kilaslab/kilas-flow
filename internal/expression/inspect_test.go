package expression_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// A name nothing gives a value to is listed with why, and with whether every
// evaluation reads it. Each row is evaluated too, in a place that allows all a
// workflow's node may read, so what Inspect says is what a run does.
func TestInspectListsTheNamesThatNeverHaveAValue(t *testing.T) {
	ctx := testContext()
	ctx.AllowFromAI = true
	ctx.Tool = map[string]any{"name": "refund"}
	ctx.Vars = map[string]any{"region": "eu"}
	const field = "; to read a field of the item, write $json."
	for _, row := range []struct {
		name     string
		template string
		// want is each name and the start of its reason; a name only some
		// evaluations reach starts with "maybe ".
		want []string
	}{
		{"an unknown root", `{{ $foo.x }}`, []string{`$foo: expression root "$foo" is not supported; an expression can read $json, $input, `}},
		{"an unknown bare name", `{{ foo }}`, []string{"foo: foo is not defined" + field + "foo"}},
		{"its member", `{{ body.email }}`, []string{"body: body is not defined" + field + "body"}},
		{"a JavaScript global that is not here", `{{ Date }}`, []string{"Date: Date is not defined; an expression can read Array, Boolean, DateTime, "}},
		{"a function that never answers", `{{ $jmespath($json, 'a') }}`, []string{"$jmespath: $jmespath is not available in this runtime; read the field directly"}},
		{"a function that is not called", `{{ $items }}`, []string{"$items: $items is a function and has to be called"}},
		{"a method called as a function", `{{ concat('a', 'b') }}`, []string{"concat: concat is not a function"}},
		{"a function its namespace does not have", `{{ Math.keys($json) }}`, []string{"Math.keys: Math.keys is not a function"}},
		{"a root of a pack's own templates", `{{ $parameter.url }}`, []string{`$parameter: expression root "$parameter" is only available in a node pack's routing templates`}},
		{"in text, an argument, a list, an object and a placeholder", "a {{ [a1, {k: a2}].concat(String(a3)) }} b {{ `${a4}` }}",
			[]string{"a1: ", "a2: ", "a3: ", "a4: "}},
		{"an argument of an optional call", `{{ $json.missing?.concat(foo) }}`, []string{"foo: "}},
		{"the left side and the test", `{{ (foo || 1) + (bar ? 1 : 2) }}`, []string{"foo: ", "bar: "}},
		{"twice, once for certain", `{{ $json.name || foo }}{{ foo }}`, []string{"foo: "}},

		{"behind ||", `{{ $json.name || foo }}`, []string{"maybe foo: "}},
		{"behind &&", `{{ $json.missing && foo.bar }}`, []string{"maybe foo: "}},
		{"behind ??", `{{ $json.name ?? $foo }}`, []string{"maybe $foo: "}},
		{"a side of ?:", `{{ $json.name ? 1 : foo }}`, []string{"maybe foo: "}},
		{"an optional index", `{{ $json.missing?.[foo] }}`, []string{"maybe foo: "}},
		{"the body of an arrow over an empty list", `{{ [].map(x => x + foo) }}`, []string{"maybe foo: "}},

		{"the roots", `{{ [$json, $input, $node, $env, $execution, $workflow, $itemIndex, $runIndex, $vars, $now, $today, $tool].length }}`, nil},
		{"the globals", `{{ [JSON, Math, Object, Array, Number, String, Boolean, DateTime].length + Math.PI }}`, nil},
		{"the functions", `{{ parseInt('1') + Number('2') + $items().length + Math.max(1, 2) + DateTime.fromISO('2026-01-01').year }}`, nil},
		{"what an agent fills in", `{{ $fromAI('a') }}`, nil},
		{"an arrow's parameters", `{{ $json.tags.map((foo, $bar) => foo + $bar) }}`, nil},
		{"in an arrow inside", `{{ $json.tags.map(foo => ['x'].map(bar => foo + bar)) }}`, nil},
		{"a parameter that hides a namespace", `{{ [[3]].map(Math => Math.concat([1])) }}`, nil},
		{"names after a dot, keys and text", `{{ $json.foo + {bar: 1}.bar + 'baz' + $json.Date }} qux`, nil},
		{"literals", `{{ [true, false, null, undefined].length }}`, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			inspection, err := expression.Inspect(row.template)
			if err != nil {
				t.Fatalf("Inspect(%q) error = %v", row.template, err)
			}
			_, failure := expression.Evaluate(row.template, ctx)
			certain := false
			var got []string
			for _, name := range inspection.Unresolved {
				line := name.Name + ": " + name.Reason
				if !name.Always {
					line = "maybe " + line
				}
				certain = certain || name.Always
				got = append(got, line)
			}
			if len(got) != len(row.want) {
				t.Fatalf("Inspect(%q).Unresolved = %q, want %q", row.template, got, row.want)
			}
			for index, want := range row.want {
				if !strings.HasPrefix(got[index], want) {
					t.Errorf("Inspect(%q).Unresolved[%d] = %q, want it to start with %q", row.template, index, got[index], want)
				}
			}
			if certain != (failure != nil) {
				t.Errorf("Evaluate(%q) error = %v, but Inspect found %q", row.template, failure, got)
			}
		})
	}
}

// No expression of a workflow this repository ships or teaches reads a name
// that never has a value, so the check raises no false alarm on them.
func TestNoShippedExpressionReadsANameWithoutAValue(t *testing.T) {
	fenced := regexp.MustCompile("(?s)```json\n(.*?)```")
	count := 0
	var check func(file string, value any)
	check = func(file string, value any) {
		switch typed := value.(type) {
		case map[string]any:
			for _, site := range expression.ParameterExpressions(typed) {
				count++
				for _, name := range site.Unresolved {
					t.Errorf("%s: %s: %s", file, site.Template, name.Reason)
				}
			}
		case []any:
			for _, entry := range typed {
				check(file, entry)
			}
		}
	}
	for _, root := range []string{"examples", "skills", "e2e", "packs", "nodes/testdata", "web/src/lib/samples", "docs/src/content/docs"} {
		err := filepath.WalkDir(filepath.Join("..", "..", root), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if entry.Name() == "node_modules" {
					return fs.SkipDir
				}
				return nil
			}
			extension := filepath.Ext(path)
			if extension != ".json" && extension != ".md" {
				return nil
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			documents := [][]byte{content}
			if extension == ".md" {
				documents = nil
				for _, block := range fenced.FindAllSubmatch(content, -1) {
					documents = append(documents, block[1])
				}
			}
			for _, document := range documents {
				var value any
				if json.Unmarshal(document, &value) == nil {
					check(path, value)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if count < 300 {
		t.Errorf("read %d expressions, want the few hundred the examples hold", count)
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

// isExecuted is asked about a node on the branch that was not taken, so it
// answers false there. Reading that node's items stays an error.
func TestIsExecutedOfANodeThatDidNotRunIsFalse(t *testing.T) {
	ran := expression.NodeItem{JSON: map[string]any{"v": "a"}, Items: []map[string]any{{"v": "a"}}}
	known := expression.Context{
		JSON:      map[string]any{},
		NodeItems: map[string]expression.NodeItem{"Ran": ran},
		Workflow:  expression.WorkflowContext{NodeNames: []string{"Ran", "Yes"}},
	}
	for template, want := range map[string]any{
		`{{ $('Ran').isExecuted }}`: true,
		`{{ $('Yes').isExecuted }}`: false,
		`{{ $('Yes').isExecuted ? $('Yes').first().json.v : $('Ran').first().json.v }}`: "a",
		`{{ $if($('Yes').isExecuted, 1, 2) }}`:                                          float64(2),
	} {
		if got, err := expression.Evaluate(template, known); err != nil || got != want {
			t.Errorf("Evaluate(%q) = %v, %v; want %v", template, got, err, want)
		}
	}
	want := `$('Nope'): no node named "Nope" in this workflow`
	if _, err := expression.Evaluate(`{{ $('Nope').isExecuted }}`, known); err == nil || err.Error() != want {
		t.Errorf("isExecuted of a node the workflow does not have: %v, want %q", err, want)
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
