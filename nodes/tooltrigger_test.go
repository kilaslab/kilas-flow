package nodes_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func toolNode(id string, parameters map[string]any) workflow.Node {
	return workflow.Node{
		ID: id, Name: id, Type: nodes.ToolTriggerNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
	}
}

func toolInputs(inputs ...any) map[string]any { return map[string]any{"values": inputs} }

// The published schema is what a host hands to its model and what a call is
// checked against, so every field of the form is read here once.
func TestAToolTriggerPublishesItsInputsAsASchema(t *testing.T) {
	t.Parallel()

	tools := nodes.ExtractTools(workflow.Document{Nodes: []workflow.Node{toolNode("tool", map[string]any{
		"name": " register_class ", "description": "Registers a student. ",
		"inputs": toolInputs(
			map[string]any{"name": "student", "description": " Full name "},
			map[string]any{"name": "class", "type": "string", "required": true, "choices": "Basic, Advanced\nBasic,"},
			map[string]any{"name": "sessions", "type": "integer", "required": false, "choices": "4,8"},
			map[string]any{"name": "budget", "type": "number", "required": false},
			// A choice left behind by an earlier type is hidden in the form.
			map[string]any{"name": "online", "type": "boolean", "required": false, "choices": "Basic"},
		),
	})}})
	if len(tools) != 1 || tools[0].NodeID != "tool" || tools[0].Name != "register_class" || tools[0].Description != "Registers a student." {
		t.Fatalf("ExtractTools() = %+v", tools)
	}
	want := `{"type":"object","additionalProperties":false,"required":["student","class"],"properties":{
		"student":{"type":"string","description":"Full name"},
		"class":{"type":"string","enum":["Basic","Advanced"]},
		"sessions":{"type":"integer","enum":[4,8]},
		"budget":{"type":"number"},
		"online":{"type":"boolean"}}}`
	encoded, err := json.Marshal(tools[0].InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var got, expected any
	if json.Unmarshal(encoded, &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(got, expected) {
		t.Fatalf("schema = %s\nwant %s", encoded, want)
	}
}

func TestAToolWithNoInputsTakesAnEmptyObject(t *testing.T) {
	t.Parallel()

	tools := nodes.ExtractTools(workflow.Document{Nodes: []workflow.Node{
		toolNode("tool", map[string]any{"name": "opening_hours", "description": "Says when we are open."}),
	}})
	if len(tools) != 1 {
		t.Fatalf("ExtractTools() = %+v, want one tool", tools)
	}
	encoded, _ := json.Marshal(tools[0].InputSchema)
	if string(encoded) != `{"additionalProperties":false,"properties":{},"type":"object"}` {
		t.Fatalf("schema = %s", encoded)
	}
}

func TestExtractToolsSkipsWhatIsNotPublished(t *testing.T) {
	t.Parallel()

	disabled := toolNode("off", map[string]any{"name": "off", "description": "Off."})
	disabled.Disabled = true
	tools := nodes.ExtractTools(workflow.Document{Nodes: []workflow.Node{
		disabled,
		toolNode("broken", map[string]any{"name": "no spaces", "description": "Broken."}),
		{ID: "webhook", Type: nodes.WebhookNodeType, Parameters: map[string]any{"name": "hook", "description": "No."}},
	}})
	if len(tools) != 0 {
		t.Fatalf("ExtractTools() = %+v, want none", tools)
	}
}

func TestAToolTriggerRefusesWhatAnAgentCouldNotUse(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	definition, found := registry.Get(nodes.ToolTriggerNodeType, workflow.V(1))
	if !found || definition.Validate == nil {
		t.Fatal("the Tool Trigger is not registered with a validator")
	}
	valid := func(changes map[string]any) map[string]any {
		parameters := map[string]any{"name": "tool", "description": "Does it."}
		for key, value := range changes {
			parameters[key] = value
		}
		return parameters
	}
	if err := definition.Validate(toolNode("t", valid(nil))); err != nil {
		t.Fatalf("a valid tool is refused: %v", err)
	}
	many := make([]any, 51)
	for index := range many {
		many[index] = map[string]any{"name": "i" + strings.Repeat("x", index)}
	}
	wordy := make([]any, 40)
	for index := range wordy {
		wordy[index] = map[string]any{"name": "i" + strings.Repeat("x", index), "description": strings.Repeat("w", 2000)}
	}
	for name, test := range map[string]struct {
		parameters map[string]any
		says       string
	}{
		"no name":            {valid(map[string]any{"name": ""}), "tool name"},
		"a name with spaces": {valid(map[string]any{"name": "cek status"}), "tool name"},
		"a capital":          {valid(map[string]any{"name": "Check"}), "tool name"},
		"a leading number":   {valid(map[string]any{"name": "1check"}), "tool name"},
		"a dash in an input": {valid(map[string]any{"inputs": toolInputs(map[string]any{"name": "a-b"})}), "input 1 needs a name"},
		"an expression":      {valid(map[string]any{"name": "{{ $vars.name }}"}), "tool name"},
		"a long name":        {valid(map[string]any{"name": strings.Repeat("a", 65)}), "tool name"},
		"no description":     {valid(map[string]any{"description": "  "}), "when to use it"},
		"a long description": {valid(map[string]any{"description": strings.Repeat("é", 2001)}), "longer than 2000"},
		"an unnamed input":   {valid(map[string]any{"inputs": toolInputs(map[string]any{"type": "string"})}), "input 1 needs a name"},
		"a repeated input": {valid(map[string]any{"inputs": toolInputs(
			map[string]any{"name": "a"}, map[string]any{"name": "a"})}), "listed twice"},
		"an unknown type":  {valid(map[string]any{"inputs": toolInputs(map[string]any{"name": "a", "type": "date"})}), "unsupported type"},
		"a choice of text": {valid(map[string]any{"inputs": toolInputs(map[string]any{"name": "a", "type": "number", "choices": "one"})}), "not a valid number"},
		"a fraction for a whole number": {valid(map[string]any{"inputs": toolInputs(
			map[string]any{"name": "a", "type": "integer", "choices": "1.5"})}), "not a valid integer"},
		"not a number": {valid(map[string]any{"inputs": toolInputs(
			map[string]any{"name": "a", "type": "number", "choices": "NaN"})}), "not a valid number"},
		"an infinite number": {valid(map[string]any{"inputs": toolInputs(
			map[string]any{"name": "a", "type": "number", "choices": "1,Inf"})}), "not a valid number"},
		"a long choice": {valid(map[string]any{"inputs": toolInputs(
			map[string]any{"name": "a", "choices": strings.Repeat("x", 201)})}), "longer than 200"},
		"a schema too large to publish": {valid(map[string]any{"inputs": toolInputs(wordy...)}), "longer than 65536 bytes"},
		"too many inputs":               {valid(map[string]any{"inputs": toolInputs(many...)}), "at most 50"},
	} {
		if err := definition.Validate(toolNode("t", test.parameters)); err == nil || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%s: error = %v, want one saying %q", name, err, test.says)
		}
	}
	if err := definition.Validate(toolNode("t", valid(map[string]any{"description": strings.Repeat("é", 2000)}))); err != nil {
		t.Errorf("a description of 2000 characters is refused: %v", err)
	}
}
