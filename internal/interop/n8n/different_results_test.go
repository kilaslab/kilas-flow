package n8n_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// followed is a workflow of a trigger, one node and the step after it.
func followed(nodeType string, version float64, parameters, extra, nextType string) string {
	first := `{"node":"Step","type":"main","index":0}`
	if strings.HasSuffix(nodeType, "compareDatasets") {
		first += `,{"node":"Step","type":"main","index":1}`
	}
	return fmt.Sprintf(`{"name":"D","nodes":[
		{"id":"a","name":"Start","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[0,0],"parameters":{}},
		{"id":"b","name":"Step","type":%q,"typeVersion":%v,"position":[220,0],"parameters":%s%s},
		{"id":"c","name":"Next","type":%q,"typeVersion":1,"position":[440,0],"parameters":{}}],
		"connections":{"Start":{"main":[[%s]]},"Step":{"main":[[{"node":"Next","type":"main","index":0}]]}}}`,
		nodeType, version, parameters, extra, nextType, first)
}

// What runs here with another result than in n8n is named, for the settings that
// allow it and no others, and never keeps the workflow from running.
func TestAnImportNamesResultsThatDiffer(t *testing.T) {
	t.Parallel()
	const http, sorting, html, compare = "n8n-nodes-base.httpRequest", "n8n-nodes-base.sort", "n8n-nodes-base.html", "n8n-nodes-base.compareDatasets"
	const set, noOp = "n8n-nodes-base.set", "n8n-nodes-base.noOp"
	extract := func(selector, more string) string {
		return `{"operation":"extractHtmlContent","dataPropertyName":"page","extractionValues":{"values":[{"key":"k","cssSelector":"` + selector + `"` + more + `}]},"options":{}}`
	}
	texts := func(operation, value string) string {
		return `{"conditions":{"string":[{"value1":"` + value + `","operation":"` + operation + `"}]}}`
	}
	for name, test := range map[string]struct {
		nodeType           string
		version            float64
		parameters, extra  string
		next, field, words string
	}{
		"http":                         {http, 4.2, `{"url":"http://h"}`, "", set, "", "empty list"},
		"http, json":                   {http, 3, `{"url":"http://h","options":{"response":{"response":{"responseFormat":"json"}}}}`, "", noOp, "", "empty list"},
		"http, sends":                  {http, 4.2, `{"method":"POST","url":"http://h"}`, "", set, "", ""},
		"http, whole response":         {http, 4.2, `{"url":"http://h","options":{"response":{"response":{"fullResponse":true}}}}`, "", set, "", ""},
		"http, text":                   {http, 4.2, `{"url":"http://h","options":{"response":{"response":{"responseFormat":"text"}}}}`, "", set, "", ""},
		"http, n8n goes on too":        {http, 4.2, `{"url":"http://h"}`, `,"alwaysOutputData":true`, set, "", ""},
		"http, a Code node reads it":   {http, 4.2, `{"url":"http://h"}`, "", "n8n-nodes-base.code", "", ""},
		"http, switched off":           {http, 4.2, `{"url":"http://h"}`, `,"disabled":true`, set, "", ""},
		"sort":                         {sorting, 1, `{"sortFieldsUi":{"sortField":[{"fieldName":"name"}]}}`, "", set, "sortFieldsUi", "ignores case"},
		"sort, random":                 {sorting, 1, `{"type":"random"}`, "", set, "", ""},
		"html":                         {html, 1.2, extract("a", ""), "", set, "extractionValues", "takes the first"},
		"html, a list":                 {html, 1.2, extract("a", `,"returnArray":true`), "", set, "", ""},
		"html, an attribute":           {html, 1.2, extract("a", `,"returnValue":"attribute","attribute":"href"`), "", set, "", ""},
		"html, one element":            {html, 1.2, extract("div #price", ""), "", set, "", ""},
		"html, an earlier version":     {html, 1.1, extract("a", ""), "", set, "", ""},
		"if 1, empty":                  {"n8n-nodes-base.if", 1, texts("isEmpty", "={{ $json.tags }}"), "", set, "conditions.string", "nothing in it"},
		"filter 1, not empty":          {"n8n-nodes-base.filter", 1, texts("isNotEmpty", "={{ $json.tags }}"), "", set, "conditions.string", "nothing in it"},
		"if 1, contains":               {"n8n-nodes-base.if", 1, texts("contains", "={{ $json.tags }}"), "", set, "", ""},
		"compare, no choice":           {compare, 2, `{"mergeByFields":{"values":[{"field1":"id","field2":"id"}]},"options":{}}`, "", set, "resolve", "input B"},
		"compare, a choice":            {compare, 2, `{"mergeByFields":{"values":[{"field1":"id","field2":"id"}]},"resolve":"includeBoth","options":{}}`, "", set, "", ""},
		"compare, reports both in n8n": {compare, 2.3, `{"mergeByFields":{"values":[{"field1":"id","field2":"id"}]},"options":{}}`, "", set, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result, err := n8n.Import([]byte(followed(test.nodeType, test.version, test.parameters, test.extra, test.next)), registry(t))
			if err != nil {
				t.Fatalf("Import() error = %v", err)
			}
			var about []n8n.ImportIssue
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Step" {
					about = append(about, issue)
				}
			}
			if test.words == "" {
				if len(about) != 0 {
					t.Errorf("issues = %+v, want none", about)
				}
				return
			}
			if len(about) != 1 || about[0].Severity != n8n.SeverityLossy || about[0].Field != test.field ||
				about[0].Type != test.nodeType || !strings.Contains(about[0].Reason, test.words) {
				t.Errorf("issues = %+v, want one lossy on %q that says %q", about, test.field, test.words)
			}
		})
	}
}
