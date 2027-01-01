package nodes_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Airtable node against an in-memory Airtable (airtable_fake_test.go)
// that checks the token, the method, the path, the query and the body of
// every call, and enforces Airtable's limits.

func airtableLocator(mode, value string) map[string]any {
	return map[string]any{"__rl": true, "mode": mode, "value": value}
}

// airtableParameters is a node's parameters on the fake's base and table.
func airtableParameters(operation string, extra map[string]any) map[string]any {
	parameters := map[string]any{
		"authentication": "airtableTokenApi", "resource": "record", "operation": operation,
		"base":  airtableLocator("id", fakeAirtableBase),
		"table": airtableLocator("id", fakeAirtableTable),
	}
	for key, value := range extra {
		parameters[key] = value
	}
	return parameters
}

func airtableIR(parameters map[string]any) workflow.IRNode {
	return chatIR(nodes.AirtableNodeType, nodes.AirtableCredentialType, parameters)
}

func airtableAutoColumns(matching ...string) map[string]any {
	if matching == nil {
		matching = []string{}
	}
	return map[string]any{"mappingMode": "autoMapInputData", "value": map[string]any{}, "matchingColumns": toAny(matching), "schema": []any{}}
}

func toAny(values []string) []any {
	out := make([]any, len(values))
	for index, value := range values {
		out[index] = value
	}
	return out
}

// itemsOf builds input items, each paired with its own index.
func itemsOf(fields ...map[string]any) workflow.NodeInput {
	items := make([]workflow.Item, len(fields))
	for index, entry := range fields {
		items[index] = workflow.Item{JSON: entry, Paired: &workflow.PairedItem{ItemIndex: index}}
	}
	return workflow.NodeInput{"main": items}
}

type airtableHarness struct {
	fake     *fakeAirtable
	executor *nodes.AirtableExecutor
	waits    *nodes.AirtableWaits
}

func newAirtableHarness(t *testing.T) *airtableHarness {
	t.Helper()
	fake := newFakeAirtable(t)
	executor, waits := nodes.NewAirtableExecutorAt(fake.policy(t), fake.server.URL+"/v0")
	return &airtableHarness{fake: fake, executor: executor, waits: waits}
}

func (harness *airtableHarness) run(parameters map[string]any, input workflow.NodeInput, tolerate bool) (workflow.NodeOutput, error) {
	return harness.executor.Execute(context.Background(), airtableIR(parameters), input, engine.Request{
		Credentials: harness.fake.credentials(), TolerateItemFailures: tolerate,
	})
}

// checkCalls asserts every call carried the token and addressed the table.
func checkCalls(t *testing.T, calls []airtableCall, tablePath string) {
	t.Helper()
	for _, call := range calls {
		if call.Authorization != "Bearer "+fakeAirtableToken {
			t.Errorf("%s %s carried Authorization %q, want the token as a bearer token", call.Method, call.Path, call.Authorization)
		}
		if !strings.HasPrefix(call.Path, "/v0/"+fakeAirtableBase+"/"+tablePath) {
			t.Errorf("%s %s, want the base and the table %s", call.Method, call.Path, tablePath)
		}
	}
}

func TestAirtableLeavesOutAFieldInsideAnother(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	item := map[string]any{"Name": "Sari", "No. HP": "0812", "address": map[string]any{"city": "Solo", "zip": "57111"}}
	if _, err := harness.run(airtableParameters("create", map[string]any{
		"columns": airtableAutoColumns(),
		"options": map[string]any{"ignoreFields": "No. HP, address.city, address.street.name, gone"},
	}), itemsOf(item), false); err != nil {
		t.Fatal(err)
	}
	sent := fieldsOf(harness.fake.received()[0].records()[0])
	if want := map[string]any{"Name": "Sari", "address": map[string]any{"zip": "57111"}}; !reflect.DeepEqual(sent, want) {
		t.Errorf("sent %v, want %v", sent, want)
	}
	if city := mapOf(item["address"])["city"]; city != "Solo" {
		t.Errorf("the item's own city = %v, want it kept", city)
	}
}

func TestAirtableCreateSendsTenRecordsARequestInItemOrder(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	fields := make([]map[string]any, 23)
	for index := range fields {
		fields[index] = map[string]any{"Name": fmt.Sprintf("n%02d", index), "Age": float64(index), "skip": "x"}
	}
	output, err := harness.run(airtableParameters("create", map[string]any{
		"columns": airtableAutoColumns(),
		"options": map[string]any{"typecast": true, "ignoreFields": "skip, other"},
	}), itemsOf(fields...), false)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := harness.fake.received()
	checkCalls(t, calls, fakeAirtableTable)
	sizes := []int{}
	for _, call := range calls {
		if call.Method != http.MethodPost || call.Path != "/v0/"+fakeAirtableBase+"/"+fakeAirtableTable {
			t.Errorf("called %s %s, want POST on the table", call.Method, call.Path)
		}
		if call.Body["typecast"] != true {
			t.Errorf("typecast = %#v, want true", call.Body["typecast"])
		}
		sizes = append(sizes, len(call.records()))
		for _, record := range call.records() {
			if names := fieldNames(fieldsOf(record)); !reflect.DeepEqual(names, []string{"Age", "Name"}) {
				t.Errorf("a record sent %v, want Age and Name without the ignored field", names)
			}
		}
	}
	if !reflect.DeepEqual(sizes, []int{10, 10, 3}) {
		t.Fatalf("requests carried %v records, want 10, 10 and 3", sizes)
	}
	if len(output[0]) != 23 {
		t.Fatalf("produced %d items, want 23", len(output[0]))
	}
	for index, item := range output[0] {
		record := item.JSON
		if mapOf(record["fields"])["Name"] != fmt.Sprintf("n%02d", index) {
			t.Fatalf("item %d is %#v, want the record created for input item %d, nested under fields", index, record, index)
		}
		if id, _ := record["id"].(string); !strings.HasPrefix(id, "rec") || record["createdTime"] == nil {
			t.Errorf("item %d is %#v, want the record's id and createdTime", index, record)
		}
		if item.Paired == nil || item.Paired.ItemIndex != index {
			t.Errorf("item %d is paired with %#v, want input item %d", index, item.Paired, index)
		}
	}
}

func TestAirtableCreateMapsColumnsByHandWithExpressionsAndTypes(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	_, err := harness.run(airtableParameters("create", map[string]any{
		"columns": map[string]any{
			"mappingMode": "defineBelow",
			"value": map[string]any{
				"Name": "={{ $json.first }} {{ $json.last }}", "Age": "42", "Active": "true",
				"Tags": `["a","b"]`, "Notes": "007", "Total": "={{ $json.total }}", "Formula": "x",
				"Missing": "={{ $json.nothing }}", "Cleared": "",
			},
			"matchingColumns": []any{},
			"schema": []any{
				map[string]any{"id": "Name", "displayName": "Name", "type": "string"},
				map[string]any{"id": "Age", "displayName": "Age", "type": "number"},
				map[string]any{"id": "Active", "displayName": "Active", "type": "boolean"},
				map[string]any{"id": "Tags", "displayName": "Tags", "type": "array"},
				map[string]any{"id": "Notes", "displayName": "Notes", "type": "string"},
				map[string]any{"id": "Total", "displayName": "Total", "type": "number"},
				map[string]any{"id": "Formula", "displayName": "Formula", "type": "string", "readOnly": true},
				map[string]any{"id": "Missing", "displayName": "Missing", "type": "string"},
				map[string]any{"id": "Cleared", "displayName": "Cleared", "type": "number"},
			},
		},
	}), itemsOf(map[string]any{"first": "Ada", "last": "Lovelace", "total": 12.5}), false)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := harness.fake.received()
	if len(calls) != 1 {
		t.Fatalf("received %d calls, want 1", len(calls))
	}
	if _, present := calls[0].Body["typecast"]; present {
		t.Errorf("typecast was sent without being set: %#v", calls[0].Body)
	}
	want := map[string]any{"Name": "Ada Lovelace", "Age": float64(42), "Active": true, "Tags": []any{"a", "b"}, "Notes": "007", "Total": 12.5, "Cleared": nil}
	if got := fieldsOf(calls[0].records()[0]); !reflect.DeepEqual(got, want) {
		t.Errorf("fields = %#v, want %#v (a read-only column is never written, an unresolved one is left out, an empty number clears)", got, want)
	}
}

// A phone number that arrived as a number, a linked record's ID and a file's
// address are what people map, and without typecast Airtable refuses each in
// that form. What it takes stays as it is: the types are from when the node was
// set up, and the column may have changed since.
func TestAirtableSendsARefusedValueInTheFormOfItsColumn(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	schema, value := []any{}, map[string]any{}
	for name, kind := range map[string]string{"Text phone": "string", "List company": "array", "List files": "array", "List tags": "array", "Changed": "string"} {
		schema = append(schema, map[string]any{"id": name, "type": kind})
		value[name] = "={{ $json['" + name + "'] }}"
	}
	columns := map[string]any{"mappingMode": "defineBelow", "value": value, "matchingColumns": []any{}, "schema": schema}
	row := map[string]any{"Text phone": 628123456789.0, "List company": "recAAAAAAAAAAAAAA, recBBBBBBBBBBBBBB", "List files": "https://x.test/a.pdf", "List tags": "red", "Changed": "5"}
	bad := map[string]any{"Text phone": "1", "List company": "recAAAAAAAAAAAAAA", "List files": "https://x.test/b.pdf", "List tags": "BAD", "Changed": "BAD"}
	output, err := harness.run(airtableParameters("create", map[string]any{"columns": columns}), itemsOf(row, bad), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) || outcomes[0].Err != nil || outcomes[1].Err == nil || !strings.Contains(outcomes[1].Err.Error(), "Changed") {
		t.Fatalf("Execute() = %v, %v, want the first item written and the second refused for its own value", output, err)
	}
	want := map[string]any{
		"Text phone": "628123456789", "List company": []any{"recAAAAAAAAAAAAAA", "recBBBBBBBBBBBBBB"},
		"List files": []any{map[string]any{"url": "https://x.test/a.pdf"}}, "List tags": []any{"red"}, "Changed": "5",
	}
	if got := outcomes[0].Items[0].JSON["fields"]; !reflect.DeepEqual(got, want) {
		t.Errorf("fields = %#v, want %#v", got, want)
	}

	if _, err := harness.run(airtableParameters("create", map[string]any{"columns": map[string]any{
		"mappingMode": "defineBelow", "value": map[string]any{"Changed": "={{ 5 }}"}, "matchingColumns": []any{}, "schema": schema,
	}}), itemsOf(row), false); err != nil {
		t.Fatal(err)
	}
	calls := harness.fake.received()
	if got := fieldsOf(calls[len(calls)-1].records()[0]); got["Changed"] != 5.0 {
		t.Errorf("fields = %#v, want the number that the column takes", got)
	}
}

func TestAirtableSearchFollowsTheOffsetAcrossPages(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	rows := make([]map[string]any, 250)
	for index := range rows {
		rows[index] = map[string]any{"Name": fmt.Sprintf("n%03d", index), "Status": "open"}
	}
	harness.fake.add(harness.fake.table(), rows...)
	output, err := harness.run(airtableParameters("search", map[string]any{
		"filterByFormula": "={Status}='{{ $json.status }}'",
		"returnAll":       true,
		"sort":            map[string]any{"property": []any{map[string]any{"field": "Name", "direction": "desc"}}},
		"options": map[string]any{
			"fields": []any{"Name", "Status"},
			"view":   airtableLocator("url", "https://airtable.com/"+fakeAirtableBase+"/"+fakeAirtableTable+"/viwTESTVIEW000001?blocks=hide"),
		},
	}), itemsOf(map[string]any{"status": "open"}), false)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := harness.fake.received()
	checkCalls(t, calls, fakeAirtableTable)
	if len(calls) != 3 {
		t.Fatalf("received %d calls, want three pages", len(calls))
	}
	for index, call := range calls {
		query := call.Query
		if call.Method != http.MethodGet || query.Get("filterByFormula") != "{Status}='open'" || query.Get("pageSize") != "100" ||
			query.Get("sort[0][field]") != "Name" || query.Get("sort[0][direction]") != "desc" ||
			query.Get("view") != "viwTESTVIEW000001" || !reflect.DeepEqual(query["fields[]"], []string{"Name", "Status"}) {
			t.Errorf("page %d query = %v", index, query)
		}
		if query.Has("maxRecords") {
			t.Errorf("page %d asked for maxRecords under Return all", index)
		}
	}
	if calls[0].Query.Has("offset") || calls[1].Query.Get("offset") != "itr/100" || calls[2].Query.Get("offset") != "itr/200" {
		t.Errorf("offsets = %q, %q, %q, want none and then each page's offset",
			calls[0].Query.Get("offset"), calls[1].Query.Get("offset"), calls[2].Query.Get("offset"))
	}
	if len(output[0]) != 250 {
		t.Fatalf("produced %d records, want 250", len(output[0]))
	}
	last := output[0][249].JSON
	if mapOf(last["fields"])["Name"] != "n249" || last["Name"] != nil {
		t.Errorf("the last record is %#v, want it nested under fields", last)
	}
}

func TestAirtableSearchLimitStopsMidPage(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		limit  float64
		pages  []string
		ignore bool
	}{
		{limit: 150, pages: []string{"100", "100"}},
		{limit: 30, pages: []string{"30"}},
		// Should Airtable answer more than maxRecords, the node still stops.
		{limit: 150, pages: []string{"100", "100"}, ignore: true},
	} {
		harness := newAirtableHarness(t)
		harness.fake.ignoreMaxRecords = test.ignore
		rows := make([]map[string]any, 250)
		for index := range rows {
			rows[index] = map[string]any{"Name": fmt.Sprintf("n%03d", index)}
		}
		harness.fake.add(harness.fake.table(), rows...)
		output, err := harness.run(airtableParameters("search", map[string]any{
			"returnAll": false, "limit": test.limit,
		}), itemsOf(map[string]any{}), false)
		if err != nil {
			t.Fatalf("Execute(limit %v) error = %v", test.limit, err)
		}
		if len(output[0]) != int(test.limit) {
			t.Errorf("limit %v produced %d records", test.limit, len(output[0]))
		}
		calls := harness.fake.received()
		pages := []string{}
		for _, call := range calls {
			pages = append(pages, call.Query.Get("pageSize"))
			if call.Query.Get("maxRecords") != fmt.Sprint(test.limit) {
				t.Errorf("limit %v sent maxRecords %q", test.limit, call.Query.Get("maxRecords"))
			}
		}
		if !reflect.DeepEqual(pages, test.pages) {
			t.Errorf("limit %v read pages of %v, want %v", test.limit, pages, test.pages)
		}
	}
}

func TestAirtableSearchRunsOncePerItemAndCanFlattenTheFields(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	harness.fake.add(harness.fake.table(),
		map[string]any{"Name": "Ada", "Team": "red"},
		map[string]any{"Name": "Bea", "Team": "blue"},
		map[string]any{"Name": "Cy", "Team": "red", "id": "own id"},
	)
	output, err := harness.run(airtableParameters("search", map[string]any{
		"filterByFormula": "={Team}='{{ $json.team }}'", "outputLayout": "flattened",
	}), itemsOf(map[string]any{"team": "red"}, map[string]any{"team": "blue"}), false)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := harness.fake.received(); len(calls) != 2 {
		t.Fatalf("received %d calls, want one search per item", len(calls))
	}
	got := []string{}
	for _, item := range output[0] {
		got = append(got, fmt.Sprintf("%v:%v:%d", item.JSON["Name"], item.JSON["fields"], item.Paired.ItemIndex))
	}
	want := []string{"Ada:<nil>:0", "Cy:<nil>:0", "Bea:<nil>:1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("records = %v, want %v: the fields beside id, each paired with the item that searched", got, want)
	}
	// A field named id replaces the record's own, as n8n's flattened output did.
	if output[0][1].JSON["id"] != "own id" {
		t.Errorf("Cy's id = %v, want the field's value", output[0][1].JSON["id"])
	}
}

func TestAirtableGetReadsARecordAndRefusesAMalformedID(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(), map[string]any{"Name": "Ada"})
	output, err := harness.run(airtableParameters("get", map[string]any{"id": "={{ $json.record }}"}),
		itemsOf(map[string]any{"record": ids[0]}, map[string]any{"record": "row-7"}, map[string]any{"record": "rec00000000000999"}), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) || len(outcomes) != 3 {
		t.Fatalf("Execute() = %v, %v, want each item's outcome", output, err)
	}
	if outcomes[0].Err != nil || mapOf(outcomes[0].Items[0].JSON["fields"])["Name"] != "Ada" {
		t.Errorf("item 0 = %#v, want the record", outcomes[0])
	}
	if outcomes[1].Err == nil || !strings.Contains(outcomes[1].Err.Error(), `"row-7" is not a record ID`) {
		t.Errorf("item 1 error = %v, want the malformed ID named", outcomes[1].Err)
	}
	if outcomes[2].Err == nil || !strings.Contains(outcomes[2].Err.Error(), "Airtable answered 404 NOT_FOUND to get record rec00000000000999") {
		t.Errorf("item 2 error = %v, want Airtable's 404 named", outcomes[2].Err)
	}
	// The malformed ID was never sent.
	if calls := harness.fake.received(); len(calls) != 2 || calls[0].Path != "/v0/"+fakeAirtableBase+"/"+fakeAirtableTable+"/"+ids[0] {
		t.Errorf("calls = %#v, want two gets by record ID", calls)
	}
}

func TestAirtableDeleteSendsTenIDsARequest(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	rows := make([]map[string]any, 12)
	input := make([]map[string]any, 12)
	for index := range rows {
		rows[index] = map[string]any{"Name": fmt.Sprint(index)}
	}
	ids := harness.fake.add(harness.fake.table(), rows...)
	for index, id := range ids {
		input[index] = map[string]any{"rid": id}
	}
	output, err := harness.run(airtableParameters("deleteRecord", map[string]any{"id": "={{ $json.rid }}"}), itemsOf(input...), false)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := harness.fake.received()
	if len(calls) != 2 || calls[0].Method != http.MethodDelete || len(calls[0].Query["records[]"]) != 10 || len(calls[1].Query["records[]"]) != 2 {
		t.Fatalf("calls = %#v, want two deletes of 10 and 2 IDs", calls)
	}
	if len(output[0]) != 12 || output[0][11].JSON["id"] != ids[11] || output[0][11].JSON["deleted"] != true {
		t.Errorf("output = %#v, want {id, deleted} for each record in order", output[0])
	}
	if len(harness.fake.table().records) != 0 {
		t.Errorf("%d records are left, want none", len(harness.fake.table().records))
	}
}

func TestAirtableUpdateByIDAndByAnotherColumn(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(),
		map[string]any{"Email": "a@example.com", "Score": 1.0},
		map[string]any{"Email": "b@example.com", "Score": 2.0},
		map[string]any{"Email": "b@example.com", "Score": 3.0},
	)

	// By ID, automatically mapped: the item's id addresses the record and is
	// not a field.
	if _, err := harness.run(airtableParameters("update", map[string]any{"columns": airtableAutoColumns("id")}),
		itemsOf(map[string]any{"id": ids[0], "Score": 10.0}), false); err != nil {
		t.Fatalf("update by ID: %v", err)
	}
	calls := harness.fake.received()
	if len(calls) != 1 || calls[0].Method != http.MethodPatch {
		t.Fatalf("calls = %#v, want one PATCH", calls)
	}
	if records := calls[0].records(); len(records) != 1 || records[0]["id"] != ids[0] || !reflect.DeepEqual(fieldsOf(records[0]), map[string]any{"Score": 10.0}) {
		t.Errorf("records = %#v, want the ID beside the fields", records)
	}

	// By Email, set by hand: the table is read once with only the matching
	// column, the matching column is not written, and Update All Matches
	// writes both records that match.
	columns := map[string]any{
		"mappingMode": "defineBelow", "matchingColumns": []any{"Email"},
		"value":  map[string]any{"Email": "={{ $json.email }}", "Score": "={{ $json.score }}"},
		"schema": []any{map[string]any{"id": "Email", "type": "string"}, map[string]any{"id": "Score", "type": "number"}},
	}
	output, err := harness.run(airtableParameters("update", map[string]any{
		"columns": columns, "options": map[string]any{"updateAllMatches": true},
	}), itemsOf(map[string]any{"email": "b@example.com", "score": 7.0}, map[string]any{"email": "nobody@example.com", "score": 1.0}), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) {
		t.Fatalf("Execute() = %v, %v, want the unmatched item to fail on its own", output, err)
	}
	if len(outcomes[0].Items) != 2 || outcomes[0].Err != nil {
		t.Errorf("item 0 = %#v, want both matching records", outcomes[0])
	}
	if outcomes[1].Err == nil || !strings.Contains(outcomes[1].Err.Error(), "no record matches Email = nobody@example.com") {
		t.Errorf("item 1 error = %v, want the unmatched value named", outcomes[1].Err)
	}
	calls = harness.fake.received()[1:]
	if len(calls) != 2 || calls[0].Method != http.MethodGet || !reflect.DeepEqual(calls[0].Query["fields[]"], []string{"Email"}) {
		t.Fatalf("calls = %#v, want one read of the Email column and one write", calls)
	}
	records := calls[1].records()
	if len(records) != 2 || records[0]["id"] != ids[1] || records[1]["id"] != ids[2] ||
		!reflect.DeepEqual(fieldsOf(records[0]), map[string]any{"Score": 7.0}) {
		t.Errorf("records = %#v, want the two matches updated without the matching column", records)
	}
}

func TestAirtableUpsertMergesOnColumnsAndByID(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(),
		map[string]any{"Email": "a@example.com", "Score": 1.0},
		map[string]any{"Email": "dup@example.com", "Score": 2.0},
		map[string]any{"Email": "dup@example.com", "Score": 3.0},
	)
	output, err := harness.run(airtableParameters("upsert", map[string]any{
		"columns": airtableAutoColumns("Email"), "options": map[string]any{"typecast": true},
	}), itemsOf(
		map[string]any{"Email": "a@example.com", "Score": 5.0},
		map[string]any{"Email": "new@example.com", "Score": 6.0},
		map[string]any{"Email": "dup@example.com", "Score": 9.0},
	), false)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := harness.fake.received()
	merge := mapOf(calls[0].Body["performUpsert"])
	if calls[0].Method != http.MethodPatch || !reflect.DeepEqual(merge["fieldsToMergeOn"], []any{"Email"}) || calls[0].Body["typecast"] != true {
		t.Errorf("first call = %#v, want a PATCH merging on Email with typecast", calls[0])
	}
	// The value that matches two records is refused; the node then matches it
	// itself and updates the first.
	last := calls[len(calls)-1]
	if records := last.records(); last.Method != http.MethodPatch || len(records) != 1 || records[0]["id"] != ids[1] {
		t.Errorf("last call = %#v, want the first duplicate updated by ID", last)
	}
	if len(output[0]) != 3 || mapOf(output[0][1].JSON["fields"])["Email"] != "new@example.com" || output[0][2].Paired.ItemIndex != 2 {
		t.Errorf("output = %#v, want one record per item in order", output[0])
	}
	if len(harness.fake.table().records) != 4 {
		t.Errorf("the table holds %d records, want one created", len(harness.fake.table().records))
	}

	// By ID: an ID Airtable has is updated, one it lacks and an empty one are
	// created.
	columns := map[string]any{
		"mappingMode": "defineBelow", "matchingColumns": []any{"id"},
		"value":  map[string]any{"id": "={{ $json.rid }}", "Email": "={{ $json.email }}"},
		"schema": []any{map[string]any{"id": "id", "type": "string", "readOnly": true}, map[string]any{"id": "Email", "type": "string"}},
	}
	output, err = harness.run(airtableParameters("upsert", map[string]any{"columns": columns}), itemsOf(
		map[string]any{"rid": ids[0], "email": "changed@example.com"},
		map[string]any{"rid": "rec00000000000999", "email": "gone@example.com"},
		map[string]any{"rid": "", "email": "fresh@example.com"},
	), false)
	if err != nil {
		t.Fatalf("Execute(by ID) error = %v", err)
	}
	if len(output[0]) != 3 {
		t.Fatalf("output = %#v, want three records", output[0])
	}
	if output[0][0].JSON["id"] != ids[0] || mapOf(output[0][0].JSON["fields"])["Email"] != "changed@example.com" {
		t.Errorf("item 0 = %#v, want the record updated", output[0][0].JSON)
	}
	for _, index := range []int{1, 2} {
		if id := output[0][index].JSON["id"]; id == ids[0] || id == "rec00000000000999" || output[0][index].Paired.ItemIndex != index {
			t.Errorf("item %d = %#v, want a new record paired with item %d", index, output[0][index], index)
		}
	}
	if len(harness.fake.table().records) != 6 {
		t.Errorf("the table holds %d records, want two more created", len(harness.fake.table().records))
	}
}

// One refused value fails its own item: the request is sent again one record
// at a time and the other items are written.
func TestAirtableAPartlyRefusedBatchFailsOnlyTheItemAtFault(t *testing.T) {
	t.Parallel()
	input := func() workflow.NodeInput {
		fields := make([]map[string]any, 12)
		for index := range fields {
			fields[index] = map[string]any{"Name": fmt.Sprint(index)}
		}
		fields[3]["Name"] = "BAD"
		return itemsOf(fields...)
	}
	parameters := airtableParameters("create", map[string]any{"columns": airtableAutoColumns()})

	harness := newAirtableHarness(t)
	_, err := harness.run(parameters, input(), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) || len(outcomes) != 12 {
		t.Fatalf("Execute() error = %v, want twelve outcomes", err)
	}
	for index, outcome := range outcomes {
		if index == 3 {
			if outcome.Err == nil || !strings.Contains(outcome.Err.Error(), "422 INVALID_VALUE_FOR_COLUMN") || !strings.Contains(outcome.Err.Error(), "item 4: ") {
				t.Errorf("item 3 error = %v, want Airtable's refusal for the fourth item", outcome.Err)
			}
			continue
		}
		if outcome.Err != nil || len(outcome.Items) != 1 || mapOf(outcome.Items[0].JSON["fields"])["Name"] != fmt.Sprint(index) {
			t.Errorf("item %d = %#v, want its own record", index, outcome)
		}
	}
	// The batch of ten, its ten records one at a time, then the last two.
	if calls := harness.fake.received(); len(calls) != 12 {
		t.Errorf("received %d calls, want 12", len(calls))
	}
	var errorFields interface{ ItemErrorFields() map[string]any }
	if !errors.As(outcomes[3].Err, &errorFields) || errorFields.ItemErrorFields()["httpCode"] != "422" {
		t.Errorf("item 3's error carries no httpCode 422")
	}

	// Without Continue on fail the node stops at the item at fault and sends
	// nothing after it.
	harness = newAirtableHarness(t)
	if _, err := harness.run(parameters, input(), false); err == nil || errors.As(err, &outcomes) {
		t.Fatalf("Execute() error = %v, want the first failure alone", err)
	}
	if calls := harness.fake.received(); len(calls) != 5 {
		t.Errorf("received %d calls, want the batch and the first four records", len(calls))
	}
	if records := len(harness.fake.table().records); records != 3 {
		t.Errorf("%d records were created, want the three before the item at fault", records)
	}
}

func TestAirtableWaitsOutARateLimit(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	harness.fake.add(harness.fake.table(), map[string]any{"Name": "Ada"})
	harness.fake.limited = 2
	harness.fake.retryAfter = "3"
	output, err := harness.run(airtableParameters("search", nil), itemsOf(map[string]any{}), false)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 1 || len(harness.fake.received()) != 3 {
		t.Errorf("output = %#v after %d calls, want the record after two refusals", output[0], len(harness.fake.received()))
	}
	if waits := harness.waits.All(); !reflect.DeepEqual(waits, []time.Duration{3 * time.Second, 3 * time.Second}) {
		t.Errorf("waits = %v, want Retry-After honoured twice", waits)
	}

	// Without Retry-After the waits grow, and their number is bounded.
	harness = newAirtableHarness(t)
	harness.fake.limited = 100
	_, err = harness.run(airtableParameters("search", nil), itemsOf(map[string]any{}), false)
	if err == nil || !strings.Contains(err.Error(), "429 RATE_LIMIT_REACHED") || !strings.Contains(err.Error(), "after 3 retries") {
		t.Fatalf("Execute() error = %v, want the rate limit named after three retries", err)
	}
	if calls := len(harness.fake.received()); calls != 4 {
		t.Errorf("received %d calls, want 4", calls)
	}
	if waits := harness.waits.All(); !reflect.DeepEqual(waits, []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second}) {
		t.Errorf("waits = %v, want 2s, 10s and 30s", waits)
	}
}

func TestAirtablePacesItsRequests(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(), map[string]any{"Name": "Ada"})
	if _, err := harness.run(airtableParameters("get", map[string]any{"id": ids[0]}),
		itemsOf(map[string]any{}, map[string]any{}, map[string]any{}), false); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if waits := harness.waits.All(); !reflect.DeepEqual(waits, []time.Duration{200 * time.Millisecond, 200 * time.Millisecond}) {
		t.Errorf("waits = %v, want 200ms before each request after the first", waits)
	}
}

func TestAirtableRefusesABadBaseOrTable(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	for _, test := range []struct {
		name       string
		base       any
		table      any
		want       string
		wantCalled bool
	}{
		{"not a base ID", airtableLocator("id", "Sales"), airtableLocator("id", "Contacts"), `the base "Sales" is not a base ID`, false},
		{"empty base", airtableLocator("id", ""), airtableLocator("id", "Contacts"), "the base is not set", false},
		{"table link without an ID", airtableLocator("id", fakeAirtableBase), airtableLocator("url", "https://airtable.com/"+fakeAirtableBase), "holds no table ID", false},
		{"a table above", airtableLocator("id", fakeAirtableBase), airtableLocator("id", ".."), `".." is not a table`, false},
		{"unknown table", airtableLocator("id", fakeAirtableBase), airtableLocator("id", "Nope"), "Airtable answered 404 TABLE_NOT_FOUND to search records: Could not find table Nope", true},
	} {
		before := len(harness.fake.received())
		parameters := airtableParameters("search", map[string]any{"base": test.base, "table": test.table})
		_, err := harness.run(parameters, itemsOf(map[string]any{}), false)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", test.name, err, test.want)
		}
		if called := len(harness.fake.received()) > before; called != test.wantCalled {
			t.Errorf("%s: called Airtable = %v, want %v", test.name, called, test.wantCalled)
		}
		// Under Continue on fail a base or table that cannot be read is one
		// error item for the node; a table Airtable does not have fails each
		// search, as each item searched it.
		_, err = harness.run(parameters, itemsOf(map[string]any{}, map[string]any{}), true)
		var batch *engine.BatchFailure
		var outcomes engine.ItemOutcomes
		if test.wantCalled {
			if !errors.As(err, &outcomes) || outcomes[0].Err == nil || outcomes[1].Err == nil {
				t.Errorf("%s: tolerated error = %#v, want each item failed", test.name, err)
			}
		} else if !errors.As(err, &batch) {
			t.Errorf("%s: tolerated error = %#v, want a BatchFailure", test.name, err)
		}
	}
}

func TestAirtableAddressesATableByNameAndByLink(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	harness.fake.tables = append(harness.fake.tables, &fakeTable{id: "tblSECONDTABLE001", name: "Q1 / Leads"})
	for _, table := range []map[string]any{
		airtableLocator("id", "Q1 / Leads"),
		airtableLocator("url", "https://airtable.com/"+fakeAirtableBase+"/tblSECONDTABLE001/viwTESTVIEW000001"),
		airtableLocator("list", "tblSECONDTABLE001"),
	} {
		if _, err := harness.run(airtableParameters("search", map[string]any{"table": table}), itemsOf(map[string]any{}), false); err != nil {
			t.Errorf("table %v: %v", table, err)
		}
	}
	calls := harness.fake.received()
	if calls[0].Path != "/v0/"+fakeAirtableBase+"/Q1%20%2F%20Leads" || calls[1].Path != "/v0/"+fakeAirtableBase+"/tblSECONDTABLE001" {
		t.Errorf("paths = %q, %q, want the name escaped and the link's table ID", calls[0].Path, calls[1].Path)
	}
}

// Every item went to the table that the first one names.
func TestAirtableWritesEachItemToTheTableItNames(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	harness.fake.tables = append(harness.fake.tables, &fakeTable{id: "tblSECONDTABLE001", name: "Leads"})
	output, err := harness.run(airtableParameters("create", map[string]any{
		"table":   airtableLocator("id", "={{ $json.table }}"),
		"columns": map[string]any{"mappingMode": "defineBelow", "value": map[string]any{"Name": "={{ $json.name }}"}, "matchingColumns": []any{}, "schema": []any{}},
	}), itemsOf(
		map[string]any{"table": fakeAirtableTable, "name": "a"},
		map[string]any{"table": "tblSECONDTABLE001", "name": "b"},
		map[string]any{"table": fakeAirtableTable, "name": "c"},
	), false)
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, table := range harness.fake.tables {
		for _, record := range table.records {
			got += fmt.Sprint(record.fields["Name"])
		}
		got += ";"
	}
	if got != "ac;b;" || len(output[0]) != 3 || mapOf(output[0][1].JSON["fields"])["Name"] != "b" || output[0][1].Paired.ItemIndex != 1 {
		t.Errorf("tables = %q, output = %v, want each record in its table and its item's place", got, output[0])
	}
	// A table that is not there fails its own item.
	_, err = harness.run(airtableParameters("deleteRecord", map[string]any{"table": airtableLocator("id", "={{ $json.table }}"), "id": "={{ $json.id }}"}),
		itemsOf(map[string]any{"table": "tblSECONDTABLE001", "id": output[0][1].JSON["id"]}, map[string]any{"table": "tblNOTTHERE000001", "id": output[0][0].JSON["id"]}), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) || outcomes[0].Err != nil || outcomes[1].Err == nil || !strings.Contains(outcomes[1].Err.Error(), "item 2: ") {
		t.Errorf("error = %v, want item 2 alone refused and named", err)
	}
}

func TestAirtableErrorsNeverCarryTheToken(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	credentials := chatCredentials{"cred": engine.Credential{
		Name: "Airtable", Type: "airtableTokenApi", Fields: map[string]string{"accessToken": "patWRONG.secret-value"},
		AllowedDomains: []string{httptestHost(harness.fake.server.URL)},
	}}
	_, err := harness.executor.Execute(context.Background(), airtableIR(airtableParameters("search", nil)), itemsOf(map[string]any{}),
		engine.Request{Credentials: credentials})
	if err == nil || !strings.Contains(err.Error(), "401 AUTHENTICATION_REQUIRED") {
		t.Fatalf("Execute() error = %v, want Airtable's refusal named", err)
	}
	if strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), fakeAirtableToken) {
		t.Errorf("the error %q carries the token", err)
	}
}

func TestAirtableDoesNothingForNoItems(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	for _, operation := range []string{"create", "search", "deleteRecord"} {
		output, err := harness.run(airtableParameters(operation, map[string]any{"columns": airtableAutoColumns()}), workflow.NodeInput{"main": nil}, false)
		if err != nil || len(output) != 1 || len(output[0]) != 0 {
			t.Errorf("%s: output = %#v, %v, want nothing", operation, output, err)
		}
	}
	if calls := harness.fake.received(); len(calls) != 0 {
		t.Errorf("received %d calls, want none", len(calls))
	}
}

func TestAirtableTokenStaysOnItsHost(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	// A credential scoped to Airtable's own host cannot be sent to the
	// stand-in, which is another host.
	credentials := chatCredentials{"cred": engine.Credential{
		Name: "Airtable", Type: "airtableTokenApi", Fields: map[string]string{"accessToken": fakeAirtableToken},
	}}
	_, err := harness.executor.Execute(context.Background(), airtableIR(airtableParameters("search", nil)), itemsOf(map[string]any{}),
		engine.Request{Credentials: credentials})
	if err == nil {
		t.Fatal("the token was sent to a host outside its scope")
	}
	if calls := harness.fake.received(); len(calls) != 0 {
		t.Errorf("received %d calls, want none", len(calls))
	}
}

func TestAirtableValidationExplainsWhatItRefuses(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	// Every version n8n published resolves to the one node.
	for _, version := range []workflow.TypeVersion{workflow.V(1), workflow.V(2), workflow.MustTypeVersion("2.1"), workflow.MustTypeVersion("2.2")} {
		if _, found := catalog.Resolve(nodes.AirtableNodeType, version); !found {
			t.Errorf("version %v does not resolve", version)
		}
	}
	definition, _ := catalog.Lookup(nodes.AirtableNodeType, workflow.V(1))
	valid := airtableParameters("update", map[string]any{"columns": airtableAutoColumns("id")})
	if err := definition.Validate(workflow.Node{Parameters: valid}); err != nil {
		t.Fatalf("Validate(valid) = %v", err)
	}
	for name, test := range map[string]struct {
		change map[string]any
		want   string
	}{
		"legacy API key":   {map[string]any{"authentication": "airtableApi"}, "Airtable retired API keys"},
		"OAuth2":           {map[string]any{"authentication": "airtableOAuth2Api"}, "personal access token"},
		"base resource":    {map[string]any{"resource": "base"}, "not on bases or table schemas"},
		"unknown":          {map[string]any{"operation": "append"}, `operation "append" is not supported`},
		"no base":          {map[string]any{"base": airtableLocator("list", "")}, "base is not set"},
		"no table":         {map[string]any{"table": airtableLocator("id", " ")}, "table is not set"},
		"no match column":  {map[string]any{"columns": airtableAutoColumns()}, "none is set"},
		"attachment files": {map[string]any{"options": map[string]any{"downloadFields": []any{"Photo"}}}, "does not download attachments"},
	} {
		parameters := map[string]any{}
		for key, value := range valid {
			parameters[key] = value
		}
		for key, value := range test.change {
			parameters[key] = value
		}
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: Validate() = %v, want %q", name, err, test.want)
		}
	}
}
