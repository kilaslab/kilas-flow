package nodes_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// Every operation sends the method, route, query and body GitHub documents
// for it, signs with the token header and the pinned API version, and gives
// GitHub's answer back as items.
func TestGitHubOperationsSendWhatGitHubExpects(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		parameters map[string]any
		method     string
		path       string
		query      map[string]string
		body       map[string]any
		items      int
	}{
		{
			name: "issue create",
			parameters: map[string]any{
				"resource": "issue", "operation": "create", "title": "Broken build", "body": "It fails on main.",
				"labels": []any{"bug", map[string]any{"label": "ci"}, ""}, "assignees": []any{"octo"},
			},
			method: "POST", path: "/repos/octo/hello/issues",
			body: map[string]any{"title": "Broken build", "body": "It fails on main.", "labels": []any{"bug", "ci"}, "assignees": []any{"octo"}},
		},
		{
			name:       "issue create with the defaults n8n leaves out",
			parameters: map[string]any{"title": "Only a title"},
			method:     "POST", path: "/repos/octo/hello/issues", body: map[string]any{"title": "Only a title"},
		},
		{
			name:       "issue comment",
			parameters: map[string]any{"resource": "issue", "operation": "createComment", "issueNumber": 12.0, "body": "Thanks!"},
			method:     "POST", path: "/repos/octo/hello/issues/12/comments", body: map[string]any{"body": "Thanks!"},
		},
		{
			name: "issue edit",
			parameters: map[string]any{"resource": "issue", "operation": "edit", "issueNumber": "12", "editFields": map[string]any{
				"title": "Renamed", "state": "closed", "state_reason": "not_planned", "labels": []any{"wontfix"}, "assignees": []any{}, "milestone": 3.0,
			}},
			method: "PATCH", path: "/repos/octo/hello/issues/12",
			body: map[string]any{"title": "Renamed", "state": "closed", "state_reason": "not_planned", "labels": []any{"wontfix"}, "assignees": []any{}, "milestone": 3.0},
		},
		{
			name:       "issue edit with nothing to change",
			parameters: map[string]any{"resource": "issue", "operation": "edit", "issueNumber": 4.0, "editFields": map[string]any{}},
			method:     "PATCH", path: "/repos/octo/hello/issues/4", body: map[string]any{},
		},
		{
			name:       "issue get",
			parameters: map[string]any{"resource": "issue", "operation": "get", "issueNumber": 7.0},
			method:     "GET", path: "/repos/octo/hello/issues/7",
		},
		{
			name:       "issue lock",
			parameters: map[string]any{"resource": "issue", "operation": "lock", "issueNumber": 7.0, "lockReason": "too heated"},
			method:     "PUT", path: "/repos/octo/hello/issues/7/lock", body: map[string]any{"lock_reason": "too heated"},
		},
		{
			name:       "issue lock at n8n's default reason",
			parameters: map[string]any{"resource": "issue", "operation": "lock", "issueNumber": 7.0},
			method:     "PUT", path: "/repos/octo/hello/issues/7/lock", body: map[string]any{"lock_reason": "resolved"},
		},
		{
			name:       "repository get",
			parameters: map[string]any{"resource": "repository", "operation": "get"},
			method:     "GET", path: "/repos/octo/hello",
		},
		{
			name:       "repository license",
			parameters: map[string]any{"resource": "repository", "operation": "getLicense"},
			method:     "GET", path: "/repos/octo/hello/license",
		},
		{
			name:       "repository profile",
			parameters: map[string]any{"resource": "repository", "operation": "getProfile"},
			method:     "GET", path: "/repos/octo/hello/community/profile",
		},
		{
			name:       "repository popular paths",
			parameters: map[string]any{"resource": "repository", "operation": "listPopularPaths"},
			method:     "GET", path: "/repos/octo/hello/traffic/popular/paths", items: 2,
		},
		{
			name:       "repository referrers",
			parameters: map[string]any{"resource": "repository", "operation": "listReferrers"},
			method:     "GET", path: "/repos/octo/hello/traffic/popular/referrers", items: 2,
		},
		{
			name: "repository issues with filters",
			parameters: map[string]any{"resource": "repository", "operation": "getIssues", "limit": 3.0, "getRepositoryIssuesFilters": map[string]any{
				"assignee": "octo", "labels": "bug,ci", "state": "all", "sort": "updated", "direction": "asc", "since": "2026-01-01T00:00:00Z", "creator": "",
			}},
			method: "GET", path: "/repos/octo/hello/issues",
			query: map[string]string{"assignee": "octo", "labels": "bug,ci", "state": "all", "sort": "updated", "direction": "asc", "since": "2026-01-01T00:00:00Z", "per_page": "3"},
			items: 3,
		},
		{
			name:       "repository issues at n8n's defaults",
			parameters: map[string]any{"resource": "repository"},
			method:     "GET", path: "/repos/octo/hello/issues", query: map[string]string{"per_page": "50"}, items: 50,
		},
		{
			name: "repository pull requests",
			parameters: map[string]any{"resource": "repository", "operation": "getPullRequests", "limit": 2.0,
				"getRepositoryPullRequestsFilters": map[string]any{"state": "closed", "base": "main"}},
			method: "GET", path: "/repos/octo/hello/pulls", query: map[string]string{"state": "closed", "base": "main", "per_page": "2"}, items: 2,
		},
		{
			name: "release create",
			parameters: map[string]any{"resource": "release", "operation": "create", "releaseTag": "v1.2.0", "additionalFields": map[string]any{
				"name": "One two", "body": "Notes", "draft": true, "prerelease": false, "target_commitish": "main",
			}},
			method: "POST", path: "/repos/octo/hello/releases",
			body: map[string]any{"tag_name": "v1.2.0", "name": "One two", "body": "Notes", "draft": true, "prerelease": false, "target_commitish": "main"},
		},
		{
			name:       "release delete",
			parameters: map[string]any{"resource": "release", "operation": "delete", "release_id": "991"},
			method:     "DELETE", path: "/repos/octo/hello/releases/991",
		},
		{
			name:       "release get",
			parameters: map[string]any{"resource": "release", "operation": "get", "release_id": 991.0},
			method:     "GET", path: "/repos/octo/hello/releases/991",
		},
		{
			name:       "release get many",
			parameters: map[string]any{"resource": "release", "operation": "getAll", "returnAll": true},
			method:     "GET", path: "/repos/octo/hello/releases", query: map[string]string{"per_page": "100"}, items: 40,
		},
		{
			name: "release update",
			parameters: map[string]any{"resource": "release", "operation": "update", "release_id": "991", "additionalFields": map[string]any{
				"tag_name": "v1.2.1", "draft": false, "name": "",
			}},
			method: "PATCH", path: "/repos/octo/hello/releases/991", body: map[string]any{"tag_name": "v1.2.1", "draft": false},
		},
		{
			name:       "review create approving",
			parameters: map[string]any{"resource": "review", "operation": "create", "pullRequestNumber": 5.0, "additionalFields": map[string]any{"commit_id": "abc123"}},
			method:     "POST", path: "/repos/octo/hello/pulls/5/reviews", body: map[string]any{"event": "APPROVE", "commit_id": "abc123"},
		},
		{
			name:       "review create requesting changes",
			parameters: map[string]any{"resource": "review", "operation": "create", "pullRequestNumber": 5.0, "event": "requestChanges", "body": "Please rename it."},
			method:     "POST", path: "/repos/octo/hello/pulls/5/reviews", body: map[string]any{"event": "REQUEST_CHANGES", "body": "Please rename it."},
		},
		{
			name:       "review create pending sends no event",
			parameters: map[string]any{"resource": "review", "operation": "create", "pullRequestNumber": 5.0, "event": "pending", "body": "Draft notes"},
			method:     "POST", path: "/repos/octo/hello/pulls/5/reviews", body: map[string]any{"body": "Draft notes"},
		},
		{
			name:       "review get",
			parameters: map[string]any{"resource": "review", "operation": "get", "pullRequestNumber": 5.0, "reviewId": "80"},
			method:     "GET", path: "/repos/octo/hello/pulls/5/reviews/80",
		},
		{
			name:       "review get many",
			parameters: map[string]any{"resource": "review", "operation": "getAll", "pullRequestNumber": 5.0, "limit": 4.0},
			method:     "GET", path: "/repos/octo/hello/pulls/5/reviews", query: map[string]string{"per_page": "4"}, items: 4,
		},
		{
			name:       "review update",
			parameters: map[string]any{"resource": "review", "operation": "update", "pullRequestNumber": 5.0, "reviewId": 80.0, "body": "Updated"},
			method:     "PUT", path: "/repos/octo/hello/pulls/5/reviews/80", body: map[string]any{"body": "Updated"},
		},
		{
			name:       "user repositories",
			parameters: map[string]any{"resource": "user", "owner": map[string]any{"__rl": true, "mode": "name", "value": "octo"}, "limit": 10.0},
			method:     "GET", path: "/users/octo/repos", query: map[string]string{"per_page": "10"}, items: 10,
		},
		{
			name: "user invite",
			parameters: map[string]any{"resource": "user", "operation": "invite", "organization": "acme", "email": "new@example.com",
				"owner": nil, "repository": nil},
			method: "POST", path: "/orgs/acme/invitations", body: map[string]any{"email": "new@example.com"},
		},
		{
			name:       "organization repositories",
			parameters: map[string]any{"resource": "organization", "owner": map[string]any{"__rl": true, "mode": "url", "value": "https://github.com/acme"}, "returnAll": true},
			method:     "GET", path: "/orgs/acme/repos", query: map[string]string{"per_page": "100"}, items: 40,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeGitHub(t, "")
			for _, route := range []string{"repos/octo/hello/issues", "repos/octo/hello/pulls", "repos/octo/hello/releases",
				"repos/octo/hello/pulls/5/reviews", "users/octo/repos", "orgs/acme/repos"} {
				fake.lists[route] = 40
			}
			fake.lists["repos/octo/hello/issues"] = 120
			parameters := test.parameters
			if parameters["resource"] != "user" && parameters["resource"] != "organization" {
				parameters = ghRepo(parameters)
			}
			items, err := runGitHub(t, fake, parameters)
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			calls := fake.received()
			if len(calls) != 1 {
				t.Fatalf("GitHub received %d calls, want 1: %+v", len(calls), calls)
			}
			call := calls[0]
			if call.Method != test.method || call.Path != test.path {
				t.Errorf("called %s %s, want %s %s", call.Method, call.Path, test.method, test.path)
			}
			if call.Auth != "token "+ghToken || call.APIVersion != "2022-11-28" || call.Accept != "application/vnd.github+json" {
				t.Errorf("auth %q, version %q, accept %q", call.Auth, call.APIVersion, call.Accept)
			}
			query := map[string]string{}
			for key := range call.Query {
				query[key] = call.Query.Get(key)
			}
			if test.query == nil {
				test.query = map[string]string{}
			}
			if !reflect.DeepEqual(query, test.query) {
				t.Errorf("query = %v, want %v", query, test.query)
			}
			if !reflect.DeepEqual(call.Body, test.body) {
				t.Errorf("body = %#v\nwant %#v", call.Body, test.body)
			}
			want := test.items
			if want == 0 {
				want = 1
			}
			if len(items) != want {
				t.Errorf("%d items out, want %d", len(items), want)
			}
		})
	}
}

// A lock and a release delete are answered 204 with nothing; the node says
// they succeeded, as n8n's does for a delete.
func TestGitHubReportsAnEmptyAnswerAsSuccess(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	for _, parameters := range []map[string]any{
		{"resource": "issue", "operation": "lock", "issueNumber": 1.0},
		{"resource": "release", "operation": "delete", "release_id": "3"},
	} {
		items, err := runGitHub(t, fake, ghRepo(parameters))
		if err != nil {
			t.Fatalf("%v: %v", parameters, err)
		}
		if len(items) != 1 || !reflect.DeepEqual(items[0].JSON, map[string]any{"success": true}) {
			t.Errorf("%v: output = %#v", parameters, items)
		}
	}
}

// Expressions resolve per item, in the locators too, and every output item is
// paired to the item that made it.
func TestGitHubResolvesExpressionsPerItem(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	items, err := runGitHub(t, fake, map[string]any{
		"resource": "issue", "operation": "create",
		"owner":      map[string]any{"__rl": true, "mode": "name", "value": ghExpr("{{ $json.owner }}")},
		"repository": map[string]any{"__rl": true, "mode": "url", "value": "={{ $json.link }}"},
		"title":      ghExpr("Report from {{ $json.name }}"),
		"labels":     []any{ghExpr("{{ $json.tags }}")},
	}, func(run *ghRun) {
		run.input = workflow.NodeInput{"main": {
			{JSON: map[string]any{"owner": "octo", "link": "https://github.com/octo/hello", "name": "Ada", "tags": []any{"a", "b"}}, Paired: &workflow.PairedItem{SourceNodeID: "src", RunIndex: 0}},
			{JSON: map[string]any{"owner": "octo", "link": "https://github.com/octo/hello.git", "name": "Bea", "tags": "c"}, Paired: &workflow.PairedItem{SourceNodeID: "src", RunIndex: 1}},
		}}
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if len(calls) != 2 {
		t.Fatalf("%d calls, want one per item", len(calls))
	}
	for index, want := range []map[string]any{
		{"title": "Report from Ada", "labels": []any{"a", "b"}},
		{"title": "Report from Bea", "labels": []any{"c"}},
	} {
		if calls[index].Path != "/repos/octo/hello/issues" || !reflect.DeepEqual(calls[index].Body, want) {
			t.Errorf("call %d = %s %#v, want %#v", index, calls[index].Path, calls[index].Body, want)
		}
	}
	if len(items) != 2 || items[1].Paired == nil || items[1].Paired.RunIndex != 1 {
		t.Errorf("output = %#v, want two items paired to their inputs", items)
	}
}

// The owner and repository are a name, a link on GitHub in any of the forms a
// browser shows, or bare text as an older document holds them. What could
// turn into another route is refused before any request.
func TestGitHubReadsOwnerAndRepositoryInEveryForm(t *testing.T) {
	t.Parallel()
	locator := func(mode, value string) map[string]any {
		return map[string]any{"__rl": true, "mode": mode, "value": value}
	}
	for _, test := range []struct {
		name              string
		owner, repository any
		wantPath          string
		wantErr           string
	}{
		{"by name", locator("name", "octo"), locator("name", "hello"), "/repos/octo/hello", ""},
		{"from n8n's list", locator("list", "octo"), locator("list", "hello"), "/repos/octo/hello", ""},
		{"bare text", "octo", " hello ", "/repos/octo/hello", ""},
		{"owner link", locator("url", "https://github.com/octo"), locator("url", "https://github.com/octo/hello"), "/repos/octo/hello", ""},
		{"links with .git and a trailing slash", locator("url", "https://github.com/octo/"), locator("url", "https://github.com/octo/hello.git"), "/repos/octo/hello", ""},
		{"a deep link", locator("url", "https://github.com/octo/hello/tree/main/docs"), locator("url", "https://github.com/octo/hello/blob/main/README.md?plain=1#L3"), "/repos/octo/hello", ""},
		{"an Enterprise link", locator("url", "https://git.example.test/octo"), locator("url", "https://git.example.test/octo/hello"), "/repos/octo/hello", ""},
		{"a link pasted into name mode", locator("name", "https://github.com/octo"), locator("name", "https://github.com/octo/hello"), "/repos/octo/hello", ""},
		{"owner/repo as the repository", locator("name", "octo"), locator("name", "octo/hello"), "", "holds a slash"},
		{"a link with no repository", locator("name", "octo"), locator("url", "https://github.com/octo"), "", "names no repository"},
		{"not a link", locator("url", "github.com/octo"), locator("name", "hello"), "", "not a link to GitHub"},
		{"a path climbing out", locator("name", ".."), locator("name", "hello"), "", "not a GitHub name"},
		{"a query in the name", locator("name", "octo"), locator("name", "hello?x=1"), "", "not a GitHub name"},
		{"no owner", locator("name", ""), locator("name", "hello"), "", "owner is not set"},
		{"no repository", locator("name", "octo"), nil, "", "repository is not set"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeGitHub(t, "")
			_, err := runGitHub(t, fake, map[string]any{"resource": "repository", "operation": "get", "owner": test.owner, "repository": test.repository})
			calls := fake.received()
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("error = %v, want one naming %q", err, test.wantErr)
				}
				if len(calls) != 0 {
					t.Errorf("GitHub was called: %+v", calls)
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if len(calls) != 1 || calls[0].Path != test.wantPath {
				t.Errorf("calls = %+v, want one to %s", calls, test.wantPath)
			}
		})
	}
}

// Return All follows GitHub's Link header to the last page, a hundred to a
// request; a limit asks for no more than it needs, across pages when it is
// above a hundred.
func TestGitHubPagesThroughListingsByTheLinkHeader(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name      string
		listing   map[string]any
		total     int
		wantItems int
		wantPages []string // page parameter of each call
		wantSize  string
	}{
		{"return all", map[string]any{"returnAll": true}, 250, 250, []string{"", "2", "3"}, "100"},
		{"a limit within a page", map[string]any{"limit": 5.0}, 250, 5, []string{""}, "5"},
		{"a limit across pages", map[string]any{"limit": 150.0}, 250, 150, []string{"", "2"}, "100"},
		{"a limit above what there is", map[string]any{"limit": 80.0}, 30, 30, []string{""}, "80"},
		{"an empty listing", map[string]any{"returnAll": true}, 0, 0, []string{""}, "100"},
		{"return all written as text", map[string]any{"returnAll": "true"}, 120, 120, []string{"", "2"}, "100"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeGitHub(t, "")
			fake.lists["repos/octo/hello/issues"] = test.total
			parameters := ghRepo(map[string]any{"resource": "repository", "operation": "getIssues"})
			for key, value := range test.listing {
				parameters[key] = value
			}
			items, err := runGitHub(t, fake, parameters)
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if len(items) != test.wantItems {
				t.Errorf("%d items, want %d", len(items), test.wantItems)
			}
			for index, item := range items {
				if item.JSON["id"] != float64(index+1) {
					t.Fatalf("item %d = %v: pages were skipped or repeated", index, item.JSON)
				}
			}
			calls := fake.received()
			pages := make([]string, 0, len(calls))
			for _, call := range calls {
				pages = append(pages, call.Query.Get("page"))
				if call.Query.Get("per_page") != test.wantSize || call.Auth != "token "+ghToken {
					t.Errorf("call %v per_page %q auth %q", call.Query, call.Query.Get("per_page"), call.Auth)
				}
			}
			if !reflect.DeepEqual(pages, test.wantPages) {
				t.Errorf("pages requested = %q, want %q", pages, test.wantPages)
			}
		})
	}
}

// A listing that keeps linking a next page stops at the cap with an error
// that says how to narrow it, rather than running on or quietly truncating.
func TestGitHubStopsAListingAtThePageCap(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.lists["repos/octo/hello/issues"] = 1 << 30
	_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "repository", "operation": "getIssues", "returnAll": true}))
	if err == nil || !strings.Contains(err.Error(), "more than 10000 results") {
		t.Fatalf("error = %v, want the cap named", err)
	}
	if calls := len(fake.received()); calls != 100 {
		t.Errorf("%d requests, want the cap of 100", calls)
	}
}

// The token goes only to the credential's server: a next-page link to
// another host is refused before anything is sent there, and a credential
// whose own domains leave the server out is refused before any request.
func TestGitHubSendsTheTokenOnlyToTheCredentialsServer(t *testing.T) {
	t.Parallel()
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "[]")
	}))
	t.Cleanup(other.Close)

	t.Run("a next page elsewhere", func(t *testing.T) {
		// The same address on another port: a credential's host scope
		// would let it through, so the node's own check is what holds.
		elsewhere.Store(0)
		fake := newFakeGitHub(t, "")
		fake.override = func(w http.ResponseWriter, r *http.Request, call ghCall) bool {
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/octo/hello/issues?page=2>; rel="next"`, other.URL))
			ghAnswer(w, http.StatusOK, []any{map[string]any{"id": 1.0}})
			return true
		}
		policy := fake.policy(t, strings.TrimPrefix(other.URL, "http://"))
		_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "repository", "operation": "getIssues", "returnAll": true}),
			func(run *ghRun) { run.policy = &policy })
		if err == nil || !strings.Contains(err.Error(), "the token was not sent there") {
			t.Fatalf("error = %v, want the foreign next page refused", err)
		}
		if elsewhere.Load() != 0 {
			t.Fatal("the other host was called")
		}
	})

	t.Run("a redirect to another host", func(t *testing.T) {
		// Another hostname, not only another port: Go keeps the
		// Authorization header on a redirect to the same hostname.
		elsewhere.Store(0)
		otherHost := strings.Replace(other.URL, "127.0.0.1", "localhost", 1)
		fake := newFakeGitHub(t, "")
		fake.override = func(w http.ResponseWriter, r *http.Request, call ghCall) bool {
			http.Redirect(w, r, otherHost+r.URL.Path, http.StatusFound)
			return true
		}
		policy := fake.policy(t, strings.TrimPrefix(otherHost, "http://"))
		_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "repository", "operation": "get"}), func(run *ghRun) { run.policy = &policy })
		if err == nil || !strings.Contains(err.Error(), "302") {
			t.Fatalf("error = %v, want the redirect reported", err)
		}
		if elsewhere.Load() != 0 {
			t.Fatal("the request followed the redirect to another host")
		}
	})

	t.Run("a credential scoped elsewhere", func(t *testing.T) {
		fake := newFakeGitHub(t, "")
		resolver := ghCredentials(fake.server())
		credential := resolver["gh"]
		credential.AllowedDomains = []string{"api.github.com"}
		resolver["gh"] = credential
		_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "repository", "operation": "get"}),
			func(run *ghRun) { run.request = engine.Request{Credentials: resolver} })
		if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
			t.Fatalf("error = %v, want the host refused", err)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("GitHub was called: %+v", calls)
		}
	})
}

// A GitHub Enterprise Server's API lives under /api/v3 on its own host; every
// route and every page link stays under it.
func TestGitHubWorksAgainstAnEnterpriseServer(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "/api/v3")
	fake.lists["repos/octo/hello/releases"] = 130
	items, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "release", "operation": "getAll", "returnAll": true}),
		func(run *ghRun) { run.request = engine.Request{Credentials: ghCredentials(fake.URL + "/api/v3/")} })
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 130 {
		t.Errorf("%d items, want 130", len(items))
	}
	for _, call := range fake.received() {
		if call.Path != "/api/v3/repos/octo/hello/releases" {
			t.Errorf("called %s", call.Path)
		}
	}
}

// GitHub's refusals become errors that say what went wrong and what to do,
// with GitHub's own message, and never the token.
func TestGitHubExplainsGitHubsRefusals(t *testing.T) {
	t.Parallel()
	reset := time.Date(2031, 5, 4, 3, 2, 1, 0, time.UTC)
	for _, test := range []struct {
		name    string
		status  int
		headers map[string]string
		message string
		want    []string
	}{
		{"bad token", 401, nil, "Bad credentials", []string{"401", "Bad credentials", "access token"}},
		{"rate limit", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10)},
			"API rate limit exceeded for user ID 1.", []string{"403", "rate limit is used up", "2031-05-04T03:02:01Z"}},
		{"rate limit as 429", 429, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(reset.Unix(), 10)},
			"API rate limit exceeded", []string{"429", "2031-05-04T03:02:01Z"}},
		{"secondary rate limit", 403, map[string]string{"Retry-After": "60"}, "You have exceeded a secondary rate limit.", []string{"secondary rate limit", "wait 60 seconds"}},
		{"missing permission", 403, map[string]string{"X-Accepted-GitHub-Permissions": "issues=write"},
			"Resource not accessible by personal access token", []string{"lacks the permission", "issues=write"}},
		{"not found", 404, nil, "Not Found", []string{"404", "private repository"}},
		{"validation", 422, nil, "Validation Failed", []string{"422", "Validation Failed"}},
		{"the token echoed back", 400, nil, "token " + ghToken + " is malformed", []string{"[redacted]"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeGitHub(t, "")
			fake.override = func(w http.ResponseWriter, r *http.Request, call ghCall) bool {
				for key, value := range test.headers {
					w.Header().Set(key, value)
				}
				ghRefuse(w, test.status, test.message)
				return true
			}
			_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "issue", "operation": "get", "issueNumber": 9.0}))
			if err == nil {
				t.Fatal("Execute() succeeded")
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to say %q", err, want)
				}
			}
			if strings.Contains(err.Error(), ghToken) || !strings.Contains(err.Error(), "issue #9 in octo/hello") {
				t.Errorf("error = %v: shows the token, or does not name what was asked", err)
			}
		})
	}
}

// A refusal that is not GitHub's JSON is shown as text, cut short.
func TestGitHubShowsANonJSONRefusalAsText(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.override = func(w http.ResponseWriter, r *http.Request, call ghCall) bool {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "<html>"+strings.Repeat("upstream down ", 100)+"</html>")
		return true
	}
	_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "repository", "operation": "get"}))
	if err == nil || !strings.Contains(err.Error(), "502") || !strings.Contains(err.Error(), "upstream down") || len(err.Error()) > 600 {
		t.Fatalf("error = %v", err)
	}
}

// Without a GitHub credential, or with one that holds no token, the node
// fails before any request and says what to attach.
func TestGitHubNeedsACredentialWithAToken(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	parameters := ghRepo(map[string]any{"resource": "repository", "operation": "get"})
	executor := nodes.NewGitHubExecutor(fake.policy(t))

	ir := ghIR(parameters)
	ir.Credentials = nil
	if _, err := executor.Execute(t.Context(), ir, oneItem(), engine.Request{Credentials: ghCredentials(fake.server())}); err == nil ||
		!strings.Contains(err.Error(), "no githubApi credential") {
		t.Errorf("without a credential: %v", err)
	}
	empty := chatCredentials{"gh": {Name: "GitHub", Type: nodes.GitHubCredentialType, Fields: map[string]string{"server": fake.server()}}}
	if _, err := executor.Execute(t.Context(), ghIR(parameters), oneItem(), engine.Request{Credentials: empty}); err == nil ||
		!strings.Contains(err.Error(), "no access token") {
		t.Errorf("without a token: %v", err)
	}
	wrong := chatCredentials{"gh": {Name: "Slack", Type: "slackApi", Fields: map[string]string{"accessToken": "x"}}}
	if _, err := executor.Execute(t.Context(), ghIR(parameters), oneItem(), engine.Request{Credentials: wrong}); err == nil ||
		!strings.Contains(err.Error(), "not githubApi") {
		t.Errorf("with a credential of another type: %v", err)
	}
	if calls := fake.received(); len(calls) != 0 {
		t.Errorf("GitHub was called: %+v", calls)
	}
}

// The server must be the API's https address; plain http is accepted only on
// this machine, where the token never crosses a network.
func TestGitHubRefusesAServerThatWouldExposeTheToken(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	for server, want := range map[string]string{
		"http://github.example.test/api/v3":      "must start with https://",
		"https://user:pw@github.example.test":    "must not carry a user name",
		"https://github.example.test/api/v3?x=1": "no query",
		"ftp://github.example.test":              "must start with https://",
	} {
		_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "repository", "operation": "get"}),
			func(run *ghRun) { run.request = engine.Request{Credentials: ghCredentials(server)} })
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", server, err, want)
		}
	}
	if calls := fake.received(); len(calls) != 0 {
		t.Errorf("GitHub was called: %+v", calls)
	}
}

// A write that GitHub answers with a 301 or 302 is not sent on, since Go
// would repeat it as a read and report a change that never happened; a 307,
// which GitHub answers a write to a renamed repository with, keeps the method
// and the body and is followed on the same server.
func TestGitHubFollowsOnlyRedirectsThatKeepAWriteAWrite(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		status  int
		follows bool
	}{{http.StatusMovedPermanently, false}, {http.StatusFound, false}, {http.StatusTemporaryRedirect, true}, {http.StatusPermanentRedirect, true}} {
		t.Run(strconv.Itoa(test.status), func(t *testing.T) {
			t.Parallel()
			fake := newFakeGitHub(t, "")
			fake.override = func(w http.ResponseWriter, r *http.Request, call ghCall) bool {
				if strings.HasPrefix(r.URL.Path, "/repos/octo/old/") {
					http.Redirect(w, r, strings.Replace(r.URL.Path, "/old/", "/hello/", 1), test.status)
					return true
				}
				return false
			}
			_, err := runGitHub(t, fake, map[string]any{
				"resource": "issue", "operation": "create", "title": "Moved", "owner": "octo", "repository": "old",
			})
			calls := fake.received()
			if test.follows {
				if err != nil {
					t.Fatalf("Execute() error = %v", err)
				}
				if len(calls) != 2 || calls[1].Method != http.MethodPost || calls[1].Path != "/repos/octo/hello/issues" ||
					!reflect.DeepEqual(calls[1].Body, map[string]any{"title": "Moved"}) || calls[1].Auth != "token "+ghToken {
					t.Errorf("calls = %+v, want the POST repeated at the new address", calls)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "not followed") || !strings.Contains(err.Error(), "/repos/octo/hello/issues") {
				t.Fatalf("error = %v, want the redirect named and not followed", err)
			}
			if len(calls) != 1 {
				t.Errorf("calls = %+v, want the write alone", calls)
			}
		})
	}
}

// What the node cannot send is refused before any request: a number that is
// not one, an empty title, a review that needs a body without one.
func TestGitHubRefusesWhatGitHubWouldNotTake(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"resource": "issue", "operation": "get", "issueNumber": "12a"}, "issueNumber must be a whole number"},
		{map[string]any{"resource": "issue", "operation": "get", "issueNumber": 0.0}, "issueNumber must be a whole number"},
		{map[string]any{"resource": "issue", "operation": "get", "issueNumber": 1.5}, "issueNumber must be a whole number"},
		{map[string]any{"resource": "issue", "operation": "create", "title": "  "}, "title is empty"},
		{map[string]any{"resource": "release", "operation": "get", "release_id": "../../x"}, "release_id must be a whole number"},
		{map[string]any{"resource": "release", "operation": "create"}, "tag is empty"},
		{map[string]any{"resource": "review", "operation": "create", "pullRequestNumber": 1.0, "event": "comment"}, "needs one"},
		{map[string]any{"resource": "review", "operation": "create", "pullRequestNumber": 1.0, "event": "merge"}, "event \"merge\""},
		{map[string]any{"resource": "review", "operation": "update", "pullRequestNumber": 1.0, "reviewId": "2"}, "body is empty"},
		{map[string]any{"resource": "issue", "operation": "edit", "issueNumber": 1.0, "editFields": map[string]any{"milestone": "next"}}, "milestone"},
		{map[string]any{"resource": "user", "operation": "invite", "organization": "acme"}, "email is empty"},
		{map[string]any{"resource": "user", "operation": "invite", "organization": "acme/../x", "email": "a@b.c"}, "not a GitHub name"},
		{map[string]any{"resource": "issue", "operation": "merge"}, "does not implement issue: merge"},
		{map[string]any{"resource": "gist"}, "does not implement gist"},
		{map[string]any{"authentication": "oAuth2"}, "authentication \"oAuth2\" is not supported"},
		{map[string]any{"resource": "repository", "operation": "getIssues", "limit": 0.0}, "limit must be"},
	} {
		fake := newFakeGitHub(t, "")
		_, err := runGitHub(t, fake, ghRepo(test.parameters))
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: error = %v, want %q", test.parameters, err, test.want)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("%v: GitHub was called: %+v", test.parameters, calls)
		}
	}
}

// The definition's own checks: the operations by resource, and what each
// cannot run without. An expression settles nothing until it runs.
func TestGitHubValidatesTheNode(t *testing.T) {
	t.Parallel()
	definition, found := aiRegistry(t).Get(nodes.GitHubNodeType, workflow.V(1))
	if !found {
		t.Fatal("the GitHub node is not registered")
	}
	owner := map[string]any{"__rl": true, "mode": "name", "value": "octo"}
	repo := map[string]any{"__rl": true, "mode": "name", "value": "hello"}
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"owner": owner, "repository": repo, "title": "x"}, ""},
		{map[string]any{"owner": owner, "repository": repo}, "title is required"},
		{map[string]any{"owner": owner, "repository": repo, "resource": "file", "operation": "create", "filePath": "a.md"}, "commitMessage is required"},
		{map[string]any{"owner": owner, "repository": repo, "resource": "file", "operation": "list"}, ""},
		{map[string]any{"owner": owner, "resource": "repository"}, "repository is required"},
		{map[string]any{"repository": repo, "resource": "repository"}, "owner is required"},
		{map[string]any{"resource": "user", "operation": "invite", "organization": "acme", "email": "a@b.c"}, ""},
		{map[string]any{"owner": owner, "resource": "organization"}, ""},
		{map[string]any{"owner": owner, "repository": repo, "resource": "issue", "operation": "getAll"}, "not one of the issue resource's"},
		{map[string]any{"owner": owner, "repository": repo, "resource": "gist"}, "resource \"gist\" is not supported"},
		{map[string]any{"owner": owner, "repository": repo, "authentication": "oAuth2", "title": "x"}, "not supported"},
		{map[string]any{"owner": map[string]any{"__rl": true, "mode": "name", "value": ghExpr("{{ $json.o }}")}, "repository": repo, "resource": "review",
			"operation": "get", "pullRequestNumber": ghExpr("{{ $json.n }}"), "reviewId": "3"}, ""},
		{map[string]any{"owner": owner, "repository": repo, "operation": ghExpr("{{ $json.op }}")}, ""},
	} {
		err := definition.Validate(workflow.Node{Type: nodes.GitHubNodeType, Parameters: test.parameters})
		switch {
		case test.want == "" && err != nil:
			t.Errorf("%v: Validate() = %v", test.parameters, err)
		case test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)):
			t.Errorf("%v: Validate() = %v, want %q", test.parameters, err, test.want)
		}
	}
}

// --- Files -------------------------------------------------------------------

// Create sends the text as base64 on the branch, with an author and a
// committer; the file then holds exactly that text.
func TestGitHubCreatesAFileFromText(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.put("dev", "README.md", "seed")
	text := "Héllo, wörld\nline two\n"
	items, err := runGitHub(t, fake, ghRepo(map[string]any{
		"resource": "file", "operation": "create", "filePath": "/docs/new file#1.md", "fileContent": text, "commitMessage": "Add docs",
		"additionalParameters": map[string]any{
			"author":    map[string]any{"name": "Ada", "email": "ada@example.com"},
			"committer": map[string]any{"name": "Bot", "email": "bot@example.com"},
			"branch":    map[string]any{"branch": "dev"},
		},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if len(calls) != 1 || calls[0].Method != http.MethodPut || calls[0].Path != "/repos/octo/hello/contents/docs/new file#1.md" {
		t.Fatalf("calls = %+v", calls)
	}
	want := map[string]any{
		"message": "Add docs", "content": base64.StdEncoding.EncodeToString([]byte(text)), "branch": "dev",
		"author": map[string]any{"name": "Ada", "email": "ada@example.com"}, "committer": map[string]any{"name": "Bot", "email": "bot@example.com"},
	}
	if !reflect.DeepEqual(calls[0].Body, want) {
		t.Errorf("body = %#v\nwant %#v", calls[0].Body, want)
	}
	if file := fake.file("dev", "docs/new file#1.md"); file == nil || string(file.content) != text {
		t.Errorf("the file holds %v", file)
	}
	if len(items) != 1 || mapOf(items[0].JSON["commit"])["message"] != "Add docs" {
		t.Errorf("output = %#v", items)
	}
}

// A binary file is committed byte for byte from the item's binary field.
func TestGitHubCommitsABinaryField(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	store := binaryStore(t)
	payload := []byte{0x89, 'P', 'N', 'G', 0x00, 0xff, 0x10}
	stored, err := store.Put("logo.png", "image/png", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	_, err = runGitHub(t, fake, ghRepo(map[string]any{
		"resource": "file", "operation": "create", "filePath": "img/logo.png", "binaryData": true, "binaryPropertyName": "picture", "commitMessage": "Logo",
	}), func(run *ghRun) {
		run.request.Binaries = store
		run.input = workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"picture": stored}}}}
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if file := fake.file("main", "img/logo.png"); file == nil || !bytes.Equal(file.content, payload) {
		t.Errorf("the file holds %v, want the binary field's bytes", file)
	}

	// A field that an expression was to name and did not is not the one under data.
	_, err = runGitHub(t, fake, ghRepo(map[string]any{
		"resource": "file", "operation": "create", "filePath": "img/other.png", "binaryData": true, "commitMessage": "Logo", "binaryPropertyName": expr("{{ $json.missing }}"),
	}), func(run *ghRun) {
		run.request.Binaries = store
		run.input = workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": stored}}}}
	})
	if err == nil || !strings.Contains(err.Error(), "binaryPropertyName is an expression that came out empty") || fake.file("main", "img/other.png") != nil {
		t.Errorf("error = %v, want the field named and nothing committed", err)
	}

	// A binary field the item does not have is named.
	_, err = runGitHub(t, fake, ghRepo(map[string]any{
		"resource": "file", "operation": "create", "filePath": "img/other.png", "binaryData": true, "commitMessage": "Logo",
	}), func(run *ghRun) { run.request.Binaries = store })
	if err == nil || !strings.Contains(err.Error(), `no binary field "data"`) {
		t.Errorf("error = %v, want the missing field named", err)
	}
}

// Creating over an existing file is refused by GitHub, and the node says to
// edit it instead.
func TestGitHubSaysToEditAFileThatExists(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.put("main", "a.txt", "old")
	_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "create", "filePath": "a.txt", "fileContent": "new", "commitMessage": "m"}))
	if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "use the Edit operation") {
		t.Fatalf("error = %v", err)
	}
	if string(fake.file("main", "a.txt").content) != "old" {
		t.Error("the file was overwritten")
	}
}

// Edit reads the file's SHA on the branch it commits to, then writes with it.
func TestGitHubEditsAFileByItsCurrentSHA(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.put("main", "config.yml", "on main")
	sha := fake.put("release", "config.yml", "on release")
	_, err := runGitHub(t, fake, ghRepo(map[string]any{
		"resource": "file", "operation": "edit", "filePath": "config.yml", "fileContent": "edited", "commitMessage": "Edit",
		"additionalParameters": map[string]any{"branch": map[string]any{"branch": "release"}},
	}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if len(calls) != 2 || calls[0].Method != http.MethodGet || calls[0].Query.Get("ref") != "release" ||
		calls[1].Method != http.MethodPut || calls[1].Body["sha"] != sha || calls[1].Body["branch"] != "release" {
		t.Fatalf("calls = %+v", calls)
	}
	if string(fake.file("release", "config.yml").content) != "edited" || string(fake.file("main", "config.yml").content) != "on main" {
		t.Error("the wrong branch was written")
	}
}

// A file that changes between the read of its SHA and the write is a 409,
// which the node explains; the change made meanwhile is kept.
func TestGitHubExplainsAConflictingEdit(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.put("main", "notes.md", "v1")
	fake.override = func(w http.ResponseWriter, r *http.Request, call ghCall) bool {
		if r.Method == http.MethodPut {
			// Someone pushes between the node's read and its write.
			fake.put("main", "notes.md", "v2 by someone else")
		}
		return false
	}
	_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "edit", "filePath": "notes.md", "fileContent": "mine", "commitMessage": "m"}))
	if err == nil || !strings.Contains(err.Error(), "409") || !strings.Contains(err.Error(), "run the node again") {
		t.Fatalf("error = %v, want the conflict explained", err)
	}
	if got := string(fake.file("main", "notes.md").content); got != "v2 by someone else" {
		t.Errorf("the file holds %q", got)
	}
}

// Editing or deleting a file that is not there says to create it, without
// writing anything.
func TestGitHubSaysAFileToEditOrDeleteIsMissing(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"edit", "delete"} {
		fake := newFakeGitHub(t, "")
		_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": operation, "filePath": "gone.txt", "fileContent": "x", "commitMessage": "m"}))
		if err == nil || !strings.Contains(err.Error(), "gone.txt does not exist in octo/hello") || !strings.Contains(err.Error(), "Create") {
			t.Errorf("%s: error = %v", operation, err)
		}
		if calls := fake.received(); len(calls) != 1 || calls[0].Method != http.MethodGet {
			t.Errorf("%s: calls = %+v, want the read alone", operation, calls)
		}
	}
}

// Delete names the SHA it read, with the commit message, in the body of the
// DELETE.
func TestGitHubDeletesAFile(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	sha := fake.put("main", "old/file.txt", "bye")
	items, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "delete", "filePath": "old/file.txt", "commitMessage": "Remove"}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if len(calls) != 2 || calls[1].Method != http.MethodDelete || !reflect.DeepEqual(calls[1].Body, map[string]any{"message": "Remove", "sha": sha}) {
		t.Fatalf("calls = %+v", calls)
	}
	if fake.file("main", "old/file.txt") != nil || len(items) != 1 {
		t.Errorf("the file is still there, or output = %#v", items)
	}
}

// Get puts the file in a binary field and keeps the item's own JSON and
// binary fields, as n8n's node does; the bytes are the file's exactly.
func TestGitHubGetsAFileIntoABinaryField(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	content := strings.Repeat("0123456789abcdef", 20) + "\x00\xff end"
	fake.put("v2", "src/data.json", content)
	store := binaryStore(t)
	earlier, _ := store.Put("earlier.txt", "text/plain", strings.NewReader("kept"))
	items, err := runGitHub(t, fake, ghRepo(map[string]any{
		"resource": "file", "operation": "get", "filePath": "src/data.json", "binaryPropertyName": "file",
		"additionalParameters": map[string]any{"reference": "v2"},
	}), func(run *ghRun) {
		run.request.Binaries = store
		run.input = workflow.NodeInput{"main": {{JSON: map[string]any{"keep": "me"}, Binary: map[string]workflow.BinaryRef{"earlier": earlier}, Paired: &workflow.PairedItem{SourceNodeID: "x"}}}}
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := fake.received(); len(calls) != 1 || calls[0].Query.Get("ref") != "v2" {
		t.Errorf("calls = %+v", calls)
	}
	if len(items) != 1 || !reflect.DeepEqual(items[0].JSON, map[string]any{"keep": "me"}) || items[0].Paired == nil {
		t.Fatalf("output = %#v, want the item's own JSON", items)
	}
	if items[0].Binary["earlier"] != earlier {
		t.Error("the item's own binary field was dropped")
	}
	reference := items[0].Binary["file"]
	if reference.FileName != "data.json" || reference.MediaType != "application/json" {
		t.Errorf("binary = %+v", reference)
	}
	body, _, err := store.Get(reference.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if got, _ := io.ReadAll(body); string(got) != content {
		t.Errorf("binary holds %q, want the file", got)
	}
}

// A file over GitHub's inline limit comes without its content, and the node
// reads its bytes through the raw media type.
func TestGitHubGetsALargeFileThroughTheRawMediaType(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.inlineLimit = 8
	fake.put("main", "big.bin", "more than eight bytes")
	store := binaryStore(t)
	items, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "get", "filePath": "big.bin"}),
		func(run *ghRun) { run.request.Binaries = store })
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if len(calls) != 2 || calls[1].Accept != "application/vnd.github.raw+json" || calls[1].Auth != "token "+ghToken {
		t.Fatalf("calls = %+v", calls)
	}
	body, _, err := store.Get(items[0].Binary["data"].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if got, _ := io.ReadAll(body); string(got) != "more than eight bytes" {
		t.Errorf("binary holds %q", got)
	}
}

// Without the binary switch, Get returns GitHub's answer as it is, the
// content in base64; a folder in binary mode is refused by name.
func TestGitHubGetsAFileAsGitHubsAnswerOrRefusesAFolder(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.put("main", "docs/a.md", "alpha")
	fake.put("main", "docs/b.md", "beta")
	items, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "get", "filePath": "docs/a.md", "asBinaryProperty": false}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	decoded, _ := base64.StdEncoding.DecodeString(strings.ReplaceAll(fmt.Sprint(items[0].JSON["content"]), "\n", ""))
	if len(items) != 1 || items[0].JSON["path"] != "docs/a.md" || string(decoded) != "alpha" || items[0].Binary != nil {
		t.Errorf("output = %#v", items)
	}
	_, err = runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "get", "filePath": "docs"}),
		func(run *ghRun) { run.request.Binaries = binaryStore(t) })
	if err == nil || !strings.Contains(err.Error(), "is a folder") {
		t.Errorf("error = %v, want the folder refused", err)
	}
}

// List gives one item per entry of the folder; an empty repository lists
// nothing rather than failing, and a missing folder fails by name.
func TestGitHubListsAFolder(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.put("main", "README.md", "r")
	fake.put("main", "docs/a.md", "a")
	fake.put("main", "docs/deep/b.md", "b")
	items, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "list", "filePath": "docs/"}))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 2 || items[0].JSON["path"] != "docs/a.md" || items[1].JSON["type"] != "dir" {
		t.Errorf("output = %#v", items)
	}
	if calls := fake.received(); calls[0].Path != "/repos/octo/hello/contents/docs" {
		t.Errorf("called %s", calls[0].Path)
	}
	top, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "list"}))
	if err != nil || len(top) != 2 {
		t.Errorf("the top lists %d entries, error %v", len(top), err)
	}
	if path := fake.received()[1].Path; path != "/repos/octo/hello/contents" {
		t.Errorf("the top was listed at %s", path)
	}

	empty := newFakeGitHub(t, "")
	empty.empty = true
	if items, err := runGitHub(t, empty, ghRepo(map[string]any{"resource": "file", "operation": "list"})); err != nil || len(items) != 0 {
		t.Errorf("an empty repository lists %#v, error %v", items, err)
	}
	if _, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "list", "filePath": "nowhere"})); err == nil ||
		!strings.Contains(err.Error(), "404") {
		t.Errorf("a missing folder: %v", err)
	}
}

// A path part that would point the request at another route is refused.
func TestGitHubRefusesAFilePathThatLeavesTheContentsRoute(t *testing.T) {
	t.Parallel()
	for _, filePath := range []string{"../secrets", "docs/../../x", "a//b", "./a", ""} {
		fake := newFakeGitHub(t, "")
		_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "get", "filePath": filePath, "asBinaryProperty": false}))
		if err == nil || !strings.Contains(err.Error(), "file path") {
			t.Errorf("%q: error = %v", filePath, err)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("%q: GitHub was called: %+v", filePath, calls)
		}
	}
}

// A commit needs its message, and an author or committer needs both a name
// and an email.
func TestGitHubRefusesAnIncompleteCommit(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"resource": "file", "operation": "create", "filePath": "a", "fileContent": "x"}, "commit message is empty"},
		{map[string]any{"resource": "file", "operation": "create", "filePath": "a", "fileContent": "x", "commitMessage": "m",
			"additionalParameters": map[string]any{"author": map[string]any{"name": "Ada"}}}, "author needs both"},
	} {
		fake := newFakeGitHub(t, "")
		_, err := runGitHub(t, fake, ghRepo(test.parameters))
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: error = %v", test.parameters, err)
		}
		if calls := fake.received(); len(calls) != 0 {
			t.Errorf("GitHub was called: %+v", calls)
		}
	}
}

// An empty repository takes its first file: create writes without reading.
func TestGitHubCreatesTheFirstFileOfAnEmptyRepository(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.empty = true
	if _, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "create", "filePath": "README.md", "fileContent": "# Hello", "commitMessage": "Initial commit"})); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if file := fake.file("main", "README.md"); file == nil || string(file.content) != "# Hello" {
		t.Errorf("the file holds %v", file)
	}
}

// A folder that holds one file lists one entry of type "file"; it is still a
// folder, for Get and for the SHA an Edit or Delete reads, and nothing is
// written to it.
func TestGitHubRefusesAFolderThatHoldsOneFile(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.put("main", "docs/a.txt", "alpha")
	_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "get", "filePath": "docs"}),
		func(run *ghRun) { run.request.Binaries = binaryStore(t) })
	if err == nil || !strings.Contains(err.Error(), "docs in octo/hello is a folder") {
		t.Errorf("get: error = %v, want the folder refused", err)
	}
	for _, operation := range []string{"edit", "delete"} {
		fake := newFakeGitHub(t, "")
		fake.put("main", "docs/a.txt", "alpha")
		_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": operation, "filePath": "docs", "fileContent": "x", "commitMessage": "m"}))
		if err == nil || !strings.Contains(err.Error(), "is a folder") {
			t.Errorf("%s: error = %v, want the folder refused", operation, err)
		}
		if calls := fake.received(); len(calls) != 1 || calls[0].Method != http.MethodGet {
			t.Errorf("%s: calls = %+v, want the read alone", operation, calls)
		}
	}
}

// An Edit on a branch that does not exist names the branch, not the file.
func TestGitHubSaysABranchToEditOnIsMissing(t *testing.T) {
	t.Parallel()
	fake := newFakeGitHub(t, "")
	fake.put("main", "a.txt", "alpha")
	_, err := runGitHub(t, fake, ghRepo(map[string]any{"resource": "file", "operation": "edit", "filePath": "a.txt", "fileContent": "x", "commitMessage": "m",
		"additionalParameters": map[string]any{"branch": map[string]any{"branch": "nope"}}}))
	if err == nil || !strings.Contains(err.Error(), "branch nope does not exist") {
		t.Errorf("error = %v, want the branch named", err)
	}
}
