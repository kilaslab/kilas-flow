package n8n_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A version 1 or 2 HTTP Request names everything differently from the current
// one. What counts is the request that leaves, so each is imported and run.
func TestAVersion1Or2HTTPRequestSendsWhatItsAuthorSet(t *testing.T) {
	t.Parallel()

	item := workflow.Item{JSON: map[string]any{"id": 7.0, "name": "Ani", "body": `{"from":"item"}`}}
	for name, test := range map[string]struct {
		version     float64
		parameters  string
		method      string
		query       string
		header      string
		contentType string
		body        string
	}{
		"rows": {1, `{"requestMethod":"POST","url":"https://x.example","options":{},
		  "bodyParametersUi":{"parameter":[{"name":"name","value":"={{ $json.name }}"}]},
		  "queryParametersUi":{"parameter":[{"name":"id","value":"={{ $json.id }}"}]},
		  "headerParametersUi":{"parameter":[{"name":"X-Trace","value":"t-{{ 1 }}"}]}}`,
			"POST", "id=7", "t-{{ 1 }}", "application/json", `{"name":"Ani"}`},
		"json text": {2, `{"requestMethod":"PUT","url":"https://x.example","jsonParameters":true,"options":{},
		  "bodyParametersJson":"={\"name\": \"{{ $json.name }}\"}","queryParametersJson":"{\"id\": 7}","headerParametersJson":"={{ {\"X-Trace\": $json.name} }}"}`,
			"PUT", "id=7", "Ani", "application/json", `{"name": "Ani"}`},
		"form rows": {1, `{"requestMethod":"POST","url":"https://x.example","options":{"bodyContentType":"form-urlencoded"},
		  "bodyParametersUi":{"parameter":[{"name":"name","value":"={{ $json.name }}"}]}}`,
			"POST", "", "", "application/x-www-form-urlencoded", "name=Ani"},
		"form json": {1, `{"requestMethod":"POST","url":"https://x.example","jsonParameters":true,"options":{"bodyContentType":"form-urlencoded"},
		  "bodyParametersJson":"={\"name\": \"{{ $json.name }}\"}"}`,
			"POST", "", "", "application/x-www-form-urlencoded", "name=Ani"},
		"raw": {1, `{"requestMethod":"PATCH","url":"https://x.example","jsonParameters":true,"options":{"bodyContentType":"raw","bodyContentCustomMimeType":"text/csv"},
		  "bodyParametersJson":"=id,{{ $json.id }}"}`,
			"PATCH", "", "", "text/csv", "id,7"},
		"a get sends no body": {1, `{"url":"https://x.example","jsonParameters":true,"bodyParametersJson":"={{ $json.body }}","options":{}}`,
			"GET", "", "", "", ""},
		// Not an old version, and lost in the same way: a whole body of
		// encoded text.
		"current form text": {4.2, `{"method":"POST","url":"https://x.example","sendBody":true,"contentType":"form-urlencoded","specifyBody":"string","body":"=name={{ $json.name }}&a=1","options":{}}`,
			"POST", "", "", "application/x-www-form-urlencoded", "name=Ani&a=1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture("n8n-nodes-base.httpRequest", test.version, test.parameters))
			if len(result.Unsupported) > 0 {
				t.Errorf("issues = %+v, want none", result.Unsupported)
			}
			imported := nodeByName(result.Document, "Legacy")
			if imported.Parameters["method"] != test.method {
				t.Errorf("method = %#v, want %s", imported.Parameters["method"], test.method)
			}
			server, seen := recordingUpstream(t)
			if err := runImportedHTTP(t, imported, server.URL, []workflow.Item{item}, nil); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			sent := seen()[0]
			if sent.rawQuery != test.query || sent.header.Get("X-Trace") != test.header || sent.contentType != test.contentType || string(sent.body) != test.body {
				t.Errorf("sent query %q, X-Trace %q, %q body %s; want %q, %q, %q body %s", sent.rawQuery, sent.header.Get("X-Trace"),
					sent.contentType, sent.body, test.query, test.header, test.contentType, test.body)
			}
		})
	}
}

func TestAVersion1HTTPRequestKeepsItsResponseAndOptions(t *testing.T) {
	t.Parallel()
	result := importFixture(t, legacyNodeFixture("n8n-nodes-base.httpRequest", 1, `{"requestMethod":"POST","url":"https://x.example",
	  "responseFormat":"file","dataPropertyName":"invoice","allowUnauthorizedCerts":true,"authentication":"headerAuth",
	  "options":{"fullResponse":true,"ignoreResponseCode":true,"timeout":5000,"batchSize":2,"batchInterval":100,"proxy":"http://p.example"}}`))
	parameters := nodeByName(result.Document, "Legacy").Parameters
	for key, want := range map[string]any{
		"responseFormat": "file", "outputPropertyName": "invoice", "fullResponse": true, "neverError": true,
		"requestTimeoutSeconds": 5.0, "genericAuthType": "httpHeaderAuth",
		// POST follows a redirect only under Follow All Redirects.
		"followRedirects": false, "batchSize": 2.0, "batchIntervalMs": 100.0,
	} {
		if parameters[key] != want {
			t.Errorf("%s = %#v, want %#v", key, parameters[key], want)
		}
	}
	for _, field := range []string{"options.allowUnauthorizedCerts", "options.proxy", "authentication"} {
		if _, found := issueOn(result, field); !found {
			t.Errorf("nothing is said about %s: %+v", field, result.Unsupported)
		}
	}
}

// What the current parameters cannot say is reported on the old ones.
func TestWhatAnHTTPRequestCannotCarryIsNamed(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version    float64
		parameters string
		field      string
	}{
		"computed method":        {4.2, `{"method":"={{ $json.verb }}","url":"https://x.example"}`, "method"},
		"computed legacy method": {1, `{"requestMethod":"={{ $json.verb }}","url":"https://x.example"}`, "requestMethod"},
		"computed name":          {4.2, `{"url":"https://x.example","sendQuery":true,"queryParameters":{"parameters":[{"name":"a","value":"1"},{"name":"={{ $json.k }}","value":"2"}]}}`, "queryParameters.parameters[1]"},
		"computed legacy name":   {1, `{"url":"https://x.example","headerParametersUi":{"parameter":[{"name":"={{ $json.k }}","value":"2"}]}}`, "headerParametersUi.parameter[0]"},
		"multipart from json":    {1, `{"requestMethod":"POST","url":"https://x.example","jsonParameters":true,"options":{"bodyContentType":"multipart-form-data"},"bodyParametersJson":"={{ $json.fields }}"}`, "bodyParametersJson"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture("n8n-nodes-base.httpRequest", test.version, test.parameters))
			issue, found := issueOn(result, test.field)
			if !found || issue.Severity != n8n.SeverityBlocking || !strings.Contains(issue.Reason, "{{ $json.") {
				t.Fatalf("issues = %+v, want a blocking one on %s that shows the expression", result.Unsupported, test.field)
			}
			if len(result.Unsupported) != 1 {
				t.Errorf("issues = %+v, want the one", result.Unsupported)
			}
		})
	}
}

// A GOWA message went out with an empty body: it was written in a field the
// HTTP Request does not have.
func TestAGOWAMessageIsSentWithItsText(t *testing.T) {
	t.Parallel()
	result := importFixture(t, legacyNodeFixture("@aldinokemal2104/n8n-nodes-gowa.gowa", 1,
		`{"resource":"send","operation":"message","phone":"={{ $json.id }}","message":"Halo {{ 1 }}"}`))
	server, seen := recordingUpstream(t)
	if err := runImportedHTTP(t, nodeByName(result.Document, "Legacy"), server.URL, []workflow.Item{{JSON: map[string]any{"id": "628"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if body := string(seen()[0].body); body != `{"message":"Halo {{ 1 }}","phone":"628"}` {
		t.Errorf("body = %s", body)
	}
}
