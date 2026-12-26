package nodes_test

// The WordPress node against an in-process WordPress: a REST API stand-in
// that keeps posts and pages, checks the basic auth header, pages its
// listings with WordPress's headers and refuses with WordPress's error shape.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const (
	wpUser     = "editor"
	wpPassword = "abcd EFGH 1234 ijkl"
)

// wpCall is one request the stand-in received.
type wpCall struct {
	Method       string
	Path         string
	Query        url.Values
	Auth         string
	CacheControl string
	Body         map[string]any
}

// fakeWordPress is a WordPress site installed under prefix.
type fakeWordPress struct {
	*httptest.Server
	prefix string

	mu    sync.Mutex
	calls []wpCall
	posts map[string][]map[string]any // "posts" and "pages", in ID order
	next  int
	// omitTotalPages leaves X-WP-TotalPages off listings, as some caching
	// layers do.
	omitTotalPages bool
	// override answers a request instead of the site when it returns true.
	override func(w http.ResponseWriter, call wpCall) bool
}

func newFakeWordPress(t *testing.T, prefix string) *fakeWordPress {
	t.Helper()
	site := &fakeWordPress{prefix: prefix, posts: map[string][]map[string]any{"posts": nil, "pages": nil}, next: 100}
	site.Server = httptest.NewServer(http.HandlerFunc(site.serve))
	t.Cleanup(site.Close)
	return site
}

// seed adds count objects of a kind, numbered from 1.
func (site *fakeWordPress) seed(kind string, count int) {
	site.mu.Lock()
	defer site.mu.Unlock()
	for index := 1; index <= count; index++ {
		site.posts[kind] = append(site.posts[kind], map[string]any{"id": float64(index), "title": map[string]any{"rendered": fmt.Sprintf("%s %d", kind, index)}})
	}
}

func (site *fakeWordPress) received() []wpCall {
	site.mu.Lock()
	defer site.mu.Unlock()
	return append([]wpCall(nil), site.calls...)
}

func wpRefuse(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "message": message, "data": map[string]any{"status": status}})
}

func wpAnswer(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (site *fakeWordPress) serve(w http.ResponseWriter, r *http.Request) {
	call := wpCall{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Auth: r.Header.Get("Authorization"), CacheControl: r.Header.Get("Cache-Control")}
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		_ = json.Unmarshal(raw, &call.Body)
	}
	site.mu.Lock()
	site.calls = append(site.calls, call)
	site.mu.Unlock()

	if site.override != nil && site.override(w, call) {
		return
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(wpUser+":"+wpPassword))
	if call.Auth != want {
		wpRefuse(w, http.StatusUnauthorized, "rest_not_logged_in", "You are not currently logged in.")
		return
	}
	route, found := strings.CutPrefix(call.Path, site.prefix+"/wp-json/wp/v2/")
	if !found {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "<html>not the REST API</html>")
		return
	}
	kind, id, _ := strings.Cut(route, "/")
	site.mu.Lock()
	defer site.mu.Unlock()
	objects, known := site.posts[kind]
	if !known {
		wpRefuse(w, http.StatusNotFound, "rest_no_route", "No route was found matching the URL and request method.")
		return
	}
	if id == "" {
		switch r.Method {
		case http.MethodGet:
			site.list(w, call, objects)
		case http.MethodPost:
			site.next++
			created := map[string]any{"id": float64(site.next)}
			for key, value := range call.Body {
				created[key] = value
			}
			site.posts[kind] = append(objects, created)
			wpAnswer(w, http.StatusCreated, created)
		default:
			wpRefuse(w, http.StatusMethodNotAllowed, "rest_no_route", "No route was found matching the URL and request method.")
		}
		return
	}
	for index, object := range objects {
		if strconv.FormatFloat(object["id"].(float64), 'f', -1, 64) != id {
			continue
		}
		switch r.Method {
		case http.MethodGet:
			wpAnswer(w, http.StatusOK, object)
		case http.MethodPost:
			for key, value := range call.Body {
				object[key] = value
			}
			wpAnswer(w, http.StatusOK, object)
		case http.MethodDelete:
			if call.Query.Get("force") == "true" {
				site.posts[kind] = append(objects[:index:index], objects[index+1:]...)
				wpAnswer(w, http.StatusOK, map[string]any{"deleted": true, "previous": object})
				return
			}
			object["status"] = "trash"
			wpAnswer(w, http.StatusOK, object)
		}
		return
	}
	wpRefuse(w, http.StatusNotFound, "rest_post_invalid_id", "Invalid post ID.")
}

// list answers one page of a listing as WordPress does, with the total and
// the page count in headers, and a 400 past the last page.
func (site *fakeWordPress) list(w http.ResponseWriter, call wpCall, objects []map[string]any) {
	perPage, err := strconv.Atoi(call.Query.Get("per_page"))
	if err != nil || perPage < 1 || perPage > 100 {
		wpRefuse(w, http.StatusBadRequest, "rest_invalid_param", "Invalid parameter(s): per_page")
		return
	}
	page := 1
	if raw := call.Query.Get("page"); raw != "" {
		page, _ = strconv.Atoi(raw)
	}
	pages := (len(objects) + perPage - 1) / perPage
	if page > pages && page > 1 {
		wpRefuse(w, http.StatusBadRequest, "rest_post_invalid_page_number", "The page number requested is larger than the number of pages available.")
		return
	}
	start := min((page-1)*perPage, len(objects))
	end := min(start+perPage, len(objects))
	w.Header().Set("X-WP-Total", strconv.Itoa(len(objects)))
	if !site.omitTotalPages {
		w.Header().Set("X-WP-TotalPages", strconv.Itoa(pages))
	}
	wpAnswer(w, http.StatusOK, objects[start:end])
}

// wpPolicy is the default egress policy with the stand-in granted, never
// allow_private_networks.
func (site *fakeWordPress) policy(t *testing.T) safehttp.Policy {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	if policy.AllowPrivateNetworks {
		t.Fatal("the default policy allows private networks, which would make these tests prove nothing")
	}
	policy.AllowedPrivateEndpoints = []string{strings.TrimPrefix(site.URL, "http://")}
	return policy
}

// credentials resolves "wp" to a WordPress credential for the site at the
// address given, with no domains of its own: the scope comes from the URL.
func wpCredentials(siteURL string) chatCredentials {
	return chatCredentials{"wp": {Name: "Blog", Type: nodes.WordPressCredentialType, Fields: map[string]string{
		"url": siteURL, "username": wpUser, "password": wpPassword,
	}}}
}

func wpIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "wp", Name: "WordPress", Type: nodes.WordPressNodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.WordPressCredentialType: "wp"},
	}
}

func runWordPress(t *testing.T, site *fakeWordPress, siteURL string, parameters map[string]any, input workflow.NodeInput) ([]workflow.Item, error) {
	t.Helper()
	output, err := nodes.NewWordPressExecutor(site.policy(t)).Execute(context.Background(), wpIR(parameters), input,
		engine.Request{Credentials: wpCredentials(siteURL)})
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

func wpExpr(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

// An imported create resolves its expressions per item, sends each field under
// the REST API's name, signs with basic auth, asks past any page cache, and
// gives one item per created post, paired to the item that made it.
func TestWordPressCreatesAPostPerItemUnderTheSitePath(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "/blog")
	items, err := runWordPress(t, site, site.URL+"/blog/", map[string]any{
		"title": wpExpr("{{ $json.headline }}"),
		"additionalFields": map[string]any{
			"content": wpExpr("<p>{{ $json.body }}</p>"), "status": "publish", "slug": "={{ $json.slug }}",
			"format": "standard", "sticky": true, "authorId": "2", "categories": []any{3.0, "7"}, "tags": "4, 5",
			"commentStatus": "closed", "pingStatus": "closed", "password": "for-readers", "date": "2026-12-01T09:00:00",
			"postTemplate": map[string]any{"values": map[string]any{"elementor": true, "template": "elementor_canvas"}},
		},
	}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"headline": "First", "body": "one", "slug": "first"}, Paired: &workflow.PairedItem{SourceNodeID: "feed", RunIndex: 0}},
		{JSON: map[string]any{"headline": "Second", "body": "two", "slug": "second"}, Paired: &workflow.PairedItem{SourceNodeID: "feed", RunIndex: 1}},
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := site.received()
	if len(calls) != 2 {
		t.Fatalf("the site received %d calls, want one per item", len(calls))
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(wpUser+":"+wpPassword))
	for index, headline := range []string{"First", "Second"} {
		call := calls[index]
		if call.Method != http.MethodPost || call.Path != "/blog/wp-json/wp/v2/posts" {
			t.Errorf("call %d = %s %s, want POST /blog/wp-json/wp/v2/posts", index, call.Method, call.Path)
		}
		if call.Auth != wantAuth || call.CacheControl != "no-cache" {
			t.Errorf("call %d auth %q cache %q, want basic auth and no-cache", index, call.Auth, call.CacheControl)
		}
		want := map[string]any{
			"title": headline, "content": "<p>" + strings.ToLower(map[string]string{"First": "one", "Second": "two"}[headline]) + "</p>",
			"status": "publish", "slug": strings.ToLower(headline), "format": "standard", "sticky": true, "author": 2.0,
			"categories": []any{3.0, 7.0}, "tags": []any{4.0, 5.0}, "comment_status": "closed", "ping_status": "closed",
			"password": "for-readers", "date": "2026-12-01T09:00:00", "template": "elementor_canvas",
		}
		if !reflect.DeepEqual(call.Body, want) {
			t.Errorf("call %d body = %#v\nwant %#v", index, call.Body, want)
		}
	}
	if len(items) != 2 || items[0].JSON["title"] != "First" || items[1].JSON["title"] != "Second" {
		t.Fatalf("output = %#v, want the two created posts", items)
	}
	if items[1].Paired == nil || items[1].Paired.RunIndex != 1 {
		t.Errorf("the second post is paired to %+v, want the second input item", items[1].Paired)
	}
}

// A field left at nothing is not sent, as n8n's node leaves it out: no empty
// content, no false sticky, no zero author, no empty term list.
func TestWordPressSendsOnlyTheFieldsThatHoldSomething(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	if _, err := runWordPress(t, site, site.URL, map[string]any{
		"title": "Hello",
		"additionalFields": map[string]any{
			"content": "", "sticky": false, "authorId": "", "categories": []any{}, "tags": "",
			"parent": 0.0, "featuredMediaId": 0.0,
		},
	}, oneItem()); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if body := site.received()[0].Body; !reflect.DeepEqual(body, map[string]any{"title": "Hello"}) {
		t.Errorf("body = %#v, want the title alone", body)
	}
}

// A template collection that is there is sent, even with nothing in it, as
// n8n's node sends it: an empty template puts the theme's default back on an
// update. An absent collection sends no template.
func TestWordPressSendsAnEmptyTemplateCollectionAsTheThemeDefault(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	site.seed("posts", 2)
	site.seed("pages", 2)
	for index, test := range []struct {
		parameters map[string]any
		want       map[string]any
	}{
		{
			map[string]any{"operation": "update", "postId": "1", "updateFields": map[string]any{"postTemplate": map[string]any{}}},
			map[string]any{"template": ""},
		},
		{
			map[string]any{"operation": "update", "postId": "2", "updateFields": map[string]any{"postTemplate": map[string]any{"values": map[string]any{"elementor": false}}}},
			map[string]any{"template": ""},
		},
		{
			map[string]any{"resource": "page", "title": "About", "additionalFields": map[string]any{"pageTemplate": map[string]any{}}},
			map[string]any{"title": "About", "template": ""},
		},
		{
			map[string]any{"operation": "update", "postId": "1", "updateFields": map[string]any{"status": "draft"}},
			map[string]any{"status": "draft"},
		},
	} {
		if _, err := runWordPress(t, site, site.URL, test.parameters, oneItem()); err != nil {
			t.Fatalf("case %d: Execute() error = %v", index, err)
		}
		if body := site.received()[index].Body; !reflect.DeepEqual(body, test.want) {
			t.Errorf("case %d: body = %#v, want %#v", index, body, test.want)
		}
	}
}

// The site URL may name the root with or without a trailing slash, or a
// subdirectory install; the REST API is under it in every case.
func TestWordPressFindsTheRESTAPIUnderTheSiteURL(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ name, prefix, suffix string }{
		{"root", "", ""},
		{"root with slash", "", "/"},
		{"subdirectory", "/sites/news", "/sites/news"},
		{"subdirectory with slash", "/sites/news", "/sites/news/"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			site := newFakeWordPress(t, test.prefix)
			site.seed("posts", 3)
			items, err := runWordPress(t, site, site.URL+test.suffix, map[string]any{
				"operation": "get", "postId": "2", "options": map[string]any{"context": "edit", "password": "letmein"},
			}, oneItem())
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			call := site.received()[0]
			if call.Method != http.MethodGet || call.Path != test.prefix+"/wp-json/wp/v2/posts/2" {
				t.Errorf("called %s %s", call.Method, call.Path)
			}
			if call.Query.Get("context") != "edit" || call.Query.Get("password") != "letmein" || call.CacheControl != "" {
				t.Errorf("query %v cache %q, want context and password and no cache header on a read", call.Query, call.CacheControl)
			}
			if len(items) != 1 || items[0].JSON["id"] != 2.0 {
				t.Errorf("output = %#v, want post 2", items)
			}
		})
	}
}

func TestWordPressUpdatesAndDeletesByID(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	site.seed("posts", 6)

	items, err := runWordPress(t, site, site.URL, map[string]any{
		"operation": "update", "postId": wpExpr("{{ $json.id }}"),
		"updateFields": map[string]any{"content": wpExpr("{{ $json.text }}"), "status": "publish", "sticky": false, "title": ""},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{"id": 5, "text": "edited"}}}})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	update := site.received()[0]
	if update.Method != http.MethodPost || update.Path != "/wp-json/wp/v2/posts/5" ||
		!reflect.DeepEqual(update.Body, map[string]any{"content": "edited", "status": "publish"}) {
		t.Errorf("update = %s %s %#v", update.Method, update.Path, update.Body)
	}
	if len(items) != 1 || items[0].JSON["content"] != "edited" {
		t.Errorf("update output = %#v", items)
	}

	if _, err := runWordPress(t, site, site.URL, map[string]any{"operation": "delete", "postId": "4", "options": map[string]any{}}, oneItem()); err != nil {
		t.Fatalf("delete: %v", err)
	}
	trashed := site.received()[1]
	if trashed.Method != http.MethodDelete || trashed.Path != "/wp-json/wp/v2/posts/4" || len(trashed.Query) != 0 {
		t.Errorf("delete = %s %s %v, want a plain DELETE that trashes", trashed.Method, trashed.Path, trashed.Query)
	}
	items, err = runWordPress(t, site, site.URL, map[string]any{"operation": "delete", "postId": 3.0, "options": map[string]any{"force": true}}, oneItem())
	if err != nil {
		t.Fatalf("forced delete: %v", err)
	}
	forced := site.received()[2]
	if forced.Query.Get("force") != "true" || forced.Path != "/wp-json/wp/v2/posts/3" {
		t.Errorf("forced delete = %s %v", forced.Path, forced.Query)
	}
	if len(items) != 1 || items[0].JSON["deleted"] != true {
		t.Errorf("forced delete output = %#v, want WordPress's answer", items)
	}
}

// An ID is a number. Anything else is refused before a request is built, so
// no ID can reach another route.
func TestWordPressRefusesAnIDThatIsNotANumber(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	for _, id := range []any{"5/../../users", "abc", "", 2.5, -3.0, wpExpr("{{ $json.missing }}")} {
		_, err := runWordPress(t, site, site.URL, map[string]any{"operation": "get", "postId": id}, oneItem())
		if err == nil || !strings.Contains(err.Error(), "postId must be the post's numeric ID") {
			t.Errorf("postId %#v: error = %v, want a refusal", id, err)
		}
	}
	if calls := site.received(); len(calls) != 0 {
		t.Errorf("the site received %d calls, want none", len(calls))
	}
}

// Return All follows WordPress's page count, a hundred to a request, and
// gives one item per post.
func TestWordPressReturnAllFollowsThePageCount(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "/wp")
	site.seed("posts", 250)
	items, err := runWordPress(t, site, site.URL+"/wp", map[string]any{
		"operation": "getAll", "returnAll": true,
		"options": map[string]any{
			"orderBy": "date", "order": "asc", "status": "publish", "search": "news", "sticky": true,
			"categories": []any{1.0, 2.0}, "excludedTags": "9,10", "author": []any{"3"}, "after": "2026-01-01T00:00:00",
		},
	}, oneItem())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 250 || items[0].JSON["id"] != 1.0 || items[249].JSON["id"] != 250.0 {
		t.Fatalf("got %d posts, want all 250 in order", len(items))
	}
	calls := site.received()
	if len(calls) != 3 {
		t.Fatalf("the site received %d calls, want three pages", len(calls))
	}
	for index, call := range calls {
		if call.Path != "/wp/wp-json/wp/v2/posts" || call.Query.Get("page") != strconv.Itoa(index+1) || call.Query.Get("per_page") != "100" {
			t.Errorf("call %d = %s %v", index, call.Path, call.Query)
		}
	}
	query := calls[0].Query
	for key, want := range map[string]string{
		"orderby": "date", "order": "asc", "status": "publish", "search": "news", "sticky": "true",
		"categories": "1,2", "tags_exclude": "9,10", "author": "3", "after": "2026-01-01T00:00:00",
	} {
		if query.Get(key) != want {
			t.Errorf("query %s = %q, want %q", key, query.Get(key), want)
		}
	}
}

// With no page count to read, the listing goes on while pages come back full
// and ends at WordPress's answer past the last one.
func TestWordPressReturnAllWithoutAPageCountStopsPastTheLastPage(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	site.omitTotalPages = true
	site.seed("posts", 200)
	items, err := runWordPress(t, site, site.URL, map[string]any{"operation": "getAll", "returnAll": true}, oneItem())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 200 || len(site.received()) != 3 {
		t.Errorf("got %d posts in %d calls, want 200 in three", len(items), len(site.received()))
	}
}

// A limit asks for no more than it needs, and pages through when it is above
// WordPress's ceiling of a hundred to a request. n8n's default is five.
func TestWordPressLimitAsksForNoMoreThanItNeeds(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		limit     any
		want      int
		perPage   []string
		pageCount int
	}{
		{nil, 5, []string{"5"}, 1},
		{3.0, 3, []string{"3"}, 1},
		{"150", 150, []string{"100", "100"}, 2},
		{500.0, 230, []string{"100", "100", "100"}, 3},
	} {
		t.Run(fmt.Sprint(test.limit), func(t *testing.T) {
			t.Parallel()
			site := newFakeWordPress(t, "")
			site.seed("posts", 230)
			parameters := map[string]any{"operation": "getAll", "returnAll": false}
			if test.limit != nil {
				parameters["limit"] = test.limit
			}
			items, err := runWordPress(t, site, site.URL, parameters, oneItem())
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if len(items) != test.want {
				t.Errorf("got %d posts, want %d", len(items), test.want)
			}
			calls := site.received()
			if len(calls) != test.pageCount {
				t.Fatalf("the site received %d calls, want %d", len(calls), test.pageCount)
			}
			for index, call := range calls {
				if call.Query.Get("per_page") != test.perPage[index] {
					t.Errorf("call %d per_page = %q, want %q", index, call.Query.Get("per_page"), test.perPage[index])
				}
			}
		})
	}
	site := newFakeWordPress(t, "")
	if _, err := runWordPress(t, site, site.URL, map[string]any{"operation": "getAll", "limit": 0.0}, oneItem()); err == nil {
		t.Error("a limit of 0 was accepted")
	}
}

// Pages take their own fields: a parent, a menu order, a featured image and a
// page template, and a listing that can start at a later page.
func TestWordPressPagesTakeTheirOwnFields(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	site.seed("pages", 12)
	if _, err := runWordPress(t, site, site.URL, map[string]any{
		"resource": "page", "title": "About",
		"additionalFields": map[string]any{
			"parent": 3.0, "menuOrder": 2.0, "featuredMediaId": "44", "status": "draft",
			"pageTemplate": map[string]any{"values": map[string]any{"elementor": false, "template": "templates/full-width.php"}},
			// Post-only fields are not a page's, and are not sent.
			"format": "aside", "sticky": true,
		},
	}, oneItem()); err != nil {
		t.Fatalf("create: %v", err)
	}
	create := site.received()[0]
	want := map[string]any{"title": "About", "parent": 3.0, "menu_order": 2.0, "featured_media": 44.0, "status": "draft", "template": "templates/full-width.php"}
	if create.Path != "/wp-json/wp/v2/pages" || !reflect.DeepEqual(create.Body, want) {
		t.Errorf("create = %s %#v\nwant %#v", create.Path, create.Body, want)
	}

	items, err := runWordPress(t, site, site.URL, map[string]any{
		"resource": "page", "operation": "getAll", "limit": 5.0,
		"options": map[string]any{"page": 2.0, "parent": 3.0, "menuOrder": 1.0},
	}, oneItem())
	if err != nil {
		t.Fatalf("getAll: %v", err)
	}
	list := site.received()[1]
	if list.Path != "/wp-json/wp/v2/pages" || list.Query.Get("page") != "2" || list.Query.Get("per_page") != "5" ||
		list.Query.Get("parent") != "3" || list.Query.Get("menu_order") != "1" {
		t.Errorf("list = %s %v", list.Path, list.Query)
	}
	if len(items) != 5 || items[0].JSON["id"] != 6.0 {
		t.Errorf("got %#v, want pages 6 to 10", items)
	}

	if _, err := runWordPress(t, site, site.URL, map[string]any{"resource": "page", "operation": "update", "pageId": "6", "updateFields": map[string]any{"title": "Renamed"}}, oneItem()); err != nil {
		t.Fatalf("update: %v", err)
	}
	if update := site.received()[2]; update.Path != "/wp-json/wp/v2/pages/6" || !reflect.DeepEqual(update.Body, map[string]any{"title": "Renamed"}) {
		t.Errorf("update = %s %#v", update.Path, update.Body)
	}
}

// A refusal names WordPress's status, message and code. The application
// password never appears in it, even when the site echoes it back.
func TestWordPressRefusalNamesTheCodeAndNeverThePassword(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	_, err := runWordPress(t, site, site.URL, map[string]any{"operation": "get", "postId": "77"}, oneItem())
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "Invalid post ID.") ||
		!strings.Contains(err.Error(), "rest_post_invalid_id") || !strings.Contains(err.Error(), "getting post 77") {
		t.Fatalf("error = %v, want the status, message and code", err)
	}

	echo := newFakeWordPress(t, "")
	echo.override = func(w http.ResponseWriter, call wpCall) bool {
		decoded, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(call.Auth, "Basic "))
		wpRefuse(w, http.StatusForbidden, "rest_forbidden",
			fmt.Sprintf("Sorry, %s (%s, %s, %s) may not do that.", decoded, call.Auth, wpPassword, strings.ReplaceAll(wpPassword, " ", "")))
		return true
	}
	_, err = runWordPress(t, echo, echo.URL, map[string]any{"title": "x"}, oneItem())
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "rest_forbidden") {
		t.Fatalf("error = %v, want the 403 reported", err)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(wpUser + ":" + wpPassword))
	for _, secret := range []string{wpPassword, strings.ReplaceAll(wpPassword, " ", ""), encoded} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error carries the password as %q: %v", secret, err)
		}
	}

	page := newFakeWordPress(t, "")
	page.override = func(w http.ResponseWriter, _ wpCall) bool {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "<!doctype html><title>Home</title>")
		return true
	}
	if _, err := runWordPress(t, page, page.URL, map[string]any{"title": "x"}, oneItem()); err == nil || !strings.Contains(err.Error(), "REST API is enabled") {
		t.Errorf("a web page answer gave %v, want the site URL questioned", err)
	}
}

// Every request goes through the egress policy, and the password through the
// credential's scope: a site the policy refuses is never called, and a
// credential scoped elsewhere is never sent.
func TestWordPressCallsOnlyThroughTheEgressPolicyAndTheCredentialScope(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	_, err := nodes.NewWordPressExecutor(safehttp.DefaultPolicy()).Execute(context.Background(), wpIR(map[string]any{"title": "x"}),
		oneItem(), engine.Request{Credentials: wpCredentials(site.URL)})
	if err == nil {
		t.Fatal("a loopback site was reached under the default policy")
	}
	scoped := wpCredentials(site.URL)
	credential := scoped["wp"]
	credential.AllowedDomains = []string{"elsewhere.example.test"}
	scoped["wp"] = credential
	_, err = nodes.NewWordPressExecutor(site.policy(t)).Execute(context.Background(), wpIR(map[string]any{"title": "x"}),
		oneItem(), engine.Request{Credentials: scoped})
	if err == nil || !strings.Contains(err.Error(), "not allowed for host") {
		t.Errorf("error = %v, want the credential's scope to refuse the site", err)
	}
	for _, bad := range []string{"example.test", "ftp://example.test", "https://user:pw@example.test", "https://example.test/?p=1"} {
		_, err := nodes.NewWordPressExecutor(site.policy(t)).Execute(context.Background(), wpIR(map[string]any{"title": "x"}),
			oneItem(), engine.Request{Credentials: wpCredentials(bad)})
		if err == nil || !strings.Contains(err.Error(), "site URL") {
			t.Errorf("site URL %q: error = %v, want it refused", bad, err)
		}
	}
	// Basic auth over plain HTTP would put the application password on the
	// network in the clear, so http:// is for a site on this machine only.
	for _, clear := range []string{"http://example.test", "http://192.168.1.5/blog", "http://wordpress:8080", "http://localhost.example.test"} {
		_, err := nodes.NewWordPressExecutor(site.policy(t)).Execute(context.Background(), wpIR(map[string]any{"title": "x"}),
			oneItem(), engine.Request{Credentials: wpCredentials(clear)})
		if err == nil || !strings.Contains(err.Error(), "unencrypted") {
			t.Errorf("site URL %q: error = %v, want plain HTTP refused", clear, err)
		}
	}
	if calls := site.received(); len(calls) != 0 {
		t.Errorf("the site received %d calls, want none", len(calls))
	}
}

func TestWordPressValidatorRefusesWhatItCannotRun(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	definition, found := registry.Get(nodes.WordPressNodeType, workflow.V(1))
	if !found {
		t.Fatal("the WordPress node is not registered")
	}
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"authType": "oAuth2", "title": "x"}, "authType"},
		{map[string]any{"resource": "user", "operation": "getAll"}, "resource \"user\""},
		{map[string]any{"operation": "publishAll"}, "operation \"publishAll\""},
		{map[string]any{"additionalFields": map[string]any{}}, "title is required"},
		{map[string]any{"title": "  "}, "title is required"},
		{map[string]any{"operation": "update"}, "postId is required"},
		{map[string]any{"resource": "page", "operation": "delete", "postId": "3"}, "pageId is required"},
	} {
		err := definition.Validate(workflow.Node{Type: nodes.WordPressNodeType, Parameters: test.parameters})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: Validate() = %v, want %q", test.parameters, err, test.want)
		}
	}
	for _, ok := range []map[string]any{
		{"title": "x"},
		{"title": wpExpr("{{ $json.t }}")},
		{"operation": "getAll"},
		{"operation": wpExpr("{{ $json.op }}")},
		{"resource": "page", "operation": "get", "pageId": "=" + "{{ $json.id }}"},
	} {
		if err := definition.Validate(workflow.Node{Type: nodes.WordPressNodeType, Parameters: ok}); err != nil {
			t.Errorf("%v: Validate() = %v, want it accepted", ok, err)
		}
	}
}

// An n8n workflow of the shape the corpus holds imports with nothing
// blocking, and runs through the engine: a listing feeds a get per post,
// and under Continue (regular output) the post that has gone fails as an item
// of its own while the other passes.
func TestWordPressImportedWorkflowRunsAndContinuesPastAFailedItem(t *testing.T) {
	t.Parallel()
	const document = `{
	  "name": "Re-read recent posts",
	  "nodes": [
	    {"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
	    {"id":"b","name":"Recent","type":"n8n-nodes-base.wordpress","typeVersion":1,"position":[200,0],
	     "parameters":{"operation":"getAll","limit":3,"options":{}},
	     "credentials":{"wordpressApi":{"id":"1","name":"Blog"}}},
	    {"id":"c","name":"Each","type":"n8n-nodes-base.wordpress","typeVersion":1,"position":[400,0],"onError":"continueRegularOutput",
	     "parameters":{"operation":"get","postId":"={{ $json.id }}","options":{}},
	     "credentials":{"wordpressApi":{"id":"1","name":"Blog"}}}
	  ],
	  "connections": {
	    "Start": {"main": [[{"node":"Recent","type":"main","index":0}]]},
	    "Recent": {"main": [[{"node":"Each","type":"main","index":0}]]}
	  }
	}`
	catalog := node.NewRegistry()
	if err := nodes.RegisterAll(catalog); err != nil {
		t.Fatal(err)
	}
	imported, err := n8n.Import([]byte(document), catalog)
	if err != nil {
		t.Fatalf("Import() error = %v", err)
	}
	for _, issue := range imported.Unsupported {
		// The credential is the one thing every import leaves to attach.
		if issue.Severity == n8n.SeverityBlocking && issue.Field != "credentials" {
			t.Errorf("blocking issue on %q (%s): %s", issue.NodeName, issue.Field, issue.Reason)
		}
	}
	built := imported.Document
	built.ID = "wf_wordpress"
	for index := range built.Nodes {
		if built.Nodes[index].Type == nodes.WordPressNodeType {
			built.Nodes[index].Credentials = map[string]string{nodes.WordPressCredentialType: "wp"}
		}
	}
	ir, err := workflow.Compile(built, catalog)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	site := newFakeWordPress(t, "")
	site.seed("posts", 3)
	// Post 2 is listed, then gone by the time it is read.
	site.override = func(w http.ResponseWriter, call wpCall) bool {
		if call.Path == "/wp-json/wp/v2/posts/2" {
			wpRefuse(w, http.StatusNotFound, "rest_post_invalid_id", "Invalid post ID.")
			return true
		}
		return false
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, site.policy(t), sqlnode.Guard{}, ai.NewLoopRuntime(), nil, nil); err != nil {
		t.Fatal(err)
	}
	result, err := engine.NewRunner(executors).Run(context.Background(), ir, engine.Request{
		Input: workflow.Item{JSON: map[string]any{}}, Credentials: wpCredentials(site.URL),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var each engine.NodeRun
	for _, run := range result.NodeRuns {
		if run.NodeID == "c" {
			each = run
		}
	}
	if len(each.Output) == 0 || len(each.Output[0]) != 3 {
		t.Fatalf("Each output = %#v, want three items", each.Output)
	}
	var read []float64
	failed := 0
	for _, item := range each.Output[0] {
		if descriptor, isError := item.JSON[engine.ErrorItemKey].(map[string]any); isError {
			failed++
			if message, _ := descriptor["message"].(string); !strings.Contains(message, "rest_post_invalid_id") || strings.Contains(message, wpPassword) {
				t.Errorf("the error item's message = %q", message)
			}
			continue
		}
		read = append(read, item.JSON["id"].(float64))
	}
	sort.Float64s(read)
	if failed != 1 || !reflect.DeepEqual(read, []float64{1, 3}) {
		t.Errorf("read %v with %d failures, want posts 1 and 3 and one failure", read, failed)
	}
}

// A write the site answers with a redirect is not followed: Go would repeat a
// POST or a DELETE answered 301 or 302 as a GET, which reads the post and
// reports the update or delete as done. The item fails, naming the status and
// where the site pointed, with the site URL to set when that is the REST API,
// and nothing from the query or the password. A read still follows.
func TestWordPressDoesNotFollowARedirectOnAWrite(t *testing.T) {
	t.Parallel()
	compact := strings.ReplaceAll(wpPassword, " ", "")
	site := newFakeWordPress(t, "/new")
	site.seed("posts", 6)
	moves := map[string]struct {
		status   int
		location string
	}{
		http.MethodPost + " /wp-json/wp/v2/posts":     {http.StatusFound, "/new/wp-json/wp/v2/posts?ticket=abc"},
		http.MethodPost + " /wp-json/wp/v2/posts/5":   {http.StatusMovedPermanently, "/new/wp-json/wp/v2/posts/5"},
		http.MethodDelete + " /wp-json/wp/v2/posts/4": {http.StatusTemporaryRedirect, "https://moved.example.test/" + compact + "/landing?key=" + compact + "#top"},
		http.MethodGet + " /wp-json/wp/v2/posts/2":    {http.StatusMovedPermanently, "/new/wp-json/wp/v2/posts/2"},
	}
	site.override = func(w http.ResponseWriter, call wpCall) bool {
		move, found := moves[call.Method+" "+call.Path]
		if !found {
			return false
		}
		w.Header().Set("Location", move.location)
		w.WriteHeader(move.status)
		return true
	}
	for _, test := range []struct {
		name       string
		parameters map[string]any
		want       []string
	}{
		{"create", map[string]any{"title": "Hello"}, []string{"POST with 302", "pointed to " + site.URL + "/new/wp-json/wp/v2/posts", "site URL to " + site.URL + "/new"}},
		{"update", map[string]any{"operation": "update", "postId": "5", "updateFields": map[string]any{"content": "edited"}}, []string{"POST with 301", "site URL to " + site.URL + "/new"}},
		{"delete", map[string]any{"operation": "delete", "postId": "4", "options": map[string]any{"force": true}}, []string{"DELETE with 307", "pointed to https://moved.example.test/[redacted]/landing:", "the address WordPress answers at"}},
	} {
		before := len(site.received())
		_, err := runWordPress(t, site, site.URL, test.parameters, oneItem())
		if err == nil {
			t.Errorf("%s: a redirected write succeeded", test.name)
			continue
		}
		for _, want := range test.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error = %v, want it to name %q", test.name, err, want)
			}
		}
		for _, leak := range []string{"ticket", "key=", "#top", compact, wpPassword} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: error carries %q: %v", test.name, leak, err)
			}
		}
		if calls := site.received()[before:]; len(calls) != 1 {
			t.Errorf("%s: the site received %d calls, want the one write and no follow-up: %+v", test.name, len(calls), calls)
		}
	}
	site.mu.Lock()
	five, four := site.posts["posts"][4], len(site.posts["posts"])
	site.mu.Unlock()
	if five["content"] != nil || four != 6 {
		t.Errorf("a redirected write changed the site: post 5 = %#v, %d posts", five, four)
	}

	items, err := runWordPress(t, site, site.URL, map[string]any{"operation": "get", "postId": "2"}, oneItem())
	if err != nil {
		t.Fatalf("a redirected read failed: %v", err)
	}
	if len(items) != 1 || items[0].JSON["id"] != 2.0 {
		t.Errorf("a redirected read gave %#v, want post 2 from the new address", items)
	}
	if last := site.received()[len(site.received())-1]; last.Method != http.MethodGet || last.Path != "/new/wp-json/wp/v2/posts/2" {
		t.Errorf("the read was followed to %s %s", last.Method, last.Path)
	}
}

// An author, a parent page and a featured image are IDs, and WordPress
// numbers from 1: zero given as text, or a negative, fails the item before
// any request. A menu order is a position and may be zero or below.
func TestWordPressRefusesAnIDBelowOne(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"title": "x", "additionalFields": map[string]any{"authorId": "0"}}, "authorId must be an ID"},
		{map[string]any{"title": "x", "additionalFields": map[string]any{"authorId": -2.0}}, "authorId must be an ID"},
		{map[string]any{"operation": "update", "postId": "1", "updateFields": map[string]any{"authorId": "-1"}}, "authorId must be an ID"},
		{map[string]any{"resource": "page", "title": "x", "additionalFields": map[string]any{"parent": -1.0}}, "parent must be an ID"},
		{map[string]any{"resource": "page", "title": "x", "additionalFields": map[string]any{"parent": "0"}}, "parent must be an ID"},
		{map[string]any{"resource": "page", "operation": "update", "pageId": "1", "updateFields": map[string]any{"featuredMediaId": "-5"}}, "featuredMediaId must be an ID"},
		{map[string]any{"resource": "page", "operation": "getAll", "options": map[string]any{"parent": -3.0}}, "options.parent must be a page ID"},
		{map[string]any{"resource": "page", "operation": "getAll", "options": map[string]any{"parent": "0"}}, "options.parent must be a page ID"},
	} {
		_, err := runWordPress(t, site, site.URL, test.parameters, oneItem())
		if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "at least 1") {
			t.Errorf("%v: error = %v, want %q", test.parameters, err, test.want)
		}
	}
	if calls := site.received(); len(calls) != 0 {
		t.Fatalf("the site received %d calls, want none", len(calls))
	}
	if _, err := runWordPress(t, site, site.URL, map[string]any{
		"resource": "page", "title": "First", "additionalFields": map[string]any{"menuOrder": -1.0, "parent": 1.0, "featuredMediaId": "1", "authorId": 1.0},
	}, oneItem()); err != nil {
		t.Fatalf("a negative menu order and IDs of 1 were refused: %v", err)
	}
	want := map[string]any{"title": "First", "menu_order": -1.0, "parent": 1.0, "featured_media": 1.0, "author": 1.0}
	if body := site.received()[0].Body; !reflect.DeepEqual(body, want) {
		t.Errorf("body = %#v, want %#v", body, want)
	}
}

// The ID list fields are text in the editor: IDs separated by commas, or an
// expression that gives a list or such text. n8n's picker had no list to
// offer here, so a multi-option box would have been empty.
func TestWordPressIDListsAreTextFields(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	definition, _ := registry.Get(nodes.WordPressNodeType, workflow.V(1))
	found := 0
	for _, parameter := range definition.Parameters {
		for _, field := range parameter.Fields {
			switch field.Key {
			case "categories", "tags", "author", "excludedCategories", "excludedTags":
				found++
				if field.Kind != node.PropertyString || !strings.Contains(field.Description, "commas") {
					t.Errorf("%s.%s is %s (%q), want text that takes comma-separated IDs", parameter.Key, field.Key, field.Kind, field.Description)
				}
			}
		}
	}
	if found != 9 {
		t.Errorf("found %d ID list fields, want 9 (categories and tags in both write collections, five listing options)", found)
	}

	site := newFakeWordPress(t, "")
	site.seed("posts", 1)
	if _, err := runWordPress(t, site, site.URL, map[string]any{
		"operation": "update", "postId": "1",
		"updateFields": map[string]any{"categories": "3, 7", "tags": wpExpr("{{ $json.tags }}")},
	}, workflow.NodeInput{"main": {{JSON: map[string]any{"tags": []any{4, 5}}}}}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if body := site.received()[0].Body; !reflect.DeepEqual(body, map[string]any{"categories": []any{3.0, 7.0}, "tags": []any{4.0, 5.0}}) {
		t.Errorf("body = %#v", body)
	}
	if _, err := runWordPress(t, site, site.URL, map[string]any{
		"operation": "getAll", "options": map[string]any{"author": "2, 3", "excludedCategories": wpExpr("{{ '8,9' }}"), "tags": "x"},
	}, oneItem()); err == nil || !strings.Contains(err.Error(), "options.tags must be IDs") {
		t.Errorf("a tag list of text gave %v, want it refused", err)
	}
}

// An error message is cut without splitting a character, however long the
// site's answer or the ID it quotes.
func TestWordPressCutsErrorTextOnACharacter(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	site.override = func(w http.ResponseWriter, _ wpCall) bool {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "x"+strings.Repeat("é", 400))
		return true
	}
	_, err := runWordPress(t, site, site.URL, map[string]any{"title": "x"}, oneItem())
	if err == nil || !utf8.ValidString(err.Error()) || !strings.HasSuffix(err.Error(), "é…") {
		t.Errorf("error = %q, want valid UTF-8 cut on a character", err)
	}
	_, err = runWordPress(t, site, site.URL, map[string]any{"operation": "get", "postId": "x" + strings.Repeat("ü", 80)}, oneItem())
	if err == nil || !utf8.ValidString(err.Error()) || !strings.Contains(err.Error(), "ü…") {
		t.Errorf("error = %q, want valid UTF-8 cut on a character", err)
	}
}

// WordPress leaves an entry the account may not read out of its page, so a page
// that comes short is the last one only when the page count says so.
func TestWordPressListsPastAPageThatHidesAnEntry(t *testing.T) {
	t.Parallel()
	site := newFakeWordPress(t, "")
	site.override = func(w http.ResponseWriter, call wpCall) bool {
		w.Header().Set("X-WP-TotalPages", "2")
		page := []map[string]any{{"id": 3}}
		if call.Query.Get("page") == "1" {
			page = []map[string]any{{"id": 1}, {"id": 2}}
		}
		wpAnswer(w, http.StatusOK, page)
		return true
	}
	items, err := runWordPress(t, site, site.URL, map[string]any{"operation": "getAll", "returnAll": true}, oneItem())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Errorf("listed %d entries, want the 3 of both pages", len(items))
	}
}
