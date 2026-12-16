package nodes_test

import (
	"context"
	"encoding/json"
	"errors"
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

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Reddit node against a stand-in for Reddit's OAuth API that records
// every request. The subreddits, users, IDs and texts here are this file's
// own.

const redditToken = "reddit-access-token"

type redditCall struct {
	Method, Path, UserAgent, Authorization, ContentType string
	Query, Form                                         url.Values
}

func (call redditCall) String() string { return call.Method + " " + call.Path }

type fakeReddit struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []redditCall
	answer func(call redditCall, index int) (int, any, http.Header)
}

func newFakeReddit(t *testing.T, answer func(call redditCall, index int) (int, any, http.Header)) *fakeReddit {
	t.Helper()
	fake := &fakeReddit{answer: answer}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := redditCall{
			Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.Query(),
			UserAgent: r.Header.Get("User-Agent"), Authorization: r.Header.Get("Authorization"),
			ContentType: r.Header.Get("Content-Type"),
		}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			form, err := url.ParseQuery(string(raw))
			if err != nil {
				t.Errorf("the fake received a body that is not a form: %s", raw)
			}
			call.Form = form
		}
		fake.mu.Lock()
		index := len(fake.calls)
		fake.calls = append(fake.calls, call)
		fake.mu.Unlock()
		status, body, headers := fake.answer(call, index)
		for key, values := range headers {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if text, isText := body.(string); isText {
			_, _ = w.Write([]byte(text))
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeReddit) received() []redditCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]redditCall(nil), fake.calls...)
}

// paths lists each call as METHOD path, and checks that every one carried
// the token and the User-Agent Reddit asks for.
func (fake *fakeReddit) paths(t *testing.T) []string {
	t.Helper()
	calls := fake.received()
	got := make([]string, 0, len(calls))
	for _, call := range calls {
		got = append(got, call.String())
		if call.Authorization != "Bearer "+redditToken {
			t.Errorf("%s carried Authorization %q, want the access token as a bearer token", call, call.Authorization)
		}
		if call.UserAgent != credentials.RedditUserAgent {
			t.Errorf("%s carried User-Agent %q, want %q", call, call.UserAgent, credentials.RedditUserAgent)
		}
	}
	return got
}

type redditRunOptions struct {
	input    workflow.NodeInput
	fields   map[string]string
	ctx      context.Context
	maxPages int
	scrub    func(string) string
}

func runReddit(t *testing.T, fake *fakeReddit, parameters map[string]any) (workflow.NodeOutput, *nodes.RedditWaits, error) {
	t.Helper()
	return runRedditWith(t, fake, parameters, redditRunOptions{})
}

func runRedditWith(t *testing.T, fake *fakeReddit, parameters map[string]any, options redditRunOptions) (workflow.NodeOutput, *nodes.RedditWaits, error) {
	t.Helper()
	if options.input == nil {
		options.input = oneItem()
	}
	if options.fields == nil {
		options.fields = map[string]string{"access_token": redditToken, "refresh_token": "reddit-refresh"}
	}
	if options.ctx == nil {
		options.ctx = context.Background()
	}
	executor, waits := nodes.NewRedditExecutorAt(sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://")), fake.server.URL)
	if options.maxPages > 0 {
		executor.SetMaxPages(options.maxPages)
	}
	resolver := chatCredentials{"cred": engine.Credential{
		Name: "Reddit", Type: nodes.RedditCredentialType, Fields: options.fields,
		AllowedDomains: []string{httptestHost(fake.server.URL)},
	}}
	output, err := executor.Execute(options.ctx,
		chatIR(nodes.RedditNodeType, nodes.RedditCredentialType, parameters), options.input,
		engine.Request{Credentials: resolver, ScrubSecrets: options.scrub})
	return output, waits, err
}

func redditJSON(output workflow.NodeOutput) []map[string]any {
	objects := []map[string]any{}
	for _, item := range output[0] {
		objects = append(objects, item.JSON)
	}
	return objects
}

// redditPage is one page of a listing: count entries of kind, named from
// first on, and the cursor to the next page ("" for the last).
func redditPage(kind string, first, count int, after string) map[string]any {
	children := make([]any, 0, count)
	for index := first; index < first+count; index++ {
		id := strconv.FormatInt(int64(index), 36)
		children = append(children, map[string]any{"kind": kind, "data": map[string]any{"id": id, "name": kind + "_" + id, "title": fmt.Sprintf("entry %d", index)}})
	}
	data := map[string]any{"children": children, "after": nil}
	if after != "" {
		data["after"] = after
	}
	return map[string]any{"kind": "Listing", "data": data}
}

// redditPostPage is Reddit's answer for a post: the post's listing and its
// comments', two comments and a "more" placeholder.
func redditPostPage() []any {
	return []any{
		map[string]any{"kind": "Listing", "data": map[string]any{"children": []any{
			map[string]any{"kind": "t3", "data": map[string]any{"id": "abc123", "title": "Weekly thread", "subreddit": "kilastest"}},
		}}},
		map[string]any{"kind": "Listing", "data": map[string]any{"children": []any{
			map[string]any{"kind": "t1", "data": map[string]any{"id": "c1", "body": "first"}},
			map[string]any{"kind": "t1", "data": map[string]any{"id": "c2", "body": "second"}},
			map[string]any{"kind": "more", "data": map[string]any{"count": 40, "children": []any{"c3", "c4"}}},
		}}},
	}
}

func redditSubmitted(call redditCall, _ int) (int, any, http.Header) {
	return http.StatusOK, map[string]any{"json": map[string]any{"errors": []any{}, "data": map[string]any{
		"url": "https://www.reddit.com/r/kilastest/comments/abc123/hello/", "id": "abc123", "name": "t3_abc123",
	}}}, nil
}

// --- Posts ------------------------------------------------------------------

// A text post is n8n's default operation: a form POST to /api/submit with
// the subreddit, the kind, the title and the text, and the post Reddit made
// as the output.
func TestRedditPostCreateSendsATextPostAsAForm(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, redditSubmitted)
	output, _, err := runReddit(t, fake, map[string]any{
		"subreddit": "r/kilastest", "title": "Hello", "text": "={{ 'from ' + $json.name }}",
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"POST /api/submit"}) {
		t.Fatalf("calls = %v", got)
	}
	call := fake.received()[0]
	if call.ContentType != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q, want a form", call.ContentType)
	}
	want := url.Values{"api_type": {"json"}, "sr": {"kilastest"}, "kind": {"self"}, "title": {"Hello"}, "text": {"from Ada"}}
	if !reflect.DeepEqual(call.Form, want) {
		t.Errorf("form = %v, want %v", call.Form, want)
	}
	if len(call.Query) != 0 {
		t.Errorf("query = %v, want the fields in the body alone", call.Query)
	}
	if got := redditJSON(output); len(got) != 1 || got[0]["name"] != "t3_abc123" || got[0]["id"] != "abc123" {
		t.Fatalf("output = %#v, want the post Reddit made", got)
	}
}

func TestRedditPostCreateSendsALinkPost(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, redditSubmitted)
	_, _, err := runReddit(t, fake, map[string]any{
		"resource": "post", "operation": "create", "subreddit": "kilastest", "kind": "link",
		"title": "A link", "url": "https://example.com/a", "resubmit": true, "text": "ignored",
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := url.Values{"api_type": {"json"}, "sr": {"kilastest"}, "kind": {"link"}, "title": {"A link"},
		"url": {"https://example.com/a"}, "resubmit": {"true"}}
	if got := fake.received()[0].Form; !reflect.DeepEqual(got, want) {
		t.Errorf("form = %v, want %v", got, want)
	}

	// A link post with no URL, an image post and a missing title are refused
	// before anything is sent.
	for _, parameters := range []map[string]any{
		{"subreddit": "kilastest", "kind": "link", "title": "x"},
		{"subreddit": "kilastest", "kind": "image", "title": "x", "url": "https://example.com/a.png"},
		{"subreddit": "kilastest", "title": "  "},
		{"subreddit": "../api", "title": "x"},
	} {
		before := len(fake.received())
		if _, _, err := runReddit(t, fake, parameters); err == nil {
			t.Errorf("%v ran, want it refused", parameters)
		}
		if len(fake.received()) != before {
			t.Errorf("%v sent a request", parameters)
		}
	}
}

// Reddit answers a refused submission with a 200 and an errors list; the
// node fails with Reddit's own code and words.
func TestRedditFormErrorsInAnOKAnswerFailTheItem(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(redditCall, int) (int, any, http.Header) {
		return http.StatusOK, map[string]any{"json": map[string]any{"errors": []any{
			[]any{"SUBREDDIT_NOEXIST", "that subreddit doesn't exist", "sr"},
			[]any{"NO_TEXT", "we need something here", "title"},
		}}}, nil
	})
	_, _, err := runReddit(t, fake, map[string]any{"subreddit": "kilastest", "title": "Hello"})
	if err == nil || !strings.Contains(err.Error(), "SUBREDDIT_NOEXIST, that subreddit doesn't exist (sr); and 1 more") ||
		!strings.Contains(err.Error(), "refused to create the post") {
		t.Fatalf("error = %v, want Reddit's first error and the count of the rest", err)
	}
	var detailed interface{ ItemErrorFields() map[string]any }
	if !errors.As(err, &detailed) || detailed.ItemErrorFields()["errorType"] != "SUBREDDIT_NOEXIST" {
		t.Fatalf("error fields = %v, want Reddit's code as the error type", detailed)
	}
}

func TestRedditPostGetAndDelete(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(call redditCall, _ int) (int, any, http.Header) {
		if call.Method == http.MethodGet {
			return http.StatusOK, redditPostPage(), nil
		}
		return http.StatusOK, map[string]any{}, nil
	})
	output, _, err := runReddit(t, fake, map[string]any{"operation": "get", "subreddit": "kilastest", "postId": "t3_ABC123"})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got := redditJSON(output); len(got) != 1 || got[0]["title"] != "Weekly thread" {
		t.Fatalf("get output = %#v, want the post's own data", got)
	}
	output, _, err = runReddit(t, fake, map[string]any{"operation": "delete", "postId": "abc123"})
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := redditJSON(output); !reflect.DeepEqual(got, []map[string]any{{"success": true}}) {
		t.Fatalf("delete output = %#v", got)
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"GET /r/kilastest/comments/abc123", "POST /api/del"}) {
		t.Fatalf("calls = %v", got)
	}
	if got := fake.received()[1].Form; !reflect.DeepEqual(got, url.Values{"id": {"t3_abc123"}}) {
		t.Fatalf("delete form = %v, want the post's fullname", got)
	}
}

// A listing is read a page at a time with Reddit's after cursor, each page
// asking for no more than is left of the limit, and the output is each
// entry's data.
func TestRedditPostGetAllPagesWithAfterToTheLimit(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(call redditCall, index int) (int, any, http.Header) {
		size, _ := strconv.Atoi(call.Query.Get("limit"))
		return http.StatusOK, redditPage("t3", index*100, size, fmt.Sprintf("t3_page%d", index+1)), nil
	})
	paired := &workflow.PairedItem{SourceNodeID: "schedule"}
	output, _, err := runRedditWith(t, fake, map[string]any{
		"operation": "getAll", "subreddit": "kilastest", "limit": 150, "filters": map[string]any{"category": "new"},
	}, redditRunOptions{input: workflow.NodeInput{"main": {{JSON: map[string]any{}, Paired: paired}}}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"GET /r/kilastest/new", "GET /r/kilastest/new"}) {
		t.Fatalf("calls = %v", got)
	}
	calls := fake.received()
	if calls[0].Query.Get("limit") != "100" || calls[0].Query.Has("after") {
		t.Errorf("first page query = %v, want limit 100 and no cursor", calls[0].Query)
	}
	if calls[1].Query.Get("limit") != "50" || calls[1].Query.Get("after") != "t3_page1" {
		t.Errorf("second page query = %v, want limit 50 after t3_page1", calls[1].Query)
	}
	got := redditJSON(output)
	if len(got) != 150 || got[0]["title"] != "entry 0" || got[149]["title"] != "entry 149" {
		t.Fatalf("output = %d items, want 150 in order", len(got))
	}
	if output[0][0].Paired != paired || output[0][149].Paired != paired {
		t.Errorf("items are not paired with the input item they came from")
	}
}

// Return All follows the cursor until Reddit gives none; a listing that never
// ends stops at the page bound with an error; with no category the
// subreddit's own listing is read.
func TestRedditListingReturnAllAndItsBound(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(_ redditCall, index int) (int, any, http.Header) {
		after := ""
		if index < 2 {
			after = fmt.Sprintf("t3_page%d", index+1)
		}
		return http.StatusOK, redditPage("t3", index*100, 100, after), nil
	})
	output, _, err := runReddit(t, fake, map[string]any{"operation": "getAll", "subreddit": "kilastest", "returnAll": true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := fake.paths(t); len(got) != 3 || got[0] != "GET /r/kilastest" {
		t.Fatalf("calls = %v, want three pages of the subreddit's own listing", got)
	}
	if len(output[0]) != 300 {
		t.Fatalf("output = %d items, want 300", len(output[0]))
	}

	endless := newFakeReddit(t, func(_ redditCall, index int) (int, any, http.Header) {
		return http.StatusOK, redditPage("t3", index*100, 100, fmt.Sprintf("t3_next%d", index)), nil
	})
	_, _, err = runRedditWith(t, endless, map[string]any{"operation": "getAll", "subreddit": "kilastest", "returnAll": true},
		redditRunOptions{maxPages: 3})
	if err == nil || !strings.Contains(err.Error(), "passed 3 pages") {
		t.Fatalf("error = %v, want the page bound named", err)
	}
	if len(endless.received()) != 3 {
		t.Fatalf("calls = %d, want the bound's 3", len(endless.received()))
	}

	// A cursor Reddit hands out twice ends the listing rather than looping.
	repeating := newFakeReddit(t, func(_ redditCall, index int) (int, any, http.Header) {
		return http.StatusOK, redditPage("t3", index*100, 100, "t3_same"), nil
	})
	output, _, err = runReddit(t, repeating, map[string]any{"operation": "getAll", "subreddit": "kilastest", "returnAll": true})
	if err != nil || len(repeating.received()) != 2 || len(output[0]) != 200 {
		t.Fatalf("repeated cursor: err %v, %d calls, %d items; want two pages read once", err, len(repeating.received()), len(output[0]))
	}
}

func TestRedditPostSearch(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(redditCall, int) (int, any, http.Header) {
		return http.StatusOK, redditPage("t3", 0, 2, ""), nil
	})
	if _, _, err := runReddit(t, fake, map[string]any{
		"operation": "search", "subreddit": "kilastest", "keyword": "go modules", "limit": 5,
		"additionalFields": map[string]any{"sort": "new"},
	}); err != nil {
		t.Fatalf("subreddit search: %v", err)
	}
	if _, _, err := runReddit(t, fake, map[string]any{
		"operation": "search", "location": "allReddit", "subreddit": "ignored", "keyword": "kilasflow", "returnAll": true,
	}); err != nil {
		t.Fatalf("all of Reddit: %v", err)
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"GET /r/kilastest/search", "GET /search"}) {
		t.Fatalf("calls = %v", got)
	}
	calls := fake.received()
	if want := (url.Values{"q": {"go modules"}, "sort": {"new"}, "restrict_sr": {"true"}, "limit": {"5"}}); !reflect.DeepEqual(calls[0].Query, want) {
		t.Errorf("subreddit search query = %v, want %v", calls[0].Query, want)
	}
	if want := (url.Values{"q": {"kilasflow"}, "limit": {"100"}}); !reflect.DeepEqual(calls[1].Query, want) {
		t.Errorf("all-Reddit query = %v, want %v", calls[1].Query, want)
	}
	if _, _, err := runReddit(t, fake, map[string]any{"operation": "search", "subreddit": "kilastest"}); err == nil {
		t.Error("a search with no keyword ran")
	}
	if _, _, err := runReddit(t, fake, map[string]any{"operation": "search", "subreddit": "kilastest", "keyword": "x",
		"additionalFields": map[string]any{"sort": "random"}}); err == nil {
		t.Error("a search with an unknown sort ran")
	}
}

// --- Comments ---------------------------------------------------------------

func TestRedditCommentsCreateReplyDeleteAndList(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(call redditCall, _ int) (int, any, http.Header) {
		switch call.Path {
		case "/api/comment":
			return http.StatusOK, map[string]any{"json": map[string]any{"errors": []any{}, "data": map[string]any{"things": []any{
				map[string]any{"kind": "t1", "data": map[string]any{"id": "c9", "body": call.Form.Get("text"), "parent_id": call.Form.Get("thing_id")}},
			}}}}, nil
		case "/api/del":
			return http.StatusOK, map[string]any{}, nil
		}
		return http.StatusOK, redditPostPage(), nil
	})
	output, _, err := runReddit(t, fake, map[string]any{"resource": "postComment", "postId": "abc123", "commentText": "Nice"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := redditJSON(output); got[0]["parent_id"] != "t3_abc123" || got[0]["body"] != "Nice" {
		t.Fatalf("create output = %#v, want the comment Reddit made", got)
	}
	if _, _, err := runReddit(t, fake, map[string]any{"resource": "postComment", "operation": "reply", "commentId": "t1_c1", "replyText": "Thanks"}); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if _, _, err := runReddit(t, fake, map[string]any{"resource": "postComment", "operation": "delete", "commentId": "c1"}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	output, _, err = runReddit(t, fake, map[string]any{"resource": "postComment", "operation": "getAll", "subreddit": "kilastest", "postId": "abc123", "limit": 5})
	if err != nil {
		t.Fatalf("getAll: %v", err)
	}
	if got := redditJSON(output); len(got) != 2 || got[0]["body"] != "first" || got[1]["body"] != "second" {
		t.Fatalf("getAll output = %#v, want the two comments and not the placeholder", got)
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, []string{"POST /api/comment", "POST /api/comment", "POST /api/del", "GET /r/kilastest/comments/abc123"}) {
		t.Fatalf("calls = %v", got)
	}
	calls := fake.received()
	if want := (url.Values{"api_type": {"json"}, "thing_id": {"t3_abc123"}, "text": {"Nice"}}); !reflect.DeepEqual(calls[0].Form, want) {
		t.Errorf("create form = %v", calls[0].Form)
	}
	if want := (url.Values{"api_type": {"json"}, "thing_id": {"t1_c1"}, "text": {"Thanks"}}); !reflect.DeepEqual(calls[1].Form, want) {
		t.Errorf("reply form = %v", calls[1].Form)
	}
	if want := (url.Values{"id": {"t1_c1"}}); !reflect.DeepEqual(calls[2].Form, want) {
		t.Errorf("delete form = %v", calls[2].Form)
	}
	if calls[3].Query.Get("limit") != "5" {
		t.Errorf("getAll query = %v, want the limit", calls[3].Query)
	}
	// A comment with no text is refused before it is sent.
	before := len(fake.received())
	if _, _, err := runReddit(t, fake, map[string]any{"resource": "postComment", "postId": "abc123"}); err == nil || len(fake.received()) != before {
		t.Errorf("an empty comment: err %v, %d calls", err, len(fake.received())-before)
	}
}

// --- Profile, subreddits and users -------------------------------------------

func TestRedditProfileDetails(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(call redditCall, _ int) (int, any, http.Header) {
		switch call.Path {
		case "/api/v1/me":
			return http.StatusOK, map[string]any{"name": "kilas_bot", "total_karma": 12, "features": map[string]any{"chat": true}}, nil
		case "/api/v1/me/karma":
			return http.StatusOK, map[string]any{"kind": "KarmaList", "data": []any{
				map[string]any{"sr": "golang", "comment_karma": 3}, map[string]any{"sr": "selfhosted", "comment_karma": 9},
			}}, nil
		case "/api/v1/me/prefs":
			return http.StatusOK, map[string]any{"lang": "en", "over_18": false}, nil
		case "/api/v1/me/trophies":
			return http.StatusOK, map[string]any{"kind": "TrophyList", "data": map[string]any{"trophies": []any{
				map[string]any{"kind": "t6", "data": map[string]any{"name": "Verified Email"}},
			}}}, nil
		}
		return http.StatusNotFound, map[string]any{"message": "Not Found", "error": 404}, nil
	})
	counts := map[string]int{"": 1, "identity": 1, "karma": 2, "prefs": 1, "trophies": 1}
	for _, details := range []string{"", "identity", "karma", "prefs", "trophies"} {
		parameters := map[string]any{"resource": "profile"}
		if details != "" {
			parameters["details"] = details
		}
		output, _, err := runReddit(t, fake, parameters)
		if err != nil {
			t.Fatalf("%q: %v", details, err)
		}
		if len(output[0]) != counts[details] {
			t.Errorf("%q: %d items, want %d", details, len(output[0]), counts[details])
		}
	}
	want := []string{"GET /api/v1/me", "GET /api/v1/me", "GET /api/v1/me/karma", "GET /api/v1/me/prefs", "GET /api/v1/me/trophies"}
	if got := fake.paths(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if _, _, err := runReddit(t, fake, map[string]any{"resource": "profile", "details": "friends"}); err == nil {
		t.Error("a profile detail the node does not read ran")
	}
}

func TestRedditSubredditsAndUsers(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(call redditCall, _ int) (int, any, http.Header) {
		switch call.Path {
		case "/r/kilastest/about":
			return http.StatusOK, map[string]any{"kind": "t5", "data": map[string]any{"display_name": "kilastest", "subscribers": 42}}, nil
		case "/r/kilastest/about/rules":
			return http.StatusOK, map[string]any{"rules": []any{map[string]any{"short_name": "Be kind"}, map[string]any{"short_name": "No spam"}}}, nil
		case "/api/trending_subreddits":
			return http.StatusOK, map[string]any{"subreddit_names": []any{"golang", "selfhosted"}}, nil
		case "/user/kilas_bot/about":
			return http.StatusOK, map[string]any{"kind": "t2", "data": map[string]any{"name": "kilas_bot"}}, nil
		}
		return http.StatusOK, redditPage("t5", 0, 3, ""), nil
	})
	check := func(parameters map[string]any, want int) []map[string]any {
		t.Helper()
		output, _, err := runReddit(t, fake, parameters)
		if err != nil {
			t.Fatalf("%v: %v", parameters, err)
		}
		if len(output[0]) != want {
			t.Fatalf("%v: %d items, want %d", parameters, len(output[0]), want)
		}
		return redditJSON(output)
	}
	if got := check(map[string]any{"resource": "subreddit", "subreddit": "kilastest"}, 1); got[0]["subscribers"] != float64(42) {
		t.Errorf("about = %#v, want the subreddit's data", got)
	}
	if got := check(map[string]any{"resource": "subreddit", "content": "rules", "subreddit": "kilastest"}, 2); got[1]["short_name"] != "No spam" {
		t.Errorf("rules = %#v, want one item for each rule", got)
	}
	if got := check(map[string]any{"resource": "subreddit", "operation": "getAll", "trending": true}, 2); got[0]["name"] != "golang" {
		t.Errorf("trending = %#v, want one item for each name", got)
	}
	check(map[string]any{"resource": "subreddit", "operation": "getAll", "filters": map[string]any{"keyword": "automation"}, "limit": 3}, 3)
	check(map[string]any{"resource": "subreddit", "operation": "getAll"}, 3)
	if got := check(map[string]any{"resource": "user", "username": "u/kilas_bot"}, 1); got[0]["name"] != "kilas_bot" {
		t.Errorf("user about = %#v", got)
	}
	check(map[string]any{"resource": "user", "username": "kilas_bot", "details": "submitted", "returnAll": true}, 3)
	check(map[string]any{"resource": "user", "username": "kilas_bot", "details": "comments", "limit": 2}, 2)

	want := []string{
		"GET /r/kilastest/about", "GET /r/kilastest/about/rules", "GET /api/trending_subreddits",
		"GET /subreddits/search", "GET /subreddits/popular", "GET /user/kilas_bot/about",
		"GET /user/kilas_bot/submitted", "GET /user/kilas_bot/comments",
	}
	if got := fake.paths(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	calls := fake.received()
	if calls[3].Query.Get("q") != "automation" || calls[3].Query.Get("limit") != "3" {
		t.Errorf("subreddit search query = %v", calls[3].Query)
	}
	if calls[7].Query.Get("limit") != "2" {
		t.Errorf("user comments query = %v", calls[7].Query)
	}
	for _, parameters := range []map[string]any{
		{"resource": "user", "username": "a/b"},
		{"resource": "user", "username": "kilas_bot", "details": "saved"},
		{"resource": "subreddit", "content": "wiki", "subreddit": "kilastest"},
	} {
		if _, _, err := runReddit(t, fake, parameters); err == nil {
			t.Errorf("%v ran, want it refused", parameters)
		}
	}
}

// --- Rate limits, errors and cancellation ------------------------------------

// A 429 is sent again after the reset Reddit's headers give; one that stays
// rate limited fails, naming the retries.
func TestRedditRetriesARateLimitAfterTheReset(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(_ redditCall, index int) (int, any, http.Header) {
		if index == 0 {
			return http.StatusTooManyRequests, map[string]any{"message": "Too Many Requests", "error": 429},
				http.Header{"X-Ratelimit-Remaining": {"0.0"}, "X-Ratelimit-Used": {"100"}, "X-Ratelimit-Reset": {"7"}}
		}
		return http.StatusOK, map[string]any{"name": "kilas_bot"}, http.Header{"X-Ratelimit-Remaining": {"99.0"}, "X-Ratelimit-Reset": {"420"}}
	})
	output, waits, err := runReddit(t, fake, map[string]any{"resource": "profile"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := waits.All(); !reflect.DeepEqual(got, []time.Duration{7 * time.Second}) {
		t.Fatalf("waits = %v, want the 7 seconds Reddit named", got)
	}
	if len(fake.received()) != 2 || redditJSON(output)[0]["name"] != "kilas_bot" {
		t.Fatalf("calls = %d, output %#v", len(fake.received()), redditJSON(output))
	}

	stuck := newFakeReddit(t, func(_ redditCall, index int) (int, any, http.Header) {
		header := http.Header{}
		if index == 1 {
			header.Set("X-Ratelimit-Reset", "9000")
		}
		return http.StatusTooManyRequests, map[string]any{"message": "Too Many Requests", "error": 429}, header
	})
	_, waits, err = runReddit(t, stuck, map[string]any{"resource": "profile"})
	if err == nil || !strings.Contains(err.Error(), "still rate limited after 3 retries") {
		t.Fatalf("error = %v, want the retries named", err)
	}
	// Without a reset the fallbacks are waited; a reset past the cap is
	// held to it.
	if got := waits.All(); !reflect.DeepEqual(got, []time.Duration{2 * time.Second, 60 * time.Second, 10 * time.Second}) {
		t.Fatalf("waits = %v", got)
	}
	if len(stuck.received()) != 4 {
		t.Fatalf("calls = %d, want the first and three retries", len(stuck.received()))
	}
}

// A page that spends the allowance makes the next request wait for the reset
// instead of being refused.
func TestRedditWaitsForTheResetOnceTheAllowanceIsSpent(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(_ redditCall, index int) (int, any, http.Header) {
		if index == 0 {
			return http.StatusOK, redditPage("t3", 0, 100, "t3_next"), http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"30"}}
		}
		return http.StatusOK, redditPage("t3", 100, 10, ""), http.Header{"X-Ratelimit-Remaining": {"99"}, "X-Ratelimit-Reset": {"600"}}
	})
	output, waits, err := runReddit(t, fake, map[string]any{"operation": "getAll", "subreddit": "kilastest", "returnAll": true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := waits.All(); !reflect.DeepEqual(got, []time.Duration{30 * time.Second}) {
		t.Fatalf("waits = %v, want the reset before the second page only", got)
	}
	if len(output[0]) != 110 {
		t.Fatalf("output = %d items, want 110", len(output[0]))
	}
}

// A refusal carries Reddit's explanation, never the token, and a refusal with
// nothing to say is explained for the status.
func TestRedditErrorsCarryRedditsWordsWithoutSecrets(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(call redditCall, _ int) (int, any, http.Header) {
		switch call.Path {
		case "/r/hidden/about":
			return http.StatusForbidden, map[string]any{"reason": "private", "message": "Forbidden", "error": 403}, nil
		case "/r/echo/about":
			return http.StatusBadRequest, map[string]any{"message": "bad token " + redditToken}, nil
		}
		return http.StatusUnauthorized, "", nil
	})
	scrub := func(text string) string { return strings.ReplaceAll(text, redditToken, "[redacted]") }
	_, _, err := runRedditWith(t, fake, map[string]any{"resource": "subreddit", "subreddit": "hidden"}, redditRunOptions{scrub: scrub})
	if err == nil || !strings.Contains(err.Error(), "Reddit answered 403 to read the subreddit: Forbidden: private") {
		t.Fatalf("403 error = %v", err)
	}
	var detailed interface{ ItemErrorFields() map[string]any }
	if !errors.As(err, &detailed) || detailed.ItemErrorFields()["httpCode"] != "403" {
		t.Fatalf("error fields = %v, want httpCode 403", detailed)
	}
	_, _, err = runRedditWith(t, fake, map[string]any{"resource": "subreddit", "subreddit": "echo"}, redditRunOptions{scrub: scrub})
	if err == nil || strings.Contains(err.Error(), redditToken) || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("echoed error = %v, want the token scrubbed", err)
	}
	_, _, err = runRedditWith(t, fake, map[string]any{"resource": "subreddit", "subreddit": "gone"}, redditRunOptions{scrub: scrub})
	if err == nil || !strings.Contains(err.Error(), "press Connect again") {
		t.Fatalf("401 error = %v, want the reconnect named", err)
	}
}

func TestRedditNeedsAConnectedCredentialAndAStillLiveRun(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(redditCall, int) (int, any, http.Header) {
		return http.StatusOK, map[string]any{"name": "kilas_bot"}, nil
	})
	_, _, err := runRedditWith(t, fake, map[string]any{"resource": "profile"}, redditRunOptions{fields: map[string]string{"clientId": "app"}})
	if err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("error = %v, want the credential named as not connected", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = runRedditWith(t, fake, map[string]any{"resource": "profile"}, redditRunOptions{ctx: ctx})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want the cancellation", err)
	}
	if len(fake.received()) != 0 {
		t.Fatalf("calls = %d, want none", len(fake.received()))
	}

	// A run cancelled while it waits out a rate limit stops there.
	limited := newFakeReddit(t, func(redditCall, int) (int, any, http.Header) {
		return http.StatusTooManyRequests, map[string]any{}, http.Header{"X-Ratelimit-Reset": {"5"}}
	})
	ctx, cancel = context.WithCancel(context.Background())
	executor, _ := nodes.NewRedditExecutorAt(sheetsPolicy(t, strings.TrimPrefix(limited.server.URL, "http://")), limited.server.URL)
	resolver := chatCredentials{"cred": engine.Credential{
		Name: "Reddit", Type: nodes.RedditCredentialType, Fields: map[string]string{"access_token": redditToken},
		AllowedDomains: []string{httptestHost(limited.server.URL)},
	}}
	cancel()
	_, err = executor.Execute(ctx, chatIR(nodes.RedditNodeType, nodes.RedditCredentialType, map[string]any{"resource": "profile"}),
		oneItem(), engine.Request{Credentials: resolver})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want the cancellation", err)
	}
}

// The credential's host scope holds: a credential not allowed to reach the
// API is never placed on a request.
func TestRedditKeepsTheTokenInsideTheCredentialsScope(t *testing.T) {
	t.Parallel()
	fake := newFakeReddit(t, func(redditCall, int) (int, any, http.Header) {
		return http.StatusOK, map[string]any{}, nil
	})
	executor, _ := nodes.NewRedditExecutorAt(sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://")), fake.server.URL)
	resolver := chatCredentials{"cred": engine.Credential{
		Name: "Reddit", Type: nodes.RedditCredentialType, Fields: map[string]string{"access_token": redditToken},
		AllowedDomains: []string{"oauth.reddit.com"},
	}}
	_, err := executor.Execute(context.Background(), chatIR(nodes.RedditNodeType, nodes.RedditCredentialType, map[string]any{"resource": "profile"}),
		oneItem(), engine.Request{Credentials: resolver})
	if err == nil || len(fake.received()) != 0 {
		t.Fatalf("err %v, %d calls; want the request refused before it was sent", err, len(fake.received()))
	}
}

func TestRedditNodeRefusesWhatItDoesNotRun(t *testing.T) {
	t.Parallel()
	registry := aiRegistry(t)
	definition, found := registry.Get(nodes.RedditNodeType, workflow.V(1))
	if !found {
		t.Fatal("the Reddit node is not registered")
	}
	for _, parameters := range []map[string]any{
		{"resource": "post", "operation": "reply"},
		{"resource": "user", "operation": "getAll"},
		{"resource": "comment"},
	} {
		if err := definition.Validate(workflow.Node{Type: nodes.RedditNodeType, Parameters: parameters}); err == nil {
			t.Errorf("%v validated", parameters)
		}
	}
	for _, parameters := range []map[string]any{
		{}, {"resource": "postComment", "operation": "reply"}, {"resource": "={{ $json.resource }}"},
		{"resource": "user"}, {"resource": "subreddit", "operation": "getAll"},
	} {
		if err := definition.Validate(workflow.Node{Type: nodes.RedditNodeType, Parameters: parameters}); err != nil {
			t.Errorf("%v: %v", parameters, err)
		}
	}
}
