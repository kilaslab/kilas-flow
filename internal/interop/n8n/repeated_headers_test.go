package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

const twoCookies = `{
  "name": "Log in",
  "nodes": [
    {"id":"w","name":"Webhook","type":"n8n-nodes-base.webhook","typeVersion":2,"position":[0,0],
     "parameters":{"path":"in","httpMethod":"POST","responseMode":"responseNode",
       "options":{"responseHeaders":{"entries":[{"name":"X-Ack","value":"1"}]}}}},
    {"id":"r","name":"Respond","type":"n8n-nodes-base.respondToWebhook","typeVersion":1.1,"position":[220,0],
     "parameters":{"respondWith":"noData","options":{"responseHeaders":{"entries":[
       {"name":"Set-Cookie","value":"session=1"},{"name":"X-Id","value":"7"},{"name":"Set-Cookie","value":"={{ $json.refresh }}"}]}}}}
  ],
  "connections": {"Webhook": {"main": [[{"node":"Respond","type":"main","index":0}]]}}
}`

// Both cookies come in, both go back, and each side says that n8n sends the
// last one alone.
func TestAHeaderListedTwiceIsCarriedBothWays(t *testing.T) {
	t.Parallel()
	first := importFixture(t, twoCookies)
	headers := nodeByName(first.Document, "Respond").Parameters["responseHeaders"]
	want := map[string]any{"X-Id": "7", "Set-Cookie": []any{"session=1", map[string]any{"mode": "expression", "value": "{{ $json.refresh }}"}}}
	if !reflect.DeepEqual(headers, any(want)) {
		t.Fatalf("responseHeaders = %#v, want %#v", headers, want)
	}
	noted := 0
	for _, issue := range first.Unsupported {
		if issue.NodeName == "Respond" && issue.Severity == n8n.SeverityLossy && strings.Contains(issue.Reason, "Set-Cookie") {
			noted++
		}
	}
	if noted != 1 {
		t.Errorf("the import says %d times that n8n sent one cookie, want once: %+v", noted, first.Unsupported)
	}

	exported, err := n8n.Export(first.Document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	encoded, err := json.Marshal(exported.Document)
	if err != nil {
		t.Fatal(err)
	}
	again := importFixture(t, string(encoded))
	if got := nodeByName(again.Document, "Respond").Parameters["responseHeaders"]; !reflect.DeepEqual(got, any(want)) {
		t.Errorf("after a round trip responseHeaders = %#v, want %#v", got, want)
	}
	reported := false
	for _, issue := range exported.Lossy {
		reported = reported || (issue.Field == "options.responseHeaders" && strings.Contains(issue.Reason, "Set-Cookie"))
	}
	if !reported {
		t.Errorf("the export does not say that n8n sends one of the two: %+v", exported.Lossy)
	}
}

// The editor stores a trigger's headers as a map, which n8n reads as none.
func TestATriggersHeadersAreExportedAsTheListN8NReads(t *testing.T) {
	t.Parallel()
	document := importFixture(t, twoCookies).Document
	for index := range document.Nodes {
		if document.Nodes[index].Name == "Webhook" {
			document.Nodes[index].Parameters["options"] = map[string]any{
				"responseHeaders": map[string]any{"X-Ack": "1", "Set-Cookie": []any{"a=1", "b=2"}},
			}
		}
	}
	exported, err := n8n.Export(document, registry(t))
	if err != nil {
		t.Fatalf("Export() error = %v", err)
	}
	options, _ := exportedNode(t, exported.Document, "Webhook").Parameters["options"].(map[string]any)
	want := map[string]any{"entries": []any{
		map[string]any{"name": "Set-Cookie", "value": "a=1"}, map[string]any{"name": "Set-Cookie", "value": "b=2"},
		map[string]any{"name": "X-Ack", "value": "1"},
	}}
	if !reflect.DeepEqual(options["responseHeaders"], any(want)) {
		t.Errorf("responseHeaders = %#v, want %#v", options["responseHeaders"], want)
	}
}

// Only cookies are kept in full: of any other header listed twice, in one spelling
// or two, the import keeps the value n8n sends.
func TestAnImportedHeaderKeepsItsLastRowInAnySpelling(t *testing.T) {
	t.Parallel()
	result := importFixture(t, strings.Replace(twoCookies, `{"name":"X-Id","value":"7"}`,
		`{"name":"content-type","value":"text/first"},{"name":"set-cookie","value":"middle=1"},{"name":"Content-Type","value":"text/last"}`, 1))
	headers := nodeByName(result.Document, "Respond").Parameters["responseHeaders"]
	want := map[string]any{"content-type": "text/last", "Set-Cookie": []any{
		"session=1", "middle=1", map[string]any{"mode": "expression", "value": "{{ $json.refresh }}"},
	}}
	if !reflect.DeepEqual(headers, any(want)) {
		t.Errorf("responseHeaders = %#v, want %#v", headers, want)
	}
}
