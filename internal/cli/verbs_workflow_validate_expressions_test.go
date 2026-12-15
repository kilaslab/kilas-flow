package cli

import (
	"strings"
	"testing"
)

// expressionDocument is the ticket's reproduction: a Set node reading a node
// the workflow does not have, and an HTTP Request whose URL does not parse.
const expressionDocument = `{
  "schemaVersion": 1,
  "name": "Bad expressions",
  "nodes": [
    {"id": "manual", "name": "Manual Trigger", "type": "kilasflow.manual", "typeVersion": 1, "position": {"x": 0, "y": 0}},
    {"id": "missing", "name": "Missing node", "type": "kilasflow.set", "typeVersion": 1, "position": {"x": 0, "y": 0}, "parameters": {
      "mode": "manual",
      "assignments": {"assignments": [
        {"id": "a", "name": "x", "type": "string", "value": {"mode": "expression", "value": "{{ $('Nope').item.json.x }}"}}
      ]}
    }},
    {"id": "call", "name": "Call API", "type": "kilasflow.httpRequest", "typeVersion": 1, "position": {"x": 0, "y": 0}, "parameters": {
      "method": "GET", "authentication": "none",
      "url": {"mode": "expression", "value": "https://example.com/{{ $json.nothere + }}"}
    }}
  ],
  "connections": [
    {"id": "c1", "kind": "main", "source": {"nodeId": "manual", "port": "main"}, "target": {"nodeId": "missing", "port": "main"}},
    {"id": "c2", "kind": "main", "source": {"nodeId": "missing", "port": "main"}, "target": {"nodeId": "call", "port": "main"}}
  ],
  "settings": {}
}`

// `workflow validate` against the real API reports both expressions, each at
// its node and its field as the editor labels it, and the verdict is false.
func TestWorkflowValidateReportsUnknownNodesAndBrokenExpressions(t *testing.T) {
	srv, _ := bootSubworkflowServer(t)

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "validate", "--file", "-", "--url", srv.URL},
		TTY:    true,
		Stdin:  strings.NewReader(expressionDocument),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK {
		t.Fatalf("exit = %d, want %d (stdout=%q stderr=%q)", code, ExitOK, stdout, stderr)
	}
	for _, want := range []string{
		"false",
		`missing: blocking: node "Missing node": parameter "Fields to Set → x": no node named "Nope" in this workflow`,
		`call: blocking: node "Call API": parameter "URL": expression ends where a value is expected`,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout = %q\nwant it to contain %q", stdout, want)
		}
	}

	code, _, stdout, stderr = runCLI(t, Env{
		Args:   []string{"workflow", "validate", "--file", "-", "--url", srv.URL, "--quiet"},
		Stdin:  strings.NewReader(expressionDocument),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK || strings.TrimSpace(stdout) != "false" {
		t.Errorf("--quiet = %q (exit %d, stderr %q), want false", stdout, code, stderr)
	}

	code, _, stdout, _ = runCLI(t, Env{
		Args:   []string{"workflow", "validate", "--file", "-", "--url", srv.URL, "--json"},
		Stdin:  strings.NewReader(expressionDocument),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	data, _ := envelope(t, stdout)["data"].(map[string]any)
	diagnostics, _ := data["diagnostics"].([]any)
	if code != ExitOK || data["valid"] != false || len(diagnostics) != 2 {
		t.Fatalf("--json data = %v, want invalid with two diagnostics", data)
	}
	first, _ := diagnostics[0].(map[string]any)
	if first["nodeId"] != "missing" || first["nodeName"] != "Missing node" ||
		first["field"] != "/nodes/1/parameters/assignments/assignments/0/value" {
		t.Errorf("first diagnostic = %v, want the Set row's value on node missing", first)
	}
}

// The fixed document validates clean: nothing above is reported for names the
// workflow has or templates that parse.
func TestWorkflowValidateAcceptsTheSameDocumentFixed(t *testing.T) {
	srv, _ := bootSubworkflowServer(t)
	fixed := strings.NewReplacer(`$('Nope')`, `$('Manual Trigger')`, `$json.nothere + `, `$json.nothere`).Replace(expressionDocument)

	code, _, stdout, stderr := runCLI(t, Env{
		Args:   []string{"workflow", "validate", "--file", "-", "--url", srv.URL, "--quiet"},
		Stdin:  strings.NewReader(fixed),
		Getenv: homeEnv(t.TempDir(), nil),
	})
	if code != ExitOK || strings.TrimSpace(stdout) != "true" {
		t.Errorf("validate(fixed) = %q (exit %d, stderr %q), want true", stdout, code, stderr)
	}
}
