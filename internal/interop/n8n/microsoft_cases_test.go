package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/nodes"
)

// What n8n's editor saves for its two Microsoft nodes beside the plain shapes.

// Each version that n8n offers comes in and goes back out as itself. A new Outlook node is
// at 2.2, which differs from 2.1 in all-day events alone.
func TestMicrosoftNodesKeepTheirN8NVersion(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		n8nType, kilasType, parameters string
		versions                       []float64
	}{
		{outlookN8NType, nodes.MicrosoftOutlookNodeType, `{"toRecipients":"budi@toko.test","subject":"Nota"}`, []float64{2, 2.1, 2.2}},
		{excelN8NType, nodes.MicrosoftExcelNodeType, `{"limit":5}`, []float64{2, 2.1, 2.2, 2.3}},
	} {
		for _, version := range test.versions {
			imported, result := importNode(t, test.n8nType, version, test.parameters)
			if imported.Type != test.kilasType || len(result.Unsupported) != 0 {
				t.Errorf("%s %v: imported as %s with %+v", test.n8nType, version, imported.Type, result.Unsupported)
			}
			if exported := exportedLegacyNode(t, result); exported.Type != test.n8nType || exported.TypeVersion != version {
				t.Errorf("%s %v: exported as %s@%v", test.n8nType, version, exported.Type, exported.TypeVersion)
			}
		}
	}
}

// A sheet's ID is {…}, and n8n's editor saves one typed into an expression field as ={…}:
// text with one pair of braces, which names the sheet and runs nothing.
func TestExcelReadsASheetIDSavedAsAnExpression(t *testing.T) {
	t.Parallel()
	imported, _ := importNode(t, excelN8NType, 2, `{"resource":"worksheet","operation":"append","workbook":{"__rl":true,"mode":"list","value":"01ABC"},`+
		`"worksheet":{"__rl":true,"mode":"id","value":"={A1B2C3D4-0000-0000-0000-000000000000}"},"dataMode":"autoMap","options":{}}`)
	resolved, err := expression.Resolve(imported.Parameters, expression.Context{})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	sheet, _ := resolved["worksheet"].(map[string]any)
	if want := "{A1B2C3D4-0000-0000-0000-000000000000}"; sheet["value"] != want {
		t.Errorf("the sheet is %v, want %s", sheet["value"], want)
	}
}

// Version 1 takes an ID as plain text, with no way to choose from a list, and the node
// reads it as it does an ID of version 2.
func TestOutlookVersion1KeepsItsIDs(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters string
		want       map[string]any
	}{
		{`{"operation":"update","messageId":"AAMkA1=","updateFields":{"subject":"Nota (final)"}}`,
			map[string]any{"operation": "update", "messageId": "AAMkA1=", "updateFields": map[string]any{"subject": "Nota (final)"}}},
		{`{"operation":"delete","messageId":"AAMkA1="}`, map[string]any{"operation": "delete", "messageId": "AAMkA1="}},
		{`{"operation":"reply","messageId":"AAMkA1=","replyType":"replyAll","comment":"Siap","send":true,"additionalFields":{}}`,
			map[string]any{"replyToSenderOnly": false, "message": "Siap", "options": map[string]any{"saveAsDraft": false}}},
		{`{"resource":"folderMessage","operation":"getAll","folderId":"AAMkF1=","limit":1,"additionalFields":{}}`,
			map[string]any{"folderId": "AAMkF1=", "limit": 1.0, "output": "raw"}},
		{`{"resource":"draft","subject":"Nota","bodyContent":"Halo","additionalFields":{"toRecipients":"budi@toko.test","categories":"Grosir"}}`,
			map[string]any{"operation": "create", "additionalFields": map[string]any{"toRecipients": "budi@toko.test", "categories": "Grosir"}}},
	} {
		imported, result := importNode(t, outlookN8NType, 1, test.parameters)
		if imported.Type != nodes.MicrosoftOutlookNodeType || len(result.Unsupported) != 0 {
			t.Errorf("%s: imported as %s with %+v", test.parameters, imported.Type, result.Unsupported)
			continue
		}
		for key, want := range test.want {
			if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %s = %#v, want %#v", test.parameters, key, got, want)
			}
		}
		if err := outlookValidate(t, imported); err != nil {
			t.Errorf("%s: %v", test.parameters, err)
		}
	}
}

// The trigger and the agent's tools have no counterpart here yet. They come in as
// placeholders that say so and go back out as they were.
func TestMicrosoftNodesWithoutACounterpartStayThemselves(t *testing.T) {
	t.Parallel()
	for nodeType, says := range map[string]string{
		"n8n-nodes-base.microsoftOutlookTool":    "not its agent-tool form",
		"n8n-nodes-base.microsoftExcelTool":      "not its agent-tool form",
		"n8n-nodes-base.microsoftOutlookTrigger": "no equivalent",
	} {
		const parameters = `{"operation":"getAll","limit":5}`
		imported, result := importNode(t, nodeType, 2, parameters)
		blocking := blockingFor(result, "Legacy")
		if imported.Type != n8n.UnsupportedNodeType || len(blocking) == 0 || !strings.Contains(blocking[0].Reason, says) {
			t.Errorf("%s: imported as %s with %+v, want a placeholder saying %q", nodeType, imported.Type, blocking, says)
		}
		if exported := exportedLegacyNode(t, result); exported.Type != nodeType || !reflect.DeepEqual(exported.Parameters, decodeParameters(t, parameters)) {
			t.Errorf("%s: exported as %s %v", nodeType, exported.Type, exported.Parameters)
		}
	}
}
