package n8n_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func pagesOf(pagination string) string {
	return `{"url":"https://x.example/rows","options":{"pagination":{"pagination":` + pagination + `}}}`
}

func queryRow(name string, value any) map[string]any {
	return map[string]any{"parameters": []any{map[string]any{"type": "query", "name": name, "value": value}}}
}

// The pages of an n8n HTTP Request arrive whole, and go back as they were.
func TestHTTPPagesSurviveAnImportAndAnExport(t *testing.T) {
	t.Parallel()
	next := expressionMarker("{{ $pageCount + 1 }}")
	for name, test := range map[string]struct {
		pagination string
		want       map[string]any
		exported   string
	}{
		"only what differs from the defaults": {
			`{"parameters":{"parameters":[{"name":"page","value":"={{ $pageCount + 1 }}"}]}}`,
			map[string]any{"pagination": "parameter", "pageParameters": queryRow("page", next), "pagesDoneWhen": "empty", "maxPages": 0.0},
			`{"paginationMode":"updateAParameterInEachRequest","parameters":{"parameters":[{"type":"qs","name":"page","value":"={{ $pageCount + 1 }}"}]},
			  "paginationCompleteWhen":"responseIsEmpty","limitPagesFetched":false}`,
		},
		"every place, codes and limits": {
			`{"paginationMode":"updateAParameterInEachRequest","parameters":{"parameters":[{"type":"body","name":"page","value":"={{ $pageCount + 1 }}"},
			  {"type":"headers","name":"X-Size","value":"50"},{"name":"","value":""}]},
			  "paginationCompleteWhen":"receiveSpecificStatusCodes","statusCodesWhenComplete":"404,410","limitPagesFetched":true,"maxRequests":5,"requestInterval":250}`,
			map[string]any{"pagination": "parameter", "pagesDoneWhen": "statusCodes", "pagesDoneStatusCodes": "404,410", "maxPages": 5.0, "pageIntervalMs": 250.0,
				"pageParameters": map[string]any{"parameters": []any{
					map[string]any{"type": "body", "name": "page", "value": next}, map[string]any{"type": "header", "name": "X-Size", "value": "50"}}}},
			`{"paginationMode":"updateAParameterInEachRequest","parameters":{"parameters":[{"type":"body","name":"page","value":"={{ $pageCount + 1 }}"},
			  {"type":"headers","name":"X-Size","value":"50"}]},
			  "paginationCompleteWhen":"receiveSpecificStatusCodes","statusCodesWhenComplete":"404,410","limitPagesFetched":true,"maxRequests":5,"requestInterval":250}`,
		},
		"the next address": {
			`{"paginationMode":"responseContainsNextURL","nextURL":"={{ $response.body.next }}","paginationCompleteWhen":"other",
			  "completeExpression":"={{ !$response.body.next }}","limitPagesFetched":true,"maxRequests":"={{ $json.most }}"}`,
			map[string]any{"pagination": "nextUrl", "nextPageUrl": expressionMarker("{{ $response.body.next }}"), "pagesDoneWhen": "expression",
				"pagesDoneExpression": expressionMarker("{{ !$response.body.next }}"), "maxPages": expressionMarker("{{ $json.most }}")},
			`{"paginationMode":"responseContainsNextURL","nextURL":"={{ $response.body.next }}","paginationCompleteWhen":"other",
			  "completeExpression":"={{ !$response.body.next }}","limitPagesFetched":true,"maxRequests":"={{ $json.most }}"}`,
		},
		"constants as expressions": {
			`{"paginationMode":"=responseContainsNextURL","nextURL":"={{ $response.body.next }}","paginationCompleteWhen":"=responseIsEmpty",
			  "limitPagesFetched":"={{ true }}","maxRequests":"={{ 7 }}","requestInterval":"=100"}`,
			map[string]any{"pagination": "nextUrl", "nextPageUrl": expressionMarker("{{ $response.body.next }}"), "pagesDoneWhen": "empty", "maxPages": 7.0, "pageIntervalMs": 100.0},
			`{"paginationMode":"responseContainsNextURL","nextURL":"={{ $response.body.next }}","paginationCompleteWhen":"responseIsEmpty",
			  "limitPagesFetched":true,"maxRequests":7,"requestInterval":100}`,
		},
		"a limit at its default": {
			`{"paginationMode":"responseContainsNextURL","nextURL":"={{ $response.body.next }}","limitPagesFetched":true}`,
			map[string]any{"pagination": "nextUrl", "nextPageUrl": expressionMarker("{{ $response.body.next }}"), "pagesDoneWhen": "empty", "maxPages": 100.0},
			`{"paginationMode":"responseContainsNextURL","nextURL":"={{ $response.body.next }}","paginationCompleteWhen":"responseIsEmpty","limitPagesFetched":true,"maxRequests":100}`,
		},
		"off": {`{"paginationMode":"off"}`, nil, ``},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, nodeType := range []string{"n8n-nodes-base.httpRequest", "n8n-nodes-base.httpRequestTool"} {
				imported, own := importOne(t, nodeType, 4.2, pagesOf(test.pagination))
				if len(own.Unsupported) != 0 {
					t.Errorf("%s: issues = %+v, want none", nodeType, own.Unsupported)
				}
				got := map[string]any{}
				for key, value := range imported.Parameters {
					if strings.HasPrefix(key, "page") || strings.HasPrefix(key, "pagination") || key == "nextPageUrl" || key == "maxPages" {
						got[key] = value
					}
				}
				if test.want == nil {
					test.want = map[string]any{}
				}
				if !reflect.DeepEqual(got, test.want) {
					t.Errorf("%s: parameters = %#v, want %#v", nodeType, got, test.want)
				}
				if nodeType != "n8n-nodes-base.httpRequest" {
					continue
				}
				back, lossy := exportOf(t, registry(t), imported)
				options, _ := back.Parameters["options"].(map[string]any)
				encoded, _ := json.Marshal(options["pagination"])
				var written, want any
				_ = json.Unmarshal(encoded, &written)
				if test.exported != "" {
					if err := json.Unmarshal([]byte(`{"pagination":`+test.exported+`}`), &want); err != nil {
						t.Fatal(err)
					}
				}
				if !reflect.DeepEqual(written, want) || len(lossy) != 0 {
					t.Errorf("exported %s, want %s; report %+v", encoded, test.exported, lossy)
				}
			}
		})
	}
}

func TestHTTPPagesThatCannotArriveAreNamed(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		pagination, field string
		severity          n8n.IssueSeverity
	}{
		"nothing that changes": {`{}`, "options.pagination", n8n.SeverityLossy},
		"a computed name":      {`{"parameters":{"parameters":[{"name":"={{ $json.k }}","value":"1"}]}}`, "options.pagination", n8n.SeverityBlocking},
		"an unknown place":     {`{"parameters":{"parameters":[{"type":"cookie","name":"a","value":"1"}]}}`, "options.pagination", n8n.SeverityBlocking},
		"a computed mode":      {`{"paginationMode":"={{ $json.mode }}"}`, "options.pagination", n8n.SeverityBlocking},
		"an unknown end":       {`{"paginationMode":"responseContainsNextURL","nextURL":"={{ $response.body.next }}","paginationCompleteWhen":"never"}`, "options.pagination", n8n.SeverityBlocking},
		"a computed limit":     {`{"paginationMode":"responseContainsNextURL","nextURL":"={{ $response.body.next }}","limitPagesFetched":"={{ $json.few }}"}`, "options.pagination.pagination.limitPagesFetched", n8n.SeverityLossy},
		"too high a limit":     {`{"paginationMode":"responseContainsNextURL","nextURL":"={{ $response.body.next }}","limitPagesFetched":true,"maxRequests":5000}`, "options.pagination.pagination.maxRequests", n8n.SeverityLossy},
		"an unknown setting":   {`{"paginationMode":"responseContainsNextURL","nextURL":"={{ $response.body.next }}","parallel":3}`, "options.pagination.pagination.parallel", n8n.SeverityDropped},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, own := importOne(t, "n8n-nodes-base.httpRequest", 4.2, pagesOf(test.pagination))
			if len(own.Unsupported) != 1 || own.Unsupported[0].Field != test.field || own.Unsupported[0].Severity != test.severity {
				t.Errorf("issues = %+v, want one of severity %s on %s", own.Unsupported, test.severity, test.field)
			}
		})
	}

	// An address that never changes is refused by the step, and the report says so.
	_, own := importOne(t, "n8n-nodes-base.httpRequest", 4.2, pagesOf(`{"paginationMode":"responseContainsNextURL","nextURL":"https://x.example/2"}`))
	if len(own.Unsupported) != 1 || own.Unsupported[0].Severity != n8n.SeverityBlocking || !strings.Contains(own.Unsupported[0].Reason, "nextPageUrl") {
		t.Errorf("issues = %+v, want the fixed address blocked", own.Unsupported)
	}

	// What only the pages know has no value in another setting.
	_, own = importOne(t, "n8n-nodes-base.httpRequest", 4.2, `{"url":"=https://x.example/{{ $pageCount }}","options":{}}`)
	if len(own.Unsupported) != 1 || own.Unsupported[0].Field != "url" || own.Unsupported[0].Severity != n8n.SeverityBlocking || !strings.Contains(own.Unsupported[0].Reason, "$pageCount") {
		t.Errorf("issues = %+v, want $pageCount in the address blocked", own.Unsupported)
	}
}

func TestHTTPBatchesSurviveAnImportAndAnExport(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version  float64
		options  string
		size     any
		wait     any
		exported map[string]any
	}{
		"both":                 {4.2, `{"batching":{"batch":{"batchSize":5,"batchInterval":2000}}}`, 5.0, 2000.0, map[string]any{"batchSize": 5.0, "batchInterval": 2000.0}},
		"the defaults":         {4.2, `{"batching":{"batch":{}}}`, 50.0, nil, map[string]any{"batchSize": 50.0, "batchInterval": 1000.0}},
		"zero is one":          {4.2, `{"batching":{"batch":{"batchSize":0}}}`, 1.0, nil, map[string]any{"batchSize": 1.0, "batchInterval": 1000.0}},
		"switched off":         {4.2, `{"batching":{"batch":{"batchSize":-1}}}`, nil, nil, nil},
		"no pause":             {4.2, `{"batching":{"batch":{"batchSize":5,"batchInterval":0}}}`, nil, nil, nil},
		"expressions":          {4.2, `{"batching":{"batch":{"batchSize":"={{ $json.n }}","batchInterval":"={{ 500 }}"}}}`, expressionMarker("{{ $json.n }}"), 500.0, map[string]any{"batchSize": "={{ $json.n }}", "batchInterval": 500.0}},
		"version 2":            {2, `{"batchSize":3,"batchInterval":100}`, 3.0, 100.0, map[string]any{"batchSize": 3.0, "batchInterval": 100.0}},
		"version 2, one alone": {2, `{"batchSize":3}`, nil, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, own := importOne(t, "n8n-nodes-base.httpRequest", test.version, `{"url":"https://x.example","options":`+test.options+`}`)
			if len(own.Unsupported) != 0 || !reflect.DeepEqual(imported.Parameters["batchSize"], test.size) || !reflect.DeepEqual(imported.Parameters["batchIntervalMs"], test.wait) {
				t.Errorf("parameters = %#v, issues %+v", imported.Parameters, own.Unsupported)
			}
			back, _ := exportOf(t, registry(t), imported)
			options, _ := back.Parameters["options"].(map[string]any)
			wrapper, _ := options["batching"].(map[string]any)
			batch, _ := wrapper["batch"].(map[string]any)
			if !reflect.DeepEqual(batch, test.exported) {
				t.Errorf("exported %#v, want %#v", batch, test.exported)
			}
		})
	}

	tool, own := importOne(t, "n8n-nodes-base.httpRequestTool", 4.2, `{"url":"https://x.example","options":{"batching":{"batch":{"batchSize":5}}}}`)
	if issue, found := issueOn(own, "options.batching"); !found || issue.Severity != n8n.SeverityDropped || tool.Parameters["batchSize"] != nil {
		t.Errorf("parameters = %#v, issues %+v, want the batches of a tool named and left out", tool.Parameters, own.Unsupported)
	}
}

// An imported step gets the pages that n8n got.
func TestAnImportedHTTPRequestGetsEveryPage(t *testing.T) {
	t.Parallel()
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "3" {
			_, _ = io.WriteString(w, `[]`)
			return
		}
		_, _ = fmt.Fprintf(w, `[{"page":%q}]`, r.URL.Query().Get("page"))
	}))
	defer server.Close()
	imported, _ := importOne(t, "n8n-nodes-base.httpRequest", 4.2, pagesOf(`{"parameters":{"parameters":[{"name":"page","value":"={{ $pageCount + 1 }}"}]}}`))
	if err := runImportedHTTP(t, imported, server.URL, []workflow.Item{{JSON: map[string]any{}}}, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"page=1", "page=2", "page=3"}; !reflect.DeepEqual(asked, want) {
		t.Errorf("requests = %v, want %v", asked, want)
	}
}
