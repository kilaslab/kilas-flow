package nodes_test

// The Facebook Graph API node against two in-process stand-ins, one for each
// Graph host. A file of its own: the chat-ops stand-in in chatops_test.go
// decodes a JSON body and has one address, and this node sends multipart
// uploads and chooses between two hosts.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const graphToken = "EAAB-credential-token-1029"

// graphCall is one request a Graph stand-in received.
type graphCall struct {
	Method        string
	RawPath       string
	Query         url.Values
	Authorization string
	Accept        string
	ContentType   string
	ContentLength int64
	Body          []byte
}

type graphStub struct {
	*httptest.Server
	mu    sync.Mutex
	calls []graphCall
}

func newGraphStub(t *testing.T, answer func(call graphCall) (int, string)) *graphStub {
	t.Helper()
	stub := &graphStub{}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		call := graphCall{
			Method: r.Method, RawPath: r.URL.EscapedPath(), Query: r.URL.Query(),
			Authorization: r.Header.Get("Authorization"), Accept: r.Header.Get("Accept"),
			ContentType: r.Header.Get("Content-Type"), ContentLength: r.ContentLength, Body: body,
		}
		stub.mu.Lock()
		stub.calls = append(stub.calls, call)
		stub.mu.Unlock()
		status, answerBody := answer(call)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answerBody)
	}))
	t.Cleanup(stub.Close)
	return stub
}

func (stub *graphStub) received() []graphCall {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]graphCall(nil), stub.calls...)
}

func graphOK(graphCall) (int, string) {
	return http.StatusOK, `{"id":"1029","name":"Ada"}`
}

// graphSetup is the executor aimed at the two stand-ins, and the request that
// carries the credential.
type graphSetup struct {
	graph, video *graphStub
	executor     *nodes.FacebookGraphAPIExecutor
	policy       safehttp.Policy
	request      engine.Request
}

func newGraphSetup(t *testing.T, answer func(call graphCall) (int, string)) graphSetup {
	t.Helper()
	graph, video := newGraphStub(t, answer), newGraphStub(t, answer)
	policy := (&chatStub{Server: graph.Server}).policy(t)
	policy.AllowedPrivateEndpoints = append(policy.AllowedPrivateEndpoints, strings.TrimPrefix(video.URL, "http://"))
	executor := nodes.NewFacebookGraphAPIExecutorAt(policy, map[string]string{
		"graph.facebook.com": graph.URL, "graph-video.facebook.com": video.URL,
	})
	credential := engine.Credential{
		Name: "Meta", Type: nodes.FacebookGraphAPICredentialType,
		Fields: map[string]string{"accessToken": graphToken}, AllowedDomains: []string{httptestHost(graph.URL)},
	}
	return graphSetup{graph: graph, video: video, executor: executor, policy: policy,
		request: engine.Request{Credentials: chatCredentials{"meta": credential}}}
}

func graphIR(parameters map[string]any) workflow.IRNode {
	return workflow.IRNode{
		ID: "graph", Name: "Graph", Type: nodes.FacebookGraphAPINodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Credentials: map[string]string{nodes.FacebookGraphAPICredentialType: "meta"},
	}
}

func (setup graphSetup) run(t *testing.T, parameters map[string]any, input workflow.NodeInput) (workflow.NodeOutput, error) {
	t.Helper()
	if input == nil {
		input = oneItem()
	}
	return setup.executor.Execute(context.Background(), graphIR(parameters), input, setup.request)
}

// A read of an edge: the version, the node and the edge in the path, the
// fields joined into one parameter, the listed parameters beside them, and
// the token in access_token alone. Each item resolves its own node, and each
// gets the API's answer as its JSON.
func TestFacebookGraphReadsAnEdgeOncePerItem(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, func(call graphCall) (int, string) {
		return http.StatusOK, `{"data":[{"id":"c1","message":"hi"}],"path":"` + call.RawPath + `"}`
	})
	output, err := setup.run(t, map[string]any{
		"graphApiVersion": "v20.0",
		"node":            map[string]any{"mode": "expression", "value": "{{ $json.postId }}"},
		"edge":            "comments",
		"options": map[string]any{
			"fields": map[string]any{"field": []any{map[string]any{"name": "id"}, map[string]any{"name": "message"}}},
			"queryParameters": map[string]any{"parameter": []any{
				map[string]any{"name": "limit", "value": "5"},
				map[string]any{"name": "order", "value": "={{ $json.order }}"},
			}},
		},
	}, workflow.NodeInput{"main": {
		{JSON: map[string]any{"postId": "111_222", "order": "chronological"}},
		{JSON: map[string]any{"postId": "333_444", "order": "reverse_chronological"}},
	}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := setup.graph.received()
	if len(calls) != 2 || len(setup.video.received()) != 0 {
		t.Fatalf("graph received %d calls and video %d, want 2 and 0", len(calls), len(setup.video.received()))
	}
	for index, want := range []struct{ path, order string }{
		{"/v20.0/111_222/comments", "chronological"},
		{"/v20.0/333_444/comments", "reverse_chronological"},
	} {
		call := calls[index]
		if call.Method != http.MethodGet || call.RawPath != want.path {
			t.Errorf("call %d = %s %s, want GET %s", index, call.Method, call.RawPath, want.path)
		}
		if got := call.Query.Get("fields"); got != "id,message" {
			t.Errorf("call %d fields = %q, want id,message", index, got)
		}
		if call.Query.Get("limit") != "5" || call.Query.Get("order") != want.order {
			t.Errorf("call %d query = %v, want limit 5 and order %s", index, call.Query, want.order)
		}
		if call.Query.Get("access_token") != graphToken || call.Authorization != "" {
			t.Errorf("call %d sent access_token %q and Authorization %q, want the token as access_token alone",
				index, call.Query.Get("access_token"), call.Authorization)
		}
		if call.Accept != "application/json" {
			t.Errorf("call %d Accept = %q, want application/json", index, call.Accept)
		}
	}
	if len(output) != 1 || len(output[0]) != 2 {
		t.Fatalf("output = %#v, want two items on one port", output)
	}
	if output[0][1].JSON["path"] != "/v20.0/333_444/comments" {
		t.Errorf("second item = %#v, want the second answer", output[0][1].JSON)
	}
	data, _ := output[0][0].JSON["data"].([]any)
	if len(data) != 1 {
		t.Errorf("first item = %#v, want the API's data list", output[0][0].JSON)
	}
}

// n8n's defaults apply when a parameter is left out: the default host, GET,
// and no version in the path.
func TestFacebookGraphDefaultsToAGetOnTheGraphHostWithNoVersion(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, graphOK)
	if _, err := setup.run(t, map[string]any{"node": "me"}, nil); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := setup.graph.received()
	if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].RawPath != "/me" {
		t.Fatalf("calls = %#v, want one GET /me", calls)
	}
	if fields, present := calls[0].Query["fields"]; present {
		t.Errorf("fields = %v, want none sent when none are listed", fields)
	}

	// Fields are n8n's for GET alone: a POST or DELETE holding a list sends
	// none, and the listed parameters still go.
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		if _, err := setup.run(t, map[string]any{
			"httpRequestMethod": method, "node": "1029",
			"options": map[string]any{
				"fields":          map[string]any{"field": []any{map[string]any{"name": "id"}}},
				"queryParameters": map[string]any{"parameter": []any{map[string]any{"name": "message", "value": "hi"}}},
			},
		}, nil); err != nil {
			t.Fatalf("%s: Execute() error = %v", method, err)
		}
		calls := setup.graph.received()
		last := calls[len(calls)-1]
		if _, present := last.Query["fields"]; present || last.Method != method || last.Query.Get("message") != "hi" {
			t.Errorf("%s sent %s ?%s, want the message and no fields", method, last.Method, last.Query.Encode())
		}
	}
}

// The host chooses the stand-in: a video upload goes to graph-video and
// nothing goes to the other host. A host outside the two is refused before
// anything is sent, as is a method the node does not send.
func TestFacebookGraphCallsTheChosenHostAndNoOther(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, graphOK)
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		if _, err := setup.run(t, map[string]any{
			"hostUrl": "graph-video.facebook.com", "httpRequestMethod": method, "graphApiVersion": "v22.0", "node": "1029", "edge": "videos",
		}, nil); err != nil {
			t.Fatalf("Execute(%s) error = %v", method, err)
		}
	}
	videoCalls := setup.video.received()
	if len(videoCalls) != 2 || videoCalls[0].Method != http.MethodPost || videoCalls[1].Method != http.MethodDelete ||
		videoCalls[0].RawPath != "/v22.0/1029/videos" {
		t.Fatalf("video calls = %#v, want POST then DELETE /v22.0/1029/videos", videoCalls)
	}
	if len(setup.graph.received()) != 0 {
		t.Fatalf("the default host received %d calls, want none", len(setup.graph.received()))
	}

	for name, parameters := range map[string]map[string]any{
		"another host":         {"hostUrl": "graph.facebook.com.attacker.test", "node": "me"},
		"a lookalike host":     {"hostUrl": "graph.instagram.com", "node": "me"},
		"a method it does not": {"httpRequestMethod": "PUT", "node": "me"},
		"a version that isn't": {"graphApiVersion": "v20.0/../me", "node": "me"},
	} {
		if _, err := setup.run(t, parameters, nil); err == nil {
			t.Errorf("%s: Execute() succeeded, want it refused", name)
		}
	}
	if got := len(setup.graph.received()) + len(setup.video.received()); got != 2 {
		t.Errorf("the refused calls reached a stand-in: %d calls in all, want the 2 video calls", got)
	}
}

// The node splits at slashes and each part is one escaped segment, and the
// edge is one segment. A % is a literal percent sign, as n8n's version 1.1
// sends it, unless the step carries literalPercent false, as a node imported
// from version 1 does: a part already percent-escaped is then read as
// written. A dot-segment, however it is spelled, is refused without a
// request. A step that names no node calls the API's root, as n8n does.
func TestFacebookGraphEscapesThePathAndRefusesDotSegments(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, graphOK)
	for _, test := range []struct {
		literal    any
		node, edge string
		path       string
	}{
		{nil, "me/accounts", "photos", "/me/accounts/photos"},
		{nil, "a b/c%2Fd", "", "/a%20b/c%252Fd"},
		{nil, "%2E%2E/me", "", "/%252E%252E/me"},
		{true, "a b/c%2Fd", "", "/a%20b/c%252Fd"},
		{false, "a b/c%2Fd", "", "/a%20b/c%2Fd"},
		{false, "100%", "100%41", "/100%25/100A"},
		{nil, "me", "100%41", "/me/100%2541"},
		{nil, "me", "insights/page_fans", "/me/insights%2Fpage_fans"},
		{nil, "me", "feed?debug=all", "/me/feed%3Fdebug=all"},
		{nil, "page:123", "", "/page:123"},
		{nil, "100%", "", "/100%25"},
		{nil, "", "", "/"},
		{nil, "   ", "", "/"},
		{false, "", "", "/"},
	} {
		parameters := map[string]any{"node": test.node, "edge": test.edge}
		if test.literal != nil {
			parameters[nodes.FacebookGraphLiteralPercentParameter] = test.literal
		}
		if _, err := setup.run(t, parameters, nil); err != nil {
			t.Fatalf("node %q edge %q literal %v: Execute() error = %v", test.node, test.edge, test.literal, err)
		}
		calls := setup.graph.received()
		if got := calls[len(calls)-1]; got.RawPath != test.path || len(got.Query) != 1 {
			t.Errorf("node %q edge %q literal %v sent %s?%s, want %s with only the token",
				test.node, test.edge, test.literal, got.RawPath, got.Query.Encode(), test.path)
		}
	}
	for _, parameters := range []map[string]any{{}, {"graphApiVersion": "v22.0"}} {
		if _, err := setup.run(t, parameters, nil); err != nil {
			t.Fatalf("%v: Execute() error = %v", parameters, err)
		}
		calls := setup.graph.received()
		want := "/"
		if parameters["graphApiVersion"] != nil {
			want = "/v22.0/"
		}
		if got := calls[len(calls)-1].RawPath; got != want {
			t.Errorf("%v: no node sent %s, want the root %s", parameters, got, want)
		}
	}

	before := len(setup.graph.received())
	for _, parameters := range []map[string]any{
		{"node": ".."}, {"node": "me/.."}, {"node": "123/../me"}, {"node": "./me"}, {"node": "me", "edge": ".."},
		{"node": "..", nodes.FacebookGraphLiteralPercentParameter: false},
		{"node": "%2E%2E/me", nodes.FacebookGraphLiteralPercentParameter: false},
		{"node": "me", "edge": "%2e%2e", nodes.FacebookGraphLiteralPercentParameter: false},
		{"node": "%2e/me", nodes.FacebookGraphLiteralPercentParameter: false},
	} {
		if _, err := setup.run(t, parameters, nil); err == nil {
			t.Errorf("%v: Execute() succeeded, want it refused", parameters)
		}
	}
	if after := len(setup.graph.received()); after != before {
		t.Errorf("refused paths sent %d requests, want none", after-before)
	}
}

// The JSON parameters are applied last and replace a listed parameter of the
// same name; a number, a boolean and an object are written as Graph reads
// them. Text that is not a JSON object fails the item and sends nothing.
func TestFacebookGraphSendsTheJSONQueryParametersLast(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, graphOK)
	if _, err := setup.run(t, map[string]any{
		"httpRequestMethod": "POST", "graphApiVersion": "v22.0", "node": "17841400000", "edge": "media",
		"options": map[string]any{
			"fields": map[string]any{"field": []any{map[string]any{"name": "id"}}},
			"queryParameters": map[string]any{"parameter": []any{
				map[string]any{"name": "caption", "value": "from the list"},
				map[string]any{"name": "image_url", "value": "https://example.test/a.jpg"},
			}},
			"queryParametersJson": `{"caption":"from the JSON","is_carousel_item":false,"retries":3,"targeting":{"geo":["US"]},"fields":"id,permalink"}`,
		},
	}, nil); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	query := setup.graph.received()[0].Query
	for key, want := range map[string]string{
		"caption": "from the JSON", "image_url": "https://example.test/a.jpg", "is_carousel_item": "false",
		"retries": "3", "targeting": `{"geo":["US"]}`, "fields": "id,permalink", "access_token": graphToken,
	} {
		if got := query.Get(key); got != want {
			t.Errorf("query %s = %q, want %q", key, got, want)
		}
	}

	for _, broken := range []string{`{"caption":`, `["caption"]`} {
		_, err := setup.run(t, map[string]any{"node": "me", "options": map[string]any{"queryParametersJson": broken}}, nil)
		if err == nil || !strings.Contains(err.Error(), "Query parameters JSON") {
			t.Errorf("JSON %s: error = %v, want the JSON named", broken, err)
		}
	}
	if got := len(setup.graph.received()); got != 1 {
		t.Errorf("the broken JSON sent requests: %d calls, want 1", got)
	}
}

// A page token the workflow passes as access_token is what is sent, as n8n
// sends it, so a workflow can post as a page; and it is kept out of an error.
func TestFacebookGraphSendsAnAccessTokenTheWorkflowSets(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, func(graphCall) (int, string) {
		return http.StatusBadRequest, `{"error":{"message":"Malformed access token EAAB-page-token-77","type":"OAuthException","code":190}}`
	})
	_, err := setup.run(t, map[string]any{
		"httpRequestMethod": "POST", "node": "1029", "edge": "feed",
		"options": map[string]any{"queryParameters": map[string]any{"parameter": []any{
			map[string]any{"name": "access_token", "value": "EAAB-page-token-77"},
		}}},
	}, nil)
	if got := setup.graph.received()[0].Query["access_token"]; len(got) != 1 || got[0] != "EAAB-page-token-77" {
		t.Errorf("access_token = %v, want the workflow's page token alone", got)
	}
	if err == nil || strings.Contains(err.Error(), "EAAB-page-token-77") || strings.Contains(err.Error(), graphToken) {
		t.Errorf("error = %v, want a failure that carries neither token", err)
	}
}

// Graph writes the token a list was read with into its paging links. A
// successful answer reaches the workflow without it: the access_token
// parameter is taken out of each next and previous link, the cursors and the
// other parameters kept in their order, nested paging included, and a token
// anywhere else in the answer is replaced. That holds for the credential's
// token and for a page token the step sets itself.
func TestFacebookGraphKeepsTheTokenOutOfASuccessfulAnswer(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, func(call graphCall) (int, string) {
		token := url.QueryEscape(call.Query.Get("access_token"))
		page := "https://graph.facebook.com/v20.0/1029/feed?limit=2&access_token=" + token + "&after=QVFIUmFh"
		return http.StatusOK, `{
			"data": [{"id": "1029_1", "comments": {"data": [], "paging": {
				"cursors": {"before": "MTA", "after": "MjA"},
				"next": "https://graph.facebook.com/v20.0/1029_1/comments?access_token=` + token + `&pretty=0&limit=25&after=MjA"}}}],
			"paging": {"cursors": {"before": "QVFIUmJi", "after": "QVFIUmFh"}, "next": "` + page + `",
				"previous": "https://graph.facebook.com/v20.0/1029/feed?access_token=` + token + `&limit=2&before=QVFIUmJi"},
			"debug": "read with ` + call.Query.Get("access_token") + `",
			"escaped": "token=` + token + `"
		}`
	})
	pageToken := "EAAB-page|token/77"
	for name, parameters := range map[string]map[string]any{
		"the credential's token": {"graphApiVersion": "v20.0", "node": "1029", "edge": "feed"},
		"a page token": {"graphApiVersion": "v20.0", "node": "1029", "edge": "feed", "options": map[string]any{
			"queryParameters": map[string]any{"parameter": []any{map[string]any{"name": "access_token", "value": pageToken}}},
		}},
	} {
		output, err := setup.run(t, parameters, nil)
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", name, err)
		}
		answer := output[0][0].JSON
		encoded, _ := json.Marshal(answer)
		for _, token := range []string{graphToken, pageToken, url.QueryEscape(pageToken)} {
			if strings.Contains(string(encoded), token) {
				t.Errorf("%s: the answer carries a token: %s", name, encoded)
			}
		}
		if strings.Contains(string(encoded), "access_token") {
			t.Errorf("%s: the answer still names access_token: %s", name, encoded)
		}
		paging, _ := answer["paging"].(map[string]any)
		if got := paging["next"]; got != "https://graph.facebook.com/v20.0/1029/feed?limit=2&after=QVFIUmFh" {
			t.Errorf("%s: paging.next = %v, want the link with its limit and cursor and no token", name, got)
		}
		if got := paging["previous"]; got != "https://graph.facebook.com/v20.0/1029/feed?limit=2&before=QVFIUmJi" {
			t.Errorf("%s: paging.previous = %v, want the link with its limit and cursor and no token", name, got)
		}
		cursors, _ := paging["cursors"].(map[string]any)
		if cursors["after"] != "QVFIUmFh" {
			t.Errorf("%s: paging.cursors = %v, want them as Graph wrote them", name, cursors)
		}
		data, _ := answer["data"].([]any)
		first, _ := data[0].(map[string]any)
		comments, _ := first["comments"].(map[string]any)
		nested, _ := comments["paging"].(map[string]any)
		if got := nested["next"]; got != "https://graph.facebook.com/v20.0/1029_1/comments?pretty=0&limit=25&after=MjA" {
			t.Errorf("%s: nested paging.next = %v, want it without the token", name, got)
		}
		if answer["debug"] != "read with **hidden**" || answer["escaped"] != "token=**hidden**" {
			t.Errorf("%s: debug = %v and escaped = %v, want the token hidden", name, answer["debug"], answer["escaped"])
		}
	}
}

// A file from the item's binary data goes as multipart form data under its
// own file name and media type, in the form field file or the one the binary
// property names, with the query parameters still in the URL and the body's
// length sent ahead of it rather than chunked.
func TestFacebookGraphUploadsTheItemsFileAsMultipart(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, func(graphCall) (int, string) { return http.StatusOK, `{"id":"photo-1","post_id":"1029_5"}` })
	store, err := binary.NewFileStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	scoped := binary.For(store, "tenant-a", "exec-1")
	photo := []byte("\xff\xd8\xff\xe0 not really a jpeg \x00\x01")
	reference, err := scoped.Put("sunset.jpg", "image/jpeg", bytes.NewReader(photo))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	portrait := []byte("\x89PNG\r\n\x1a\n a different file")
	other, err := scoped.Put("portrait.png", "image/png", bytes.NewReader(portrait))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	setup.request.Binaries = scoped
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"caption": "Sunset"}, Binary: map[string]workflow.BinaryRef{"data": reference, "image": other}}}}

	for _, test := range []struct {
		property, field, fileName, mediaType string
		contents                             []byte
	}{
		{"data", "file", "sunset.jpg", "image/jpeg", photo},
		{"", "file", "sunset.jpg", "image/jpeg", photo},
		{"source:image", "source", "portrait.png", "image/png", portrait},
	} {
		parameters := map[string]any{
			"httpRequestMethod": "POST", "graphApiVersion": "v21.0", "node": "me", "edge": "photos", "sendBinaryData": true,
			"options": map[string]any{"queryParameters": map[string]any{"parameter": []any{
				map[string]any{"name": "caption", "value": map[string]any{"mode": "expression", "value": "{{ $json.caption }}"}},
			}}},
		}
		if test.property != "" {
			parameters["binaryPropertyName"] = test.property
		}
		output, err := setup.run(t, parameters, input)
		if err != nil {
			t.Fatalf("%q: Execute() error = %v", test.property, err)
		}
		if output[0][0].JSON["id"] != "photo-1" {
			t.Errorf("%q: output = %#v, want the API's answer", test.property, output[0][0].JSON)
		}
		calls := setup.graph.received()
		call := calls[len(calls)-1]
		if call.RawPath != "/v21.0/me/photos" || call.Query.Get("caption") != "Sunset" || call.Query.Get("access_token") != graphToken {
			t.Errorf("%q: sent %s?%s, want the photos edge with the caption and token in the query", test.property, call.RawPath, call.Query.Encode())
		}
		mediaType, params, err := mime.ParseMediaType(call.ContentType)
		if err != nil || mediaType != "multipart/form-data" {
			t.Fatalf("%q: Content-Type = %q, want multipart/form-data", test.property, call.ContentType)
		}
		reader := multipart.NewReader(bytes.NewReader(call.Body), params["boundary"])
		part, err := reader.NextPart()
		if err != nil {
			t.Fatalf("%q: read the first part: %v", test.property, err)
		}
		contents, _ := io.ReadAll(part)
		if part.FormName() != test.field || part.FileName() != test.fileName || part.Header.Get("Content-Type") != test.mediaType || !bytes.Equal(contents, test.contents) {
			t.Errorf("%q: part %q file %q type %q (%d bytes), want %s, %s, %s and the file's %d bytes",
				test.property, part.FormName(), part.FileName(), part.Header.Get("Content-Type"), len(contents),
				test.field, test.fileName, test.mediaType, len(test.contents))
		}
		if call.ContentLength != int64(len(call.Body)) {
			t.Errorf("%q: Content-Length = %d for a body of %d bytes, want the length sent ahead of it", test.property, call.ContentLength, len(call.Body))
		}
		if _, err := reader.NextPart(); !errors.Is(err, io.EOF) {
			t.Errorf("%q: a second part follows (%v), want the file alone", test.property, err)
		}
	}

	// A field that an expression was to name and did not is not the one under data.
	sent := len(setup.graph.received())
	if _, err := setup.run(t, map[string]any{"httpRequestMethod": "POST", "node": "me", "edge": "photos", "sendBinaryData": true,
		"binaryPropertyName": expr("{{ $json.missing }}")}, input); err == nil || !strings.Contains(err.Error(), "binaryPropertyName is an expression that came out empty") || len(setup.graph.received()) != sent {
		t.Errorf("error = %v, want the field named and nothing sent", err)
	}

	// A GET never carries a body, whatever Send Binary File says.
	if _, err := setup.run(t, map[string]any{"node": "me", "sendBinaryData": true}, input); err != nil {
		t.Fatalf("GET with sendBinaryData: Execute() error = %v", err)
	}
	calls := setup.graph.received()
	if last := calls[len(calls)-1]; last.Method != http.MethodGet || len(last.Body) != 0 {
		t.Errorf("GET with sendBinaryData sent %s with %d body bytes, want a GET with none", last.Method, len(last.Body))
	}
}

// A file larger than the node uploads in one request is refused from the size
// the store knows, before a byte of it is read, and nothing is sent. The store
// here takes files four times that size, as an operator's raised limit would.
// A store that knows no size has the file read up to the limit and no
// further.
func TestFacebookGraphRefusesAFileLargerThanOneUploadCarries(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, graphOK)
	store, err := binary.NewFileStore(t.TempDir(), 100<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	scoped := binary.For(store, "tenant-a", "exec-1")
	counted := &countingBinaries{BinaryStore: scoped}
	setup.request.Binaries = counted
	const limit = 25 << 20
	parameters := map[string]any{"httpRequestMethod": "POST", "graphApiVersion": "v22.0", "node": "1029", "edge": "videos",
		"hostUrl": "graph-video.facebook.com", "sendBinaryData": true}
	for _, test := range []struct {
		size   int64
		passes bool
	}{
		{limit, true},
		{limit + 1, false},
		{limit + 1<<20, false},
	} {
		reference, err := scoped.Put("clip.mp4", "video/mp4", io.LimitReader(zeroes{}, test.size))
		if err != nil {
			t.Fatalf("Put(%d bytes) error = %v", test.size, err)
		}
		before := len(setup.video.received())
		input := workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}}}}
		_, err = setup.run(t, parameters, input)
		sent := len(setup.video.received()) - before
		if test.passes {
			calls := setup.video.received()
			if err != nil || sent != 1 || calls[len(calls)-1].ContentLength <= test.size {
				t.Errorf("%d bytes: error = %v, %d requests sent, want the file uploaded", test.size, err, sent)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "25 MiB") || !strings.Contains(err.Error(), `binary field "data"`) {
			t.Errorf("%d bytes: error = %v, want the file refused naming the field and the 25 MiB limit", test.size, err)
		}
		if sent != 0 {
			t.Errorf("%d bytes: %d requests sent, want none", test.size, sent)
		}
		// A reference that says nothing of its size is refused from the size
		// the store reports, still without reading the file.
		unsized := reference
		unsized.Size = 0
		counted.read.Store(0)
		input = workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": unsized}}}}
		if _, err := setup.run(t, parameters, input); err == nil || !strings.Contains(err.Error(), "25 MiB") {
			t.Errorf("a reference with no size over a %d-byte file: error = %v, want it refused by the store's size", test.size, err)
		}
		if read := counted.read.Load(); read != 0 {
			t.Errorf("%d bytes: %d bytes were read before the refusal, want none", test.size, read)
		}
		// With neither knowing the size, the file is read up to one byte
		// past the limit, which is how it is found too large.
		counted.hideSize = true
		counted.read.Store(0)
		if _, err := setup.run(t, parameters, input); err == nil || !strings.Contains(err.Error(), "25 MiB") {
			t.Errorf("no size known for a %d-byte file: error = %v, want it refused once read", test.size, err)
		}
		if read := counted.read.Load(); read > limit+1 {
			t.Errorf("no size known: %d bytes were read, want no more than the limit and one", read)
		}
		counted.hideSize = false
		if sent := len(setup.video.received()) - before; sent != 0 {
			t.Errorf("%d bytes: %d requests sent, want none", test.size, sent)
		}
		// A reference that says it is too large is refused before the store
		// is asked for it.
		claimed := reference
		claimed.ID = "never-stored"
		claimed.Size = test.size
		input = workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": claimed}}}}
		if _, err := setup.run(t, parameters, input); err == nil || !strings.Contains(err.Error(), "25 MiB") {
			t.Errorf("a reference claiming %d bytes: error = %v, want it refused by its size", test.size, err)
		}
	}
}

// countingBinaries counts the bytes read from the files it serves, and can
// leave their size out, as a store that does not know it would.
type countingBinaries struct {
	engine.BinaryStore
	hideSize bool
	read     atomic.Int64
}

func (store *countingBinaries) Get(id string) (io.ReadCloser, workflow.BinaryRef, error) {
	body, resolved, err := store.BinaryStore.Get(id)
	if err != nil {
		return nil, resolved, err
	}
	if store.hideSize {
		resolved.Size = 0
	}
	return countedBody{ReadCloser: body, read: &store.read}, resolved, nil
}

type countedBody struct {
	io.ReadCloser
	read *atomic.Int64
}

func (body countedBody) Read(buffer []byte) (int, error) {
	count, err := body.ReadCloser.Read(buffer)
	body.read.Add(int64(count))
	return count, err
}

// zeroes reads as an endless run of zero bytes.
type zeroes struct{}

func (zeroes) Read(buffer []byte) (int, error) {
	clear(buffer)
	return len(buffer), nil
}

// A binary field the item does not carry fails the item by name and sends
// nothing; so does a run with no binary store.
func TestFacebookGraphRefusesAMissingBinaryField(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, graphOK)
	store, _ := binary.NewFileStore(t.TempDir(), 1<<20)
	setup.request.Binaries = binary.For(store, "tenant-a", "exec-1")
	parameters := map[string]any{"httpRequestMethod": "POST", "node": "me", "edge": "photos", "sendBinaryData": true, "binaryPropertyName": "picture"}
	_, err := setup.run(t, parameters, oneItem())
	if err == nil || !strings.Contains(err.Error(), `binary field "picture"`) {
		t.Errorf("error = %v, want the missing binary field named", err)
	}
	setup.request.Binaries = nil
	input := workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"picture": {ID: "x", FileName: "a.png"}}}}}
	if _, err := setup.run(t, parameters, input); err == nil || !strings.Contains(err.Error(), "no binary store") {
		t.Errorf("error = %v, want the missing store named", err)
	}
	if got := len(setup.graph.received()); got != 0 {
		t.Errorf("the refused uploads sent %d requests, want none", got)
	}
}

// A refusal from the Graph API fails the item with Graph's own message,
// type, code and trace ID, with the status as httpCode for a flow to branch
// on and the codes as the numbers Graph wrote, and never with the token, even
// when Graph echoes it. An error object in a 200 is data, as n8n returns it,
// a body that is not JSON is named, and a long body is cut without splitting
// a character.
func TestFacebookGraphFailsTheItemWithGraphsError(t *testing.T) {
	t.Parallel()
	answers := map[string]struct {
		status int
		body   string
	}{
		"/v20.0/denied":    {http.StatusBadRequest, `{"error":{"message":"Invalid OAuth access token - Cannot parse access token ` + graphToken + `","type":"OAuthException","code":190,"error_subcode":463,"fbtrace_id":"AbC123"}}`},
		"/v20.0/soft":      {http.StatusOK, `{"error":{"message":"(#10) Application does not have permission","type":"OAuthException","code":10}}`},
		"/v20.0/gateway":   {http.StatusBadGateway, "<html>\n<body>Bad gateway</body>\n</html>"},
		"/v20.0/notjson":   {http.StatusOK, "plain text"},
		"/v20.0/truthy":    {http.StatusOK, "true"},
		"/v20.0/nothing":   {http.StatusOK, ""},
		"/v20.0/forbidden": {http.StatusForbidden, `{"error":"just a string"}`},
		"/v20.0/long":      {http.StatusBadGateway, strings.Repeat("a", 299) + strings.Repeat("é", 200)},
	}
	setup := newGraphSetup(t, func(call graphCall) (int, string) {
		answer := answers[call.RawPath]
		return answer.status, answer.body
	})
	run := func(node string) (workflow.NodeOutput, error) {
		return setup.run(t, map[string]any{"graphApiVersion": "v20.0", "node": node}, nil)
	}

	_, err := run("denied")
	var graphErr *nodes.FacebookGraphError
	if !errors.As(err, &graphErr) {
		t.Fatalf("error = %v (%T), want a FacebookGraphError", err, err)
	}
	for _, want := range []string{"400", "GET /v20.0/denied", "Invalid OAuth access token", "OAuthException", "190", "463", "AbC123"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
	if strings.Contains(err.Error(), graphToken) {
		t.Errorf("error %q carries the token", err)
	}
	fields := graphErr.ItemErrorFields()
	if fields["httpCode"] != "400" || fields["type"] != "OAuthException" || fields["code"] != float64(190) ||
		fields["error_subcode"] != float64(463) || fields["fbtrace_id"] != "AbC123" {
		t.Errorf("item error fields = %#v, want httpCode, type, the numeric code and subcode, and fbtrace_id", fields)
	}
	for key, value := range fields {
		if text, _ := value.(string); strings.Contains(text, graphToken) {
			t.Errorf("item error field %s carries the token", key)
		}
	}

	soft, err := run("soft")
	if err != nil {
		t.Errorf("200 with an error object: error = %v, want it returned as data", err)
	} else if graphError, _ := soft[0][0].JSON["error"].(map[string]any); graphError["code"] != float64(10) ||
		!strings.Contains(graphText(graphError["message"]), "does not have permission") {
		t.Errorf("200 with an error object: item = %#v, want Graph's error object as it was written", soft[0][0].JSON)
	}
	if _, err := run("long"); err == nil || !utf8.ValidString(err.Error()) || !strings.HasSuffix(err.Error(), "…") {
		t.Errorf("a long body: error = %q, want it cut short on a character boundary", err)
	}
	if _, err := run("gateway"); err == nil || !strings.Contains(err.Error(), "502") || !strings.Contains(err.Error(), "Bad gateway") {
		t.Errorf("502: error = %v, want the status and the body", err)
	}
	if _, err := run("forbidden"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("403 with an error that is not an object: error = %v, want the status", err)
	}
	if _, err := run("notjson"); err == nil || !strings.Contains(err.Error(), "not JSON") {
		t.Errorf("200 that is not JSON: error = %v, want it named", err)
	}
	output, err := run("truthy")
	if err != nil || output[0][0].JSON["data"] != true {
		t.Errorf("a bare true: output = %#v, error = %v, want it under data", output, err)
	}
	output, err = run("nothing")
	if err != nil || len(output[0]) != 1 || len(output[0][0].JSON) != 0 {
		t.Errorf("an empty 200: output = %#v, error = %v, want one empty item", output, err)
	}
}

// Without a credential nothing is sent anonymously, and a credential is not
// carried to a host outside its scope.
func TestFacebookGraphNeedsItsCredentialAndKeepsItInScope(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, graphOK)
	ir := graphIR(map[string]any{"node": "me"})
	ir.Credentials = nil
	if _, err := setup.executor.Execute(context.Background(), ir, oneItem(), setup.request); err == nil {
		t.Error("Execute() without a credential succeeded, want it refused")
	}
	scoped := setup.request
	scoped.Credentials = chatCredentials{"meta": engine.Credential{
		Name: "Meta", Type: nodes.FacebookGraphAPICredentialType, Fields: map[string]string{"accessToken": graphToken},
		AllowedDomains: []string{"graph.facebook.com"},
	}}
	_, err := setup.executor.Execute(context.Background(), graphIR(map[string]any{"node": "me"}), oneItem(), scoped)
	if err == nil || strings.Contains(err.Error(), graphToken) {
		t.Errorf("Execute() to a host outside the credential's scope = %v, want it refused without the token", err)
	}
	if got := len(setup.graph.received()); got != 0 {
		t.Errorf("%d requests were sent, want none", got)
	}
}
