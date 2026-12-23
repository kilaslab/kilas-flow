package n8n_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const commandN8NType = "n8n-nodes-base.executeCommand"

func TestExecuteCommandImportsAndSaysWhereItRuns(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters string
		fields     []string
		check      func(map[string]any) bool
	}{
		"as it stands": {`{"command":"ffmpeg -y -i in.mp4 out.mp3"}`, []string{""},
			func(p map[string]any) bool {
				return p["command"] == "ffmpeg -y -i in.mp4 out.mp3" && p["run"] == "shell" && p["executeOnce"] == nil
			}},
		"for every item": {`{"executeOnce":false,"command":"date"}`, []string{""},
			func(p map[string]any) bool { return p["executeOnce"] == false }},
		// The author has to know that the data is read by a shell.
		"with an expression": {`{"command":"=echo \"{{ $json.title }}\""}`, []string{"", "command"},
			func(p map[string]any) bool {
				value, _ := p["command"].(map[string]any)
				return value["mode"] == "expression" && value["value"] == `echo "{{ $json.title }}"`
			}},
		"braces that are no expression": {`{"command":"docker ps --format '{{.ID}}'"}`, []string{""},
			func(p map[string]any) bool { return p["command"] == "docker ps --format '{{.ID}}'" }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, commandN8NType, 1, test.parameters)
			if imported.Type != n8n.ExecuteCommandNodeType || !test.check(imported.Parameters) {
				t.Fatalf("imported as %s %v", imported.Type, imported.Parameters)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) != 0 {
				t.Errorf("blocking: %#v", blocking)
			}
			if fields := lossyFields(result, "Legacy"); strings.Join(fields, ",") != strings.Join(test.fields, ",") {
				t.Errorf("notes on %q, want %q", fields, test.fields)
			}
			compileImported(t, result.Document, registry(t))
		})
	}
}

// In a workspace the operator gave no commands, the report says so before anybody
// tries to run it.
func TestExecuteCommandIsBlockedWhereAWorkspaceHasNoCommands(t *testing.T) {
	t.Parallel()
	catalogue := registry(t)
	if err := catalogue.SetHome("the-owner"); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"nodes":[{"id":"0","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},{"id":"1","name":"Render","type":"` + commandN8NType + `","typeVersion":1,"position":[0,0],"parameters":{"command":"date"}}],"connections":{"Start":{"main":[[{"node":"Render","type":"main","index":0}]]}}}`)
	for tenant, blocked := range map[string]bool{"the-owner": false, "a-customer": true} {
		result, err := n8n.Import(payload, catalogue.ForTenant(tenant))
		if err != nil {
			t.Fatal(err)
		}
		blocking := blockingFor(result, "Render")
		if (len(blocking) != 0) != blocked {
			t.Errorf("%s: blocking = %#v, want any: %v", tenant, blocking, blocked)
		}
		if blocked && !strings.Contains(blocking[0].Reason, "may not use this node") {
			t.Errorf("reason = %q", blocking[0].Reason)
		}
	}
}

func TestExecuteCommandExports(t *testing.T) {
	t.Parallel()
	row := func(value any) map[string]any { return map[string]any{"value": value} }
	expression := func(text string) map[string]any { return map[string]any{"mode": "expression", "value": text} }
	for name, test := range map[string]struct {
		parameters map[string]any
		command    string
		fields     []string
	}{
		"a line":                    {map[string]any{"command": "date"}, "date", nil},
		"a line with an expression": {map[string]any{"command": expression("echo {{ $json.a }}")}, "=echo {{ $json.a }}", nil},
		"a program": {map[string]any{"run": "program", "program": "printf", "arguments": map[string]any{"values": []any{row("it's %s"), row("$(id)")}}},
			`'printf' 'it'\''s %s' '$(id)'`, []string{"arguments"}},
		"a program with an expression": {map[string]any{"run": "program", "program": "printf", "arguments": map[string]any{"values": []any{row(expression("{{ $json.a }}"))}}},
			`='printf' '{{ $json.a }}'`, []string{"arguments"}},
		"what n8n has not": {map[string]any{"command": "date", "variables": map[string]any{"values": []any{map[string]any{"name": "A", "value": "b"}}}, "options": map[string]any{"neverError": true}},
			"date", []string{"variables", "options"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "Export", Nodes: []workflow.Node{
				{ID: "1", Name: "Run", Type: n8n.ExecuteCommandNodeType, TypeVersion: workflow.V(1), Parameters: test.parameters},
			}}, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			var written struct {
				Nodes []struct {
					Type       string         `json:"type"`
					Parameters map[string]any `json:"parameters"`
				} `json:"nodes"`
			}
			encoded, _ := json.Marshal(exported.Document)
			if err := json.Unmarshal(encoded, &written); err != nil || len(written.Nodes) != 1 {
				t.Fatalf("%v: %s", err, encoded)
			}
			if written.Nodes[0].Type != commandN8NType || written.Nodes[0].Parameters["command"] != test.command {
				t.Errorf("exported %s %q, want %q", written.Nodes[0].Type, written.Nodes[0].Parameters["command"], test.command)
			}
			var fields []string
			for _, issue := range exported.Lossy {
				fields = append(fields, issue.Field)
			}
			if strings.Join(fields, ",") != strings.Join(test.fields, ",") {
				t.Errorf("notes on %q, want %q", fields, test.fields)
			}
		})
	}
}
