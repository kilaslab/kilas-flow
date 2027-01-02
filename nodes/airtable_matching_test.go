package nodes_test

import (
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

// Matching, Create or Update and the bounds on what one run sends and reads,
// against the fake Airtable.

// Update by id with another matching column: id is the key, and the other
// column is a value to write, as it is for Create or Update by id.
func TestAirtableUpdateByIDWritesTheOtherMatchingColumns(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(), map[string]any{"Email": "old@example.com", "Score": 1.0})
	output, err := harness.run(airtableParameters("update", map[string]any{"columns": airtableAutoColumns("id", "Email")}),
		itemsOf(map[string]any{"id": ids[0], "Email": "new@example.com", "Score": 5.0}), false)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := harness.fake.received()
	if len(calls) != 1 || calls[0].Method != http.MethodPatch {
		t.Fatalf("calls = %#v, want one PATCH and no read of the table", calls)
	}
	records := calls[0].records()
	if len(records) != 1 || records[0]["id"] != ids[0] ||
		!reflect.DeepEqual(fieldsOf(records[0]), map[string]any{"Email": "new@example.com", "Score": 5.0}) {
		t.Errorf("records = %#v, want the ID as the key and Email written beside Score", records)
	}
	if email := harness.fake.find(harness.fake.table(), ids[0]).fields["Email"]; email != "new@example.com" || len(output[0]) != 1 {
		t.Errorf("the record's Email is %v, want the new one", email)
	}
}

// A blank value to match on matches no record: with Update All Matches it
// must not write every row whose field is blank. The item fails as an item
// that matches nothing does, and says why.
func TestAirtableAnEmptyValueMatchesNoRecord(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(),
		map[string]any{"Email": "a@example.com", "Score": 1.0},
		map[string]any{"Score": 2.0},
		map[string]any{"Score": 3.0},
		map[string]any{"Email": "5", "Score": 4.0},
	)
	_, err := harness.run(airtableParameters("update", map[string]any{
		"columns": airtableAutoColumns("Email"), "options": map[string]any{"updateAllMatches": true},
	}), itemsOf(
		map[string]any{"Email": "", "Score": 9.0},
		map[string]any{"Email": nil, "Score": 9.0},
		map[string]any{"Email": []any{}, "Score": 9.0},
		map[string]any{"Email": "a@example.com", "Score": 7.0},
		// A number still matches the text of it.
		map[string]any{"Email": 5.0, "Score": 8.0},
	), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) {
		t.Fatalf("Execute() error = %v, want the blank items to fail on their own", err)
	}
	for index := 0; index < 3; index++ {
		if outcomes[index].Err == nil || !strings.Contains(outcomes[index].Err.Error(), `no record matches Email = "" (an empty value matches no record)`) {
			t.Errorf("item %d error = %v, want no match for the empty value, said so", index, outcomes[index].Err)
		}
	}
	if outcomes[3].Err != nil || len(outcomes[3].Items) != 1 || outcomes[4].Err != nil || len(outcomes[4].Items) != 1 {
		t.Errorf("items 3 and 4 = %#v, %#v, want each its one record", outcomes[3], outcomes[4])
	}
	writes := harness.fake.received()[1:]
	if len(writes) != 1 || len(writes[0].records()) != 2 {
		t.Fatalf("writes = %#v, want one PATCH of the two matched records", writes)
	}
	for position, id := range []string{ids[1], ids[2]} {
		if score := harness.fake.find(harness.fake.table(), id).fields["Score"]; score != float64(position+2) {
			t.Errorf("blank row %s has Score %v, want it untouched", id, score)
		}
	}
}

// Requests to one base are paced across runs, not only within one: a run that
// starts while the last one's pace has not passed waits for it. Another base
// keeps its own pace.
// Create or Update sent them to Airtable, which has one record without a value and merged
// every such item into it, and a batch with the same new value twice made two records.
func TestAirtableUpsertKeepsOneRecordForAValue(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	harness.fake.add(harness.fake.table(), map[string]any{"Score": 1.0})
	_, err := harness.run(airtableParameters("upsert", map[string]any{"columns": airtableAutoColumns("Email")}), itemsOf(
		map[string]any{"Email": "a@example.com", "Score": 2.0},
		map[string]any{"Email": "", "Score": 3.0},
		map[string]any{"Email": "a@example.com", "Score": 4.0},
	), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) || outcomes[0].Err != nil || outcomes[2].Err != nil ||
		outcomes[1].Err == nil || !strings.Contains(outcomes[1].Err.Error(), "item 2: the record is found by Email, and this item has no value for it") {
		t.Fatalf("Execute() error = %v, want the item without a value refused alone", err)
	}
	got := []any{}
	for _, record := range harness.fake.table().records {
		got = append(got, record.fields["Email"], record.fields["Score"])
	}
	if want := []any{nil, 1.0, "a@example.com", 4.0}; !reflect.DeepEqual(got, want) {
		t.Errorf("the table holds %v, want %v", got, want)
	}
}

func TestAirtablePacesRequestsToABaseAcrossRuns(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(), map[string]any{"Name": "Ada"})
	get := airtableParameters("get", map[string]any{"id": ids[0]})
	if _, err := harness.run(get, itemsOf(map[string]any{}, map[string]any{}), false); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if _, err := harness.run(get, itemsOf(map[string]any{}), false); err != nil {
		t.Fatalf("second run: %v", err)
	}
	want := []time.Duration{200 * time.Millisecond, 200 * time.Millisecond}
	if waits := harness.waits.All(); !reflect.DeepEqual(waits, want) {
		t.Errorf("waits = %v, want the second run's request paced after the first run's last", waits)
	}
	other := airtableParameters("get", map[string]any{"id": ids[0], "base": airtableLocator("id", "appOTHERBASE00001")})
	if _, err := harness.run(other, itemsOf(map[string]any{}), false); err == nil {
		t.Fatal("the fake has no other base, want its 404")
	}
	if waits := harness.waits.All(); !reflect.DeepEqual(waits, want) {
		t.Errorf("waits = %v, want no wait before the first request to another base", waits)
	}
}

// A request that is still rate limited after its retries ends the run's
// requests to the base: under Continue on fail the rest fail at once with the
// rate limit instead of each waiting it out again.
func TestAirtableStopsSendingAfterARateLimitItCouldNotWaitOut(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	harness.fake.limited = 1000
	fields := make([]map[string]any, 25)
	for index := range fields {
		fields[index] = map[string]any{"Name": fmt.Sprint(index)}
	}
	_, err := harness.run(airtableParameters("create", map[string]any{"columns": airtableAutoColumns()}), itemsOf(fields...), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) || len(outcomes) != 25 {
		t.Fatalf("Execute() error = %v, want an outcome per item", err)
	}
	if calls := len(harness.fake.received()); calls != 4 {
		t.Errorf("received %d calls, want the first batch and its three retries only", calls)
	}
	if waits := harness.waits.All(); !reflect.DeepEqual(waits, []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second}) {
		t.Errorf("waits = %v, want one round of 2s, 10s and 30s", waits)
	}
	for index, outcome := range outcomes {
		var errorFields interface{ ItemErrorFields() map[string]any }
		if outcome.Err == nil || !errors.As(outcome.Err, &errorFields) || errorFields.ItemErrorFields()["httpCode"] != "429" {
			t.Fatalf("item %d = %#v, want the rate limit with httpCode 429", index, outcome)
		}
		unsent := strings.Contains(outcome.Err.Error(), "create records was not sent")
		if unsent != (index >= 10) {
			t.Errorf("item %d error = %v, want the later batches marked as not sent", index, outcome.Err)
		}
	}
}

// Create or Update on a computed column (a formula here) cannot be Airtable's
// merge, since no write may carry the column: the node matches it itself,
// updates what matches and creates what does not, without the column.
func TestAirtableUpsertOnAComputedColumnMatchesItself(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(),
		map[string]any{"Key": "K1", "Name": "one"},
		map[string]any{"Key": "K2", "Name": "two"},
	)
	schema := []any{
		map[string]any{"id": "id", "type": "string", "readOnly": true},
		map[string]any{"id": "Key", "type": "string", "readOnly": true},
		map[string]any{"id": "Name", "type": "string"},
	}
	manual := map[string]any{
		"mappingMode": "defineBelow", "matchingColumns": []any{"Key"}, "schema": schema,
		"value": map[string]any{"Key": "={{ $json.key }}", "Name": "={{ $json.name }}"},
	}
	automatic := map[string]any{"mappingMode": "autoMapInputData", "matchingColumns": []any{"Key"}, "schema": schema, "value": map[string]any{}}
	for _, test := range []struct {
		name    string
		columns map[string]any
		items   workflow.NodeInput
	}{
		{"manual", manual, itemsOf(map[string]any{"key": "K1", "name": "uno"}, map[string]any{"key": "K9", "name": "nine"})},
		{"automatic", automatic, itemsOf(map[string]any{"Key": "K2", "Name": "dos"}, map[string]any{"Key": "K8", "Name": "eight"})},
	} {
		name := test.name
		before := len(harness.fake.received())
		output, err := harness.run(airtableParameters("upsert", map[string]any{"columns": test.columns}), test.items, false)
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", name, err)
		}
		if len(output[0]) != 2 || output[0][0].Paired.ItemIndex != 0 || output[0][1].Paired.ItemIndex != 1 {
			t.Errorf("%s: output = %#v, want one record per item", name, output[0])
		}
		for _, call := range harness.fake.received()[before:] {
			if call.Body["performUpsert"] != nil {
				t.Errorf("%s: sent Airtable's merge on a computed column: %#v", name, call.Body)
			}
			for _, record := range call.records() {
				if _, sent := fieldsOf(record)["Key"]; sent {
					t.Errorf("%s: wrote the computed column: %#v", name, record)
				}
			}
		}
	}
	if fields := harness.fake.find(harness.fake.table(), ids[0]).fields; fields["Name"] != "uno" {
		t.Errorf("K1 = %#v, want its Name updated", fields)
	}
	if fields := harness.fake.find(harness.fake.table(), ids[1]).fields; fields["Name"] != "dos" {
		t.Errorf("K2 = %#v, want its Name updated", fields)
	}
	records := harness.fake.table().records
	if len(records) != 4 || records[2].fields["Name"] != "nine" || records[3].fields["Name"] != "eight" {
		t.Errorf("table = %d records, want the two unmatched items created", len(records))
	}
}

// A 404 that is not about a record — here a table Airtable cannot find — fails
// the batch whole; sending its records one at a time would only repeat it.
func TestAirtableA404OnABatchFailsTheBatchWhole(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	fields := make([]map[string]any, 25)
	for index := range fields {
		fields[index] = map[string]any{"Name": fmt.Sprint(index)}
	}
	_, err := harness.run(airtableParameters("create", map[string]any{
		"columns": airtableAutoColumns(), "table": airtableLocator("id", "Nope"),
	}), itemsOf(fields...), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) {
		t.Fatalf("Execute() error = %v, want each item failed", err)
	}
	for index, outcome := range outcomes {
		if outcome.Err == nil || !strings.Contains(outcome.Err.Error(), "404 TABLE_NOT_FOUND") {
			t.Errorf("item %d error = %v, want the missing table", index, outcome.Err)
		}
	}
	if calls := len(harness.fake.received()); calls != 3 {
		t.Errorf("received %d calls, want one per batch of ten", calls)
	}

	// A 404 on records addressed by ID is about a record: the batch is split
	// so the others are deleted.
	harness = newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(), map[string]any{"Name": "a"}, map[string]any{"Name": "b"})
	_, err = harness.run(airtableParameters("deleteRecord", map[string]any{"id": "={{ $json.id }}"}),
		itemsOf(map[string]any{"id": ids[0]}, map[string]any{"id": "rec00000000000999"}, map[string]any{"id": ids[1]}), true)
	if !errors.As(err, &outcomes) || outcomes[0].Err != nil || outcomes[1].Err == nil || outcomes[2].Err != nil {
		t.Fatalf("Execute() = %v, want only the missing record's item failed", err)
	}
	if len(harness.fake.table().records) != 0 {
		t.Errorf("%d records are left, want both deleted", len(harness.fake.table().records))
	}
}

// Create or Update by id creates the record when the ID is missing or is not
// an ID at all, as n8n does when Airtable refuses it; a value Airtable refuses
// fails the item and creates nothing.
func TestAirtableUpsertByIDCreatesOnlyForAnIDItCannotUse(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(), map[string]any{"Email": "a@example.com"})
	columns := map[string]any{
		"mappingMode": "defineBelow", "matchingColumns": []any{"id"},
		"value":  map[string]any{"id": "={{ $json.rid }}", "Email": "={{ $json.email }}"},
		"schema": []any{map[string]any{"id": "id", "type": "string", "readOnly": true}, map[string]any{"id": "Email", "type": "string"}},
	}
	_, err := harness.run(airtableParameters("upsert", map[string]any{"columns": columns}), itemsOf(
		map[string]any{"rid": "not-a-record", "email": "fresh@example.com"},
		map[string]any{"rid": ids[0], "email": "BAD"},
	), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) {
		t.Fatalf("Execute() error = %v, want the refused value to fail its item", err)
	}
	if outcomes[0].Err != nil || len(outcomes[0].Items) != 1 || mapOf(outcomes[0].Items[0].JSON["fields"])["Email"] != "fresh@example.com" {
		t.Errorf("item 0 = %#v, want a new record", outcomes[0])
	}
	if outcomes[1].Err == nil || !strings.Contains(outcomes[1].Err.Error(), "422 INVALID_VALUE_FOR_COLUMN") {
		t.Errorf("item 1 error = %v, want Airtable's refusal", outcomes[1].Err)
	}
	records := harness.fake.table().records
	if len(records) != 2 || records[0].fields["Email"] != "a@example.com" {
		t.Errorf("table = %d records, want the one created for item 0 and the other untouched", len(records))
	}
	creates := 0
	for _, call := range harness.fake.received() {
		if call.Method == http.MethodPost {
			creates++
		}
		for _, record := range call.records() {
			if record["id"] == "not-a-record" {
				t.Errorf("sent the text that is not an ID: %#v", record)
			}
		}
	}
	if creates != 1 {
		t.Errorf("sent %d creates, want one: a refused value is no reason to create the record", creates)
	}
}

// Automatic mapping sends every key of the item, id among them, as n8n does,
// unless id is the matching column: a table may have a field named id.
func TestAirtableAutomaticMappingSendsAnItemsIDField(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	harness.fake.add(harness.fake.table(), map[string]any{"Email": "a@example.com", "Score": 1.0})
	if _, err := harness.run(airtableParameters("create", map[string]any{"columns": airtableAutoColumns()}),
		itemsOf(map[string]any{"id": "X-1", "Email": "b@example.com"}), false); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := harness.run(airtableParameters("update", map[string]any{"columns": airtableAutoColumns("Email")}),
		itemsOf(map[string]any{"id": "X-2", "Email": "a@example.com", "Score": 3.0}), false); err != nil {
		t.Fatalf("update: %v", err)
	}
	calls := harness.fake.received()
	if got := fieldsOf(calls[0].records()[0]); !reflect.DeepEqual(got, map[string]any{"id": "X-1", "Email": "b@example.com"}) {
		t.Errorf("create sent %#v, want the item's id as a field", got)
	}
	if got := fieldsOf(calls[len(calls)-1].records()[0]); !reflect.DeepEqual(got, map[string]any{"id": "X-2", "Score": 3.0}) {
		t.Errorf("update sent %#v, want the item's id as a field beside Score", got)
	}
}

// Matching columns given as an expression resolve per item, so the table is
// read with every column any item matches on, once.
func TestAirtableMatchingReadsEveryItemsColumns(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	ids := harness.fake.add(harness.fake.table(),
		map[string]any{"Email": "b@example.com", "Name": "Bea", "Score": 1.0},
		map[string]any{"Email": "z@example.com", "Name": "Zed", "Score": 2.0},
	)
	columns := map[string]any{"mappingMode": "autoMapInputData", "value": map[string]any{}, "schema": []any{},
		"matchingColumns": []any{"={{ $json.key }}"}}
	output, err := harness.run(airtableParameters("update", map[string]any{"columns": columns}), itemsOf(
		map[string]any{"key": "Email", "Email": "b@example.com", "Score": 7.0},
		map[string]any{"key": "Name", "Name": "Zed", "Score": 8.0},
	), false)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := harness.fake.received()
	if calls[0].Method != http.MethodGet || !reflect.DeepEqual(calls[0].Query["fields[]"], []string{"Email", "Name"}) {
		t.Errorf("first call = %s %v, want one read of Email and Name", calls[0].Method, calls[0].Query["fields[]"])
	}
	if len(output[0]) != 2 || harness.fake.find(harness.fake.table(), ids[0]).fields["Score"] != 7.0 ||
		harness.fake.find(harness.fake.table(), ids[1]).fields["Score"] != 8.0 {
		t.Errorf("output = %#v, want both records updated", output[0])
	}
}

// A run reads and keeps a bounded number of records: a search that returns all
// and the table read for matching fail clearly past it.
func TestAirtableBoundsTheRecordsARunReads(t *testing.T) {
	t.Parallel()
	harness := newAirtableHarness(t)
	harness.executor.SetMaxRecords(150)
	rows := make([]map[string]any, 250)
	for index := range rows {
		rows[index] = map[string]any{"Email": fmt.Sprintf("%03d@example.com", index)}
	}
	harness.fake.add(harness.fake.table(), rows...)
	_, err := harness.run(airtableParameters("search", nil), itemsOf(map[string]any{}), false)
	if err == nil || !strings.Contains(err.Error(), "the search passed 150 records") || !strings.Contains(err.Error(), "Filter by formula") {
		t.Errorf("search error = %v, want the bound named with a way to narrow the read", err)
	}
	if calls := len(harness.fake.received()); calls != 2 {
		t.Errorf("search made %d calls, want it stopped at the page that passed the bound", calls)
	}
	_, err = harness.run(airtableParameters("update", map[string]any{"columns": airtableAutoColumns("Email")}),
		itemsOf(map[string]any{"Email": "001@example.com", "Score": 1.0}, map[string]any{"Email": "002@example.com"}), true)
	var batch *engine.BatchFailure
	if !errors.As(err, &batch) || !strings.Contains(err.Error(), "the table read to match records passed 150 records") {
		t.Errorf("update error = %v, want the bound as a failure of the node", err)
	}
	if calls := len(harness.fake.received()); calls != 4 {
		t.Errorf("received %d calls in all, want the table read twice a page and nothing written", calls)
	}
}

// Attachment fields given as an expression are not judged before an item
// resolves them; when they resolve to fields, the item fails, since the node
// downloads nothing.
func TestAirtableDownloadFieldsAsAnExpressionIsJudgedWhenItResolves(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := catalog.Lookup(nodes.AirtableNodeType, workflow.V(1))
	for _, download := range []any{"={{ $json.files }}", map[string]any{"mode": "expression", "value": "{{ $json.files }}"}} {
		parameters := airtableParameters("search", map[string]any{"options": map[string]any{"downloadFields": download}})
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("Validate(downloadFields %#v) = %v, want it left to the run", download, err)
		}
	}

	harness := newAirtableHarness(t)
	harness.fake.add(harness.fake.table(), map[string]any{"Name": "Ada"})
	output, err := harness.run(airtableParameters("search", map[string]any{"options": map[string]any{"downloadFields": "={{ $json.files }}"}}),
		itemsOf(map[string]any{"files": []any{}}, map[string]any{"files": []any{"Photo"}}), true)
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) {
		t.Fatalf("Execute() = %v, %v, want the item asking for a download to fail", output, err)
	}
	if outcomes[0].Err != nil || len(outcomes[0].Items) != 1 {
		t.Errorf("item 0 = %#v, want its search", outcomes[0])
	}
	if outcomes[1].Err == nil || !strings.Contains(outcomes[1].Err.Error(), "options.downloadFields is not supported") {
		t.Errorf("item 1 error = %v, want the download refused", outcomes[1].Err)
	}
	if calls := len(harness.fake.received()); calls != 1 {
		t.Errorf("received %d calls, want only item 0's search", calls)
	}
}
