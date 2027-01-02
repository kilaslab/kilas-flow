package n8n_test

import (
	"reflect"
	"testing"
)

// n8n reads a field's name as it reads any text: after a `=` it is an expression, which
// may say no more than the name itself.
func TestTheNameOfASetFieldCanBeAnExpression(t *testing.T) {
	for name, parameters := range map[string]string{
		"3.4": `{"assignments":{"assignments":[{"id":"1","name":"=chatInput","type":"string","value":"a"},{"id":"2","name":"={{ $json.key }}","type":"string","value":"b"},{"id":"3","name":"plain","type":"string","value":"c"}]},"options":{}}`,
		"3":   `{"fields":{"values":[{"name":"=chatInput","stringValue":"a"},{"name":"={{ $json.key }}","stringValue":"b"},{"name":"plain","stringValue":"c"}]},"options":{}}`,
		"2":   `{"values":{"string":[{"name":"=chatInput","value":"a"},{"name":"={{ $json.key }}","value":"b"},{"name":"plain","value":"c"}]},"options":{}}`,
	} {
		version := map[string]float64{"3.4": 3.4, "3": 3, "2": 2}[name]
		node, _ := importNode(t, "n8n-nodes-base.set", version, parameters)
		rows := node.Parameters["assignments"].(map[string]any)["assignments"].([]any)
		var names []any
		for _, row := range rows {
			names = append(names, row.(map[string]any)["name"])
		}
		if want := []any{"chatInput", map[string]any{"mode": "expression", "value": "{{ $json.key }}"}, "plain"}; !reflect.DeepEqual(names, want) {
			t.Errorf("version %s: names = %v, want %v", name, names, want)
		}
	}
	back, _ := exportedParameters(t, "n8n-nodes-base.set", 3.4, `{"assignments":{"assignments":[{"id":"1","name":"={{ $json.key }}","type":"string","value":"b"}]},"options":{}}`)
	if row := back["assignments"].(map[string]any)["assignments"].([]any)[0].(map[string]any); row["name"] != "={{ $json.key }}" {
		t.Errorf("exported name = %v", row["name"])
	}
}
