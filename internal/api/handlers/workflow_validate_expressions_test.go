package handlers

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func expressionMarker(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

func setAssignments(rows ...map[string]any) map[string]any {
	list := make([]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, row)
	}
	return map[string]any{"mode": "manual", "assignments": map[string]any{"assignments": list}}
}

// readerDocument is Manual Trigger → Fetch orders → Reader → Later: Reader is
// the node under test, Fetch orders is upstream of it, and Later exists but
// runs after it.
func readerDocument(readerType string, parameters map[string]any) *validateWorkflowInput {
	set := func(id, name string) workflow.Node {
		return workflow.Node{
			ID: id, Name: name, Type: "kilasflow.set", TypeVersion: workflow.V(1),
			Parameters: setAssignments(map[string]any{"id": "a", "name": "id", "type": "number", "value": 1}),
		}
	}
	main := func(id, from, to string) workflow.Connection {
		return workflow.Connection{
			ID: id, Kind: workflow.ConnectionMain,
			Source: workflow.Endpoint{NodeID: from, Port: "main"},
			Target: workflow.Endpoint{NodeID: to, Port: "main"},
		}
	}
	return &validateWorkflowInput{Body: WorkflowDocumentInput{
		SchemaVersion: workflow.CurrentSchemaVersion,
		Name:          "Expressions",
		Nodes: []workflow.Node{
			{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)},
			set("fetch", "Fetch orders"),
			{ID: "reader", Name: "Reader", Type: readerType, TypeVersion: workflow.V(1), Parameters: parameters},
			set("later", "Later"),
		},
		Connections: []workflow.Connection{
			main("c1", "manual", "fetch"), main("c2", "fetch", "reader"), main("c3", "reader", "later"),
		},
		Settings: map[string]any{},
	}}
}

type wantDiagnostic struct {
	field  string
	reason string
}

// The dry run reports an expression naming a node the workflow does not
// have, and one that does not parse, at the node and the parameter by its
// label — and nothing for a name that exists, wherever it runs.
func TestValidateReportsExpressionsThatWouldFailOnEveryItem(t *testing.T) {
	http := func(extra map[string]any) map[string]any {
		parameters := map[string]any{"method": "GET", "url": "https://example.com", "authentication": "none"}
		for key, value := range extra {
			parameters[key] = value
		}
		return parameters
	}
	for _, row := range []struct {
		name       string
		nodeType   string
		parameters map[string]any
		want       []wantDiagnostic
	}{
		{
			name: "a name the workflow does not have, in $()", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`https://example.com/{{ $('Nope').item.json.id }}`)}),
			want: []wantDiagnostic{{"/nodes/2/parameters/url",
				`node "Reader": parameter "URL": no node named "Nope" in this workflow`}},
		},
		{
			name: "double quotes and $node[] both read", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`{{ $("Gone").item.json.a }}/{{ $node["Also gone"].json.b }}`)}),
			want: []wantDiagnostic{
				{"/nodes/2/parameters/url", `node "Reader": parameter "URL": no node named "Gone" in this workflow`},
				{"/nodes/2/parameters/url", `node "Reader": parameter "URL": no node named "Also gone" in this workflow`},
			},
		},
		{
			name: "$items and $node.Name", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`{{ $items('Ghost').length }}{{ $node.Phantom.json.x }}`)}),
			want: []wantDiagnostic{
				{"/nodes/2/parameters/url", `node "Reader": parameter "URL": no node named "Ghost" in this workflow`},
				{"/nodes/2/parameters/url", `node "Reader": parameter "URL": no node named "Phantom" in this workflow`},
			},
		},
		{
			name: "a Set row is named by its field", nodeType: "kilasflow.set",
			parameters: setAssignments(
				map[string]any{"id": "a", "name": "ok", "type": "string", "value": expressionMarker(`{{ $('Fetch orders').item.json.id }}`)},
				map[string]any{"id": "b", "name": "x", "type": "string", "value": expressionMarker(`{{ $('Nope').item.json.x }}`)},
			),
			want: []wantDiagnostic{{"/nodes/2/parameters/assignments/assignments/1/value",
				`node "Reader": parameter "Fields to set → x": no node named "Nope" in this workflow`}},
		},
		{
			name: "a name with quotes, spaces and unicode that does not exist", nodeType: "kilasflow.set",
			parameters: setAssignments(
				map[string]any{"id": "a", "name": "greeting", "type": "string", "value": expressionMarker(`{{ $('Ann\'s Café ☕').item.json.x }}`)},
			),
			want: []wantDiagnostic{{"/nodes/2/parameters/assignments/assignments/0/value",
				`node "Reader": parameter "Fields to set → greeting": no node named "Ann's Café ☕" in this workflow`}},
		},
		{
			name: "a key/value row", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"sendHeaders": true, "headers": map[string]any{
				"Authorization": expressionMarker(`Bearer {{ $('Auth').item.json.token }}`),
				"Accept":        "application/json",
			}}),
			want: []wantDiagnostic{{"/nodes/2/parameters/headers/Authorization",
				`node "Reader": parameter "Headers → Authorization": no node named "Auth" in this workflow`}},
		},
		{
			name: "a fixed collection row", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"method": "POST", "sendBody": true, "bodyType": "multipart", "formParts": map[string]any{
				nodes.HTTPFormPartsGroup: []any{map[string]any{"parameterType": nodes.HTTPFormText, "name": "note", "value": expressionMarker(`{{ $("Nope").item.json.note }}`)}},
			}}),
			want: []wantDiagnostic{{"/nodes/2/parameters/formParts/parts/0/value",
				`node "Reader": parameter "Form parts → note": no node named "Nope" in this workflow`}},
		},
		{
			name: "a collection's field", nodeType: "kilasflow.set",
			parameters: map[string]any{
				"mode": "manual",
				"assignments": map[string]any{"assignments": []any{
					map[string]any{"id": "a", "name": "x", "type": "string", "value": "fixed"},
				}},
				"options": map[string]any{"dotNotation": expressionMarker(`{{ $json.flag && }}`)},
			},
			want: []wantDiagnostic{{"/nodes/2/parameters/options/dotNotation",
				`node "Reader": parameter "Options → Support dot notation": expression ends where a value is expected`}},
		},
		{
			name: "a parse error", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`{{ $json.path + }}`)}),
			want: []wantDiagnostic{{"/nodes/2/parameters/url",
				`node "Reader": parameter "URL": expression ends where a value is expected`}},
		},
		{
			name: "an unclosed template", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`https://example.com/{{ $json.id`)}),
			want: []wantDiagnostic{{"/nodes/2/parameters/url",
				`node "Reader": parameter "URL": expression is missing its closing }}`}},
		},
		{
			name: "a function not on the allowlist", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`{{ require('fs') }}`)}),
			want: []wantDiagnostic{{"/nodes/2/parameters/url",
				`node "Reader": parameter "URL": expression calls require(), which is not an allowed function`}},
		},
		{
			name: "a parse error hides the names in the same template", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`{{ $('Nope').item.json.id + }}`)}),
			want: []wantDiagnostic{{"/nodes/2/parameters/url",
				`node "Reader": parameter "URL": expression ends where a value is expected`}},
		},
		{
			name: "a node that exists upstream", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`{{ $('Fetch orders').item.json.url }}`)}),
		},
		{
			name: "a node that exists but runs later is not an error here", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`{{ $('Later').first().json.url }}{{ $node["Manual Trigger"].json.x }}`)}),
		},
		{
			name: "a name built at run time is not checked", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": expressionMarker(`{{ $('Fetch ' + $json.which).item.json.url }}`)}),
		},
		{
			name: "a fixed string holding {{ }} is data", nodeType: "kilasflow.httpRequest",
			parameters: http(map[string]any{"url": `https://example.com/{{ $('Nope') + }}`}),
		},
		{
			name: "a Code node's source is not an expression", nodeType: nodes.CodeNodeType,
			parameters: map[string]any{"code": "// {{ $('Nope').item.json }} {{ $json.x + }}\nreturn items, nil"},
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			output, err := validationHandler(t, nil).ValidateDocument(context.Background(), readerDocument(row.nodeType, row.parameters))
			if err != nil {
				t.Fatalf("ValidateDocument() error = %v", err)
			}
			if output.Body.Valid != (len(row.want) == 0) {
				t.Errorf("valid = %v, want %v (diagnostics %#v)", output.Body.Valid, len(row.want) == 0, output.Body.Diagnostics)
			}
			if len(output.Body.Diagnostics) != len(row.want) {
				t.Fatalf("diagnostics = %#v, want %d", output.Body.Diagnostics, len(row.want))
			}
			for index, want := range row.want {
				got := output.Body.Diagnostics[index]
				if got.Severity != n8n.SeverityBlocking || got.NodeID != "reader" || got.NodeName != "Reader" ||
					got.Field != want.field || got.Reason != want.reason {
					t.Errorf("diagnostic %d = %#v\nwant blocking on reader at %s: %s", index, got, want.field, want.reason)
				}
			}
		})
	}
}

// A name that means nothing is a diagnostic when every item reads it. When
// only some get to it, it is a warning: a workflow that has never needed the
// fallback works, and the dry run must not call it invalid.
func TestValidateReportsNamesThatNeverHaveAValue(t *testing.T) {
	document := readerDocument("kilasflow.set", setAssignments(
		map[string]any{"id": "a", "name": "a", "type": "string", "value": expressionMarker(`{{ $foo.x }}`)},
		map[string]any{"id": "b", "name": "b", "type": "string", "value": expressionMarker(`{{ $evaluateExpression('1') }}`)},
		map[string]any{"id": "c", "name": "c", "type": "string", "value": expressionMarker(`{{ $json.c || foo }}`)},
	))
	output, err := validationHandler(t, nil).ValidateDocument(context.Background(), document)
	if err != nil {
		t.Fatalf("ValidateDocument() error = %v", err)
	}
	body := output.Body
	if body.Valid || len(body.Diagnostics) != 2 || len(body.Warnings) != 1 {
		t.Fatalf("validate = %#v, want two diagnostics and one warning", body)
	}
	for index, want := range []wantDiagnostic{
		{"/nodes/2/parameters/assignments/assignments/0/value", `node "Reader": parameter "Fields to set → a": expression root "$foo" is not supported; an expression can read $json, `},
		{"/nodes/2/parameters/assignments/assignments/1/value", `node "Reader": parameter "Fields to set → b": $evaluateExpression is not available in this runtime`},
	} {
		if got := body.Diagnostics[index]; got.Severity != n8n.SeverityBlocking || got.NodeID != "reader" || got.Field != want.field || !strings.HasPrefix(got.Reason, want.reason) {
			t.Errorf("diagnostic %d = %#v, want %s at %s", index, got, want.reason, want.field)
		}
	}
	if got := body.Warnings[0]; got.NodeID != "reader" || got.Field != "/nodes/2/parameters/assignments/assignments/2/value" ||
		!strings.HasPrefix(got.Reason, `node "Reader": parameter "Fields to set → c": foo is not defined; to read a field of the item, write $json.foo`) {
		t.Errorf("warning = %#v, want foo at the third row", got)
	}

	document = readerDocument("kilasflow.set", setAssignments(
		map[string]any{"id": "c", "name": "c", "type": "string", "value": expressionMarker(`{{ $json.c || foo }}`)},
	))
	if output, err = validationHandler(t, nil).ValidateDocument(context.Background(), document); err != nil || !output.Body.Valid || len(output.Body.Warnings) != 1 {
		t.Errorf("validate(only a name some items reach) = %#v, %v, want valid with a warning", output.Body, err)
	}
}

// What only the page settings of an HTTP Request can read is fine there and
// nowhere else, its own address included.
func TestValidateKnowsWhereThePagesAreRead(t *testing.T) {
	parameters := map[string]any{
		"method": "GET", "url": "https://x.example", "pagination": "nextUrl", "nextPageUrl": expressionMarker("{{ $response.body.next }}"),
		"pagesDoneWhen": "expression", "pagesDoneExpression": expressionMarker("{{ $pageCount > 3 && $request.qs.a }}"),
	}
	output, err := validationHandler(t, nil).ValidateDocument(context.Background(), readerDocument("kilasflow.httpRequest", parameters))
	if err != nil || !output.Body.Valid || len(output.Body.Warnings) != 0 {
		t.Errorf("validate = %#v, %v, want it valid", output.Body, err)
	}
	parameters["url"] = expressionMarker("https://x.example/{{ $pageCount }}")
	output, err = validationHandler(t, nil).ValidateDocument(context.Background(), readerDocument("kilasflow.httpRequest", parameters))
	if err != nil || output.Body.Valid || len(output.Body.Diagnostics) != 1 || output.Body.Diagnostics[0].Field != "/nodes/2/parameters/url" {
		t.Errorf("validate = %#v, %v, want the address refused", output.Body, err)
	}
}

// A disabled node never evaluates its parameters, so it is not reported; and
// a node the compiler also refuses keeps both of its problems.
func TestValidateExpressionChecksSkipOnlyNodesThatNeverRun(t *testing.T) {
	broken := map[string]any{"method": "GET", "authentication": "none", "url": expressionMarker(`{{ $('Nope').item.json.url }}`)}

	disabled := readerDocument("kilasflow.httpRequest", broken)
	disabled.Body.Nodes[2].Disabled = true
	output, err := validationHandler(t, nil).ValidateDocument(context.Background(), disabled)
	if err != nil {
		t.Fatalf("ValidateDocument() error = %v", err)
	}
	if !output.Body.Valid || len(output.Body.Diagnostics) != 0 {
		t.Errorf("validate(a disabled node reading $('Nope')) = %#v, want valid", output.Body)
	}

	// The compiler refuses the Set node for its missing assignments, and the
	// expression in its options is a second, separate problem.
	refused := readerDocument("kilasflow.set", map[string]any{
		"mode":    "manual",
		"options": map[string]any{"dotNotation": expressionMarker(`{{ $('Nope').item.json.flag }}`)},
	})
	output, err = validationHandler(t, nil).ValidateDocument(context.Background(), refused)
	if err != nil {
		t.Fatalf("ValidateDocument() error = %v", err)
	}
	var compiler, expressions int
	for _, diagnostic := range output.Body.Diagnostics {
		switch {
		case strings.Contains(diagnostic.Reason, `no node named "Nope"`):
			expressions++
		case diagnostic.NodeID == "reader":
			compiler++
		}
	}
	if output.Body.Valid || compiler == 0 || expressions != 1 {
		t.Errorf("validate(a refused node with a bad expression) = %#v, want the compiler's issue and the expression's", output.Body)
	}
}

// An n8n import turns any `=…` value into a marker, so a Set node's whole
// assignments list can be one expression. Its path ends at the list, and the
// dry run names the parameter by the label it has rather than failing.
func TestValidateNamesAnExpressionInPlaceOfAWholeAssignmentsList(t *testing.T) {
	document := readerDocument("kilasflow.set", map[string]any{
		"mode":        "manual",
		"assignments": map[string]any{"assignments": expressionMarker(`{{ $('Nope').all() }}`)},
	})
	output, err := validationHandler(t, nil).ValidateDocument(context.Background(), document)
	if err != nil {
		t.Fatalf("ValidateDocument() error = %v", err)
	}
	want := wantDiagnostic{"/nodes/2/parameters/assignments/assignments",
		`node "Reader": parameter "Fields to set": no node named "Nope" in this workflow`}
	var found bool
	for _, got := range output.Body.Diagnostics {
		if got.Field == want.field && got.Reason == want.reason && got.Severity == n8n.SeverityBlocking {
			found = true
		}
	}
	if output.Body.Valid || !found {
		t.Errorf("validate(assignments as one expression) = %#v\nwant a blocking diagnostic at %s: %s", output.Body, want.field, want.reason)
	}
}

func TestParameterPointerEscapesKeysAsJSONPointerDoes(t *testing.T) {
	if got := parameterPointer(3, []any{"headers", "a/b~c", 0}); got != "/nodes/3/parameters/headers/a~1b~0c/0" {
		t.Errorf("parameterPointer() = %q", got)
	}
}

type panickingLabelCatalog struct{}

func (panickingLabelCatalog) Lookup(string, workflow.TypeVersion) (workflow.NodeDefinition, bool) {
	return workflow.NodeDefinition{ParameterLabel: func(map[string]any, workflow.TypeVersion, []any) string {
		panic("labeller bug")
	}}, true
}

// A labeller that panics costs the diagnostic its label, not the dry run.
func TestExpressionDiagnosticsSurviveAPanickingLabeller(t *testing.T) {
	document := workflow.Document{Nodes: []workflow.Node{{
		ID: "reader", Name: "Reader", Type: "kilasflow.set", TypeVersion: workflow.V(1),
		Parameters: map[string]any{"assignments": map[string]any{"assignments": expressionMarker(`{{ $('Nope').all() }}`)}},
	}}}
	diagnostics, _ := expressionDiagnostics(document, panickingLabelCatalog{})
	want := `node "Reader": parameter "assignments.assignments": no node named "Nope" in this workflow`
	if len(diagnostics) != 1 || diagnostics[0].Reason != want {
		t.Errorf("expressionDiagnostics() = %#v, want one: %s", diagnostics, want)
	}
}

// TestValidateWarnsOfExpressionsWrittenAsText: an agent that leaves out the expression
// mark gets a filter that compares the braces, and nothing else tells.
func TestValidateWarnsOfExpressionsWrittenAsText(t *testing.T) {
	condition := func(left, right any) map[string]any {
		return map[string]any{"combinator": "and", "conditions": []any{
			map[string]any{"leftValue": left, "rightValue": right, "operator": map[string]any{"type": "string", "operation": "equals"}},
		}}
	}
	tests := map[string]struct {
		node       string
		parameters map[string]any
		// want is the pointer and a part of the reason of each warning.
		want [][2]string
	}{
		"both sides of a condition": {
			node: "kilasflow.if", parameters: map[string]any{"conditions": condition("{{ $json.tier }}", "{{ $json.a && '<b>' }}")},
			want: [][2]string{
				{"/nodes/2/parameters/conditions/conditions/0/leftValue", `node "Reader": parameter "Conditions → condition 1" holds {{ }} as plain text`},
				{"/nodes/2/parameters/conditions/conditions/0/rightValue", `write {"mode":"expression","value":"…"}`},
			},
		},
		"a filter": {
			node: nodes.FilterNodeType, parameters: map[string]any{"conditions": condition("{{ $json.tier }}", "gold")},
			want: [][2]string{{"/nodes/2/parameters/conditions/conditions/0/leftValue", "never evaluated"}},
		},
		"a rule of a Switch, in n8n's spelling": {
			node: nodes.SwitchNodeType, parameters: map[string]any{"mode": "rules", "rules": map[string]any{"values": []any{
				map[string]any{"conditions": condition("={{ $json.tier }}", "gold")},
			}}},
			want: [][2]string{{"/nodes/2/parameters/rules/values/0/conditions/conditions/0/leftValue", `"mode":"expression"`}},
		},
		"a value of Edit Fields": {
			node: "kilasflow.set", parameters: setAssignments(map[string]any{"id": "a", "name": "who", "type": "string", "value": "Hi {{ $json.name }}"}),
			want: [][2]string{{"/nodes/2/parameters/assignments/assignments/0/value", `"Fields to set → who"`}},
		},
		"with the mark": {node: "kilasflow.if", parameters: map[string]any{"conditions": condition(expressionMarker("{{ $json.tier }}"), "gold")}},
		"the template of another service": {
			node: "kilasflow.set", parameters: setAssignments(map[string]any{"id": "a", "name": "who", "type": "string", "value": "Hi {{name}} {{ $name }} $json.x"}),
		},
		"a program": {node: "kilasflow.jsCode", parameters: map[string]any{"mode": "runOnceForAllItems", "jsCode": "// {{ $json.x }}\nreturn items"}},
		"a note":    {node: nodes.StickyNoteNodeType, parameters: map[string]any{"content": "{{ $json.x }}"}},
		"what another template reads": {
			node: "kilasflow.if", parameters: map[string]any{"conditions": condition("{{ $jsonPath }}", "{{ $nodeName | quote }}")},
		},
		"a node that evaluates it all the same": {
			node: nodes.GmailNodeType, parameters: map[string]any{"operation": "send", "to": "a@example.com", "subject": "Hi {{ $json.name }}", "message": "x"},
		},
		"a parameter the node does not show": {
			node: "kilasflow.httpRequest", parameters: map[string]any{"url": "https://example.com", "sendBody": false, "body": "{{ $json.x }}"},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			answer, err := validationHandler(t, nil).ValidateDocument(context.Background(), readerDocument(test.node, test.parameters))
			if err != nil {
				t.Fatalf("ValidateDocument() error = %v", err)
			}
			var found []ValidationWarning
			for _, warning := range answer.Body.Warnings {
				if strings.Contains(warning.Reason, "$json") {
					t.Errorf("warning %q repeats the text, which may hold a key", warning.Reason)
				}
				if strings.Contains(warning.Reason, "plain text") {
					found = append(found, warning)
				}
			}
			if len(found) != len(test.want) {
				t.Fatalf("warnings = %+v, want %d", found, len(test.want))
			}
			for index, want := range test.want {
				if found[index].Field != want[0] || !strings.Contains(found[index].Reason, want[1]) || found[index].NodeID != "reader" {
					t.Errorf("warning %d = %+v, want %s with %s", index, found[index], want[0], want[1])
				}
			}
		})
	}
}

// A text in a switch or a number that is neither leaves it as if nobody had set it.
func TestValidateWarnsOfATextThatIsNoSwitchAndNoNumber(t *testing.T) {
	document := readerDocument("kilasflow.set", map[string]any{"mode": "manual", "duplicateItem": "yes", "duplicateCount": "2",
		"options":     map[string]any{"dotNotation": "off", "stripBinary": "true"},
		"assignments": map[string]any{"assignments": []any{map[string]any{"id": "a", "name": "who", "type": "string", "value": "yes"}}}})
	answer, err := validationHandler(t, nil).ValidateDocument(context.Background(), document)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, warning := range answer.Body.Warnings {
		if strings.Contains(warning.Reason, "holds another text") {
			found = append(found, warning.Field+" "+warning.Reason)
		}
	}
	want := []string{
		`/nodes/2/parameters/duplicateItem node "Reader": parameter "Duplicate item" takes true or false and holds another text, so it may count as not set`,
		`/nodes/2/parameters/options/dotNotation node "Reader": parameter "Options → Support dot notation" takes true or false and holds another text, so it may count as not set`,
	}
	if !answer.Body.Valid || !slices.Equal(found, want) {
		t.Errorf("valid = %v, warnings = %q, want %q", answer.Body.Valid, found, want)
	}
}
