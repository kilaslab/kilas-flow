package nodes_test

import (
	"bytes"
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

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// fakeYouTube is a stand-in for the YouTube Data API: it records every request
// whole (method, path, query, headers, raw body) and answers with the handler
// a test registers for "METHOD path".
type fakeYouTube struct {
	t      *testing.T
	server *httptest.Server

	mu       sync.Mutex
	requests []youTubeRequest
	routes   map[string]func(youTubeRequest) youTubeAnswer
	// sleeps are the waits the node asked for before an upload retry; the
	// fake answers them at once.
	sleeps []time.Duration
}

type youTubeRequest struct {
	Method string
	Path   string
	Query  url.Values
	Header http.Header
	Body   []byte
}

// JSON decodes the request's body.
func (request youTubeRequest) JSON(t *testing.T) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(request.Body, &decoded); err != nil {
		t.Fatalf("%s %s: body is not a JSON object: %q", request.Method, request.Path, request.Body)
	}
	return decoded
}

type youTubeAnswer struct {
	status int
	header map[string]string
	body   any
	// drop closes the connection without an answer.
	drop bool
}

func answerJSON(status int, body any) youTubeAnswer { return youTubeAnswer{status: status, body: body} }

func newFakeYouTube(t *testing.T) *fakeYouTube {
	t.Helper()
	fake := &fakeYouTube{t: t, routes: map[string]func(youTubeRequest) youTubeAnswer{}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	t.Cleanup(nodes.SetYouTubeAPIRootsForTest(fake.server.URL+"/youtube/v3", fake.server.URL+"/upload/youtube/v3", 8))
	t.Cleanup(nodes.SetYouTubeSleepForTest(func(wait time.Duration) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		fake.sleeps = append(fake.sleeps, wait)
	}))
	return fake
}

func (fake *fakeYouTube) waits() []time.Duration {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]time.Duration{}, fake.sleeps...)
}

func (fake *fakeYouTube) on(route string, answer func(youTubeRequest) youTubeAnswer) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.routes[route] = answer
}

func (fake *fakeYouTube) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	request := youTubeRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone(), Body: body}
	fake.mu.Lock()
	fake.requests = append(fake.requests, request)
	handler := fake.routes[r.Method+" "+r.URL.Path]
	fake.mu.Unlock()
	if handler == nil {
		fake.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
		return
	}
	answer := handler(request)
	if answer.drop {
		panic(http.ErrAbortHandler)
	}
	for key, value := range answer.header {
		w.Header().Set(key, value)
	}
	if answer.body != nil {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(answer.status)
	if answer.body != nil {
		_ = json.NewEncoder(w).Encode(answer.body)
	}
}

func (fake *fakeYouTube) recorded() []youTubeRequest {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]youTubeRequest{}, fake.requests...)
}

func (fake *fakeYouTube) request(store engine.BinaryStore) engine.Request {
	return engine.Request{
		Credentials: googleCreds{typ: nodes.YouTubeCredentialType, host: httptestHost(fake.server.URL)},
		Workflow:    expression.WorkflowContext{Timezone: "Asia/Jakarta"},
		Binaries:    store,
	}
}

func (fake *fakeYouTube) run(t *testing.T, parameters map[string]any, items ...workflow.Item) ([]workflow.Item, error) {
	t.Helper()
	return fake.runWith(t, fake.request(nil), parameters, items...)
}

func (fake *fakeYouTube) runWith(t *testing.T, request engine.Request, parameters map[string]any, items ...workflow.Item) ([]workflow.Item, error) {
	t.Helper()
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	executor := nodes.NewYouTubeExecutor(policy)
	if len(items) == 0 {
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	ir := workflow.IRNode{
		ID: "yt", Name: "YouTube", Type: nodes.YouTubeNodeType, TypeVersion: workflow.V(1),
		Parameters:  parameters,
		Credentials: map[string]string{nodes.YouTubeCredentialType: "cred"},
	}
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": items}, request)
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

// wantQuery fails unless the request's query is exactly want.
func wantQuery(t *testing.T, request youTubeRequest, want map[string]string) {
	t.Helper()
	got := map[string]string{}
	for key, values := range request.Query {
		got[key] = strings.Join(values, "|")
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s %s query = %v, want %v", request.Method, request.Path, got, want)
	}
}

// wantBody fails unless the request's JSON body is exactly want.
func wantBody(t *testing.T, request youTubeRequest, want string) {
	t.Helper()
	var expected any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("bad expectation %s: %v", want, err)
	}
	var got any
	if err := json.Unmarshal(request.Body, &got); err != nil {
		t.Fatalf("%s %s: body %q is not JSON", request.Method, request.Path, request.Body)
	}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("%s %s body = %s, want %s", request.Method, request.Path, request.Body, want)
	}
}

func youTubeItems(prefix string, count int) []any {
	items := make([]any, 0, count)
	for index := 0; index < count; index++ {
		items = append(items, map[string]any{"id": fmt.Sprintf("%s%d", prefix, index)})
	}
	return items
}

const allVideoParts = "contentDetails,id,liveStreamingDetails,localizations,player,recordingDetails,snippet,statistics,status,topicDetails"

// --- Videos -----------------------------------------------------------------------

func TestYouTubeVideoGetAsksForEveryPartAndAnswersEachVideo(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("GET /youtube/v3/videos", func(request youTubeRequest) youTubeAnswer {
		if request.Query.Get("id") == "missing" {
			return answerJSON(http.StatusOK, map[string]any{"kind": "youtube#videoListResponse", "items": []any{}})
		}
		return answerJSON(http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "v1", "snippet": map[string]any{"title": "Launch"}}}})
	})

	items, err := fake.run(t, map[string]any{
		"resource": "video", "operation": "get", "videoId": "v1", "part": []any{"*"},
		"options": map[string]any{"onBehalfOfContentOwner": "owner7"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 1 || items[0].JSON["id"] != "v1" {
		t.Fatalf("items = %#v", items)
	}
	request := fake.recorded()[0]
	wantQuery(t, request, map[string]string{"part": allVideoParts, "id": "v1", "onBehalfOfContentOwner": "owner7"})
	if request.Header.Get("Authorization") != "Bearer token" || len(request.Body) != 0 {
		t.Errorf("auth = %q, body = %q", request.Header.Get("Authorization"), request.Body)
	}

	// Parts as an expression leaves them: text separated by commas.
	if _, err := fake.run(t, map[string]any{"resource": "video", "operation": "get", "videoId": "v1", "part": "snippet, statistics"}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[1], map[string]string{"part": "snippet,statistics", "id": "v1"})

	// A video YouTube does not list answers no items, as n8n's does.
	items, err = fake.run(t, map[string]any{"resource": "video", "operation": "get", "videoId": "missing"})
	if err != nil || len(items) != 0 {
		t.Fatalf("missing video: items = %#v, err = %v", items, err)
	}
}

func TestYouTubeVideoGetManySearchesTheAccountsOwnVideosUnlessFiltered(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("GET /youtube/v3/search", func(request youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusOK, map[string]any{"items": youTubeItems("s", 3)})
	})

	items, err := fake.run(t, map[string]any{"resource": "video"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	wantQuery(t, fake.recorded()[0], map[string]string{"part": "snippet", "type": "video", "forMine": "true", "maxResults": "25"})

	_, err = fake.run(t, map[string]any{
		"resource": "video", "operation": "getAll", "limit": 10.0,
		"filters": map[string]any{
			"channelId": "UC1", "q": "launch day", "publishedAfter": "2026-12-01T08:00:00",
			"publishedBefore": "2026-12-10T00:00:00Z", "videoSyndicated": true, "forDeveloper": false, "videoType": "any",
		},
		"options": map[string]any{"order": "date", "safeSearch": "strict"},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	// 08:00 in the workflow's zone (Asia/Jakarta, UTC+7) is 01:00 UTC.
	wantQuery(t, fake.recorded()[1], map[string]string{
		"part": "snippet", "type": "video", "maxResults": "10", "channelId": "UC1", "q": "launch day",
		"publishedAfter": "2026-12-01T01:00:00Z", "publishedBefore": "2026-12-10T00:00:00Z",
		"videoSyndicated": "true", "forDeveloper": "false", "videoType": "any", "order": "date", "safeSearch": "strict",
	})

	// n8n drops forMine for any filter present, an empty one included.
	if _, err := fake.run(t, map[string]any{"resource": "video", "filters": map[string]any{"q": ""}, "limit": 5.0}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[2], map[string]string{"part": "snippet", "type": "video", "maxResults": "5"})
}

func TestYouTubeGetManyPagesUpToTheLimitAndForReturnAll(t *testing.T) {
	fake := newFakeYouTube(t)
	// Three pages of 50, 50 and 7, chained by page tokens.
	pages := map[string]struct {
		items []any
		next  string
	}{
		"":   {youTubeItems("a", 50), "p2"},
		"p2": {youTubeItems("b", 50), "p3"},
		"p3": {youTubeItems("c", 7), ""},
	}
	fake.on("GET /youtube/v3/search", func(request youTubeRequest) youTubeAnswer {
		page := pages[request.Query.Get("pageToken")]
		size, _ := strconv.Atoi(request.Query.Get("maxResults"))
		items := page.items
		if size < len(items) {
			items = items[:size]
		}
		return answerJSON(http.StatusOK, map[string]any{"items": items, "nextPageToken": page.next})
	})

	items, err := fake.run(t, map[string]any{"resource": "video", "operation": "getAll", "limit": 70.0})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 70 || items[69].JSON["id"] != "b19" {
		t.Fatalf("limit 70: %d items, last %v", len(items), items[len(items)-1].JSON)
	}
	calls := fake.recorded()
	if len(calls) != 2 || calls[0].Query.Get("maxResults") != "50" || calls[0].Query.Has("pageToken") ||
		calls[1].Query.Get("maxResults") != "20" || calls[1].Query.Get("pageToken") != "p2" {
		t.Fatalf("limit 70 asked %d pages: %v / %v", len(calls), calls[0].Query, calls[len(calls)-1].Query)
	}

	items, err = fake.run(t, map[string]any{"resource": "video", "operation": "getAll", "returnAll": true, "limit": 3.0})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 107 || items[106].JSON["id"] != "c6" {
		t.Fatalf("return all: %d items", len(items))
	}
	calls = fake.recorded()[2:]
	if len(calls) != 3 || calls[2].Query.Get("pageToken") != "p3" {
		t.Fatalf("return all asked %d pages", len(calls))
	}
	for _, call := range calls {
		if call.Query.Get("maxResults") != "50" {
			t.Errorf("return all asked maxResults=%s, want 50", call.Query.Get("maxResults"))
		}
	}

	// A limit beyond what there is ends with the last page.
	if items, err = fake.run(t, map[string]any{"resource": "video", "limit": 500.0}); err != nil || len(items) != 107 {
		t.Fatalf("limit 500: %d items, %v", len(items), err)
	}
	for _, bad := range []any{0.0, -1.0, 2.5, "many"} {
		if _, err := fake.run(t, map[string]any{"resource": "video", "limit": bad}); err == nil || !strings.Contains(err.Error(), "Limit") {
			t.Errorf("limit %v: error = %v", bad, err)
		}
	}
}

func TestYouTubeListStopsWhenAPageTokenRepeats(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("GET /youtube/v3/playlists", func(youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusOK, map[string]any{"items": youTubeItems("p", 2), "nextPageToken": "same"})
	})
	items, err := fake.run(t, map[string]any{"resource": "playlist", "operation": "getAll", "returnAll": true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := len(fake.recorded()); calls != 2 || len(items) != 4 {
		t.Fatalf("%d calls, %d items; want the loop broken on the repeated token", calls, len(items))
	}
}

func TestYouTubeVideoSearchRefusesRelatedToVideoWithForDeveloper(t *testing.T) {
	fake := newFakeYouTube(t)
	_, err := fake.run(t, map[string]any{"resource": "video", "filters": map[string]any{"relatedToVideoId": "v1", "forDeveloper": false}})
	if err == nil || !strings.Contains(err.Error(), "relatedToVideoId") {
		t.Fatalf("error = %v", err)
	}
	if len(fake.recorded()) != 0 {
		t.Error("a request was sent")
	}
}

// videoWithStatus answers videos.list for one video with the given status and
// a snippet of its own.
func videoWithStatus(status map[string]any) func(youTubeRequest) youTubeAnswer {
	return func(youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "v1", "status": status, "snippet": map[string]any{
			"title": "Old title", "categoryId": "10", "channelId": "UC1", "description": "Old words", "tags": []any{"old"}, "defaultAudioLanguage": "id",
		}}}})
	}
}

func TestYouTubeVideoUpdateSendsOnlyThePartsItHasSomethingFor(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("PUT /youtube/v3/videos", func(request youTubeRequest) youTubeAnswer {
		video := request.JSON(t)
		video["kind"] = "youtube#video"
		return answerJSON(http.StatusOK, video)
	})
	fake.on("GET /youtube/v3/videos", videoWithStatus(map[string]any{
		"uploadStatus": "processed", "privacyStatus": "private", "license": "youtube", "embeddable": true,
		"publicStatsViewable": false, "madeForKids": false, "selfDeclaredMadeForKids": false,
	}))

	items, err := fake.run(t, map[string]any{
		"resource": "video", "operation": "update", "videoId": "v1", "title": "New title", "categoryId": "22", "regionCode": "ID",
		"updateFields": map[string]any{
			"description": "Line one\n{{not an expression}}", "tags": "launch, kilas ,, flow", "privacyStatus": "unlisted",
			"embeddable": false, "publishAt": "2026-12-20T09:00:00+07:00", "recordingDate": "2026-12-01", "defaultLanguage": "id",
			"license": "creativeCommon", "onBehalfOfContentOwner": "owner7",
		},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	// The status part is completed with what the update does not set, read
	// from the video first.
	wantQuery(t, fake.recorded()[0], map[string]string{"part": "snippet,status", "id": "v1", "onBehalfOfContentOwner": "owner7"})
	request := fake.recorded()[1]
	wantQuery(t, request, map[string]string{"part": "snippet,status,recordingDetails", "onBehalfOfContentOwner": "owner7"})
	wantBody(t, request, `{
		"id": "v1",
		"snippet": {"title": "New title", "categoryId": "22", "description": "Line one\n{{not an expression}}",
			"tags": ["launch", "kilas", "flow"], "defaultLanguage": "id", "defaultAudioLanguage": "id"},
		"status": {"privacyStatus": "unlisted", "license": "creativeCommon", "embeddable": false, "publishAt": "2026-12-20T02:00:00Z",
			"publicStatsViewable": false, "selfDeclaredMadeForKids": false},
		"recordingDetails": {"recordingDate": "2026-11-30T17:00:00Z"}
	}`)
	if request.Header.Get("Content-Type") != "application/json" || items[0].JSON["kind"] != "youtube#video" {
		t.Errorf("content type %q, items %#v", request.Header.Get("Content-Type"), items)
	}

	// Title and category alone touch the snippet only: an empty status part
	// would reset the video's privacy. YouTube clears a description and tags
	// that the snippet leaves out.
	if _, err := fake.run(t, map[string]any{"resource": "video", "operation": "update", "videoId": "v1", "title": "T", "categoryId": "22"}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[2], map[string]string{"part": "snippet", "id": "v1"})
	wantQuery(t, fake.recorded()[3], map[string]string{"part": "snippet"})
	wantBody(t, fake.recorded()[3], `{"id": "v1", "snippet": {"title": "T", "categoryId": "22", "description": "Old words", "tags": ["old"], "defaultAudioLanguage": "id"}}`)

	// A field that is set and empty is cleared.
	if _, err := fake.run(t, map[string]any{"resource": "video", "operation": "update", "videoId": "v1", "title": "T", "categoryId": "22",
		"updateFields": map[string]any{"description": ""}}); err != nil {
		t.Fatal(err)
	}
	wantBody(t, fake.recorded()[5], `{"id": "v1", "snippet": {"title": "T", "categoryId": "22", "tags": ["old"], "defaultAudioLanguage": "id"}}`)

	for name, parameters := range map[string]map[string]any{
		"no category": {"resource": "video", "operation": "update", "videoId": "v1", "title": "T"},
		"no title":    {"resource": "video", "operation": "update", "videoId": "v1", "categoryId": "22"},
		"no video":    {"resource": "video", "operation": "update", "title": "T", "categoryId": "22"},
		"bad date":    {"resource": "video", "operation": "update", "videoId": "v1", "title": "T", "categoryId": "22", "updateFields": map[string]any{"publishAt": "next week"}},
	} {
		if _, err := fake.run(t, parameters); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if calls := len(fake.recorded()); calls != 6 {
		t.Errorf("%d requests, want none for the refused updates", calls-6)
	}
}

// A status field set without privacyStatus would have YouTube reset the
// video's privacy to its default: the update reads the video first and sends
// its current privacy, and the other status settings it does not name, with
// the change.
func TestYouTubeVideoUpdateKeepsThePrivacyItDoesNotSet(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("PUT /youtube/v3/videos", func(request youTubeRequest) youTubeAnswer { return answerJSON(http.StatusOK, request.JSON(t)) })
	fake.on("GET /youtube/v3/videos", videoWithStatus(map[string]any{
		"uploadStatus": "processed", "privacyStatus": "private", "license": "creativeCommon", "embeddable": true,
		"publicStatsViewable": true, "publishAt": "2027-01-05T02:00:00Z", "madeForKids": true, "selfDeclaredMadeForKids": true,
		"containsSyntheticMedia": false,
	}))

	if _, err := fake.run(t, map[string]any{
		"resource": "video", "operation": "update", "videoId": "v1", "title": "T", "categoryId": "22",
		"updateFields": map[string]any{"embeddable": false},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 2 || calls[0].Method != http.MethodGet || calls[1].Method != http.MethodPut {
		t.Fatalf("requests = %d, want the video read and then the update", len(calls))
	}
	wantQuery(t, calls[0], map[string]string{"part": "snippet,status", "id": "v1"})
	wantQuery(t, calls[1], map[string]string{"part": "snippet,status"})
	wantBody(t, calls[1], `{"id": "v1", "snippet": {"title": "T", "categoryId": "22", "description": "Old words", "tags": ["old"], "defaultAudioLanguage": "id"},
		"status": {"privacyStatus": "private", "embeddable": false, "license": "creativeCommon", "publicStatsViewable": true,
			"publishAt": "2027-01-05T02:00:00Z", "selfDeclaredMadeForKids": true, "containsSyntheticMedia": false}}`)

	// Made public, a scheduled publish time is not carried over: YouTube
	// schedules only private videos.
	if _, err := fake.run(t, map[string]any{
		"resource": "video", "operation": "update", "videoId": "v1", "title": "T", "categoryId": "22",
		"updateFields": map[string]any{"privacyStatus": "public"},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	wantBody(t, fake.recorded()[3], `{"id": "v1", "snippet": {"title": "T", "categoryId": "22", "description": "Old words", "tags": ["old"], "defaultAudioLanguage": "id"},
		"status": {"privacyStatus": "public", "embeddable": true, "license": "creativeCommon", "publicStatsViewable": true,
			"selfDeclaredMadeForKids": true, "containsSyntheticMedia": false}}`)

	// A video YouTube does not list is not updated.
	fake.on("GET /youtube/v3/videos", func(youTubeRequest) youTubeAnswer { return answerJSON(http.StatusOK, map[string]any{"items": []any{}}) })
	_, err := fake.run(t, map[string]any{
		"resource": "video", "operation": "update", "videoId": "gone", "title": "T", "categoryId": "22",
		"updateFields": map[string]any{"license": "youtube"},
	})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("error = %v", err)
	}
	if calls := len(fake.recorded()); calls != 5 {
		t.Errorf("%d requests, want the read alone for a missing video", calls-4)
	}
}

func TestYouTubeVideoDeleteAndRateSendTheIDsAsYouTubeReadsThem(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("DELETE /youtube/v3/videos", func(youTubeRequest) youTubeAnswer { return youTubeAnswer{status: http.StatusNoContent} })
	fake.on("POST /youtube/v3/videos/rate", func(youTubeRequest) youTubeAnswer { return youTubeAnswer{status: http.StatusNoContent} })

	items, err := fake.run(t, map[string]any{"resource": "video", "operation": "delete", "videoId": "v1", "options": map[string]any{"onBehalfOfContentOwner": "owner7"}})
	if err != nil || len(items) != 1 || items[0].JSON["success"] != true {
		t.Fatalf("delete: items = %#v, err = %v", items, err)
	}
	wantQuery(t, fake.recorded()[0], map[string]string{"id": "v1", "onBehalfOfContentOwner": "owner7"})

	items, err = fake.run(t, map[string]any{"resource": "video", "operation": "rate", "videoId": "v1", "rating": "like"})
	if err != nil || items[0].JSON["success"] != true {
		t.Fatalf("rate: items = %#v, err = %v", items, err)
	}
	wantQuery(t, fake.recorded()[1], map[string]string{"id": "v1", "rating": "like"})
	for _, request := range fake.recorded() {
		if len(request.Body) != 0 {
			t.Errorf("%s %s sent a body: %q", request.Method, request.Path, request.Body)
		}
	}
	for _, rating := range []any{nil, "", "love"} {
		if _, err := fake.run(t, map[string]any{"resource": "video", "operation": "rate", "videoId": "v1", "rating": rating}); err == nil {
			t.Errorf("rating %v: no error", rating)
		}
	}
	// A step that stores no rating shows Like, and does that.
	unset := newFakeYouTube(t)
	unset.on("POST /youtube/v3/videos/rate", func(youTubeRequest) youTubeAnswer { return youTubeAnswer{status: http.StatusNoContent} })
	if _, err := unset.run(t, map[string]any{"resource": "video", "operation": "rate", "videoId": "v1"}); err != nil {
		t.Errorf("no rating stored: %v", err)
	} else {
		wantQuery(t, unset.recorded()[0], map[string]string{"id": "v1", "rating": "like"})
	}
	if _, err := fake.run(t, map[string]any{"resource": "video", "operation": "delete", "videoId": "  "}); err == nil || !strings.Contains(err.Error(), "videoId") {
		t.Errorf("blank video ID: %v", err)
	}
	if len(fake.recorded()) != 2 {
		t.Errorf("%d requests, want only the two that were valid", len(fake.recorded()))
	}
}

// Expressions resolve per item, so two items delete two videos, each output
// paired with the item that named it.
func TestYouTubeResolvesExpressionsPerItem(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("DELETE /youtube/v3/videos", func(youTubeRequest) youTubeAnswer { return youTubeAnswer{status: http.StatusNoContent} })
	items, err := fake.run(t, map[string]any{"resource": "video", "operation": "delete", "videoId": "={{ $json.video }}"},
		workflow.Item{JSON: map[string]any{"video": "first"}, Paired: &workflow.PairedItem{SourceNodeID: "src", ItemIndex: 0}},
		workflow.Item{JSON: map[string]any{"video": "second"}, Paired: &workflow.PairedItem{SourceNodeID: "src", ItemIndex: 1}},
	)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 2 || calls[0].Query.Get("id") != "first" || calls[1].Query.Get("id") != "second" {
		t.Fatalf("calls = %v", calls)
	}
	if len(items) != 2 || items[1].Paired == nil || items[1].Paired.ItemIndex != 1 {
		t.Fatalf("items = %#v", items)
	}
}

func TestYouTubeRefusalsNameTheCallAndYouTubesMessage(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("GET /youtube/v3/videos", func(youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusForbidden, map[string]any{"error": map[string]any{
			"code": 403, "message": "The request cannot be completed because you have exceeded your quota.",
			"errors": []any{map[string]any{"reason": "quotaExceeded", "domain": "youtube.quota"}},
		}})
	})
	fake.on("DELETE /youtube/v3/playlists", func(youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "Playlist not found."}})
	})
	fake.on("GET /youtube/v3/channels", func(youTubeRequest) youTubeAnswer {
		return youTubeAnswer{status: http.StatusBadGateway, body: "upstream went away"}
	})

	_, err := fake.run(t, map[string]any{"resource": "video", "operation": "get", "videoId": "v1"})
	var refusal *nodes.GoogleAPIError
	if !errors.As(err, &refusal) || refusal.Status != 403 || refusal.Service != "YouTube" || refusal.Action != "videos.list" ||
		!strings.Contains(refusal.Message, "exceeded your quota") || refusal.Hint == "" {
		t.Fatalf("error = %#v", err)
	}
	_, err = fake.run(t, map[string]any{"resource": "playlist", "operation": "delete", "playlistId": "PL1"})
	if !errors.As(err, &refusal) || refusal.Status != 404 || refusal.Action != "playlists.delete" || !strings.Contains(err.Error(), "Playlist not found.") {
		t.Fatalf("error = %v", err)
	}
	_, err = fake.run(t, map[string]any{"resource": "channel", "operation": "get", "channelId": "UC1"})
	if !errors.As(err, &refusal) || refusal.Status != 502 || !strings.Contains(err.Error(), "upstream went away") {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), "token") {
		t.Errorf("error mentions the token: %v", err)
	}
}

func TestYouTubeRefusesWhatAnOperationDoesNotApply(t *testing.T) {
	fake := newFakeYouTube(t)
	for name, parameters := range map[string]map[string]any{
		"an option of another operation": {"resource": "video", "operation": "get", "videoId": "v1", "options": map[string]any{"order": "date"}},
		"a filter of another resource":   {"resource": "playlist", "operation": "getAll", "filters": map[string]any{"forUsername": "ada"}},
		"channel update":                 {"resource": "channel", "operation": "update", "channelId": "UC1"},
		"channel banner upload":          {"resource": "channel", "operation": "uploadBanner", "channelId": "UC1"},
		"an unknown resource":            {"resource": "comment", "operation": "getAll"},
	} {
		if _, err := fake.run(t, parameters); err == nil {
			t.Errorf("%s: no error", name)
		} else if name == "an option of another operation" && !strings.Contains(err.Error(), "options.order") {
			t.Errorf("%s: error does not name the option: %v", name, err)
		}
	}
	if len(fake.recorded()) != 0 {
		t.Errorf("%d requests sent", len(fake.recorded()))
	}
}

// --- Upload -----------------------------------------------------------------------

// uploadSession answers a resumable upload: the session opens with a Location
// on the stub, and each chunk is kept up to keep(start, end) bytes.
type uploadSession struct {
	mu       sync.Mutex
	received bytes.Buffer
	location string
	keep     func(start, end int64) int64
	// fault, when set, is asked first about every PUT by its Content-Range. A
	// non-zero answer fails the request with it after the session keeps kept
	// bytes of the chunk; a drop answer closes the connection.
	fault func(contentRange string) (failure youTubeAnswer, kept int)
}

// state answers a session asked where it stands: 308 with the bytes it has,
// or the video once it has them all.
func (session *uploadSession) state(total int64) youTubeAnswer {
	if int64(session.received.Len()) == total {
		return answerJSON(http.StatusOK, map[string]any{"kind": "youtube#video", "id": "vid9", "status": map[string]any{"uploadStatus": "uploaded"}})
	}
	header := map[string]string{}
	if session.received.Len() > 0 {
		header["Range"] = fmt.Sprintf("bytes=0-%d", session.received.Len()-1)
	}
	return youTubeAnswer{status: http.StatusPermanentRedirect, header: header}
}

func (fake *fakeYouTube) acceptUploads(t *testing.T, session *uploadSession) {
	t.Helper()
	if session.location == "" {
		session.location = fake.server.URL + "/upload/youtube/v3/videos?uploadType=resumable&upload_id=session9"
	}
	fake.on("POST /upload/youtube/v3/videos", func(youTubeRequest) youTubeAnswer {
		return youTubeAnswer{status: http.StatusOK, header: map[string]string{"Location": session.location}}
	})
	fake.on("PUT /upload/youtube/v3/videos", func(request youTubeRequest) youTubeAnswer {
		session.mu.Lock()
		defer session.mu.Unlock()
		contentRange := request.Header.Get("Content-Range")
		if session.fault != nil {
			if failure, partial := session.fault(contentRange); failure.status != 0 || failure.drop {
				session.received.Write(request.Body[:partial])
				return failure
			}
		}
		var start, end, total int64
		if _, err := fmt.Sscanf(contentRange, "bytes */%d", &total); err == nil {
			if len(request.Body) != 0 {
				t.Errorf("a status query carried %d bytes", len(request.Body))
			}
			return session.state(total)
		}
		if _, err := fmt.Sscanf(contentRange, "bytes %d-%d/%d", &start, &end, &total); err != nil {
			t.Errorf("Content-Range %q: %v", request.Header.Get("Content-Range"), err)
			return youTubeAnswer{status: http.StatusBadRequest}
		}
		if start != int64(session.received.Len()) || end-start+1 != int64(len(request.Body)) {
			t.Errorf("chunk %d-%d of %d bytes, server has %d", start, end, len(request.Body), session.received.Len())
		}
		kept := end + 1
		if session.keep != nil {
			kept = session.keep(start, end)
		}
		session.received.Write(request.Body[:kept-start])
		return session.state(total)
	})
}

func videoItem(t *testing.T, store engine.BinaryStore, contents []byte) workflow.Item {
	t.Helper()
	return workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"clip": putFile(t, store, "clip.mp4", "video/mp4", contents)}}
}

func TestYouTubeUploadSendsTheExactBytesAfterTheDetails(t *testing.T) {
	fake := newFakeYouTube(t)
	session := &uploadSession{}
	fake.acceptUploads(t, session)
	store := binaryStore(t)
	video := []byte("0123456789abcdefghij") // 20 bytes: chunks of 8, 8 and 4

	items, err := fake.runWith(t, fake.request(store), map[string]any{
		"resource": "video", "operation": "upload", "title": "Launch", "categoryId": "28", "regionCode": "ID", "binaryProperty": "clip",
		"options": map[string]any{
			"description": "First cut", "tags": "launch,demo", "privacyStatus": "private", "publishAt": "2026-12-24T10:00:00",
			"recordingDate": "2026-12-01T00:00:00Z", "selfDeclaredMadeForKids": false, "notifySubscribers": true, "license": "youtube",
		},
	}, videoItem(t, store, video))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !bytes.Equal(session.received.Bytes(), video) {
		t.Fatalf("YouTube received %q, want %q", session.received.Bytes(), video)
	}
	if len(items) != 1 || items[0].JSON["uploadId"] != "vid9" || items[0].JSON["id"] != "vid9" || items[0].JSON["kind"] != "youtube#video" {
		t.Fatalf("items = %#v", items)
	}

	calls := fake.recorded()
	if len(calls) != 4 {
		t.Fatalf("%d requests, want the session and three chunks", len(calls))
	}
	open := calls[0]
	wantQuery(t, open, map[string]string{"uploadType": "resumable", "part": "snippet,status,recordingDetails", "notifySubscribers": "true"})
	wantBody(t, open, `{
		"snippet": {"title": "Launch", "categoryId": "28", "description": "First cut", "tags": ["launch", "demo"]},
		"status": {"privacyStatus": "private", "license": "youtube", "selfDeclaredMadeForKids": false, "publishAt": "2026-12-24T03:00:00Z"},
		"recordingDetails": {"recordingDate": "2026-12-01T00:00:00Z"}
	}`)
	for header, want := range map[string]string{
		"X-Upload-Content-Length": "20", "X-Upload-Content-Type": "video/mp4", "Content-Type": "application/json; charset=UTF-8", "Authorization": "Bearer token",
	} {
		if got := open.Header.Get(header); got != want {
			t.Errorf("session %s = %q, want %q", header, got, want)
		}
	}
	for index, want := range []string{"bytes 0-7/20", "bytes 8-15/20", "bytes 16-19/20"} {
		chunk := calls[index+1]
		if chunk.Header.Get("Content-Range") != want || chunk.Header.Get("Authorization") != "Bearer token" ||
			chunk.Header.Get("Content-Type") != "video/mp4" || chunk.Query.Get("upload_id") != "session9" {
			t.Errorf("chunk %d: range %q, auth %q, type %q, query %v", index, chunk.Header.Get("Content-Range"),
				chunk.Header.Get("Authorization"), chunk.Header.Get("Content-Type"), chunk.Query)
		}
	}

	// Without options it sends the snippet alone, and tells nobody.
	session.received.Reset()
	if _, err := fake.runWith(t, fake.request(store), map[string]any{
		"resource": "video", "operation": "upload", "title": "Quiet", "binaryProperty": "clip",
	}, videoItem(t, store, []byte("tiny"))); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	quiet := fake.recorded()[4]
	wantQuery(t, quiet, map[string]string{"uploadType": "resumable", "part": "snippet", "notifySubscribers": "false"})
	wantBody(t, quiet, `{"snippet": {"title": "Quiet"}}`)
	if session.received.String() != "tiny" {
		t.Errorf("received %q", session.received.String())
	}
}

// A chunk YouTube keeps only part of is sent again from where it stopped.
func TestYouTubeUploadResendsWhatYouTubeDidNotKeep(t *testing.T) {
	fake := newFakeYouTube(t)
	first := true
	session := &uploadSession{keep: func(start, end int64) int64 {
		if first {
			first = false
			return start + 5 // the first chunk: 5 of its 8 bytes
		}
		return end + 1
	}}
	fake.acceptUploads(t, session)
	store := binaryStore(t)
	video := []byte("0123456789abcdefghij")
	if _, err := fake.runWith(t, fake.request(store), map[string]any{
		"resource": "video", "operation": "upload", "title": "Retry", "binaryProperty": "clip",
	}, videoItem(t, store, video)); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !bytes.Equal(session.received.Bytes(), video) {
		t.Fatalf("received %q", session.received.Bytes())
	}
	var ranges []string
	for _, call := range fake.recorded()[1:] {
		ranges = append(ranges, call.Header.Get("Content-Range"))
	}
	if want := []string{"bytes 0-7/20", "bytes 5-7/20", "bytes 8-15/20", "bytes 16-19/20"}; !reflect.DeepEqual(ranges, want) {
		t.Fatalf("ranges = %v, want %v", ranges, want)
	}
}

func TestYouTubeUploadStopsWhenYouTubeKeepsNothing(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.acceptUploads(t, &uploadSession{keep: func(start, _ int64) int64 { return start }})
	store := binaryStore(t)
	_, err := fake.runWith(t, fake.request(store), map[string]any{
		"resource": "video", "operation": "upload", "title": "Stuck", "binaryProperty": "clip",
	}, videoItem(t, store, []byte("0123456789")))
	if err == nil || !strings.Contains(err.Error(), "kept none") {
		t.Fatalf("error = %v", err)
	}
	if chunks := len(fake.recorded()) - 1; chunks != 5 {
		t.Errorf("%d chunk requests, want 5 before giving up", chunks)
	}
	// Each resend waits twice as long as the one before.
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}; !reflect.DeepEqual(fake.waits(), want) {
		t.Errorf("waits = %v, want %v", fake.waits(), want)
	}
}

// uploadRanges lists the Content-Range of every upload request after the
// session's.
func uploadRanges(fake *fakeYouTube) []string {
	var ranges []string
	for _, call := range fake.recorded()[1:] {
		ranges = append(ranges, call.Header.Get("Content-Range"))
	}
	return ranges
}

// A server error or a dropped connection mid-upload does not lose the
// upload: the session is asked how much it has, after a wait, and the video
// goes on from there, byte for byte.
func TestYouTubeUploadResumesAfterAServerErrorOrADroppedConnection(t *testing.T) {
	fake := newFakeYouTube(t)
	failed := map[string]bool{}
	session := &uploadSession{fault: func(contentRange string) (youTubeAnswer, int) {
		if failed[contentRange] {
			return youTubeAnswer{}, 0
		}
		failed[contentRange] = true
		switch contentRange {
		case "bytes 8-15/20": // YouTube keeps 3 bytes of the chunk, then fails
			return answerJSON(http.StatusServiceUnavailable, map[string]any{"error": map[string]any{"code": 503, "message": "Backend Error"}}), 3
		case "bytes 16-19/20": // the connection drops before anything is kept
			return youTubeAnswer{drop: true}, 0
		}
		return youTubeAnswer{}, 0
	}}
	fake.acceptUploads(t, session)
	store := binaryStore(t)
	video := []byte("0123456789abcdefghij")
	items, err := fake.runWith(t, fake.request(store), map[string]any{
		"resource": "video", "operation": "upload", "title": "Resume", "binaryProperty": "clip",
	}, videoItem(t, store, video))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !bytes.Equal(session.received.Bytes(), video) || items[0].JSON["uploadId"] != "vid9" {
		t.Fatalf("received %q, items %#v", session.received.Bytes(), items)
	}
	want := []string{"bytes 0-7/20", "bytes 8-15/20", "bytes */20", "bytes 11-15/20", "bytes 16-19/20", "bytes */20", "bytes 16-19/20"}
	if got := uploadRanges(fake); !reflect.DeepEqual(got, want) {
		t.Fatalf("ranges = %v, want %v", got, want)
	}
	// Each failure is the first in a row, so each waits the first backoff.
	if want := []time.Duration{time.Second, time.Second}; !reflect.DeepEqual(fake.waits(), want) {
		t.Errorf("waits = %v, want %v", fake.waits(), want)
	}
}

// Server errors that do not stop end the upload after a bounded number of
// asks, each waiting longer, up to a cap; a refusal that is not a server
// error ends it at once.
func TestYouTubeUploadStopsAfterRepeatedServerErrors(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.acceptUploads(t, &uploadSession{fault: func(string) (youTubeAnswer, int) {
		return answerJSON(http.StatusServiceUnavailable, map[string]any{"error": map[string]any{"code": 503, "message": "Backend Error"}}), 0
	}})
	store := binaryStore(t)
	parameters := map[string]any{"resource": "video", "operation": "upload", "title": "Down", "binaryProperty": "clip"}
	_, err := fake.runWith(t, fake.request(store), parameters, videoItem(t, store, []byte("0123456789")))
	if err == nil || !strings.Contains(err.Error(), "failed 7 times in a row") || !strings.Contains(err.Error(), "Backend Error") {
		t.Fatalf("error = %v", err)
	}
	want := []string{"bytes 0-7/10", "bytes */10", "bytes */10", "bytes */10", "bytes */10", "bytes */10", "bytes */10"}
	if got := uploadRanges(fake); !reflect.DeepEqual(got, want) {
		t.Errorf("ranges = %v, want the chunk and six asks", got)
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second}; !reflect.DeepEqual(fake.waits(), want) {
		t.Errorf("waits = %v, want %v", fake.waits(), want)
	}

	// A session that answers the ask with a refusal stops the upload there.
	fake = newFakeYouTube(t)
	fake.acceptUploads(t, &uploadSession{fault: func(contentRange string) (youTubeAnswer, int) {
		if contentRange == "bytes */10" {
			return answerJSON(http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "Upload session expired"}}), 0
		}
		return youTubeAnswer{drop: true}, 0
	}})
	_, err = fake.runWith(t, fake.request(store), parameters, videoItem(t, store, []byte("0123456789")))
	var refusal *nodes.GoogleAPIError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusNotFound || len(fake.recorded()) != 3 {
		t.Fatalf("error = %v after %d requests", err, len(fake.recorded()))
	}
}

// The token goes with every chunk, so a session on another host is never sent
// a byte.
func TestYouTubeUploadRefusesASessionOnAnotherHost(t *testing.T) {
	for name, location := range map[string]string{
		"another host":   "https://uploads.attacker.test/upload?upload_id=1",
		"another scheme": "https://127.0.0.1/upload/youtube/v3/videos",
		"relative":       "/upload/youtube/v3/videos?upload_id=1",
		"none":           " ",
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeYouTube(t)
			fake.acceptUploads(t, &uploadSession{location: location})
			store := binaryStore(t)
			_, err := fake.runWith(t, fake.request(store), map[string]any{
				"resource": "video", "operation": "upload", "title": "T", "binaryProperty": "clip",
			}, videoItem(t, store, []byte("video")))
			if err == nil || !strings.Contains(err.Error(), "upload session") {
				t.Fatalf("error = %v", err)
			}
			if len(fake.recorded()) != 1 {
				t.Errorf("%d requests, want the session alone", len(fake.recorded()))
			}
		})
	}
}

func TestYouTubeUploadNeedsTheFileAndAStore(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.acceptUploads(t, &uploadSession{})
	store := binaryStore(t)
	parameters := map[string]any{"resource": "video", "operation": "upload", "title": "T", "binaryProperty": "clip"}

	if _, err := fake.runWith(t, fake.request(nil), parameters, videoItem(t, store, []byte("video"))); err == nil || !strings.Contains(err.Error(), "no binary store") {
		t.Errorf("no store: %v", err)
	}
	if _, err := fake.runWith(t, fake.request(store), parameters, workflow.Item{JSON: map[string]any{}}); err == nil || !strings.Contains(err.Error(), `no binary field "clip"`) {
		t.Errorf("no file: %v", err)
	}
	unsized := &countingBinaries{BinaryStore: store, hideSize: true}
	empty := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"clip": putFile(t, store, "empty.mp4", "video/mp4", nil)}}
	empty.Binary["clip"] = workflow.BinaryRef{ID: empty.Binary["clip"].ID, FileName: "empty.mp4"}
	if _, err := fake.runWith(t, fake.request(unsized), parameters, empty); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty file: %v", err)
	}
	if _, err := fake.runWith(t, fake.request(store), map[string]any{"resource": "video", "operation": "upload", "binaryProperty": "clip"}, videoItem(t, store, []byte("v"))); err == nil || !strings.Contains(err.Error(), "title") {
		t.Errorf("no title: %v", err)
	}
	if len(fake.recorded()) != 0 {
		t.Errorf("%d requests sent", len(fake.recorded()))
	}

	// A store that does not know the size: the file is read to learn it.
	session := &uploadSession{}
	fake.acceptUploads(t, session)
	reference := putFile(t, store, "clip.mp4", "video/mp4", []byte("abcdefghijk"))
	reference.Size = 0
	if _, err := fake.runWith(t, fake.request(unsized), parameters, workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"clip": reference}}); err != nil {
		t.Fatalf("unsized: %v", err)
	}
	if session.received.String() != "abcdefghijk" || fake.recorded()[0].Header.Get("X-Upload-Content-Length") != "11" {
		t.Errorf("unsized upload received %q, length %q", session.received.String(), fake.recorded()[0].Header.Get("X-Upload-Content-Length"))
	}
}

// A file the store knows no size for is read into memory to learn it, up to
// 32 MiB; a larger one is refused before a byte is sent.
func TestYouTubeUploadRefusesAnUnsizedFileOver32MiB(t *testing.T) {
	fake := newFakeYouTube(t)
	t.Cleanup(nodes.SetYouTubeAPIRootsForTest("", "", 8<<20))
	session := &uploadSession{}
	fake.acceptUploads(t, session)
	files, err := binary.NewFileStore(t.TempDir(), 64<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	scoped := binary.For(files, "tenant-a", "exec-1")
	unsized := &countingBinaries{BinaryStore: scoped, hideSize: true}
	const limit = 32 << 20
	parameters := map[string]any{"resource": "video", "operation": "upload", "title": "T", "binaryProperty": "clip"}
	for _, size := range []int64{limit + 1, limit} {
		reference, err := scoped.Put("clip.mp4", "video/mp4", io.LimitReader(zeroes{}, size))
		if err != nil {
			t.Fatalf("Put(%d bytes) error = %v", size, err)
		}
		reference.Size = 0
		before := len(fake.recorded())
		_, err = fake.runWith(t, fake.request(unsized), parameters, workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"clip": reference}})
		if size > limit {
			if err == nil || !strings.Contains(err.Error(), "no recorded size and is larger than 32 MiB") {
				t.Fatalf("%d bytes: error = %v", size, err)
			}
			if sent := len(fake.recorded()) - before; sent != 0 {
				t.Errorf("%d bytes: %d requests sent", size, sent)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%d bytes: %v", size, err)
		}
		if int64(session.received.Len()) != size {
			t.Errorf("%d bytes: YouTube received %d", size, session.received.Len())
		}
	}
}

func TestYouTubeUploadReportsARefusedChunk(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.acceptUploads(t, &uploadSession{})
	fake.on("PUT /upload/youtube/v3/videos", func(youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusBadRequest, map[string]any{"error": map[string]any{"code": 400, "message": "Media type 'text/plain' is not supported."}})
	})
	store := binaryStore(t)
	_, err := fake.runWith(t, fake.request(store), map[string]any{"resource": "video", "operation": "upload", "title": "T", "binaryProperty": "clip"}, videoItem(t, store, []byte("video")))
	var refusal *nodes.GoogleAPIError
	if !errors.As(err, &refusal) || refusal.Status != 400 || !strings.Contains(refusal.Message, "not supported") {
		t.Fatalf("error = %v", err)
	}
}

// --- Playlists, playlist items, channels and categories ---------------------------

func TestYouTubePlaylistWritesSendTheSnippetAndStatusTheyHave(t *testing.T) {
	fake := newFakeYouTube(t)
	echo := func(request youTubeRequest) youTubeAnswer {
		playlist := request.JSON(t)
		if _, has := playlist["id"]; !has {
			playlist["id"] = "PLnew"
		}
		return answerJSON(http.StatusOK, playlist)
	}
	fake.on("POST /youtube/v3/playlists", echo)
	fake.on("PUT /youtube/v3/playlists", echo)
	fake.on("GET /youtube/v3/playlists", func(youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusOK, map[string]any{"items": []any{map[string]any{"id": "PL1", "snippet": map[string]any{
			"title": "Launch week", "description": "Everything we shipped", "defaultLanguage": "en",
		}}}})
	})

	items, err := fake.run(t, map[string]any{
		"resource": "playlist", "operation": "create", "title": "Launch week",
		"options": map[string]any{
			"description": "Everything we shipped", "privacyStatus": "public", "tags": "launch, week", "defaultLanguage": "en",
			"onBehalfOfContentOwner": "owner7", "onBehalfOfContentOwnerChannel": "UC7",
		},
	})
	if err != nil || items[0].JSON["id"] != "PLnew" {
		t.Fatalf("create: items = %#v, err = %v", items, err)
	}
	wantQuery(t, fake.recorded()[0], map[string]string{"part": "snippet,status", "onBehalfOfContentOwner": "owner7", "onBehalfOfContentOwnerChannel": "UC7"})
	wantBody(t, fake.recorded()[0], `{
		"snippet": {"title": "Launch week", "description": "Everything we shipped", "tags": ["launch", "week"], "defaultLanguage": "en"},
		"status": {"privacyStatus": "public"}
	}`)

	if _, err := fake.run(t, map[string]any{"resource": "playlist", "operation": "update", "playlistId": "PL1", "title": "Renamed", "updateFields": map[string]any{"description": "Now"}}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[2], map[string]string{"part": "snippet"})
	wantBody(t, fake.recorded()[2], `{"id": "PL1", "snippet": {"title": "Renamed", "description": "Now", "defaultLanguage": "en"}}`)

	// YouTube clears a description that an update leaves out.
	if _, err := fake.run(t, map[string]any{"resource": "playlist", "operation": "update", "playlistId": "PL1", "title": "Renamed"}); err != nil {
		t.Fatal(err)
	}
	wantBody(t, fake.recorded()[4], `{"id": "PL1", "snippet": {"title": "Renamed", "description": "Everything we shipped", "defaultLanguage": "en"}}`)

	if _, err := fake.run(t, map[string]any{"resource": "playlist", "operation": "create"}); err == nil || !strings.Contains(err.Error(), "title") {
		t.Errorf("no title: %v", err)
	}
}

func TestYouTubePlaylistReadsAndDelete(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("GET /youtube/v3/playlists", func(youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusOK, map[string]any{"items": youTubeItems("PL", 2)})
	})
	fake.on("DELETE /youtube/v3/playlists", func(youTubeRequest) youTubeAnswer { return youTubeAnswer{status: http.StatusNoContent} })

	if _, err := fake.run(t, map[string]any{"resource": "playlist", "operation": "get", "playlistId": "PL1", "part": []any{"snippet", "status"}}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[0], map[string]string{"part": "snippet,status", "id": "PL1"})
	if _, err := fake.run(t, map[string]any{"resource": "playlist", "operation": "getAll"}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[1], map[string]string{"part": "contentDetails,id,localizations,player,snippet,status", "mine": "true", "maxResults": "25"})
	if _, err := fake.run(t, map[string]any{"resource": "playlist", "operation": "getAll", "limit": 2.0, "part": []any{"id"}, "filters": map[string]any{"channelId": "UC1"}}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[2], map[string]string{"part": "id", "channelId": "UC1", "maxResults": "2"})

	items, err := fake.run(t, map[string]any{"resource": "playlist", "operation": "delete", "playlistId": "PL1", "options": map[string]any{"onBehalfOfContentOwner": "owner7"}})
	if err != nil || items[0].JSON["success"] != true {
		t.Fatalf("delete: %#v, %v", items, err)
	}
	wantQuery(t, fake.recorded()[3], map[string]string{"id": "PL1", "onBehalfOfContentOwner": "owner7"})
}

func TestYouTubePlaylistItems(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("POST /youtube/v3/playlistItems", func(request youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusOK, map[string]any{"id": "PI1", "snippet": request.JSON(t)["snippet"]})
	})
	fake.on("GET /youtube/v3/playlistItems", func(request youTubeRequest) youTubeAnswer {
		if request.Query.Has("id") {
			return answerJSON(http.StatusOK, map[string]any{"items": youTubeItems("PI", 1)})
		}
		if request.Query.Get("pageToken") == "" {
			return answerJSON(http.StatusOK, map[string]any{"items": youTubeItems("PI", 50), "nextPageToken": "next"})
		}
		return answerJSON(http.StatusOK, map[string]any{"items": youTubeItems("PJ", 4)})
	})
	fake.on("DELETE /youtube/v3/playlistItems", func(youTubeRequest) youTubeAnswer { return youTubeAnswer{status: http.StatusNoContent} })

	if _, err := fake.run(t, map[string]any{
		"resource": "playlistItem", "playlistId": "PL1", "videoId": "v1",
		"options": map[string]any{"position": 0.0, "note": "Opening", "startAt": "PT5S"},
	}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[0], map[string]string{"part": "snippet,contentDetails"})
	wantBody(t, fake.recorded()[0], `{
		"snippet": {"playlistId": "PL1", "resourceId": {"kind": "youtube#video", "videoId": "v1"}, "position": 0},
		"contentDetails": {"note": "Opening", "startAt": "PT5S"}
	}`)
	if _, err := fake.run(t, map[string]any{"resource": "playlistItem", "operation": "add", "playlistId": "PL1", "videoId": "v1"}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[1], map[string]string{"part": "snippet"})
	wantBody(t, fake.recorded()[1], `{"snippet": {"playlistId": "PL1", "resourceId": {"kind": "youtube#video", "videoId": "v1"}}}`)

	items, err := fake.run(t, map[string]any{"resource": "playlistItem", "operation": "getAll", "playlistId": "PL1", "returnAll": true})
	if err != nil || len(items) != 54 {
		t.Fatalf("getAll: %d items, %v", len(items), err)
	}
	wantQuery(t, fake.recorded()[2], map[string]string{"part": "contentDetails,id,snippet,status", "playlistId": "PL1", "maxResults": "50"})
	if fake.recorded()[3].Query.Get("pageToken") != "next" {
		t.Errorf("second page query = %v", fake.recorded()[3].Query)
	}
	if _, err := fake.run(t, map[string]any{"resource": "playlistItem", "operation": "get", "playlistItemId": "PI0"}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[4], map[string]string{"part": "contentDetails,id,snippet,status", "id": "PI0"})
	if _, err := fake.run(t, map[string]any{"resource": "playlistItem", "operation": "delete", "playlistItemId": "PI0"}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[5], map[string]string{"id": "PI0"})

	for name, parameters := range map[string]map[string]any{
		"negative position": {"resource": "playlistItem", "playlistId": "PL1", "videoId": "v1", "options": map[string]any{"position": -1.0}},
		"no playlist":       {"resource": "playlistItem", "operation": "getAll"},
		"no video":          {"resource": "playlistItem", "playlistId": "PL1"},
	} {
		if _, err := fake.run(t, parameters); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if len(fake.recorded()) != 6 {
		t.Errorf("%d requests, want none for the refused items", len(fake.recorded())-6)
	}
}

func TestYouTubeChannelsAndCategories(t *testing.T) {
	fake := newFakeYouTube(t)
	fake.on("GET /youtube/v3/channels", func(youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusOK, map[string]any{"items": youTubeItems("UC", 1)})
	})
	fake.on("GET /youtube/v3/videoCategories", func(youTubeRequest) youTubeAnswer {
		return answerJSON(http.StatusOK, map[string]any{"items": youTubeItems("cat", 30)})
	})

	if _, err := fake.run(t, map[string]any{"resource": "channel", "operation": "get", "channelId": "UC1"}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[0], map[string]string{
		"part": "brandingSettings,contentDetails,contentOwnerDetails,id,localizations,snippet,statistics,status,topicDetails", "id": "UC1",
	})
	// n8n's default resource and operation: the signed-in account's channels.
	if _, err := fake.run(t, map[string]any{"part": []any{"snippet"}, "options": map[string]any{"h1": "id"}}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[1], map[string]string{"part": "snippet", "mine": "true", "hl": "id", "maxResults": "25"})
	if _, err := fake.run(t, map[string]any{"resource": "channel", "part": []any{"id"}, "filters": map[string]any{"forUsername": "ada", "managedByMe": false}}); err != nil {
		t.Fatal(err)
	}
	wantQuery(t, fake.recorded()[2], map[string]string{"part": "id", "forUsername": "ada", "maxResults": "25"})

	items, err := fake.run(t, map[string]any{"resource": "videoCategory", "regionCode": "ID", "limit": 5.0})
	if err != nil || len(items) != 5 {
		t.Fatalf("categories: %d, %v", len(items), err)
	}
	wantQuery(t, fake.recorded()[3], map[string]string{"part": "snippet", "regionCode": "ID"})
	if items, err = fake.run(t, map[string]any{"resource": "videoCategory", "regionCode": "ID", "returnAll": true}); err != nil || len(items) != 30 {
		t.Fatalf("all categories: %d, %v", len(items), err)
	}
	if _, err := fake.run(t, map[string]any{"resource": "videoCategory"}); err == nil || !strings.Contains(err.Error(), "regionCode") {
		t.Errorf("no region: %v", err)
	}
}

// Every call goes to a host the credential allows: a stub the credential does
// not name is refused before anything is sent.
func TestYouTubeCallsOnlyTheCredentialsHosts(t *testing.T) {
	fake := newFakeYouTube(t)
	request := fake.request(nil)
	request.Credentials = googleCreds{typ: nodes.YouTubeCredentialType, host: "googleapis.com"}
	if _, err := fake.runWith(t, request, map[string]any{"resource": "video", "operation": "get", "videoId": "v1"}); err == nil {
		t.Fatal("a call to a host the credential does not allow went through")
	}
	if len(fake.recorded()) != 0 {
		t.Errorf("%d requests reached the stub", len(fake.recorded()))
	}
}

// The IDs of a playlist and a video are asked for only where they are read: a
// playlist item is got and deleted by its own.
func TestYouTubeAsksOnlyForTheIDsAnOperationReads(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		parameters map[string]any
		lacks      string
	}{
		{map[string]any{"resource": "playlistItem", "operation": "get", "playlistItemId": "i"}, ""},
		{map[string]any{"resource": "playlistItem", "operation": "delete", "playlistItemId": "i"}, ""},
		{map[string]any{"resource": "playlist", "operation": "getAll"}, ""},
		{map[string]any{"resource": "playlistItem", "operation": "getAll"}, "playlistId"},
		{map[string]any{"resource": "playlistItem", "operation": "add", "playlistId": "p"}, "videoId"},
		{map[string]any{"resource": "video", "operation": "get"}, "videoId"},
		{map[string]any{"resource": "video", "operation": "get", "videoId": map[string]any{"mode": "expression", "value": "{{ $json.id }}"}}, ""},
	} {
		graph := newAgentGraph(nodes.YouTubeNodeType, test.parameters)
		graph.document.Nodes[1].Credentials = map[string]string{nodes.YouTubeCredentialType: "c"}
		_, err := workflow.Compile(graph.document, aiRegistry(t))
		if lacks := err != nil && test.lacks != "" && strings.Contains(err.Error(), test.lacks+" is required"); lacks != (test.lacks != "") || test.lacks == "" && err != nil {
			t.Errorf("%v: %v, want %q asked for", test.parameters, err, test.lacks)
		}
	}
}

// A date that cannot be read is not left out of the search, which would then
// answer videos from any day.
func TestYouTubeVideoSearchRefusesADateItCannotRead(t *testing.T) {
	fake := newFakeYouTube(t)
	for _, key := range []string{"publishedAfter", "publishedBefore"} {
		_, err := fake.run(t, map[string]any{"resource": "video", "operation": "getAll", "filters": map[string]any{key: "kemarin"}})
		if err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), `"kemarin" is not a date and time`) {
			t.Errorf("%s: error = %v", key, err)
		}
	}
	if len(fake.recorded()) != 0 {
		t.Errorf("%d requests sent", len(fake.recorded()))
	}
}
