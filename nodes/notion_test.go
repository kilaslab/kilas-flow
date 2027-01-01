package nodes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Notion node against a stand-in for Notion's API that records every
// request. The IDs, names and pages here are this file's own.

const (
	notionSecret = "ntn_test_secret"
	notionDB     = "11111111-1111-1111-1111-111111111111"
	notionSource = "22222222-2222-2222-2222-222222222222"
	notionPage   = "33333333-3333-3333-3333-333333333333"
	notionBlock  = "44444444-4444-4444-4444-444444444444"
)

type notionCall struct {
	Method, Path, Version, Authorization string
	Query                                url.Values
	Body                                 map[string]any
}

type fakeNotion struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	calls  []notionCall
	answer func(call notionCall) (int, any, http.Header)
}

func newFakeNotion(t *testing.T, answer func(call notionCall) (int, any, http.Header)) *fakeNotion {
	t.Helper()
	fake := &fakeNotion{t: t, answer: answer}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := notionCall{
			Method: r.Method, Path: strings.TrimPrefix(r.URL.EscapedPath(), "/v1"), Query: r.URL.Query(),
			Version: r.Header.Get("Notion-Version"), Authorization: r.Header.Get("Authorization"),
		}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			if err := json.Unmarshal(raw, &call.Body); err != nil {
				t.Errorf("the fake received a body that is not a JSON object: %s", raw)
			}
		}
		fake.mu.Lock()
		fake.calls = append(fake.calls, call)
		fake.mu.Unlock()
		status, body, headers := fake.answer(call)
		for key, values := range headers {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeNotion) received() []notionCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]notionCall(nil), fake.calls...)
}

// paths lists each call as METHOD path, and checks that every one carried
// the secret and the pinned version.
func (fake *fakeNotion) paths(t *testing.T) []string {
	t.Helper()
	calls := fake.received()
	got := make([]string, 0, len(calls))
	for _, call := range calls {
		got = append(got, call.Method+" "+call.Path)
		if call.Authorization != "Bearer "+notionSecret {
			t.Errorf("%s %s carried Authorization %q, want the secret as a bearer token", call.Method, call.Path, call.Authorization)
		}
		if call.Version != nodes.NotionAPIVersion {
			t.Errorf("%s %s carried Notion-Version %q, want %q", call.Method, call.Path, call.Version, nodes.NotionAPIVersion)
		}
	}
	return got
}

func runNotion(t *testing.T, fake *fakeNotion, parameters map[string]any, input workflow.NodeInput) (workflow.NodeOutput, *nodes.NotionWaits, error) {
	t.Helper()
	return runNotionWith(t, fake, parameters, input, nil)
}

func runNotionWith(t *testing.T, fake *fakeNotion, parameters map[string]any, input workflow.NodeInput, tune func(*nodes.NotionExecutor)) (workflow.NodeOutput, *nodes.NotionWaits, error) {
	t.Helper()
	if input == nil {
		input = oneItem()
	}
	executor, waits := nodes.NewNotionExecutorAt(sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://")), fake.server.URL+"/v1")
	if tune != nil {
		tune(executor)
	}
	credentials := chatCredentials{"cred": engine.Credential{
		Name: "Notion", Type: nodes.NotionCredentialType, Fields: map[string]string{"apiKey": notionSecret},
		AllowedDomains: []string{httptestHost(fake.server.URL)},
	}}
	output, err := executor.Execute(context.Background(),
		chatIR(nodes.NotionNodeType, nodes.NotionCredentialType, parameters), input, engine.Request{Credentials: credentials})
	return output, waits, err
}

func notionRL(mode, value string) map[string]any {
	return map[string]any{"__rl": true, "mode": mode, "value": value}
}

func notionJSON(output workflow.NodeOutput) []map[string]any {
	objects := []map[string]any{}
	for _, item := range output[0] {
		objects = append(objects, item.JSON)
	}
	return objects
}

// notionDatabase answers GET /databases/{id} with one data source.
func notionDatabase(call notionCall) (int, any, http.Header, bool) {
	if call.Method == http.MethodGet && call.Path == "/databases/"+notionDB {
		return http.StatusOK, map[string]any{
			"object": "database", "id": notionDB, "title": []any{map[string]any{"plain_text": "Tasks"}},
			"data_sources": []any{map[string]any{"id": notionSource, "name": "Tasks"}},
		}, nil, true
	}
	return 0, nil, nil, false
}

func notionTitled(id, title string, extra map[string]any) map[string]any {
	properties := map[string]any{"Name": map[string]any{"id": "title", "type": "title", "title": []any{
		map[string]any{"type": "text", "plain_text": title, "text": map[string]any{"content": title}},
	}}}
	for key, value := range extra {
		properties[key] = value
	}
	return map[string]any{"object": "page", "id": id, "url": "https://www.notion.so/" + strings.ReplaceAll(id, "-", ""), "properties": properties}
}

// --- IDs ----------------------------------------------------------------------

func TestNotionIDsAreReadFromIDsAndLinks(t *testing.T) {
	t.Parallel()
	const dashed = "ab154bc2-47fb-49fa-8ae5-d2b3a1b2c3d4"
	for _, test := range []struct {
		value string
		block bool
		want  string
	}{
		{"ab154bc247fb49fa8ae5d2b3a1b2c3d4", false, dashed},
		{"AB154BC247FB49FA8AE5D2B3A1B2C3D4", false, dashed},
		{dashed, false, dashed},
		{"  " + strings.ToUpper(dashed) + " ", false, dashed},
		{"https://www.notion.so/acme/Project-Plan-ab154bc247fb49fa8ae5d2b3a1b2c3d4", false, dashed},
		{"https://www.notion.so/ab154bc247fb49fa8ae5d2b3a1b2c3d4?v=99999999999999999999999999999999", false, dashed},
		{"https://acme.notion.site/Roadmap-ab154bc247fb49fa8ae5d2b3a1b2c3d4?pvs=4", false, dashed},
		{"www.notion.so/Plan-ab154bc247fb49fa8ae5d2b3a1b2c3d4", false, dashed},
		{"https://www.notion.so/" + dashed, false, dashed},
		// A link to a block names it after the #; a page operation reads the page.
		{"https://www.notion.so/Plan-ab154bc247fb49fa8ae5d2b3a1b2c3d4#cccccccccccccccccccccccccccccccc", true, "cccccccc-cccc-cccc-cccc-cccccccccccc"},
		{"https://www.notion.so/Plan-ab154bc247fb49fa8ae5d2b3a1b2c3d4#cccccccccccccccccccccccccccccccc", false, dashed},
		{"https://www.notion.so/Plan-ab154bc247fb49fa8ae5d2b3a1b2c3d4#heading", true, dashed},
	} {
		got, err := nodes.NormaliseNotionID(test.value, test.block)
		if err != nil || got != test.want {
			t.Errorf("NormaliseNotionID(%q, %v) = %q, %v; want %q", test.value, test.block, got, err, test.want)
		}
	}
	for _, bad := range []string{
		"", "not-an-id", "ab154bc247fb49fa8ae5d2b3a1b2c3d", "ab154bc247fb49fa8ae5d2b3a1b2c3d4ff",
		"https://example.com/ab154bc247fb49fa8ae5d2b3a1b2c3d4", "https://www.notion.so/acme/Page-without-id",
		"ftp://www.notion.so/ab154bc247fb49fa8ae5d2b3a1b2c3d4", "../../users/me",
	} {
		if got, err := nodes.NormaliseNotionID(bad, false); err == nil {
			t.Errorf("NormaliseNotionID(%q) = %q, want an error", bad, got)
		}
	}
}

// A link fills the locator as n8n's URL mode does, and an ID that is not one
// never reaches Notion.
func TestNotionNodeReadsTheLocatorsLinkAndRefusesABadOne(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		return http.StatusOK, notionTitled(notionPage, "Plan", nil), nil
	})
	_, _, err := runNotion(t, fake, map[string]any{
		"resource": "page", "operation": "get",
		"pageId": notionRL("url", "https://www.notion.so/acme/Plan-"+strings.ReplaceAll(notionPage, "-", "")+"?pvs=4"),
	}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"GET /pages/" + notionPage}) {
		t.Fatalf("calls = %q", got)
	}
	_, _, err = runNotion(t, fake, map[string]any{"resource": "page", "operation": "get", "pageId": notionRL("id", "../users")}, nil)
	if err == nil || !strings.Contains(err.Error(), "not a Notion ID") {
		t.Fatalf("error = %v, want the ID refused", err)
	}
	if len(fake.received()) != 1 {
		t.Fatalf("a bad ID reached Notion")
	}
}

// --- Property values ------------------------------------------------------------

func TestNotionSnakeCaseNamesSimplifiedKeys(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"Name": "name", "Due Date": "due_date", "taskID2": "task_id_2", "HTTPStatus": "http_status",
		"  Already_snake  ": "already_snake", "Größe (cm)": "größe_cm", "Q3 Goal": "q_3_goal", "#": "",
	} {
		if got := nodes.NotionSnakeCase(name); got != want {
			t.Errorf("NotionSnakeCase(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestNotionSimplifiesEveryPropertyType(t *testing.T) {
	t.Parallel()
	rich := func(parts ...string) []any {
		runs := []any{}
		for _, part := range parts {
			runs = append(runs, map[string]any{"type": "text", "plain_text": part})
		}
		return runs
	}
	for _, test := range []struct {
		name     string
		property map[string]any
		want     any
	}{
		{"title", map[string]any{"type": "title", "title": rich("Ship ", "it")}, "Ship it"},
		{"rich text", map[string]any{"type": "rich_text", "rich_text": rich("a", "b")}, "ab"},
		{"rich text without plain text", map[string]any{"type": "rich_text", "rich_text": []any{map[string]any{"text": map[string]any{"content": "raw"}}}}, "raw"},
		{"empty rich text", map[string]any{"type": "rich_text", "rich_text": []any{}}, ""},
		{"number", map[string]any{"type": "number", "number": 4.5}, 4.5},
		{"empty number", map[string]any{"type": "number", "number": nil}, nil},
		{"select", map[string]any{"type": "select", "select": map[string]any{"id": "x", "name": "High"}}, "High"},
		{"empty select", map[string]any{"type": "select", "select": nil}, nil},
		{"status", map[string]any{"type": "status", "status": map[string]any{"name": "Done"}}, "Done"},
		{"multi-select", map[string]any{"type": "multi_select", "multi_select": []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}}}, []any{"a", "b"}},
		{"date", map[string]any{"type": "date", "date": map[string]any{"start": "2026-01-02", "end": nil}}, "2026-01-02"},
		{"date range", map[string]any{"type": "date", "date": map[string]any{"start": "2026-01-02", "end": "2026-01-05"}},
			map[string]any{"start": "2026-01-02", "end": "2026-01-05"}},
		{"empty date", map[string]any{"type": "date", "date": nil}, nil},
		{"checkbox", map[string]any{"type": "checkbox", "checkbox": true}, true},
		{"url", map[string]any{"type": "url", "url": "https://example.test"}, "https://example.test"},
		{"email", map[string]any{"type": "email", "email": "a@example.test"}, "a@example.test"},
		{"phone", map[string]any{"type": "phone_number", "phone_number": "+62 1"}, "+62 1"},
		{"people", map[string]any{"type": "people", "people": []any{map[string]any{"object": "user", "id": "u1"}}}, []any{"u1"}},
		{"relation", map[string]any{"type": "relation", "relation": []any{map[string]any{"id": "p1"}, map[string]any{"id": "p2"}}}, []any{"p1", "p2"}},
		{"files", map[string]any{"type": "files", "files": []any{
			map[string]any{"type": "file", "file": map[string]any{"url": "https://s3.test/a"}},
			map[string]any{"type": "external", "external": map[string]any{"url": "https://x.test/b"}},
		}}, []any{"https://s3.test/a", "https://x.test/b"}},
		{"string formula", map[string]any{"type": "formula", "formula": map[string]any{"type": "string", "string": "hi"}}, "hi"},
		{"number formula", map[string]any{"type": "formula", "formula": map[string]any{"type": "number", "number": 3.0}}, 3.0},
		{"date formula", map[string]any{"type": "formula", "formula": map[string]any{"type": "date", "date": map[string]any{"start": "2026-02-01"}}}, "2026-02-01"},
		{"number rollup", map[string]any{"type": "rollup", "rollup": map[string]any{"type": "number", "number": 9.0}}, 9.0},
		{"array rollup", map[string]any{"type": "rollup", "rollup": map[string]any{"type": "array", "array": []any{
			map[string]any{"type": "title", "title": rich("x")}, map[string]any{"type": "number", "number": 2.0},
		}}}, []any{"x", 2.0}},
		{"created time", map[string]any{"type": "created_time", "created_time": "2026-03-01T00:00:00.000Z"}, "2026-03-01T00:00:00.000Z"},
		{"last edited time", map[string]any{"type": "last_edited_time", "last_edited_time": "2026-03-02T00:00:00.000Z"}, "2026-03-02T00:00:00.000Z"},
		{"created by", map[string]any{"type": "created_by", "created_by": map[string]any{"object": "user", "id": "u9"}}, "u9"},
		{"last edited by", map[string]any{"type": "last_edited_by", "last_edited_by": map[string]any{"object": "user", "id": "u8"}}, "u8"},
		{"unique id", map[string]any{"type": "unique_id", "unique_id": map[string]any{"prefix": "TASK", "number": 42.0}}, "TASK-42"},
		{"unique id without prefix", map[string]any{"type": "unique_id", "unique_id": map[string]any{"prefix": nil, "number": 7.0}}, 7.0},
		{"a type it does not know", map[string]any{"type": "verification", "verification": map[string]any{"state": "verified"}}, map[string]any{"state": "verified"}},
	} {
		if got := nodes.NotionSimpleValue(test.property); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: NotionSimpleValue() = %#v, want %#v", test.name, got, test.want)
		}
	}
	page := notionTitled(notionPage, "Ship it", map[string]any{
		"Due date": map[string]any{"type": "date", "date": map[string]any{"start": "2026-01-02"}},
		"Done":     map[string]any{"type": "checkbox", "checkbox": false},
	})
	want := map[string]any{
		"id": notionPage, "name": "Ship it", "url": page["url"],
		"property_name": "Ship it", "property_due_date": "2026-01-02", "property_done": false,
	}
	if got := nodes.NotionSimplifyPage(page); !reflect.DeepEqual(got, want) {
		t.Errorf("NotionSimplifyPage() = %#v\nwant %#v", got, want)
	}
}

func TestNotionWritesEveryPropertyType(t *testing.T) {
	t.Parallel()
	text := func(content string) map[string]any {
		return map[string]any{"type": "text", "text": map[string]any{"content": content}}
	}
	for _, test := range []struct {
		name, kind string
		row        map[string]any
		want       any
	}{
		{"title", "title", map[string]any{"title": "Ship it"}, map[string]any{"title": []any{text("Ship it")}}},
		{"empty title", "title", map[string]any{}, map[string]any{"title": []any{}}},
		{"plain rich text", "rich_text", map[string]any{"textContent": "notes"}, map[string]any{"rich_text": []any{text("notes")}}},
		{"formatted rich text", "rich_text", map[string]any{"richText": true, "text": map[string]any{"text": []any{
			map[string]any{"textType": "text", "text": "bold link", "isLink": true, "textLink": "https://example.test",
				"annotationUi": map[string]any{"bold": true, "color": "red"}},
			map[string]any{"text": " plain"},
		}}}, map[string]any{"rich_text": []any{
			map[string]any{"type": "text", "text": map[string]any{"content": "bold link", "link": map[string]any{"url": "https://example.test"}},
				"annotations": map[string]any{"bold": true, "color": "red"}},
			text(" plain"),
		}}},
		{"number", "number", map[string]any{"numberValue": 3.5}, map[string]any{"number": 3.5}},
		{"number as text", "number", map[string]any{"numberValue": " 12 "}, map[string]any{"number": 12.0}},
		{"empty number", "number", map[string]any{"numberValue": ""}, map[string]any{"number": nil}},
		{"select", "select", map[string]any{"selectValue": "High"}, map[string]any{"select": map[string]any{"name": "High"}}},
		{"cleared select", "select", map[string]any{"selectValue": ""}, map[string]any{"select": nil}},
		{"status", "status", map[string]any{"statusValue": "Done"}, map[string]any{"status": map[string]any{"name": "Done"}}},
		{"multi-select from text", "multi_select", map[string]any{"multiSelectValue": "a, b ,,c"},
			map[string]any{"multi_select": []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}, map[string]any{"name": "c"}}}},
		{"multi-select from a list", "multi_select", map[string]any{"multiSelectValue": []any{"x"}},
			map[string]any{"multi_select": []any{map[string]any{"name": "x"}}}},
		{"date and time", "date", map[string]any{"date": "2026-05-01T10:00:00+07:00"},
			map[string]any{"date": map[string]any{"start": "2026-05-01T10:00:00+07:00"}}},
		{"date only", "date", map[string]any{"date": "2026-05-01T10:00:00+07:00", "includeTime": false},
			map[string]any{"date": map[string]any{"start": "2026-05-01"}}},
		{"date in a zone", "date", map[string]any{"date": "2026-05-01T10:00:00Z", "timezone": "Asia/Jakarta"},
			map[string]any{"date": map[string]any{"start": "2026-05-01T17:00:00", "time_zone": "Asia/Jakarta"}}},
		{"wall clock in a zone", "date", map[string]any{"date": "2026-05-01T10:00", "timezone": "Asia/Jakarta"},
			map[string]any{"date": map[string]any{"start": "2026-05-01T10:00:00", "time_zone": "Asia/Jakarta"}}},
		{"date range", "date", map[string]any{"range": true, "dateStart": "2026-05-01", "dateEnd": "2026-05-03", "includeTime": false},
			map[string]any{"date": map[string]any{"start": "2026-05-01", "end": "2026-05-03"}}},
		{"cleared date", "date", map[string]any{"date": ""}, map[string]any{"date": nil}},
		{"checkbox", "checkbox", map[string]any{"checkboxValue": true}, map[string]any{"checkbox": true}},
		{"checkbox as text", "checkbox", map[string]any{"checkboxValue": "false"}, map[string]any{"checkbox": false}},
		{"url", "url", map[string]any{"urlValue": "https://example.test"}, map[string]any{"url": "https://example.test"}},
		{"cleared url", "url", map[string]any{"urlValue": ""}, map[string]any{"url": nil}},
		{"email", "email", map[string]any{"emailValue": "a@example.test"}, map[string]any{"email": "a@example.test"}},
		{"phone", "phone_number", map[string]any{"phoneValue": "+62 1"}, map[string]any{"phone_number": "+62 1"}},
		{"people", "people", map[string]any{"peopleValue": "u1,ab154bc247fb49fa8ae5d2b3a1b2c3d4"}, map[string]any{"people": []any{
			map[string]any{"object": "user", "id": "u1"}, map[string]any{"object": "user", "id": "ab154bc2-47fb-49fa-8ae5-d2b3a1b2c3d4"},
		}}},
		{"relation from links", "relation", map[string]any{"relationValue": []any{"https://www.notion.so/X-ab154bc247fb49fa8ae5d2b3a1b2c3d4"}},
			map[string]any{"relation": []any{map[string]any{"id": "ab154bc2-47fb-49fa-8ae5-d2b3a1b2c3d4"}}}},
		{"files", "files", map[string]any{"fileUrls": map[string]any{"fileUrl": []any{
			map[string]any{"name": "spec", "url": "https://example.test/spec.pdf"}, map[string]any{"url": "https://example.test/b.png"}, map[string]any{"url": ""},
		}}}, map[string]any{"files": []any{
			map[string]any{"name": "spec", "type": "external", "external": map[string]any{"url": "https://example.test/spec.pdf"}},
			map[string]any{"name": "https://example.test/b.png", "type": "external", "external": map[string]any{"url": "https://example.test/b.png"}},
		}}},
	} {
		got, err := nodes.NotionPropertyValue(test.kind, test.row)
		if err != nil {
			t.Errorf("%s: NotionPropertyValue() error = %v", test.name, err)
			continue
		}
		if !reflect.DeepEqual(normaliseJSON(t, got), normaliseJSON(t, test.want)) {
			t.Errorf("%s: NotionPropertyValue() = %s\nwant %s", test.name, notionShow(got), notionShow(test.want))
		}
	}
	for _, test := range []struct {
		kind string
		row  map[string]any
		want string
	}{
		{"formula", map[string]any{}, "a formula property is not written"},
		{"created_time", map[string]any{}, "not written"},
		{"", map[string]any{}, "Name|type"},
		{"number", map[string]any{"numberValue": "many"}, "not a number"},
		{"relation", map[string]any{"relationValue": "https://example.test/x"}, "not to Notion"},
		{"rich_text", map[string]any{"richText": true, "text": map[string]any{"text": []any{map[string]any{"textType": "mention"}}}}, "mention"},
		{"date", map[string]any{"range": true, "dateEnd": "2026-01-01"}, "needs its start"},
	} {
		if _, err := nodes.NotionPropertyValue(test.kind, test.row); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("NotionPropertyValue(%q, %v) error = %v, want one naming %q", test.kind, test.row, err, test.want)
		}
	}
	// A title longer than one rich text object holds is cut into several,
	// on a character boundary.
	long := strings.Repeat("é", 2500)
	value, err := nodes.NotionPropertyValue("title", map[string]any{"title": long})
	if err != nil {
		t.Fatal(err)
	}
	runs := value.(map[string]any)["title"].([]any)
	if len(runs) != 2 {
		t.Fatalf("a 2500-character title came as %d runs, want 2", len(runs))
	}
	first := runs[0].(map[string]any)["text"].(map[string]any)["content"].(string)
	second := runs[1].(map[string]any)["text"].(map[string]any)["content"].(string)
	if len([]rune(first)) != 2000 || first+second != long {
		t.Errorf("runs hold %d and %d characters, want 2000 and the rest", len([]rune(first)), len([]rune(second)))
	}
}

// Every type written and read back comes out as the value put in.
func TestNotionPropertyValuesRoundTrip(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		kind string
		row  map[string]any
		want any
	}{
		{"title", map[string]any{"title": "Plan"}, "Plan"},
		{"rich_text", map[string]any{"textContent": "notes"}, "notes"},
		{"number", map[string]any{"numberValue": 7.0}, 7.0},
		{"select", map[string]any{"selectValue": "High"}, "High"},
		{"status", map[string]any{"statusValue": "Done"}, "Done"},
		{"multi_select", map[string]any{"multiSelectValue": "a,b"}, []any{"a", "b"}},
		{"date", map[string]any{"date": "2026-05-01", "includeTime": false}, "2026-05-01"},
		{"checkbox", map[string]any{"checkboxValue": true}, true},
		{"url", map[string]any{"urlValue": "https://example.test"}, "https://example.test"},
		{"email", map[string]any{"emailValue": "a@example.test"}, "a@example.test"},
		{"phone_number", map[string]any{"phoneValue": "+1"}, "+1"},
		{"people", map[string]any{"peopleValue": "u1"}, []any{"u1"}},
		{"relation", map[string]any{"relationValue": notionPage}, []any{notionPage}},
		{"files", map[string]any{"fileUrls": map[string]any{"fileUrl": []any{map[string]any{"url": "https://example.test/a"}}}}, []any{"https://example.test/a"}},
	} {
		written, err := nodes.NotionPropertyValue(test.kind, test.row)
		if err != nil {
			t.Fatalf("%s: %v", test.kind, err)
		}
		property := normaliseJSON(t, written).(map[string]any)
		property["type"] = test.kind
		if got := nodes.NotionSimpleValue(property); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: written and read back as %#v, want %#v", test.kind, got, test.want)
		}
	}
}

func normaliseJSON(t *testing.T, value any) any {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func notionShow(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

// --- Filters --------------------------------------------------------------------

func TestNotionFilterJSONIsCheckedBeforeItIsSent(t *testing.T) {
	t.Parallel()
	for _, good := range []string{
		`{"property":"Done","checkbox":{"equals":true}}`,
		`{"timestamp":"created_time","created_time":{"past_week":{}}}`,
		`{"and":[{"property":"Done","checkbox":{"equals":true}},{"or":[{"property":"Tag","select":{"equals":"a"}},{"property":"Tag","select":{"equals":"b"}}]}]}`,
	} {
		if filter, err := nodes.NotionFilterJSON(good); err != nil || filter == nil {
			t.Errorf("NotionFilterJSON(%s) = %v, %v; want it accepted", good, filter, err)
		}
	}
	if filter, err := nodes.NotionFilterJSON(map[string]any{"property": "Done", "checkbox": map[string]any{"equals": true}}); err != nil || filter == nil {
		t.Errorf("an already decoded filter = %v, %v", filter, err)
	}
	for _, empty := range []any{"", "  ", nil, "{}"} {
		if filter, err := nodes.NotionFilterJSON(empty); err != nil || filter != nil {
			t.Errorf("NotionFilterJSON(%#v) = %v, %v; want no filter", empty, filter, err)
		}
	}
	for bad, want := range map[string]string{
		`{"property":"Done"`:                               "not valid JSON",
		`[{"property":"Done"}]`:                            "must be an object",
		`"Done"`:                                           "must be an object",
		`{"checkbox":{"equals":true}}`:                     "neither",
		`{"property":"","checkbox":{"equals":true}}`:       "must name a property",
		`{"property":"Done"}`:                              "exactly one type condition",
		`{"property":"Done","checkbox":true}`:              "must be an object of one condition",
		`{"property":"D","checkbox":{},"select":{}}`:       "exactly one type condition",
		`{"timestamp":"edited","edited":{}}`:               "created_time or last_edited_time",
		`{"and":[]}`:                                       "1 to 100",
		`{"and":[{"property":"D","checkbox":{}}],"or":[]}`: "beside other keys",
		`{"or":["x"]}`:                                     "is not an object",
		`{"and":[{"or":[{"and":[{"property":"D","checkbox":{"equals":true}}]}]}]}`:                          "more than two deep",
		`{"and":[{"property":"D","checkbox":{"equals":true}},{"property":"E","timestamp":"created_time"}]}`: "both a property and a timestamp",
	} {
		if _, err := nodes.NotionFilterJSON(bad); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("NotionFilterJSON(%s) error = %v, want one naming %q", bad, err, want)
		}
	}
}

// A manual filter becomes Notion's filter: one condition per row, joined by
// or for any and by and for all; timestamps and people-like types take
// Notion's own shapes.
func TestNotionManualFilterQueriesTheDataSource(t *testing.T) {
	t.Parallel()
	var body map[string]any
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		if status, answer, headers, ok := notionDatabase(call); ok {
			return status, answer, headers
		}
		body = call.Body
		return http.StatusOK, map[string]any{"object": "list", "results": []any{}, "has_more": false}, nil
	})
	_, _, err := runNotion(t, fake, map[string]any{
		"resource": "databasePage", "operation": "getAll", "databaseId": notionRL("id", notionDB),
		"filterType": "manual", "matchType": "allFilters",
		"filters": map[string]any{"conditions": []any{
			map[string]any{"key": "Status|status", "condition": "equals", "statusValue": "Done"},
			map[string]any{"key": "Done|checkbox", "condition": "equals", "checkboxValue": true},
			map[string]any{"key": "Points|number", "condition": "greater_than", "numberValue": "3"},
			map[string]any{"key": "Notes|rich_text", "condition": "is_empty"},
			map[string]any{"key": "Due|date", "condition": "past_week"},
			map[string]any{"key": "Created|created_time", "condition": "after", "date": "2026-01-01"},
			map[string]any{"key": "Owner|created_by", "condition": "contains", "createdByValue": "u1"},
			map[string]any{"key": "Tags|multi_select", "condition": "contains", "multiSelectValue": "urgent"},
		}},
		"options": map[string]any{"sort": map[string]any{"sortValue": []any{
			map[string]any{"key": "Due|date", "direction": "ascending"},
			map[string]any{"timestamp": true, "key": "last_edited_time", "direction": "descending"},
		}}},
	}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := map[string]any{
		"page_size": 50.0,
		"filter": map[string]any{"and": []any{
			map[string]any{"property": "Status", "status": map[string]any{"equals": "Done"}},
			map[string]any{"property": "Done", "checkbox": map[string]any{"equals": true}},
			map[string]any{"property": "Points", "number": map[string]any{"greater_than": 3.0}},
			map[string]any{"property": "Notes", "rich_text": map[string]any{"is_empty": true}},
			map[string]any{"property": "Due", "date": map[string]any{"past_week": map[string]any{}}},
			map[string]any{"timestamp": "created_time", "created_time": map[string]any{"after": "2026-01-01"}},
			map[string]any{"property": "Owner", "people": map[string]any{"contains": "u1"}},
			map[string]any{"property": "Tags", "multi_select": map[string]any{"contains": "urgent"}},
		}},
		"sorts": []any{
			map[string]any{"property": "Due", "direction": "ascending"},
			map[string]any{"timestamp": "last_edited_time", "direction": "descending"},
		},
	}
	if !reflect.DeepEqual(body, want) {
		t.Fatalf("query body = %s\nwant %s", notionShow(body), notionShow(want))
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"GET /databases/" + notionDB, "POST /data_sources/" + notionSource + "/query"}) {
		t.Fatalf("calls = %q", got)
	}

	for _, test := range []struct {
		row  map[string]any
		want string
	}{
		{map[string]any{"key": "Score|formula", "condition": "equals"}, "write the filter as JSON"},
		{map[string]any{"key": "Done|checkbox", "condition": "contains"}, "not compared by \"contains\""},
		{map[string]any{"key": "Done", "condition": "equals"}, "Name|type"},
		{map[string]any{"key": "Points|number", "condition": "equals", "numberValue": "x"}, "not a number"},
	} {
		_, _, err := runNotion(t, fake, map[string]any{
			"resource": "databasePage", "operation": "getAll", "databaseId": notionDB,
			"filterType": "manual", "filters": map[string]any{"conditions": []any{test.row}},
		}, nil)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: error = %v, want one naming %q", test.row, err, test.want)
		}
	}
	_, _, err = runNotion(t, fake, map[string]any{
		"resource": "databasePage", "operation": "getAll", "databaseId": notionDB,
		"filterType": "json", "filterJson": `{"property":"Done"}`,
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "exactly one type condition") {
		t.Errorf("a bad JSON filter: error = %v", err)
	}
}

// --- Pagination, limits and the rate limit --------------------------------------

// A query follows next_cursor while has_more, asks for no more than the limit
// still needs, and stops at the limit.
func TestNotionQueryPagesToTheLimit(t *testing.T) {
	t.Parallel()
	page := func(start, count int, more bool) map[string]any {
		results := []any{}
		for index := start; index < start+count; index++ {
			results = append(results, notionTitled(fmt.Sprintf("p%03d", index), fmt.Sprintf("Task %d", index), nil))
		}
		answer := map[string]any{"object": "list", "results": results, "has_more": more, "next_cursor": nil}
		if more {
			answer["next_cursor"] = fmt.Sprintf("cursor-%d", start+count)
		}
		return answer
	}
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		if status, answer, headers, ok := notionDatabase(call); ok {
			return status, answer, headers
		}
		size := int(call.Body["page_size"].(float64))
		switch call.Body["start_cursor"] {
		case nil:
			return http.StatusOK, page(0, size, true), nil
		case "cursor-100":
			return http.StatusOK, page(100, size, true), nil
		case "cursor-200":
			return http.StatusOK, page(200, min(size, 30), false), nil
		}
		return http.StatusBadRequest, map[string]any{"code": "validation_error", "message": "bad cursor"}, nil
	})
	base := map[string]any{"resource": "databasePage", "operation": "getAll", "databaseId": notionDB}
	with := func(extra map[string]any) map[string]any {
		merged := map[string]any{}
		for key, value := range base {
			merged[key] = value
		}
		for key, value := range extra {
			merged[key] = value
		}
		return merged
	}

	output, _, err := runNotion(t, fake, with(map[string]any{"limit": 150}), nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	got := notionJSON(output)
	if len(got) != 150 || got[0]["name"] != "Task 0" || got[149]["id"] != "p149" || got[0]["property_name"] != "Task 0" {
		t.Fatalf("a limit of 150 gave %d items, first %v", len(got), got[0])
	}
	var sizes []any
	for _, call := range fake.received() {
		if call.Method == http.MethodPost {
			sizes = append(sizes, call.Body["page_size"])
		}
	}
	if !reflect.DeepEqual(sizes, []any{100.0, 50.0}) {
		t.Fatalf("page sizes = %v, want 100 then the 50 still needed", sizes)
	}

	output, _, err = runNotion(t, fake, with(map[string]any{"returnAll": true, "simple": false}), nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := notionJSON(output); len(got) != 230 || got[229]["object"] != "page" {
		t.Fatalf("return all gave %d items, want all 230 raw pages", len(got))
	}

	// Return All stops at the run's bound rather than reading forever.
	_, _, err = runNotionWith(t, fake, with(map[string]any{"returnAll": true}), nil, func(executor *nodes.NotionExecutor) {
		executor.SetBounds(150, 10)
	})
	if err == nil || !strings.Contains(err.Error(), "passed 150 results") {
		t.Fatalf("error = %v, want the bound named", err)
	}

	_, _, err = runNotion(t, fake, with(map[string]any{"limit": 0}), nil)
	if err == nil || !strings.Contains(err.Error(), "limit must be a whole number") {
		t.Fatalf("a limit of 0: error = %v", err)
	}
}

// A 429 is waited out for the Retry-After Notion gives, and the request sent
// again; one still limited after the retries fails, naming the limit.
func TestNotionWaitsOutARateLimit(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	refusals := 2
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		mu.Lock()
		defer mu.Unlock()
		if refusals > 0 {
			refusals--
			header := http.Header{}
			if refusals == 1 {
				header.Set("Retry-After", "3")
			}
			return http.StatusTooManyRequests, map[string]any{"object": "error", "status": 429, "code": "rate_limited", "message": "slow down"}, header
		}
		return http.StatusOK, notionTitled(notionPage, "Plan", nil), nil
	})
	output, waits, err := runNotion(t, fake, map[string]any{"resource": "page", "operation": "get", "pageId": notionPage}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := notionJSON(output); len(got) != 1 || got[0]["name"] != "Plan" {
		t.Fatalf("output = %v", got)
	}
	if got := waits.All(); !reflect.DeepEqual(got, []time.Duration{3 * time.Second, 2 * time.Second}) {
		t.Fatalf("waits = %v, want Notion's 3s and then the second fallback", got)
	}
	if len(fake.received()) != 3 {
		t.Fatalf("calls = %d, want the request sent three times", len(fake.received()))
	}

	always := newFakeNotion(t, func(notionCall) (int, any, http.Header) {
		header := http.Header{}
		header.Set("Retry-After", "600")
		return http.StatusTooManyRequests, map[string]any{"code": "rate_limited", "message": "slow down"}, header
	})
	_, waits, err = runNotion(t, always, map[string]any{"resource": "page", "operation": "get", "pageId": notionPage}, nil)
	if err == nil || !strings.Contains(err.Error(), "429 rate_limited") || !strings.Contains(err.Error(), "after 4 retries") {
		t.Fatalf("error = %v, want the rate limit named", err)
	}
	for _, wait := range waits.All() {
		if wait != time.Minute {
			t.Fatalf("waits = %v, want a Retry-After of ten minutes capped at one", waits.All())
		}
	}
}

// A refusal names Notion's status, code and message, and the secret is never
// part of it.
func TestNotionSurfacesNotionsOwnError(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		if call.Method == http.MethodPatch {
			return http.StatusBadRequest, map[string]any{"object": "error", "status": 400, "code": "validation_error",
				"message": "Status is expected to be status. " + notionSecret}, nil
		}
		return http.StatusNotFound, map[string]any{"object": "error", "status": 404, "code": "object_not_found",
			"message": "Could not find page with ID: " + notionPage + "."}, nil
	})
	_, _, err := runNotion(t, fake, map[string]any{
		"resource": "databasePage", "operation": "update", "pageId": notionPage,
		"propertiesUi": map[string]any{"propertyValues": []any{map[string]any{"key": "Status|select", "selectValue": "Done"}}},
	}, nil)
	var detailed interface{ ItemErrorFields() map[string]any }
	if err == nil || !strings.Contains(err.Error(), `Notion answered 400 validation_error to update the page: Status is expected to be status.`) {
		t.Fatalf("error = %v", err)
	}
	if !errorsAs(err, &detailed) || detailed.ItemErrorFields()["httpCode"] != "400" {
		t.Fatalf("error %T carries no httpCode", err)
	}
	_, _, err = runNotion(t, fake, map[string]any{"resource": "page", "operation": "get", "pageId": notionPage}, nil)
	if err == nil || !strings.Contains(err.Error(), "404 object_not_found to read the page: Could not find page") {
		t.Fatalf("error = %v", err)
	}
}

func errorsAs(err error, target *interface{ ItemErrorFields() map[string]any }) bool {
	typed, ok := err.(interface{ ItemErrorFields() map[string]any })
	if ok {
		*target = typed
	}
	return ok
}

// --- Databases and data sources ---------------------------------------------------

// A database of several data sources is named by one of them; the error says
// which there are. A data source's own ID is read as one.
func TestNotionResolvesADatabaseToItsDataSource(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		switch {
		case call.Path == "/databases/"+notionDB:
			return http.StatusOK, map[string]any{"object": "database", "id": notionDB, "data_sources": []any{
				map[string]any{"id": "aaaa", "name": "2025"}, map[string]any{"id": "bbbb", "name": "2026"},
			}}, nil
		case call.Path == "/databases/"+notionSource:
			return http.StatusNotFound, map[string]any{"code": "object_not_found", "message": "Could not find database"}, nil
		case call.Path == "/data_sources/"+notionSource:
			return http.StatusOK, map[string]any{"object": "data_source", "id": notionSource, "properties": map[string]any{}}, nil
		}
		return http.StatusOK, map[string]any{"results": []any{}, "has_more": false}, nil
	})
	_, _, err := runNotion(t, fake, map[string]any{"resource": "databasePage", "operation": "getAll", "databaseId": notionDB}, nil)
	if err == nil || !strings.Contains(err.Error(), "has 2 data sources, 2025 (aaaa), 2026 (bbbb)") {
		t.Fatalf("error = %v", err)
	}
	_, _, err = runNotion(t, fake, map[string]any{"resource": "databasePage", "operation": "getAll", "databaseId": strings.ReplaceAll(notionSource, "-", "")}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	got := fake.paths(t)[1:]
	if want := []string{"GET /databases/" + notionSource, "GET /data_sources/" + notionSource, "POST /data_sources/" + notionSource + "/query"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

// Two items on one database resolve it once.
func TestNotionResolvesADatabaseOncePerBatch(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		if status, answer, headers, ok := notionDatabase(call); ok {
			return status, answer, headers
		}
		return http.StatusOK, map[string]any{"results": []any{notionTitled(notionPage, "x", nil)}, "has_more": false}, nil
	})
	output, _, err := runNotion(t, fake, map[string]any{"resource": "databasePage", "operation": "getAll", "databaseId": notionDB},
		workflow.NodeInput{"main": {{JSON: map[string]any{}, Paired: &workflow.PairedItem{ItemIndex: 0}}, {JSON: map[string]any{}, Paired: &workflow.PairedItem{ItemIndex: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.paths(t); len(got) != 3 || got[0] != "GET /databases/"+notionDB || got[2] != "POST /data_sources/"+notionSource+"/query" {
		t.Fatalf("calls = %q, want the database read once", got)
	}
	if output[0][1].Paired.ItemIndex != 1 {
		t.Fatalf("the second item's page is paired with %+v", output[0][1].Paired)
	}
}

func TestNotionDatabaseGetAndSearch(t *testing.T) {
	t.Parallel()
	source := map[string]any{"object": "data_source", "id": notionSource, "title": []any{map[string]any{"plain_text": "Tasks"}},
		"parent": map[string]any{"type": "database_id", "database_id": notionDB}}
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		if status, answer, headers, ok := notionDatabase(call); ok {
			return status, answer, headers
		}
		if call.Path == "/data_sources/"+notionSource {
			return http.StatusOK, map[string]any{"object": "data_source", "properties": map[string]any{"Name": map[string]any{"type": "title"}}}, nil
		}
		return http.StatusOK, map[string]any{"results": []any{source}, "has_more": false}, nil
	})
	output, _, err := runNotion(t, fake, map[string]any{"resource": "database", "operation": "search", "text": "Tas",
		"options": map[string]any{"sort": map[string]any{"sortValue": map[string]any{"direction": "ascending", "timestamp": "last_edited_time"}}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"id": notionDB, "name": "Tasks", "url": "https://www.notion.so/" + strings.ReplaceAll(notionDB, "-", "")}
	if got := notionJSON(output); !reflect.DeepEqual(got, []map[string]any{want}) {
		t.Fatalf("output = %v, want %v", got, want)
	}
	search := fake.received()[0].Body
	if wantBody := map[string]any{"query": "Tas", "page_size": 50.0, "filter": map[string]any{"property": "object", "value": "data_source"},
		"sort": map[string]any{"direction": "ascending", "timestamp": "last_edited_time"}}; !reflect.DeepEqual(search, wantBody) {
		t.Fatalf("search body = %v", search)
	}

	output, _, err = runNotion(t, fake, map[string]any{"resource": "database", "operation": "get", "databaseId": notionDB, "simple": false}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := notionJSON(output)[0]; got["object"] != "database" || notionMap(got["properties"])["Name"] == nil {
		t.Fatalf("a raw database = %v, want its data source's properties on it", got)
	}
	output, _, err = runNotion(t, fake, map[string]any{"resource": "database", "operation": "getAll", "returnAll": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := notionJSON(output); len(got) != 1 || got[0]["id"] != notionDB {
		t.Fatalf("output = %v", got)
	}
}

func notionMap(value any) map[string]any {
	typed, _ := value.(map[string]any)
	return typed
}

// --- Creating and updating pages ----------------------------------------------------

// A database page goes under the data source, with the Title parameter in the
// title property the schema names, the rows' properties and the first hundred
// blocks; the rest are appended.
func TestNotionCreatesADatabasePage(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		if status, answer, headers, ok := notionDatabase(call); ok {
			return status, answer, headers
		}
		switch call.Path {
		case "/data_sources/" + notionSource:
			return http.StatusOK, map[string]any{"properties": map[string]any{
				"Task": map[string]any{"type": "title"}, "Points": map[string]any{"type": "number"},
			}}, nil
		case "/pages":
			return http.StatusOK, notionTitled(notionPage, "Ship it", nil), nil
		}
		return http.StatusOK, map[string]any{"object": "list", "results": call.Body["children"]}, nil
	})
	blocks := []any{}
	for index := range 120 {
		blocks = append(blocks, map[string]any{"type": "paragraph", "textContent": fmt.Sprintf("line %d", index)})
	}
	output, _, err := runNotion(t, fake, map[string]any{
		"resource": "databasePage", "databaseId": notionRL("url", "https://www.notion.so/"+strings.ReplaceAll(notionDB, "-", "")+"?v=abc"),
		"title": "={{ $json.name }}",
		"propertiesUi": map[string]any{"propertyValues": []any{
			map[string]any{"key": "Status|select", "selectValue": "Open"},
			map[string]any{"key": "Points", "numberValue": 3},
		}},
		"blockUi": map[string]any{"blockValues": blocks},
		"options": map[string]any{"icon": "🚀"},
	}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := notionJSON(output); got[0]["name"] != "Ship it" || got[0]["id"] != notionPage {
		t.Fatalf("output = %v", got)
	}
	want := []string{"GET /databases/" + notionDB, "GET /data_sources/" + notionSource, "POST /pages", "PATCH /blocks/" + notionPage + "/children"}
	if got := fake.paths(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
	created := fake.received()[2].Body
	wantProperties := map[string]any{
		"Task":   map[string]any{"title": []any{map[string]any{"type": "text", "text": map[string]any{"content": "Ada"}}}},
		"Status": map[string]any{"select": map[string]any{"name": "Open"}},
		"Points": map[string]any{"number": 3.0},
	}
	if !reflect.DeepEqual(created["properties"], wantProperties) ||
		!reflect.DeepEqual(created["parent"], map[string]any{"type": "data_source_id", "data_source_id": notionSource}) ||
		!reflect.DeepEqual(created["icon"], map[string]any{"type": "emoji", "emoji": "🚀"}) {
		t.Fatalf("create body = %s", notionShow(created))
	}
	if children := created["children"].([]any); len(children) != 100 ||
		!reflect.DeepEqual(children[0], map[string]any{"object": "block", "type": "paragraph", "paragraph": map[string]any{"rich_text": []any{
			map[string]any{"type": "text", "text": map[string]any{"content": "line 0"}},
		}}}) {
		t.Fatalf("the page was created with %d blocks, first %v", len(children), children[0])
	}
	if appended := fake.received()[3].Body["children"].([]any); len(appended) != 20 {
		t.Fatalf("appended %d blocks, want the last 20", len(appended))
	}
}

// An update sends the rows' properties, reads the page for a row whose key
// names no type, and moves the page to the trash when asked.
func TestNotionUpdatesADatabasePage(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		if call.Method == http.MethodGet {
			return http.StatusOK, notionTitled(notionPage, "Plan", map[string]any{"Done": map[string]any{"type": "checkbox", "checkbox": false}}), nil
		}
		return http.StatusOK, notionTitled(notionPage, "Plan", map[string]any{"Done": map[string]any{"type": "checkbox", "checkbox": true}}), nil
	})
	output, _, err := runNotion(t, fake, map[string]any{
		"resource": "databasePage", "operation": "update", "pageId": notionRL("id", strings.ReplaceAll(notionPage, "-", "")),
		"propertiesUi": map[string]any{"propertyValues": []any{
			map[string]any{"key": "Done", "checkboxValue": true},
			map[string]any{"key": "Due|date", "date": "2026-07-01", "includeTime": false},
		}},
		"options": map[string]any{"archive": true},
	}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"GET /pages/" + notionPage, "PATCH /pages/" + notionPage}) {
		t.Fatalf("calls = %q", got)
	}
	want := map[string]any{
		"properties": map[string]any{
			"Done": map[string]any{"checkbox": true},
			"Due":  map[string]any{"date": map[string]any{"start": "2026-07-01"}},
		},
		"in_trash": true,
	}
	if got := fake.received()[1].Body; !reflect.DeepEqual(got, want) {
		t.Fatalf("update body = %s", notionShow(got))
	}
	if got := notionJSON(output); got[0]["property_done"] != true {
		t.Fatalf("output = %v", got)
	}
}

func TestNotionPageCreateArchiveAndSearch(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		if call.Path == "/search" {
			return http.StatusOK, map[string]any{"results": []any{
				notionTitled(notionPage, "Plan", nil),
				map[string]any{"object": "data_source", "id": notionSource, "title": []any{map[string]any{"plain_text": "Tasks"}},
					"parent": map[string]any{"database_id": notionDB}, "url": "https://www.notion.so/tasks"},
			}, "has_more": false}, nil
		}
		return http.StatusOK, notionTitled(notionPage, "Plan", nil), nil
	})
	_, _, err := runNotion(t, fake, map[string]any{
		"resource": "page", "pageId": notionRL("url", "https://www.notion.so/Parent-"+strings.ReplaceAll(notionBlock, "-", "")),
		"title": "Plan",
		"blockUi": map[string]any{"blockValues": []any{
			map[string]any{"type": "heading_2", "textContent": "Goals"},
			map[string]any{"type": "to_do", "textContent": "Write it", "checked": true},
			map[string]any{"type": "bulleted_list_item", "richText": true, "text": map[string]any{"text": []any{map[string]any{"text": "point", "annotationUi": map[string]any{"italic": true}}}}},
		}},
	}, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	created := fake.received()[0].Body
	wantCreated := map[string]any{
		"parent":     map[string]any{"type": "page_id", "page_id": notionBlock},
		"properties": map[string]any{"title": map[string]any{"title": []any{map[string]any{"type": "text", "text": map[string]any{"content": "Plan"}}}}},
		"children": []any{
			map[string]any{"object": "block", "type": "heading_2", "heading_2": map[string]any{"rich_text": []any{map[string]any{"type": "text", "text": map[string]any{"content": "Goals"}}}}},
			map[string]any{"object": "block", "type": "to_do", "to_do": map[string]any{"checked": true, "rich_text": []any{map[string]any{"type": "text", "text": map[string]any{"content": "Write it"}}}}},
			map[string]any{"object": "block", "type": "bulleted_list_item", "bulleted_list_item": map[string]any{"rich_text": []any{
				map[string]any{"type": "text", "text": map[string]any{"content": "point"}, "annotations": map[string]any{"italic": true}},
			}}},
		},
	}
	if !reflect.DeepEqual(created, wantCreated) {
		t.Fatalf("create body = %s", notionShow(created))
	}

	if _, _, err := runNotion(t, fake, map[string]any{"resource": "page", "operation": "archive", "pageId": notionPage}, nil); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if archived := fake.received()[1]; archived.Method != http.MethodPatch || !reflect.DeepEqual(archived.Body, map[string]any{"in_trash": true}) {
		t.Fatalf("archive sent %s %s %v", archived.Method, archived.Path, archived.Body)
	}

	output, _, err := runNotion(t, fake, map[string]any{"resource": "page", "operation": "search", "text": "Plan", "returnAll": true,
		"options": map[string]any{"filter": map[string]any{"filters": map[string]any{"property": "object", "value": "database"}}}}, nil)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if body := fake.received()[2].Body; !reflect.DeepEqual(body["filter"], map[string]any{"property": "object", "value": "data_source"}) || body["page_size"] != 100.0 {
		t.Fatalf("search body = %v, want a database filter sent as data_source", body)
	}
	got := notionJSON(output)
	if len(got) != 2 || got[0]["name"] != "Plan" || got[1]["id"] != notionDB || got[1]["url"] != "https://www.notion.so/tasks" {
		t.Fatalf("output = %v", got)
	}

	_, _, err = runNotion(t, fake, map[string]any{"resource": "page", "blockUi": map[string]any{"blockValues": []any{map[string]any{"type": "image"}}}, "pageId": notionPage}, nil)
	if err == nil || !strings.Contains(err.Error(), "is a image, which this node does not write") {
		t.Fatalf("an image block: error = %v", err)
	}
}

// --- Blocks -----------------------------------------------------------------------

// Append sends a hundred blocks to a request and answers with all of them.
func TestNotionAppendsBlocksAHundredAtATime(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		return http.StatusOK, map[string]any{"object": "list", "results": call.Body["children"], "has_more": false}, nil
	})
	rows := []any{}
	for index := range 150 {
		rows = append(rows, map[string]any{"type": "numbered_list_item", "textContent": fmt.Sprint(index)})
	}
	block := strings.ReplaceAll(notionBlock, "-", "")
	output, _, err := runNotion(t, fake, map[string]any{
		"resource": "block", "blockId": notionRL("url", "https://www.notion.so/Page-"+strings.ReplaceAll(notionPage, "-", "")+"#"+block),
		"blockUi": map[string]any{"blockValues": rows},
	}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"PATCH /blocks/" + notionBlock + "/children", "PATCH /blocks/" + notionBlock + "/children"}) {
		t.Fatalf("calls = %q, want the block after the # appended to twice", got)
	}
	if got := notionJSON(output); len(got) != 1 || len(got[0]["results"].([]any)) != 150 {
		t.Fatalf("output = one item with %d results, want 150", len(got[0]["results"].([]any)))
	}
	_, _, err = runNotion(t, fake, map[string]any{"resource": "block", "blockId": notionBlock}, nil)
	if err == nil || !strings.Contains(err.Error(), "no blocks to append") {
		t.Fatalf("an empty append: error = %v", err)
	}
}

// Nested blocks follow their parent, depth first, and stop at the depth
// bound; a block below it keeps has_children and is not read.
func TestNotionReadsNestedBlocksToTheDepthBound(t *testing.T) {
	t.Parallel()
	child := func(id string, nested bool) map[string]any {
		return map[string]any{"object": "block", "id": id, "type": "toggle", "has_children": nested}
	}
	tree := map[string][]any{
		notionBlock: {child("a", true), child("b", false)},
		"a":         {child("a1", true)},
		"a1":        {child("a2", true)},
		"a2":        {child("a3", false)},
	}
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		id := strings.TrimSuffix(strings.TrimPrefix(call.Path, "/blocks/"), "/children")
		return http.StatusOK, map[string]any{"results": tree[id], "has_more": false}, nil
	})
	output, _, err := runNotionWith(t, fake, map[string]any{"resource": "block", "operation": "getAll", "blockId": notionBlock, "fetchNestedBlocks": true, "returnAll": true},
		nil, func(executor *nodes.NotionExecutor) { executor.SetBounds(10000, 2) })
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	ids := []any{}
	for _, block := range notionJSON(output) {
		ids = append(ids, block["id"])
	}
	if !reflect.DeepEqual(ids, []any{"a", "a1", "b"}) {
		t.Fatalf("blocks = %v, want a, its child a1, then b, and nothing below depth 2", ids)
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"GET /blocks/" + notionBlock + "/children", "GET /blocks/a/children"}) {
		t.Fatalf("calls = %q", got)
	}
	if query := fake.received()[0].Query; query.Get("page_size") != "100" {
		t.Fatalf("query = %v", query)
	}

	// Without nesting, the limit counts the block's own children.
	output, _, err = runNotion(t, fake, map[string]any{"resource": "block", "operation": "getAll", "blockId": notionBlock, "limit": 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := notionJSON(output); len(got) != 1 || got[0]["id"] != "a" {
		t.Fatalf("output = %v", got)
	}

	// Nested blocks count toward the run's bound.
	_, _, err = runNotionWith(t, fake, map[string]any{"resource": "block", "operation": "getAll", "blockId": notionBlock, "fetchNestedBlocks": true, "returnAll": true},
		nil, func(executor *nodes.NotionExecutor) { executor.SetBounds(3, 10) })
	if err == nil || !strings.Contains(err.Error(), "nested blocks passed 3") {
		t.Fatalf("error = %v, want the bound named", err)
	}
}

// notionTreeStub answers /blocks/{id}/children from a tree, two blocks to a
// page so a list of children is read across cursors, and refuses the first
// read of each block named in limited with a 429.
func notionTreeStub(t *testing.T, tree map[string][]any, limited ...string) *fakeNotion {
	t.Helper()
	var mu sync.Mutex
	refuse := map[string]bool{}
	for _, id := range limited {
		refuse[id] = true
	}
	return newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		id := strings.TrimSuffix(strings.TrimPrefix(call.Path, "/blocks/"), "/children")
		mu.Lock()
		if refuse[id] {
			refuse[id] = false
			mu.Unlock()
			header := http.Header{}
			header.Set("Retry-After", "1")
			return http.StatusTooManyRequests, map[string]any{"object": "error", "status": 429, "code": "rate_limited", "message": "slow down"}, header
		}
		mu.Unlock()
		size, _ := strconv.Atoi(call.Query.Get("page_size"))
		size = min(size, 2)
		start, _ := strconv.Atoi(call.Query.Get("start_cursor"))
		children := tree[id]
		end := min(start+size, len(children))
		answer := map[string]any{"object": "list", "results": children[start:end], "has_more": end < len(children), "next_cursor": nil}
		if end < len(children) {
			answer["next_cursor"] = strconv.Itoa(end)
		}
		return http.StatusOK, answer, nil
	})
}

func notionTreeBlock(id, kind string, nested bool) map[string]any {
	return map[string]any{
		"object": "block", "id": id, "type": kind, "has_children": nested,
		"parent": map[string]any{"type": "block_id", "block_id": "as Notion gives it"},
	}
}

// Nested blocks come as one flat list, each right after its parent and with
// its parent's ID in parent_id, as n8n's node outputs them: depth first past
// two levels, across pages of children at every depth, through a rate limit
// on a nested read, and never into a child page.
func TestNotionNestsBlocksAsAFlatListWithTheirParentID(t *testing.T) {
	t.Parallel()
	tree := map[string][]any{
		notionBlock: {notionTreeBlock("a", "toggle", true), notionTreeBlock("b", "paragraph", false), notionTreeBlock("p", "child_page", true)},
		"a":         {notionTreeBlock("a1", "toggle", true), notionTreeBlock("a2", "paragraph", false), notionTreeBlock("a3", "paragraph", false)},
		"a1":        {notionTreeBlock("a1x", "toggle", true)},
		"a1x":       {notionTreeBlock("a1x1", "paragraph", false), notionTreeBlock("a1x2", "paragraph", false), notionTreeBlock("a1x3", "paragraph", false)},
		"p":         {notionTreeBlock("never", "paragraph", false)},
	}
	fake := notionTreeStub(t, tree, "a1x")
	output, waits, err := runNotion(t, fake, map[string]any{
		"resource": "block", "operation": "getAll", "blockId": notionBlock, "fetchNestedBlocks": true, "returnAll": true,
	}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	type row struct{ id, parent any }
	got := []row{}
	for _, block := range notionJSON(output) {
		got = append(got, row{block["id"], block["parent_id"]})
		if parent := notionMap(block["parent"]); parent["block_id"] != "as Notion gives it" {
			t.Errorf("block %v parent = %v, want Notion's own parent field kept", block["id"], block["parent"])
		}
	}
	want := []row{
		{"a", notionBlock}, {"a1", "a"}, {"a1x", "a1"},
		{"a1x1", "a1x"}, {"a1x2", "a1x"}, {"a1x3", "a1x"},
		{"a2", "a"}, {"a3", "a"},
		{"b", notionBlock}, {"p", notionBlock},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blocks = %v\nwant   %v", got, want)
	}
	for _, path := range fake.paths(t) {
		if path == "GET /blocks/p/children" {
			t.Fatalf("calls = %v, want a child page's own content left unread", fake.paths(t))
		}
	}
	if got := waits.All(); !reflect.DeepEqual(got, []time.Duration{time.Second}) {
		t.Fatalf("waits = %v, want the nested read's Retry-After waited out once", got)
	}
	// Two pages of the root's children, two of a's, one refused and two read
	// of a1x's, one of a1's.
	if calls := len(fake.received()); calls != 8 {
		t.Fatalf("calls = %d (%v), want 8", calls, fake.paths(t))
	}

	// Off, the asked-for block's own children carry parent_id too.
	plain := notionTreeStub(t, tree)
	output, _, err = runNotion(t, plain, map[string]any{"resource": "block", "operation": "getAll", "blockId": notionBlock, "returnAll": true}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if blocks := notionJSON(output); len(blocks) != 3 || blocks[0]["parent_id"] != notionBlock {
		t.Fatalf("blocks = %v, want the three children with the asked-for block as parent_id", blocks)
	}
}

// The limit counts nested blocks as well, and no list is read past it.
func TestNotionLimitCountsNestedBlocks(t *testing.T) {
	t.Parallel()
	tree := map[string][]any{
		notionBlock: {notionTreeBlock("a", "toggle", true), notionTreeBlock("b", "toggle", true)},
		"a":         {notionTreeBlock("a1", "toggle", true), notionTreeBlock("a2", "paragraph", false), notionTreeBlock("a3", "paragraph", false)},
		"a1":        {notionTreeBlock("a1x", "paragraph", false)},
		"b":         {notionTreeBlock("never", "paragraph", false)},
	}
	fake := notionTreeStub(t, tree)
	output, _, err := runNotion(t, fake, map[string]any{
		"resource": "block", "operation": "getAll", "blockId": notionBlock, "fetchNestedBlocks": true, "limit": 4,
	}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	ids := []any{}
	for _, block := range notionJSON(output) {
		ids = append(ids, block["id"])
	}
	if !reflect.DeepEqual(ids, []any{"a", "a1", "a1x", "a2"}) {
		t.Fatalf("blocks = %v, want the first four in tree order", ids)
	}
	calls := fake.received()
	sizes := []string{}
	for _, call := range calls {
		sizes = append(sizes, call.Path+"?"+call.Query.Get("page_size"))
	}
	want := []string{
		"/blocks/" + notionBlock + "/children?4", "/blocks/a/children?3", "/blocks/a/children?1", "/blocks/a1/children?2",
	}
	if !reflect.DeepEqual(sizes, want) {
		t.Fatalf("requests = %v\nwant     %v", sizes, want)
	}
}

// Every block read at any depth counts towards the run's bound, and a list
// of children is not read past it: the tree is refused by name, with the
// requests it took bounded by the blocks it read.
func TestNotionBoundCountsEveryNestedBlock(t *testing.T) {
	t.Parallel()
	wide := make([]any, 0, 40)
	for index := range 40 {
		wide = append(wide, notionTreeBlock(fmt.Sprintf("w%d", index), "paragraph", false))
	}
	tree := map[string][]any{
		notionBlock: {notionTreeBlock("a", "toggle", true)},
		"a":         {notionTreeBlock("b", "toggle", true)},
		"b":         {notionTreeBlock("c", "toggle", true)},
		"c":         wide,
	}
	fake := notionTreeStub(t, tree)
	_, _, err := runNotionWith(t, fake, map[string]any{
		"resource": "block", "operation": "getAll", "blockId": notionBlock, "fetchNestedBlocks": true, "returnAll": true,
	}, nil, func(executor *nodes.NotionExecutor) { executor.SetBounds(8, 10) })
	if err == nil || !strings.Contains(err.Error(), "nested blocks passed 8") {
		t.Fatalf("error = %v, want the bound named", err)
	}
	// Root, a and b are one request each; c's 40 children are read two to a
	// page only until one more than the bound's remaining 5 is in hand.
	if calls := len(fake.received()); calls != 6 {
		t.Fatalf("calls = %d (%v), want 6", calls, fake.paths(t))
	}
}

// A run that is cancelled sends nothing more.
func TestNotionHonoursCancellation(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(notionCall) (int, any, http.Header) {
		return http.StatusOK, map[string]any{}, nil
	})
	executor, _ := nodes.NewNotionExecutorAt(sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://")), fake.server.URL+"/v1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := executor.Execute(ctx, chatIR(nodes.NotionNodeType, nodes.NotionCredentialType, map[string]any{"resource": "page", "operation": "get", "pageId": notionPage}),
		oneItem(), engine.Request{})
	if err == nil || len(fake.received()) != 0 {
		t.Fatalf("error = %v, calls = %d; want a cancelled run to send nothing", err, len(fake.received()))
	}
}

// The credential is held to its own host: a stand-in it is not scoped to
// never sees the secret.
func TestNotionKeepsTheSecretToItsHost(t *testing.T) {
	t.Parallel()
	fake := newFakeNotion(t, func(notionCall) (int, any, http.Header) {
		return http.StatusOK, map[string]any{}, nil
	})
	executor, _ := nodes.NewNotionExecutorAt(sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://")), fake.server.URL+"/v1")
	credentials := chatCredentials{"cred": engine.Credential{
		Name: "Notion", Type: nodes.NotionCredentialType, Fields: map[string]string{"apiKey": notionSecret}, AllowedDomains: []string{"api.notion.com"},
	}}
	_, err := executor.Execute(context.Background(), chatIR(nodes.NotionNodeType, nodes.NotionCredentialType, map[string]any{"resource": "page", "operation": "get", "pageId": notionPage}),
		oneItem(), engine.Request{Credentials: credentials})
	if err == nil || len(fake.received()) != 0 {
		t.Fatalf("error = %v, calls = %d; want the request refused before it is sent", err, len(fake.received()))
	}
}

func TestNotionNodeValidatesItsSelectors(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		ok         bool
	}{
		{map[string]any{}, true},
		{map[string]any{"resource": "databasePage", "operation": "getAll", "filterType": "json"}, true},
		{map[string]any{"resource": "block"}, true},
		{map[string]any{"resource": "={{ $json.r }}"}, true},
		{map[string]any{"resource": "user"}, false},
		{map[string]any{"resource": "block", "operation": "delete"}, false},
		{map[string]any{"resource": "databasePage", "operation": "getAll", "filterType": "sql"}, false},
	} {
		err := nodes.ValidateNotionForTest(workflow.Node{Type: nodes.NotionNodeType, Parameters: test.parameters})
		if (err == nil) != test.ok {
			t.Errorf("%v: Validate() = %v, want ok %v", test.parameters, err, test.ok)
		}
	}
	for resource, operation := range map[string]string{"block": "append", "database": "getAll", "databasePage": "create", "page": "create"} {
		if got := nodes.NotionDefaultOperation(resource); got != operation {
			t.Errorf("NotionDefaultOperation(%s) = %q, want %q", resource, got, operation)
		}
	}
}

// Simplify Output gives each listed block n8n's simplified shape: root_id,
// no times or creator, and its text as content. A child page's title and a
// block in Notion's old text field replace the type object; a rich_text
// block keeps it beside content; a block with no text is only trimmed.
func TestNotionSimplifiesListedBlocks(t *testing.T) {
	t.Parallel()
	stamp := func(block map[string]any, body map[string]any) map[string]any {
		block["created_time"] = "2026-12-01T00:00:00.000Z"
		block["last_edited_time"] = "2026-12-02T00:00:00.000Z"
		block["created_by"] = map[string]any{"object": "user", "id": "u"}
		if body != nil {
			block[block["type"].(string)] = body
		}
		return block
	}
	richText := func(parts ...string) []any {
		list := []any{}
		for _, part := range parts {
			list = append(list, map[string]any{"type": "text", "plain_text": part})
		}
		return list
	}
	tree := map[string][]any{
		notionBlock: {
			stamp(notionTreeBlock("para", "paragraph", true), map[string]any{"rich_text": richText("Hello, ", "world"), "color": "default"}),
			stamp(notionTreeBlock("page", "child_page", false), map[string]any{"title": "Meeting notes"}),
			stamp(notionTreeBlock("old", "code", false), map[string]any{"text": richText("x := 1"), "language": "go"}),
			stamp(notionTreeBlock("rule", "divider", false), map[string]any{}),
		},
		"para": {stamp(notionTreeBlock("inner", "to_do", false), map[string]any{"rich_text": richText("Reply"), "checked": true})},
	}
	output, _, err := runNotion(t, notionTreeStub(t, tree), map[string]any{
		"resource": "block", "operation": "getAll", "blockId": notionBlock, "returnAll": true,
		"fetchNestedBlocks": true, "simplifyOutput": true,
	}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	blocks := notionJSON(output)
	if len(blocks) != 5 {
		t.Fatalf("blocks = %v, want five", blocks)
	}
	byID := map[string]map[string]any{}
	for _, block := range blocks {
		for _, gone := range []string{"created_time", "last_edited_time", "created_by"} {
			if _, present := block[gone]; present {
				t.Errorf("block %v keeps %s", block["id"], gone)
			}
		}
		if block["root_id"] != notionBlock {
			t.Errorf("block %v root_id = %v, want the block asked for", block["id"], block["root_id"])
		}
		byID[block["id"].(string)] = block
	}
	if para := byID["para"]; para["content"] != "Hello, world" || notionMap(para["paragraph"])["color"] != "default" {
		t.Errorf("paragraph = %v, want content beside its paragraph object", para)
	}
	if page := byID["page"]; page["content"] != "Meeting notes" || page["child_page"] != nil {
		t.Errorf("child page = %v, want its title as content in place of child_page", page)
	}
	if old := byID["old"]; old["content"] != "x := 1" || old["code"] != nil {
		t.Errorf("old-style code = %v, want its text as content in place of code", old)
	}
	if rule := byID["rule"]; rule["content"] != nil || rule["divider"] == nil {
		t.Errorf("divider = %v, want it only trimmed", rule)
	}
	if inner := byID["inner"]; inner["content"] != "Reply" || inner["parent_id"] != "para" {
		t.Errorf("nested to-do = %v, want content and its own parent_id", inner)
	}

	// Off, the blocks are Notion's answer with parent_id added.
	output, _, err = runNotion(t, notionTreeStub(t, tree), map[string]any{
		"resource": "block", "operation": "getAll", "blockId": notionBlock, "returnAll": true,
	}, nil)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if first := notionJSON(output)[0]; first["created_time"] == nil || first["content"] != nil || first["root_id"] != nil {
		t.Errorf("unsimplified block = %v, want Notion's own fields", first)
	}
}

// Notion reads a date and time without an offset as UTC. It was written on the
// workflow's clocks: nine in the morning in Jakarta is not four in the afternoon.
func TestNotionReadsDatesOnTheWorkflowsClocks(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	fake := newFakeNotion(t, func(call notionCall) (int, any, http.Header) {
		if status, answer, headers, ok := notionDatabase(call); ok {
			return status, answer, headers
		}
		bodies = append(bodies, call.Body)
		if strings.HasSuffix(call.Path, "/query") {
			return http.StatusOK, map[string]any{"object": "list", "results": []any{}, "has_more": false}, nil
		}
		return http.StatusOK, notionTitled("p1", "Task", nil), nil
	})
	executor, _ := nodes.NewNotionExecutorAt(sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://")), fake.server.URL+"/v1")
	request := engine.Request{
		Workflow: expression.WorkflowContext{Timezone: "Asia/Jakarta"},
		Credentials: chatCredentials{"cred": engine.Credential{
			Name: "Notion", Type: nodes.NotionCredentialType, Fields: map[string]string{"apiKey": notionSecret},
			AllowedDomains: []string{httptestHost(fake.server.URL)},
		}},
	}
	run := func(parameters map[string]any) map[string]any {
		t.Helper()
		if _, err := executor.Execute(context.Background(), chatIR(nodes.NotionNodeType, nodes.NotionCredentialType, parameters), oneItem(), request); err != nil {
			t.Fatal(err)
		}
		return bodies[len(bodies)-1]
	}

	body := run(map[string]any{
		"resource": "databasePage", "operation": "update", "pageId": notionRL("id", notionDB),
		"propertiesUi": map[string]any{"propertyValues": []any{
			map[string]any{"key": "Picked|date", "date": "2026-05-01T09:00:00"},
			map[string]any{"key": "Now|date", "date": "2026-05-01T02:00:00.000Z"},
			map[string]any{"key": "Day|date", "date": "2026-05-01"},
			map[string]any{"key": "Early|date", "date": "2026-04-30T23:30:00.000Z", "includeTime": false},
			map[string]any{"key": "Tokyo|date", "date": "2026-05-01T02:00:00Z", "timezone": "Asia/Tokyo"},
		}},
	})
	properties := body["properties"].(map[string]any)
	for name, want := range map[string]map[string]any{
		"Picked": {"start": "2026-05-01T09:00:00+07:00"}, "Now": {"start": "2026-05-01T02:00:00.000Z"}, "Day": {"start": "2026-05-01"},
		"Early": {"start": "2026-05-01"}, "Tokyo": {"start": "2026-05-01T11:00:00", "time_zone": "Asia/Tokyo"},
	} {
		if got := properties[name].(map[string]any)["date"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}

	body = run(map[string]any{
		"resource": "databasePage", "operation": "getAll", "databaseId": notionRL("id", notionDB), "filterType": "manual",
		"filters": map[string]any{"conditions": []any{map[string]any{"key": "Due|date", "condition": "after", "date": "2026-05-01T00:00:00"}}},
	})
	if got := notionShow(body["filter"]); !strings.Contains(got, `"2026-05-01T00:00:00+07:00"`) {
		t.Errorf("filter = %s, want midnight in Jakarta", got)
	}
}

// Notion counts the characters of a text as JavaScript does, an emoji as two.
func TestNotionCutsLongTextAsNotionCountsIt(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("ok 🎉 ", 700)
	value, err := nodes.NotionPropertyValue("rich_text", map[string]any{"textContent": long})
	if err != nil {
		t.Fatal(err)
	}
	joined := ""
	for _, entry := range value.(map[string]any)["rich_text"].([]any) {
		content := entry.(map[string]any)["text"].(map[string]any)["content"].(string)
		if size := len(utf16.Encode([]rune(content))); size > 2000 {
			t.Errorf("a run counts %d, and Notion takes 2000", size)
		}
		joined += content
	}
	if joined != long {
		t.Error("the runs are not the text")
	}
}

// Workflows from n8n read {{ $json.property_due.start }} and a person's email.
func TestNotionGivesPropertyValuesWithDetails(t *testing.T) {
	t.Parallel()
	person := map[string]any{"id": "u1", "name": "Ayu", "person": map[string]any{"email": "ayu@x.test"}}
	date := map[string]any{"start": "2026-05-01", "end": nil, "time_zone": nil}
	fake := newFakeNotion(t, func(notionCall) (int, any, http.Header) {
		return http.StatusOK, notionTitled("p1", "Task", map[string]any{
			"Due": map[string]any{"type": "date", "date": date}, "Empty": map[string]any{"type": "date", "date": nil},
			"Owner": map[string]any{"type": "people", "people": []any{person}}, "Made": map[string]any{"type": "created_by", "created_by": person},
			"Left": map[string]any{"type": "number", "number": 3.0},
		}), nil
	})
	parameters := map[string]any{"resource": "databasePage", "operation": "get", "pageId": notionRL("id", notionDB)}
	for layout, want := range map[string]map[string]any{
		"plain":    {"property_due": "2026-05-01", "property_empty": nil, "property_owner": []any{"u1"}, "property_made": "u1", "property_left": 3.0},
		"detailed": {"property_due": date, "property_empty": nil, "property_owner": []any{"ayu@x.test"}, "property_made": "Ayu", "property_left": 3.0},
	} {
		parameters["propertyValues"] = layout
		output, _, err := runNotion(t, fake, parameters, nil)
		if err != nil {
			t.Fatal(err)
		}
		for key, value := range want {
			if got := notionJSON(output)[0][key]; !reflect.DeepEqual(got, value) {
				t.Errorf("%s: %s = %v, want %v", layout, key, got, value)
			}
		}
	}
}
