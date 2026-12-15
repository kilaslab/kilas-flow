package n8n_test

// FEAT-nq1vsx: n8n's Code Tool imports as the native one with its code and
// schema copied raw; a Python tool is kept and blocks the way a Python Code
// node does; and the tool goes back out as n8n's node.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

func codeToolAgentFixture(typeVersion, parameters string) string {
	fixture := strings.Replace(thinkAgentFixture(parameters),
		`"name":"Think","type":"@n8n/n8n-nodes-langchain.toolThink","typeVersion":1`,
		`"name":"Pick Color","type":"@n8n/n8n-nodes-langchain.toolCode","typeVersion":`+typeVersion, 1)
	return strings.Replace(fixture, `"Think": {"ai_tool"`, `"Pick Color": {"ai_tool"`, 1)
}

func TestTheCodeToolImportsAsTheNativeTool(t *testing.T) {
	t.Parallel()

	source := "const colors = ['red', 'green'];\r\n\treturn colors.filter(c => !query.includes(c)).join(', ');  "
	result := importFixture(t, codeToolAgentFixture("1.1", `{
		"name": "pick_color", "description": "Picks a color the user did not name.",
		"jsCode": `+jsonString(t, source)+`,
		"specifyInputSchema": true, "schemaType": "manual",
		"inputSchema": "{\"type\":\"object\",\"properties\":{\"exclude\":{\"type\":\"string\"}}}"
	}`))
	tool := nodeByName(result.Document, "Pick Color")
	if tool.Type != nodes.CodeToolNodeType {
		t.Fatalf("imported as %q, want %q", tool.Type, nodes.CodeToolNodeType)
	}
	if tool.Parameters["toolName"] != "pick_color" || tool.Parameters["toolDescription"] != "Picks a color the user did not name." {
		t.Errorf("name and description = %#v, %#v", tool.Parameters["toolName"], tool.Parameters["toolDescription"])
	}
	if tool.Parameters["jsCode"] != source {
		t.Errorf("jsCode = %q, want the source byte for byte", tool.Parameters["jsCode"])
	}
	if tool.Parameters["specifyInputSchema"] != true || tool.Parameters["schemaType"] != "manual" {
		t.Errorf("schema parameters = %#v", tool.Parameters)
	}
	if blocking := blockingFor(result, "Pick Color"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	back := exportedNode(t, exported.Document, "Pick Color")
	if back.Type != "@n8n/n8n-nodes-langchain.toolCode" || back.TypeVersion != 1.1 {
		t.Fatalf("exported as %q v%v, want n8n's Code Tool at 1.1", back.Type, back.TypeVersion)
	}
	for key, want := range map[string]any{
		"name": "pick_color", "description": "Picks a color the user did not name.", "language": "javaScript",
		"jsCode": source, "specifyInputSchema": true, "schemaType": "manual",
	} {
		if back.Parameters[key] != want {
			t.Errorf("exported %s = %#v, want %#v", key, back.Parameters[key], want)
		}
	}
}

// A later version names the tool after the node, and n8n's export leaves the
// default body and an empty description out; both still give a tool that
// runs.
func TestACodeToolWithN8NDefaultsImportsRunnable(t *testing.T) {
	t.Parallel()

	result := importFixture(t, codeToolAgentFixture("1.3", `{}`))
	tool := nodeByName(result.Document, "Pick Color")
	if tool.Parameters["toolName"] != "Pick_Color" {
		t.Errorf("toolName = %#v, want the node's name", tool.Parameters["toolName"])
	}
	if tool.Parameters["jsCode"] != nodes.DefaultCodeToolJS {
		t.Errorf("jsCode = %#v, want n8n's default body", tool.Parameters["jsCode"])
	}
	if description, _ := tool.Parameters["toolDescription"].(string); description == "" {
		t.Error("an empty description was carried, which the tool cannot run with")
	}
	if blocking := blockingFor(result, "Pick Color"); len(blocking) != 0 {
		t.Fatalf("blocking issues = %#v, want none", blocking)
	}
}

func TestAPythonCodeToolIsKeptAndBlocks(t *testing.T) {
	t.Parallel()

	result := importFixture(t, codeToolAgentFixture("1.1", `{"name":"pick","description":"Picks.","language":"python","pythonCode":"return _query.upper()"}`))
	tool := nodeByName(result.Document, "Pick Color")
	if tool.Type != nodes.CodeToolNodeType || tool.Parameters["pythonCode"] != "return _query.upper()" {
		t.Fatalf("node = %s %#v, want the Python kept on the native tool", tool.Type, tool.Parameters)
	}
	blocking := blockingFor(result, "Pick Color")
	if len(blocking) != 1 || blocking[0].Reason != nodes.CodeToolPythonRefusal() {
		t.Fatalf("blocking = %#v, want the Python refusal", blocking)
	}
	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	back := exportedNode(t, exported.Document, "Pick Color")
	if back.Parameters["language"] != "python" || back.Parameters["pythonCode"] != "return _query.upper()" {
		t.Fatalf("exported = %#v, want the Python back", back.Parameters)
	}
}

func TestACodeToolTheRuntimeCannotRunBlocks(t *testing.T) {
	t.Parallel()

	for name, parameters := range map[string]string{
		"does not parse": `{"name":"pick","description":"Picks.","jsCode":"return (("}`,
		"array schema":   `{"name":"pick","description":"Picks.","specifyInputSchema":true,"jsonSchemaExample":"[1]"}`,
	} {
		result := importFixture(t, codeToolAgentFixture("1.1", parameters))
		if len(blockingFor(result, "Pick Color")) == 0 {
			t.Errorf("%s: imported with nothing blocking it", name)
		}
	}
}

// jsonString quotes a source as JSON so a fixture can carry tabs and CRLFs.
func jsonString(t *testing.T, value string) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	return string(encoded)
}
