package nodes_test

// The Facebook Graph API node against two in-process stand-ins, one for each
// Graph host. A file of its own: the chat-ops stand-in in chatops_test.go
// decodes a JSON body and has one address, and this node sends multipart
// uploads and chooses between two hosts.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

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
			ContentType: r.Header.Get("Content-Type"), Body: body,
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

// The node splits at slashes and each part is one escaped segment, a part
// already percent-escaped is read as written, and the edge is one segment.
// A dot-segment, however it is spelled, is refused without a request, as is
// a step that names no node.
func TestFacebookGraphEscapesThePathAndRefusesDotSegments(t *testing.T) {
	t.Parallel()
	setup := newGraphSetup(t, graphOK)
	for _, test := range []struct {
		node, edge, path string
	}{
		{"me/accounts", "photos", "/me/accounts/photos"},
		{"a b/c%2Fd", "", "/a%20b/c%2Fd"},
		{"me", "insights/page_fans", "/me/insights%2Fpage_fans"},
		{"me", "feed?debug=all", "/me/feed%3Fdebug=all"},
		{"page:123", "", "/page:123"},
		{"100%", "", "/100%25"},
	} {
		if _, err := setup.run(t, map[string]any{"node": test.node, "edge": test.edge}, nil); err != nil {
			t.Fatalf("node %q edge %q: Execute() error = %v", test.node, test.edge, err)
		}
		calls := setup.graph.received()
		if got := calls[len(calls)-1]; got.RawPath != test.path || len(got.Query) != 1 {
			t.Errorf("node %q edge %q sent %s?%s, want %s with only the token", test.node, test.edge, got.RawPath, got.Query.Encode(), test.path)
		}
	}
	before := len(setup.graph.received())
	for _, parameters := range []map[string]any{
		{"node": ".."}, {"node": "me/.."}, {"node": "123/../me"}, {"node": "%2E%2E/me"}, {"node": "./me"},
		{"node": "me", "edge": ".."}, {"node": "me", "edge": "%2e%2e"},
		{"node": ""}, {"node": "   "}, {},
	} {
		_, err := setup.run(t, parameters, nil)
		if err == nil {
			t.Errorf("%v: Execute() succeeded, want it refused", parameters)
			continue
		}
		if node, _ := parameters["node"].(string); strings.TrimSpace(node) == "" && !strings.Contains(err.Error(), "names no Graph API node") {
			t.Errorf("%v: error = %v, want it to say the step names no node", parameters, err)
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
		if err == nil || !strings.Contains(err.Error(), "Query Parameters JSON") {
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

// A file from the item's binary data goes as multipart form data under its
// own file name and media type, in the form field file or the one the binary
// property names, with the query parameters still in the URL.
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
	setup.request.Binaries = scoped
	input := workflow.NodeInput{"main": {{JSON: map[string]any{"caption": "Sunset"}, Binary: map[string]workflow.BinaryRef{"data": reference, "image": reference}}}}

	for _, test := range []struct {
		property, field string
	}{
		{"data", "file"},
		{"", "file"},
		{"source:image", "source"},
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
		if part.FormName() != test.field || part.FileName() != "sunset.jpg" || part.Header.Get("Content-Type") != "image/jpeg" || !bytes.Equal(contents, photo) {
			t.Errorf("%q: part %q file %q type %q (%d bytes), want %s, sunset.jpg, image/jpeg and the file's bytes",
				test.property, part.FormName(), part.FileName(), part.Header.Get("Content-Type"), len(contents), test.field)
		}
		if _, err := reader.NextPart(); !errors.Is(err, io.EOF) {
			t.Errorf("%q: a second part follows (%v), want the file alone", test.property, err)
		}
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
// on, and never with the token, even when Graph echoes it. An error object
// in a 200 is a refusal too, and a body that is not JSON is named.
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
	if fields["httpCode"] != "400" || fields["type"] != "OAuthException" || fields["code"] != "190" || fields["fbtrace_id"] != "AbC123" {
		t.Errorf("item error fields = %#v, want httpCode, type, code and fbtrace_id", fields)
	}
	for key, value := range fields {
		if text, _ := value.(string); strings.Contains(text, graphToken) {
			t.Errorf("item error field %s carries the token", key)
		}
	}

	if _, err := run("soft"); err == nil || !strings.Contains(err.Error(), "does not have permission") {
		t.Errorf("200 with an error object: error = %v, want Graph's message", err)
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
