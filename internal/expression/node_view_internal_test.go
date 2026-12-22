package expression

import (
	"encoding/json"
	"testing"
)

// A node's list is made when an expression reads it, so every way to read the
// whole view has to find it there.
func TestANodeViewHasItsListHoweverItIsRead(t *testing.T) {
	items := []map[string]any{{"n": 1.0, "all": "mine"}, {"n": 2.0}, {"n": 3.0}}
	ctx := Context{NodeItems: map[string]NodeItem{"Rows": {JSON: items[0], Items: items}}}
	for expression, want := range map[string]string{
		`{{ $('Rows').json.all }}`:                                `"mine"`,
		`{{ $('Rows').all.length }}`:                              `3`,
		`{{ $('Rows')['all'][1].json.n }}`:                        `2`,
		`{{ $node["Rows"].all[2].json.n }}`:                       `3`,
		`{{ $('Rows').all().length }}`:                            `3`,
		`{{ $('Rows').last().json.n }}`:                           `3`,
		`{{ Object.keys($('Rows')).includes("all") }}`:            `true`,
		`{{ JSON.parse(JSON.stringify($('Rows'))).all.length }}`:  `3`,
		`{{ JSON.parse(JSON.stringify($node)).Rows.all.length }}`: `3`,
	} {
		value, err := Evaluate(expression, ctx)
		if err != nil {
			t.Errorf("%s: %v", expression, err)
			continue
		}
		got, _ := json.Marshal(value)
		if string(got) != want {
			t.Errorf("%s = %s, want %s", expression, got, want)
		}
	}
	// As a parameter's whole value.
	resolved, err := Resolve(map[string]any{"node": map[string]any{"mode": "expression", "value": `{{ $('Rows') }}`}}, ctx)
	if err != nil {
		t.Fatal(err)
	}
	node := resolved["node"].(map[string]any)
	if list, _ := node["all"].([]any); len(list) != 3 {
		t.Errorf("the resolved view's list = %v, want 3 items", node["all"])
	}
	if _, found := node[nodeReadKey]; found {
		t.Error("the resolved view carries the runtime's bookkeeping")
	}
}
