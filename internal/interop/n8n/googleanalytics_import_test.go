package n8n_test

// n8n's Google Analytics node imports onto the native GA4 report node with
// nothing to replace but the credential, Universal Analytics and what the
// node does not apply arrive as the placeholder naming why, and an imported
// node goes back out as n8n's version 2. Every fixture here is a synthetic
// workflow written for these tests.

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func TestGoogleAnalyticsImportAgreesWithTheNode(t *testing.T) {
	t.Parallel()

	if n8n.GoogleAnalyticsNodeType != nodes.GoogleAnalyticsNodeType {
		t.Fatalf("the adapter names %q and the node pack %q", n8n.GoogleAnalyticsNodeType, nodes.GoogleAnalyticsNodeType)
	}
	if nodes.GoogleAnalyticsCredentialType != credentials.GoogleAnalyticsOAuthType {
		t.Fatalf("the node asks for %q and the credential type is %q", nodes.GoogleAnalyticsCredentialType, credentials.GoogleAnalyticsOAuthType)
	}
	for _, resource := range []string{"report", "userActivity"} {
		for _, operation := range []string{"get", "search"} {
			for _, propertyType := range []string{"ga4", "universal"} {
				parameters := `{"resource":"` + resource + `","operation":"` + operation + `","propertyType":"` + propertyType + `","propertyId":"1"}`
				imported, _ := importNode(t, "n8n-nodes-base.googleAnalytics", 2, parameters)
				if got, want := imported.Type != n8n.UnsupportedNodeType, nodes.GoogleAnalyticsSupports(resource, operation, propertyType); got != want {
					t.Errorf("%s %s %s: imports as the node = %v, and the node runs it = %v", resource, operation, propertyType, got, want)
				}
			}
		}
	}
	// The date ranges the importer lets through are the ones the node computes.
	for _, period := range []string{"today", "yesterday", "last7days", "last30days", "lastCalendarWeek", "lastCalendarMonth", "custom",
		"lastCalendarQuarter", "lastCalendarYear", "last365days", "thisMonth"} {
		imported, _ := importNode(t, "n8n-nodes-base.googleAnalytics", 2, `{"propertyId":"1","dateRange":"`+period+`"}`)
		if got, want := imported.Type != n8n.UnsupportedNodeType, nodes.AnalyticsDateRanges[period]; got != want {
			t.Errorf("date range %s: imports as the node = %v, and the node computes it = %v", period, got, want)
		}
	}
}

// A GA4 report as an n8n template writes it: the selection at its defaults
// and so left out, the property as a locator, every documented key set.
const googleAnalyticsReportParameters = `{
  "propertyId": {"__rl": true, "mode": "list", "value": "345678901", "cachedResultName": "Shop"},
  "dateRange": "custom",
  "startDate": "={{ $now.minus({days: 7}).toISO() }}",
  "endDate": "2026-12-20T00:00:00",
  "metricsGA4": {"metricValues": [{"listName": "sessions"}, {"listName": "other", "name": "conversions"}]},
  "dimensionsGA4": {"dimensionValues": [{"listName": "date"}, {"listName": "other", "name": "={{ $json.dimension }}"}]},
  "returnAll": true,
  "simple": false,
  "additionalFields": {
    "keepEmptyRows": true,
    "currencyCode": "IDR",
    "orderByUI": {"metricOrderBy": [{"desc": true, "metricName": "sessions"}]},
    "dimensionFiltersUI": {"filterExpressions": {"expression": {"stringFilter": [{"listName": "country", "value": "Indonesia"}]}}}
  }
}`

func TestAGoogleAnalyticsReportImportsReadyAndGoesBackOutAsWritten(t *testing.T) {
	t.Parallel()

	fixture := strings.Replace(legacyNodeFixture("n8n-nodes-base.googleAnalytics", 2, googleAnalyticsReportParameters),
		`"position":[220,0],"parameters":`, `"position":[220,0],"credentials":{"googleAnalyticsOAuth2":{"id":"4","name":"GA account"}},"parameters":`, 1)
	result := importFixture(t, fixture)
	imported := nodeByName(result.Document, "Legacy")
	// n8n's version is kept, as for every mapped node; the registry resolves
	// it down to the node's version 1.
	if imported.Type != nodes.GoogleAnalyticsNodeType || imported.TypeVersion != workflow.V(2) {
		t.Fatalf("imported as %s v%s, want the native node; issues = %#v", imported.Type, imported.TypeVersion, result.Unsupported)
	}
	if imported.Parameters["resource"] != "report" || imported.Parameters["operation"] != "get" || imported.Parameters["propertyType"] != "ga4" {
		t.Errorf("selection = %#v / %#v / %#v, want n8n's defaults written down",
			imported.Parameters["resource"], imported.Parameters["operation"], imported.Parameters["propertyType"])
	}
	if locator, _ := imported.Parameters["propertyId"].(map[string]any); locator["value"] != "345678901" {
		t.Errorf("propertyId = %#v", imported.Parameters["propertyId"])
	}
	if got := expressionTemplate(t, imported.Parameters["startDate"]); !strings.Contains(got, "$now.minus") {
		t.Errorf("startDate = %q, want the expression", got)
	}
	for _, key := range []string{"metricsGA4", "dimensionsGA4", "additionalFields", "returnAll", "simple", "dateRange", "endDate"} {
		if _, present := imported.Parameters[key]; !present {
			t.Errorf("%s was not carried", key)
		}
	}
	// The one blocking issue is the credential, which names the local type
	// the node accepts though n8n's type is spelled differently.
	blocking := blockingFor(result, "Legacy")
	if len(blocking) != 1 || blocking[0].Field != "credentials" ||
		!strings.Contains(blocking[0].Reason, `googleAnalyticsOAuth2 "GA account"`) ||
		!slices.Equal(blocking[0].CredentialTypes, []string{credentials.GoogleAnalyticsOAuthType}) {
		t.Fatalf("blocking issues = %#v, want only the attachable Google Analytics credential", blocking)
	}
	compileImported(t, result.Document, registry(t))

	exported := exportedLegacyNode(t, result)
	if exported.Type != "n8n-nodes-base.googleAnalytics" || exported.TypeVersion != 2 {
		t.Fatalf("exported as %s %v, want n8n-nodes-base.googleAnalytics 2", exported.Type, exported.TypeVersion)
	}
	var original map[string]any
	if err := json.Unmarshal([]byte(googleAnalyticsReportParameters), &original); err != nil {
		t.Fatal(err)
	}
	for _, key := range slices.Sorted(maps.Keys(original)) {
		if !reflect.DeepEqual(exported.Parameters[key], original[key]) {
			t.Errorf("exported %s = %#v, want %#v", key, exported.Parameters[key], original[key])
		}
	}
}

func TestAGoogleAnalyticsNodeItCannotRunArrivesAsThePlaceholder(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		version    float64
		parameters string
		reason     string
	}{
		"version 1":          {1, `{"viewId":"12345","additionalFields":{}}`, "Universal Analytics"},
		"universal property": {2, `{"propertyType":"universal","viewId":"12345"}`, "Universal Analytics"},
		"user activity":      {2, `{"resource":"userActivity","operation":"search","viewId":"1","userId":"u"}`, "Universal Analytics"},
		"a preset it lacks":  {2, `{"propertyId":"1","dateRange":"lastCalendarYear"}`, `"lastCalendarYear"`},
		"an unknown field":   {2, `{"propertyId":"1","additionalFields":{"cohortSpec":{}}}`, "additionalFields.cohortSpec"},
		"another operation":  {2, `{"operation":"batchGet","propertyId":"1"}`, "batchGet"},
	} {
		imported, result := importNode(t, "n8n-nodes-base.googleAnalytics", test.version, test.parameters)
		if imported.Type != n8n.UnsupportedNodeType {
			t.Errorf("%s: imported as %q, want the placeholder", name, imported.Type)
			continue
		}
		named := false
		for _, issue := range result.Unsupported {
			named = named || (strings.Contains(issue.Reason, "Google Analytics") && strings.Contains(issue.Reason, test.reason))
		}
		if !named {
			t.Errorf("%s: issues = %#v, want a reason naming the node and %s", name, result.Unsupported, test.reason)
		}
	}
	// A selection an expression makes is the node's to judge when it runs.
	imported, _ := importNode(t, "n8n-nodes-base.googleAnalytics", 2, `{"propertyType":"={{ $json.kind }}","propertyId":"1"}`)
	if imported.Type != nodes.GoogleAnalyticsNodeType {
		t.Errorf("a property type from data imported as %q, want the node", imported.Type)
	}
}
