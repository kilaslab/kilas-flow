package nodes_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// The identifiers the fake Airtable answers to. Each has Airtable's shape:
// three letters of kind and fourteen of ID.
const (
	fakeAirtableBase  = "appTESTBASE000001"
	fakeAirtableTable = "tblTESTTABLE00001"
	fakeAirtableToken = "patSECRET.0123456789abcdef"
)

// airtableCall is one request the fake received.
type airtableCall struct {
	Method string
	// Path is the escaped path, as it went over the wire.
	Path          string
	Query         url.Values
	Authorization string
	Body          map[string]any
}

// records is the request body's records, for a write.
func (call airtableCall) records() []map[string]any {
	raw, _ := call.Body["records"].([]any)
	records := make([]map[string]any, 0, len(raw))
	for _, entry := range raw {
		record, _ := entry.(map[string]any)
		records = append(records, record)
	}
	return records
}

type fakeRecord struct {
	id      string
	created string
	fields  map[string]any
}

type fakeTable struct {
	id, name string
	records  []*fakeRecord
}

// fakeAirtable is an in-memory Airtable REST API: one base, tables by ID and
// by name, paged lists, the four writes with Airtable's limit of ten records,
// and the failures the node has to handle. It checks the token on every call.
type fakeAirtable struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	calls  []airtableCall
	tables []*fakeTable
	nextID int
	// limited is how many requests to answer 429 before serving again.
	limited    int
	retryAfter string
	// ignoreMaxRecords answers whole pages whatever maxRecords asks for.
	ignoreMaxRecords bool
}

func newFakeAirtable(t *testing.T) *fakeAirtable {
	t.Helper()
	fake := &fakeAirtable{t: t}
	fake.tables = []*fakeTable{{id: fakeAirtableTable, name: "Contacts"}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeAirtable) table() *fakeTable { return fake.tables[0] }

// add puts records in a table and answers their IDs.
func (fake *fakeAirtable) add(table *fakeTable, fields ...map[string]any) []string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	ids := make([]string, 0, len(fields))
	for _, entry := range fields {
		record := fake.newRecord(entry)
		table.records = append(table.records, record)
		ids = append(ids, record.id)
	}
	return ids
}

func (fake *fakeAirtable) newRecord(fields map[string]any) *fakeRecord {
	fake.nextID++
	copied := map[string]any{}
	for key, value := range fields {
		if value != nil && value != "" {
			copied[key] = value
		}
	}
	return &fakeRecord{id: fmt.Sprintf("rec%014d", fake.nextID), created: "2026-01-02T03:04:05.000Z", fields: copied}
}

func (fake *fakeAirtable) received() []airtableCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]airtableCall(nil), fake.calls...)
}

func (fake *fakeAirtable) policy(t *testing.T) safehttp.Policy {
	t.Helper()
	return sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://"))
}

// credentials is a token credential allowed to reach the fake.
func (fake *fakeAirtable) credentials() engine.CredentialResolver {
	return chatCredentials{"cred": engine.Credential{
		Name: "Airtable", Type: "airtableTokenApi",
		Fields:         map[string]string{"accessToken": fakeAirtableToken},
		AllowedDomains: []string{httptestHost(fake.server.URL)},
	}}
}

func (fake *fakeAirtable) serve(w http.ResponseWriter, r *http.Request) {
	call := airtableCall{Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.Query(), Authorization: r.Header.Get("Authorization")}
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		if err := json.Unmarshal(raw, &call.Body); err != nil {
			fake.t.Errorf("the fake received a body that is not a JSON object: %s", raw)
		}
		if r.Header.Get("Content-Type") == "" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fake.t.Errorf("a %s with a body has Content-Type %q, want JSON", r.Method, r.Header.Get("Content-Type"))
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.calls = append(fake.calls, call)
	status, answer := fake.answer(call, w.Header())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	encoded, _ := json.Marshal(answer)
	_, _ = w.Write(encoded)
}

func airtableRefusal(kind, message string) map[string]any {
	return map[string]any{"error": map[string]any{"type": kind, "message": message}}
}

var fakeFormula = regexp.MustCompile(`^\{([^}]+)\}\s*=\s*'([^']*)'$`)

func (fake *fakeAirtable) answer(call airtableCall, header http.Header) (int, any) {
	if call.Authorization != "Bearer "+fakeAirtableToken {
		return http.StatusUnauthorized, airtableRefusal("AUTHENTICATION_REQUIRED", "Authentication required")
	}
	if fake.limited > 0 {
		fake.limited--
		if fake.retryAfter != "" {
			header.Set("Retry-After", fake.retryAfter)
		}
		return http.StatusTooManyRequests, airtableRefusal("RATE_LIMIT_REACHED", "Rate limit exceeded. Please try again later")
	}
	parts := strings.Split(strings.TrimPrefix(call.Path, "/v0/"), "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] != fakeAirtableBase {
		return http.StatusNotFound, map[string]any{"error": "NOT_FOUND"}
	}
	tableName, err := url.PathUnescape(parts[1])
	if err != nil {
		return http.StatusNotFound, map[string]any{"error": "NOT_FOUND"}
	}
	var table *fakeTable
	for _, candidate := range fake.tables {
		if candidate.id == tableName || candidate.name == tableName {
			table = candidate
		}
	}
	if table == nil {
		return http.StatusNotFound, airtableRefusal("TABLE_NOT_FOUND", fmt.Sprintf("Could not find table %s in application %s", tableName, fakeAirtableBase))
	}
	if len(parts) == 3 {
		if call.Method != http.MethodGet {
			fake.t.Errorf("%s on a single record, want the node to batch writes", call.Method)
		}
		for _, record := range table.records {
			if record.id == parts[2] {
				return http.StatusOK, record.answer(nil)
			}
		}
		return http.StatusNotFound, map[string]any{"error": "NOT_FOUND"}
	}
	switch call.Method {
	case http.MethodGet:
		return fake.list(table, call.Query)
	case http.MethodPost:
		return fake.create(table, call)
	case http.MethodPatch:
		if call.Body["performUpsert"] != nil {
			return fake.upsert(table, call)
		}
		return fake.update(table, call)
	case http.MethodDelete:
		return fake.remove(table, call.Query["records[]"])
	}
	return http.StatusMethodNotAllowed, airtableRefusal("METHOD_NOT_ALLOWED", "")
}

func (record *fakeRecord) answer(only []string) map[string]any {
	fields := map[string]any{}
	for key, value := range record.fields {
		if len(only) == 0 || fakeContains(only, key) {
			fields[key] = value
		}
	}
	return map[string]any{"id": record.id, "createdTime": record.created, "fields": fields}
}

func fakeContains(list []string, value string) bool {
	for _, entry := range list {
		if entry == value {
			return true
		}
	}
	return false
}

func (fake *fakeAirtable) list(table *fakeTable, query url.Values) (int, any) {
	pageSize := 100
	if raw := query.Get("pageSize"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			return http.StatusUnprocessableEntity, airtableRefusal("INVALID_REQUEST_UNKNOWN", "pageSize must be 1 to 100")
		}
		pageSize = parsed
	}
	matched := table.records
	if formula := query.Get("filterByFormula"); formula != "" {
		match := fakeFormula.FindStringSubmatch(formula)
		if match == nil {
			return http.StatusUnprocessableEntity, airtableRefusal("INVALID_FILTER_BY_FORMULA", "The formula for filtering records is invalid")
		}
		matched = nil
		for _, record := range table.records {
			if fmt.Sprint(record.fields[match[1]]) == match[2] {
				matched = append(matched, record)
			}
		}
	}
	if raw := query.Get("maxRecords"); raw != "" && !fake.ignoreMaxRecords {
		limit, _ := strconv.Atoi(raw)
		if limit < len(matched) {
			matched = matched[:limit]
		}
	}
	start := 0
	if offset := query.Get("offset"); offset != "" {
		parsed, err := strconv.Atoi(strings.TrimPrefix(offset, "itr/"))
		if err != nil || !strings.HasPrefix(offset, "itr/") {
			return http.StatusUnprocessableEntity, airtableRefusal("LIST_RECORDS_ITERATOR_NOT_AVAILABLE", "")
		}
		start = parsed
	}
	end := start + pageSize
	if end > len(matched) {
		end = len(matched)
	}
	records := []any{}
	for _, record := range matched[start:end] {
		records = append(records, record.answer(query["fields[]"]))
	}
	answer := map[string]any{"records": records}
	if end < len(matched) {
		answer["offset"] = "itr/" + strconv.Itoa(end)
	}
	return http.StatusOK, answer
}

// refuseWrite applies Airtable's limits on a write's records: ten at most, and
// a field holding "BAD" is a value the column refuses, which fails the whole
// request as Airtable does. A column whose name starts with Text takes text
// only, and one that starts with List a list.
func refuseWrite(records []map[string]any) (int, any, bool) {
	if len(records) > 10 {
		return http.StatusUnprocessableEntity, airtableRefusal("INVALID_RECORDS", "You may only send up to 10 records"), true
	}
	for _, record := range records {
		fields, _ := record["fields"].(map[string]any)
		for name, value := range fields {
			_, isText := value.(string)
			_, isList := value.([]any)
			if value == "BAD" || (strings.HasPrefix(name, "Text") && !isText) || (strings.HasPrefix(name, "List") && !isList) {
				return http.StatusUnprocessableEntity, airtableRefusal("INVALID_VALUE_FOR_COLUMN",
					fmt.Sprintf("Field %q cannot accept the provided value", name)), true
			}
		}
	}
	return 0, nil, false
}

func fieldsOf(record map[string]any) map[string]any {
	fields, _ := record["fields"].(map[string]any)
	return fields
}

func (fake *fakeAirtable) create(table *fakeTable, call airtableCall) (int, any) {
	records := call.records()
	if status, answer, refused := refuseWrite(records); refused {
		return status, answer
	}
	out := []any{}
	for _, entry := range records {
		record := fake.newRecord(fieldsOf(entry))
		table.records = append(table.records, record)
		out = append(out, record.answer(nil))
	}
	return http.StatusOK, map[string]any{"records": out}
}

func (fake *fakeAirtable) find(table *fakeTable, id string) *fakeRecord {
	for _, record := range table.records {
		if record.id == id {
			return record
		}
	}
	return nil
}

func (fake *fakeAirtable) update(table *fakeTable, call airtableCall) (int, any) {
	records := call.records()
	if status, answer, refused := refuseWrite(records); refused {
		return status, answer
	}
	for _, entry := range records {
		id, _ := entry["id"].(string)
		if fake.find(table, id) == nil {
			return http.StatusNotFound, map[string]any{"error": "NOT_FOUND"}
		}
	}
	out := []any{}
	for _, entry := range records {
		id, _ := entry["id"].(string)
		record := fake.find(table, id)
		for key, value := range fieldsOf(entry) {
			record.fields[key] = value
		}
		out = append(out, record.answer(nil))
	}
	return http.StatusOK, map[string]any{"records": out}
}

func (fake *fakeAirtable) upsert(table *fakeTable, call airtableCall) (int, any) {
	records := call.records()
	if status, answer, refused := refuseWrite(records); refused {
		return status, answer
	}
	merge := stringsOf(mapOf(call.Body["performUpsert"])["fieldsToMergeOn"])
	if len(merge) == 0 || len(merge) > 3 {
		return http.StatusUnprocessableEntity, airtableRefusal("INVALID_REQUEST_UNKNOWN", "fieldsToMergeOn needs one to three fields")
	}
	type plan struct {
		existing *fakeRecord
		fields   map[string]any
	}
	plans := make([]plan, 0, len(records))
	for _, entry := range records {
		fields := fieldsOf(entry)
		for _, column := range merge {
			if _, present := fields[column]; !present {
				return http.StatusUnprocessableEntity, airtableRefusal("INVALID_REQUEST_UNKNOWN",
					fmt.Sprintf("Field %q is in fieldsToMergeOn but missing from a record's fields", column))
			}
		}
		var found []*fakeRecord
		for _, record := range table.records {
			all := true
			for _, column := range merge {
				if fmt.Sprint(record.fields[column]) != fmt.Sprint(fields[column]) {
					all = false
				}
			}
			if all {
				found = append(found, record)
			}
		}
		if len(found) > 1 {
			return http.StatusUnprocessableEntity, airtableRefusal("INVALID_VALUE_FOR_COLUMN",
				"Cannot update more than one record with the same values for fieldsToMergeOn")
		}
		var existing *fakeRecord
		if len(found) == 1 {
			existing = found[0]
		}
		plans = append(plans, plan{existing: existing, fields: fields})
	}
	out, created, updated := []any{}, []any{}, []any{}
	for _, step := range plans {
		record := step.existing
		if record == nil {
			record = fake.newRecord(step.fields)
			table.records = append(table.records, record)
			created = append(created, record.id)
		} else {
			for key, value := range step.fields {
				record.fields[key] = value
			}
			updated = append(updated, record.id)
		}
		out = append(out, record.answer(nil))
	}
	return http.StatusOK, map[string]any{"records": out, "createdRecords": created, "updatedRecords": updated}
}

func (fake *fakeAirtable) remove(table *fakeTable, ids []string) (int, any) {
	if len(ids) > 10 {
		return http.StatusUnprocessableEntity, airtableRefusal("INVALID_RECORDS", "You may only delete up to 10 records")
	}
	for _, id := range ids {
		if fake.find(table, id) == nil {
			return http.StatusNotFound, map[string]any{"error": "NOT_FOUND"}
		}
	}
	out := []any{}
	for _, id := range ids {
		kept := table.records[:0]
		for _, record := range table.records {
			if record.id != id {
				kept = append(kept, record)
			}
		}
		table.records = kept
		out = append(out, map[string]any{"id": id, "deleted": true})
	}
	return http.StatusOK, map[string]any{"records": out}
}

func mapOf(value any) map[string]any {
	typed, _ := value.(map[string]any)
	return typed
}

func stringsOf(value any) []string {
	raw, _ := value.([]any)
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		text, _ := entry.(string)
		out = append(out, text)
	}
	return out
}

// fieldNames is a record's field names, sorted, for a stable assertion.
func fieldNames(fields map[string]any) []string {
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
