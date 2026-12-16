package n8n_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The HTTP Request's binary body, its "Using JSON" query and headers built by
// an expression, and allowUnauthorizedCerts: three shapes from n8n's
// most-viewed templates that blocked their import.

// seenRequest is what the fake upstream kept of one request.
type seenRequest struct {
	rawQuery    string
	header      http.Header
	body        []byte
	contentType string
}

func recordingUpstream(t *testing.T) (*httptest.Server, func() []seenRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []seenRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, seenRequest{rawQuery: r.URL.RawQuery, header: r.Header.Clone(), body: body, contentType: r.Header.Get("Content-Type")})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(server.Close)
	return server, func() []seenRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]seenRequest(nil), seen...)
	}
}

// runImportedHTTP executes an imported HTTP Request against a loopback
// upstream, which the default policy refuses.
func runImportedHTTP(t *testing.T, imported workflow.Node, url string, items []workflow.Item, store engine.BinaryStore) error {
	t.Helper()
	definition, found := registry(t).Lookup(imported.Type, imported.TypeVersion)
	if !found {
		t.Fatalf("%s is not registered", imported.Type)
	}
	parameters := map[string]any{}
	for key, value := range imported.Parameters {
		parameters[key] = value
	}
	parameters["url"] = url
	policy := safehttp.DefaultPolicy()
	policy.AllowPrivateNetworks = true
	_, err := nodes.NewHTTPExecutor(policy).Execute(context.Background(), workflow.IRNode{
		ID: imported.ID, Name: imported.Name, Type: imported.Type, TypeVersion: imported.TypeVersion,
		Parameters: parameters, Definition: definition,
	}, workflow.NodeInput{"main": items}, engine.Request{Binaries: store})
	return err
}

func exportedCall(t *testing.T, document workflow.Document) n8n.Node {
	t.Helper()
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	for _, candidate := range exported.Document.Nodes {
		if candidate.Name == "Call" {
			return candidate
		}
	}
	t.Fatal("the exported document has no node named Call")
	return n8n.Node{}
}

func noBlockingIssues(t *testing.T, result n8n.ImportResult) {
	t.Helper()
	for _, issue := range result.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			t.Errorf("blocking issue on %s: %s", issue.Field, issue.Reason)
		}
	}
}

func TestBinaryDataBodyImportsAndSendsTheItemsFile(t *testing.T) {
	t.Parallel()
	result := importFixture(t, httpFixture("4.2", `{
	  "method": "PUT", "url": "https://storage.example.com/upload",
	  "sendBody": true, "contentType": "binaryData", "inputDataFieldName": "photo", "options": {}
	}`, `{}`))
	noBlockingIssues(t, result)
	for _, field := range []string{"contentType", "inputDataFieldName"} {
		if issue, found := issueOn(result, field); found {
			t.Errorf("%s is still reported: %+v", field, issue)
		}
	}
	imported := nodeByName(result.Document, "Call")
	if imported.Parameters["bodyType"] != nodes.HTTPBodyBinary || imported.Parameters["inputDataFieldName"] != "photo" {
		t.Fatalf("parameters = %v", imported.Parameters)
	}
	document := result.Document
	document.ID = "wf_upload"
	if _, err := workflow.Compile(document, registry(t)); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	// It runs: the stored bytes go out as the body, typed by the binary.
	server, seen := recordingUpstream(t)
	store := binaryStoreForImport(t)
	payload := []byte{0xff, 0xd8, 0xff, 0xe0, 'J', 'F', 'I', 'F', 0x00}
	reference, err := store.Put("cat.jpg", "image/jpeg", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if err := runImportedHTTP(t, imported, server.URL, []workflow.Item{
		{JSON: map[string]any{}, Binary: map[string]workflow.BinaryRef{"photo": reference}},
	}, store); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := seen(); len(got) != 1 || !bytes.Equal(got[0].body, payload) || got[0].contentType != "image/jpeg" {
		t.Fatalf("sent = %+v", got)
	}

	// And it goes back to n8n under n8n's names.
	call := exportedCall(t, document)
	if call.Parameters["contentType"] != "binaryData" || call.Parameters["inputDataFieldName"] != "photo" {
		t.Fatalf("exported parameters = %v", call.Parameters)
	}

	// With no field named, n8n's default and the node's are both `data`.
	result = importFixture(t, httpFixture("4.2", `{"method":"POST","url":"https://x.example.com","sendBody":true,"contentType":"binaryData"}`, `{}`))
	imported = nodeByName(result.Document, "Call")
	if _, carried := imported.Parameters["inputDataFieldName"]; carried || imported.Parameters["bodyType"] != nodes.HTTPBodyBinary {
		t.Fatalf("parameters = %v", imported.Parameters)
	}
	document = result.Document
	document.ID = "wf_upload_default"
	if call := exportedCall(t, document); call.Parameters["inputDataFieldName"] != "data" {
		t.Fatalf("exported inputDataFieldName = %#v, want data", call.Parameters["inputDataFieldName"])
	}
}

// The templates' shapes: an expression returning the whole object, and JSON
// text with templates inside it.
func TestJSONQueryAndHeadersFromAnExpressionImportAndResolvePerItem(t *testing.T) {
	t.Parallel()
	result := importFixture(t, httpFixture("4.2", `{
	  "method": "GET", "url": "https://api.example.com/search",
	  "sendQuery": true, "specifyQuery": "json",
	  "jsonQuery": "={{ { \"q\": $json.term, \"tags\": $json.tags, \"limit\": 10 } }}",
	  "sendHeaders": true, "specifyHeaders": "json",
	  "jsonHeaders": "={\n  \"X-Tenant\": \"{{ $json.tenant }}\"\n}",
	  "options": {}
	}`, `{}`))
	noBlockingIssues(t, result)
	imported := nodeByName(result.Document, "Call")
	if imported.Parameters["specifyQuery"] != nodes.HTTPSpecifyJSON || imported.Parameters["specifyHeaders"] != nodes.HTTPSpecifyJSON {
		t.Fatalf("parameters = %v", imported.Parameters)
	}
	if query, _ := imported.Parameters["jsonQuery"].(map[string]any); query["mode"] != "expression" {
		t.Fatalf("jsonQuery = %#v, want the expression carried", imported.Parameters["jsonQuery"])
	}
	document := result.Document
	document.ID = "wf_search"
	if _, err := workflow.Compile(document, registry(t)); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	server, seen := recordingUpstream(t)
	if err := runImportedHTTP(t, imported, server.URL, []workflow.Item{
		{JSON: map[string]any{"term": "kilas flow", "tags": []any{"a", "b"}, "tenant": "acme"}},
		{JSON: map[string]any{"term": "n8n", "tags": []any{}, "tenant": "globex"}},
	}, nil); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	got := seen()
	if len(got) != 2 {
		t.Fatalf("%d requests sent", len(got))
	}
	// A list goes out with indices, n8n's default when no array format is set.
	if got[0].rawQuery != "limit=10&q=kilas+flow&tags%5B0%5D=a&tags%5B1%5D=b" || got[0].header.Get("X-Tenant") != "acme" {
		t.Errorf("first request: %q, X-Tenant %q", got[0].rawQuery, got[0].header.Get("X-Tenant"))
	}
	if got[1].rawQuery != "limit=10&q=n8n" || got[1].header.Get("X-Tenant") != "globex" {
		t.Errorf("second request: %q, X-Tenant %q", got[1].rawQuery, got[1].header.Get("X-Tenant"))
	}

	// Exported as it came: the expression, under n8n's names.
	call := exportedCall(t, document)
	if call.Parameters["specifyQuery"] != "json" || call.Parameters["jsonQuery"] != `={{ { "q": $json.term, "tags": $json.tags, "limit": 10 } }}` {
		t.Errorf("exported query = %v / %#v", call.Parameters["specifyQuery"], call.Parameters["jsonQuery"])
	}
	if call.Parameters["specifyHeaders"] != "json" || call.Parameters["jsonHeaders"] != "={\n  \"X-Tenant\": \"{{ $json.tenant }}\"\n}" {
		t.Errorf("exported headers = %v / %#v", call.Parameters["specifyHeaders"], call.Parameters["jsonHeaders"])
	}
	if _, present := call.Parameters["queryParameters"]; present {
		t.Errorf("exported queryParameters beside jsonQuery: %v", call.Parameters["queryParameters"])
	}
}

func TestFixedJSONQueryImportsAsRowsUnlessItHoldsAList(t *testing.T) {
	t.Parallel()
	plain := nodeByName(importFixture(t, httpFixture("4.2", `{
	  "method": "GET", "url": "https://api.example.com", "sendQuery": true, "specifyQuery": "json",
	  "jsonQuery": "{\"q\": \"cats\", \"page\": 2}"
	}`, `{}`)).Document, "Call")
	if rows, _ := plain.Parameters["queryParameters"].(map[string]any); rows["q"] != "cats" || plain.Parameters["specifyQuery"] != nil {
		t.Errorf("plain JSON: parameters = %v, want key/value rows", plain.Parameters)
	}

	listed := nodeByName(importFixture(t, httpFixture("4.2", `{
	  "method": "GET", "url": "https://api.example.com", "sendQuery": true, "specifyQuery": "json",
	  "jsonQuery": "{\"ids\": [1, 2]}"
	}`, `{}`)).Document, "Call")
	if listed.Parameters["specifyQuery"] != nodes.HTTPSpecifyJSON || listed.Parameters["jsonQuery"] != `{"ids": [1, 2]}` {
		t.Errorf("JSON with a list: parameters = %v, want the JSON field", listed.Parameters)
	}

	broken := importFixture(t, httpFixture("4.2", `{
	  "method": "GET", "url": "https://api.example.com", "sendQuery": true, "specifyQuery": "json",
	  "jsonQuery": "{\"q\": }"
	}`, `{}`))
	if issue, found := issueOn(broken, "jsonQuery"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("invalid JSON: issue = %+v, want it blocking", issue)
	}
}

// The HTTP Request Tool of the templates: its query is one expression over the
// model's $fromAI values.
func TestHTTPRequestToolWithAJSONQueryExpressionImportsRunnable(t *testing.T) {
	t.Parallel()
	fixture := strings.Replace(toolVariantFixture, `"queryParameters":{"parameters":[
        {"name":"latitude","value":"={{ $fromAI('latitude', 'Latitude of the city', 'number') }}"},
        {"name":"longitude","value":"={{ $fromAI('longitude', 'Longitude of the city', 'number') }}"},
        {"name":"current","value":"temperature_2m,windspeed_10m"}
      ]},`, `"specifyQuery":"json",
      "jsonQuery":"={{ { \"latitude\": $fromAI('latitude', 'Latitude of the city', 'number'), \"current\": \"temperature_2m\" } }}",`, 1)
	if fixture == toolVariantFixture {
		t.Fatal("the fixture was not rewritten")
	}
	result := importFixture(t, fixture)
	noBlockingIssues(t, result)
	tool := nodeByName(result.Document, "Get Weather")
	if tool.Type != "kilasflow.httpTool" || tool.Parameters["specifyQuery"] != nodes.HTTPSpecifyJSON {
		t.Fatalf("tool = %s %v", tool.Type, tool.Parameters)
	}
	document := result.Document
	document.ID = "wf_weather"
	for index, imported := range document.Nodes {
		if imported.Type == "kilasflow.lmChatOpenAi" {
			document.Nodes[index].Credentials = map[string]string{"openAiApi": "cred-local"}
		}
	}
	if _, err := workflow.Compile(document, registry(t)); err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
}

// n8n's "Array Format in Query Parameters" option, which decides how a list in
// the query is written. Unset, n8n writes indices.
func TestQueryParameterArraysImportsAndExportsTheArrayFormat(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		option    string
		wantQuery string
		wantParam any
	}{
		"unset":    {"", "ids%5B0%5D=1&ids%5B1%5D=2", nil},
		"indices":  {`"queryParameterArrays": "indices"`, "ids%5B0%5D=1&ids%5B1%5D=2", nil},
		"brackets": {`"queryParameterArrays": "brackets"`, "ids%5B%5D=1&ids%5B%5D=2", nodes.HTTPQueryArraysBrackets},
		"repeat":   {`"queryParameterArrays": "repeat"`, "ids=1&ids=2", nodes.HTTPQueryArraysRepeat},
	} {
		result := importFixture(t, httpFixture("4.2", `{
		  "method": "GET", "url": "https://api.example.com/search", "sendQuery": true, "specifyQuery": "json",
		  "jsonQuery": "={{ { \"ids\": $json.ids } }}",
		  "options": {`+test.option+`}
		}`, `{}`))
		noBlockingIssues(t, result)
		if issue, found := issueOn(result, "options.queryParameterArrays"); found {
			t.Errorf("%s: issue = %+v", name, issue)
		}
		imported := nodeByName(result.Document, "Call")
		if imported.Parameters["queryParameterArrays"] != test.wantParam {
			t.Errorf("%s: queryParameterArrays = %#v, want %#v", name, imported.Parameters["queryParameterArrays"], test.wantParam)
		}
		server, seen := recordingUpstream(t)
		if err := runImportedHTTP(t, imported, server.URL, []workflow.Item{{JSON: map[string]any{"ids": []any{1.0, 2.0}}}}, nil); err != nil {
			t.Fatalf("%s: Execute() error = %v", name, err)
		}
		if got := seen(); len(got) != 1 || got[0].rawQuery != test.wantQuery {
			t.Errorf("%s: requests = %+v, want query %q", name, got, test.wantQuery)
		}
		document := result.Document
		document.ID = "wf_arrays"
		options, _ := exportedCall(t, document).Parameters["options"].(map[string]any)
		if test.wantParam == nil && options["queryParameterArrays"] != nil || test.wantParam != nil && options["queryParameterArrays"] != test.wantParam {
			t.Errorf("%s: exported options = %v", name, options)
		}
	}

	unknown := importFixture(t, httpFixture("4.2", `{
	  "method": "GET", "url": "https://api.example.com", "options": {"queryParameterArrays": "comma"}
	}`, `{}`))
	if issue, found := issueOn(unknown, "options.queryParameterArrays"); !found || issue.Severity != n8n.SeverityLossy {
		t.Errorf("an unknown array format: issue = %+v, want a lossy note", issue)
	}
}

func TestAllowUnauthorizedCertsImportsWithANoteAndIsNeverCarried(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		value    string
		wantNote bool
	}{
		"on":            {"true", true},
		"by expression": {`"={{ $json.insecure }}"`, true},
		"off":           {"false", false},
	} {
		result := importFixture(t, httpFixture("4.2", `{
		  "method": "GET", "url": "https://self-signed.example.com/api",
		  "options": {"allowUnauthorizedCerts": `+test.value+`}
		}`, `{}`))
		noBlockingIssues(t, result)
		issue, found := issueOn(result, "options.allowUnauthorizedCerts")
		if found != test.wantNote {
			t.Errorf("%s: note found = %v, want %v", name, found, test.wantNote)
			continue
		}
		if found && (issue.Severity != n8n.SeverityLossy || !strings.Contains(issue.Reason, "always verifies certificates") ||
			!strings.Contains(issue.Reason, "self-signed")) {
			t.Errorf("%s: issue = %+v", name, issue)
		}
		imported := nodeByName(result.Document, "Call")
		for key := range imported.Parameters {
			if strings.Contains(strings.ToLower(key), "cert") {
				t.Errorf("%s: carried %s", name, key)
			}
		}
		document := result.Document
		document.ID = "wf_certs"
		call := exportedCall(t, document)
		if options, _ := call.Parameters["options"].(map[string]any); options["allowUnauthorizedCerts"] != nil {
			t.Errorf("%s: exported options = %v", name, options)
		}
	}
}
