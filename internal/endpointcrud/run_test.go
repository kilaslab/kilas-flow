package endpointcrud_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/endpointcrud"
	"github.com/kilaslab/kilas-flow/internal/endpoints"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/webhook"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// server is a generated API served the way composition serves endpoints:
// the endpoint router over the webhook pipeline, with a worker running the
// queue while each request waits for its Respond node.
type server struct {
	router  http.Handler
	base    string
	runtime *engine.Service
	store   *datastore.Engine
	table   string
	keys    *repository.GORMEndpointKeyStore
	// key, when set, is sent as the caller's API key.
	key string
}

// products is the table most tests serve.
var products = []datastore.ColumnInput{
	{Name: "sku", Type: "string", Unique: true},
	{Name: "qty", Type: "number"},
	{Name: "paid", Type: "boolean"},
}

func serve(t *testing.T, options endpointcrud.Options) server {
	t.Helper()
	return serveTable(t, options, products, nil)
}

// serveTable serves a table of the given columns. edit, when set, changes the
// generated workflow before it is saved, to reach a branch no request can.
func serveTable(t *testing.T, options endpointcrud.Options, columns []datastore.ColumnInput, edit func(*workflow.Document)) server {
	t.Helper()
	return serveTableWith(t, options, func(*datastore.Engine) []datastore.ColumnInput { return columns }, edit)
}

// serveTableWith is serveTable with columns chosen once the store exists, so
// a reference column can point into a table made first.
func serveTableWith(t *testing.T, options endpointcrud.Options, columnsOf func(*datastore.Engine) []datastore.ColumnInput, edit func(*workflow.Document)) server {
	t.Helper()
	ctx := context.Background()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(ctx, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "crud.db")}, discard)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, discard); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	store, err := datastore.NewEngine(db, "")
	if err != nil {
		t.Fatalf("NewEngine() error = %v", err)
	}
	files, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	store.SetFileStorage(files, 0, nil)
	tenant := repository.TenantScope{ID: repository.DefaultTenantID}
	table, err := store.Create(ctx, tenant.ID, "Products", columnsOf(store))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, safehttp.DefaultPolicy(), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil,
		nodes.WithDatastoreEngine(store)); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	key := make([]byte, credentials.KeySize)
	cipher, err := credentials.NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher() error = %v", err)
	}
	workflows := repository.NewWorkflowStore(db.DB).WithWebhooks(webhook.Extract(registry, nodes.WebhookPath))
	credentialStore := repository.NewCredentialStore(db.DB, cipher)
	broker := events.NewBroker(events.BrokerOptions{})
	runtime, err := engine.NewService(engine.ServiceDeps{
		Executions: repository.NewExecutionStore(db.DB), Catalog: registry, Runner: engine.NewRunner(executors),
		Credentials: credentialStore, WorkerID: "crud-test", DefaultTimeout: 5 * time.Second, Events: broker,
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	triggers := webhook.NewRegistry()
	if err := nodes.RegisterTriggerKinds(triggers); err != nil {
		t.Fatalf("RegisterTriggerKinds() error = %v", err)
	}
	handler := webhook.NewHandler(workflows, runtime, credentialStore, broker,
		webhook.Limits{MaxBodyBytes: 4096, ResponseTimeout: 5 * time.Second}).WithTriggers(triggers)
	keys := repository.NewEndpointKeyStore(db.DB)
	handler.WithEndpointKeys(keys, nil)

	definition, err := store.GetDatastore(ctx, tenant.ID, table.ID)
	if err != nil {
		t.Fatalf("GetDatastore() error = %v", err)
	}
	document, err := endpointcrud.Build(*definition, options)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if edit != nil {
		edit(&document)
	}
	stored, err := workflows.SaveDraft(ctx, tenant, document)
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	if _, err := workflows.Activate(ctx, tenant, stored.ID, registry); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	handle, err := workflows.EndpointHandle(ctx, tenant)
	if err != nil {
		t.Fatalf("EndpointHandle() error = %v", err)
	}
	return server{
		router:  endpoints.NewRouter(workflows, handler, webhook.ApplyCORS),
		base:    "/endpoints/" + handle,
		runtime: runtime,
		store:   store,
		table:   table.ID,
		keys:    keys,
	}
}

type answer struct {
	status int
	header http.Header
	body   []byte
}

func (a answer) object(t *testing.T) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(a.body, &value); err != nil {
		t.Fatalf("body %q is not a JSON object: %v", a.body, err)
	}
	return value
}

// call sends one request and runs the queue until it is answered.
func (s server) call(t *testing.T, method, path, body string, want int) answer {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, s.base+path, reader)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if s.key != "" {
		request.Header.Set("X-API-Key", s.key)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if worked, _ := s.runtime.RunOnce(context.Background()); !worked {
				time.Sleep(2 * time.Millisecond)
			}
		}
	}()
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	close(stop)
	<-done
	if recorder.Code != want {
		t.Fatalf("%s %s = %d %s, want %d", method, path, recorder.Code, recorder.Body, want)
	}
	return answer{status: recorder.Code, header: recorder.Header(), body: recorder.Body.Bytes()}
}

func idOf(t *testing.T, row map[string]any) int {
	t.Helper()
	id, ok := row["id"].(float64)
	if !ok || id < 1 {
		t.Fatalf("row %v has no id", row)
	}
	return int(id)
}

func path(format string, id int) string { return strings.Replace(format, "{id}", itoa(id), 1) }

func itoa(value int) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func expectProblem(t *testing.T, got answer, status int) map[string]any {
	t.Helper()
	if contentType := got.header.Get("Content-Type"); !strings.HasPrefix(contentType, "application/problem+json") {
		t.Errorf("Content-Type = %q, want application/problem+json", contentType)
	}
	problem := got.object(t)
	if problem["status"] != float64(status) {
		t.Errorf("problem = %v, want status %d", problem, status)
	}
	return problem
}

func TestTheGeneratedAPIServesEveryOperation(t *testing.T) {
	api := serve(t, endpointcrud.Options{Authentication: endpointcrud.AuthNone})

	// An empty table lists as an empty page, not a missing answer.
	empty := api.call(t, http.MethodGet, "/v1/products", "", http.StatusOK).object(t)
	if items, _ := empty["items"].([]any); len(items) != 0 || empty["next"] != nil {
		t.Errorf("empty list = %v, want no items and no next", empty)
	}

	first := api.call(t, http.MethodPost, "/v1/products", `{"sku":"A-1","qty":3,"paid":true}`, http.StatusCreated).object(t)
	if first["sku"] != "A-1" || first["qty"] != float64(3) || first["paid"] != true {
		t.Errorf("created = %v", first)
	}
	firstID := idOf(t, first)
	// A column left out is simply empty.
	second := api.call(t, http.MethodPost, "/v1/products", `{"sku":"B-2"}`, http.StatusCreated).object(t)
	secondID := idOf(t, second)
	api.call(t, http.MethodPost, "/v1/products", `{"sku":"C-3","qty":0}`, http.StatusCreated)

	got := api.call(t, http.MethodGet, path("/v1/products/{id}", firstID), "", http.StatusOK).object(t)
	if idOf(t, got) != firstID || got["sku"] != "A-1" {
		t.Errorf("get = %v", got)
	}

	// Pages follow id order and hand on where the next one starts.
	page := api.call(t, http.MethodGet, "/v1/products?limit=2", "", http.StatusOK).object(t)
	items, _ := page["items"].([]any)
	if len(items) != 2 || idOf(t, items[0].(map[string]any)) != firstID || page["next"] != float64(secondID) {
		t.Fatalf("first page = %v, want ids %d and %d with next %d", page, firstID, secondID, secondID)
	}
	rest := api.call(t, http.MethodGet, "/v1/products?limit=2&after="+itoa(secondID), "", http.StatusOK).object(t)
	if items, _ := rest["items"].([]any); len(items) != 1 || items[0].(map[string]any)["sku"] != "C-3" || rest["next"] != nil {
		t.Errorf("last page = %v, want C-3 alone and no next", rest)
	}

	// PATCH changes only what it names.
	changed := api.call(t, http.MethodPatch, path("/v1/products/{id}", firstID), `{"qty":7}`, http.StatusOK).object(t)
	if changed["qty"] != float64(7) || changed["sku"] != "A-1" || changed["paid"] != true {
		t.Errorf("patched = %v, want qty 7 and the rest unchanged", changed)
	}
	if again := api.call(t, http.MethodGet, path("/v1/products/{id}", firstID), "", http.StatusOK).object(t); again["qty"] != float64(7) {
		t.Errorf("after patch = %v", again)
	}

	deleted := api.call(t, http.MethodDelete, path("/v1/products/{id}", secondID), "", http.StatusNoContent)
	if len(deleted.body) != 0 {
		t.Errorf("204 body = %q", deleted.body)
	}
	expectProblem(t, api.call(t, http.MethodGet, path("/v1/products/{id}", secondID), "", http.StatusNotFound), 404)
	expectProblem(t, api.call(t, http.MethodDelete, path("/v1/products/{id}", secondID), "", http.StatusNotFound), 404)
	expectProblem(t, api.call(t, http.MethodPatch, path("/v1/products/{id}", secondID), `{"qty":1}`, http.StatusNotFound), 404)
}

func TestTheGeneratedAPIRefusesBadWrites(t *testing.T) {
	api := serve(t, endpointcrud.Options{Authentication: endpointcrud.AuthNone})
	row := api.call(t, http.MethodPost, "/v1/products", `{"sku":"A-1"}`, http.StatusCreated).object(t)
	other := api.call(t, http.MethodPost, "/v1/products", `{"sku":"B-2"}`, http.StatusCreated).object(t)

	// A value a unique column already holds is a conflict, on create and on
	// change, and the answer says nothing of the table or its columns.
	for _, attempt := range []struct{ method, path, body string }{
		{http.MethodPost, "/v1/products", `{"sku":"A-1"}`},
		{http.MethodPatch, path("/v1/products/{id}", idOf(t, other)), `{"sku":"A-1"}`},
	} {
		problem := expectProblem(t, api.call(t, attempt.method, attempt.path, attempt.body, http.StatusConflict), 409)
		if detail, _ := problem["detail"].(string); strings.Contains(detail, "Products") || strings.Contains(detail, "sku") {
			t.Errorf("%s detail %q names the table or column", attempt.method, detail)
		}
	}

	// Requests the schemas refuse never reach the table.
	for _, attempt := range []struct{ method, path, body string }{
		{http.MethodPost, "/v1/products", `{"qty":"three"}`},
		{http.MethodPost, "/v1/products", `{"id":99,"sku":"Z"}`},
		{http.MethodPost, "/v1/products", `{"createdAt":"2020-01-01"}`},
		{http.MethodPost, "/v1/products", `[{"sku":"Z"}]`},
		{http.MethodPatch, path("/v1/products/{id}", idOf(t, row)), `{}`},
		{http.MethodGet, "/v1/products/0", ""},
		{http.MethodGet, "/v1/products/abc", ""},
		{http.MethodGet, "/v1/products?limit=0", ""},
		{http.MethodGet, "/v1/products?limit=101", ""},
		{http.MethodGet, "/v1/products?after=-1", ""},
	} {
		expectProblem(t, api.call(t, attempt.method, attempt.path, attempt.body, http.StatusBadRequest), 400)
	}
	rows := api.call(t, http.MethodGet, "/v1/products", "", http.StatusOK).object(t)
	if items, _ := rows["items"].([]any); len(items) != 2 {
		t.Errorf("table holds %v after refused writes, want the two rows", rows)
	}
	if got := api.call(t, http.MethodGet, path("/v1/products/{id}", idOf(t, other)), "", http.StatusOK).object(t); got["sku"] != "B-2" {
		t.Errorf("a refused change altered the row: %v", got)
	}
}

// A required column is refused by the schema, not by the table: leaving it out
// of a create, or sending null, is a 400 naming the field. A required column
// with a default may be left out, and a change need not name any. Not folded
// into TestTheGeneratedAPIRefusesBadWrites: that test's table has no required
// column, and adding one would change every create it makes.
func TestTheGeneratedAPIRefusesAnEmptyRequiredColumn(t *testing.T) {
	api := serveTable(t, endpointcrud.Options{Authentication: endpointcrud.AuthNone}, []datastore.ColumnInput{
		{Name: "sku", Type: "string", Unique: true, Required: true},
		{Name: "stage", Type: "options", Options: []string{"open", "closed"}, Required: true, Default: "open"},
		{Name: "meta", Type: "json", Required: true, Default: map[string]any{}},
		{Name: "qty", Type: "number"},
	}, nil)

	for _, attempt := range []struct{ method, path, body, field string }{
		{http.MethodPost, "/v1/products", `{"qty":1}`, "body.sku"},
		{http.MethodPost, "/v1/products", `{"sku":null}`, "body.sku"},
		{http.MethodPost, "/v1/products", `{"sku":"A-1","stage":null}`, "body.stage"},
		{http.MethodPost, "/v1/products", `{"sku":"A-1","meta":null}`, "body.meta"},
	} {
		problem := expectProblem(t, api.call(t, attempt.method, attempt.path, attempt.body, http.StatusBadRequest), 400)
		if !strings.Contains(fmt.Sprint(problem["errors"]), attempt.field) {
			t.Errorf("%s %s: errors = %v, want one at %s", attempt.method, attempt.body, problem["errors"], attempt.field)
		}
	}

	row := api.call(t, http.MethodPost, "/v1/products", `{"sku":"A-1"}`, http.StatusCreated).object(t)
	if row["stage"] != "open" {
		t.Errorf("created = %v, want the default stage", row)
	}
	id := idOf(t, row)
	expectProblem(t, api.call(t, http.MethodPatch, path("/v1/products/{id}", id), `{"sku":null}`, http.StatusBadRequest), 400)
	if changed := api.call(t, http.MethodPatch, path("/v1/products/{id}", id), `{"qty":3}`, http.StatusOK).object(t); changed["sku"] != "A-1" || changed["qty"] != float64(3) {
		t.Errorf("patched = %v, want qty 3 and sku kept", changed)
	}
}

// The default is an API key: anonymous callers and another workspace's keys
// are refused before anything runs, and the workspace's own key works.
func TestAGeneratedAPIAnswersOnlyItsWorkspacesKeys(t *testing.T) {
	api := serve(t, endpointcrud.Options{})
	ctx := context.Background()
	_, theirs, err := api.keys.CreateEndpointKey(ctx, repository.TenantScope{ID: "another-workspace"}, repository.EndpointKeySpec{Name: "Theirs"})
	if err != nil {
		t.Fatalf("CreateEndpointKey() error = %v", err)
	}
	for _, key := range []string{"", theirs, "kfk1_nothing_real"} {
		caller := api
		caller.key = key
		for _, attempt := range []struct{ method, path, body string }{
			{http.MethodGet, "/v1/products", ""},
			{http.MethodPost, "/v1/products", `{"sku":"A-1"}`},
			{http.MethodDelete, "/v1/products/1", ""},
		} {
			caller.call(t, attempt.method, attempt.path, attempt.body, http.StatusUnauthorized)
		}
	}
	rows, err := api.store.Count(ctx, repository.DefaultTenantID, api.table, nil)
	if err != nil {
		t.Fatalf("Count() error = %v", err)
	}
	if rows != 0 {
		t.Errorf("a refused caller wrote %d rows", rows)
	}

	_, ours, err := api.keys.CreateEndpointKey(ctx, repository.TenantScope{ID: repository.DefaultTenantID}, repository.EndpointKeySpec{Name: "Storefront"})
	if err != nil {
		t.Fatalf("CreateEndpointKey() error = %v", err)
	}
	api.key = ours
	created := api.call(t, http.MethodPost, "/v1/products", `{"sku":"A-1"}`, http.StatusCreated).object(t)
	api.call(t, http.MethodGet, path("/v1/products/{id}", idOf(t, created)), "", http.StatusOK)
}

func TestTheGeneratedAPIPagesToTheEnd(t *testing.T) {
	api := serve(t, endpointcrud.Options{Authentication: endpointcrud.AuthNone})
	ids := make([]int, 0, 4)
	for _, sku := range []string{"A", "B", "C", "D"} {
		ids = append(ids, idOf(t, api.call(t, http.MethodPost, "/v1/products", `{"sku":"`+sku+`"}`, http.StatusCreated).object(t)))
	}

	// A last page that is exactly full ends the list: no next, so no request
	// for an empty page.
	first := api.call(t, http.MethodGet, "/v1/products?limit=2", "", http.StatusOK).object(t)
	if items, _ := first["items"].([]any); len(items) != 2 || first["next"] != float64(ids[1]) {
		t.Fatalf("first page = %v, want two rows and next %d", first, ids[1])
	}
	last := api.call(t, http.MethodGet, "/v1/products?limit=2&after="+itoa(ids[1]), "", http.StatusOK).object(t)
	items, _ := last["items"].([]any)
	if len(items) != 2 || idOf(t, items[1].(map[string]any)) != ids[3] || last["next"] != nil {
		t.Errorf("last page = %v, want ids %d and %d and no next", last, ids[2], ids[3])
	}
	// A page of one row more than the table holds is the whole table.
	whole := api.call(t, http.MethodGet, "/v1/products?limit=4", "", http.StatusOK).object(t)
	if items, _ := whole["items"].([]any); len(items) != 4 || whole["next"] != nil {
		t.Errorf("limit=4 = %v, want four rows and no next", whole)
	}
	// After the last id there is nothing.
	after := api.call(t, http.MethodGet, "/v1/products?after="+itoa(ids[3]), "", http.StatusOK).object(t)
	if items, _ := after["items"].([]any); len(items) != 0 || after["next"] != nil {
		t.Errorf("after the last id = %v, want an empty page", after)
	}
}

func TestTheGeneratedAPIPagesByDefault(t *testing.T) {
	api := serve(t, endpointcrud.Options{Authentication: endpointcrud.AuthNone})
	var ids []int
	for index := 0; index < endpointcrud.DefaultPageSize+1; index++ {
		ids = append(ids, idOf(t, api.call(t, http.MethodPost, "/v1/products", `{"sku":"S-`+itoa(index)+`"}`, http.StatusCreated).object(t)))
	}
	page := api.call(t, http.MethodGet, "/v1/products", "", http.StatusOK).object(t)
	items, _ := page["items"].([]any)
	if len(items) != endpointcrud.DefaultPageSize || page["next"] != float64(ids[endpointcrud.DefaultPageSize-1]) {
		t.Fatalf("default page has %d rows and next %v, want %d and %d",
			len(items), page["next"], endpointcrud.DefaultPageSize, ids[endpointcrud.DefaultPageSize-1])
	}
	rest := api.call(t, http.MethodGet, "/v1/products?after="+itoa(ids[endpointcrud.DefaultPageSize-1]), "", http.StatusOK).object(t)
	if items, _ := rest["items"].([]any); len(items) != 1 || rest["next"] != nil {
		t.Errorf("second page = %v, want the last row alone", rest)
	}
}

func TestTheGeneratedAPIWritesDatesAndNulls(t *testing.T) {
	api := serveTable(t, endpointcrud.Options{Authentication: endpointcrud.AuthNone}, []datastore.ColumnInput{
		{Name: "title", Type: "string"},
		{Name: "due", Type: "date"},
	}, nil)

	for _, due := range []string{"2026-12-31", "2026-12-31T09:30:00Z", "2026-12-31 09:30:00", "2026-12-31T09:30:00.125+07:00"} {
		row := api.call(t, http.MethodPost, "/v1/products", `{"title":"t","due":"`+due+`"}`, http.StatusCreated).object(t)
		if row["due"] == nil {
			t.Errorf("due %q was not stored: %v", due, row)
		}
	}
	// A value that is no date is the caller's mistake, not a conflict.
	for _, due := range []string{"tomorrow", "31-12-2026", "2026-12-31T09:30", "2026-12-31Z"} {
		expectProblem(t, api.call(t, http.MethodPost, "/v1/products", `{"title":"t","due":"`+due+`"}`, http.StatusBadRequest), http.StatusBadRequest)
	}
	// A date the pattern lets through but the calendar has not is refused by
	// the table, and nothing is written.
	expectProblem(t, api.call(t, http.MethodPost, "/v1/products", `{"title":"t","due":"2026-13-45"}`, http.StatusConflict), http.StatusConflict)
	if count, err := api.store.Count(context.Background(), repository.DefaultTenantID, api.table, nil); err != nil || count != 4 {
		t.Errorf("Count() = %d, %v, want the four valid rows", count, err)
	}

	// PATCH can empty a column, and leaves the others alone.
	row := api.call(t, http.MethodPost, "/v1/products", `{"title":"keep","due":"2026-01-02"}`, http.StatusCreated).object(t)
	cleared := api.call(t, http.MethodPatch, path("/v1/products/{id}", idOf(t, row)), `{"due":null}`, http.StatusOK).object(t)
	if cleared["due"] != nil || cleared["title"] != "keep" {
		t.Errorf("patched = %v, want due empty and title kept", cleared)
	}
}

func TestAPatchWhoseRowVanishesIsANotFound(t *testing.T) {
	// The row can be deleted between the check that finds it and the update.
	// No request can time that, so the update is pointed past every row: it
	// then changes nothing, just as it would after such a delete.
	api := serveTable(t, endpointcrud.Options{Authentication: endpointcrud.AuthNone}, products, func(document *workflow.Document) {
		for index := range document.Nodes {
			if document.Nodes[index].Name != "Update the row" {
				continue
			}
			filters := document.Nodes[index].Parameters["filters"].(map[string]any)
			condition := filters["conditions"].([]any)[0].(map[string]any)
			condition["keyValue"] = map[string]any{"mode": "expression", "value": "{{ 999999 }}"}
			return
		}
		t.Fatal("no node named Update the row")
	})
	row := api.call(t, http.MethodPost, "/v1/products", `{"sku":"A"}`, http.StatusCreated).object(t)
	problem := expectProblem(t, api.call(t, http.MethodPatch, path("/v1/products/{id}", idOf(t, row)), `{"qty":1}`, http.StatusNotFound), http.StatusNotFound)
	if problem["detail"] != "No row has id "+itoa(idOf(t, row))+"." {
		t.Errorf("problem = %v", problem)
	}
}

// everyType is a table with one column of every data table type. The
// reference column points into a table of suppliers holding one row, whose
// id is written to supplier.
func everyType(t *testing.T, supplier *int64) func(*datastore.Engine) []datastore.ColumnInput {
	return func(store *datastore.Engine) []datastore.ColumnInput {
		ctx := context.Background()
		target, err := store.Create(ctx, repository.DefaultTenantID, "Suppliers", []datastore.ColumnInput{{Name: "name", Type: "string"}})
		if err != nil {
			t.Fatalf("Create(Suppliers) error = %v", err)
		}
		row, err := store.Insert(ctx, repository.DefaultTenantID, target.ID, map[string]any{"name": "Acme"})
		if err != nil {
			t.Fatalf("Insert(Suppliers) error = %v", err)
		}
		*supplier = row["id"].(int64)
		columns := []datastore.ColumnInput{
			{Name: "text", Type: "string"},
			{Name: "amount", Type: "number"},
			{Name: "qty", Type: "integer"},
			{Name: "price", Type: "decimal"},
			{Name: "paid", Type: "boolean"},
			{Name: "due", Type: "date"},
			{Name: "day", Type: "dateOnly"},
			{Name: "status", Type: "options", Options: []string{"new", "shipped"}},
			{Name: "meta", Type: "json"},
			{Name: "supplier", Type: "reference", References: target.ID},
			{Name: "manual", Type: "file"},
		}
		if len(columns) != len(datastore.ColumnTypes) {
			t.Fatalf("the table has %d columns for %d types; add the new type here", len(columns), len(datastore.ColumnTypes))
		}
		return columns
	}
}

// Every column type takes what its data table column takes: a valid value is
// written and read back in the table's own form, an invalid one is a 400
// naming the field before the workflow runs (never the table's 409), and
// null empties any column.
func TestTheGeneratedAPIWritesEveryColumnType(t *testing.T) {
	var supplier int64
	api := serveTableWith(t, endpointcrud.Options{Authentication: endpointcrud.AuthNone}, everyType(t, &supplier), nil)
	supplierID := strconvFormat(supplier)

	valid := []struct {
		column, sent string
		want         any
	}{
		{"text", `"hello"`, "hello"},
		{"amount", `2.5`, 2.5},
		{"qty", `2`, float64(2)},
		{"qty", `2.0`, float64(2)},
		{"qty", `-9007199254740991`, float64(-9007199254740991)},
		{"price", `"12.50"`, "12.5"},
		{"price", `"1e2"`, "100"},
		{"price", `0.1`, "0.1"},
		{"price", `"12345678901234567890.123456789"`, "12345678901234567890.123456789"},
		{"paid", `true`, true},
		{"due", `"2026-12-31"`, "2026-12-31T00:00:00Z"},
		{"day", `"2026-12-15"`, "2026-12-15"},
		{"status", `"shipped"`, "shipped"},
		{"meta", `{"tags":["a",1],"ok":true}`, map[string]any{"tags": []any{"a", float64(1)}, "ok": true}},
		{"meta", `"just text"`, "just text"},
		{"meta", `42`, float64(42)},
		{"supplier", supplierID, float64(supplier)},
	}
	for _, attempt := range valid {
		body := `{"` + attempt.column + `":` + attempt.sent + `}`
		created := api.call(t, http.MethodPost, "/v1/products", body, http.StatusCreated).object(t)
		read := api.call(t, http.MethodGet, path("/v1/products/{id}", idOf(t, created)), "", http.StatusOK).object(t)
		if !equalJSON(read[attempt.column], attempt.want) {
			t.Errorf("POST %s: read back %s = %#v, want %#v", body, attempt.column, read[attempt.column], attempt.want)
		}
		changed := api.call(t, http.MethodPost, "/v1/products", `{}`, http.StatusCreated).object(t)
		patched := api.call(t, http.MethodPatch, path("/v1/products/{id}", idOf(t, changed)), body, http.StatusOK).object(t)
		if !equalJSON(patched[attempt.column], attempt.want) {
			t.Errorf("PATCH %s: %s = %#v, want %#v", body, attempt.column, patched[attempt.column], attempt.want)
		}
	}
	before, err := api.store.Count(context.Background(), repository.DefaultTenantID, api.table, nil)
	if err != nil {
		t.Fatalf("Count() error = %v", err)
	}

	invalid := []struct{ column, sent string }{
		{"text", `3`},
		{"amount", `"3"`},
		{"qty", `2.5`},
		{"qty", `"3"`},
		{"qty", `9007199254740993`},
		{"qty", `true`},
		{"price", `"abc"`},
		{"price", `""`},
		{"price", `"1,5"`},
		{"price", `true`},
		{"paid", `"yes"`},
		{"due", `"tomorrow"`},
		{"day", `"2026-12-15T10:00:00Z"`},
		{"day", `"2026-02-30"`},
		{"day", `"15-12-2026"`},
		{"day", `20261215`},
		{"status", `"lost"`},
		{"status", `""`},
		{"status", `1`},
		{"supplier", `0`},
		{"supplier", `1.5`},
		{"supplier", `"` + supplierID + `"`},
		{"manual", `{"name":"a.pdf"}`},
	}
	row := api.call(t, http.MethodPost, "/v1/products", `{"text":"keep"}`, http.StatusCreated).object(t)
	before++
	for _, attempt := range invalid {
		body := `{"` + attempt.column + `":` + attempt.sent + `}`
		for _, write := range []struct{ method, path string }{
			{http.MethodPost, "/v1/products"},
			{http.MethodPatch, path("/v1/products/{id}", idOf(t, row))},
		} {
			problem := expectProblem(t, api.call(t, write.method, write.path, body, http.StatusBadRequest), http.StatusBadRequest)
			errorsOf, _ := problem["errors"].([]any)
			if len(errorsOf) != 1 || errorsOf[0].(map[string]any)["location"] != "body."+attempt.column {
				t.Errorf("%s %s: errors = %v, want one naming body.%s", write.method, body, problem["errors"], attempt.column)
			}
		}
	}
	if after, err := api.store.Count(context.Background(), repository.DefaultTenantID, api.table, nil); err != nil || after != before {
		t.Errorf("Count() = %d, %v after refused writes, want %d", after, err, before)
	}
	if got := api.call(t, http.MethodGet, path("/v1/products/{id}", idOf(t, row)), "", http.StatusOK).object(t); got["text"] != "keep" || got["qty"] != nil {
		t.Errorf("a refused change altered the row: %v", got)
	}

	// A row id the referenced table does not hold is the table's to refuse.
	expectProblem(t, api.call(t, http.MethodPost, "/v1/products", `{"supplier":999999}`, http.StatusConflict), http.StatusConflict)

	// null is accepted for every writable column, on create and on change.
	full := `{"text":"t","amount":1,"qty":1,"price":"1.5","paid":true,"due":"2026-01-02","day":"2026-01-02",` +
		`"status":"new","meta":{"a":1},"supplier":` + supplierID + `}`
	empty := `{"text":null,"amount":null,"qty":null,"price":null,"paid":null,"due":null,"day":null,` +
		`"status":null,"meta":null,"supplier":null}`
	nulled := api.call(t, http.MethodPost, "/v1/products", empty, http.StatusCreated).object(t)
	filled := api.call(t, http.MethodPost, "/v1/products", full, http.StatusCreated).object(t)
	cleared := api.call(t, http.MethodPatch, path("/v1/products/{id}", idOf(t, filled)), empty, http.StatusOK).object(t)
	for _, column := range []string{"text", "amount", "qty", "price", "paid", "due", "day", "status", "meta", "supplier"} {
		if nulled[column] != nil {
			t.Errorf("POST null: %s = %#v, want null", column, nulled[column])
		}
		if filled[column] == nil {
			t.Errorf("POST full: %s is empty", column)
		}
		if cleared[column] != nil {
			t.Errorf("PATCH null: %s = %#v, want null", column, cleared[column])
		}
	}
}

func strconvFormat(value int64) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func equalJSON(got, want any) bool {
	left, _ := json.Marshal(got)
	right, _ := json.Marshal(want)
	return string(left) == string(right)
}
