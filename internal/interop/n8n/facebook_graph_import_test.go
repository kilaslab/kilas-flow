package n8n_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

const facebookGraphType = "n8n-nodes-base.facebookGraphApi"

func TestFacebookGraphImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()
	if n8n.FacebookGraphAPINodeType != nodes.FacebookGraphAPINodeType {
		t.Errorf("the adapter names %q and the node pack %q", n8n.FacebookGraphAPINodeType, nodes.FacebookGraphAPINodeType)
	}
	// Every host and method the import lets through, the node sends.
	for _, host := range []string{"graph.facebook.com", "graph-video.facebook.com", "graph.instagram.com", "example.test"} {
		_, result := importNode(t, facebookGraphType, 1, `{"node":"me","hostUrl":"`+host+`"}`)
		blocked := len(blockingFor(result, "Legacy")) > 0
		if blocked == nodes.FacebookGraphSendsHost(host) {
			t.Errorf("host %s: blocked on import = %v, and the node calls it = %v", host, blocked, nodes.FacebookGraphSendsHost(host))
		}
	}
	for _, method := range []string{"GET", "POST", "DELETE", "PUT", "PATCH"} {
		_, result := importNode(t, facebookGraphType, 1, `{"node":"me","httpRequestMethod":"`+method+`"}`)
		blocked := len(blockingFor(result, "Legacy")) > 0
		if blocked == nodes.FacebookGraphSendsMethod(method) {
			t.Errorf("method %s: blocked on import = %v, and the node sends it = %v", method, blocked, nodes.FacebookGraphSendsMethod(method))
		}
	}
}

// graphExpression is how an imported n8n expression is held.
func graphExpression(template string) map[string]any {
	return map[string]any{"mode": "expression", "value": template}
}

// Each parameter shape seen in n8n's published workflows imports as the
// native node, runnable, with n8n's defaults written down, every `=` value,
// nested ones included, an expression, and version 1's reading of a % in the
// path recorded as literalPercent false.
func TestFacebookGraphImportsEachObservedShape(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		parameters string
		want       map[string]any
	}{
		"a read with fields": {
			`{"graphApiVersion":"v20.0","node":"={{ $json.id }}","options":{"fields":{"field":[{"name":"id"},{"name":"caption"}]}}}`,
			map[string]any{
				"literalPercent": false, "hostUrl": "graph.facebook.com", "httpRequestMethod": "GET", "graphApiVersion": "v20.0",
				"node":    graphExpression("{{ $json.id }}"),
				"options": map[string]any{"fields": map[string]any{"field": []any{map[string]any{"name": "id"}, map[string]any{"name": "caption"}}}},
			},
		},
		"a read of me": {
			`{"graphApiVersion":"v20.0","node":"=me","options":{"fields":{"field":[{"name":"name"}]}}}`,
			map[string]any{
				"literalPercent": false, "hostUrl": "graph.facebook.com", "httpRequestMethod": "GET", "graphApiVersion": "v20.0",
				"node":    graphExpression("me"),
				"options": map[string]any{"fields": map[string]any{"field": []any{map[string]any{"name": "name"}}}},
			},
		},
		"comments with query parameters": {
			`{"edge":"comments","graphApiVersion":"v20.0","node":"={{ $json.media_id }}","options":{"fields":{"field":[{"name":"text"}]},"queryParameters":{"parameter":[{"name":"limit","value":"=50"},{"name":"since","value":"={{ $json.since }}"}]}}}`,
			map[string]any{
				"literalPercent": false, "hostUrl": "graph.facebook.com", "httpRequestMethod": "GET", "graphApiVersion": "v20.0",
				"edge": "comments", "node": graphExpression("{{ $json.media_id }}"),
				"options": map[string]any{
					"fields": map[string]any{"field": []any{map[string]any{"name": "text"}}},
					"queryParameters": map[string]any{"parameter": []any{
						map[string]any{"name": "limit", "value": graphExpression("50")},
						map[string]any{"name": "since", "value": graphExpression("{{ $json.since }}")},
					}},
				},
			},
		},
		"an Instagram container": {
			`{"edge":"media","graphApiVersion":"v22.0","httpRequestMethod":"POST","node":"17841400000000","options":{"queryParameters":{"parameter":[{"name":"image_url","value":"={{ $json.url }}"},{"name":"caption","value":"={{ $json.caption }}"}]}}}`,
			map[string]any{
				"literalPercent": false, "hostUrl": "graph.facebook.com", "httpRequestMethod": "POST", "graphApiVersion": "v22.0",
				"edge": "media", "node": "17841400000000",
				"options": map[string]any{"queryParameters": map[string]any{"parameter": []any{
					map[string]any{"name": "image_url", "value": graphExpression("{{ $json.url }}")},
					map[string]any{"name": "caption", "value": graphExpression("{{ $json.caption }}")},
				}}},
			},
		},
		"an Instagram publish": {
			`{"edge":"media_publish","graphApiVersion":"v20.0","httpRequestMethod":"POST","node":"={{ $json.account }}","options":{"queryParameters":{"parameter":[{"name":"creation_id","value":"={{ $json.id }}"}]}}}`,
			map[string]any{
				"literalPercent": false, "hostUrl": "graph.facebook.com", "httpRequestMethod": "POST", "graphApiVersion": "v20.0",
				"edge": "media_publish", "node": graphExpression("{{ $json.account }}"),
				"options": map[string]any{"queryParameters": map[string]any{"parameter": []any{
					map[string]any{"name": "creation_id", "value": graphExpression("{{ $json.id }}")},
				}}},
			},
		},
		"a page photo upload": {
			`{"binaryPropertyName":"data","edge":"photos","graphApiVersion":"v21.0","httpRequestMethod":"POST","node":"me","options":{"queryParameters":{"parameter":[{"name":"message","value":"={{ $json.text }}"}]}},"sendBinaryData":true}`,
			map[string]any{
				"literalPercent": false, "hostUrl": "graph.facebook.com", "httpRequestMethod": "POST", "graphApiVersion": "v21.0",
				"edge": "photos", "node": "me", "sendBinaryData": true, "binaryPropertyName": "data",
				"options": map[string]any{"queryParameters": map[string]any{"parameter": []any{
					map[string]any{"name": "message", "value": graphExpression("{{ $json.text }}")},
				}}},
			},
		},
		"a post with empty options": {
			`{"httpRequestMethod":"POST","node":"1029","options":{}}`,
			map[string]any{
				"literalPercent": false, "hostUrl": "graph.facebook.com", "httpRequestMethod": "POST", "graphApiVersion": "", "node": "1029",
				"options": map[string]any{},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, facebookGraphType, 1, test.parameters)
			if imported.Type != nodes.FacebookGraphAPINodeType || imported.TypeVersion != workflow.V(1) {
				t.Fatalf("imported as %s v%s, want %s v1", imported.Type, imported.TypeVersion, nodes.FacebookGraphAPINodeType)
			}
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" {
					t.Errorf("issue %s (%s): %s", issue.Severity, issue.Field, issue.Reason)
				}
			}
			if !reflect.DeepEqual(imported.Parameters, test.want) {
				got, _ := json.Marshal(imported.Parameters)
				want, _ := json.Marshal(test.want)
				t.Errorf("parameters =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// n8n leaves its defaults out of the file. An empty node is n8n's every
// default, which calls the Graph API's root, as a batch request does: it
// imports runnable, with the defaults written down, and compiles.
func TestFacebookGraphImportsNothingSetAsDefaultsAndRunnable(t *testing.T) {
	t.Parallel()
	catalogue := registry(t)
	for _, parameters := range []string{`{}`, `{"node":""}`, `{"node":"="}`, `{"node":"  "}`} {
		imported, result := importNode(t, facebookGraphType, 1, parameters)
		if imported.Type != nodes.FacebookGraphAPINodeType {
			t.Fatalf("%s imported as %s, want the native node", parameters, imported.Type)
		}
		for key, want := range map[string]any{
			"hostUrl": "graph.facebook.com", "httpRequestMethod": "GET", "graphApiVersion": "", "literalPercent": false,
		} {
			if imported.Parameters[key] != want {
				t.Errorf("%s: %s = %#v, want %#v", parameters, key, imported.Parameters[key], want)
			}
		}
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Legacy" {
				t.Errorf("%s: issue %s (%s): %s", parameters, issue.Severity, issue.Field, issue.Reason)
			}
		}
		document := result.Document
		document.ID = "wf_graph_root"
		for index := range document.Nodes {
			if document.Nodes[index].Name == "Legacy" {
				document.Nodes[index].Credentials = map[string]string{nodes.FacebookGraphAPICredentialType: "meta"}
			}
		}
		if _, err := workflow.Compile(document, catalogue); err != nil {
			t.Errorf("%s: Compile() error = %v, want the empty node runnable", parameters, err)
		}
	}
}

// What the native node does not do as written imports with a blocking issue
// that names it: OAuth2, skipped TLS verification (on, or by an expression),
// a host or method it does not send, a version that is not one, and query
// JSON that does not parse. Options n8n's node does not read are dropped and
// said so; a file sent with a method that carries none is lossy.
func TestFacebookGraphImportReportsWhatTheNodeCannotRunAsWritten(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		version    float64
		parameters string
		severity   n8n.IssueSeverity
		field      string
		names      string
	}{
		"oauth2":                      {1, `{"node":"me","authType":"oAuth2"}`, n8n.SeverityBlocking, "authType", "OAuth2"},
		"unauthorized certificates":   {1, `{"node":"me","allowUnauthorizedCerts":true}`, n8n.SeverityBlocking, "allowUnauthorizedCerts", "unauthorized TLS certificates"},
		"certificates by expression":  {1, `{"node":"me","allowUnauthorizedCerts":"={{ $json.insecure }}"}`, n8n.SeverityBlocking, "allowUnauthorizedCerts", "unauthorized TLS certificates"},
		"another host":                {1, `{"node":"me","hostUrl":"graph.instagram.com"}`, n8n.SeverityBlocking, "hostUrl", "graph.instagram.com"},
		"put":                         {1, `{"node":"me","httpRequestMethod":"PUT"}`, n8n.SeverityBlocking, "httpRequestMethod", "PUT"},
		"not a version":               {1, `{"node":"me","graphApiVersion":"latest"}`, n8n.SeverityBlocking, "graphApiVersion", "latest"},
		"broken query JSON":           {1, `{"node":"me","options":{"queryParametersJson":"{\"limit\":"}}`, n8n.SeverityBlocking, "options.queryParametersJson", "does not parse"},
		"query JSON that is a list":   {1, `{"node":"me","options":{"queryParametersJson":"[1,2]"}}`, n8n.SeverityBlocking, "options.queryParametersJson", "not a JSON object"},
		"an option n8n does not read": {1, `{"node":"me","options":{"pagination":true}}`, n8n.SeverityDropped, "options.pagination", "pagination"},
		"a file with GET":             {1, `{"node":"me","sendBinaryData":true}`, n8n.SeverityLossy, "sendBinaryData", "GET"},
		"fields with POST":            {1, `{"node":"me","httpRequestMethod":"POST","options":{"fields":{"field":[{"name":"id"}]}}}`, n8n.SeverityDropped, "options.fields", "GET only"},
		"fields with DELETE at 1.1":   {1.1, `{"node":"me","httpRequestMethod":"=DELETE","options":{"fields":{"field":[{"name":"id"}]}}}`, n8n.SeverityDropped, "options.fields", "DELETE"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			imported, result := importNode(t, facebookGraphType, test.version, test.parameters)
			if imported.Type != nodes.FacebookGraphAPINodeType {
				t.Fatalf("imported as %s, want the native node with an issue", imported.Type)
			}
			var found *n8n.ImportIssue
			for index, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" && issue.Field == test.field {
					found = &result.Unsupported[index]
				}
			}
			if found == nil {
				t.Fatalf("issues = %#v, want one on %s", result.Unsupported, test.field)
			}
			if found.Severity != test.severity || !strings.Contains(found.Reason, test.names) {
				t.Errorf("issue = %s: %s, want %s naming %q", found.Severity, found.Reason, test.severity, test.names)
			}
			if test.severity != n8n.SeverityBlocking && len(blockingFor(result, "Legacy")) > 0 {
				t.Errorf("blocking issues = %#v, want none", blockingFor(result, "Legacy"))
			}
			for _, gone := range []string{"authType", "allowUnauthorizedCerts"} {
				if _, present := imported.Parameters[gone]; present {
					t.Errorf("%s was carried onto the native node, which has no such parameter", gone)
				}
			}
			if options, _ := imported.Parameters["options"].(map[string]any); options != nil {
				for _, dropped := range []string{"pagination", "fields"} {
					if _, present := options[dropped]; present && test.field == "options."+dropped {
						t.Errorf("the dropped option %s was carried", dropped)
					}
				}
			}
		})
	}

	// Off, the default access token, a literal % at either version, and
	// fields with GET or a method set by an expression are nothing to report.
	for _, parameters := range []string{
		`{"node":"me","allowUnauthorizedCerts":false}`, `{"node":"me","authType":"accessToken"}`,
		`{"node":"me","options":{"queryParametersJson":"{\"limit\":5}"}}`, `{"node":"={{ $json.id }}%"}`, `{"node":"a%2Fb","edge":"100%"}`,
		`{"node":"me","options":{"fields":{"field":[{"name":"id"}]}}}`,
		`{"node":"me","httpRequestMethod":"={{ $json.method }}","options":{"fields":{"field":[{"name":"id"}]}}}`,
	} {
		for _, version := range []float64{1, 1.1} {
			_, result := importNode(t, facebookGraphType, version, parameters)
			for _, issue := range result.Unsupported {
				if issue.NodeName == "Legacy" {
					t.Errorf("%s at %v: issue %s (%s): %s", parameters, version, issue.Severity, issue.Field, issue.Reason)
				}
			}
		}
	}
}

// n8n's node puts a refused call's statusCode and Graph's error fields at the
// top of the item it continues with, and this server's puts them under the
// error item's error object. A node that continues on fail, by the legacy
// boolean or either continue mode, imports with a lossy issue naming that, so
// a flow that branches on $json.code is checked; one that stops does not.
func TestFacebookGraphImportFlagsTheErrorItemShapeUnderContinueOnFail(t *testing.T) {
	t.Parallel()
	for setting, flagged := range map[string]bool{
		`"continueOnFail":true,`:               true,
		`"onError":"continueRegularOutput",`:   true,
		`"onError":"continueErrorOutput",`:     true,
		`"onError":"stopWorkflow",`:            false,
		``:                                     false,
		`"continueOnFail":false,"onError":"",`: false,
	} {
		fixture := strings.Replace(legacyNodeFixture(facebookGraphType, 1.1, `{"node":"me"}`),
			`"position":[220,0],`, `"position":[220,0],`+setting, 1)
		result := importFixture(t, fixture)
		var found *n8n.ImportIssue
		for index, issue := range result.Unsupported {
			if issue.NodeName == "Legacy" && issue.Field == "onError" {
				found = &result.Unsupported[index]
			}
		}
		if !flagged {
			if found != nil {
				t.Errorf("%s: issue %s: %s, want none", setting, found.Severity, found.Reason)
			}
			continue
		}
		if found == nil {
			t.Fatalf("%s: issues = %#v, want one on onError", setting, result.Unsupported)
		}
		for _, names := range []string{"$json.code", "statusCode", "error object", "as text"} {
			if !strings.Contains(found.Reason, names) {
				t.Errorf("%s: reason %q does not name %q", setting, found.Reason, names)
			}
		}
		if found.Severity != n8n.SeverityLossy || len(blockingFor(result, "Legacy")) > 0 {
			t.Errorf("%s: issue is %s with blocking %#v, want lossy and nothing blocking", setting, found.Severity, blockingFor(result, "Legacy"))
		}
	}
}

// Exporting an imported node gives back the parameters n8n wrote, at the
// version it was written at: the defaults the import wrote down are left out
// again and every expression regains its `=`.
func TestFacebookGraphRoundTripsToTheParametersN8nWrote(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		version    float64
		parameters string
	}{
		{1, `{"graphApiVersion":"v20.0","node":"={{ $json.id }}","options":{"fields":{"field":[{"name":"id"},{"name":"caption"}]}}}`},
		{1, `{"graphApiVersion":"v20.0","node":"=me","options":{"fields":{"field":[{"name":"name"}]}}}`},
		{1, `{"edge":"comments","graphApiVersion":"v20.0","node":"={{ $json.media_id }}","options":{"fields":{"field":[{"name":"text"}]},"queryParameters":{"parameter":[{"name":"limit","value":"=50"}]}}}`},
		{1, `{"edge":"media","graphApiVersion":"v22.0","httpRequestMethod":"POST","node":"17841400000000","options":{"queryParameters":{"parameter":[{"name":"image_url","value":"={{ $json.url }}"}]}}}`},
		{1, `{"binaryPropertyName":"data","edge":"photos","graphApiVersion":"v22.0","httpRequestMethod":"POST","node":"me","options":{"queryParameters":{"parameter":[{"name":"message","value":"={{ $json.text }}"}]}},"sendBinaryData":true}`},
		{1, `{"httpRequestMethod":"POST","node":"1029","options":{}}`},
		{1.1, `{"hostUrl":"graph-video.facebook.com","httpRequestMethod":"DELETE","node":"1029","options":{"queryParametersJson":"={{ JSON.stringify($json.query) }}"}}`},
		{1, `{"edge":"100%41","node":"a%2Fb"}`},
		{1.1, `{"edge":"100%41","node":"a%2Fb"}`},
		{1.1, `{}`},
	} {
		_, result := importNode(t, facebookGraphType, test.version, test.parameters)
		exported := exportedLegacyNode(t, result)
		if exported.Type != facebookGraphType || exported.TypeVersion != test.version {
			t.Errorf("%s: exported as %s v%v, want %s v%v", test.parameters, exported.Type, exported.TypeVersion, facebookGraphType, test.version)
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(test.parameters), &want); err != nil {
			t.Fatalf("fixture: %v", err)
		}
		if !reflect.DeepEqual(exported.Parameters, want) {
			got, _ := json.Marshal(exported.Parameters)
			t.Errorf("exported parameters =\n%s\nwant\n%s", got, test.parameters)
		}
		for _, issue := range result.Unsupported {
			if issue.NodeName == "Legacy" {
				t.Errorf("%s at %v: import issue %s (%s): %s", test.parameters, test.version, issue.Severity, issue.Field, issue.Reason)
			}
		}
	}
}

// Version 1 of n8n's node decodes a %XX in the node and the edge, and 1.1
// sends a % as it is. The import records which in literalPercent, and the
// export writes the version whose reading the node has: a node made here,
// with the parameter left out, reads % literally as n8n's current node does
// and goes out at 1.1; one holding false goes out at 1, however it was
// authored, with no warning that the version changed.
func TestFacebookGraphCarriesTheVersionsPathReadingAcross(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		version float64
		literal bool
	}{{1, false}, {1.1, true}} {
		imported, _ := importNode(t, facebookGraphType, test.version, `{"node":"a%2Fb"}`)
		if imported.Parameters["literalPercent"] != test.literal {
			t.Errorf("version %v: literalPercent = %#v, want %v", test.version, imported.Parameters["literalPercent"], test.literal)
		}
		if n8n.FacebookGraphAPINodeType != nodes.FacebookGraphAPINodeType || nodes.FacebookGraphLiteralPercentParameter != "literalPercent" {
			t.Fatal("the importer and the node name the path setting differently")
		}
	}

	for name, test := range map[string]struct {
		authored string
		literal  any
		want     float64
	}{
		"made here":                      {"", nil, 1.1},
		"made here, at the node's own 1": {"1", nil, 1.1},
		"made here and decoding":         {"1", false, 1},
		"literal, set explicitly":        {"1", true, 1.1},
		"from 1.1, then set to decode":   {"1.1", false, 1},
		"from 1, then set to literal":    {"1", true, 1.1},
	} {
		parameters := map[string]any{"node": "me"}
		if test.literal != nil {
			parameters["literalPercent"] = test.literal
		}
		document := workflow.Document{Name: "Graph", Nodes: []workflow.Node{{
			ID: "g", Name: "Graph", Type: nodes.FacebookGraphAPINodeType, Parameters: parameters,
		}}}
		if test.authored != "" {
			document.Nodes[0].TypeVersion = workflow.MustTypeVersion(test.authored)
		}
		exported, err := n8n.Export(document, registry(t))
		if err != nil {
			t.Fatalf("%s: Export() error = %v", name, err)
		}
		node := exported.Document.Nodes[0]
		if node.TypeVersion != test.want {
			t.Errorf("%s: exported at %v, want %v", name, node.TypeVersion, test.want)
		}
		if _, present := node.Parameters["literalPercent"]; present {
			t.Errorf("%s: literalPercent went out to n8n, which has no such parameter", name)
		}
		for _, lossy := range exported.Lossy {
			if lossy.Field == "typeVersion" {
				t.Errorf("%s: lossy typeVersion: %s", name, lossy.Reason)
			}
		}
	}
}

// A node authored here with Send Binary File and no field named reads the
// data field; n8n reads none when the field is left empty, so the export
// writes it.
func TestFacebookGraphExportNamesTheBinaryFieldThisServerReads(t *testing.T) {
	t.Parallel()
	_, result := importNode(t, facebookGraphType, 1, `{"httpRequestMethod":"POST","node":"me","edge":"photos","sendBinaryData":true}`)
	if got := exportedLegacyNode(t, result).Parameters["binaryPropertyName"]; got != "data" {
		t.Errorf("binaryPropertyName = %#v, want data", got)
	}
}
