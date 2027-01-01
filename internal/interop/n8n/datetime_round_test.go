package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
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
		}
	}
	if len(blocking) != 0 {
		t.Errorf("blocking issues = %v, want none", blocking)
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

// n8n leaves a setting at its default out of the file, and the default format
// of either version is not this node's.
func TestDateTimeFormatsKeepN8nsDefault(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version    float64
		parameters string
		want       any
		field      string
	}{
		"version 1":                    {1, `{"value":"={{ $json.at }}","options":{}}`, "MM/dd/yyyy", ""},
		"version 2":                    {2, `{"operation":"formatDate","date":"={{ $now }}"}`, "MM/dd/yyyy", ""},
		"version 2, Unix seconds":      {2, `{"operation":"formatDate","date":"={{ $json.at }}","format":"X","customFormat":"yyyy"}`, "X", ""},
		"version 2, custom":            {2, `{"operation":"formatDate","date":"={{ $now }}","format":"custom","customFormat":"yyyy ZZZ"}`, "yyyy ZZZ", ""},
		"version 2, custom, not given": {2, `{"operation":"formatDate","date":"={{ $json.at }}","format":"custom"}`, nil, "customFormat"},
		"version 2, the zone's name":   {2, `{"operation":"formatDate","date":"={{ $now }}","format":"custom","customFormat":"dd ZZZZZ"}`, "dd ZZZZZ", "customFormat"},
		"version 2, the letters":       {2, `{"operation":"formatDate","date":"={{ $now }}","format":"custom","customFormat":"'ffff' dd"}`, "'ffff' dd", ""},
		"version 1, two tokens as one": {1, `{"value":"={{ $json.at }}","toFormat":"HHH"}`, "HHH", "toFormat"},
		"version 1, a number":          {1, `{"value":"={{ $json.at }}","toFormat":2026}`, "2026", ""},
		"version 1, a list":            {1, `{"value":"={{ $json.at }}","toFormat":["X"]}`, nil, "toFormat"},
		"version 1, a token too many":  {1, `{"value":"={{ $json.at }}","toFormat":"Do MMMM"}`, "d MMMM", "toFormat"},
		"version 1, read as":           {1, `{"value":"={{ $json.at }}","toFormat":"X","options":{"fromFormat":"MM/DD/YYYY"}}`, "X", "options.fromFormat"},
		"version 2, read as":           {2, `{"operation":"formatDate","date":"={{ $json.at }}","format":"X","options":{"fromFormat":"MM/dd/yyyy"}}`, "X", "options.fromFormat"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture("n8n-nodes-base.dateTime", test.version, test.parameters))
			if got := nodeByName(result.Document, "Legacy").Parameters["format"]; !reflect.DeepEqual(got, test.want) {
				t.Errorf("format = %#v, want %#v", got, test.want)
			}
			var fields []string
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy {
					fields = append(fields, issue.Field)
				}
			}
			if strings.Join(fields, ",") != test.field {
				t.Errorf("issues on %v, want %q: %+v", fields, test.field, result.Unsupported)
			}
		})
	}
}

// Version 1 reads a date in one zone and writes it in another, and this node
// has one.
func TestDateTimeVersionOneKeepsItsZone(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		options, zone, says string
	}{
		"both the same": {`{"fromTimezone":"Asia/Jakarta","toTimezone":"Asia/Jakarta"}`, "Asia/Jakarta", ""},
		"to":            {`{"toTimezone":"Asia/Jakarta"}`, "Asia/Jakarta", `in the workflow's zone and wrote it in "Asia/Jakarta"`},
		"from":          {`{"fromTimezone":"Asia/Jakarta"}`, "Asia/Jakarta", `in "Asia/Jakarta" and wrote it in the workflow's zone`},
		"two":           {`{"fromTimezone":"UTC","toTimezone":"Asia/Jakarta"}`, "Asia/Jakarta", `in "UTC" and wrote it in "Asia/Jakarta"`},
		"one computed":  {`{"fromTimezone":"={{ $json.z }}","toTimezone":"={{ $json.z }}"}`, "{{ $json.z }}", ""},
		"two computed":  {`{"fromTimezone":"={{ $json.y }}","toTimezone":"={{ $json.z }}"}`, "{{ $json.z }}", `in "={{ $json.y }}" and wrote it in "={{ $json.z }}"`},
		"none":          {`{}`, "{{ $now.zoneName }}", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture("n8n-nodes-base.dateTime", 1, `{"value":"={{ $json.at }}","toFormat":"X","options":`+test.options+`}`))
			got := nodeByName(result.Document, "Legacy").Parameters["timezone"]
			if marker, computed := got.(map[string]any); computed {
				got = marker["value"]
			}
			if got != test.zone {
				t.Errorf("timezone = %#v, want %q", got, test.zone)
			}
			said := ""
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy {
					said += issue.Reason
				}
			}
			if (test.says == "") != (said == "") || !strings.Contains(said, test.says) {
				t.Errorf("issues say %q, want %q", said, test.says)
			}
		})
	}
}

// Version 1 writes in its server's zone when it names none, which matters to a
// date that is one moment everywhere, and a calculation always writes UTC.
func TestDateTimeVersionOneWithoutAZone(t *testing.T) {
	t.Parallel()
	const jakarta, says = "Asia/Jakarta", "the time zone its server runs in"
	for name, test := range map[string]struct {
		parameters, zone, says string
	}{
		"an item's":                 {`{"value":"={{ $json.at }}"}`, jakarta, says},
		"a computed format":         {`{"value":"2026-03-01T20:00:00Z","toFormat":"={{ $json.f }}"}`, jakarta, "Moment's tokens"},
		"a text with an offset":     {`{"value":"2026-03-01T20:00:00Z"}`, jakarta, says},
		"a text without one":        {`{"value":"2026-03-01 20:00:00"}`, jakarta, ""},
		"as Unix seconds":           {`{"value":"={{ $json.at }}","toFormat":"X"}`, jakarta, ""},
		"a zone named":              {`{"value":"={{ $json.at }}","options":{"toTimezone":"Asia/Jakarta"}}`, jakarta, ""},
		"calculate":                 {`{"action":"calculate","value":"={{ $json.at }}","duration":1}`, "UTC", ""},
		"calculate, zones named":    {`{"action":"calculate","value":"x","options":{"fromTimezone":"Europe/Berlin","toTimezone":"Asia/Jakarta"}}`, "UTC", ""},
		"calculate, zones computed": {`{"action":"calculate","value":"x","options":{"fromTimezone":"={{ $json.y }}","toTimezone":"={{ $json.z }}"}}`, "UTC", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := strings.Replace(legacyNodeFixture("n8n-nodes-base.dateTime", 1, test.parameters), `"nodes"`, `"settings":{"timezone":"`+jakarta+`"},"nodes"`, 1)
			result := importFixture(t, fixture)
			if got := nodeByName(result.Document, "Legacy").Parameters["timezone"]; got != test.zone {
				t.Errorf("timezone = %#v, want %q", got, test.zone)
			}
			said := ""
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy {
					said += issue.Reason
				}
			}
			if (test.says == "") != (said == "") || !strings.Contains(said, test.says) {
				t.Errorf("the report says %q, want %q", said, test.says)
			}
		})
	}
}

// The T of an ISO date needs no quotes in this node, and is the time in n8n.
func TestAnExportedDateFormatQuotesItsT(t *testing.T) {
	t.Parallel()
	for format, want := range map[string]string{
		"yyyy-MM-ddTHH:mm:ssZZ":          "yyyy-MM-dd'T'HH:mm:ssZZ",
		"yyyy-M-dTHH":                    "yyyy-M-d'T'HH",
		"ddTH:mm":                        "dd'T'H:mm",
		"yyyy-MM-ddThh:mm a":             "yyyy-MM-dd'T'hh:mm a",
		"yyyy-MM-dd'T'HH:mm":             "yyyy-MM-dd'T'HH:mm",
		"'as in ddTHH' dd T":             "'as in ddTHH' dd T",
		"T TT":                           "T TT",
		"={{ $json.on ? 'ddTHH' : '' }}": "={{ $json.on ? 'ddTHH' : '' }}",
	} {
		node := workflow.Node{ID: "a", Name: "Stamp", Type: "kilasflow.dateTime", TypeVersion: workflow.V(1), Parameters: map[string]any{
			"operation": "formatDate", "date": "2026-03-01", "format": format,
		}}
		exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{node}}, registry(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := exportedNode(t, exported.Document, "Stamp").Parameters["customFormat"]; got != want {
			t.Errorf("customFormat = %q, want %q", got, want)
		}
	}
}

// n8n names each operation's result, and what an export leaves out is n8n's
// default and not this node's.
func TestDateTimeKeepsN8nsNamesAndDefaults(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version    float64
		parameters string
		want       map[string]any
		blocking   string
	}{
		"now":                  {2, `{}`, map[string]any{"operation": "getCurrentDate", "outputField": "currentDate"}, ""},
		"today":                {2, `{"includeTime":false}`, map[string]any{"operation": "roundDate", "date": map[string]any{"mode": "expression", "value": "{{ $now }}"}, "roundTo": "days", "roundMode": "roundDown", "outputField": "currentDate"}, ""},
		"extract":              {2, `{"operation":"extractDate","date":"x"}`, map[string]any{"part": "month", "outputField": "datePart"}, ""},
		"round":                {2, `{"operation":"roundDate","date":"x"}`, map[string]any{"outputField": "roundedDate"}, ""},
		"add nothing":          {2, `{"operation":"addToDate","magnitude":"x"}`, map[string]any{"duration": 0.0, "unit": "days"}, ""},
		"quarters":             {2, `{"operation":"subtractFromDate","magnitude":"x","duration":2,"timeUnit":"quarters"}`, map[string]any{"duration": 6.0, "unit": "months"}, ""},
		"version 1, quarters":  {1, `{"action":"calculate","value":"x","duration":1,"timeUnit":"quarters"}`, map[string]any{"duration": 3.0, "unit": "months"}, ""},
		"quarters, computed":   {2, `{"operation":"addToDate","magnitude":"x","duration":"={{ $json.n }}","timeUnit":"quarters"}`, map[string]any{"unit": "months"}, "duration"},
		"difference as text":   {2, `{"operation":"getTimeBetweenDates","startDate":"x","endDate":"y","options":{"isoString":true}}`, map[string]any{"outputField": "timeDifference", "isoString": true, "includeInputFields": false}, ""},
		"input fields kept":    {2, `{"operation":"extractDate","date":"x","options":{"includeInputFields":true}}`, map[string]any{"includeInputFields": true}, ""},
		"version 1 keeps them": {1, `{"value":"x"}`, map[string]any{"includeInputFields": nil}, ""},
		"version 1, no format": {1, `{"value":"x","custom":true}`, map[string]any{"format": "yyyy-MM-dd'T'HH:mm:ssZZ"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture("n8n-nodes-base.dateTime", test.version, test.parameters))
			imported := nodeByName(result.Document, "Legacy")
			for key, want := range test.want {
				if got := imported.Parameters[key]; !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
			field := ""
			for _, issue := range blockingFor(result, "Legacy") {
				field += issue.Field
			}
			if field != test.blocking {
				t.Errorf("blocked on %q, want %q", field, test.blocking)
			}
		})
	}
}

// n8n's node works in the workflow's zone unless it names one, but for a text or
// a number it formats, and this one in UTC, so the start of today was
// yesterday's until seven in Jakarta.
func TestADateTimeImportWorksInTheWorkflowsZone(t *testing.T) {
	t.Parallel()
	const computed = "{{ $now.zoneName }}"
	for name, test := range map[string]struct {
		settings, parameters string
		version              float64
		want                 string
	}{
		"today":                     {`{"timezone":"Asia/Jakarta"}`, `{"includeTime":false}`, 2, "Asia/Jakarta"},
		"now, a zone of its own":    {`{"timezone":"Asia/Jakarta"}`, `{"options":{"timezone":"Europe/Berlin"}}`, 2, "Europe/Berlin"},
		"a format of now":           {`{"timezone":"Asia/Jakarta"}`, `{"operation":"formatDate","date":"={{ $now }}"}`, 2, "Asia/Jakarta"},
		"a format, the switch on":   {`{"timezone":"Asia/Jakarta"}`, `{"operation":"formatDate","date":"x","options":{"timezone":true}}`, 2, "Asia/Jakarta"},
		"a part":                    {`{"timezone":"Asia/Jakarta"}`, `{"operation":"extractDate","date":"x"}`, 2, "Asia/Jakarta"},
		"version 1":                 {`{"timezone":"Asia/Jakarta"}`, `{"value":"x"}`, 1, "Asia/Jakarta"},
		"version 1, no zone":        {`{}`, `{"value":"={{ $json.at }}"}`, 1, computed},
		"version 1, to the same":    {`{"timezone":"Asia/Jakarta"}`, `{"value":"x","options":{"toTimezone":"Asia/Jakarta"}}`, 1, "Asia/Jakarta"},
		"no zone":                   {`{}`, `{"includeTime":false}`, 2, computed},
		"the instance's zone":       {`{"timezone":"DEFAULT"}`, `{"operation":"formatDate","date":"={{ $today }}"}`, 2, computed},
		"the instance's, by switch": {`{}`, `{"operation":"formatDate","date":"x","options":{"timezone":true}}`, 2, computed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := strings.Replace(legacyNodeFixture("n8n-nodes-base.dateTime", test.version, test.parameters), `"nodes"`, `"settings":`+test.settings+`,"nodes"`, 1)
			result := importFixture(t, fixture)
			got := nodeByName(result.Document, "Legacy").Parameters["timezone"]
			if marker, isMarker := got.(map[string]any); isMarker {
				got = marker["value"]
			}
			if got != test.want {
				t.Errorf("timezone = %#v, want %q", got, test.want)
			}
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && issue.Severity == n8n.SeverityLossy {
					t.Errorf("reported %+v, want nothing", issue)
				}
			}
			exported, err := n8n.Export(result.Document, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			written := exportedNode(t, exported.Document, "Legacy").Parameters
			var options any
			if name == "now, a zone of its own" {
				options = map[string]any{"timezone": "Europe/Berlin"}
			} else if written["operation"] == "formatDate" {
				options = map[string]any{"timezone": true}
			}
			if !reflect.DeepEqual(withoutInputFields(written, test.version == 1), options) || len(exported.Lossy) > 0 {
				t.Errorf("exported options %#v with %+v, want %#v and no line", written["options"], exported.Lossy, options)
			}
		})
	}
}

// Format a Date writes a text or a number in UTC, or in the offset the text
// names, unless Use Workflow Timezone is on. A DateTime keeps the workflow's.
func TestAFormattedDatesZoneIsN8ns(t *testing.T) {
	t.Parallel()
	const jakarta, offset, computed = "Asia/Jakarta", "n8n keeps the offset of a date that has one", "comes from an expression"
	for name, test := range map[string]struct {
		date, rest, zone, says string
	}{
		"a text":                      {`2026-03-01T20:00:00Z`, ``, "UTC", ""},
		"a text without an offset":    {`2026-03-01 20:00:00`, ``, "UTC", ""},
		"a text with an offset":       {`2026-03-01T20:00:00+07:00`, ``, "UTC", offset},
		"an item's":                   {`={{ $json.at }}`, ``, "UTC", offset},
		"an item's, the switch off":   {`={{ $json.at }}`, `,"options":{"timezone":false}`, "UTC", offset},
		"an item's, the switch on":    {`={{ $json.at }}`, `,"options":{"timezone":true}`, jakarta, ""},
		"an item's, on by expression": {`={{ $json.at }}`, `,"options":{"timezone":"={{ true }}"}`, jakarta, ""},
		"an item's, computed":         {`={{ $json.at }}`, `,"options":{"timezone":"={{ $json.local }}"}`, "UTC", computed},
		"an item's, a zone's name":    {`={{ $json.at }}`, `,"options":{"timezone":"Europe/Berlin"}`, "Europe/Berlin", ""},
		"an item's, as Unix":          {`={{ $json.at }}`, `,"format":"X"`, "UTC", ""},
		"an item's, a format of its":  {`={{ $json.at }}`, `,"format":"custom","customFormat":"={{ $json.f }}"`, "UTC", offset},
		"now":                         {`={{ $now }}`, ``, jakarta, ""},
		"now, computed":               {`={{ $now }}`, `,"options":{"timezone":"={{ $json.local }}"}`, jakarta, ""},
		"today, moved":                {`={{$today.minus({ days: 1 }).startOf('month')}}`, ``, jakarta, ""},
		"now, as text":                {`={{ $now.plus(1, 'day').toISO() }}`, ``, jakarta, ""},
		"a DateTime":                  {`={{ DateTime.fromISO($json["at) "]).endOf("week") }}`, ``, jakarta, ""},
		"now, in another zone":        {`={{ $now.setZone('Europe/Berlin') }}`, ``, "UTC", offset},
		"a DateTime in another zone":  {`={{ DateTime.fromISO($json.at, { setZone: true }) }}`, ``, "UTC", offset},
		"a DateTime in UTC":           {`={{ DateTime.utc() }}`, ``, "UTC", offset},
		"now, or an item's":           {`={{ $now ?? $json.at }}`, ``, "UTC", offset},
		"now, as another text":        {`={{ $now.toFormat('yyyy-MM-dd') }}`, ``, "UTC", offset},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			date, _ := json.Marshal(test.date)
			fixture := strings.Replace(legacyNodeFixture("n8n-nodes-base.dateTime", 2, `{"operation":"formatDate","date":`+string(date)+test.rest+`}`),
				`"nodes"`, `"settings":{"timezone":"`+jakarta+`"},"nodes"`, 1)
			result := importFixture(t, fixture)
			if got := nodeByName(result.Document, "Legacy").Parameters["timezone"]; got != test.zone {
				t.Errorf("timezone = %#v, want %q", got, test.zone)
			}
			said := ""
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && issue.Field == "options.timezone" {
					said += string(issue.Severity) + issue.Reason
				}
			}
			if (test.says == "") != (said == "") || !strings.Contains(said, test.says) || said != "" && !strings.HasPrefix(said, string(n8n.SeverityLossy)) {
				t.Errorf("the report says %q, want %q", said, test.says)
			}
		})
	}
}

// n8n's node names a zone for the current date alone, and what a node here
// leaves unsaid is its own default and not n8n's.
func TestADateTimeExportSaysItsDefaultsAndItsZone(t *testing.T) {
	t.Parallel()
	now := map[string]any{"mode": "expression", "value": "{{ $now }}"}
	for name, test := range map[string]struct {
		parameters map[string]any
		settings   map[string]any
		want       map[string]any
		reported   bool
	}{
		"now":          {map[string]any{}, nil, map[string]any{"options": map[string]any{"timezone": "UTC"}}, false},
		"a part":       {map[string]any{"operation": "extractDate"}, nil, map[string]any{"part": "year"}, true},
		"an amount":    {map[string]any{"operation": "addToDate"}, nil, map[string]any{"duration": 0.0, "timeUnit": "days"}, true},
		"a format":     {map[string]any{"operation": "formatDate"}, nil, map[string]any{"format": "custom", "customFormat": "yyyy-MM-dd'T'HH:mm:ssZZ", "options": nil}, false},
		"a UTC format": {map[string]any{"operation": "formatDate", "timezone": "UTC"}, map[string]any{"timezone": "Asia/Jakarta"}, map[string]any{"options": nil}, false},
		"all in UTC":   {map[string]any{"operation": "formatDate", "timezone": "UTC"}, map[string]any{"timezone": "UTC"}, map[string]any{"options": nil}, false},
		// n8n keeps a DateTime in the workflow's zone, so UTC has to be said.
		"now in UTC":     {map[string]any{"operation": "formatDate", "date": now, "timezone": "UTC"}, map[string]any{"timezone": "Asia/Jakarta"}, map[string]any{"options": nil}, true},
		"now, all UTC":   {map[string]any{"operation": "formatDate", "date": now, "timezone": "UTC"}, map[string]any{"timezone": "UTC"}, map[string]any{"options": map[string]any{"timezone": true}}, false},
		"another zone":   {map[string]any{"operation": "formatDate", "timezone": "Asia/Jakarta"}, map[string]any{"timezone": "Europe/Berlin"}, map[string]any{"options": map[string]any{"timezone": true}}, true},
		"the workflow's": {map[string]any{"operation": "formatDate", "timezone": "Asia/Jakarta"}, map[string]any{"timezone": "Asia/Jakarta"}, map[string]any{"options": map[string]any{"timezone": true}}, false},
		"another part":   {map[string]any{"operation": "extractDate", "timezone": "Asia/Jakarta"}, map[string]any{"timezone": "Europe/Berlin"}, map[string]any{"options": nil}, true},
		"UTC, unsaid":    {map[string]any{"operation": "roundDate"}, map[string]any{"timezone": "UTC"}, map[string]any{"options": nil, "toNearest": "day"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			node := workflow.Node{ID: "a", Name: "Stamp", Type: "kilasflow.dateTime", TypeVersion: workflow.V(1), Parameters: test.parameters}
			exported, err := n8n.Export(workflow.Document{SchemaVersion: 1, Name: "x", Nodes: []workflow.Node{node}, Settings: test.settings}, registry(t))
			if err != nil {
				t.Fatal(err)
			}
			got := exportedNode(t, exported.Document, "Stamp").Parameters
			got["options"] = withoutInputFields(got, true)
			for key, want := range test.want {
				if !reflect.DeepEqual(got[key], want) {
					t.Errorf("%s = %#v, want %#v", key, got[key], want)
				}
			}
			reported := len(exported.Lossy) == 1 && exported.Lossy[0].Field == "timezone"
			if reported != test.reported || !reported && len(exported.Lossy) > 0 {
				t.Errorf("reported %+v, want the zone: %v", exported.Lossy, test.reported)
			}
		})
	}
}

// withoutInputFields is an exported step's options, where the setting that keeps the
// item's own fields is set only if this node keeps them.
func withoutInputFields(parameters map[string]any, kept bool) any {
	options, _ := parameters["options"].(map[string]any)
	if options["includeInputFields"] != (map[bool]any{true: true}[kept]) {
		return "includeInputFields is wrong"
	}
	delete(options, "includeInputFields")
	if len(options) == 0 {
		return nil
	}
	return options
}
