package nodes_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The HTTP Request's binary body and its "Using JSON" query and headers, which
// n8n's most-viewed templates use and which blocked their import.

// recordedRequest is what an upstream saw of one request.
type recordedRequest struct {
	path             string
	query            url.Values
	rawQuery         string
	header           http.Header
	body             []byte
	contentLength    int64
	transferEncoding []string
}

// requestRecorder is an upstream that keeps every request it was sent.
type requestRecorder struct {
	mu       sync.Mutex
	requests []recordedRequest
	server   *httptest.Server
}

func newRequestRecorder(t *testing.T) *requestRecorder {
	t.Helper()
	recorder := &requestRecorder{}
	recorder.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/upload", http.StatusTemporaryRedirect)
			return
		}
		body, _ := io.ReadAll(r.Body)
		recorder.mu.Lock()
		recorder.requests = append(recorder.requests, recordedRequest{
			path: r.URL.Path, query: r.URL.Query(), rawQuery: r.URL.RawQuery, header: r.Header.Clone(), body: body,
			contentLength: r.ContentLength, transferEncoding: r.TransferEncoding,
		})
		recorder.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(recorder.server.Close)
	return recorder
}

func (recorder *requestRecorder) sent() []recordedRequest {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return append([]recordedRequest(nil), recorder.requests...)
}

func binaryBodyNode(target string, extra map[string]any) workflow.IRNode {
	parameters := map[string]any{"method": "POST", "url": target, "sendBody": true, "bodyType": nodes.HTTPBodyBinary}
	for key, value := range extra {
		parameters[key] = value
	}
	return httpNode(parameters)
}

func TestHTTPRequestSendsABinaryPropertyAsTheWholeBody(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	store := binaryStore(t)
	payload := append([]byte{0x89, 'P', 'N', 'G', 0x00, 0xff}, bytes.Repeat([]byte("pixel"), 5000)...)
	reference, err := store.Put("photo.png", "image/png", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	item := workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"photo": reference}}
	run := func(ir workflow.IRNode) recordedRequest {
		t.Helper()
		before := len(upstream.sent())
		if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
			workflow.NodeInput{"main": {item}}, engine.Request{Binaries: store}); err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		sent := upstream.sent()
		if len(sent) != before+1 {
			t.Fatalf("%d requests sent, want one more", len(sent)-before)
		}
		return sent[len(sent)-1]
	}

	got := run(binaryBodyNode(upstream.server.URL+"/upload", map[string]any{"inputDataFieldName": "photo"}))
	if !bytes.Equal(got.body, payload) {
		t.Fatalf("body = %d bytes, want the stored %d bytes exactly", len(got.body), len(payload))
	}
	if got.header.Get("Content-Type") != "image/png" {
		t.Errorf("Content-Type = %q, want the binary's media type", got.header.Get("Content-Type"))
	}
	if got.contentLength != int64(len(payload)) || len(got.transferEncoding) != 0 {
		t.Errorf("Content-Length = %d, Transfer-Encoding = %v; want the exact length, not chunked", got.contentLength, got.transferEncoding)
	}

	// A Content-Type header the author set wins over the binary's own, in
	// either header mode and in any letter case.
	got = run(binaryBodyNode(upstream.server.URL+"/upload", map[string]any{
		"inputDataFieldName": "photo", "sendHeaders": true, "headers": map[string]any{"content-type": "application/octet-stream"},
	}))
	if got.header.Get("Content-Type") != "application/octet-stream" || !bytes.Equal(got.body, payload) {
		t.Errorf("with a header: Content-Type = %q, %d bytes", got.header.Get("Content-Type"), len(got.body))
	}
	got = run(binaryBodyNode(upstream.server.URL+"/upload", map[string]any{
		"inputDataFieldName": "photo", "sendHeaders": true, "specifyHeaders": nodes.HTTPSpecifyJSON,
		"jsonHeaders": `{"Content-Type": "image/x-png"}`,
	}))
	if got.header.Get("Content-Type") != "image/x-png" {
		t.Errorf("with a JSON header: Content-Type = %q", got.header.Get("Content-Type"))
	}

	// A 307 re-sends the body, re-read from storage.
	got = run(binaryBodyNode(upstream.server.URL+"/moved", map[string]any{"inputDataFieldName": "photo", "followRedirects": true}))
	if got.path != "/upload" || !bytes.Equal(got.body, payload) {
		t.Errorf("after a 307: path %q, %d bytes", got.path, len(got.body))
	}
}

func TestHTTPRequestBinaryBodyDefaultsToDataAndSendsAnUntypedFileAsOctetStream(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	store := binaryStore(t)
	reference, err := store.Put("blob", "", strings.NewReader("raw bytes"))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	empty, err := store.Put("empty.txt", "text/plain", strings.NewReader(""))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	items := []workflow.Item{
		{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": reference}},
		{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": empty}},
	}
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), binaryBodyNode(upstream.server.URL, nil),
		workflow.NodeInput{"main": items}, engine.Request{Binaries: store}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	sent := upstream.sent()
	if len(sent) != 2 {
		t.Fatalf("%d requests sent, want one per item", len(sent))
	}
	if string(sent[0].body) != "raw bytes" || sent[0].header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("first: body %q, Content-Type %q", sent[0].body, sent[0].header.Get("Content-Type"))
	}
	if len(sent[1].body) != 0 || sent[1].contentLength != 0 || len(sent[1].transferEncoding) != 0 {
		t.Errorf("empty file: %d bytes, Content-Length %d, Transfer-Encoding %v", len(sent[1].body), sent[1].contentLength, sent[1].transferEncoding)
	}
}

func TestHTTPRequestBinaryBodyRefusesTheItemBeforeSending(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)

	// Stored under a generous bound, read back after the operator lowered
	// binary.max_bytes: the request body is held to the bound in force now.
	root := t.TempDir()
	generous, err := binary.NewFileStore(root, 1<<20)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	strict, err := binary.NewFileStore(root, 64)
	if err != nil {
		t.Fatalf("NewFileStore() error = %v", err)
	}
	large, err := binary.For(generous, "tenant-a", "exec-1").Put("big.bin", "application/zip", bytes.NewReader(make([]byte, 65)))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	for name, test := range map[string]struct {
		item  workflow.Item
		store engine.BinaryStore
		want  []string
	}{
		"missing field": {
			item:  workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"other": large}},
			store: binary.For(strict, "tenant-a", "exec-1"),
			want:  []string{`binary property "file"`, "does not carry"},
		},
		"no binary store": {
			item: workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"file": large}},
			want: []string{`binary property "file"`, "binary.root"},
		},
		"too large": {
			item:  workflow.Item{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"file": large}},
			store: binary.For(strict, "tenant-a", "exec-1"),
			want:  []string{`binary property "file" is 65 bytes`, "binary.max_bytes (64 bytes)"},
		},
	} {
		_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(),
			binaryBodyNode(upstream.server.URL, map[string]any{"inputDataFieldName": "file"}),
			workflow.NodeInput{"main": {test.item}}, engine.Request{Binaries: test.store})
		if err == nil {
			t.Errorf("%s: Execute() succeeded", name)
			continue
		}
		for _, want := range test.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error = %q, want it to contain %q", name, err, want)
			}
		}
	}
	if sent := upstream.sent(); len(sent) != 0 {
		t.Fatalf("%d requests sent, want every item refused before sending", len(sent))
	}

	// At the bound exactly it goes.
	exact, err := binary.For(generous, "tenant-a", "exec-1").Put("ok.bin", "application/zip", bytes.NewReader(make([]byte, 64)))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(),
		binaryBodyNode(upstream.server.URL, map[string]any{"inputDataFieldName": "file"}),
		workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"file": exact}}}},
		engine.Request{Binaries: binary.For(strict, "tenant-a", "exec-1")}); err != nil {
		t.Fatalf("a payload at the bound: Execute() error = %v", err)
	}
}

func jsonQueryNode(target string, jsonQuery any) workflow.IRNode {
	return httpNode(map[string]any{
		"method": "GET", "url": target, "sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON, "jsonQuery": jsonQuery,
	})
}

func TestHTTPRequestJSONQueryResolvesPerItem(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	items := []workflow.Item{
		{JSON: map[string]any{"term": "go lang", "ids": []any{1.0, 2.0}, "big": "12345678901234567890"}},
		{JSON: map[string]any{"term": "rust", "ids": []any{}, "big": "7"}},
	}
	// An expression that returns an object.
	ir := jsonQueryNode(upstream.server.URL+"/search?key=fixed&q=stale",
		expr(`{{ {"q": $json.term, "ids": $json.ids, "page": 2, "exact": true, "empty": null} }}`))
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
		workflow.NodeInput{"main": items}, engine.Request{}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	// Text holding JSON, built from a template, with a number too large for
	// a float: it is sent as written.
	ir = jsonQueryNode(upstream.server.URL+"/search", expr(`{"q": "{{ $json.term }}", "id": {{ $json.big }}, "tags": ["a", "b"]}`))
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
		workflow.NodeInput{"main": items}, engine.Request{}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	sent := upstream.sent()
	if len(sent) != 4 {
		t.Fatalf("%d requests sent, want one per item per node", len(sent))
	}
	// A list is written with indices, as n8n writes it with no array format
	// chosen.
	want := []string{
		"empty=&exact=true&ids%5B0%5D=1&ids%5B1%5D=2&key=fixed&page=2&q=go+lang",
		"empty=&exact=true&key=fixed&page=2&q=rust",
		"id=12345678901234567890&q=go+lang&tags%5B0%5D=a&tags%5B1%5D=b",
		"id=7&q=rust&tags%5B0%5D=a&tags%5B1%5D=b",
	}
	for index, request := range sent {
		if request.rawQuery != want[index] {
			t.Errorf("request %d query = %q, want %q", index, request.rawQuery, want[index])
		}
	}
}

func TestHTTPRequestJSONQueryWritesListsInTheChosenArrayFormat(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	want := map[string]string{
		"":                            "ids%5B0%5D=1&ids%5B1%5D=2&q=x",
		nodes.HTTPQueryArraysIndices:  "ids%5B0%5D=1&ids%5B1%5D=2&q=x",
		nodes.HTTPQueryArraysBrackets: "ids%5B%5D=1&ids%5B%5D=2&q=x",
		nodes.HTTPQueryArraysRepeat:   "ids=1&ids=2&q=x",
	}
	for format, query := range want {
		ir := jsonQueryNode(upstream.server.URL, `{"ids": [1, 2], "q": "x"}`)
		if format != "" {
			ir.Parameters["queryParameterArrays"] = format
		}
		before := len(upstream.sent())
		if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
			workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{}); err != nil {
			t.Fatalf("%q: Execute() error = %v", format, err)
		}
		if got := upstream.sent()[before].rawQuery; got != query {
			t.Errorf("array format %q: query = %q, want %q", format, got, query)
		}
	}
	ir := jsonQueryNode(upstream.server.URL, `{"ids": [1]}`)
	ir.Parameters["queryParameterArrays"] = "comma"
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
		workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{}); err == nil || !strings.Contains(err.Error(), "not an array format") {
		t.Errorf("an unknown array format: error = %v", err)
	}
}

func TestHTTPRequestJSONQueryRefusesWhatAQueryCannotCarry(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	for name, test := range map[string]struct {
		jsonQuery any
		want      string
	}{
		"invalid JSON":       {expr(`{"q": {{ $json.term }}}`), "jsonQuery is not valid JSON"},
		"an array":           {`[1, 2]`, "jsonQuery must be a JSON object, not an array"},
		"a number":           {expr(`{{ 42 }}`), "jsonQuery must be a JSON object, not a number"},
		"two values":         {`{"a": 1} {"b": 2}`, "more than one JSON value"},
		"a nested object":    {expr(`{{ {"filter": {"status": "open"}} }}`), `query parameter "filter" is an object`},
		"a list of objects":  {`{"sort": [{"by": "date"}]}`, `element 0 of query parameter "sort" is an object`},
		"a string not JSON?": {expr(`{{ $json.term }}`), "jsonQuery is not valid JSON"},
	} {
		_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), jsonQueryNode(upstream.server.URL, test.jsonQuery),
			workflow.NodeInput{"main": {{JSON: map[string]any{"term": "go lang"}}}}, engine.Request{})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want it to contain %q", name, err, test.want)
		}
	}
	if sent := upstream.sent(); len(sent) != 0 {
		t.Fatalf("%d requests sent, want every item refused before sending", len(sent))
	}
}

func TestHTTPRequestJSONHeadersResolvePerItemAndCarryPlainValuesOnly(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	ir := httpNode(map[string]any{
		"method": "GET", "url": upstream.server.URL, "sendHeaders": true, "specifyHeaders": nodes.HTTPSpecifyJSON,
		"jsonHeaders": expr(`{{ {"X-Tenant": $json.tenant, "X-Retry": 3, "X-Debug": false} }}`),
	})
	items := []workflow.Item{{JSON: map[string]any{"tenant": "acme"}}, {JSON: map[string]any{"tenant": "globex"}}}
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{"main": items}, engine.Request{}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	sent := upstream.sent()
	if len(sent) != 2 {
		t.Fatalf("%d requests sent", len(sent))
	}
	for index, tenant := range []string{"acme", "globex"} {
		header := sent[index].header
		if header.Get("X-Tenant") != tenant || header.Get("X-Retry") != "3" || header.Get("X-Debug") != "false" {
			t.Errorf("request %d headers = %v", index, header)
		}
	}

	for name, jsonHeaders := range map[string]any{
		`header "X-Meta" is an object`:  expr(`{{ {"X-Meta": {"a": 1}} }}`),
		`header "X-List" is an array`:   `{"X-List": ["a", "b"]}`,
		`header "X-None" is null`:       `{"X-None": null}`,
		"jsonHeaders is not valid JSON": `{"X-Tenant": acme}`,
	} {
		ir.Parameters["jsonHeaders"] = jsonHeaders
		_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir, workflow.NodeInput{"main": items[:1]}, engine.Request{})
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("error = %v, want it to contain %q", err, name)
		}
	}
	if sent := upstream.sent(); len(sent) != 2 {
		t.Fatalf("%d requests sent, want the refused items unsent", len(sent))
	}
}

func TestHTTPRequestValidatesFixedJSONQueryAndHeaders(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup("kilasflow.httpRequest", workflow.V(1))
	specify := map[string]string{"jsonQuery": "specifyQuery", "jsonHeaders": "specifyHeaders"}
	base := func(field string, value any) map[string]any {
		return map[string]any{"method": "GET", "url": "https://api.test/x", specify[field]: nodes.HTTPSpecifyJSON, field: value}
	}
	for _, refused := range []map[string]any{base("jsonQuery", `{"q": }`), base("jsonHeaders", `["a"]`)} {
		if err := definition.Validate(workflow.Node{Parameters: refused}); err == nil {
			t.Errorf("%v was accepted", refused)
		}
	}
	for _, accepted := range []map[string]any{
		base("jsonQuery", `{"q": "x"}`), base("jsonQuery", expr(`{{ $json.query }}`)), base("jsonHeaders", ""),
	} {
		if err := definition.Validate(workflow.Node{Parameters: accepted}); err != nil {
			t.Errorf("%v was refused: %v", accepted, err)
		}
	}
	// A JSON field the node does not read — key/value rows are chosen, or
	// nothing is — is not checked: it is never sent.
	for _, unread := range []map[string]any{
		{"method": "GET", "url": "https://api.test/x", "jsonQuery": `{"q": }`},
		{"method": "GET", "url": "https://api.test/x", "specifyHeaders": nodes.HTTPSpecifyKeypair, "jsonHeaders": `["a"]`},
	} {
		if err := definition.Validate(workflow.Node{Parameters: unread}); err != nil {
			t.Errorf("%v was refused: %v", unread, err)
		}
	}
}

// The HTTP Request tool's JSON query is the author's expression; the model
// fills only the values it reads through $fromAI, and those arrive as data.
func TestHTTPToolJSONQueryReadsTheModelsValuesAsData(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	descriptor := map[string]any{
		"kind": "tool", "name": "probe", "description": "Probe.", "nodeName": "Probe",
		"parameters": map[string]any{
			"method": "GET", "url": upstream.server.URL + "/search",
			"sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON,
			"jsonQuery":   expr(`{{ {"q": $fromAI('q', 'the search'), "limit": $fromAI('limit', 'how many', 'number', 5), "lang": "en"} }}`),
			"sendHeaders": true, "specifyHeaders": nodes.HTTPSpecifyJSON,
			"jsonHeaders": `{"X-Client": "kilasflow"}`,
		},
		"credentials": map[string]any{},
	}
	outcome := probeTool(t, descriptor, map[string]any{"q": "{{ $execution.id }}"}, nil)
	sent := upstream.sent()
	if outcome.failed || len(sent) != 1 {
		t.Fatalf("outcome = %+v with %d requests, want one request", outcome, len(sent))
	}
	if got := sent[0].query; got.Get("q") != "{{ $execution.id }}" || got.Get("limit") != "5" || got.Get("lang") != "en" {
		t.Errorf("query = %v, want the model's text literally, the default limit and the author's lang", got)
	}
	if sent[0].header.Get("X-Client") != "kilasflow" {
		t.Errorf("headers = %v", sent[0].header)
	}

	// A model value with an object where the author expected text is refused,
	// not encoded into a query the author never wrote. The $fromAI call
	// declares a string, so the refusal comes as soon as the call is read.
	outcome = probeTool(t, descriptor, map[string]any{"q": map[string]any{"injected": "x"}}, nil)
	if !outcome.failed || !strings.Contains(outcome.failure, `tool argument "q" must be a string`) || len(upstream.sent()) != 1 {
		t.Errorf("outcome = %+v with %d requests, want the call refused", outcome, len(upstream.sent()))
	}
}

// Body fields are off the form for raw text. They must not stand in for a text
// that is empty, which with an expression is so for some items only.
func TestHTTPRequestRawBodyNeverSendsLeftoverFields(t *testing.T) {
	t.Parallel()
	leftover := map[string]any{"password": "old"}
	for name, test := range map[string]struct {
		parameters map[string]any
		want       []string
		mediaType  string
	}{
		"text":           {map[string]any{"body": "hello"}, []string{"hello", "hello"}, "text/plain"},
		"no text":        {map[string]any{"body": ""}, []string{"", ""}, "text/plain"},
		"an expression":  {map[string]any{"body": expr("{{ $json.text }}")}, []string{"first", ""}, "text/plain"},
		"never any text": {nil, []string{`{"password":"old"}`, `{"password":"old"}`}, "application/json"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			upstream := newRequestRecorder(t)
			parameters := map[string]any{"method": "POST", "url": upstream.server.URL + "/in", "sendBody": true, "bodyType": "raw", "bodyFields": leftover}
			for key, value := range test.parameters {
				parameters[key] = value
			}
			if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), httpNode(parameters), workflow.NodeInput{"main": {
				{JSON: map[string]any{"text": "first"}}, {JSON: map[string]any{"text": ""}},
			}}, engine.Request{}); err != nil {
				t.Fatal(err)
			}
			var sent []string
			for _, request := range upstream.sent() {
				sent = append(sent, string(request.body))
				if got := request.header.Get("Content-Type"); !strings.HasPrefix(got, test.mediaType) {
					t.Errorf("sent as %q, want %s", got, test.mediaType)
				}
			}
			if !reflect.DeepEqual(sent, test.want) {
				t.Errorf("sent %q, want %q", sent, test.want)
			}
		})
	}
}

// An expression that finds nothing left out what it stands for, and the request went out
// as another one: a DELETE without the query that says what to delete.
func TestHTTPRequestIsNotSentWithoutWhatAnExpressionWasToGive(t *testing.T) {
	t.Parallel()
	missing := expr("{{ $json.missing }}")
	query := func(value any) map[string]any {
		return map[string]any{"method": "DELETE", "sendQuery": true, "specifyQuery": nodes.HTTPSpecifyJSON, "jsonQuery": value}
	}
	body := func(kind string, value any) map[string]any {
		return map[string]any{"method": "PUT", "sendBody": true, "bodyType": kind, "body": value}
	}
	for name, test := range map[string]struct {
		parameters map[string]any
		// names is the field an item is refused for, and before020 whether a step
		// saved before 0.2.0 refuses it too.
		names     string
		before020 bool
	}{
		"method":              {map[string]any{"method": missing}, "method", true},
		"query":               {query(missing), "jsonQuery", true},
		"query, blank text":   {query(expr("{{ $json.blank }}")), "jsonQuery", true},
		"query, empty object": {query(expr("{{ {} }}")), "", false},
		"query, not sent":     {map[string]any{"specifyQuery": nodes.HTTPSpecifyJSON, "jsonQuery": missing}, "", false},
		"query, left blank":   {query(""), "", false},
		"JSON body":           {body("json", missing), "body", false},
		"form body":           {body("form", missing), "body", false},
		"raw body":            {body("raw", missing), "", false},
		"JSON body, blank":    {body("json", ""), "", false},
		"timeout":             {map[string]any{"requestTimeoutSeconds": missing}, "requestTimeoutSeconds", false},
		"timeout of -5":       {map[string]any{"requestTimeoutSeconds": expr("{{ -5 }}")}, "requestTimeoutSeconds", false},
		"timeout as text":     {map[string]any{"requestTimeoutSeconds": expr("{{ '20' }}")}, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, old := range []bool{false, true} {
				upstream := newRequestRecorder(t)
				parameters := map[string]any{"url": upstream.server.URL + "/orders"}
				for key, value := range test.parameters {
					parameters[key] = value
				}
				ir := httpNode(parameters)
				ir.Settings = map[string]any{workflow.OldResultsSetting: old}
				_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), ir,
					workflow.NodeInput{"main": {{JSON: map[string]any{"blank": " "}}}}, engine.Request{})
				refused := test.names != "" && (!old || test.before020)
				if (err != nil) != refused || refused && !strings.Contains(err.Error(), test.names) {
					t.Errorf("before 0.2.0 %v: error = %v, want the field %q named: %v", old, err, test.names, refused)
				}
				if sent := len(upstream.sent()); (sent == 0) != refused {
					t.Errorf("before 0.2.0 %v: %d requests sent", old, sent)
				}
			}
		})
	}
}

// The name of the file to send fell back to data, and that file went out in its place.
func TestHTTPRequestSendsNoOtherFileThanTheOneNamed(t *testing.T) {
	t.Parallel()
	store := binaryStore(t)
	other, err := store.Put("contract.pdf", "application/pdf", strings.NewReader("%PDF"))
	if err != nil {
		t.Fatal(err)
	}
	upstream := newRequestRecorder(t)
	missing := expr("{{ $json.missing }}")
	for _, parameters := range []map[string]any{
		{"bodyType": nodes.HTTPBodyBinary, "inputDataFieldName": missing},
		{"bodyType": "multipart", "formParts": map[string]any{nodes.HTTPFormPartsGroup: []any{
			map[string]any{"parameterType": nodes.HTTPFormBinary, "name": "file", "inputDataFieldName": missing}}}},
	} {
		parameters["method"], parameters["url"], parameters["sendBody"] = "POST", upstream.server.URL, true
		_, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), httpNode(parameters),
			workflow.NodeInput{"main": {{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"data": other}}}}, engine.Request{Binaries: store})
		if err == nil || !strings.Contains(err.Error(), "inputDataFieldName is an expression that came out empty") || len(upstream.sent()) != 0 {
			t.Errorf("%v: error = %v and %d requests, want the field named and nothing sent", parameters["bodyType"], err, len(upstream.sent()))
		}
	}
}

func TestHTTPRequestFormBodyKeepsTheDigitsOfALongNumber(t *testing.T) {
	t.Parallel()
	upstream := newRequestRecorder(t)
	if _, err := nodes.NewHTTPExecutor(localPolicy()).Execute(context.Background(), httpNode(map[string]any{
		"method": "POST", "url": upstream.server.URL, "sendBody": true, "bodyType": "form",
		"body": `{"chat_id": -1001234567890123456, "price": 10.50, "count": 3}`,
	}), workflow.NodeInput{}, engine.Request{}); err != nil {
		t.Fatal(err)
	}
	if got := string(upstream.sent()[0].body); got != "chat_id=-1001234567890123456&count=3&price=10.5" {
		t.Errorf("sent %s", got)
	}
}
