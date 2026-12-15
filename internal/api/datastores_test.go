package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// fixedTenant resolves every request to one tenant, so two servers sharing
// one engine prove isolation the way a second tenant would.
type fixedTenant struct{ id string }

func (resolver fixedTenant) Resolve(context.Context) repository.TenantScope {
	return repository.TenantScope{ID: resolver.id}
}

type datastoreResource struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Columns []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"columns"`
}

type rowResource map[string]any

func sharedDatastoreDB(t *testing.T) (*database.DB, *datastore.Engine) {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{
		Driver: "sqlite",
		DSN:    filepath.Join(t.TempDir(), "datastores.db"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("database.Migrate() error = %v", err)
	}
	engine, err := datastore.NewEngine(db, "")
	if err != nil {
		t.Fatalf("datastore.NewEngine() error = %v", err)
	}
	return db, engine
}

func newDatastoreAPI(t *testing.T, tenant string) (http.Handler, *datastore.Engine) {
	t.Helper()
	db, engine := sharedDatastoreDB(t)
	return newTestServer(t, api.Deps{
		DB:         db,
		Datastores: engine,
		Tenants:    fixedTenant{id: tenant},
	}), engine
}
func createDatastore(t *testing.T, handler http.Handler, name string) datastoreResource {
	t.Helper()
	return requestJSON[datastoreResource](t, handler, http.MethodPost, "/api/v1/datastores",
		map[string]any{"name": name}, http.StatusCreated)
}
func TestCreateDatastoreReturns201WithLocation(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	encoded, err := json.Marshal(map[string]any{"name": "Metrics"})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/datastores", bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (body: %s)", recorder.Code, recorder.Body)
	}
	location := recorder.Header().Get("Location")
	if !strings.HasPrefix(location, "/api/v1/datastores/") {
		t.Fatalf("Location = %q, want it under /api/v1/datastores/", location)
	}
}

func TestDatastoreRenameChangesTheNameAndNothingElse(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Metrics")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)

	renamed := requestJSON[datastoreResource](t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID,
		map[string]any{"name": "Renamed"}, http.StatusOK)
	if renamed.Name != "Renamed" {
		t.Fatalf("name = %q, want Renamed", renamed.Name)
	}
	if len(renamed.Columns) != 1 || renamed.Columns[0].Name != "title" {
		t.Fatalf("columns = %+v, want the untouched title column", renamed.Columns)
	}
	got := requestJSON[datastoreResource](t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID, nil, http.StatusOK)
	if got.Name != "Renamed" || len(got.Columns) != 1 {
		t.Fatalf("get after rename = %+v, want Renamed with one column", got)
	}
}

// A name another data table holds, in any case, is a conflict with that table
// rather than a mistake in the request, and the create and rename dialogs show
// the detail as it is: it has to name the table in the way, which for a clash
// of case alone is not the name that was typed.
func TestADuplicateDatastoreNameIsAConflictNamingTheTableInTheWay(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	createDatastore(t, handler, "Leads")
	const want = "A data table named “Leads” already exists"

	for _, name := range []string{"Leads", "leads"} {
		recorder := doJSON(t, handler, http.MethodPost, "/api/v1/datastores", map[string]any{"name": name})
		if recorder.Code != http.StatusConflict {
			t.Fatalf("creating %q = %d, want 409 (body: %s)", name, recorder.Code, recorder.Body)
		}
		problem := decodeProblem(t, recorder)
		if got := problem.Detail; got != want {
			t.Errorf("creating %q: detail = %q, want %q", name, got, want)
		}
		// The dialog puts the refusal under its Name input, which it finds
		// by this location.
		if len(problem.Errors) != 1 || problem.Errors[0].Location != "body.name" {
			t.Errorf("creating %q: errors = %+v, want one located at body.name", name, problem.Errors)
		}
	}

	other := createDatastore(t, handler, "Other")
	recorder := doJSON(t, handler, http.MethodPut, "/api/v1/datastores/"+other.ID, map[string]any{"name": "LEADS"})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("renaming onto LEADS = %d, want 409 (body: %s)", recorder.Code, recorder.Body)
	}
	if got := decodeProblem(t, recorder).Detail; got != want {
		t.Errorf("renaming onto LEADS: detail = %q, want %q", got, want)
	}
}

// The taken-name refusal carries the name the tenant chose, and a name is the
// tenant's to choose: one that happens to say "unknown datastore" is still a
// name another table holds, so creating or renaming onto it is a conflict and
// never the 404 that phrase stands for elsewhere.
func TestATakenNameThatSaysUnknownDatastoreIsStillAConflict(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	const name = "Rows from an unknown datastore"
	createDatastore(t, handler, name)
	const want = "A data table named “" + name + "” already exists"

	recorder := doJSON(t, handler, http.MethodPost, "/api/v1/datastores", map[string]any{"name": name})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("creating %q again = %d, want 409 (body: %s)", name, recorder.Code, recorder.Body)
	}
	if got := decodeProblem(t, recorder).Detail; got != want {
		t.Errorf("creating %q again: detail = %q, want %q", name, got, want)
	}

	other := createDatastore(t, handler, "Other")
	recorder = doJSON(t, handler, http.MethodPut, "/api/v1/datastores/"+other.ID, map[string]any{"name": "ROWS FROM AN UNKNOWN DATASTORE"})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("renaming onto %q = %d, want 409 (body: %s)", name, recorder.Code, recorder.Body)
	}
	if got := decodeProblem(t, recorder).Detail; got != want {
		t.Errorf("renaming onto %q: detail = %q, want %q", name, got, want)
	}
}

func TestAnotherTenantsDatastoreReadsAsUnknown(t *testing.T) {
	db := func(t *testing.T) (*database.DB, *datastore.Engine) {
		t.Helper()
		opened, err := database.Open(context.Background(), config.Database{
			Driver: "sqlite",
			DSN:    filepath.Join(t.TempDir(), "isolation.db"),
		}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatalf("database.Open() error = %v", err)
		}
		t.Cleanup(func() { _ = opened.Close() })
		if err := database.Migrate(opened, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
			t.Fatalf("database.Migrate() error = %v", err)
		}
		engine, err := datastore.NewEngine(opened, "")
		if err != nil {
			t.Fatalf("datastore.NewEngine() error = %v", err)
		}
		return opened, engine
	}
	opened, engine := db(t)
	a := newTestServer(t, api.Deps{DB: opened, Datastores: engine, Tenants: fixedTenant{id: "tenant-a"}})
	b := newTestServer(t, api.Deps{DB: opened, Datastores: engine, Tenants: fixedTenant{id: "tenant-b"}})

	created := createDatastore(t, a, "Private")
	for _, path := range []string{
		"/api/v1/datastores/" + created.ID,
		"/api/v1/datastores/" + created.ID + "/rows",
	} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		recorder := httptest.NewRecorder()
		b.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("GET %s as tenant-b = %d, want 404 (body: %s)", path, recorder.Code, recorder.Body)
		}
	}
	listed := requestJSON[struct {
		Items []datastoreResource `json:"items"`
	}](t, b, http.MethodGet, "/api/v1/datastores", nil, http.StatusOK)
	if len(listed.Items) != 0 {
		t.Fatalf("tenant-b lists %+v, want nothing", listed.Items)
	}
}

func TestDeleteRowsWithoutAFilterRemovesNothing(t *testing.T) {
	handler, engine := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Metrics")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)
	for _, title := range []string{"a", "b", "c"} {
		requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
			map[string]any{"values": map[string]any{"title": title}}, http.StatusCreated)
	}
	count := func() int64 {
		page, err := engine.List(context.Background(), "tenant-a", created.ID, datastore.RowQuery{ReturnAll: true})
		if err != nil {
			t.Fatalf("count rows: %v", err)
		}
		return int64(len(page.Rows))
	}
	if got := count(); got != 3 {
		t.Fatalf("seeded %d rows, want 3", got)
	}
	for name, body := range map[string]any{
		"absent filter": map[string]any{},
		"empty filter":  map[string]any{"filter": map[string]any{"type": "and", "filters": []any{}}},
	} {
		recorder := doJSON(t, handler, http.MethodDelete, "/api/v1/datastores/"+created.ID+"/rows", body)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d, want 422 (body: %s)", name, recorder.Code, recorder.Body)
		}
		if got := count(); got != 3 {
			t.Fatalf("%s: %d rows remain, want 3 — the refused delete removed rows", name, got)
		}
	}
}

func TestDeleteRowsWithAnUnknownOperatorRemovesNothing(t *testing.T) {
	handler, engine := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Metrics")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)
	requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"title": "keep"}}, http.StatusCreated)

	recorder := doJSON(t, handler, http.MethodDelete, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"filter": map[string]any{"type": "and", "filters": []any{
			map[string]any{"columnName": "title", "condition": "contains", "value": "keep"},
		}}})
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), "eq") {
		t.Fatalf("refusal %q does not name the supported operators", recorder.Body)
	}
	page, err := engine.List(context.Background(), "tenant-a", created.ID, datastore.RowQuery{ReturnAll: true})
	if err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if len(page.Rows) != 1 {
		t.Fatalf("%d rows remain, want 1", len(page.Rows))
	}
}

func TestRowListingCursorRoundTripAndRefusal(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Metrics")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)
	for _, title := range []string{"a", "b", "c"} {
		requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
			map[string]any{"values": map[string]any{"title": title}}, http.StatusCreated)
	}
	first := requestJSON[struct {
		Items      []rowResource `json:"items"`
		NextCursor string        `json:"nextCursor"`
	}](t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows?limit=2", nil, http.StatusOK)
	if len(first.Items) != 2 || first.NextCursor == "" {
		t.Fatalf("first page = %+v, want 2 items and a cursor", first)
	}
	second := requestJSON[struct {
		Items      []rowResource `json:"items"`
		NextCursor string        `json:"nextCursor"`
	}](t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows?limit=2&cursor="+first.NextCursor, nil, http.StatusOK)
	if len(second.Items) != 1 || second.NextCursor != "" {
		t.Fatalf("second page = %+v, want 1 item and no cursor", second)
	}
	recorder := doJSON(t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows?cursor=not-a-cursor", nil)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("bogus cursor status = %d, want 400 (body: %s)", recorder.Code, recorder.Body)
	}
}

func TestRowListingSortPagesInSortOrder(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Leaderboard")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "score", "type": "number"}, http.StatusOK)
	for _, row := range []map[string]any{
		{"title": "c", "score": 2}, {"title": "a", "score": 9}, {"title": "b", "score": 2}, {"title": "d", "score": nil},
	} {
		requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
			map[string]any{"values": row}, http.StatusCreated)
	}
	type page struct {
		Items      []rowResource `json:"items"`
		NextCursor string        `json:"nextCursor"`
	}
	base := "/api/v1/datastores/" + created.ID + "/rows?limit=3&sort=score:desc&sort=title"
	first := requestJSON[page](t, handler, http.MethodGet, base, nil, http.StatusOK)
	second := requestJSON[page](t, handler, http.MethodGet, base+"&cursor="+first.NextCursor, nil, http.StatusOK)
	var titles []string
	for _, item := range append(first.Items, second.Items...) {
		titles = append(titles, fmt.Sprint(item["title"]))
	}
	if got := strings.Join(titles, ","); got != "a,b,c,d" || second.NextCursor != "" {
		t.Fatalf("sorted pages = %s (next %q), want a,b,c,d with NULL score last", got, second.NextCursor)
	}

	// The cursor belongs to its sort: replaying it under another sort is a
	// 400 that says to restart, and a bad sort key is a 422 naming it.
	recorder := doJSON(t, handler, http.MethodGet,
		"/api/v1/datastores/"+created.ID+"/rows?limit=3&sort=title&cursor="+first.NextCursor, nil)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "start again") {
		t.Fatalf("mismatched cursor = %d %s, want 400 saying to start again", recorder.Code, recorder.Body)
	}
	for query, name := range map[string]string{"sort=nope": "nope", "sort=title:sideways": "sideways"} {
		recorder = doJSON(t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows?"+query, nil)
		if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), name) {
			t.Fatalf("%s = %d %s, want 422 naming %q", query, recorder.Code, recorder.Body, name)
		}
	}
}

// Repeated filter triples all reach the engine. The parameters used to be
// read comma-separated, so a second repeat was silently dropped and a value
// holding a comma split in two.
func TestRowListingRepeatedTriplesAllApply(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "People")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)
	for _, title := range []string{"a", "b", "Smith, John"} {
		requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
			map[string]any{"values": map[string]any{"title": title}}, http.StatusCreated)
	}
	listed := requestJSON[struct {
		Items []rowResource `json:"items"`
	}](t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows?match=any"+
		"&columnName=title&condition=eq&value=a"+
		"&columnName=title&condition=eq&value=Smith%2C+John", nil, http.StatusOK)
	var titles []string
	for _, item := range listed.Items {
		titles = append(titles, fmt.Sprint(item["title"]))
	}
	if got := strings.Join(titles, "|"); got != "a|Smith, John" {
		t.Fatalf("any-match of two triples = %q, want a|Smith, John", got)
	}
}

// select trims each row to the named columns plus the system three, and the
// count endpoint answers with the same filter parameters as the listing.
func TestRowListingSelectAndCount(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Leads")
	for _, column := range [][2]string{{"company", "string"}, {"score", "number"}, {"notes", "string"}} {
		requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
			map[string]any{"name": column[0], "type": column[1]}, http.StatusOK)
	}
	for _, row := range []map[string]any{
		{"company": "Kopi Senja", "score": 65, "notes": "call back"},
		{"company": "Toko Makmur", "score": 87, "notes": "hot"},
		{"company": "Bengkel Jaya", "score": 23, "notes": ""},
	} {
		requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
			map[string]any{"values": row}, http.StatusCreated)
	}
	base := "/api/v1/datastores/" + created.ID + "/rows"
	listed := requestJSON[struct {
		Items []rowResource `json:"items"`
	}](t, handler, http.MethodGet, base+"?select=company&select=score&sort=score:desc", nil, http.StatusOK)
	if len(listed.Items) != 3 || listed.Items[0]["company"] != "Toko Makmur" {
		t.Fatalf("selected listing = %+v, want three rows led by Toko Makmur", listed.Items)
	}
	for _, item := range listed.Items {
		if _, has := item["notes"]; has {
			t.Fatalf("row %v kept notes outside the selection", item["id"])
		}
		for _, system := range []string{"id", "createdAt", "updatedAt"} {
			if _, has := item[system]; !has {
				t.Fatalf("row %v lost %s", item["id"], system)
			}
		}
	}
	recorder := doJSON(t, handler, http.MethodGet, base+"?select=nope", nil)
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "nope") {
		t.Fatalf("select=nope = %d %s, want 422 naming nope", recorder.Code, recorder.Body)
	}

	type count struct {
		Count int64 `json:"count"`
	}
	if got := requestJSON[count](t, handler, http.MethodGet, base+"/count", nil, http.StatusOK); got.Count != 3 {
		t.Fatalf("count = %d, want 3", got.Count)
	}
	filtered := requestJSON[count](t, handler, http.MethodGet,
		base+"/count?match=all&columnName=score&condition=gte&value=60&columnName=notes&condition=neq&value=hot", nil, http.StatusOK)
	if filtered.Count != 1 {
		t.Fatalf("filtered count = %d, want 1 (Kopi Senja)", filtered.Count)
	}
	recorder = doJSON(t, handler, http.MethodGet, base+"/count?columnName=score&condition=eq", nil)
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("misaligned triples = %d %s, want 422", recorder.Code, recorder.Body)
	}
	// A row id still routes to the single-row read beside the count.
	recorder = doJSON(t, handler, http.MethodGet, base+"/1", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET rows/1 = %d %s, want 200", recorder.Code, recorder.Body)
	}
}

func TestRowFilterShapeRoundTrip(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Metrics")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "score", "type": "number"}, http.StatusOK)
	requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"title": "hello", "score": 3}}, http.StatusCreated)
	requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"title": "other", "score": 1}}, http.StatusCreated)

	updated := requestJSON[struct {
		Matched int64         `json:"matched"`
		Rows    []rowResource `json:"rows"`
	}](t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{
			"filter": map[string]any{"type": "and", "filters": []any{
				map[string]any{"columnName": "title", "condition": "eq", "value": "hello"},
			}},
			"values": map[string]any{"score": 9},
		}, http.StatusOK)
	if updated.Matched != 1 {
		t.Fatalf("matched = %d, want 1", updated.Matched)
	}
	listed := requestJSON[struct {
		Items []rowResource `json:"items"`
	}](t, handler, http.MethodGet,
		"/api/v1/datastores/"+created.ID+"/rows?match=all&columnName=score&condition=eq&value=9",
		nil, http.StatusOK)
	if len(listed.Items) != 1 || listed.Items[0]["title"] != "hello" {
		t.Fatalf("filtered list = %+v, want the updated hello row", listed.Items)
	}
}

func TestRowValidationNamesTheColumn(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Metrics")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)

	recorder := doJSON(t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"nope": "x"}})
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body: %s)", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), "nope") {
		t.Fatalf("refusal %q does not name the column", recorder.Body)
	}

	// A refused column name belongs to the Add column and rename dialogs' Name
	// field, and reads as a sentence: the two the audit quoted were a pattern
	// ("want 1-63 bytes matching ^[a-zA-Z]…") and an exact repeat described as
	// "differing only in case" (FEAT-tjcr13).
	columns := "/api/v1/datastores/" + created.ID + "/columns"
	for _, testCase := range []struct {
		name   string
		method string
		path   string
		body   map[string]any
		field  string
		says   string
	}{
		{"a space", http.MethodPost, columns, map[string]any{"name": "full name", "type": "string"}, "body.name", "Start with a letter, then use only letters, digits and underscores"},
		{"an exact repeat", http.MethodPost, columns, map[string]any{"name": "title", "type": "string"}, "body.name", "already used in this table"},
		{"a clash of case", http.MethodPost, columns, map[string]any{"name": "Title", "type": "string"}, "body.name", "upper and lower case"},
		{"a reserved word", http.MethodPost, columns, map[string]any{"name": "createdAt", "type": "string"}, "body.name", "is reserved"},
		{"an unknown type", http.MethodPost, columns, map[string]any{"name": "score", "type": "object"}, "body.type", "dateOnly, options, json or reference"},
		{"a rename to a space", http.MethodPut, columns + "/title", map[string]any{"name": "the title"}, "body.name", "Start with a letter"},
		{"a column in a new table", http.MethodPost, "/api/v1/datastores",
			map[string]any{"name": "Fresh", "columns": []map[string]any{{"name": "ok", "type": "string"}, {"name": "not ok", "type": "string"}}},
			"body.columns[1].name", "Start with a letter"},
	} {
		recorder := doJSON(t, handler, testCase.method, testCase.path, testCase.body)
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: status = %d, want 422 (body: %s)", testCase.name, recorder.Code, recorder.Body)
		}
		problem := decodeProblem(t, recorder)
		if len(problem.Errors) != 1 || problem.Errors[0].Location != testCase.field {
			t.Fatalf("%s: errors = %+v, want one located at %s", testCase.name, problem.Errors, testCase.field)
		}
		if !strings.HasPrefix(problem.Detail, "Column ") || !strings.Contains(problem.Detail, testCase.says) || problem.Errors[0].Message != problem.Detail {
			t.Errorf("%s: detail = %q, errors[0].message = %q, want one sentence that starts with the label and says %q",
				testCase.name, problem.Detail, problem.Errors[0].Message, testCase.says)
		}
		if strings.Contains(problem.Detail, "^") || strings.Contains(problem.Detail, "datastore:") {
			t.Errorf("%s: detail %q shows a pattern or a package prefix", testCase.name, problem.Detail)
		}
	}
}

func TestDatastoreEndpointsAreUnavailableWithoutAStore(t *testing.T) {
	handler := newTestServer(t, api.Deps{Tenants: fixedTenant{id: "tenant-a"}})
	for _, route := range [][2]string{
		{http.MethodGet, "/api/v1/datastores"},
		{http.MethodPost, "/api/v1/datastores"},
		{http.MethodGet, "/api/v1/datastores/datastore_x"},
	} {
		recorder := doJSON(t, handler, route[0], route[1], map[string]any{"name": "x"})
		if recorder.Code != http.StatusServiceUnavailable && !(route[0] == http.MethodGet && recorder.Code == http.StatusServiceUnavailable) {
			t.Fatalf("%s %s = %d, want 503 (body: %s)", route[0], route[1], recorder.Code, recorder.Body)
		}
	}
}

func TestEmbedSessionsAreDeniedOnDatastorePaths(t *testing.T) {
	issuer := embedIssuer(t)
	opened, engine := sharedDatastoreDB(t)
	handler := newTestServer(t, api.Deps{DB: opened, Datastores: engine, Tenants: fixedTenant{id: "tenant-a"}, EmbedIssuer: issuer})
	created := createDatastore(t, handler, "Metrics")
	_, token, err := issuer.Issue(embed.Request{
		TenantID: "tenant-a", WorkflowID: "wf_embedded",
		Scopes: []embed.Scope{embed.ScopeRead, embed.ScopeWrite, embed.ScopeRun}, Origin: hostOrigin,
	})
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	// A workflow session reaches no datastore route even fully scoped: the
	// datastore arm of permits answers only to datastore scopes, and the
	// family rule in Allows keeps workflow scopes from implying them.
	// Asserted here so a later change to permits cannot open them by
	// accident; the datastore session's own paths are proven in
	// embed_datastore_test.go.
	for _, route := range [][2]string{
		{http.MethodGet, "/api/v1/datastores"},
		{http.MethodPost, "/api/v1/datastores"},
		{http.MethodGet, "/api/v1/datastores/" + created.ID},
		{http.MethodGet, "/api/v1/datastores/" + created.ID + "/rows"},
	} {
		if got := embedRequest(t, handler, token, route[0], route[1], map[string]any{"name": "x"}); got.Code != http.StatusForbidden {
			t.Errorf("%s %s status = %d, want 403 (body: %s)", route[0], route[1], got.Code, got.Body)
		}
	}
}
func doJSON(t *testing.T, handler http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var request *http.Request
	if body != nil {
		request = httptest.NewRequest(method, path, bytes.NewReader(encoded))
		request.Header.Set("Content-Type", "application/json")
	} else {
		request = httptest.NewRequest(method, path, nil)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// A failure underneath the engine is a server fault, and it is answered as one.
//
// The review found the reverse: every error that was not one of the engine's
// own refusals became 422 carrying err.Error(), so a database failure arrived
// as a caller mistake whose message named the physical table the driver could
// not read.
//
// The table is dropped rather than faked because that is what the mapping has
// to recognise — a real driver error, from a real query — and because the
// datastore handler holds the engine itself rather than an interface.
func TestADriverFailureUnderTheEngineIsNotAnsweredAsTheCallersMistake(t *testing.T) {
	db, engine := sharedDatastoreDB(t)
	handler := newTestServer(t, api.Deps{
		DB: db, Datastores: engine, Tenants: fixedTenant{id: "tenant-a"},
	})
	created := createDatastore(t, handler, "Metrics")
	requestJSON[datastoreResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)

	// The catalogue still knows the table; the table is gone. That is the state
	// a failed migration or a restore from an older snapshot leaves behind.
	var physical string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' AND name LIKE 'ds_%'").
		Row().Scan(&physical); err != nil {
		t.Fatalf("find the physical table: %v", err)
	}
	if err := db.Exec("DROP TABLE " + physical).Error; err != nil {
		t.Fatalf("drop the physical table: %v", err)
	}

	recorder := doJSON(t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows", nil)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for a failure underneath the engine (body: %s)", recorder.Code, recorder.Body)
	}
	// The driver's text names the physical table, which is exactly what a
	// caller must not learn from a server fault.
	if strings.Contains(recorder.Body.String(), physical) || strings.Contains(recorder.Body.String(), "no such table") {
		t.Fatalf("the 500 disclosed the driver's message: %s", recorder.Body)
	}
}

// --- Datastore concurrency surfaces (FEAT-1axhdn) ---------------------------
//
// The row store is atomic per row (see internal/datastore/concurrency.go);
// these tests pin what the HTTP surface does with that: the optional
// ifUpdatedAt precondition and its 409, and the atomic increment operation.

// datastoreIDFilter is the single `id eq` filter a caller addresses one row
// with — the shape the server routes to the one-statement id upsert.
func datastoreIDFilter(rowID int64) map[string]any {
	return map[string]any{
		"type": "and",
		"filters": []any{map[string]any{
			"columnName": "id", "condition": "eq", "value": rowID,
		}},
	}
}

// datastoreNumberTable creates a table with one number column and one row,
// returning both the table and the row's id.
func datastoreNumberTable(t *testing.T, handler http.Handler, name string, value float64) (datastoreResource, int64) {
	t.Helper()
	created := createDatastore(t, handler, name)
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "n", "type": "number"}, http.StatusOK)
	row := requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"n": value}}, http.StatusCreated)
	id, ok := row["id"].(float64)
	if !ok {
		t.Fatalf("inserted row carries no numeric id: %v", row)
	}
	return created, int64(id)
}

// datastoreStamp reads one row's updatedAt exactly as a caller would before a
// conditional write: from the row the API just returned.
func datastoreStamp(t *testing.T, handler http.Handler, datastoreID string, rowID int64) string {
	t.Helper()
	row := requestJSON[rowResource](t, handler, http.MethodGet, rowPath(datastoreID, rowID), nil, http.StatusOK)
	stamp, ok := row["updatedAt"].(string)
	if !ok || stamp == "" {
		t.Fatalf("row %d carries no updatedAt string: %v", rowID, row)
	}
	return stamp
}

func rowPath(datastoreID string, rowID int64) string {
	return fmt.Sprintf("/api/v1/datastores/%s/rows/%d", datastoreID, rowID)
}

// problemBody is the error document huma serves beside a status.
type problemBody struct {
	Detail string `json:"detail"`
	Errors []struct {
		Message  string `json:"message"`
		Location string `json:"location"`
		Value    string `json:"value"`
	} `json:"errors"`
}

func decodeProblem(t *testing.T, recorder *httptest.ResponseRecorder) problemBody {
	t.Helper()
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/problem+json") {
		t.Fatalf("Content-Type = %q, want application/problem+json (body: %s)", got, recorder.Body)
	}
	var problem problemBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &problem); err != nil {
		t.Fatalf("decode problem document = %v (body: %s)", err, recorder.Body)
	}
	return problem
}

func TestStaleIfUpdatedAtIsRefusedWithTheCurrentStamp(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created, rowID := datastoreNumberTable(t, handler, "Metrics", 1)
	stale := datastoreStamp(t, handler, created.ID, rowID)

	// The first conditional write is against the stamp the read returned, so
	// it lands.
	winner := requestJSON[map[string]any](t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"filter": datastoreIDFilter(rowID), "values": map[string]any{"n": 2}, "ifUpdatedAt": stale},
		http.StatusOK)
	rows, _ := winner["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("conditional update returned %+v, want the one row it wrote", winner)
	}

	// The second reuses the same stamp: the row moved, so it is refused
	// rather than overwriting the winner.
	recorder := doJSON(t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"filter": datastoreIDFilter(rowID), "values": map[string]any{"n": 3}, "ifUpdatedAt": stale})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("stale conditional update = %d, want 409 (body: %s)", recorder.Code, recorder.Body)
	}
	problem := decodeProblem(t, recorder)
	if len(problem.Errors) != 1 {
		t.Fatalf("problem errors = %+v, want exactly one", problem.Errors)
	}
	if problem.Errors[0].Location != "body.ifUpdatedAt" {
		t.Errorf("errors[0].location = %q, want body.ifUpdatedAt", problem.Errors[0].Location)
	}
	// The stamp rides in errors[0].value so a caller retries without a
	// second read: it must be the row's current updatedAt.
	reported, err := time.Parse(time.RFC3339Nano, problem.Errors[0].Value)
	if err != nil {
		t.Fatalf("errors[0].value = %q, want an RFC3339 stamp: %v", problem.Errors[0].Value, err)
	}
	current, err := time.Parse(time.RFC3339Nano, datastoreStamp(t, handler, created.ID, rowID))
	if err != nil {
		t.Fatalf("row updatedAt is not RFC3339: %v", err)
	}
	if !reported.Equal(current) {
		t.Errorf("errors[0].value = %s, want the row's current stamp %s", reported, current)
	}

	row := requestJSON[rowResource](t, handler, http.MethodGet, rowPath(created.ID, rowID), nil, http.StatusOK)
	if row["n"] != 2.0 {
		t.Errorf("n = %v, want the winner's 2 — the stale write was not refused", row["n"])
	}
}

func TestStaleIfUpdatedAtIsRefusedOnDelete(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created, rowID := datastoreNumberTable(t, handler, "Metrics", 1)
	stale := datastoreStamp(t, handler, created.ID, rowID)
	requestJSON[map[string]any](t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"filter": datastoreIDFilter(rowID), "values": map[string]any{"n": 2}, "ifUpdatedAt": stale},
		http.StatusOK)

	recorder := doJSON(t, handler, http.MethodDelete, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"filter": datastoreIDFilter(rowID), "ifUpdatedAt": stale})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("stale conditional delete = %d, want 409 (body: %s)", recorder.Code, recorder.Body)
	}
	problem := decodeProblem(t, recorder)
	if len(problem.Errors) != 1 || problem.Errors[0].Location != "body.ifUpdatedAt" {
		t.Fatalf("problem = %+v, want one error located at body.ifUpdatedAt", problem.Errors)
	}
	if _, err := time.Parse(time.RFC3339Nano, problem.Errors[0].Value); err != nil {
		t.Errorf("errors[0].value = %q, want an RFC3339 stamp: %v", problem.Errors[0].Value, err)
	}
	// The row is still there, with the winner's value.
	row := requestJSON[rowResource](t, handler, http.MethodGet, rowPath(created.ID, rowID), nil, http.StatusOK)
	if row["n"] != 2.0 {
		t.Errorf("n = %v, want 2 — the refused delete removed the row", row["n"])
	}

	// With the current stamp the same delete lands.
	current := datastoreStamp(t, handler, created.ID, rowID)
	requestJSON[map[string]any](t, handler, http.MethodDelete, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"filter": datastoreIDFilter(rowID), "ifUpdatedAt": current}, http.StatusOK)
	if recorder := doJSON(t, handler, http.MethodGet, rowPath(created.ID, rowID), nil); recorder.Code != http.StatusNotFound {
		t.Errorf("row after the conditional delete = %d, want 404 (body: %s)", recorder.Code, recorder.Body)
	}
}

func TestIfUpdatedAtNeedsExactlyOneRow(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created, rowID := datastoreNumberTable(t, handler, "Metrics", 1)
	requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"n": 1}}, http.StatusCreated)
	stamp := datastoreStamp(t, handler, created.ID, rowID)

	// A bulk conditional write has no sane partial-application story, so the
	// handler refuses a filter that matches more than one row.
	filter := map[string]any{"type": "and", "filters": []any{
		map[string]any{"columnName": "n", "condition": "eq", "value": 1},
	}}
	for name, recorder := range map[string]*httptest.ResponseRecorder{
		"update": doJSON(t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/rows",
			map[string]any{"filter": filter, "values": map[string]any{"n": 2}, "ifUpdatedAt": stamp}),
		"delete": doJSON(t, handler, http.MethodDelete, "/api/v1/datastores/"+created.ID+"/rows",
			map[string]any{"filter": filter, "ifUpdatedAt": stamp}),
	} {
		if recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s over two rows = %d, want 422 (body: %s)", name, recorder.Code, recorder.Body)
		}
		if !strings.Contains(recorder.Body.String(), "exactly one") {
			t.Errorf("%s refusal = %s, want it to name the single-row requirement", name, recorder.Body)
		}
	}
	// Nothing was written: both rows still hold 1.
	for _, id := range []int64{rowID, rowID + 1} {
		row := requestJSON[rowResource](t, handler, http.MethodGet, rowPath(created.ID, id), nil, http.StatusOK)
		if row["n"] != 1.0 {
			t.Errorf("row %d n = %v, want the refused write to leave 1", id, row["n"])
		}
	}
}

func TestUpdateWithoutIfUpdatedAtStaysLastWriterWins(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created, rowID := datastoreNumberTable(t, handler, "Metrics", 1)

	// The ordinary write stays unconditional: no read, no stamp, no refusal.
	for _, value := range []float64{2, 3} {
		requestJSON[map[string]any](t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/rows",
			map[string]any{"filter": datastoreIDFilter(rowID), "values": map[string]any{"n": value}}, http.StatusOK)
	}
	row := requestJSON[rowResource](t, handler, http.MethodGet, rowPath(created.ID, rowID), nil, http.StatusOK)
	if row["n"] != 3.0 {
		t.Errorf("n = %v, want the last writer's 3", row["n"])
	}
}

func TestIncrementRowsIsAtomicOverHTTP(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created, rowID := datastoreNumberTable(t, handler, "Counters", 0)

	const writers = 10
	statuses := make([]int, writers)
	amounts := make([]float64, writers)
	payload, err := json.Marshal(map[string]any{
		"filter": datastoreIDFilter(rowID), "column": "n", "amount": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	for writer := range writers {
		writer := writer
		wait.Add(1)
		go func() {
			defer wait.Done()
			request := httptest.NewRequest(http.MethodPost,
				"/api/v1/datastores/"+created.ID+"/rows/increment", bytes.NewReader(payload))
			request.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			statuses[writer] = recorder.Code
			var body struct {
				Rows []struct {
					N float64 `json:"n"`
				} `json:"rows"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err == nil && len(body.Rows) == 1 {
				amounts[writer] = body.Rows[0].N
			}
		}()
	}
	wait.Wait()
	for writer, status := range statuses {
		if status != http.StatusOK {
			t.Fatalf("increment %d = %d, want 200", writer, status)
		}
	}
	// Ten concurrent increments of one row land ten times, and each caller
	// reads its own post-image: the ten values are exactly 1..10.
	seen := make(map[float64]bool, writers)
	for _, amount := range amounts {
		seen[amount] = true
	}
	if len(seen) != writers {
		t.Fatalf("increment returned %v, want each of 1..%d exactly once", amounts, writers)
	}
	for want := 1.0; want <= writers; want++ {
		if !seen[want] {
			t.Fatalf("increment returned %v, want every value in 1..%d", amounts, writers)
		}
	}
	row := requestJSON[rowResource](t, handler, http.MethodGet, rowPath(created.ID, rowID), nil, http.StatusOK)
	if row["n"] != float64(writers) {
		t.Errorf("n = %v after %d concurrent increments, want %d", row["n"], writers, writers)
	}

	// A missing amount counts as one, and a negative amount subtracts.
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows/increment",
		map[string]any{"filter": datastoreIDFilter(rowID), "column": "n"}, http.StatusOK)
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows/increment",
		map[string]any{"filter": datastoreIDFilter(rowID), "column": "n", "amount": -3}, http.StatusOK)
	row = requestJSON[rowResource](t, handler, http.MethodGet, rowPath(created.ID, rowID), nil, http.StatusOK)
	if row["n"] != float64(writers-2) {
		t.Errorf("n = %v after a default and a negative increment, want %d", row["n"], writers-2)
	}
}

func TestIncrementRowsRefusesWhatItCannotDo(t *testing.T) {
	db, engine := sharedDatastoreDB(t)
	tenantA := newTestServer(t, api.Deps{DB: db, Datastores: engine, Tenants: fixedTenant{id: "tenant-a"}})
	tenantB := newTestServer(t, api.Deps{DB: db, Datastores: engine, Tenants: fixedTenant{id: "tenant-b"}})
	created, rowID := datastoreNumberTable(t, tenantA, "Counters", 0)
	// A second table carries a string column, which no increment can add to.
	textual := createDatastore(t, tenantA, "Notes")
	requestJSON[map[string]any](t, tenantA, http.MethodPost, "/api/v1/datastores/"+textual.ID+"/columns",
		map[string]any{"name": "title", "type": "string"}, http.StatusOK)
	textRow := requestJSON[rowResource](t, tenantA, http.MethodPost, "/api/v1/datastores/"+textual.ID+"/rows",
		map[string]any{"values": map[string]any{"title": "a"}}, http.StatusCreated)
	textRowID := int64(textRow["id"].(float64))

	for name, test := range map[string]struct {
		handler  http.Handler
		path     string
		body     map[string]any
		wantCode int
	}{
		"empty filter": {tenantA, "/api/v1/datastores/" + created.ID + "/rows/increment",
			map[string]any{"filter": map[string]any{"type": "and", "filters": []any{}}, "column": "n", "amount": 1},
			http.StatusUnprocessableEntity},
		"string column": {tenantA, "/api/v1/datastores/" + textual.ID + "/rows/increment",
			map[string]any{"filter": datastoreIDFilter(textRowID), "column": "title", "amount": 1},
			http.StatusUnprocessableEntity},
		"unknown datastore": {tenantA, "/api/v1/datastores/datastore_missing/rows/increment",
			map[string]any{"filter": datastoreIDFilter(rowID), "column": "n", "amount": 1},
			http.StatusNotFound},
		"foreign datastore": {tenantB, "/api/v1/datastores/" + created.ID + "/rows/increment",
			map[string]any{"filter": datastoreIDFilter(rowID), "column": "n", "amount": 1},
			http.StatusNotFound},
	} {
		recorder := doJSON(t, test.handler, http.MethodPost, test.path, test.body)
		if recorder.Code != test.wantCode {
			t.Errorf("%s = %d, want %d (body: %s)", name, recorder.Code, test.wantCode, recorder.Body)
		}
	}
	row := requestJSON[rowResource](t, tenantA, http.MethodGet, rowPath(created.ID, rowID), nil, http.StatusOK)
	if row["n"] != 0.0 {
		t.Errorf("n = %v, want the refused increments to leave 0", row["n"])
	}
}

func TestUpsertOnIDCreatesThenUpdatesOverHTTP(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Addresses")
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "n", "type": "number"}, http.StatusOK)

	first := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows/upsert",
		map[string]any{"filter": datastoreIDFilter(50), "values": map[string]any{"n": 1}}, http.StatusOK)
	if first["inserted"] != true {
		t.Fatalf("upsert on a missing id = %+v, want inserted true", first)
	}
	rows, _ := first["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("upsert on a missing id returned %+v, want the created row", first)
	}
	if row, _ := rows[0].(map[string]any); row["id"] != 50.0 {
		t.Fatalf("upsert created %v, want id 50 — the id is the address", rows[0])
	}

	second := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows/upsert",
		map[string]any{"filter": datastoreIDFilter(50), "values": map[string]any{"n": 2}}, http.StatusOK)
	if second["inserted"] != false {
		t.Fatalf("second upsert on id 50 = %+v, want inserted false", second)
	}
	rows, _ = second["rows"].([]any)
	if row, _ := rows[0].(map[string]any); row["n"] != 2.0 {
		t.Fatalf("second upsert = %v, want n 2", rows[0])
	}

	// An id past the explicit-id bound cannot be honoured, so it is refused
	// rather than silently retargeted — and the table still takes plain
	// inserts afterwards, which is what the bound protects.
	recorder := doJSON(t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows/upsert",
		map[string]any{"filter": datastoreIDFilter(9223372036854775807), "values": map[string]any{"n": 3}})
	if recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upsert on an unbounded id = %d, want 422 (body: %s)", recorder.Code, recorder.Body)
	}
	requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"n": 4}}, http.StatusCreated)
}

func TestDatastoreOperationDescriptionsStateTheirConcurrency(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	recorder := doJSON(t, handler, http.MethodGet, "/api/openapi.json", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /api/openapi.json = %d, want 200 (body: %s)", recorder.Code, recorder.Body)
	}
	var document struct {
		Paths map[string]map[string]struct {
			Description string `json:"description"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &document); err != nil {
		t.Fatalf("decode the OpenAPI document = %v", err)
	}
	description := func(path, method string) string {
		t.Helper()
		operations, found := document.Paths[path]
		if !found {
			t.Fatalf("the document has no path %q", path)
		}
		operation, found := operations[method]
		if !found {
			t.Fatalf("the document has no %s %s", method, path)
		}
		return operation.Description
	}
	for _, test := range []struct {
		path, method string
		phrases      []string
	}{
		{"/api/v1/datastores/{id}/rows", "put", []string{
			"One statement, atomic per row on both drivers", "no row lock is taken",
			"ifUpdatedAt", "409", "errors[0].value",
		}},
		{"/api/v1/datastores/{id}/rows", "delete", []string{
			"One statement, atomic per row on both drivers", "no row lock is taken",
			"ifUpdatedAt", "409", "errors[0].value",
		}},
		{"/api/v1/datastores/{id}/rows/upsert", "post", []string{
			"ON CONFLICT", "9007199254740991", "read-then-write in no single transaction",
			"unique column",
			"uses increment",
		}},
		{"/api/v1/datastores/{id}/rows/increment", "post", []string{
			"one statement", "atomic per row on both drivers", "A NULL cell counts as zero",
			"Concurrent increments never lose a write",
		}},
	} {
		got := description(test.path, test.method)
		for _, phrase := range test.phrases {
			if !strings.Contains(got, phrase) {
				t.Errorf("%s %s description lacks %q: %s", test.method, test.path, phrase, got)
			}
		}
	}
}

func TestUniqueColumnsOverHTTP(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Customers")
	column := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "email", "type": "string", "unique": true}, http.StatusOK)
	if column["unique"] != true {
		t.Fatalf("add column = %+v, want unique true", column)
	}
	requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns",
		map[string]any{"name": "tier", "type": "string"}, http.StatusOK)
	read := requestJSON[map[string]any](t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID, nil, http.StatusOK)
	columns, _ := read["columns"].([]any)
	if len(columns) != 2 || columns[0].(map[string]any)["unique"] != true || columns[1].(map[string]any)["unique"] != nil {
		t.Fatalf("columns = %+v, want email unique and tier without the flag", read["columns"])
	}

	requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"email": "ada@example.com"}}, http.StatusCreated)
	recorder := doJSON(t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"email": "ada@example.com"}})
	if recorder.Code != http.StatusConflict {
		t.Fatalf("repeat insert = %d, want 409 (body: %s)", recorder.Code, recorder.Body)
	}
	problem := decodeProblem(t, recorder)
	if len(problem.Errors) != 1 || problem.Errors[0].Location != "body.email" || strings.Contains(problem.Detail, "datastore:") {
		t.Fatalf("problem = %+v, want one error at body.email with no engine prefix", problem)
	}

	filter := map[string]any{"type": "and", "filters": []any{map[string]any{"columnName": "email", "condition": "eq", "value": "bo@example.com"}}}
	first := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows/upsert",
		map[string]any{"filter": filter, "values": map[string]any{"tier": "free"}}, http.StatusOK)
	second := requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows/upsert",
		map[string]any{"filter": filter, "values": map[string]any{"tier": "pro"}}, http.StatusOK)
	if first["inserted"] != true || second["inserted"] != false {
		t.Fatalf("upserts = %+v then %+v, want an insert then an update", first, second)
	}

	// tier repeats nothing yet, then does: making it unique is refused and
	// changes nothing, and works once the repeat is gone.
	requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"tier": "pro"}}, http.StatusCreated)
	recorder = doJSON(t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/columns/tier/unique", map[string]any{"unique": true})
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "cannot be made unique") {
		t.Fatalf("unique over repeats = %d %s, want 409 naming the repeats", recorder.Code, recorder.Body)
	}
	off := requestJSON[map[string]any](t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/columns/email/unique",
		map[string]any{"unique": false}, http.StatusOK)
	if off["name"] != "email" || off["unique"] != nil {
		t.Fatalf("unique off = %+v, want email without the flag", off)
	}
	requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"values": map[string]any{"email": "ada@example.com"}}, http.StatusCreated)
	if recorder := doJSON(t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/columns/nope/unique", map[string]any{"unique": true}); recorder.Code != http.StatusUnprocessableEntity && recorder.Code != http.StatusNotFound {
		t.Fatalf("unknown column = %d, want 404 or 422 (body: %s)", recorder.Code, recorder.Body)
	}
}

// A filter with a nested group reaches the engine through the JSON body:
// status = open AND (tier = pro OR seats > 10), then a group too deep is a 422.
func TestFilterGroupsOverHTTP(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	created := createDatastore(t, handler, "Accounts")
	for _, col := range []map[string]any{{"name": "status", "type": "string"}, {"name": "tier", "type": "string"}, {"name": "seats", "type": "number"}} {
		requestJSON[map[string]any](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/columns", col, http.StatusOK)
	}
	for _, values := range []map[string]any{
		{"status": "open", "tier": "pro", "seats": 2},
		{"status": "open", "tier": "free", "seats": 50},
		{"status": "open", "tier": "free", "seats": 3},
		{"status": "closed", "tier": "pro", "seats": 99},
	} {
		requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+created.ID+"/rows", map[string]any{"values": values}, http.StatusCreated)
	}
	cond := func(column, op string, value any) map[string]any {
		return map[string]any{"columnName": column, "condition": op, "value": value}
	}
	filter := map[string]any{
		"type":    "and",
		"filters": []any{cond("status", "eq", "open")},
		"groups":  []any{map[string]any{"type": "or", "filters": []any{cond("tier", "eq", "pro"), cond("seats", "gt", 10)}}},
	}
	encoded, _ := json.Marshal(filter)
	query := "?filter=" + url.QueryEscape(string(encoded))
	listed := requestJSON[map[string]any](t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows"+query, nil, http.StatusOK)
	if rows, _ := listed["items"].([]any); len(rows) != 2 {
		t.Fatalf("list through filter = %+v, want the two open rows that are pro or big", listed)
	}
	if count := requestJSON[map[string]any](t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows/count"+query, nil, http.StatusOK); count["count"] != float64(2) {
		t.Fatalf("count through filter = %+v, want 2", count)
	}
	for _, bad := range []string{
		query + "&columnName=status&condition=eq&value=open",
		"?filter=" + url.QueryEscape(`{"type":"and","filters":[],"group":[]}`),
		"?filter=not-json",
	} {
		if recorder := doJSON(t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows"+bad, nil); recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("list %s = %d %s, want 422", bad, recorder.Code, recorder.Body)
		}
	}

	updated := requestJSON[map[string]any](t, handler, http.MethodPut, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"filter": filter, "values": map[string]any{"status": "flagged"}}, http.StatusOK)
	if updated["matched"] != float64(2) {
		t.Fatalf("update = %+v, want 2 matched", updated)
	}
	deleted := requestJSON[map[string]any](t, handler, http.MethodDelete, "/api/v1/datastores/"+created.ID+"/rows",
		map[string]any{"filter": map[string]any{"type": "or", "filters": nil, "groups": []any{map[string]any{"type": "and", "filters": []any{cond("status", "eq", "flagged")}}}}}, http.StatusOK)
	if deleted["deleted"] != float64(2) {
		t.Fatalf("delete = %+v, want 2 deleted", deleted)
	}

	deep := map[string]any{"type": "and", "filters": []any{cond("status", "eq", "open")}}
	for i := 0; i < 5; i++ {
		deep = map[string]any{"type": "or", "filters": []any{cond("status", "eq", "open")}, "groups": []any{deep}}
	}
	recorder := doJSON(t, handler, http.MethodDelete, "/api/v1/datastores/"+created.ID+"/rows", map[string]any{"filter": deep})
	if recorder.Code != http.StatusUnprocessableEntity && recorder.Code != http.StatusBadRequest {
		t.Fatalf("too deep = %d %s, want a client error", recorder.Code, recorder.Body)
	}
	empty := map[string]any{"type": "and", "filters": nil, "groups": []any{map[string]any{"type": "or", "filters": nil}}}
	recorder = doJSON(t, handler, http.MethodDelete, "/api/v1/datastores/"+created.ID+"/rows", map[string]any{"filter": empty})
	if recorder.Code < 400 || recorder.Code >= 500 {
		t.Fatalf("empty groups = %d %s, want a client error that deletes nothing", recorder.Code, recorder.Body)
	}
	if count := requestJSON[map[string]any](t, handler, http.MethodGet, "/api/v1/datastores/"+created.ID+"/rows/count", nil, http.StatusOK); count["count"] != float64(2) {
		t.Fatalf("count after refusals = %+v, want 2 rows left", count)
	}
}

// The data table grid's search box (FEAT-9ep5pw) moved from the repeated
// filter triples (match=any, one ilike per text column, each value a JSON
// string) to one JSON filter: an OR group of the same ilike conditions,
// nested under AND beside the reader's own conditions. The rows the search
// finds must not change with the wire shape, on a table with text columns
// and on the dashboard's fallback for a table with none, where every user
// column is searched.
func TestGridSearchFilterMatchesTheTriplesItReplaced(t *testing.T) {
	handler, _ := newDatastoreAPI(t, "tenant-a")
	accounts := createDatastoreWithColumns(t, handler, "Accounts", [2]string{"email", "string"}, [2]string{"company", "string"}, [2]string{"seats", "number"})
	for _, values := range []map[string]any{
		{"email": "ada@acme.test", "company": "Analytical", "seats": 2},
		{"email": "grace@navy.test", "company": "ACME Corp", "seats": 50},
		{"email": "linus@kernel.test", "company": "Kernel", "seats": 7},
		{"email": "nobody@nowhere.test", "seats": 70},
	} {
		requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+accounts.ID+"/rows", map[string]any{"values": values}, http.StatusCreated)
	}
	numbers := createDatastoreWithColumns(t, handler, "Numbers", [2]string{"seats", "number"})
	for _, seats := range []int{7, 17, 70, 8} {
		requestJSON[rowResource](t, handler, http.MethodPost, "/api/v1/datastores/"+numbers.ID+"/rows", map[string]any{"values": map[string]any{"seats": seats}}, http.StatusCreated)
	}

	ids := func(path string) []float64 {
		t.Helper()
		listed := requestJSON[map[string]any](t, handler, http.MethodGet, path, nil, http.StatusOK)
		items, _ := listed["items"].([]any)
		out := make([]float64, 0, len(items))
		for _, item := range items {
			out = append(out, item.(map[string]any)["id"].(float64))
		}
		return out
	}
	triples := func(id, term string, columns ...string) string {
		query := url.Values{"match": {"any"}}
		for _, column := range columns {
			quoted, _ := json.Marshal("%" + term + "%")
			query.Add("columnName", column)
			query.Add("condition", "ilike")
			query.Add("value", string(quoted))
		}
		return "/api/v1/datastores/" + id + "/rows?" + query.Encode()
	}
	grid := func(id string, filter map[string]any) string {
		encoded, _ := json.Marshal(filter)
		return "/api/v1/datastores/" + id + "/rows?filter=" + url.QueryEscape(string(encoded))
	}
	search := func(term string, columns ...string) map[string]any {
		conditions := make([]any, 0, len(columns))
		for _, column := range columns {
			conditions = append(conditions, map[string]any{"columnName": column, "condition": "ilike", "value": "%" + term + "%"})
		}
		return map[string]any{"type": "or", "filters": conditions}
	}

	for _, tc := range []struct {
		name    string
		id      string
		term    string
		columns []string
		want    []float64
	}{
		// Case-insensitive on both drivers, across both text columns.
		{"text columns", accounts.ID, "acme", []string{"email", "company"}, []float64{1, 2}},
		{"no match", accounts.ID, "zzz", []string{"email", "company"}, []float64{}},
		// A table with no text column searches its number column as text.
		{"number fallback", numbers.ID, "7", []string{"seats"}, []float64{1, 2, 3}},
	} {
		old := ids(triples(tc.id, tc.term, tc.columns...))
		got := ids(grid(tc.id, search(tc.term, tc.columns...)))
		if !slices.Equal(old, tc.want) || !slices.Equal(got, tc.want) {
			t.Errorf("%s: triples found %v, the grid's filter found %v, want %v", tc.name, old, got, tc.want)
		}
	}

	// The search beside a condition of the reader's: AND of the two groups.
	both := map[string]any{
		"type":    "and",
		"filters": []any{},
		"groups": []any{
			map[string]any{"type": "and", "filters": []any{map[string]any{"columnName": "seats", "condition": "gt", "value": 10}}},
			search("acme", "email", "company"),
		},
	}
	if got := ids(grid(accounts.ID, both)); !slices.Equal(got, []float64{2}) {
		t.Errorf("search AND seats > 10 = %v, want [2]", got)
	}
	encoded, _ := json.Marshal(both)
	if count := requestJSON[map[string]any](t, handler, http.MethodGet, "/api/v1/datastores/"+accounts.ID+"/rows/count?filter="+url.QueryEscape(string(encoded)), nil, http.StatusOK); count["count"] != float64(1) {
		t.Errorf("count of search AND seats > 10 = %v, want 1", count)
	}
}
