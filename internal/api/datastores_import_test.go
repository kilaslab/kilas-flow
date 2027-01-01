package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/embed"
)

// importJob mirrors DatastoreImportJobResource for response decoding.
type importJob struct {
	ID          string `json:"id"`
	DatastoreID string `json:"datastoreId"`
	State       string `json:"state"`
	Format      string `json:"format"`
	UpsertOn    string `json:"upsertOn"`
	Records     int    `json:"records"`
	Inserted    int    `json:"inserted"`
	Updated     int    `json:"updated"`
	Skipped     int    `json:"skipped"`
	Failed      []struct {
		Line   int    `json:"line"`
		Column string `json:"column"`
		Reason string `json:"reason"`
	} `json:"failed"`
	Error      string     `json:"error"`
	FinishedAt *time.Time `json:"finishedAt"`
}

// importBody posts a file of any format and returns the raw answer.
func importBody(t *testing.T, handler http.Handler, id, query, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/datastores/"+id+"/rows/import"+query, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func importReportOf(t *testing.T, recorder *httptest.ResponseRecorder) csvImportReport {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("import = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
	}
	var report csvImportReport
	if err := json.Unmarshal(recorder.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode import report: %v (body: %s)", err, recorder.Body)
	}
	return report
}

// startImportJob posts an async import and returns the queued job.
func startImportJob(t *testing.T, handler http.Handler, id, query, contentType, body string) importJob {
	t.Helper()
	recorder := importBody(t, handler, id, "?async=true"+query, contentType, body)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("async import = %d, want 202 (body: %s)", recorder.Code, recorder.Body)
	}
	var job importJob
	if err := json.Unmarshal(recorder.Body.Bytes(), &job); err != nil {
		t.Fatalf("decode job: %v (body: %s)", err, recorder.Body)
	}
	if job.ID == "" || job.DatastoreID != id {
		t.Fatalf("job = %+v, want an id and datastore %s", job, id)
	}
	return job
}

// awaitImportJob polls the job until it ends.
func awaitImportJob(t *testing.T, handler http.Handler, id, jobID string) importJob {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		job := requestJSON[importJob](t, handler, http.MethodGet, "/api/v1/datastores/"+id+"/rows/import/"+jobID, nil, http.StatusOK)
		if job.State == "succeeded" || job.State == "failed" {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s still %s after 15s", jobID, job.State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func typedImportTable(t *testing.T, handler http.Handler) datastoreResource {
	t.Helper()
	return createDatastoreWithColumns(t, handler, "Contacts",
		[2]string{"email", "string"}, [2]string{"score", "number"},
		[2]string{"active", "boolean"}, [2]string{"visits", "integer"})
}

// A JSON array imports the way a CSV file does: every row validated first,
// one transaction, and the values arrive as their own JSON types.
func TestImportJSONArrayWritesTypedRows(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := typedImportTable(t, handler)
	body := `[
  {"email": "ada@example.com", "score": 2.5, "active": true, "visits": 3},
  {"Email": "bo@example.com", "score": null, "visits": 42}
]`
	report := importReportOf(t, importBody(t, handler, created.ID, "", "application/json", body))
	if report.Inserted != 2 || len(report.Failed) != 0 {
		t.Fatalf("report = %+v, want 2 inserted", report)
	}
	listed := requestJSON[struct {
		Items []map[string]any `json:"items"`
	}](t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows?columnName=email&condition=eq&value=bo@example.com", nil, http.StatusOK)
	if len(listed.Items) != 1 {
		t.Fatalf("bo = %+v, want one row", listed.Items)
	}
	// Keys match columns the way CSV headers do, case-insensitively, and
	// an integer arrives as an integer.
	if got := fmt.Sprint(listed.Items[0]["visits"]); got != "42" {
		t.Fatalf("visits = %v, want 42", listed.Items[0]["visits"])
	}
}

// A spreadsheet of Jakarta says 08:00 and means that of Jakarta. Without a zone it is UTC.
func TestImportReadsADateInTheZoneItIsTold(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	for name, test := range map[string]struct{ query, media, body, want string }{
		"csv":              {"", "text/csv", "at\n2026-02-01 08:00\n", "2026-02-01T08:00:00Z"},
		"csv, zone":        {"?timezone=Asia/Jakarta", "text/csv", "at\n2026-02-01 08:00\n", "2026-02-01T01:00:00Z"},
		"csv, day":         {"?timezone=Asia/Jakarta", "text/csv", "at\n2026-02-01\n", "2026-01-31T17:00:00Z"},
		"csv, with offset": {"?timezone=Asia/Jakarta", "text/csv", "at\n2026-02-01T08:00:00.000Z\n", "2026-02-01T08:00:00Z"},
		"json":             {"", "application/json", `[{"at": "2026-02-01T08:00:00"}]`, "2026-02-01T08:00:00Z"},
		"json, zone":       {"?timezone=Asia/Jakarta", "application/json", `[{"at": "2026-02-01T08:00:00"}]`, "2026-02-01T01:00:00Z"},
		"ndjson, zone":     {"?timezone=Asia/Jakarta", "application/x-ndjson", `{"at": "2026-02-01T08:00:00"}`, "2026-02-01T01:00:00Z"},
	} {
		created := createDatastoreWithColumns(t, handler, name, [2]string{"at", "date"})
		if report := importReportOf(t, importBody(t, handler, created.ID, test.query, test.media, test.body)); report.Inserted != 1 {
			t.Fatalf("%s: %+v", name, report)
		}
		if got := datastoreRowsOf(t, handler, created.ID); len(got) != 1 || got[0]["at"] != test.want {
			t.Errorf("%s: %v, want %s", name, got, test.want)
		}
	}

	created := createDatastoreWithColumns(t, handler, "job", [2]string{"at", "date"})
	awaitImportJob(t, handler, created.ID, startImportJob(t, handler, created.ID, "&timezone=Asia/Jakarta", "text/csv", "at\n2026-02-01\n").ID)
	if got := datastoreRowsOf(t, handler, created.ID); len(got) != 1 || got[0]["at"] != "2026-01-31T17:00:00Z" {
		t.Errorf("a job wrote %v", got)
	}
	if refused := importBody(t, handler, created.ID, "?timezone=Jakarta", "text/csv", "at\n2026-02-01\n"); refused.Code != http.StatusUnprocessableEntity || !strings.Contains(refused.Body.String(), "Jakarta") {
		t.Errorf("an unknown zone = %d %s, want a refusal that names it", refused.Code, refused.Body)
	}
}

func datastoreRowsOf(t *testing.T, handler http.Handler, id string) []map[string]any {
	t.Helper()
	return requestJSON[struct {
		Items []map[string]any `json:"items"`
	}](t, handler, http.MethodGet, "/api/v1/datastores/"+id+"/rows", nil, http.StatusOK).Items
}

// Each row names its own columns, so what a CSV header refuses for the whole
// file is refused here for the row that does it, on the line it starts on.
func TestImportJSONArrayReportsEachRefusedRowByLine(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := typedImportTable(t, handler)
	body := `[
  {"email": "ok@example.com"},
  {"email": "a@example.com", "score": "3"},
  {"id": "row_1", "email": "b@example.com"},
  {"email": "c@example.com", "nickname": "C"},
  {"email": "d@example.com", "active": "true"},
  {"email": "e@example.com", "visits": 1.5},
  "not an object"
]`
	report := importReportOf(t, importBody(t, handler, created.ID, "", "application/json", body))
	if report.Inserted != 0 {
		t.Fatalf("inserted = %d, want 0: a file with a refused row writes nothing", report.Inserted)
	}
	want := []struct {
		line   int
		column string
		reason string
	}{
		{3, "score", "holds numbers"},
		{4, "id", "upsertOn"},
		{5, "nickname", "no column"},
		{6, "active", "true or false"},
		{7, "visits", ""},
		{8, "", "JSON object"},
	}
	if len(report.Failed) != len(want) {
		t.Fatalf("failed = %+v, want %d issues", report.Failed, len(want))
	}
	for index, expected := range want {
		issue := report.Failed[index]
		if issue.Line != expected.line || issue.Column != expected.column || !strings.Contains(issue.Reason, expected.reason) {
			t.Errorf("issue %d = %+v, want line %d column %q reason containing %q", index, issue, expected.line, expected.column, expected.reason)
		}
	}
	if count := rowCount(t, handler, created.ID); count != 0 {
		t.Fatalf("rows = %d, want 0", count)
	}
}

// NDJSON is one row per line: a blank line is skipped, and a line that is not
// JSON is that line's issue without hiding the others.
func TestImportNDJSONReadsOneRowPerLine(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := typedImportTable(t, handler)

	report := importReportOf(t, importBody(t, handler, created.ID, "", "application/x-ndjson",
		"{\"email\":\"a@example.com\",\"score\":1}\n\n{\"email\":\"b@example.com\",\"active\":false}\n"))
	if report.Inserted != 2 || report.Skipped != 1 || len(report.Failed) != 0 {
		t.Fatalf("report = %+v, want 2 inserted and the blank line skipped", report)
	}

	report = importReportOf(t, importBody(t, handler, created.ID, "", "application/x-ndjson; charset=utf-8",
		"{\"email\":\"c@example.com\"}\n{\"email\": \n{\"email\":\"d@example.com\",\"score\":\"x\"}\n"))
	if report.Inserted != 0 || len(report.Failed) != 2 ||
		report.Failed[0].Line != 2 || !strings.Contains(report.Failed[0].Reason, "not valid JSON") ||
		report.Failed[1].Line != 3 || report.Failed[1].Column != "score" {
		t.Fatalf("report = %+v, want lines 2 (not JSON) and 3 (score) refused and nothing written", report)
	}
	if count := rowCount(t, handler, created.ID); count != 2 {
		t.Fatalf("rows = %d, want the 2 from the first file", count)
	}
}

// upsertOn keys a JSON import the way it keys a CSV one, and a row without
// the key is refused by line rather than the whole file by its header.
func TestImportJSONUpsertsOnAUniqueColumn(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Contacts")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "externalId", "type": "string", "unique": true}, http.StatusOK)
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "name", "type": "string"}, http.StatusOK)

	report := importReportOf(t, importBody(t, handler, created.ID, "?upsertOn=externalId", "application/json",
		`[{"externalId":"c-1","name":"Ada"},{"externalId":"c-2","name":"Bo"}]`))
	if report.Inserted != 2 {
		t.Fatalf("first = %+v, want 2 inserted", report)
	}
	report = importReportOf(t, importBody(t, handler, created.ID, "?upsertOn=externalId", "application/x-ndjson",
		"{\"externalId\":\"c-2\",\"name\":\"Bo Updated\"}\n{\"externalId\":\"c-3\",\"name\":\"Cy\"}\n"))
	if report.Inserted != 1 || report.Updated != 1 {
		t.Fatalf("re-run = %+v, want 1 inserted and 1 updated", report)
	}
	report = importReportOf(t, importBody(t, handler, created.ID, "?upsertOn=externalId", "application/x-ndjson",
		"{\"externalId\":\"c-9\",\"name\":\"New\"}\n{\"name\":\"No key\"}\n"))
	if report.Inserted != 0 || len(report.Failed) != 1 || report.Failed[0].Line != 2 || report.Failed[0].Column != "externalId" {
		t.Fatalf("keyless row = %+v, want line 2 refused on externalId", report)
	}
	if count := rowCount(t, handler, created.ID); count != 3 {
		t.Fatalf("rows = %d, want 3", count)
	}
}

// What cannot be read as rows at all is refused whole, before any job or
// write: a body that is not a JSON array, and a media type the import does
// not read.
func TestImportRefusesUnreadableBodies(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := typedImportTable(t, handler)
	for _, bad := range []struct {
		contentType, body string
		status            int
		want              string
	}{
		{"application/json", `{"email":"a@example.com"}`, http.StatusUnprocessableEntity, "array of row objects"},
		{"application/json", `[{"email":"a@example.com"}`, http.StatusUnprocessableEntity, "cannot be read from line 1"},
		{"application/json", `[{"email":"a@example.com"}] []`, http.StatusUnprocessableEntity, "followed by more"},
		{"application/json", ``, http.StatusBadRequest, ""},
		{"text/plain", "email\na@example.com\n", http.StatusUnsupportedMediaType, "text/csv, application/json or application/x-ndjson"},
		{"application/xml", "<rows/>", http.StatusUnsupportedMediaType, "application/x-ndjson"},
	} {
		recorder := importBody(t, handler, created.ID, "", bad.contentType, bad.body)
		if recorder.Code != bad.status || !strings.Contains(recorder.Body.String(), bad.want) {
			t.Errorf("%s %q = %d %s, want %d with %q", bad.contentType, bad.body, recorder.Code, recorder.Body, bad.status, bad.want)
		}
	}
	// A body in the same JSON shape but sent as async is refused the same
	// way, in the request, before a job exists.
	if recorder := importBody(t, handler, created.ID, "?async=true", "application/json", `{"email":"a"}`); recorder.Code != http.StatusUnprocessableEntity {
		t.Errorf("async non-array = %d %s, want 422", recorder.Code, recorder.Body)
	}
	if count := rowCount(t, handler, created.ID); count != 0 {
		t.Fatalf("rows = %d, want 0", count)
	}
}

// An async import answers 202 with a queued job, writes in the background,
// and the job reports the same counts a synchronous import would have.
func TestAsyncImportSucceedsAndReportsItsCounts(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := typedImportTable(t, handler)
	job := startImportJob(t, handler, created.ID, "", "application/x-ndjson",
		"{\"email\":\"a@example.com\"}\n\n{\"email\":\"b@example.com\"}\n{\"email\":\"c@example.com\"}\n")
	if job.Format != "ndjson" || job.Records != 3 || (job.State != "queued" && job.State != "running" && job.State != "succeeded") {
		t.Fatalf("queued job = %+v, want an ndjson job of 3 records", job)
	}
	done := awaitImportJob(t, handler, created.ID, job.ID)
	if done.State != "succeeded" || done.Inserted != 3 || done.Skipped != 1 || len(done.Failed) != 0 || done.FinishedAt == nil {
		t.Fatalf("job = %+v, want succeeded with 3 inserted and 1 skipped", done)
	}
	if count := rowCount(t, handler, created.ID); count != 3 {
		t.Fatalf("rows = %d, want 3", count)
	}

	// A CSV file is async the same way, keyed or not.
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "externalId", "type": "string", "unique": true}, http.StatusOK)
	keyed := startImportJob(t, handler, created.ID, "&upsertOn=externalId", "text/csv", "externalId,email\nx-1,d@example.com\n")
	if done := awaitImportJob(t, handler, created.ID, keyed.ID); done.State != "succeeded" || done.Inserted != 1 || done.UpsertOn != "externalId" || done.Format != "csv" {
		t.Fatalf("keyed csv job = %+v, want succeeded with 1 inserted on externalId", done)
	}
}

// A job whose rows fail validation ends failed with the per-row report and
// writes nothing; so does one the row ceiling refuses part way through.
func TestAsyncImportThatFailsWritesNothingAndKeepsItsReport(t *testing.T) {
	handler, engine := newDatastoreAPI(t, "tenant-a")
	created := typedImportTable(t, handler)

	job := startImportJob(t, handler, created.ID, "", "application/json",
		`[{"email":"a@example.com"},{"email":"b@example.com","score":"high"}]`)
	done := awaitImportJob(t, handler, created.ID, job.ID)
	if done.State != "failed" || done.Inserted != 0 || len(done.Failed) != 1 ||
		done.Failed[0].Line != 1 || done.Failed[0].Column != "score" || !strings.Contains(done.Error, "no rows were written") {
		t.Fatalf("job = %+v, want failed with the score row reported", done)
	}

	if err := engine.SetLimits(datastore.Limits{
		MaxDatastoresPerTenant: 10, MaxColumnsPerDatastore: 10, MaxRowsPerDatastore: 2, MaxValueBytes: 1 << 20,
	}); err != nil {
		t.Fatalf("SetLimits: %v", err)
	}
	// The file fits the ceiling on its own (a file past it is refused while
	// it is read); the row the table already holds takes it past.
	insertRow(t, handler, created.ID, map[string]any{"email": "held@example.com"})
	job = startImportJob(t, handler, created.ID, "", "application/x-ndjson",
		"{\"email\":\"a@example.com\"}\n{\"email\":\"b@example.com\"}\n")
	done = awaitImportJob(t, handler, created.ID, job.ID)
	if done.State != "failed" || !strings.Contains(done.Error, "past the maximum 2") || !strings.Contains(done.Error, "no rows were imported") {
		t.Fatalf("job past the ceiling = %+v, want failed naming the row ceiling", done)
	}
	if count := rowCount(t, handler, created.ID); count != 1 {
		t.Fatalf("rows = %d, want only the 1 held before: neither job wrote anything", count)
	}

	// A row the write itself refuses is reported by its file line too.
	if err := engine.SetLimits(datastore.Limits{
		MaxDatastoresPerTenant: 10, MaxColumnsPerDatastore: 10, MaxRowsPerDatastore: 100, MaxValueBytes: 1 << 20,
	}); err != nil {
		t.Fatalf("SetLimits: %v", err)
	}
	unique := createDatastore(t, handler, "Unique")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+unique.ID+"/columns",
		map[string]any{"name": "email", "type": "string", "unique": true}, http.StatusOK)
	insertRow(t, handler, unique.ID, map[string]any{"email": "held@example.com"})
	job = startImportJob(t, handler, unique.ID, "", "application/x-ndjson",
		"{\"email\":\"new@example.com\"}\n{\"email\":\"held@example.com\"}\n")
	done = awaitImportJob(t, handler, unique.ID, job.ID)
	if done.State != "failed" || len(done.Failed) != 1 || done.Failed[0].Line != 2 || done.Failed[0].Column != "email" ||
		!strings.Contains(done.Error, "file line 2") {
		t.Fatalf("clashing job = %+v, want failed naming line 2 on email", done)
	}
	if count := rowCount(t, handler, unique.ID); count != 1 {
		t.Fatalf("rows = %d, want only the 1 held before the job", count)
	}
}

// The synchronous import keeps its 5 MiB ceiling and says how to send more;
// async takes a larger file.
func TestLargeImportsGoAsync(t *testing.T) {
	handler, engine := newDatastoreAPI(t, "tenant-a")
	if err := engine.SetLimits(datastore.Limits{
		MaxDatastoresPerTenant: 10, MaxColumnsPerDatastore: 10, MaxRowsPerDatastore: 100, MaxValueBytes: 8 << 20,
	}); err != nil {
		t.Fatalf("SetLimits: %v", err)
	}
	created := createDatastoreWithColumns(t, handler, "Bulk", [2]string{"payload", "string"})
	file := "payload\n" + strings.Repeat("x", 6*1024*1024) + "\n"
	refused := importBody(t, handler, created.ID, "", "text/csv", file)
	if refused.Code != http.StatusRequestEntityTooLarge || !strings.Contains(refused.Body.String(), "async=true") {
		t.Fatalf("sync 6 MiB = %d %s, want 413 naming async=true", refused.Code, refused.Body)
	}
	job := startImportJob(t, handler, created.ID, "", "text/csv", file)
	if done := awaitImportJob(t, handler, created.ID, job.ID); done.State != "succeeded" || done.Inserted != 1 {
		t.Fatalf("async 6 MiB = %+v, want succeeded", done)
	}
}

// A tenant holds a bounded number of live imports; the next is refused with
// 429 rather than queued without end.
func TestAsyncImportsAreBoundedPerTenant(t *testing.T) {
	handler, engine := newDatastoreAPI(t, "tenant-a")
	created := typedImportTable(t, handler)
	for range datastore.MaxActiveImportJobs {
		if _, err := engine.CreateImportJob(context.Background(), "tenant-a", created.ID, datastore.ImportJobSpec{Format: "csv"}); err != nil {
			t.Fatalf("CreateImportJob: %v", err)
		}
	}
	recorder := importBody(t, handler, created.ID, "?async=true", "application/json", `[{"email":"a@example.com"}]`)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("fourth live import = %d %s, want 429", recorder.Code, recorder.Body)
	}
	// The synchronous import is not a job and is not held back by them.
	if report := importReportOf(t, importBody(t, handler, created.ID, "", "application/json", `[{"email":"a@example.com"}]`)); report.Inserted != 1 {
		t.Fatalf("sync import beside live jobs = %+v, want 1 inserted", report)
	}
}

// A job reads only under its own table and tenant; any other pair is unknown.
func TestImportJobsReadOnlyUnderTheirOwnTable(t *testing.T) {
	handler, engine := newDatastoreAPI(t, "tenant-a")
	created := typedImportTable(t, handler)
	sibling := createDatastoreWithColumns(t, handler, "Sibling", [2]string{"email", "string"})
	job := startImportJob(t, handler, created.ID, "", "application/json", `[{"email":"a@example.com"}]`)
	awaitImportJob(t, handler, created.ID, job.ID)

	other := newTestServer(t, api.Deps{Datastores: engine, Tenants: fixedTenant{id: "tenant-b"}})
	for _, probe := range []struct {
		server http.Handler
		path   string
	}{
		{handler, "/api/v1/datastores/" + sibling.ID + "/rows/import/" + job.ID},
		{handler, "/api/v1/datastores/" + created.ID + "/rows/import/import_unknown"},
		{other, "/api/v1/datastores/" + created.ID + "/rows/import/" + job.ID},
	} {
		recorder := httptest.NewRecorder()
		probe.server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, probe.path, nil))
		if recorder.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %s, want 404", probe.path, recorder.Code, recorder.Body)
		}
	}
}

// An embed session imports into its own table only, and reads the job with
// the import's own scope: a read-only session can neither start one nor
// watch one, and a session for another table reads the job as unknown.
func TestEmbedSessionImportsAndReadsItsJobWithTheWriteScope(t *testing.T) {
	issuer := embedIssuer(t)
	handler := newDatastoreEmbedAPI(t, "tenant-a", issuer)
	created := createDatastoreWithColumns(t, handler, "Scores", [2]string{"email", "string"})
	elsewhere := createDatastoreWithColumns(t, handler, "Elsewhere", [2]string{"email", "string"})

	write := datastoreToken(t, issuer, created.ID, embed.ScopeDatastoreWrite)
	started := embedRequest(t, handler, write, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows/import?async=true",
		[]map[string]any{{"email": "ada@example.com"}})
	if started.Code != http.StatusAccepted {
		t.Fatalf("embed async import = %d %s, want 202", started.Code, started.Body)
	}
	var job importJob
	if err := json.Unmarshal(started.Body.Bytes(), &job); err != nil {
		t.Fatalf("decode job: %v", err)
	}
	jobPath := "/api/v1/datastores/" + created.ID + "/rows/import/" + job.ID
	deadline := time.Now().Add(15 * time.Second)
	for {
		read := embedRequest(t, handler, write, http.MethodGet, jobPath, nil)
		if read.Code != http.StatusOK {
			t.Fatalf("embed job read = %d %s, want 200", read.Code, read.Body)
		}
		if err := json.Unmarshal(read.Body.Bytes(), &job); err != nil {
			t.Fatalf("decode job: %v", err)
		}
		if job.State == "succeeded" {
			break
		}
		if job.State == "failed" || time.Now().After(deadline) {
			t.Fatalf("embed job = %+v, want succeeded", job)
		}
		time.Sleep(20 * time.Millisecond)
	}

	read := datastoreToken(t, issuer, created.ID, embed.ScopeDatastoreRead)
	if got := embedRequest(t, handler, read, http.MethodGet, jobPath, nil); got.Code != http.StatusForbidden {
		t.Errorf("read-scope job read = %d %s, want 403", got.Code, got.Body)
	}
	if got := embedRequest(t, handler, read, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows/import?async=true",
		[]map[string]any{{"email": "x@example.com"}}); got.Code != http.StatusForbidden {
		t.Errorf("read-scope import = %d %s, want 403", got.Code, got.Body)
	}
	foreign := datastoreToken(t, issuer, elsewhere.ID, embed.ScopeDatastoreWrite)
	if got := embedRequest(t, handler, foreign, http.MethodGet, jobPath, nil); got.Code != http.StatusNotFound {
		t.Errorf("other table's session job read = %d %s, want 404", got.Code, got.Body)
	}
}

// A file with more records than the table may hold is refused while it is
// read, in either mode, naming the ceiling: no import of it could succeed,
// and an asynchronous one would otherwise hold it decoded until its turn.
func TestImportRefusesMoreRecordsThanTheTableHolds(t *testing.T) {
	handler, engine := newDatastoreAPI(t, "tenant-a")
	if err := engine.SetLimits(datastore.Limits{
		MaxDatastoresPerTenant: 10, MaxColumnsPerDatastore: 10, MaxRowsPerDatastore: 3, MaxValueBytes: 1 << 20,
	}); err != nil {
		t.Fatalf("SetLimits: %v", err)
	}
	created := createDatastoreWithColumns(t, handler, "Small", [2]string{"email", "string"})
	files := map[string]string{
		"text/csv":             "email\na\nb\nc\nd\n",
		"application/json":     `[{"email":"a"},{"email":"b"},{"email":"c"},{"email":"d"}]`,
		"application/x-ndjson": "{\"email\":\"a\"}\n{\"email\":\"b\"}\n{\"email\":\"c\"}\n{\"email\":\"d\"}\n",
	}
	for contentType, file := range files {
		for _, query := range []string{"", "?async=true"} {
			recorder := importBody(t, handler, created.ID, query, contentType, file)
			if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "more than 3 records") {
				t.Errorf("%s%s with 4 records = %d %s, want 422 naming the ceiling", contentType, query, recorder.Code, recorder.Body)
			}
		}
	}
	// At the ceiling the file still imports.
	if report := importReportOf(t, importBody(t, handler, created.ID, "", "text/csv", "email\na\nb\nc\n")); report.Inserted != 3 {
		t.Errorf("3 records at a ceiling of 3 = %+v", report)
	}
}

// An embed session is confined to its own table and is not told the names of
// the others, so a reference refusal it sees names the column and the id but
// not the referenced table — on a row write, a synchronous import and an
// import job alike. The dashboard still sees the name.
func TestEmbedSessionReferenceRefusalsLeaveOutTheReferencedTable(t *testing.T) {
	issuer := embedIssuer(t)
	handler := newDatastoreEmbedAPI(t, "tenant-a", issuer)
	secret := createDatastoreWithColumns(t, handler, "Secret Accounts", [2]string{"name", "string"})
	orders := requestJSON[datastoreResource](t, handler, http.MethodPost, "/api/v1/datastores", map[string]any{
		"name":    "Orders",
		"columns": []any{map[string]any{"name": "account", "type": "reference", "references": secret.ID}},
	}, http.StatusCreated)
	write := datastoreToken(t, issuer, orders.ID, embed.ScopeDatastoreWrite)
	leaks := func(text string) bool { return strings.Contains(text, "Secret Accounts") }

	row := embedRequest(t, handler, write, http.MethodPost, "/api/v1/datastores/"+orders.ID+"/rows",
		map[string]any{"values": map[string]any{"account": 999}})
	if row.Code != http.StatusUnprocessableEntity || leaks(row.Body.String()) || !strings.Contains(row.Body.String(), "account") {
		t.Errorf("embed row write = %d %s, want 422 naming the column and not the table", row.Code, row.Body)
	}
	sync := embedRequest(t, handler, write, http.MethodPost, "/api/v1/datastores/"+orders.ID+"/rows/import",
		[]map[string]any{{"account": 999}})
	if sync.Code != http.StatusUnprocessableEntity || leaks(sync.Body.String()) || !strings.Contains(sync.Body.String(), "999") {
		t.Errorf("embed sync import = %d %s, want 422 without the table's name", sync.Code, sync.Body)
	}
	started := embedRequest(t, handler, write, http.MethodPost, "/api/v1/datastores/"+orders.ID+"/rows/import?async=true",
		[]map[string]any{{"account": 999}})
	if started.Code != http.StatusAccepted {
		t.Fatalf("embed async import = %d %s, want 202", started.Code, started.Body)
	}
	var job importJob
	if err := json.Unmarshal(started.Body.Bytes(), &job); err != nil {
		t.Fatalf("decode job: %v", err)
	}
	done := awaitImportJob(t, handler, orders.ID, job.ID)
	encoded, _ := json.Marshal(done)
	if done.State != "failed" || len(done.Failed) != 1 || done.Failed[0].Column != "account" || leaks(string(encoded)) {
		t.Errorf("embed import job = %s, want failed on account without the table's name", encoded)
	}

	dashboard := doJSON(t, handler, http.MethodPost, "/api/v1/datastores/"+orders.ID+"/rows",
		map[string]any{"values": map[string]any{"account": 999}})
	if dashboard.Code != http.StatusUnprocessableEntity || !leaks(dashboard.Body.String()) {
		t.Errorf("dashboard row write = %d %s, want 422 naming the referenced table", dashboard.Code, dashboard.Body)
	}
}

// While one file arrives, another that doesn't fit beside it is refused before
// anything is done with it, and is taken once the first has ended.
func TestAFileWithoutRoomIsRefusedAtTheUpload(t *testing.T) {
	db, engine := sharedDatastoreDB(t)
	handler := newTestServer(t, api.Deps{DB: db, Datastores: engine, Tenants: fixedTenant{id: "tenant-a"}, ImportMemory: 2 << 20})
	table := createDatastoreWithColumns(t, handler, "Notes", [2]string{"note", "string"})
	file := "note\n" + strings.Repeat(strings.Repeat("x", 9999)+"\n", 150)

	body, send := io.Pipe()
	first := httptest.NewRequest(http.MethodPost, "/api/v1/datastores/"+table.ID+"/rows/import?async=true", body)
	first.Header.Set("Content-Type", "text/csv")
	first.Header.Set("Content-Length", strconv.Itoa(len(file)))
	answer, done := httptest.NewRecorder(), make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(answer, first)
	}()
	if _, err := io.WriteString(send, file[:10]); err != nil {
		t.Fatal(err)
	}
	refused := httptest.NewRequest(http.MethodPost, "/api/v1/datastores/"+table.ID+"/rows/import", strings.NewReader(file))
	refused.Header.Set("Content-Length", strconv.Itoa(len(file)))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, refused)
	if recorder.Code != http.StatusTooManyRequests || recorder.Header().Get("Retry-After") == "" || !strings.Contains(recorder.Body.String(), "no room for another file") {
		t.Errorf("a second file = %d %s, want 429 with the reason", recorder.Code, recorder.Body)
	}
	small := httptest.NewRequest(http.MethodPost, "/api/v1/datastores/"+table.ID+"/rows/import", strings.NewReader("note\nsmall\n"))
	small.Header.Set("Content-Length", "11")
	recorder = httptest.NewRecorder()
	if handler.ServeHTTP(recorder, small); recorder.Code != http.StatusOK {
		t.Errorf("a small file meanwhile = %d %s, want it imported", recorder.Code, recorder.Body)
	}
	if _, err := io.WriteString(send, file[10:]); err != nil {
		t.Fatal(err)
	}
	_ = send.Close()
	<-done
	var job importJob
	if err := json.Unmarshal(answer.Body.Bytes(), &job); err != nil || answer.Code != http.StatusAccepted {
		t.Fatalf("the first file = %d %s", answer.Code, answer.Body)
	}
	if ended := awaitImportJob(t, handler, table.ID, job.ID); ended.Inserted != 150 {
		t.Errorf("the first file ended as %+v", ended)
	}
	// Its memory is given back a moment after the job is recorded.
	for tries := 0; ; tries++ {
		if recorder = importBody(t, handler, table.ID, "", "text/csv", file); recorder.Code == http.StatusOK {
			break
		}
		if tries == 200 {
			t.Fatalf("a file after the first ended = %d %s", recorder.Code, recorder.Body)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// An import in the background has its file to itself: the buffer the request read
// it into serves the next requests.
func TestAnImportInTheBackgroundKeepsItsFile(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	mine, others := createDatastoreWithColumns(t, handler, "Mine", [2]string{"note", "string"}), createDatastoreWithColumns(t, handler, "Others", [2]string{"note", "string"})
	file := func(text string) string { return "note\n" + strings.Repeat(text+"\n", 2000) }
	for range 3 {
		job := startImportJob(t, handler, mine.ID, "", "text/csv", file("mine-mine-mine"))
		for range 5 {
			importReportOf(t, importBody(t, handler, others.ID, "", "text/csv", file("other")))
		}
		if ended := awaitImportJob(t, handler, mine.ID, job.ID); ended.State != "succeeded" || ended.Inserted != 2000 {
			t.Fatalf("the import ended as %+v", ended)
		}
	}
	if _, exported := exportCSV(t, handler, mine.ID, ""); strings.Count(string(exported), "mine-mine-mine\n") != 6000 {
		t.Errorf("the table has %d of its 6000 rows", strings.Count(string(exported), "mine-mine-mine\n"))
	}
}
