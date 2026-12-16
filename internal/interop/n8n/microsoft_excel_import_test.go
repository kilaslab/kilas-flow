package n8n_test

// The Microsoft Excel mapping. Each shape below was written here to match a
// shape n8n saves for its Excel node; none is copied from a template, and the
// IDs and expressions are this file's own.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const excelN8NType = "n8n-nodes-base.microsoftExcel"

func TestExcelImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.MicrosoftExcelNodeType != nodes.MicrosoftExcelNodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.MicrosoftExcelNodeType, nodes.MicrosoftExcelNodeType)
	}
	for resource, operations := range map[string][]string{
		"workbook": {"getAll", "addWorksheet"}, "worksheet": {"getAll", "readRows", "append"},
		"table": {"append", "getRows", "getColumns", "lookup"},
	} {
		for _, operation := range operations {
			if !nodes.MicrosoftExcelSupports(resource, operation) {
				t.Errorf("the importer passes %s.%s, which the node does not run", resource, operation)
			}
		}
	}
	for resource, operation := range map[string]string{"workbook": "getAll", "worksheet": "getAll", "table": "append"} {
		if got := nodes.MicrosoftExcelDefaultOperation(resource); got != operation {
			t.Errorf("the node starts %s on %q, and n8n on %q", resource, got, operation)
		}
	}
}

func excelValidate(t *testing.T, imported workflow.Node) error {
	t.Helper()
	definition, found := registry(t).Get(nodes.MicrosoftExcelNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Excel node is not registered")
	}
	return definition.Validate(imported)
}

func excelRL(mode, value string) map[string]any {
	return map[string]any{"__rl": true, "mode": mode, "value": value}
}

// Version 2's shapes import as the native node with nothing blocking, write
// down the defaults an export left out, and go back out as they came.
func TestExcelVersion2ShapesImportRunnableAndRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		version          float64
		want             map[string]any
	}{
		{
			name:       "list workbooks by default",
			version:    2,
			parameters: `{"limit":10,"filters":{"fields":"id,name"}}`,
			want:       map[string]any{"resource": "workbook", "operation": "getAll", "limit": 10.0},
		},
		{
			name:    "append auto-mapped rows to a sheet",
			version: 2.3,
			parameters: `{"resource":"worksheet","operation":"append","workbook":{"__rl":true,"value":"01ABC","mode":"list","cachedResultName":"Leads"},` +
				`"worksheet":{"__rl":true,"value":"{00000000-0001-0000-0000-000000000000}","mode":"list","cachedResultName":"Sheet1"},"dataMode":"autoMap"}`,
			want: map[string]any{"resource": "worksheet", "operation": "append", "dataMode": "autoMap"},
		},
		{
			name:    "append defined columns to a table",
			version: 2.2,
			parameters: `{"resource":"table","workbook":{"__rl":true,"value":"01ABC","mode":"id"},"worksheet":{"__rl":true,"value":"Sheet1","mode":"id"},` +
				`"table":{"__rl":true,"value":"={{ $json.table }}","mode":"id"},` +
				`"fieldsUi":{"values":[{"column":"email","fieldValue":"={{ $json.email }}"}]},"options":{"index":0}}`,
			want: map[string]any{"resource": "table", "operation": "append"},
		},
		{
			name:       "read a range of a sheet",
			version:    2.1,
			parameters: `{"resource":"worksheet","operation":"readRows","workbook":{"__rl":true,"value":"01ABC","mode":"id"},"worksheet":{"__rl":true,"value":"Sheet1","mode":"id"},"useRange":true,"range":"A1:D20","options":{"rawData":true,"fields":"values"}}`,
			want:       map[string]any{"resource": "worksheet", "operation": "readRows", "useRange": true, "range": "A1:D20"},
		},
		{
			name:       "rows of a table, two columns",
			version:    2,
			parameters: `{"resource":"table","operation":"getRows","workbook":{"__rl":true,"value":"01ABC","mode":"id"},"worksheet":{"__rl":true,"value":"Sheet1","mode":"id"},"table":{"__rl":true,"value":"Orders","mode":"id"},"returnAll":true,"filters":{"column":["sku","qty"]}}`,
			want:       map[string]any{"resource": "table", "operation": "getRows", "returnAll": true},
		},
		{
			name:       "look a row up",
			version:    2.3,
			parameters: `{"resource":"table","operation":"lookup","workbook":{"__rl":true,"value":"01ABC","mode":"id"},"worksheet":{"__rl":true,"value":"Sheet1","mode":"id"},"table":{"__rl":true,"value":"Orders","mode":"id"},"lookupColumn":"sku","lookupValue":"={{ $json.sku }}","options":{"returnAllMatches":true}}`,
			want:       map[string]any{"resource": "table", "operation": "lookup", "lookupColumn": "sku"},
		},
		{
			name:       "add a sheet",
			version:    2,
			parameters: `{"operation":"addWorksheet","workbook":{"__rl":true,"value":"01ABC","mode":"id"},"additionalFields":{"name":"={{ $json.month }}"}}`,
			want:       map[string]any{"resource": "workbook", "operation": "addWorksheet"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, excelN8NType, test.version, test.parameters)
			if imported.Type != nodes.MicrosoftExcelNodeType || imported.TypeVersion.Float() != test.version {
				t.Fatalf("imported as %s@%v, want %s@%v: %+v", imported.Type, imported.TypeVersion, nodes.MicrosoftExcelNodeType, test.version, result.Unsupported)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			if err := excelValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			exported := exportedLegacyNode(t, result)
			if exported.Type != excelN8NType || exported.TypeVersion != test.version {
				t.Errorf("exported as %s@%v, want @%v", exported.Type, exported.TypeVersion, test.version)
			}
			if want := decodeParameters(t, test.parameters); !reflect.DeepEqual(exported.Parameters, want) {
				t.Errorf("exported parameters = %#v\nwant %#v", exported.Parameters, want)
			}
		})
	}
}

// Version 1 is rewritten into version 2's names and goes back out at 2.3.
func TestExcelVersion1ImportsAsVersion2(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, parameters string
		want             map[string]any
		absent           []string
		lossy            string
	}{
		{
			name:       "add a row by default",
			parameters: `{"resource":"table","workbook":"01ABC","worksheet":"{S1}","table":"{T1}","additionalFields":{"index":3}}`,
			want: map[string]any{
				"resource": "table", "operation": "append", "dataMode": "autoMap", "workbook": "01ABC",
				"options": map[string]any{"index": 3.0},
			},
			absent: []string{"additionalFields"},
			lossy:  "one item for each added row",
		},
		{
			name:       "a sheet's content",
			parameters: `{"resource":"worksheet","operation":"getContent","workbook":"01ABC","worksheet":"{S1}","range":"B2:E40","keyRow":1,"dataStartRow":2}`,
			want: map[string]any{
				"operation": "readRows", "useRange": true, "range": "B2:E40", "keyRow": 1.0, "dataStartRow": 2.0,
				"options": map[string]any{},
			},
		},
		{
			name:       "a sheet's content raw, at the defaults",
			parameters: `{"resource":"worksheet","operation":"getContent","workbook":"01ABC","worksheet":"{S1}","rawData":true,"dataProperty":"cells","filters":{"fields":"values"}}`,
			want: map[string]any{
				"operation": "readRows", "useRange": true, "range": "A1:C3",
				"options": map[string]any{"rawData": true, "dataProperty": "cells", "fields": "values"},
			},
			absent: []string{"rawData", "dataProperty", "filters"},
		},
		{
			name:       "a header row after the first data row",
			parameters: `{"resource":"worksheet","operation":"getContent","workbook":"01ABC","worksheet":"{S1}","range":"A1:B9","keyRow":2,"dataStartRow":1}`,
			want:       map[string]any{"operation": "readRows"},
			lossy:      "skips the header row",
		},
		{
			name:       "rows of a table",
			parameters: `{"resource":"table","operation":"getRows","workbook":"01ABC","worksheet":"{S1}","table":"{T1}","limit":20,"rawData":true,"filters":{"fields":"index,values"}}`,
			want:       map[string]any{"operation": "getRows", "limit": 20.0, "rawData": true},
		},
		{
			name:       "columns of a table",
			parameters: `{"resource":"table","operation":"getColumns","workbook":"01ABC","worksheet":"{S1}","table":"{T1}","returnAll":true}`,
			want:       map[string]any{"operation": "getColumns", "returnAll": true},
		},
		{
			name:       "lookup",
			parameters: `{"resource":"table","operation":"lookup","workbook":"01ABC","worksheet":"{S1}","table":"{T1}","lookupColumn":"id","lookupValue":"7"}`,
			want:       map[string]any{"operation": "lookup", "lookupValue": "7"},
		},
		{
			name:       "workbooks",
			parameters: `{"operation":"getAll","returnAll":true}`,
			want:       map[string]any{"resource": "workbook", "operation": "getAll"},
		},
		{
			name:       "sheets",
			parameters: `{"resource":"worksheet","operation":"getAll","workbook":"={{ $json.book }}","filters":{"fields":"name"}}`,
			want:       map[string]any{"operation": "getAll", "workbook": outlookExpression("{{ $json.book }}")},
		},
		{
			name:       "a new sheet",
			parameters: `{"operation":"addWorksheet","workbook":"01ABC","additionalFields":{"name":"Q3"}}`,
			want:       map[string]any{"operation": "addWorksheet", "additionalFields": map[string]any{"name": "Q3"}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, excelN8NType, 1, test.parameters)
			if imported.Type != nodes.MicrosoftExcelNodeType {
				t.Fatalf("imported as %s: %+v", imported.Type, result.Unsupported)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues: %+v", blocking)
			}
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			for _, key := range test.absent {
				if _, present := imported.Parameters[key]; present {
					t.Errorf("version 1's %s was carried", key)
				}
			}
			lossy := ""
			for _, issue := range result.Unsupported {
				if issue.Severity == n8n.SeverityLossy {
					lossy += issue.Reason
				}
			}
			if (test.lossy == "") != (lossy == "") || !strings.Contains(lossy, test.lossy) {
				t.Errorf("lossy notes = %q, want one naming %q", lossy, test.lossy)
			}
			if err := excelValidate(t, imported); err != nil {
				t.Errorf("the node refuses what was imported: %v", err)
			}
			if exported := exportedLegacyNode(t, result); exported.Type != excelN8NType || exported.TypeVersion != 2.3 {
				t.Errorf("exported as %s@%v, want version 2.3", exported.Type, exported.TypeVersion)
			}
		})
	}
}

// What the native node does not do arrives as the placeholder, with the reason
// naming it, and goes back out as n8n wrote it.
func TestExcelRefusesWhatTheNodeDoesNotDo(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		version          float64
		parameters, want string
	}{
		{2, `{"authentication":"microsoftOAuth2Api"}`, "signs in with microsoftOAuth2Api"},
		{2.3, `{"authentication":"microsoftEntraServicePrincipalApi","resourceTarget":"drive"}`, "signs in with microsoftEntraServicePrincipalApi"},
		{2, `{"authentication":"={{ $json.how }}"}`, "signs in with an expression"},
		{2, `{"operation":"deleteWorkbook","workbook":{"__rl":true,"value":"w","mode":"id"}}`, "runs workbook: deleteWorkbook"},
		{2, `{"resource":"worksheet","operation":"update","workbook":"w","worksheet":"s"}`, "runs worksheet: update"},
		{2.1, `{"resource":"worksheet","operation":"upsert","workbook":"w","worksheet":"s"}`, "runs worksheet: upsert"},
		{2, `{"resource":"worksheet","operation":"clear","workbook":"w","worksheet":"s"}`, "runs worksheet: clear"},
		{2, `{"resource":"table","operation":"addTable","workbook":"w","worksheet":"s"}`, "runs table: addTable"},
		{2, `{"resource":"table","operation":"convertToRange","workbook":"w","worksheet":"s","table":"t"}`, "runs table: convertToRange"},
		{2, `{"resource":"chart"}`, "runs chart: "},
		{2, `{"resource":"worksheet","operation":"append","workbook":"w","worksheet":"s","options":{"locationDefine":true}}`, "sets locationDefine"},
		{2, `{"resource":"table","operation":"lookup","workbook":"w","worksheet":"s","table":"t","options":{"caseSensitive":true}}`, "sets caseSensitive"},
		{2, `{"resource":"worksheet","operation":"readRows","workbook":"w","worksheet":"s","columnsRow":"x"}`, "sets columnsRow"},
		{1, `{"resource":"workbook"}`, "runs workbook: create"},
		{1, `{"resource":"worksheet"}`, "runs worksheet: create"},
		{1, `{"resource":"table","operation":"={{ $json.op }}"}`, "picks its resource or operation with an expression"},
		{1, `{"resource":"table","operation":"getRows","workbook":"w","worksheet":"s","table":"t","filters":{"column":["a"]}}`, "sets column"},
	} {
		imported, result := importNode(t, excelN8NType, test.version, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %s, want the placeholder", test.parameters, imported.Type)
			continue
		}
		blocking := blockingFor(result, "Legacy")
		if len(blocking) == 0 || !strings.Contains(blocking[0].Reason, test.want) {
			t.Errorf("%s: blocking = %+v, want a reason naming %q", test.parameters, blocking, test.want)
		}
		if exported := exportedLegacyNode(t, result); exported.Type != excelN8NType || exported.TypeVersion != test.version ||
			!reflect.DeepEqual(exported.Parameters, decodeParameters(t, test.parameters)) {
			t.Errorf("%s: exported as %s@%v %#v", test.parameters, exported.Type, exported.TypeVersion, exported.Parameters)
		}
	}
	// A version 2 resource or operation only an item settles passes; the
	// node refuses what it lacks per item.
	for _, parameters := range []string{`{"resource":"={{ $json.kind }}"}`, `{"resource":"table","operation":"={{ $json.op }}"}`} {
		imported, _ := importNode(t, excelN8NType, 2, parameters)
		if imported.Type != nodes.MicrosoftExcelNodeType {
			t.Errorf("%s imported as %s", parameters, imported.Type)
		}
	}
	imported, _ := importNode(t, excelN8NType, 2, `{"resource":"table","operation":"={{ $json.op }}"}`)
	if got := imported.Parameters["operation"]; !reflect.DeepEqual(got, outlookExpression("{{ $json.op }}")) {
		t.Errorf("operation = %#v, want the expression kept", got)
	}
}
