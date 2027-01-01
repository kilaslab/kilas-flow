package n8n_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The names and defaults are those of n8n's Data table node: matchType holds
// anyCondition or allConditions, limit the number of rows, orderBy is a switch
// beside orderByColumn and orderByDirection, a table is made under tableName and
// renamed to newName, and an export leaves out what is at its default. Read under
// any other name, a Delete for rows that meet all conditions deleted every row
// that meets one.

func dataTableDocument(parameters string) string {
	return fmt.Sprintf(`{"name":"Rows","nodes":[
	  {"id":"a","name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	  {"id":"b","name":"Rows","type":"n8n-nodes-base.dataTable","typeVersion":1.1,"position":[220,0],"parameters":%s}
	 ],"connections":{"Manual":{"main":[[{"node":"Rows","type":"main","index":0}]]}}}`, parameters)
}

const dataTableReference = `"dataTableId":{"__rl":true,"mode":"id","value":"dt"}`

func TestDataTableSettingsImportUnderTheNamesN8NGivesThem(t *testing.T) {
	t.Parallel()
	where := func(conditions ...any) map[string]any { return map[string]any{"conditions": conditions} }
	row := func(column, condition string, value any) map[string]any {
		return map[string]any{"keyName": column, "condition": condition, "keyValue": value}
	}
	for name, test := range map[string]struct {
		parameters string
		want       map[string]any
		reported   []string
	}{
		"all conditions": {
			`{"operation":"deleteRows","matchType":"allConditions","filters":{"conditions":[{"keyName":"a","keyValue":"1"},{"keyValue":"2"}]}}`,
			map[string]any{"operation": "delete", "match": "all", "filters": where(row("a", "eq", "1"), row("id", "eq", "2"))}, nil,
		},
		"any condition, the default": {
			`{"operation":"get","filters":{"conditions":[{"keyName":"a","condition":"isNotEmpty"},{"keyName":"b","condition":"isTrue"},{"keyName":"c","condition":"isFalse"}]}}`,
			map[string]any{"operation": "get", "match": nil, "filters": where(row("a", "isNotEmpty", nil), row("b", "eq", true), row("c", "eq", false))}, nil,
		},
		"limit and order": {
			`{"operation":"get","limit":7,"orderBy":true,"orderByColumn":"n","orderByDirection":"ASC"}`,
			map[string]any{"limitPerInputRow": 7.0, "orderBy": map[string]any{"values": []any{map[string]any{"keyName": "n", "direction": "asc"}}}}, nil,
		},
		"an order left at its defaults": {
			`{"operation":"get","orderBy":true}`,
			map[string]any{"orderBy": map[string]any{"values": []any{map[string]any{"keyName": "createdAt", "direction": "desc"}}}}, nil,
		},
		"no order":                     {`{"operation":"get","orderByColumn":"n"}`, map[string]any{"orderBy": nil}, nil},
		"an order from an expression":  {`{"operation":"get","orderBy":true,"orderByColumn":"={{ $json.by }}"}`, map[string]any{"orderBy": nil}, []string{"orderByColumn"}},
		"insert, the default for rows": {`{"columns":{"mappingMode":"autoMapInputData"}}`, map[string]any{"operation": "insert"}, nil},
		"list, the default for tables": {`{"resource":"table","limit":3}`, map[string]any{"operation": "list"}, []string{"limit"}},
		"a new table":                  {`{"resource":"table","operation":"create","tableName":"T","columns":{"column":[{"name":"a"}]}}`, map[string]any{"name": "T", "columns": nil}, []string{"columns"}},
		"a new name":                   {`{"resource":"table","operation":"update","newName":"T"}`, map[string]any{"operation": "rename", "name": "T"}, nil},
		"a dry run":                    {`{"operation":"deleteRows","options":{"dryRun":true}}`, map[string]any{"operation": "delete"}, []string{"options.dryRun"}},
		"no dry run":                   {`{"operation":"deleteRows","options":{"dryRun":false}}`, map[string]any{"operation": "delete"}, nil},
		"a file of this server's before": {
			`{"operation":"get","match":"all","limitPerInputRow":3}`, map[string]any{"match": "all", "limitPerInputRow": 3.0}, nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			parameters := test.parameters[:len(test.parameters)-1] + "," + dataTableReference + "}"
			result := importFixture(t, dataTableDocument(parameters))
			held := nodeByName(result.Document, "Rows").Parameters
			for key, want := range test.want {
				if !reflect.DeepEqual(held[key], want) {
					t.Errorf("%s = %#v, want %#v", key, held[key], want)
				}
			}
			reported := []string(nil)
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Rows" && issue.Field != "dataTableId" && issue.Field != "topology" {
					reported = append(reported, issue.Field)
				}
			}
			if !reflect.DeepEqual(reported, test.reported) {
				t.Errorf("reported %q, want %q", reported, test.reported)
			}
		})
	}
}

func TestDataTableSettingsExportUnderTheNamesN8NGivesThem(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		held map[string]any
		want string
	}{
		"all conditions": {
			map[string]any{"operation": "delete", "match": "all"}, `{"operation":"deleteRows","resource":"row","matchType":"allConditions"}`,
		},
		"limit and order": {
			map[string]any{"operation": "get", "match": "any", "limitPerInputRow": 7.0,
				"orderBy": map[string]any{"values": []any{map[string]any{"keyName": "n"}}}},
			`{"operation":"get","resource":"row","matchType":"anyCondition","limit":7,"orderBy":true,"orderByColumn":"n","orderByDirection":"ASC"}`,
		},
		"a new table": {map[string]any{"resource": "table", "operation": "create", "name": "T"}, `{"operation":"create","resource":"table","tableName":"T"}`},
		"a new name":  {map[string]any{"resource": "table", "operation": "rename", "name": "T"}, `{"operation":"update","resource":"table","newName":"T"}`},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := n8n.Export(workflow.Document{Name: "Rows", Nodes: []workflow.Node{
				{ID: "a", Name: "Rows", Type: "kilasflow.datastore", TypeVersion: workflow.V(1), Parameters: test.held},
			}}, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			var want map[string]any
			if err := json.Unmarshal([]byte(test.want), &want); err != nil {
				t.Fatal(err)
			}
			if got := result.Document.Nodes[0].Parameters; !reflect.DeepEqual(got, want) {
				t.Errorf("exported %#v, want %#v", got, want)
			}
		})
	}
}
