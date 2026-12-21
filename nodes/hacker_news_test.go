package nodes_test

// The Hacker News node against an in-process stand-in for the public search
// API. The stand-in answers as the API does: /search with hits, page and
// nbPages, /items/{id} with the item and its children, /users/{name} with
// the profile, and {"status","error"} on a refusal.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// hnRequest is one request the stand-in received.
type hnRequest struct {
	Path  string
	Query url.Values
}

type hnStub struct {
	*httptest.Server
	mu       sync.Mutex
	requests []hnRequest
}

// newHNStub answers each request with what answer returns; nil answers with
// hnAnswer.
func newHNStub(t *testing.T, answer func(request hnRequest) (int, string)) *hnStub {
	t.Helper()
	if answer == nil {
		answer = hnAnswer
	}
	stub := &hnStub{}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		seen := hnRequest{Path: r.URL.Path, Query: r.URL.Query()}
		stub.mu.Lock()
		stub.requests = append(stub.requests, seen)
		stub.mu.Unlock()
		status, body := answer(seen)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(stub.Close)
	return stub
}

// hnAnswer is the API as it answers a well-formed read: a search hands back
// as many hits as were asked for on one page, an item carries a comment
// tree, and a user is their profile.
func hnAnswer(request hnRequest) (int, string) {
	switch {
	case request.Path == "/api/v1/search":
		perPage, _ := strconv.Atoi(request.Query.Get("hitsPerPage"))
		return http.StatusOK, hnSearchPage(0, min(perPage, 5), 1)
	case strings.HasPrefix(request.Path, "/api/v1/items/"):
		id := strings.TrimPrefix(request.Path, "/api/v1/items/")
		return http.StatusOK, `{"id":` + id + `,"type":"story","title":"My YC app","author":"pg","points":104,` +
			`"children":[{"id":2,"type":"comment","text":"first","children":[]}]}`
	case strings.HasPrefix(request.Path, "/api/v1/users/"):
		name, _ := url.PathUnescape(strings.TrimPrefix(request.Path, "/api/v1/users/"))
		encoded, _ := json.Marshal(name)
		return http.StatusOK, `{"username":` + string(encoded) + `,"karma":155111,"about":"Bug fixer."}`
	}
	return http.StatusNotFound, `{"status":404,"error":"Not Found"}`
}

// hnSearchPage is one page of a search answer holding count hits, each named
// for its page and place.
func hnSearchPage(page, count, pages int) string {
	hits := make([]string, 0, count)
	for index := range count {
		hits = append(hits, fmt.Sprintf(`{"objectID":"p%d-%d","title":"hit %d on page %d"}`, page, index, index, page))
	}
	return fmt.Sprintf(`{"hits":[%s],"page":%d,"nbPages":%d,"hitsPerPage":%d}`, strings.Join(hits, ","), page, pages, count)
}

func (stub *hnStub) received() []hnRequest {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]hnRequest(nil), stub.requests...)
}

// policy grants the stand-in alone, never allow_private_networks.
func (stub *hnStub) policy(t *testing.T) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks {
		t.Fatal("the default policy allows private networks, which would make these tests prove nothing")
	}
	policy.AllowedPrivateEndpoints = []string{strings.TrimPrefix(stub.URL, "http://")}
	return policy
}

func (stub *hnStub) executor(t *testing.T) *nodes.HackerNewsExecutor {
	t.Helper()
	return nodes.NewHackerNewsExecutorAt(stub.policy(t), stub.URL+"/api/v1")
}

func (stub *hnStub) run(t *testing.T, parameters map[string]any, input workflow.NodeInput) (workflow.NodeOutput, error) {
	t.Helper()
	return stub.executor(t).Execute(context.Background(), hnIR(parameters), input, engine.Request{})
}

func hnIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "hn", Name: "Hacker News", Type: nodes.HackerNewsNodeType, TypeVersion: workflow.V(1), Parameters: parameters,
	}
}

// The search template's shape: a keyword, two tags and a limit. The keyword
// is the query, the tags are one OR group, the limit is the page size, and
// each hit is one item.
func TestHackerNewsSearchSendsKeywordTagsAndLimit(t *testing.T) {
	t.Parallel()
	stub := newHNStub(t, nil)

	output, err := stub.run(t, map[string]any{
		"resource": "all", "limit": float64(3),
		"additionalFields": map[string]any{"keyword": " rust compiler ", "tags": []any{"story", "show_hn"}},
	}, oneItem())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 1 {
		t.Fatalf("the stand-in received %d requests, want 1", len(requests))
	}
	got := requests[0]
	if got.Path != "/api/v1/search" {
		t.Errorf("path = %q, want /api/v1/search", got.Path)
	}
	want := url.Values{"query": {"rust compiler"}, "tags": {"(story,show_hn)"}, "hitsPerPage": {"3"}}
	if got.Query.Encode() != want.Encode() {
		t.Errorf("query = %s, want %s", got.Query.Encode(), want.Encode())
	}
	if len(output) != 1 || len(output[0]) != 3 {
		t.Fatalf("output = %#v, want three items, one per hit", output)
	}
	if output[0][0].JSON["objectID"] != "p0-0" || output[0][2].JSON["objectID"] != "p0-2" {
		t.Errorf("items = %#v, want the hits in order", output[0])
	}
}

// Without a limit the search asks for n8n's default of 100, and one larger
// than the API's ceiling asks for the ceiling. A search that sets nothing
// sends no query and no tags. An answer longer than the limit is cut to it.
func TestHackerNewsSearchLimitDefaultsAndCeiling(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters map[string]any
		perPage    string
	}{
		{"default", map[string]any{"resource": "all"}, "100"},
		{"text limit from an expression", map[string]any{"resource": "all", "limit": "7"}, "7"},
		{"above the ceiling", map[string]any{"resource": "all", "limit": float64(5000)}, "1000"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newHNStub(t, nil)
			if _, err := stub.run(t, test.parameters, oneItem()); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			got := stub.received()[0].Query
			if got.Get("hitsPerPage") != test.perPage || got.Has("query") || got.Has("tags") || got.Has("page") {
				t.Errorf("query = %s, want hitsPerPage=%s alone", got.Encode(), test.perPage)
			}
		})
	}

	stub := newHNStub(t, func(hnRequest) (int, string) { return http.StatusOK, hnSearchPage(0, 4, 1) })
	output, err := stub.run(t, map[string]any{"resource": "all", "limit": float64(2)}, oneItem())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(output[0]) != 2 {
		t.Errorf("an answer of 4 hits under a limit of 2 gave %d items", len(output[0]))
	}
}

// Return All reads page after page, 100 to a request, until the page the
// answer says is the last; no limit is sent and none is applied.
func TestHackerNewsSearchReturnAllPagesUntilNbPages(t *testing.T) {
	t.Parallel()
	stub := newHNStub(t, func(request hnRequest) (int, string) {
		page, _ := strconv.Atoi(request.Query.Get("page"))
		return http.StatusOK, hnSearchPage(page, 2, 3)
	})

	output, err := stub.run(t, map[string]any{
		"resource": "all", "returnAll": true, "limit": float64(1),
		"additionalFields": map[string]any{"keyword": "go"},
	}, oneItem())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 3 {
		t.Fatalf("the stand-in received %d requests, want one per page (3)", len(requests))
	}
	for index, request := range requests {
		if request.Query.Get("page") != strconv.Itoa(index) || request.Query.Get("hitsPerPage") != "100" || request.Query.Get("query") != "go" {
			t.Errorf("request %d query = %s, want page=%d hitsPerPage=100 query=go", index, request.Query.Encode(), index)
		}
	}
	if len(output[0]) != 6 {
		t.Fatalf("items = %d, want every hit of every page (6)", len(output[0]))
	}
	if output[0][0].JSON["objectID"] != "p0-0" || output[0][5].JSON["objectID"] != "p2-1" {
		t.Errorf("items = %#v, want the pages in order", output[0])
	}
}

// An answer that keeps promising more pages is read no further than the
// cap, and an empty page ends the reading whatever nbPages says.
func TestHackerNewsSearchReturnAllStopsAtTheCapAndAtAnEmptyPage(t *testing.T) {
	t.Parallel()
	endless := newHNStub(t, func(request hnRequest) (int, string) {
		page, _ := strconv.Atoi(request.Query.Get("page"))
		return http.StatusOK, hnSearchPage(page, 1, 100000)
	})
	output, err := endless.run(t, map[string]any{"resource": "all", "returnAll": "true"}, oneItem())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := len(endless.received()); got != nodes.HackerNewsMaxPages || len(output[0]) != nodes.HackerNewsMaxPages {
		t.Errorf("requests = %d, items = %d, want the cap of %d pages", got, len(output[0]), nodes.HackerNewsMaxPages)
	}

	hollow := newHNStub(t, func(request hnRequest) (int, string) {
		if request.Query.Get("page") == "0" {
			return http.StatusOK, hnSearchPage(0, 2, 9)
		}
		return http.StatusOK, hnSearchPage(1, 0, 9)
	})
	output, err = hollow.run(t, map[string]any{"resource": "all", "returnAll": true}, oneItem())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := len(hollow.received()); got != 2 || len(output[0]) != 2 {
		t.Errorf("requests = %d, items = %d, want the reading to stop at the empty second page", got, len(output[0]))
	}
}

// A search the API cannot read is refused before a request leaves: an
// unknown tag, a limit below one or not whole, and a keyword that an
// expression made a list.
func TestHackerNewsSearchRefusesWhatTheAPICannotRead(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"resource": "all", "additionalFields": map[string]any{"tags": []any{"story", "job"}}}, `the tag "job" is not one the search reads`},
		{map[string]any{"resource": "all", "limit": float64(0)}, "the limit 0 is not a whole number from 1"},
		{map[string]any{"resource": "all", "limit": float64(2.5)}, "the limit 2.5 is not a whole number from 1"},
		{map[string]any{"resource": "all", "limit": "many"}, `the limit "many" is not a number`},
		{map[string]any{"resource": "all", "additionalFields": map[string]any{"keyword": []any{"a", "b"}}}, "the keyword is not a single value"},
		{map[string]any{"resource": "all", "returnAll": "sometimes"}, "returnAll is sometimes, not true or false"},
	} {
		stub := newHNStub(t, nil)
		_, err := stub.run(t, test.parameters, oneItem())
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Execute(%v) error = %v, want one saying %q", test.parameters, err, test.want)
		}
		if got := len(stub.received()); got != 0 {
			t.Errorf("Execute(%v) sent %d requests, want none", test.parameters, got)
		}
	}
}

// Tags written as the comma-separated text an expression produces read as
// the same group, with repeats and blanks left out.
func TestHackerNewsSearchReadsTagsFromText(t *testing.T) {
	t.Parallel()
	stub := newHNStub(t, nil)
	if _, err := stub.run(t, map[string]any{
		"resource": "all", "additionalFields": map[string]any{"tags": "front_page, ask_hn,,front_page"},
	}, oneItem()); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := stub.received()[0].Query.Get("tags"); got != "(front_page,ask_hn)" {
		t.Errorf("tags = %q, want (front_page,ask_hn)", got)
	}
}

// An article read without Include Comments leaves the comment tree out, as
// n8n does; with it the tree stays. A node that names neither resource nor
// operation reads an article, n8n's default.
func TestHackerNewsArticleIncludesCommentsOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters map[string]any
		children   bool
	}{
		{"n8n defaults", map[string]any{"articleId": "8863"}, false},
		{"comments off", map[string]any{"resource": "article", "operation": "get", "articleId": "8863",
			"additionalFields": map[string]any{"includeComments": false}}, false},
		{"comments on", map[string]any{"resource": "article", "articleId": float64(8863),
			"additionalFields": map[string]any{"includeComments": true}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newHNStub(t, nil)
			output, err := stub.run(t, test.parameters, oneItem())
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if requests := stub.received(); len(requests) != 1 || requests[0].Path != "/api/v1/items/8863" || len(requests[0].Query) != 0 {
				t.Fatalf("requests = %#v, want one read of /api/v1/items/8863", requests)
			}
			if len(output[0]) != 1 {
				t.Fatalf("items = %d, want 1", len(output[0]))
			}
			item := output[0][0].JSON
			if item["title"] != "My YC app" {
				t.Errorf("item = %#v, want the article", item)
			}
			if _, has := item["children"]; has != test.children {
				t.Errorf("children present = %v, want %v", has, test.children)
			}
		})
	}
}

// A user read asks for the profile by name and emits it as one item; a name
// is escaped into the path rather than allowed to change it.
func TestHackerNewsUserGet(t *testing.T) {
	t.Parallel()
	stub := newHNStub(t, nil)
	output, err := stub.run(t, map[string]any{"resource": "user", "operation": "get", "username": " pg "}, oneItem())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if requests := stub.received(); len(requests) != 1 || requests[0].Path != "/api/v1/users/pg" {
		t.Fatalf("requests = %#v, want one read of /api/v1/users/pg", requests)
	}
	if len(output[0]) != 1 || output[0][0].JSON["username"] != "pg" || output[0][0].JSON["karma"] != float64(155111) {
		t.Errorf("output = %#v, want pg's profile", output)
	}

	escaped := newHNStub(t, nil)
	output, err = escaped.run(t, map[string]any{"resource": "user", "username": "../items/1"}, oneItem())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if output[0][0].JSON["username"] != "../items/1" {
		t.Errorf("output = %#v, want the name read as one user's", output[0][0].JSON)
	}
}

// Each input item resolves its own ID, and each answer is paired back to the
// item it came from.
func TestHackerNewsResolvesExpressionsPerItem(t *testing.T) {
	t.Parallel()
	stub := newHNStub(t, nil)
	input := workflow.NodeInput{"main": {
		{JSON: map[string]any{"id": "101"}},
		{JSON: map[string]any{"id": float64(202)}},
	}}
	output, err := stub.run(t, map[string]any{
		"articleId": map[string]any{"mode": "expression", "value": "{{ $json.id }}"},
	}, input)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 2 || requests[0].Path != "/api/v1/items/101" || requests[1].Path != "/api/v1/items/202" {
		t.Fatalf("requests = %#v, want one read per item's ID", requests)
	}
	if output[0][0].JSON["id"] != float64(101) || output[0][1].JSON["id"] != float64(202) {
		t.Errorf("output = %#v, want each item's article in its place", output[0])
	}
}

// An ID or name an item left empty, or an ID that is not a number, fails the
// item before any request.
func TestHackerNewsRefusesAMissingIDOrNameWithoutCallingTheAPI(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"resource": "article"}, "the article ID is empty"},
		{map[string]any{"articleId": map[string]any{"mode": "expression", "value": "{{ $json.missing }}"}}, "the article ID is empty"},
		{map[string]any{"articleId": "8863/../../users/pg"}, `the article ID "8863/../../users/pg" is not a number`},
		{map[string]any{"resource": "user", "username": "  "}, "the username is empty"},
		{map[string]any{"resource": "user", "username": ".."}, `".." is not a username`},
		{map[string]any{"resource": "job"}, `the resource "job" is not one this node reads`},
		{map[string]any{"resource": "user", "operation": "getAll"}, `the operation "getAll" is not one resource user runs`},
	} {
		stub := newHNStub(t, nil)
		_, err := stub.run(t, test.parameters, oneItem())
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Execute(%v) error = %v, want one saying %q", test.parameters, err, test.want)
		}
		if got := len(stub.received()); got != 0 {
			t.Errorf("Execute(%v) sent %d requests, want none", test.parameters, got)
		}
	}
}

// A refusal names the status, the read and the API's own words: a missing
// item, an answer that is not JSON, and a server failure.
func TestHackerNewsNamesARefusedOrUnreadableAnswer(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters map[string]any
		status     int
		body       string
		want       []string
	}{
		{"missing item", map[string]any{"articleId": "1"}, http.StatusNotFound, `{"status":404,"error":"Not Found"}`,
			[]string{`node "Hacker News"`, "answered 404 to a read of item 1: Not Found", "check that it exists"}},
		{"missing user", map[string]any{"resource": "user", "username": "nobody"}, http.StatusNotFound, `{"status":404,"error":"Not Found"}`,
			[]string{"answered 404 to a read of user nobody: Not Found"}},
		{"not JSON", map[string]any{"resource": "all"}, http.StatusOK, `<html>maintenance</html>`,
			[]string{"answered 200 to a read of a search with something other than a JSON object"}},
		{"server failure", map[string]any{"resource": "all"}, http.StatusServiceUnavailable, `upstream unavailable`,
			[]string{"answered 503 to a read of a search: upstream unavailable", "try again later"}},
		{"rate limited", map[string]any{"articleId": "1"}, http.StatusTooManyRequests, `{"message":"Too many requests"}`,
			[]string{"answered 429 to a read of item 1: Too many requests"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stub := newHNStub(t, func(hnRequest) (int, string) { return test.status, test.body })
			_, err := stub.run(t, test.parameters, oneItem())
			if err == nil {
				t.Fatal("Execute() error = nil, want the refusal named")
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to say %q", err, want)
				}
			}
		})
	}
}

// The API's address must pass the egress policy like any other: without the
// stand-in on the allow list, nothing is sent.
func TestHackerNewsHoldsToThePolicy(t *testing.T) {
	t.Parallel()
	stub := newHNStub(t, nil)
	executor := nodes.NewHackerNewsExecutorAt(safehttp.DefaultPolicy(), stub.URL+"/api/v1")
	if _, err := executor.Execute(context.Background(), hnIR(map[string]any{"articleId": "1"}), oneItem(), engine.Request{}); err == nil {
		t.Error("Execute() error = nil, want the private address refused by the policy")
	}
	if got := len(stub.received()); got != 0 {
		t.Errorf("the stand-in received %d requests, want none", got)
	}
}

func TestHackerNewsValidatesItsSelectorsAndRequiredFields(t *testing.T) {
	t.Parallel()
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := catalog.Lookup(nodes.HackerNewsNodeType, workflow.V(1))
	if !found || definition.Validate == nil {
		t.Fatal("the Hacker News node is not registered with a validator")
	}
	if len(definition.RequiredCredentials) != 0 || len(definition.CredentialTypes) != 0 {
		t.Errorf("credentials = %v / %v, want none: the API is public", definition.RequiredCredentials, definition.CredentialTypes)
	}
	for _, parameters := range []map[string]any{
		{"articleId": "8863"},
		{"articleId": float64(8863)},
		{"resource": "all"},
		{"resource": "all", "operation": "getAll", "limit": float64(5)},
		{"resource": "user", "username": "pg"},
		// An expression is judged per item when the node runs.
		{"articleId": "={{ $json.id }}"},
		{"articleId": map[string]any{"mode": "expression", "value": "{{ $json.id }}"}},
		{"resource": "{{ $json.what }}"},
		{"resource": "user", "username": "{{ $json.name }}"},
	} {
		if err := definition.Validate(workflow.Node{Parameters: parameters}); err != nil {
			t.Errorf("Validate(%v) = %v, want it accepted", parameters, err)
		}
	}
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{}, "articleId is required"},
		{map[string]any{"resource": "article", "articleId": "  "}, "articleId is required"},
		{map[string]any{"articleId": "abc"}, `the article ID "abc" is not a number`},
		{map[string]any{"resource": "user"}, "username is required"},
		{map[string]any{"resource": "user", "username": ""}, "username is required"},
		{map[string]any{"resource": "job"}, `no resource "job"; it reads all (a search), article or user`},
		{map[string]any{"resource": "all", "operation": "get"}, `runs getAll on resource all, not "get"`},
		{map[string]any{"resource": "article", "operation": "getAll", "articleId": "1"}, `runs get on resource article, not "getAll"`},
	} {
		err := definition.Validate(workflow.Node{Parameters: test.parameters})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("Validate(%v) = %v, want one saying %q", test.parameters, err, test.want)
		}
	}
}

// Both template shapes, imported from n8n and run through the engine: a
// search with a limit and fields feeding an article read by expression. No
// issue blocks activation, and the run reads what n8n would have.
func TestAnImportedHackerNewsWorkflowRuns(t *testing.T) {
	t.Parallel()
	const imported = `{
	  "name": "Hacker News digest",
	  "nodes": [
	    {"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Search","type":"n8n-nodes-base.hackerNews","typeVersion":1,"position":[200,0],
	     "parameters":{"resource":"all","limit":2,"additionalFields":{"keyword":"sqlite","tags":["story"]}}},
	    {"id":"c","name":"Article","type":"n8n-nodes-base.hackerNews","typeVersion":1,"position":[400,0],
	     "parameters":{"articleId":"={{ $json.objectID.split('-')[1] }}","additionalFields":{"includeComments":true}}}
	  ],
	  "connections": {
	    "Start": {"main": [[{"node":"Search","type":"main","index":0}]]},
	    "Search": {"main": [[{"node":"Article","type":"main","index":0}]]}
	  }
	}`
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	result, err := n8n.Import([]byte(imported), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue on %q (%s): %s", issue.NodeName, issue.Field, issue.Reason)
		}
	}
	document := result.Document
	document.ID = "wf_hn"
	ids := map[string]string{}
	for _, candidate := range document.Nodes {
		ids[candidate.Name] = candidate.ID
		if (candidate.Name == "Search" || candidate.Name == "Article") && candidate.Type != nodes.HackerNewsNodeType {
			t.Fatalf("%s imported as %q", candidate.Name, candidate.Type)
		}
	}
	ir, err := workflow.Compile(document, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	stub := newHNStub(t, nil)
	policy := stub.policy(t)
	composed := engine.NewRegistry()
	if err := nodes.RegisterExecutors(composed, policy, sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executors := engine.NewRegistry()
	for _, id := range composed.Registered() {
		executor, _ := composed.Lookup(id)
		if id == nodes.HackerNewsExecutorID {
			executor = nodes.NewHackerNewsExecutorAt(policy, stub.URL+"/api/v1")
		}
		if err := executors.Register(id, executor); err != nil {
			t.Fatalf("Register(%s) error = %v", id, err)
		}
	}
	run, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{Input: workflow.Item{JSON: map[string]any{}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	requests := stub.received()
	if len(requests) != 3 {
		t.Fatalf("requests = %#v, want one search and one article read per hit", requests)
	}
	if search := requests[0].Query; requests[0].Path != "/api/v1/search" ||
		search.Get("query") != "sqlite" || search.Get("tags") != "(story)" || search.Get("hitsPerPage") != "2" {
		t.Errorf("search request = %#v, want query=sqlite tags=(story) hitsPerPage=2", requests[0])
	}
	if requests[1].Path != "/api/v1/items/0" || requests[2].Path != "/api/v1/items/1" {
		t.Errorf("article requests = %s, %s, want the IDs each hit's expression picked", requests[1].Path, requests[2].Path)
	}
	for _, nodeRun := range run.NodeRuns {
		if nodeRun.NodeID != ids["Article"] {
			continue
		}
		if len(nodeRun.Output) == 0 || len(nodeRun.Output[0]) != 2 {
			t.Fatalf("the Article node's run = %#v, want two items", nodeRun)
		}
		if _, has := nodeRun.Output[0][0].JSON["children"]; !has {
			t.Errorf("article = %#v, want its comments kept", nodeRun.Output[0][0].JSON)
		}
	}
}
