package n8n_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// exportedParameters takes one n8n node in and out again.
func exportedParameters(t *testing.T, nodeType string, version float64, parameters string) (map[string]any, n8n.ExportResult) {
	t.Helper()
	exported, err := n8n.Export(importFixture(t, legacyNodeFixture(nodeType, version, parameters)).Document, registry(t))
	if err != nil {
		t.Fatal(err)
	}
	return exportedNode(t, exported.Document, "Legacy").Parameters, exported
}

// Parameters called mode and value look like this server's expression marker.
// Reading the whole set as one was a panic on a file anybody can write.
func TestParametersNamedLikeAMarkerAreParameters(t *testing.T) {
	t.Parallel()
	const parameters = `{"mode":"expression","value":"={{ $json.x }}"}`
	for _, nodeType := range []string{"n8n-nodes-base.set", "n8n-nodes-base.httpRequest", "n8n-nodes-base.switch"} {
		if _, own := importOne(t, nodeType, 3, parameters); len(own.Unsupported) == 0 {
			t.Errorf("%s: want the value nothing reads named", nodeType)
		}
	}
	if written, _ := exportedParameters(t, "n8n-nodes-base.crypto", 1, parameters); written["value"] != "={{ $json.x }}" {
		t.Errorf("exported = %#v, want the value back", written)
	}
}

// A file written by hand or by a program often has an old version over the
// current parameters. It imported as what it says, and has to go on doing so.
func TestCurrentHTTPParametersUnderAnOldVersionAreRead(t *testing.T) {
	t.Parallel()
	for _, version := range []float64{1, 2} {
		imported, own := importOne(t, "n8n-nodes-base.httpRequest", version, `{"method":"POST","url":"https://x.example","sendBody":true,
		  "bodyParameters":{"parameters":[{"name":"a","value":"={{ $json.a }}"}]},"sendHeaders":true,"headerParameters":{"parameters":[{"name":"X-A","value":"1"}]}}`)
		if !reflect.DeepEqual(imported.Parameters["bodyFields"], map[string]any{"a": expressionMarker("{{ $json.a }}")}) ||
			!reflect.DeepEqual(imported.Parameters["headers"], map[string]any{"X-A": "1"}) || len(own.Unsupported) > 0 {
			t.Errorf("version %v: %#v with %+v, want the body and the header", version, imported.Parameters, own.Unsupported)
		}
	}
}

// An expression in a field an export writes as text goes back as one.
func TestAnExpressionReturnsToN8NFromAnyTextField(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		nodeType   string
		version    float64
		parameters string
		want       []string
	}{
		"http": {"n8n-nodes-base.httpRequest", 4.2, `{"method":"={{ $json.verb }}","url":"https://x.example","authentication":"predefinedCredentialType","nodeCredentialType":"={{ $json.type }}",
		  "sendBody":true,"contentType":"raw","rawContentType":"={{ $json.mime }}","body":"x"}`, []string{"$json.verb", "$json.type", "$json.mime"}},
		"date": {"n8n-nodes-base.dateTime", 2, `{"operation":"formatDate","date":"={{ $json.at }}","format":"custom","customFormat":"={{ $json.f }}","outputFieldName":"={{ $json.out }}"}`,
			[]string{"$json.at", "$json.f", "$json.out"}},
		// The one operation whose timezone is a zone in n8n.
		"now": {"n8n-nodes-base.dateTime", 2, `{"operation":"getCurrentDate","options":{"timezone":"={{ $json.zone }}"}}`, []string{"$json.zone"}},
		"respond": {"n8n-nodes-base.respondToWebhook", 1.1, `{"respondWith":"text","responseBody":"x","options":{"responseCode":"={{ $json.code }}","responseKey":"={{ $json.key }}"}}`,
			[]string{"$json.code", "$json.key"}},
		"merge": {"n8n-nodes-base.merge", 3, `{"mode":"={{ $json.mode }}"}`, []string{"$json.mode"}},
	} {
		written, _ := exportedParameters(t, test.nodeType, test.version, test.parameters)
		text, err := json.Marshal(written)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range test.want {
			if !strings.Contains(string(text), `"={{ `+want+` }}"`) {
				t.Errorf("%s: %s has lost %s", name, text, want)
			}
		}
	}
}

// A form n8n's versions 1 and 2 wrote as JSON has no field in the version it is
// exported at: fixed fields go back as rows, and computed ones are named.
func TestAFormWrittenAsJSONReturnsToN8N(t *testing.T) {
	t.Parallel()
	const form = `{"requestMethod":"POST","url":"https://x.example","jsonParameters":true,"options":{"bodyContentType":"form-urlencoded"},"bodyParametersJson":%q}`
	written, exported := exportedParameters(t, "n8n-nodes-base.httpRequest", 1, fmt.Sprintf(form, `{"a":"1"}`))
	want := map[string]any{"parameters": []any{map[string]any{"name": "a", "value": "1"}}}
	if !reflect.DeepEqual(written["bodyParameters"], want) || written["body"] != nil {
		t.Errorf("exported = %#v, want the field as a row", written)
	}
	written, exported = exportedParameters(t, "n8n-nodes-base.httpRequest", 1, fmt.Sprintf(form, `={"a":"{{ $json.a }}"}`))
	named := false
	for _, issue := range exported.Lossy {
		named = named || issue.Field == "body" && issue.Severity == n8n.SeverityBlocking
	}
	if written["specifyBody"] != "string" || written["body"] != `={"a":"{{ $json.a }}"}` || !named {
		t.Errorf("exported = %#v with %+v, want the text kept and named", written, exported.Lossy)
	}
}

// An amount that JSON cannot hold must not reach the document.
func TestAnAmountThatIsNoNumberDoesNotSpoilTheWorkflow(t *testing.T) {
	t.Parallel()
	for nodeType, parameters := range map[string]string{
		"n8n-nodes-base.limit": `{"maxItems":"Infinity"}`,
		"n8n-nodes-base.merge": `{"numberInputs":"NaN"}`,
		"n8n-nodes-base.wait":  `{"resume":"webhook","limitWaitTime":true,"resumeAmount":"NaN"}`,
	} {
		imported, _ := importOne(t, nodeType, 1, parameters)
		if _, err := json.Marshal(imported); err != nil {
			t.Errorf("%s: %v", nodeType, err)
		}
	}
}

// A report is copied into tickets: it shows what an expression computes, not a
// key written beside it.
func TestTheReportShowsNoSecretBesideAnExpression(t *testing.T) {
	t.Parallel()
	const secret = "s3cretKey9f8e7d6c5b4a"
	for name, value := range map[string]string{
		"beside":   "=Bearer " + secret + " {{ $json.a }}",
		"inside":   `={{ 'Bearer ` + secret + `' + $json.a }}`,
		"escaped":  `={{ "it\"s ` + secret + `" + $json.a }}`,
		"unclosed": `={{ $json.a }} {{ "` + secret,
	} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range []struct {
			version    float64
			parameters string
		}{
			{4.2, `{"url":"https://x.example","notRead":` + string(encoded) + `}`},
			{1, `{"requestMethod":"POST","url":"https://x.example","jsonParameters":true,"options":{"bodyContentType":"multipart-form-data"},"bodyParametersJson":` + string(encoded) + `}`},
			{1, `{"requestMethod":"POST","url":"https://x.example","jsonParameters":true,"options":{"bodyContentType":"multipart-form-data"},"bodyParametersJson":"{\"key\":\"` + secret + `\""}`},
		} {
			_, own := importOne(t, "n8n-nodes-base.httpRequest", node.version, node.parameters)
			if len(own.Unsupported) != 1 || strings.Contains(own.Unsupported[0].Reason, secret) {
				t.Errorf("%s: issues = %+v, want one without the key", name, own.Unsupported)
			}
		}
	}
	// What helps to find the field stays.
	_, own := importOne(t, "n8n-nodes-base.httpRequest", 4.2, `{"url":"https://x.example","notRead":"={{ $('Step 1').item.json[\"customer_address_line_2\"] || 'none' }}"}`)
	if len(own.Unsupported) != 1 || !strings.Contains(own.Unsupported[0].Reason, "Step 1") || !strings.Contains(own.Unsupported[0].Reason, "customer_address_line_2") ||
		!strings.Contains(own.Unsupported[0].Reason, "none") {
		t.Errorf("issues = %+v, want the expression readable", own.Unsupported)
	}
}

// A longer name that starts the same does not vouch for a lost expression.
func TestALostExpressionIsMissedBesideALongerName(t *testing.T) {
	t.Parallel()
	_, own := importOne(t, "n8n-nodes-base.httpRequest", 4.2, `{"url":"={{ $json.idCard }}","notRead":"={{ $json.id }}"}`)
	if len(own.Unsupported) != 1 || own.Unsupported[0].Field != "notRead" {
		t.Errorf("issues = %+v, want the field nothing reads", own.Unsupported)
	}
}

// One problem is one entry.
func TestAToolThatBuildsItsSQLIsNamedOnce(t *testing.T) {
	t.Parallel()
	_, own := importOne(t, "n8n-nodes-base.postgresTool", 2.5, `{"operation":"executeQuery","query":"={{ $fromAI('sql') }}","options":{}}`)
	blocking := 0
	for _, issue := range own.Unsupported {
		if issue.Severity == n8n.SeverityBlocking {
			blocking++
		}
	}
	if blocking != 1 {
		t.Errorf("issues = %+v, want one blocking", own.Unsupported)
	}
}

// Naming a list what this server names it anyway changes nothing.
func TestAnAggregateRenamedToItsOwnNameIsNoDifference(t *testing.T) {
	t.Parallel()
	_, own := importOne(t, "n8n-nodes-base.aggregate", 1, `{"fieldsToAggregate":{"fieldToAggregate":[{"fieldToAggregate":"customer.id","renameField":true,"outputFieldName":"id"}]}}`)
	if len(own.Unsupported) > 0 {
		t.Errorf("issues = %+v, want none", own.Unsupported)
	}
}

// The net's cost follows the size of the file. A megabyte of expressions in one
// node took a quarter of a minute, and a file is somebody else's.
func TestTheNetStaysQuickOnAFileMadeToBeSlow(t *testing.T) {
	t.Parallel()
	rows := func(count int, name func(int) string, value func(int) string) []any {
		made := make([]any, count)
		for index := range made {
			made[index] = map[string]any{"name": name(index), "type": "string", "value": value(index)}
		}
		return made
	}
	numbered := func(index int) string { return fmt.Sprint("f", index) }
	long := strings.Repeat(" + $json.some_field_name", 40)
	short := func(index int) string { return fmt.Sprintf("={{ $json.a%d }}", index) }
	var deep any = "={{ $json.x }}"
	for range 9000 {
		deep = map[string]any{"a": deep}
	}
	for name, node := range map[string]workflow.Node{
		"long expressions": {Type: "n8n-nodes-base.set", Parameters: map[string]any{"assignments": map[string]any{
			"assignments": rows(1000, numbered, func(index int) string { return fmt.Sprintf("={{ $json.a%d%s }}", index, long) })}}},
		"lost beside carried": {Type: "n8n-nodes-base.httpRequest", Parameters: map[string]any{"url": "https://x.example",
			"sendHeaders": true, "headerParameters": map[string]any{"parameters": rows(20000, numbered, short)},
			"notRead": rows(20000, numbered, func(index int) string { return short(index + 1000000) })}},
		"computed names": {Type: "n8n-nodes-base.httpRequest", Parameters: map[string]any{"url": "https://x.example",
			"sendHeaders": true, "headerParameters": map[string]any{"parameters": rows(20000, short, short)}}},
		"deep": {Type: "n8n-nodes-base.redis", Parameters: map[string]any{"operation": "set", "options": deep}},
	} {
		encoded, err := json.Marshal(node.Parameters)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		importOne(t, node.Type, 4, string(encoded))
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("%s: %d KB took %s", name, len(encoded)/1024, took)
		} else {
			t.Logf("%s: %d KB took %s", name, len(encoded)/1024, took)
		}
	}
}
