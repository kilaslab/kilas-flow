package nodes_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const apiTemplateKey = "apitemplate-secret-key"

// apiTemplateCall is one request the stand-in received.
type apiTemplateCall struct {
	Method, Path, TemplateID, APIKey string
	Body                             any
}

// fakeAPITemplate stands in for APITemplate.io's API and for the storage its
// download links point at (/files/...).
type fakeAPITemplate struct {
	server *httptest.Server
	mu     sync.Mutex
	calls  []apiTemplateCall
}

func newFakeAPITemplate(t *testing.T, answer func(call apiTemplateCall, index int, base string) (int, string, http.Header)) *fakeAPITemplate {
	t.Helper()
	fake := &fakeAPITemplate{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		contents, _ := io.ReadAll(request.Body)
		call := apiTemplateCall{
			Method: request.Method, Path: request.URL.Path,
			TemplateID: request.URL.Query().Get("template_id"), APIKey: request.Header.Get("X-API-KEY"),
		}
		if len(contents) > 0 {
			if err := json.Unmarshal(contents, &call.Body); err != nil {
				t.Errorf("the request body is not JSON: %s", contents)
			}
		}
		fake.mu.Lock()
		index := len(fake.calls)
		fake.calls = append(fake.calls, call)
		fake.mu.Unlock()
		if strings.HasPrefix(request.URL.Path, "/files/untyped") {
			writer.Header().Set("Content-Type", "binary/octet-stream")
			_, _ = writer.Write([]byte("\x89PNG\r\n\x1a\n"))
			return
		}
		if strings.HasPrefix(request.URL.Path, "/files/") {
			writer.Header().Set("Content-Type", "image/png")
			_, _ = writer.Write([]byte("\x89PNG fake image"))
			return
		}
		status, body, header := answer(call, index, fake.server.URL)
		for key, values := range header {
			writer.Header()[key] = values
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		_, _ = writer.Write([]byte(body))
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (fake *fakeAPITemplate) received() []apiTemplateCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]apiTemplateCall(nil), fake.calls...)
}

func apiTemplateCreated(call apiTemplateCall, _ int, base string) (int, string, http.Header) {
	return http.StatusOK, `{"status":"success","download_url":"` + base + `/files/` + call.TemplateID + `.png","template_id":"` + call.TemplateID + `","transaction_ref":"tx-1"}`, nil
}

type apiTemplateRun struct {
	input    workflow.NodeInput
	binaries engine.BinaryStore
	scrub    func(string) string
}

func runAPITemplate(t *testing.T, fake *fakeAPITemplate, parameters map[string]any, options apiTemplateRun) (workflow.NodeOutput, *nodes.APITemplateIoWaits, error) {
	t.Helper()
	if options.input == nil {
		options.input = oneItem()
	}
	executor, waits := nodes.NewAPITemplateIoExecutorAt(sheetsPolicy(t, strings.TrimPrefix(fake.server.URL, "http://")), fake.server.URL+"/v2")
	resolver := chatCredentials{"cred": engine.Credential{
		Name: "APITemplate.io", Type: nodes.APITemplateIoCredentialType, Fields: map[string]string{"apiKey": apiTemplateKey},
		AllowedDomains: []string{httptestHost(fake.server.URL)},
	}}
	output, err := executor.Execute(context.Background(),
		chatIR(nodes.APITemplateIoNodeType, nodes.APITemplateIoCredentialType, parameters), options.input,
		engine.Request{Credentials: resolver, Binaries: options.binaries, ScrubSecrets: options.scrub})
	return output, waits, err
}

func bodyJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// An imported image node: the template ID resolved per item, the overrides
// given row by row, the key in its header, and APITemplate.io's answer as the
// item.
func TestAPITemplateIoCreatesAnImageWithTheOverridesRows(t *testing.T) {
	t.Parallel()
	fake := newFakeAPITemplate(t, apiTemplateCreated)
	output, _, err := runAPITemplate(t, fake, map[string]any{
		"imageTemplateId": "={{ 'tpl-' + $json.name }}",
		"overridesUi": map[string]any{"overrideValues": []any{
			map[string]any{"propertiesUi": map[string]any{"propertyValues": []any{
				map[string]any{"key": "name", "value": "text_1"},
				map[string]any{"key": "text", "value": "={{ 'Hello ' + $json.name }}"},
			}}},
			map[string]any{"propertiesUi": map[string]any{"propertyValues": []any{
				map[string]any{"key": "name", "value": "image_1"},
				map[string]any{"key": "src", "value": "https://example.com/a.png"},
			}}},
		}},
	}, apiTemplateRun{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if len(calls) != 1 {
		t.Fatalf("calls = %+v, want one", calls)
	}
	call := calls[0]
	if call.Method != http.MethodPost || call.Path != "/v2/create-image" || call.TemplateID != "tpl-Ada" || call.APIKey != apiTemplateKey {
		t.Fatalf("call = %+v", call)
	}
	want := `{"overrides":[{"name":"text_1","text":"Hello Ada"},{"name":"image_1","src":"https://example.com/a.png"}]}`
	if got := bodyJSON(t, call.Body); got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	if len(output[0]) != 1 || output[0][0].JSON["transaction_ref"] != "tx-1" || output[0][0].Binary != nil {
		t.Fatalf("output = %+v", output)
	}
}

// With no overrides an image still sends an empty list, as n8n's node does,
// and JSON overrides go as written.
func TestAPITemplateIoSendsJSONOverridesOrAnEmptyList(t *testing.T) {
	t.Parallel()
	fake := newFakeAPITemplate(t, apiTemplateCreated)
	if _, _, err := runAPITemplate(t, fake, map[string]any{"resource": "image", "operation": "create", "imageTemplateId": "tpl"}, apiTemplateRun{}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if _, _, err := runAPITemplate(t, fake, map[string]any{
		"imageTemplateId": "tpl", "jsonParameters": true,
		"overridesJson": `[{"name":"text_1","text":"hi"}]`,
	}, apiTemplateRun{}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if got := bodyJSON(t, calls[0].Body); got != `{"overrides":[]}` {
		t.Fatalf("empty body = %s", got)
	}
	if got := bodyJSON(t, calls[1].Body); got != `{"overrides":[{"name":"text_1","text":"hi"}]}` {
		t.Fatalf("JSON body = %s", got)
	}
}

// A PDF sends its properties as the body's object, from rows or JSON.
func TestAPITemplateIoCreatesAPDFFromPropertiesRowsOrJSON(t *testing.T) {
	t.Parallel()
	fake := newFakeAPITemplate(t, apiTemplateCreated)
	if _, _, err := runAPITemplate(t, fake, map[string]any{
		"resource": "pdf", "pdfTemplateId": "pdf-1",
		"propertiesUi": map[string]any{"propertyValues": []any{
			map[string]any{"key": "invoice", "value": "={{ 'INV-' + $json.name }}"},
			map[string]any{"key": "", "value": "skipped"},
		}},
	}, apiTemplateRun{}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if _, _, err := runAPITemplate(t, fake, map[string]any{
		"resource": "pdf", "pdfTemplateId": "pdf-2", "jsonParameters": true,
		"propertiesJson": `={{ JSON.stringify({ customer: $json.name, items: [1, 2] }) }}`,
	}, apiTemplateRun{}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.received()
	if calls[0].Path != "/v2/create-pdf" || calls[0].TemplateID != "pdf-1" || bodyJSON(t, calls[0].Body) != `{"invoice":"INV-Ada"}` {
		t.Fatalf("rows call = %+v", calls[0])
	}
	if calls[1].TemplateID != "pdf-2" || bodyJSON(t, calls[1].Body) != `{"customer":"Ada","items":[1,2]}` {
		t.Fatalf("JSON call = %+v", calls[1])
	}
}

// What the node refuses before sending anything.
func TestAPITemplateIoRefusesWhatItCannotSend(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		parameters map[string]any
		want       string
	}{
		"no template":          {map[string]any{"imageTemplateId": " "}, "template ID is required"},
		"empty pdf properties": {map[string]any{"resource": "pdf", "pdfTemplateId": "p"}, "at least one property"},
		"invalid overrides":    {map[string]any{"imageTemplateId": "t", "jsonParameters": true, "overridesJson": "[{"}, "not valid JSON"},
		"overrides not a list": {map[string]any{"imageTemplateId": "t", "jsonParameters": true, "overridesJson": `{"a":1}`}, "must be a list"},
		"properties not object": {map[string]any{
			"resource": "pdf", "pdfTemplateId": "p", "jsonParameters": true, "propertiesJson": "[1]",
		}, "must be a JSON object"},
		"account":           {map[string]any{"resource": "account", "operation": "get"}, "does not implement account: get"},
		"download no store": {map[string]any{"imageTemplateId": "t", "download": true}, "no binary store"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := newFakeAPITemplate(t, apiTemplateCreated)
			_, _, err := runAPITemplate(t, fake, test.parameters, apiTemplateRun{})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Execute() error = %v, want %q", err, test.want)
			}
			if calls := fake.received(); len(calls) != 0 {
				t.Fatalf("sent %+v before refusing", calls)
			}
		})
	}
}

// A refusal names the status and APITemplate.io's reason, with the key
// scrubbed; a 200 whose status is "error" is a refusal too.
func TestAPITemplateIoReportsRefusals(t *testing.T) {
	t.Parallel()
	scrub := func(text string) string { return strings.ReplaceAll(text, apiTemplateKey, "[redacted]") }
	refused := newFakeAPITemplate(t, func(apiTemplateCall, int, string) (int, string, http.Header) {
		return http.StatusUnauthorized, `{"status":"error","message":"Invalid API key ` + apiTemplateKey + `"}`, nil
	})
	_, _, err := runAPITemplate(t, refused, map[string]any{"imageTemplateId": "t"}, apiTemplateRun{scrub: scrub})
	if err == nil || !strings.Contains(err.Error(), "answered 401") || !strings.Contains(err.Error(), "Invalid API key") || strings.Contains(err.Error(), apiTemplateKey) {
		t.Fatalf("Execute() error = %v", err)
	}
	soft := newFakeAPITemplate(t, func(apiTemplateCall, int, string) (int, string, http.Header) {
		return http.StatusOK, `{"status":"error","message":"Template not found"}`, nil
	})
	_, _, err = runAPITemplate(t, soft, map[string]any{"resource": "pdf", "pdfTemplateId": "p", "jsonParameters": true, "propertiesJson": `{"a":1}`}, apiTemplateRun{})
	if err == nil || !strings.Contains(err.Error(), "refused creating the pdf: Template not found") {
		t.Fatalf("Execute() error = %v", err)
	}
}

// A rate limit is waited out as Retry-After asks, a bounded number of times.
func TestAPITemplateIoRetriesARateLimit(t *testing.T) {
	t.Parallel()
	fake := newFakeAPITemplate(t, func(call apiTemplateCall, index int, base string) (int, string, http.Header) {
		if index == 0 {
			return http.StatusTooManyRequests, `{"status":"error","message":"slow down"}`, http.Header{"Retry-After": {"3"}}
		}
		return apiTemplateCreated(call, index, base)
	})
	output, waits, err := runAPITemplate(t, fake, map[string]any{"imageTemplateId": "t"}, apiTemplateRun{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := waits.All(); len(got) != 1 || got[0] != 3*time.Second {
		t.Fatalf("waits = %v, want [3s]", got)
	}
	if len(fake.received()) != 2 || output[0][0].JSON["status"] != "success" {
		t.Fatalf("output = %+v", output)
	}

	always := newFakeAPITemplate(t, func(apiTemplateCall, int, string) (int, string, http.Header) {
		return http.StatusTooManyRequests, `{"status":"error","message":"slow down"}`, nil
	})
	_, waits, err = runAPITemplate(t, always, map[string]any{"imageTemplateId": "t"}, apiTemplateRun{})
	if err == nil || !strings.Contains(err.Error(), "answered 429") {
		t.Fatalf("Execute() error = %v", err)
	}
	if calls := always.received(); len(calls) != 4 || len(waits.All()) != 3 {
		t.Fatalf("calls = %d, waits = %v; want 4 calls and 3 waits", len(calls), waits.All())
	}
}

// Download stores the linked file under the chosen field, with the name from
// Options or the link, and fetches it without the API key.
func TestAPITemplateIoDownloadsTheFileWithoutTheKey(t *testing.T) {
	t.Parallel()
	fake := newFakeAPITemplate(t, apiTemplateCreated)
	store := binaryStore(t)
	output, _, err := runAPITemplate(t, fake, map[string]any{
		"imageTemplateId": "banner", "download": true, "binaryProperty": "picture",
	}, apiTemplateRun{binaries: store})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	reference, ok := output[0][0].Binary["picture"]
	if !ok || reference.FileName != "banner.png" || reference.MediaType != "image/png" {
		t.Fatalf("binary = %+v", output[0][0].Binary)
	}
	calls := fake.received()
	if len(calls) != 2 || calls[1].Path != "/files/banner.png" || calls[1].APIKey != "" {
		t.Fatalf("calls = %+v; the download must carry no key", calls)
	}

	named, _, err := runAPITemplate(t, fake, map[string]any{
		"imageTemplateId": "banner", "download": true, "options": map[string]any{"fileName": "={{ $json.name + '.png' }}"},
	}, apiTemplateRun{binaries: store})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if reference := named[0][0].Binary["data"]; reference.FileName != "Ada.png" {
		t.Fatalf("named binary = %+v", named[0][0].Binary)
	}
}

// A download link the egress policy does not admit is refused.
func TestAPITemplateIoRefusesADownloadLinkThePolicyForbids(t *testing.T) {
	t.Parallel()
	fake := newFakeAPITemplate(t, func(call apiTemplateCall, _ int, _ string) (int, string, http.Header) {
		return http.StatusOK, `{"status":"success","download_url":"http://169.254.169.254/latest/meta-data"}`, nil
	})
	_, _, err := runAPITemplate(t, fake, map[string]any{"imageTemplateId": "t", "download": true}, apiTemplateRun{binaries: binaryStore(t)})
	if err == nil {
		t.Fatal("Execute() downloaded from a link-local address")
	}
	if calls := fake.received(); len(calls) != 1 {
		t.Fatalf("calls = %+v", calls)
	}
}
