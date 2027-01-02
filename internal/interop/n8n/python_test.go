package n8n_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const pythonBody = "# café\r\ntotal = sum(item[\"json\"][\"n\"] for item in _items)  \n\treturn [{\"json\": {\"total\": total}}]\n"

// pythonCatalog is what a tenant's import reads, on a server with Python on or off.
func pythonCatalog(t *testing.T, tenant string, on bool) workflow.Catalog {
	t.Helper()
	catalog := registry(t)
	if err := catalog.SetHome("default"); err != nil {
		t.Fatal(err)
	}
	if on {
		if err := catalog.SwitchOn(nodes.PyCodeNodeType); err != nil {
			t.Fatal(err)
		}
	}
	return catalog.ForTenant(tenant)
}

func importPython(t *testing.T, catalog workflow.Catalog, language, mode, source string) n8n.ImportResult {
	t.Helper()
	encoded, err := json.Marshal(map[string]string{"language": language, "mode": mode, "pythonCode": source})
	if err != nil {
		t.Fatal(err)
	}
	result, err := n8n.Import([]byte(codeFixture(2, string(encoded))), catalog)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPythonImportsAsItselfWhereItRunsAndGoesBack(t *testing.T) {
	t.Parallel()
	for _, language := range []string{"pythonNative", "python"} {
		for _, mode := range []string{"runOnceForAllItems", "runOnceForEachItem"} {
			catalog := pythonCatalog(t, "default", true)
			result := importPython(t, catalog, language, mode, pythonBody)
			code := nodeByName(result.Document, "Code")
			if code.Type != nodes.PyCodeNodeType || code.Parameters["pythonCode"] != pythonBody || code.Parameters["mode"] != mode {
				t.Fatalf("%s %s: imported as %s with %#v", language, mode, code.Type, code.Parameters)
			}
			if len(result.Unsupported) != 0 {
				t.Errorf("%s %s: the report says %+v", language, mode, result.Unsupported)
			}
			back, err := n8n.Export(result.Document, catalog)
			if err != nil {
				t.Fatal(err)
			}
			for _, node := range back.Document.Nodes {
				if node.Name != "Code" {
					continue
				}
				if node.Type != "n8n-nodes-base.code" || node.TypeVersion != float64(2) || node.Parameters["language"] != language || node.Parameters["mode"] != mode || node.Parameters["pythonCode"] != pythonBody {
					t.Errorf("%s %s: went back as %+v", language, mode, node)
				}
			}
		}
	}
}

// A node made here has no language of n8n's to go back to.
func TestAPythonNodeMadeHereExportsAsN8NsPython(t *testing.T) {
	t.Parallel()
	document := workflow.Document{SchemaVersion: 1, Name: "Own", Nodes: []workflow.Node{{
		ID: "py", Name: "Code", Type: nodes.PyCodeNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"mode": nodes.CodeModeAllItems, "pythonCode": "return _items"},
	}}}
	back, err := n8n.Export(document, pythonCatalog(t, "default", true))
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Document.Nodes[0]; got.Type != "n8n-nodes-base.code" || got.Parameters["language"] != "pythonNative" || got.Parameters["pythonCode"] != "return _items" {
		t.Errorf("went out as %+v", got)
	}
}

func TestPythonStaysThePlaceholderWhereItDoesNotRun(t *testing.T) {
	t.Parallel()
	const hint = "code.python_enabled"
	for name, test := range map[string]struct {
		catalog workflow.Catalog
		hinted  bool
	}{
		"switched off":                      {pythonCatalog(t, "default", false), true},
		"another tenant":                    {pythonCatalog(t, "acme", true), false},
		"another tenant, switched off":      {pythonCatalog(t, "acme", false), false},
		"a server that has no own one yet":  {registry(t).ForTenant("default"), false},
		"no tenant":                         {pythonCatalog(t, "", true), false},
		"a catalogue that knows no tenants": {registry(t), false},
	} {
		result := importPython(t, test.catalog, "pythonNative", "runOnceForAllItems", pythonBody)
		code := nodeByName(result.Document, "Code")
		if code.Type != n8n.ForeignCodeNodeType || code.Parameters["pythonCode"] != pythonBody {
			t.Errorf("%s: imported as %s with %#v", name, code.Type, code.Parameters)
			continue
		}
		blocking := blockingFor(result, "Code")
		if len(blocking) != 1 || !strings.Contains(blocking[0].Reason, "is written in Python, which this server does not run") || strings.Contains(blocking[0].Reason, hint) != test.hinted {
			t.Errorf("%s: the report says %+v", name, blocking)
			continue
		}
		// The node says what the report said.
		definition, _ := registry(t).Resolve(code.Type, workflow.V(1))
		if err := definition.Validate(code); err == nil || err.Error() != blocking[0].Reason {
			t.Errorf("%s: the node says %v, the report %q", name, err, blocking[0].Reason)
		}
	}
}

func TestAnImportSaysWhatPythonCodeWillMiss(t *testing.T) {
	t.Parallel()
	source := "import pandas as pd\nimport requests\nstamp = _now\nreturn []\n"
	result := importPython(t, pythonCatalog(t, "default", true), "pythonNative", "runOnceForAllItems", source)
	blocking := blockingFor(result, "Code")
	if len(blocking) != 2 || !strings.Contains(blocking[0].Reason, "imports pandas") || !strings.Contains(blocking[1].Reason, "imports requests") || !strings.Contains(blocking[1].Reason, "line 2") {
		t.Errorf("blocking = %+v", blocking)
	}
	var told []string
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityLossy {
			told = append(told, issue.Reason)
		}
	}
	if len(told) != 1 || !strings.Contains(told[0], "uses _now") {
		t.Errorf("told = %q", told)
	}
	if empty := blockingFor(importPython(t, pythonCatalog(t, "default", true), "pythonNative", "runOnceForAllItems", ""), "Code"); len(empty) != 1 {
		t.Errorf("a node without code: %+v", empty)
	}
}
