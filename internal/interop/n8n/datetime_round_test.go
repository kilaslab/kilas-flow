package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// n8n's Date & Time v2 rounds down to the start of `toNearest` and up to the
// start of the next `to`, each a singular unit that defaults to a month, and
// compares two dates in `units`, a list of singular units. An import reads
// the key the mode reads (an absent unit is a month, not this node's day),
// and an export writes each back under the key n8n reads, in n8n's singular
// names, so a round trip keeps what the node does.
func TestDateTimeRoundingAndComparisonUnitsRoundTrip(t *testing.T) {
	t.Parallel()

	result := importFixture(t, `{
	  "name": "Dates",
	  "nodes": [
	    {"id":"a","name":"Down","type":"n8n-nodes-base.dateTime","typeVersion":2,"position":[0,0],
	     "parameters":{"operation":"roundDate","date":"={{ $json.at }}","toNearest":"hour","to":"month"}},
	    {"id":"b","name":"Down by default","type":"n8n-nodes-base.dateTime","typeVersion":2,"position":[220,0],
	     "parameters":{"operation":"roundDate","date":"={{ $json.at }}"}},
	    {"id":"c","name":"Up","type":"n8n-nodes-base.dateTime","typeVersion":2,"position":[440,0],
	     "parameters":{"operation":"roundDate","date":"={{ $json.at }}","mode":"roundUp","toNearest":"hour"}},
	    {"id":"d","name":"Up a day","type":"n8n-nodes-base.dateTime","typeVersion":2,"position":[660,0],
	     "parameters":{"operation":"roundDate","date":"={{ $json.at }}","mode":"roundUp","to":"day"}},
	    {"id":"e","name":"Between","type":"n8n-nodes-base.dateTime","typeVersion":2,"position":[880,0],
	     "parameters":{"operation":"getTimeBetweenDates","startDate":"={{ $json.from }}","endDate":"={{ $json.to }}","units":["hour"]}},
	    {"id":"f","name":"Between by default","type":"n8n-nodes-base.dateTime","typeVersion":2,"position":[1100,0],
	     "parameters":{"operation":"getTimeBetweenDates","startDate":"={{ $json.from }}","endDate":"={{ $json.to }}"}},
	    {"id":"g","name":"Between in two units","type":"n8n-nodes-base.dateTime","typeVersion":2,"position":[1320,0],
	     "parameters":{"operation":"getTimeBetweenDates","startDate":"={{ $json.from }}","endDate":"={{ $json.to }}","units":["day","hour"]}}
	  ],
	  "connections": {}
	}`)

	imported := map[string]map[string]any{
		"Down":                 {"roundMode": "roundDown", "roundTo": "hours"},
		"Down by default":      {"roundMode": "roundDown", "roundTo": "months"},
		"Up":                   {"roundMode": "roundUp", "roundTo": "months"},
		"Up a day":             {"roundMode": "roundUp", "roundTo": "days"},
		"Between":              {"unit": "hours"},
		"Between by default":   {"unit": nil},
		"Between in two units": {"unit": "days,hours"},
	}
	for name, want := range imported {
		node := nodeByName(result.Document, name)
		for key, value := range want {
			if got := node.Parameters[key]; !reflect.DeepEqual(got, value) {
				t.Errorf("%s: imported %s = %#v, want %#v", name, key, got, value)
			}
		}
	}
	var blocking []string
	for _, issue := range result.Unsupported {
		// The nodes stand alone, which the topology check reports on each.
		if issue.Severity == n8n.SeverityBlocking && issue.Field != "topology" && !strings.Contains(issue.Reason, "incoming") {
			blocking = append(blocking, issue.NodeName+"/"+issue.Field)
			if issue.NodeName == "Between in two units" && !strings.Contains(issue.Reason, "27 hours") {
				t.Errorf("two units: reason = %q, want the difference explained", issue.Reason)
			}
		}
	}
	if !reflect.DeepEqual(blocking, []string{"Between in two units/units"}) {
		t.Errorf("blocking issues = %v, want the two-unit comparison alone", blocking)
	}

	exported, err := n8n.Export(result.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	type keys struct {
		present map[string]any
		absent  []string
	}
	want := map[string]keys{
		"Down":                 {map[string]any{"mode": "roundDown", "toNearest": "hour"}, []string{"to", "timeUnit"}},
		"Down by default":      {map[string]any{"mode": "roundDown", "toNearest": "month"}, []string{"to", "timeUnit"}},
		"Up":                   {map[string]any{"mode": "roundUp", "to": "month"}, []string{"toNearest", "timeUnit"}},
		"Up a day":             {map[string]any{"mode": "roundUp", "to": "day"}, []string{"toNearest", "timeUnit"}},
		"Between":              {map[string]any{"units": []any{"hour"}}, []string{"timeUnit"}},
		"Between by default":   {map[string]any{}, []string{"units", "timeUnit"}},
		"Between in two units": {map[string]any{"units": []any{"day", "hour"}}, []string{"timeUnit"}},
	}
	for _, node := range exported.Document.Nodes {
		expected, listed := want[node.Name]
		if !listed {
			continue
		}
		for key, value := range expected.present {
			if got := node.Parameters[key]; !reflect.DeepEqual(got, value) {
				t.Errorf("%s: exported %s = %#v, want %#v", node.Name, key, got, value)
			}
		}
		for _, key := range expected.absent {
			if got, has := node.Parameters[key]; has {
				t.Errorf("%s: exported %s = %#v, want none", node.Name, key, got)
			}
		}
	}
	// Rounding up to anything but a month runs in n8n but is no choice its
	// editor offers: said, once, on that node.
	var lossy []string
	for _, issue := range exported.Lossy {
		if issue.Field == "roundTo" {
			lossy = append(lossy, issue.NodeName)
		}
	}
	if !reflect.DeepEqual(lossy, []string{"Up a day"}) {
		t.Errorf("roundTo export notes = %v, want one on Up a day", lossy)
	}

	// And back in: the export imports as the same node.
	encoded, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	again, err := n8n.Import(encoded, registry(t))
	if err != nil {
		t.Fatalf("re-Import() error = %v", err)
	}
	for name, want := range imported {
		node := nodeByName(again.Document, name)
		for key, value := range want {
			if got := node.Parameters[key]; !reflect.DeepEqual(got, value) {
				t.Errorf("%s: re-imported %s = %#v, want %#v", name, key, got, value)
			}
		}
	}
}

// A tool's model may fill the comparison's unit or the rounding's: the
// expression crosses as one each way, under the key n8n reads.
func TestADateTimeToolsModelUnitRoundTrips(t *testing.T) {
	t.Parallel()

	_, result := importFormTool(t, "n8n-nodes-base.dateTimeTool", 2, `{"operation":"getTimeBetweenDates",
	  "startDate":"={{ $fromAI('from', 'the first date', 'string') }}","endDate":"={{ $fromAI('to', 'the second date', 'string') }}",
	  "units":"={{ $fromAI('unit', 'day or hour', 'string') }}","descriptionType":"manual","toolDescription":"Counts time"}`, "")
	between := exportedTool(t, result).Parameters
	if got, _ := between["units"].(string); got != "={{ $fromAI('unit', 'day or hour', 'string') }}" {
		t.Errorf("units = %#v, want the model's expression back", between["units"])
	}
	_, result = importFormTool(t, "n8n-nodes-base.dateTimeTool", 2, `{"operation":"roundDate",
	  "date":"={{ $fromAI('date', 'the date', 'string') }}","toNearest":"={{ $fromAI('unit', 'day or hour', 'string') }}",
	  "descriptionType":"manual","toolDescription":"Rounds a date"}`, "")
	round := exportedTool(t, result).Parameters
	if got, _ := round["toNearest"].(string); got != "={{ $fromAI('unit', 'day or hour', 'string') }}" || round["mode"] != "roundDown" {
		t.Errorf("toNearest = %#v, mode = %#v, want the model's expression and roundDown", round["toNearest"], round["mode"])
	}
}
