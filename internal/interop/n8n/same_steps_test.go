package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Settings that n8n's versions read in another way cross as what they meant there,
// and nothing is left to say about them.
func TestAStepCrossesAsItsVersionReadIt(t *testing.T) {
	t.Parallel()
	const extract = `{"operation":"extractHtmlContent","dataPropertyName":"page","extractionValues":{"values":[{"key":"k","cssSelector":"a"}]},"options":{}}`
	const fields = `"mergeByFields":{"values":[{"field1":"id","field2":"id"}]}`
	clash := func(values string) string {
		return `{"mode":"combine","fieldsToMatchString":"id","options":{"clashHandling":{"values":` + values + `}}}`
	}
	empty := func(operation string) string {
		return `{"conditions":{"string":[{"value1":"={{ $json.tags }}","operation":"` + operation + `"}]}}`
	}
	type check func(step workflow.Node) any
	version := func(step workflow.Node) any { return step.TypeVersion.String() }
	resolve := func(step workflow.Node) any { return step.Parameters["resolve"] }
	lists := func(step workflow.Node) any {
		filter, _ := step.Parameters["conditions"].(map[string]any)
		options, _ := filter["options"].(map[string]any)
		return options["emptyLists"]
	}
	for name, test := range map[string]struct {
		nodeType   string
		version    float64
		parameters string
		check      check
		want       any
		lossy      string
	}{
		"html 1":                 {"n8n-nodes-base.html", 1, extract, version, "1.1", ""},
		"html 1.1":               {"n8n-nodes-base.html", 1.1, extract, version, "1.1", ""},
		"html 1.2":               {"n8n-nodes-base.html", 1.2, extract, version, "1.2", ""},
		"compare 1":              {"n8n-nodes-base.compareDatasets", 1, `{` + fields + `,"options":{}}`, resolve, "preferInput2", ""},
		"compare 2":              {"n8n-nodes-base.compareDatasets", 2, `{` + fields + `,"options":{}}`, resolve, "preferInput2", ""},
		"compare 2, both":        {"n8n-nodes-base.compareDatasets", 2, `{` + fields + `,"resolve":"includeBoth","options":{}}`, resolve, "includeBoth", ""},
		"compare 2.3":            {"n8n-nodes-base.compareDatasets", 2.3, `{` + fields + `,"options":{}}`, resolve, nil, ""},
		"if 1, is empty":         {"n8n-nodes-base.if", 1, empty("isEmpty"), lists, true, ""},
		"filter 1, is not empty": {"n8n-nodes-base.filter", 1, empty("isNotEmpty"), lists, true, ""},
		"if 1, contains":         {"n8n-nodes-base.if", 1, empty("contains"), lists, nil, ""},
		"sort":                   {"n8n-nodes-base.sort", 1, `{"sortFieldsUi":{"sortField":[{"fieldName":"name"}]}}`, version, "1", ""},
		"merge, as by default":   {"n8n-nodes-base.merge", 3, clash(`{"resolveClash":"preferInput2","mergeMode":"deepMerge"}`), version, "3", ""},
		"merge, shallow":         {"n8n-nodes-base.merge", 3, clash(`{"mergeMode":"shallowMerge"}`), version, "3", "options.clashHandling"},
		"merge, input 1":         {"n8n-nodes-base.merge", 3, clash(`{"resolveClash":"preferInput1"}`), version, "3", "options.clashHandling"},
	} {
		first := `{"node":"Step","type":"main","index":0},{"node":"Step","type":"main","index":1}`
		if !strings.Contains(test.nodeType, "merge") && !strings.Contains(test.nodeType, "compare") {
			first = `{"node":"Step","type":"main","index":0}`
		}
		result, err := n8n.Import([]byte(`{"name":"D","nodes":[
			{"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
			{"id":"b","name":"Step","type":"`+test.nodeType+`","typeVersion":`+jsonNumber(test.version)+`,"position":[220,0],"parameters":`+test.parameters+`}],
			"connections":{"Start":{"main":[[`+first+`]]}}}`), registry(t))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := test.check(result.Document.Nodes[1]); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: got %v, want %v", name, got, test.want)
		}
		var lossy []string
		for _, issue := range result.Unsupported {
			lossy = append(lossy, issue.Field)
		}
		if strings.Join(lossy, ",") != test.lossy {
			t.Errorf("%s: issues on %v, want %q: %+v", name, lossy, test.lossy, result.Unsupported)
		}
	}
}

// What an export can't say, or only an older version of n8n's node does, it says so.
func TestAnExportKeepsNamesAndVersions(t *testing.T) {
	t.Parallel()
	extract := map[string]any{"operation": "extractHtmlContent", "dataPropertyName": "page",
		"extractionValues": map[string]any{"values": []any{map[string]any{"key": "k", "cssSelector": "a"}}}}
	export := func(nodeType, version string, parameters, settings map[string]any) (n8n.Node, []n8n.Lossy) {
		t.Helper()
		exported, err := n8n.Export(workflow.Document{SchemaVersion: workflow.CurrentSchemaVersion, ID: "wf", Name: "E",
			Nodes:       []workflow.Node{{ID: "s", Name: "Step", Type: nodeType, TypeVersion: workflow.MustTypeVersion(version), Parameters: parameters, Settings: settings}},
			Connections: []workflow.Connection{}, Settings: map[string]any{}}, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		return exported.Document.Nodes[0], exported.Lossy
	}
	old := map[string]any{workflow.OldResultsSetting: true}
	for _, test := range []struct {
		version  string
		settings map[string]any
		want     float64
	}{{"1", nil, 1.2}, {"1", old, 1.1}, {"1.1", nil, 1.1}, {"1.2", nil, 1.2}, {"1.2", old, 1.1}} {
		if node, _ := export("kilasflow.html", test.version, extract, test.settings); node.TypeVersion != test.want || node.AlwaysOutputData {
			t.Errorf("html %s with %v: version %v, always output data %v, want %v", test.version, test.settings, node.TypeVersion, node.AlwaysOutputData, test.want)
		}
	}

	sorted := func(list string) ([]string, []n8n.Lossy) {
		node, lossy := export("kilasflow.sort", "1", map[string]any{"type": "simple", "sortFieldsUI": list}, nil)
		wrapper, _ := node.Parameters["sortFieldsUi"].(map[string]any)
		rows, _ := wrapper["sortField"].([]any)
		var names []string
		for _, entry := range rows {
			row, _ := entry.(map[string]any)
			names = append(names, row["fieldName"].(string)+"/"+row["order"].(string))
		}
		return names, lossy
	}
	for list, want := range map[string]string{
		"Start: time":              "Start: time/ascending",
		"Start: time:desc, id:asc": "Start: time/descending|id/ascending",
		"name, city : DESC":        "name/ascending|city/descending",
	} {
		names, _ := sorted(list)
		if got := strings.Join(names, "|"); got != want {
			t.Errorf("%q was written as %s, want %s", list, got, want)
		}
	}
	for list, told := range map[string]bool{"Place, date of birth": true, "name, city": false, "Start: time": false} {
		if _, lossy := sorted(list); (len(lossy) == 1 && lossy[0].Field == "sortFieldsUI" && strings.Contains(lossy[0].Reason, "one for each comma")) != told || !told && len(lossy) != 0 {
			t.Errorf("%q: lossy = %+v, want it told = %v", list, lossy, told)
		}
	}
	if _, lossy := export("kilasflow.aggregate", "1", map[string]any{"aggregate": "aggregateIndividualFields", "fieldsToAggregate": "Place, date of birth"}, nil); len(lossy) != 1 {
		t.Errorf("aggregate: lossy = %+v, want one line", lossy)
	}
}
