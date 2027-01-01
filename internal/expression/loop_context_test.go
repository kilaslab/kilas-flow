package expression_test

import (
	"fmt"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// .context is how far a Loop Over Items is. Another node has an empty one, unless its
// item has a field of that name, which a bare read finds as before.
func TestTheContextOfANode(t *testing.T) {
	t.Parallel()
	item := map[string]any{"context": map[string]any{"contact": "Sari"}}
	nodes := map[string]expression.NodeItem{
		"Loop":  {Items: []map[string]any{{"n": 1.0}}, Context: map[string]any{"noItemsLeft": false, "currentRunIndex": 1.0, "maxRunIndex": 3.0, "done": false}},
		"Set":   {Items: []map[string]any{{"n": 1.0}}},
		"Tool":  {Items: []map[string]any{item}, Paired: item},
		"Trace": {Items: []map[string]any{{"n": 1.0}}, ContextReason: "the record does not say"},
	}
	for template, want := range map[string]string{
		"{{ $('Loop').context.noItemsLeft }}":                                                       "false",
		"{{ $node['Loop'].context['currentRunIndex'] + 1 }}/{{ $('Loop')['context'].maxRunIndex }}": "2/3",
		"{{ $node.Loop.context.done ? 'after' : 'in it' }}":                                         "in it",
		"{{ Object.keys($('Loop').context).length }}":                                               "4",
		"{{ $('Set').context.noItemsLeft === undefined }}":                                          "true",
		"{{ JSON.stringify($node['Set'].context) }}":                                                "{}",
		"{{ $('Tool').context.contact }}":                                                           "Sari",
		"{{ $('Trace').context.done }}":                                                             "the record does not say",
		"{{ $('Trace').first().json.n }}":                                                           "1",
		"{{ $('Later').context.done }}":                                                             `$('Later'): node "Later" did not run before this one in this execution, so it has no output to read`,
	} {
		got, err := expression.Evaluate(template, expression.Context{NodeItems: nodes, Workflow: expression.WorkflowContext{NodeNames: []string{"Loop", "Set", "Tool", "Trace", "Later"}}})
		if err != nil {
			got = err
		}
		if fmt.Sprint(got) != want {
			t.Errorf("%s = %v, want %s", template, got, want)
		}
	}
}
