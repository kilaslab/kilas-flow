package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// structureGoogle stands in for the Sheets and Drive calls that create and
// delete whole spreadsheets and tabs. It records each request as sent and
// answers from a table keyed by "METHOD path", so a test asserts the bodies
// Google would read and the node's answer to Google's own.
type structureGoogle struct {
	t      *testing.T
	server *httptest.Server

	mu      sync.Mutex
	calls   []structureCall
	answers map[string]structureAnswer
}

type structureCall struct {
	Method, Path, Authorization string
	Query                       url.Values
	Body                        map[string]any
}

type structureAnswer struct {
	status int
	body   string
}

func newStructureGoogle(t *testing.T) *structureGoogle {
	t.Helper()
	fake := &structureGoogle{t: t, answers: map[string]structureAnswer{}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	t.Cleanup(nodes.SetGoogleSheetsAPIRootForTest(fake.server.URL + "/v4"))
	t.Cleanup(nodes.SetGoogleAPIRootsForTest(fake.server.URL+"/drive/v3", fake.server.URL+"/gmail/v1"))
	return fake
}

func (fake *structureGoogle) answer(route string, status int, body string) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.answers[route] = structureAnswer{status: status, body: body}
}

func (fake *structureGoogle) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			fake.t.Errorf("%s %s: body is not JSON: %v", r.Method, r.URL.Path, err)
		}
	}
	fake.mu.Lock()
	fake.calls = append(fake.calls, structureCall{
		Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Body: body, Authorization: r.Header.Get("Authorization"),
	})
	answer, found := fake.answers[r.Method+" "+r.URL.Path]
	fake.mu.Unlock()
	if !found {
		http.Error(w, `{"error":{"message":"no answer for this call"}}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(answer.status)
	_, _ = io.WriteString(w, answer.body)
}

func (fake *structureGoogle) sent() []structureCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]structureCall(nil), fake.calls...)
}

func (fake *structureGoogle) setup(t *testing.T) (*nodes.GoogleSheetsExecutor, engine.Request) {
	t.Helper()
	parsed, err := url.Parse(fake.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	executor := nodes.NewGoogleSheetsExecutor(sheetsPolicy(t, parsed.Host))
	return executor, engine.Request{Credentials: googleCreds{typ: nodes.GoogleSheetsCredentialType, host: httptestHost(fake.server.URL)}}
}

func structureIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "sheets", Name: "Sheets", Type: nodes.GoogleSheetsNodeType, TypeVersion: workflow.V(1),
		Parameters:  parameters,
		Credentials: map[string]string{nodes.GoogleSheetsCredentialType: "cred"},
	}
}

func runStructure(t *testing.T, fake *structureGoogle, parameters map[string]any, items ...map[string]any) ([]workflow.Item, error) {
	t.Helper()
	executor, request := fake.setup(t)
	if len(items) == 0 {
		items = []map[string]any{{}}
	}
	output, err := executor.Execute(context.Background(), structureIR(parameters), workflow.NodeInput{"main": sheetItems(items...)}, request)
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func wantJSON(t *testing.T, what string, got, want any) {
	t.Helper()
	gotJSON, _ := json.Marshal(got)
	wantJSONText, _ := json.Marshal(want)
	var gotTree, wantTree any
	_ = json.Unmarshal(gotJSON, &gotTree)
	_ = json.Unmarshal(wantJSONText, &wantTree)
	if !reflect.DeepEqual(gotTree, wantTree) {
		t.Errorf("%s = %s, want %s", what, gotJSON, wantJSONText)
	}
}

const createdSpreadsheet = `{"spreadsheetId":"new-1","properties":{"title":"Q1 report","locale":"de_DE"},` +
	`"sheets":[{"properties":{"sheetId":0,"title":"Leads"}}],"spreadsheetUrl":"https://docs.google.com/spreadsheets/d/new-1/edit"}`

// Create on the spreadsheet resource posts the title, the locale, the
// recalculation interval and the starting tabs as Google's Spreadsheet
// resource, once per item with that item's own values, and passes on what
// Google answers.
func TestSheetsCreatesASpreadsheetPerItem(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("POST /v4/spreadsheets", http.StatusOK, createdSpreadsheet)

	output, err := runStructure(t, fake, map[string]any{
		"resource": "spreadsheet", "operation": "create",
		"title": sheetsExpr("{{ $json.name }}"),
		"sheetsUi": map[string]any{"sheetValues": []any{
			map[string]any{"title": "Leads", "hidden": false},
			map[string]any{"title": "Archive", "hidden": true},
		}},
		"options": map[string]any{"locale": "de_DE", "autoRecalc": "HOUR"},
	}, map[string]any{"name": "Q1 report"}, map[string]any{"name": "Q2 report"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	calls := fake.sent()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v, want one create per item", calls)
	}
	for index, title := range []string{"Q1 report", "Q2 report"} {
		if calls[index].Method != http.MethodPost || calls[index].Path != "/v4/spreadsheets" {
			t.Errorf("call %d = %s %s, want POST /v4/spreadsheets", index, calls[index].Method, calls[index].Path)
		}
		if calls[index].Authorization != "Bearer token" {
			t.Errorf("call %d Authorization = %q, want the Sheets credential's token", index, calls[index].Authorization)
		}
		wantJSON(t, "create body", calls[index].Body, map[string]any{
			"properties": map[string]any{"title": title, "locale": "de_DE", "autoRecalc": "HOUR"},
			"sheets": []any{
				map[string]any{"properties": map[string]any{"title": "Leads", "hidden": false}},
				map[string]any{"properties": map[string]any{"title": "Archive", "hidden": true}},
			},
		})
	}
	if len(output) != 2 {
		t.Fatalf("output = %d items, want one per input item", len(output))
	}
	if output[0].JSON["spreadsheetId"] != "new-1" || output[0].JSON["spreadsheetUrl"] == nil {
		t.Errorf("output = %#v, want Google's answer passed on", output[0].JSON)
	}
	if output[1].Paired == nil || output[1].Paired.ItemIndex != 1 {
		t.Errorf("paired = %#v, want the second item's lineage", output[1].Paired)
	}
}

// With nothing but a title, only the title goes: no empty locale, no
// recalculation setting and no list of tabs, so Google starts the spreadsheet
// with its own Sheet1.
func TestSheetsCreatesASpreadsheetWithOnlyATitle(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("POST /v4/spreadsheets", http.StatusOK, `{"spreadsheetId":"new-2"}`)

	if _, err := runStructure(t, fake, map[string]any{"resource": "spreadsheet", "title": "Plain",
		"options": map[string]any{"locale": "", "autoRecalc": ""}}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.sent()
	if len(calls) != 1 {
		t.Fatalf("calls = %+v, want one", calls)
	}
	wantJSON(t, "create body", calls[0].Body, map[string]any{"properties": map[string]any{"title": "Plain"}})
}

func TestSheetsRefusesARecalculationIntervalGoogleDoesNotHave(t *testing.T) {
	fake := newStructureGoogle(t)
	_, err := runStructure(t, fake, map[string]any{"resource": "spreadsheet", "operation": "create", "title": "x",
		"options": map[string]any{"autoRecalc": "DAILY"}})
	if err == nil || !strings.Contains(err.Error(), "DAILY") {
		t.Fatalf("error = %v, want the interval named", err)
	}
	if calls := fake.sent(); len(calls) != 0 {
		t.Errorf("calls = %+v, want none", calls)
	}
}

// Google's refusal is the node's error, and under Continue on fail it is one
// failure for the batch, as for the row operations.
func TestSheetsReportsGooglesRefusalToCreateASpreadsheet(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("POST /v4/spreadsheets", http.StatusForbidden, `{"error":{"code":403,"message":"The caller does not have permission"}}`)

	_, err := runStructure(t, fake, map[string]any{"resource": "spreadsheet", "operation": "create", "title": "x"})
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "does not have permission") {
		t.Fatalf("error = %v, want Google's status and message", err)
	}

	executor, request := fake.setup(t)
	request.TolerateItemFailures = true
	_, err = executor.Execute(context.Background(), structureIR(map[string]any{"resource": "spreadsheet", "title": "x"}),
		workflow.NodeInput{"main": sheetItems(map[string]any{}, map[string]any{})}, request)
	var batch *engine.BatchFailure
	if !errors.As(err, &batch) {
		t.Fatalf("error = %v, want a BatchFailure", err)
	}
}

// Deleting a spreadsheet is Drive's call: DELETE on the file, in shared drives
// too, answered with n8n's {success: true}. The spreadsheet may be named by
// its link.
func TestSheetsDeletesASpreadsheetThroughDrive(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("DELETE /drive/v3/files/doc-9", http.StatusNoContent, "")

	output, err := runStructure(t, fake, map[string]any{
		"resource": "spreadsheet", "operation": "deleteSpreadsheet",
		"documentId": sheetsLocator("url", "https://docs.google.com/spreadsheets/d/doc-9/edit#gid=0"),
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.sent()
	if len(calls) != 1 || calls[0].Method != http.MethodDelete || calls[0].Path != "/drive/v3/files/doc-9" {
		t.Fatalf("calls = %+v, want one DELETE of the file", calls)
	}
	if calls[0].Query.Get("supportsAllDrives") != "true" || calls[0].Body != nil {
		t.Errorf("call = %+v, want supportsAllDrives and no body", calls[0])
	}
	wantJSON(t, "output", output[0].JSON, map[string]any{"success": true})
}

// A 403 from Drive names the scope and the owner rule, the two reasons a
// delete is refused that the author can do something about.
func TestSheetsExplainsARefusedSpreadsheetDelete(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("DELETE /drive/v3/files/doc-9", http.StatusForbidden,
		`{"error":{"code":403,"message":"Request had insufficient authentication scopes."}}`)

	_, err := runStructure(t, fake, map[string]any{
		"resource": "spreadsheet", "operation": "deleteSpreadsheet", "documentId": sheetsLocator("id", "doc-9"),
	})
	if err == nil || !strings.Contains(err.Error(), "insufficient authentication scopes") ||
		!strings.Contains(err.Error(), "drive.file") || !strings.Contains(err.Error(), "owner") {
		t.Fatalf("error = %v, want Google's message, the drive.file scope and the owner rule", err)
	}

	fake.answer("DELETE /drive/v3/files/doc-9", http.StatusNotFound, `{"error":{"code":404,"message":"File not found: doc-9."}}`)
	_, err = runStructure(t, fake, map[string]any{
		"resource": "spreadsheet", "operation": "deleteSpreadsheet", "documentId": sheetsLocator("id", "doc-9"),
	})
	if err == nil || !strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), "drive.file") {
		t.Fatalf("error = %v, want the 404 without the scope advice", err)
	}
}

// A spreadsheet ID that is not one is refused before anything is sent.
func TestSheetsRefusesToDeleteWhatIsNotASpreadsheetID(t *testing.T) {
	fake := newStructureGoogle(t)
	_, err := runStructure(t, fake, map[string]any{
		"resource": "spreadsheet", "operation": "deleteSpreadsheet", "documentId": sheetsLocator("id", "../files"),
	})
	if err == nil || !strings.Contains(err.Error(), "documentId") {
		t.Fatalf("error = %v, want the document refused", err)
	}
	if calls := fake.sent(); len(calls) != 0 {
		t.Errorf("calls = %+v, want none", calls)
	}
}

// A service account deletes with a token minted for drive.file alone: the
// Sheets scope does not reach Drive's delete.
func TestSheetsServiceAccountDeletesWithTheDriveFileScope(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("DELETE /drive/v3/files/doc-9", http.StatusNoContent, "")
	token := newFakeGoogleToken(t)
	t.Cleanup(nodes.SetGoogleServiceAccountTokenURLForTest(token.server.URL + "/token"))
	parsed, _ := url.Parse(fake.server.URL)
	policy := sheetsPolicy(t, parsed.Host)
	policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, token.endpoint())
	executor := nodes.NewGoogleSheetsExecutor(policy)
	request := engine.Request{Credentials: serviceAccountCreds{host: httptestHost(fake.server.URL), key: serviceAccountPEM(t)}}

	ir := serviceAccountIR(map[string]any{
		"authentication": "serviceAccount", "resource": "spreadsheet", "operation": "deleteSpreadsheet",
		"documentId": sheetsLocator("id", "doc-9"),
	}, map[string]string{"googleApi": "sa"})
	if _, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": sheetItems(map[string]any{})}, request); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	exchanges := token.exchanges()
	if len(exchanges) != 1 || exchanges[0]["scope"] != "https://www.googleapis.com/auth/drive.file" {
		t.Fatalf("token exchanges = %v, want one for the drive.file scope", exchanges)
	}
	if calls := fake.sent(); len(calls) != 1 || calls[0].Authorization != "Bearer sa-token-1" {
		t.Errorf("calls = %+v, want the delete signed with the minted token", calls)
	}
}

// Create on the sheet resource adds a tab with the title and every option
// n8n has, the color as Google's fractions, and answers the new tab's
// properties.
func TestSheetsAddsATab(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("POST /v4/spreadsheets/doc-1:batchUpdate", http.StatusOK,
		`{"spreadsheetId":"doc-1","replies":[{"addSheet":{"properties":{"sheetId":42,"title":"Leads","index":1,"sheetType":"GRID"}}}]}`)

	output, err := runStructure(t, fake, map[string]any{
		"operation": "create", "documentId": sheetsLocator("id", "doc-1"), "title": "Leads",
		"options": map[string]any{"hidden": true, "rightToLeft": false, "sheetId": float64(42), "index": "1", "tabColor": "#0aa55c"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.sent()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v4/spreadsheets/doc-1:batchUpdate" {
		t.Fatalf("calls = %+v, want one batchUpdate", calls)
	}
	wantJSON(t, "addSheet body", calls[0].Body, map[string]any{"requests": []any{map[string]any{"addSheet": map[string]any{
		"properties": map[string]any{
			"title": "Leads", "hidden": true, "rightToLeft": false, "sheetId": 42, "index": 1,
			"tabColor": map[string]any{"red": 10.0 / 255, "green": 165.0 / 255, "blue": 92.0 / 255},
		},
	}}}})
	wantJSON(t, "output", output[0].JSON, map[string]any{"sheetId": 42, "title": "Leads", "index": 1, "sheetType": "GRID"})
}

// A tab with no title and no options is an empty addSheet: Google names it.
func TestSheetsAddsATabGoogleNames(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("POST /v4/spreadsheets/doc-1:batchUpdate", http.StatusOK,
		`{"replies":[{"addSheet":{"properties":{"sheetId":7,"title":"Sheet2"}}}]}`)
	if _, err := runStructure(t, fake, map[string]any{"operation": "create", "documentId": sheetsLocator("id", "doc-1")}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantJSON(t, "addSheet body", fake.sent()[0].Body, map[string]any{"requests": []any{
		map[string]any{"addSheet": map[string]any{"properties": map[string]any{}}},
	}})
}

func TestSheetsRefusesATabItCannotDescribe(t *testing.T) {
	for name, options := range map[string]map[string]any{
		"a color that is not hex":     {"tabColor": "green"},
		"a negative index":            {"index": float64(-1)},
		"a fractional gid":            {"sheetId": 1.5},
		"an index that is not number": {"index": "first"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newStructureGoogle(t)
			_, err := runStructure(t, fake, map[string]any{"operation": "create", "documentId": sheetsLocator("id", "doc-1"), "options": options})
			if err == nil {
				t.Fatal("Execute() = nil error, want the option refused")
			}
			if calls := fake.sent(); len(calls) != 0 {
				t.Errorf("calls = %+v, want none", calls)
			}
		})
	}
}

// Google refuses a duplicate title; the node says so.
func TestSheetsReportsGooglesRefusalToAddATab(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("POST /v4/spreadsheets/doc-1:batchUpdate", http.StatusBadRequest,
		`{"error":{"code":400,"message":"Invalid requests[0].addSheet: A sheet with the name \"Leads\" already exists."}}`)
	_, err := runStructure(t, fake, map[string]any{"operation": "create", "documentId": sheetsLocator("id", "doc-1"), "title": "Leads"})
	if err == nil || !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("error = %v, want Google's refusal", err)
	}
}

const twoTabs = `{"sheets":[{"properties":{"sheetId":0,"title":"Sheet1","gridProperties":{"rowCount":10,"columnCount":5}}},` +
	`{"properties":{"sheetId":7,"title":"Old","gridProperties":{"rowCount":10,"columnCount":5}}}]}`

// Remove finds the tab by its name and deletes it by its gid, answering what
// Google answered without the empty reply.
func TestSheetsDeletesATabByItsName(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("GET /v4/spreadsheets/doc-1", http.StatusOK, twoTabs)
	fake.answer("POST /v4/spreadsheets/doc-1:batchUpdate", http.StatusOK, `{"spreadsheetId":"doc-1","replies":[{}]}`)

	output, err := runStructure(t, fake, map[string]any{
		"operation": "remove", "documentId": sheetsLocator("id", "doc-1"), "sheetName": sheetsLocator("name", "Old"),
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.sent()
	if len(calls) != 2 || calls[1].Path != "/v4/spreadsheets/doc-1:batchUpdate" {
		t.Fatalf("calls = %+v, want the tab list and then one batchUpdate", calls)
	}
	wantJSON(t, "deleteSheet body", calls[1].Body, map[string]any{"requests": []any{
		map[string]any{"deleteSheet": map[string]any{"sheetId": 7}},
	}})
	wantJSON(t, "output", output[0].JSON, map[string]any{"spreadsheetId": "doc-1"})
}

// A tab the spreadsheet does not have is refused before the delete.
func TestSheetsRefusesToDeleteATabThatIsNotThere(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("GET /v4/spreadsheets/doc-1", http.StatusOK, twoTabs)
	_, err := runStructure(t, fake, map[string]any{
		"operation": "remove", "documentId": sheetsLocator("id", "doc-1"), "sheetName": sheetsLocator("id", "99"),
	})
	if err == nil || !strings.Contains(err.Error(), "gid 99") {
		t.Fatalf("error = %v, want the missing tab named", err)
	}
	for _, call := range fake.sent() {
		if call.Method == http.MethodPost {
			t.Errorf("a delete was sent: %+v", call)
		}
	}
}

// Google refuses to delete a spreadsheet's last tab; the node passes that on.
func TestSheetsReportsGooglesRefusalToDeleteTheLastTab(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("GET /v4/spreadsheets/doc-1", http.StatusOK, twoTabs)
	fake.answer("POST /v4/spreadsheets/doc-1:batchUpdate", http.StatusBadRequest,
		`{"error":{"code":400,"message":"Invalid requests[0].deleteSheet: You can't remove all the sheets in a document."}}`)
	_, err := runStructure(t, fake, map[string]any{
		"operation": "remove", "documentId": sheetsLocator("id", "doc-1"), "sheetName": sheetsLocator("list", "0"),
	})
	if err == nil || !strings.Contains(err.Error(), "remove all the sheets") {
		t.Fatalf("error = %v, want Google's refusal", err)
	}
}

// Each item names its own spreadsheet: the tab list is read again for the
// second one rather than reused from the first.
func TestSheetsDeletesTabsAcrossSpreadsheets(t *testing.T) {
	fake := newStructureGoogle(t)
	fake.answer("GET /v4/spreadsheets/doc-1", http.StatusOK, twoTabs)
	fake.answer("GET /v4/spreadsheets/doc-2", http.StatusOK, twoTabs)
	fake.answer("POST /v4/spreadsheets/doc-1:batchUpdate", http.StatusOK, `{"spreadsheetId":"doc-1","replies":[{}]}`)
	fake.answer("POST /v4/spreadsheets/doc-2:batchUpdate", http.StatusOK, `{"spreadsheetId":"doc-2","replies":[{}]}`)

	output, err := runStructure(t, fake, map[string]any{
		"operation": "remove", "documentId": sheetsLocator("id", sheetsExpr("{{ $json.doc }}")), "sheetName": sheetsLocator("name", "Old"),
	}, map[string]any{"doc": "doc-1"}, map[string]any{"doc": "doc-2"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	paths := make([]string, 0)
	for _, call := range fake.sent() {
		paths = append(paths, call.Method+" "+call.Path)
	}
	want := []string{
		"GET /v4/spreadsheets/doc-1", "POST /v4/spreadsheets/doc-1:batchUpdate",
		"GET /v4/spreadsheets/doc-2", "POST /v4/spreadsheets/doc-2:batchUpdate",
	}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Errorf("calls = %v, want %v", paths, want)
	}
	if len(output) != 2 || output[1].JSON["spreadsheetId"] != "doc-2" {
		t.Errorf("output = %+v, want one answer per item", output)
	}
}

// As an agent's tool the node creates and deletes nothing whole, refused
// before anything leaves for Google.
func TestSheetsToolRefusesToCreateOrDeleteSpreadsheetsAndTabs(t *testing.T) {
	for name, parameters := range map[string]map[string]any{
		"a new spreadsheet":     {"resource": "spreadsheet", "operation": "create", "title": "x"},
		"a deleted spreadsheet": {"resource": "spreadsheet", "operation": "deleteSpreadsheet", "documentId": sheetsLocator("id", "doc-1")},
		"a new tab":             {"operation": "create", "documentId": sheetsLocator("id", "doc-1")},
		"a deleted tab":         {"operation": "remove", "documentId": sheetsLocator("id", "doc-1"), "sheetName": sheetsLocator("name", "Old")},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newStructureGoogle(t)
			executor, request := fake.setup(t)
			request.FromAIArguments = map[string]any{}
			_, err := executor.Execute(context.Background(), structureIR(parameters), workflow.NodeInput{"main": sheetItems(map[string]any{})}, request)
			if err == nil || !strings.Contains(err.Error(), "not offered to an AI Agent") {
				t.Fatalf("error = %v, want the tool refusal", err)
			}
			if calls := fake.sent(); len(calls) != 0 {
				t.Errorf("calls = %+v, want none", calls)
			}
		})
	}
}
