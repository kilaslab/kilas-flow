package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// suspendNode runs one node that is expected to suspend, and returns the
// suspension with the page it carries decoded.
func suspendNode(t *testing.T, nodeType string, parameters map[string]any, items []workflow.Item) (*engine.SuspendError, webhook.FormPage) {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Lookup(nodeType, workflow.V(1))
	if !found {
		t.Fatalf("node type %q is not registered", nodeType)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, _ := executors.Lookup(definition.ExecutorID)
	_, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "n1", Name: "Page", Type: nodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Definition: definition,
	}, workflow.NodeInput{"main": items}, engine.Request{})
	var suspended *engine.SuspendError
	if !errors.As(err, &suspended) {
		t.Fatalf("Execute() error = %v, want a suspension", err)
	}
	var page webhook.FormPage
	if len(suspended.Page) > 0 {
		if err := json.Unmarshal(suspended.Page, &page); err != nil {
			t.Fatalf("decode page %s: %v", suspended.Page, err)
		}
	}
	return suspended, page
}

// A page suspends the run as a form wait and carries the page it rendered,
// with its expressions already resolved against the item that reached it: the
// HTTP boundary serves exactly that and never evaluates anything itself.
func TestAFormPageSuspendsWithTheResolvedPage(t *testing.T) {
	t.Parallel()

	suspended, page := suspendNode(t, nodes.FormNodeType, map[string]any{
		"operation": "page",
		"formFields": map[string]any{"values": []any{
			map[string]any{"fieldLabel": "Session", "fieldType": "dropdown", "requiredField": true,
				"fieldOptions": map[string]any{"values": []any{map[string]any{"option": "Morning"}}}},
			map[string]any{"fieldLabel": "Who", "fieldType": "hiddenField", "fieldValue": expr("{{ $json.name }}")},
		}},
		"options": map[string]any{"formTitle": expr("Hello {{ $json.name }}"), "buttonLabel": "Next"},
	}, []workflow.Item{{JSON: map[string]any{"name": "Ada"}}, {JSON: map[string]any{"name": "Bob"}}})

	if suspended.Mode != engine.WaitModeForm {
		t.Errorf("mode = %q, want a form wait", suspended.Mode)
	}
	if !suspended.ExpiresAt.IsZero() {
		t.Errorf("expiry = %s, want the engine's wait lifetime", suspended.ExpiresAt)
	}
	if page.Ending != nil || page.Form.Title != "Hello Ada" || page.Form.ButtonLabel != "Next" {
		t.Errorf("page = %#v, want the first item's title and the button", page)
	}
	if len(page.Form.Fields) != 2 || page.Form.Fields[1].Value != "Ada" {
		t.Errorf("fields = %#v, want the hidden value resolved", page.Form.Fields)
	}
}

// Fields defined using JSON are n8n's own row shape, hidden fields named by
// fieldName included.
func TestAFormPageReadsFieldsDefinedUsingJSON(t *testing.T) {
	t.Parallel()

	_, page := suspendNode(t, nodes.FormNodeType, map[string]any{
		"defineForm": "json",
		"jsonOutput": `[{"fieldLabel":"Name","requiredField":true},{"fieldType":"hiddenField","fieldName":"Source","fieldValue":7}]`,
	}, nil)
	if len(page.Form.Fields) != 2 || page.Form.Fields[1].Label != "Source" || page.Form.Fields[1].Value != "7" {
		t.Errorf("fields = %#v", page.Form.Fields)
	}
}

// What an expression gives for a page is a number, a switch or a date as often as a text.
// Those were left out, and a phone number in a hidden field came back as 6.28123456789e+11.
func TestAFormPageShowsNumbersAndDates(t *testing.T) {
	t.Parallel()
	items := []workflow.Item{{JSON: map[string]any{"phone": 628123456789.0, "year": 2026.0, "sizes": []any{38.0, 39.5}, "due": "2026-03-01"}}}
	_, page := suspendNode(t, nodes.FormNodeType, map[string]any{
		"operation": "page",
		"formFields": map[string]any{"values": []any{
			map[string]any{"fieldLabel": expr("{{ $json.year }}"), "fieldType": "number", "placeholder": expr("{{ $json.year }}")},
			map[string]any{"fieldLabel": "phone", "fieldType": "hiddenField", "fieldValue": expr("{{ $json.phone }}")},
			map[string]any{"fieldLabel": "due", "fieldType": "hiddenField", "fieldValue": expr("{{ DateTime.fromISO($json.due, {zone: 'utc'}) }}")},
			map[string]any{"fieldLabel": "Size", "fieldType": "dropdown", "fieldOptions": map[string]any{"values": expr("{{ $json.sizes }}")}},
		}},
		"options": map[string]any{"formTitle": expr("{{ $json.year }}"), "formDescription": expr("{{ $json.phone }}")},
	}, items)
	form := page.Form
	if form.Title != "2026" || form.Description != "628123456789" || len(form.Fields) != 4 {
		t.Fatalf("form = %#v", form)
	}
	if form.Fields[0].Label != "2026" || form.Fields[0].Placeholder != "2026" || form.Fields[1].Value != "628123456789" ||
		!strings.HasPrefix(form.Fields[2].Value, "2026-03-01") || !slices.Equal(form.Fields[3].Options, []string{"38", "39.5"}) {
		t.Errorf("fields = %#v", form.Fields)
	}

	for with, want := range map[string]webhook.FormEnding{
		webhook.FormEndingText:     {Title: "2026", Message: "628123456789"},
		webhook.FormEndingShowText: {Text: "628123456789"},
	} {
		_, page := suspendNode(t, nodes.FormNodeType, map[string]any{
			"operation": "completion", "respondWith": with, "completionTitle": expr("{{ $json.year }}"),
			"completionMessage": expr("{{ $json.phone }}"), "responseText": expr("{{ $json.phone }}"),
		}, items)
		if page.Ending == nil || page.Ending.Title != want.Title || want.Message != "" && page.Ending.Message != want.Message || want.Text != "" && page.Ending.Text != want.Text {
			t.Errorf("%s: ending = %#v, want %#v", with, page.Ending, want)
		}
	}
}

// An ending is held as a short timer carrying the ending: shown when the
// browser arrives, and passed through by the sweeper when nobody does, so an
// abandoned browser never fails a run that has nothing left to ask.
func TestAFormEndingIsAShortTimerCarryingTheEnding(t *testing.T) {
	t.Parallel()

	before := time.Now()
	suspended, page := suspendNode(t, nodes.FormNodeType, map[string]any{
		"operation": "completion", "completionTitle": "Done", "completionMessage": expr("Thanks {{ $json.name }}"),
	}, []workflow.Item{{JSON: map[string]any{"name": "Ada"}}})
	if suspended.Mode != engine.WaitModeInterval {
		t.Errorf("mode = %q, want a timer", suspended.Mode)
	}
	if hold := suspended.ExpiresAt.Sub(before); hold <= 0 || hold > 10*time.Minute {
		t.Errorf("hold = %s, want a few minutes", hold)
	}
	if page.Ending == nil || page.Ending.Title != "Done" || page.Ending.Message != "Thanks Ada" {
		t.Errorf("ending = %#v", page.Ending)
	}
}

// What the node refuses, it refuses before activation, by name.
func TestTheFormNodeValidatesWhatItCannotServe(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.FormNodeType, workflow.V(1))
	for name, testCase := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"a page with no fields":        {map[string]any{"operation": "page"}, "at least one field"},
		"JSON that is not an array":    {map[string]any{"defineForm": "json", "jsonOutput": `{"a":1}`}, "array"},
		"a redirect that is not http":  {map[string]any{"operation": "completion", "respondWith": "redirect", "redirectUrl": "javascript:alert(1)"}, "absolute http"},
		"an ending that returns files": {map[string]any{"operation": "completion", "respondWith": "returnBinary"}, "returns a file"},
	} {
		err := definition.Validate(workflow.Node{Type: nodes.FormNodeType, Parameters: testCase.parameters})
		if err == nil || !strings.Contains(err.Error(), testCase.want) {
			t.Errorf("%s: Validate() = %v, want it to mention %q", name, err, testCase.want)
		}
	}
	for name, parameters := range map[string]map[string]any{
		"a page":           {"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "A"}}}},
		"an https ending":  {"operation": "completion", "respondWith": "redirect", "redirectUrl": "https://example.com/done"},
		"an expression":    {"operation": "completion", "respondWith": "redirect", "redirectUrl": expr("{{ $json.url }}")},
		"a text ending":    {"operation": "completion"},
		"a show-text page": {"operation": "completion", "respondWith": "showText", "responseText": "ok"},
	} {
		if err := definition.Validate(workflow.Node{Type: nodes.FormNodeType, Parameters: parameters}); err != nil {
			t.Errorf("%s: Validate() = %v, want it accepted", name, err)
		}
	}
}

// A redirect resolved at run time to something other than an absolute http
// address fails the node rather than handing the browser a javascript: or
// relative location.
func TestAFormEndingRefusesARedirectThatResolvesToAnUnsafeAddress(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.FormNodeType, workflow.V(1))
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, _ := executors.Lookup(definition.ExecutorID)
	_, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "n1", Name: "End", Type: nodes.FormNodeType, TypeVersion: workflow.V(1), Definition: definition,
		Parameters: map[string]any{"operation": "completion", "respondWith": "redirect", "redirectUrl": expr("{{ $json.next }}")},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{"next": "javascript:alert(1)"}}}}, engine.Request{})
	var suspended *engine.SuspendError
	if err == nil || errors.As(err, &suspended) {
		t.Fatalf("Execute() error = %v, want a refusal", err)
	}
}

// A form Wait that declares fields is served as that form; one that declares
// none keeps the approval page it has always been.
func TestAFormWaitWithFieldsIsServedAsThatForm(t *testing.T) {
	t.Parallel()

	suspended, page := suspendNode(t, nodes.WaitNodeType, map[string]any{
		"resume": "form", "formTitle": "Approve?", "buttonLabel": "Send",
		"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Decision", "fieldType": "radio",
			"fieldOptions": map[string]any{"values": []any{"Yes", "No"}}}}},
	}, []workflow.Item{{JSON: map[string]any{}}})
	if suspended.Mode != engine.WaitModeForm {
		t.Errorf("mode = %q, want a form wait", suspended.Mode)
	}
	if page.Form.Title != "Approve?" || page.Form.ButtonLabel != "Send" || len(page.Form.Fields) != 1 {
		t.Errorf("page = %#v", page)
	}

	// With a limit the wait is a timer, and still carries its page.
	limited, limitedPage := suspendNode(t, nodes.WaitNodeType, map[string]any{
		"resume": "form", "limitWaitTime": true, "limitType": "afterTimeInterval",
		"limitAmount": float64(5), "limitUnit": "minutes",
		"formFields": map[string]any{"values": []any{map[string]any{"fieldLabel": "Note"}}},
	}, []workflow.Item{{JSON: map[string]any{}}})
	if limited.Mode != engine.WaitModeInterval || len(limitedPage.Form.Fields) != 1 {
		t.Errorf("limited = %q %#v, want a timer with the page", limited.Mode, limitedPage)
	}
	// A stored node need not carry the title's default; the page still has one.
	if limitedPage.Form.Title != "Form" {
		t.Errorf("untitled form wait title = %q, want the node's default", limitedPage.Form.Title)
	}

	approval, approvalPage := suspendNode(t, nodes.WaitNodeType, map[string]any{"resume": "form"}, []workflow.Item{{JSON: map[string]any{}}})
	if approval.Mode != engine.WaitModeApproval || len(approvalPage.Form.Fields) != 0 {
		t.Errorf("no-field form wait = %q %#v, want the approval page", approval.Mode, approvalPage)
	}
}

// A Wait counts as a hosted form page for its workflow's form trigger only
// when it resumes on a form with fields of its own: that is when the trigger
// sends the person on to it.
func TestAWaitServesAFormPageOnlyAsAFormWithFields(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Resolve(nodes.WaitNodeType, workflow.V(1))
	if !found || definition.FormPageWhen == nil {
		t.Fatalf("the Wait definition declares no form-page predicate")
	}
	fields := map[string]any{"values": []any{map[string]any{"fieldLabel": "Note"}}}
	for name, testCase := range map[string]struct {
		parameters map[string]any
		want       bool
	}{
		"a form with fields":         {map[string]any{"resume": "form", "formFields": fields}, true},
		"fields from an expression":  {map[string]any{"resume": "form", "formFields": map[string]any{"mode": "expression", "value": "{{ $json.fields }}"}}, true},
		"a form with no fields":      {map[string]any{"resume": "form"}, false},
		"a webhook wait":             {map[string]any{"resume": "webhook", "formFields": fields}, false},
		"a timer":                    {map[string]any{"amount": float64(1)}, false},
		"a mode named by expression": {map[string]any{"resume": map[string]any{"mode": "expression", "value": "{{ 'form' }}"}, "formFields": fields}, false},
	} {
		if got := definition.FormPageWhen(testCase.parameters); got != testCase.want {
			t.Errorf("%s: FormPageWhen() = %v, want %v", name, got, testCase.want)
		}
	}
}
