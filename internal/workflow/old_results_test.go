package workflow

import "testing"

// Edit Fields changed only for a switch that holds a text, so no other saved one gets
// the setting.
func TestOnlyAStepWithATextInASwitchKeepsItsOldResults(t *testing.T) {
	for _, test := range []struct {
		nodeType   string
		parameters map[string]any
		want       bool
	}{
		{"kilasflow.set", map[string]any{"options": map[string]any{"dotNotation": false}, "duplicateItem": true}, false},
		{"kilasflow.set", map[string]any{"options": map[string]any{"dotNotation": "false"}}, true},
		{"kilasflow.set", map[string]any{"duplicateItem": "true"}, true},
		{"kilasflow.set", nil, false},
		{"kilasflow.httpTool", map[string]any{"sendBody": true}, false},
		{"kilasflow.httpTool", map[string]any{"sendBody": "true"}, true},
		{"kilasflow.httpRequest", nil, true},
		{"kilasflow.noOp", map[string]any{"sendBody": "true"}, false},
	} {
		document := Document{Nodes: []Node{{Type: test.nodeType, Parameters: test.parameters}}}
		if KeepOldResults(&document); KeepsOldResults(document.Nodes[0].Settings) != test.want {
			t.Errorf("%s with %v keeps its old results = %v, want %v", test.nodeType, test.parameters, !test.want, test.want)
		}
	}
}
