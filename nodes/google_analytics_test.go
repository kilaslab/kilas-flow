package nodes_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// The Google Analytics node against a stub of the GA4 Data API. Not parallel:
// the API root is a package variable.

const analyticsReportPath = "POST /v1beta/properties/123456:runReport"

func newFakeAnalytics(t *testing.T) *fakeGoogle {
	t.Helper()
	fake := newFakeGoogle(t)
	t.Cleanup(nodes.SetGoogleAnalyticsAPIRootForTest(fake.server.URL + "/v1beta"))
	return fake
}

// runAnalytics runs the node once over one input item, with the clock at now
// and the workflow in zone.
func runAnalytics(t *testing.T, fake *fakeGoogle, zone string, now time.Time, input map[string]any, parameters map[string]any) ([]workflow.Item, error) {
	t.Helper()
	executor := nodes.NewGoogleAnalyticsExecutor(fake.policy())
	ir := workflow.IRNode{
		ID: "ga", Name: "Analytics", Type: nodes.GoogleAnalyticsNodeType, TypeVersion: workflow.V(1),
		Parameters:  parameters,
		Credentials: map[string]string{nodes.GoogleAnalyticsCredentialType: "cred"},
	}
	request := fake.request(nodes.GoogleAnalyticsCredentialType, zone)
	request.Now = func() time.Time { return now }
	if input == nil {
		input = map[string]any{}
	}
	output, err := executor.Execute(context.Background(), ir, workflow.NodeInput{"main": {{JSON: input}}}, request)
	if err != nil {
		return nil, err
	}
	return output[0], nil
}

// A Monday evening in UTC, which is already Tuesday morning in Jakarta.
var analyticsNow = time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)

// analyticsReport answers runReport with two dimensions and two metrics.
func analyticsReport(rows ...[]string) map[string]any {
	answer := map[string]any{
		"dimensionHeaders": []any{map[string]any{"name": "date"}, map[string]any{"name": "country"}},
		"metricHeaders": []any{
			map[string]any{"name": "totalUsers", "type": "TYPE_INTEGER"},
			map[string]any{"name": "sessions", "type": "TYPE_INTEGER"},
		},
		"rowCount": len(rows),
		"kind":     "analyticsData#runReport",
	}
	list := make([]any, 0, len(rows))
	for _, row := range rows {
		list = append(list, map[string]any{
			"dimensionValues": []any{map[string]any{"value": row[0]}, map[string]any{"value": row[1]}},
			"metricValues":    []any{map[string]any{"value": row[2]}, map[string]any{"value": row[3]}},
		})
	}
	if len(list) > 0 {
		answer["rows"] = list
	}
	return answer
}

func TestGoogleAnalyticsReportSendsTheWholeGA4RequestAndFlattensTheRows(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, func(fakeGoogleCall) (int, any) {
		return http.StatusOK, analyticsReport([]string{"20261214", "Indonesia", "12", "15"}, []string{"20261215", "Japan", "3", "4"})
	})

	items, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{
		"resource": "report", "operation": "get", "propertyType": "ga4",
		"propertyId": map[string]any{"__rl": true, "mode": "list", "value": "123456", "cachedResultName": "Shop"},
		"dateRange":  "custom", "startDate": "2026-12-01T00:00:00", "endDate": "2026-12-14",
		"metricsGA4": map[string]any{"metricValues": []any{
			map[string]any{"listName": "totalUsers"},
			map[string]any{"listName": "other", "name": "newUsers"},
			map[string]any{"listName": "custom", "name": "perUser", "expression": "eventCount/totalUsers", "invisible": true},
			// An expression left empty and visible are not sent.
			map[string]any{"listName": "custom", "name": "plain", "expression": "", "invisible": false},
		}},
		"dimensionsGA4": map[string]any{"dimensionValues": []any{
			map[string]any{"listName": "date"},
			map[string]any{"listName": "other", "name": "pagePath"},
		}},
		"returnAll": false, "limit": 10, "simple": true,
		"additionalFields": map[string]any{
			"currencyCode": "IDR", "keepEmptyRows": true, "returnPropertyQuota": true,
			"metricAggregations": []any{"TOTAL", "MAXIMUM"},
			"orderByUI": map[string]any{
				"metricOrderBy":     []any{map[string]any{"desc": true, "metricName": "totalUsers"}},
				"dimmensionOrderBy": []any{map[string]any{"dimensionName": "date", "orderType": "NUMERIC"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 1 {
		t.Fatalf("calls = %#v, want one runReport", calls)
	}
	if calls[0].Token != "Bearer token" {
		t.Errorf("Authorization = %q", calls[0].Token)
	}
	want := map[string]any{
		"dateRanges": []any{map[string]any{"startDate": "2026-12-01", "endDate": "2026-12-14"}},
		"metrics": []any{
			map[string]any{"name": "totalUsers"},
			map[string]any{"name": "newUsers"},
			map[string]any{"name": "perUser", "expression": "eventCount/totalUsers", "invisible": true},
			map[string]any{"name": "plain"},
		},
		"dimensions":          []any{map[string]any{"name": "date"}, map[string]any{"name": "pagePath"}},
		"currencyCode":        "IDR",
		"keepEmptyRows":       true,
		"returnPropertyQuota": true,
		"metricAggregations":  []any{"TOTAL", "MAXIMUM"},
		"orderBys": []any{
			map[string]any{"desc": true, "metric": map[string]any{"metricName": "totalUsers"}},
			map[string]any{"desc": false, "dimension": map[string]any{"dimensionName": "date", "orderType": "NUMERIC"}},
		},
		"limit": float64(10),
	}
	if !reflect.DeepEqual(calls[0].Body, want) {
		t.Errorf("body =\n%#v\nwant\n%#v", calls[0].Body, want)
	}
	wantItems := []map[string]any{
		{"date": "20261214", "country": "Indonesia", "totalUsers": "12", "sessions": "15"},
		{"date": "20261215", "country": "Japan", "totalUsers": "3", "sessions": "4"},
	}
	if len(items) != len(wantItems) {
		t.Fatalf("items = %#v", items)
	}
	for index, item := range items {
		if !reflect.DeepEqual(item.JSON, wantItems[index]) {
			t.Errorf("item %d = %#v, want %#v", index, item.JSON, wantItems[index])
		}
	}
}

// An export that leaves the defaults out reads as n8n's node does: the last 7
// days, total users by date, 50 rows, simplified, and nothing optional sent.
func TestGoogleAnalyticsDefaultsAreN8NsAndNothingOptionalIsSent(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{"rowCount": 0} })

	items, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{"propertyId": "123456"})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 0 {
		t.Errorf("items = %#v, want none for a report with no rows", items)
	}
	want := map[string]any{
		"dateRanges": []any{map[string]any{"startDate": "2026-12-14", "endDate": "2026-12-21"}},
		"metrics":    []any{map[string]any{"name": "totalUsers"}},
		"dimensions": []any{map[string]any{"name": "date"}},
		"limit":      float64(50),
	}
	if got := fake.recorded()[0].Body; !reflect.DeepEqual(got, want) {
		t.Errorf("body = %#v, want %#v", got, want)
	}
}

// An emptied Metrics or Dimensions list sends none, rather than n8n's default.
func TestGoogleAnalyticsAnEmptiedListSendsNoMetricsOrDimensions(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{} })
	if _, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{
		"propertyId": "123456", "metricsGA4": map[string]any{}, "dimensionsGA4": map[string]any{"dimensionValues": []any{}},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	body := fake.recorded()[0].Body
	if _, sent := body["metrics"]; sent {
		t.Errorf("metrics = %#v, want none", body["metrics"])
	}
	if _, sent := body["dimensions"]; sent {
		t.Errorf("dimensions = %#v, want none", body["dimensions"])
	}
}

func TestGoogleAnalyticsDateRangePresetsCountDaysInTheWorkflowZone(t *testing.T) {
	sunday := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	endOfMarch := time.Date(2027, 3, 31, 10, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name, zone, preset string
		now                time.Time
		start, end         string
	}{
		// 20:00 UTC on Monday 21 December is 03:00 on Tuesday the 22nd in Jakarta.
		{"today in Jakarta", "Asia/Jakarta", "today", analyticsNow, "2026-12-22", "2026-12-22"},
		{"today in UTC", "UTC", "today", analyticsNow, "2026-12-21", "2026-12-21"},
		{"yesterday", "Asia/Jakarta", "yesterday", analyticsNow, "2026-12-21", "2026-12-21"},
		{"last 7 days", "Asia/Jakarta", "last7days", analyticsNow, "2026-12-15", "2026-12-22"},
		{"last 30 days", "Asia/Jakarta", "last30days", analyticsNow, "2026-11-22", "2026-12-22"},
		{"last week from a Tuesday", "Asia/Jakarta", "lastCalendarWeek", analyticsNow, "2026-12-14", "2026-12-20"},
		{"last week from a Monday", "UTC", "lastCalendarWeek", analyticsNow, "2026-12-14", "2026-12-20"},
		{"last week from a Sunday", "UTC", "lastCalendarWeek", sunday, "2026-12-14", "2026-12-20"},
		{"last month", "Asia/Jakarta", "lastCalendarMonth", analyticsNow, "2026-11-01", "2026-11-30"},
		{"last month from the 31st", "UTC", "lastCalendarMonth", endOfMarch, "2027-02-01", "2027-02-28"},
		{"custom, left empty", "UTC", "custom", analyticsNow, "2026-12-13", "2026-12-20"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := newFakeAnalytics(t)
			fake.on(analyticsReportPath, func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{} })
			if _, err := runAnalytics(t, fake, test.zone, test.now, nil, map[string]any{"propertyId": "123456", "dateRange": test.preset}); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			want := []any{map[string]any{"startDate": test.start, "endDate": test.end}}
			if got := fake.recorded()[0].Body["dateRanges"]; !reflect.DeepEqual(got, want) {
				t.Errorf("dateRanges = %#v, want %#v", got, want)
			}
		})
	}
}

// A custom start or end with an offset of its own is moved into the
// workflow's zone before its day is taken.
func TestGoogleAnalyticsCustomRangeTakesTheDayInTheWorkflowZone(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{} })
	if _, err := runAnalytics(t, fake, "Asia/Jakarta", analyticsNow, nil, map[string]any{
		"propertyId": "123456", "dateRange": "custom",
		// 18:00 UTC on the 1st is 01:00 on the 2nd in Jakarta.
		"startDate": "2026-12-01T18:00:00Z", "endDate": "2026-12-10T23:59:00",
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := []any{map[string]any{"startDate": "2026-12-02", "endDate": "2026-12-10"}}
	if got := fake.recorded()[0].Body["dateRanges"]; !reflect.DeepEqual(got, want) {
		t.Errorf("dateRanges = %#v, want %#v", got, want)
	}
}

func TestGoogleAnalyticsRefusesARangeThatEndsBeforeItStartsWithoutCallingGoogle(t *testing.T) {
	fake := newFakeAnalytics(t)
	_, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{
		"propertyId": "123456", "dateRange": "custom", "startDate": "2026-12-10", "endDate": "2026-12-01",
	})
	if err == nil || !strings.Contains(err.Error(), "is after the end") {
		t.Fatalf("Execute() error = %v, want the range refused", err)
	}
	if calls := fake.recorded(); len(calls) != 0 {
		t.Errorf("calls = %#v, want none", calls)
	}
}

// pagedReport answers runReport with total rows in all, at most perPage at a
// time from the offset asked for, whatever limit was asked.
func pagedReport(total, perPage int) func(call fakeGoogleCall) (int, any) {
	return func(call fakeGoogleCall) (int, any) {
		offset := 0
		if value, ok := call.Body["offset"].(float64); ok {
			offset = int(value)
		}
		rows := make([][]string, 0)
		for index := offset; index < total && index < offset+perPage; index++ {
			rows = append(rows, []string{"2026121" + string(rune('0'+index)), "ID", "1", "1"})
		}
		answer := analyticsReport(rows...)
		answer["rowCount"] = total
		return http.StatusOK, answer
	}
}

func TestGoogleAnalyticsReturnAllReadsPagesUntilTheRowCount(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, pagedReport(5, 2))

	items, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{"propertyId": "123456", "returnAll": true, "limit": 1})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 3 {
		t.Fatalf("calls = %d, want 3 pages", len(calls))
	}
	for index, call := range calls {
		if call.Body["offset"] != float64(2*index) || call.Body["limit"] != float64(100000) {
			t.Errorf("page %d asked offset %v limit %v, want offset %d limit 100000", index, call.Body["offset"], call.Body["limit"], 2*index)
		}
	}
	if len(items) != 5 {
		t.Fatalf("items = %d, want every row", len(items))
	}
	for index, item := range items {
		if want := "2026121" + string(rune('0'+index)); item.JSON["date"] != want {
			t.Errorf("item %d date = %v, want %s", index, item.JSON["date"], want)
		}
	}
}

// Without Return All one call asks for Limit rows, however many the report has.
func TestGoogleAnalyticsLimitAsksForOnePage(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, pagedReport(9, 3))

	items, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{"propertyId": "123456", "limit": 3})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	calls := fake.recorded()
	if len(calls) != 1 || calls[0].Body["limit"] != float64(3) {
		t.Fatalf("calls = %#v, want one asking for 3 rows", calls)
	}
	if _, sent := calls[0].Body["offset"]; sent {
		t.Errorf("offset sent without Return all")
	}
	if len(items) != 3 {
		t.Errorf("items = %d, want 3", len(items))
	}

	fake = newFakeAnalytics(t)
	if _, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{"propertyId": "123456", "limit": 0}); err == nil ||
		!strings.Contains(err.Error(), "at least 1") {
		t.Errorf("a limit of 0: error = %v, want it refused", err)
	}
}

// A page with no rows while Google still reports more would be asked for
// again forever: the read stops with an error instead.
func TestGoogleAnalyticsReturnAllStopsOnAPageThatMakesNoProgress(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, func(call fakeGoogleCall) (int, any) {
		if call.Body["offset"] == float64(0) {
			return pagedReport(5, 2)(call)
		}
		answer := analyticsReport()
		answer["rowCount"] = 5
		return http.StatusOK, answer
	})
	_, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{"propertyId": "123456", "returnAll": true})
	if err == nil || !strings.Contains(err.Error(), "would never finish") {
		t.Fatalf("Execute() error = %v, want the stalled read named", err)
	}
	if calls := fake.recorded(); len(calls) != 2 {
		t.Errorf("calls = %d, want the stall noticed on the second page", len(calls))
	}
}

// Simplify Output off returns Google's answer whole, as one item; under Return
// All it holds every page's rows.
func TestGoogleAnalyticsRawOutputIsTheWholeAnswer(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, pagedReport(3, 2))

	items, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{"propertyId": "123456", "returnAll": true, "simple": false})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want one", len(items))
	}
	answer := items[0].JSON
	if rows, _ := answer["rows"].([]any); len(rows) != 3 {
		t.Errorf("rows = %#v, want all 3", answer["rows"])
	}
	if answer["rowCount"] != float64(3) || answer["kind"] != "analyticsData#runReport" {
		t.Errorf("answer = %#v, want Google's fields kept", answer)
	}
	if _, kept := answer["metricHeaders"]; !kept {
		t.Error("the metric headers were dropped")
	}
}

func TestGoogleAnalyticsBuildsDimensionAndMetricFilters(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{} })
	if _, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{
		"propertyId": "123456",
		"additionalFields": map[string]any{
			"dimensionFiltersUI": map[string]any{"filterExpressions": map[string]any{
				// The group type left out is And.
				"expression": map[string]any{
					"stringFilter": []any{map[string]any{"listName": "country", "value": "Indonesia", "matchType": "BEGINS_WITH", "caseSensitive": false}},
					"inListFilter": []any{map[string]any{"listName": "other", "name": "pagePath", "values": "/a, /b,,/c"}},
					"numericFilter": []any{map[string]any{
						"listName": "other", "name": "year", "valueType": "int64Value", "value": "2026", "operation": "GREATER_THAN",
					}},
				},
			}},
			"metricsFiltersUI": map[string]any{"filterExpressions": map[string]any{
				"filterExpressionType": "orGroup",
				"expression": map[string]any{
					"betweenFilter": []any{map[string]any{"listName": "sessions", "fromValue": "1", "toValue": "10"}},
					"numericFilter": []any{map[string]any{"listName": "custom", "name": "perUser", "value": 2.5, "operation": "LESS_THAN"}},
				},
			}},
		},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	body := fake.recorded()[0].Body
	wantDimension := map[string]any{"andGroup": map[string]any{"expressions": []any{
		map[string]any{"filter": map[string]any{"fieldName": "country",
			"stringFilter": map[string]any{"value": "Indonesia", "caseSensitive": false, "matchType": "BEGINS_WITH"}}},
		map[string]any{"filter": map[string]any{"fieldName": "pagePath",
			"inListFilter": map[string]any{"values": []any{"/a", "/b", "/c"}, "caseSensitive": true}}},
		map[string]any{"filter": map[string]any{"fieldName": "year",
			"numericFilter": map[string]any{"operation": "GREATER_THAN", "value": map[string]any{"int64Value": "2026"}}}},
	}}}
	if !reflect.DeepEqual(body["dimensionFilter"], wantDimension) {
		t.Errorf("dimensionFilter =\n%#v\nwant\n%#v", body["dimensionFilter"], wantDimension)
	}
	wantMetric := map[string]any{"orGroup": map[string]any{"expressions": []any{
		map[string]any{"filter": map[string]any{"fieldName": "sessions", "betweenFilter": map[string]any{
			"fromValue": map[string]any{"doubleValue": 1.0}, "toValue": map[string]any{"doubleValue": 10.0}}}},
		map[string]any{"filter": map[string]any{"fieldName": "perUser", "numericFilter": map[string]any{
			"operation": "LESS_THAN", "value": map[string]any{"doubleValue": 2.5}}}},
	}}}
	if !reflect.DeepEqual(body["metricFilter"], wantMetric) {
		t.Errorf("metricFilter =\n%#v\nwant\n%#v", body["metricFilter"], wantMetric)
	}
}

// Parameters an expression fills, nested ones included, are read per item.
func TestGoogleAnalyticsReadsExpressionValuedFieldsFromTheItem(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on("POST /v1beta/properties/987654:runReport", func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{} })
	if _, err := runAnalytics(t, fake, "UTC", analyticsNow, map[string]any{"property": "987654", "metric": "conversions"}, map[string]any{
		"propertyId": map[string]any{"__rl": true, "mode": "id", "value": "={{ $json.property }}"},
		"metricsGA4": map[string]any{"metricValues": []any{map[string]any{"listName": "other", "name": "={{ $json.metric }}"}}},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := []any{map[string]any{"name": "conversions"}}
	if got := fake.recorded()[0].Body["metrics"]; !reflect.DeepEqual(got, want) {
		t.Errorf("metrics = %#v, want %#v", got, want)
	}
}

func TestGoogleAnalyticsReadsThePropertyFromAnAnalyticsAddress(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, func(fakeGoogleCall) (int, any) { return http.StatusOK, map[string]any{} })
	for _, locator := range []any{
		map[string]any{"__rl": true, "mode": "url", "value": "https://analytics.google.com/analytics/web/#/p123456/reports/intelligenthome"},
		"properties/123456",
	} {
		if _, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{"propertyId": locator}); err != nil {
			t.Errorf("%v: Execute() error = %v", locator, err)
		}
	}
	if calls := fake.recorded(); len(calls) != 2 {
		t.Errorf("calls = %d, want both reports run", len(calls))
	}
}

// What the node cannot run is refused by name before anything is sent.
func TestGoogleAnalyticsRefusesWhatItDoesNotRunBeforeCallingGoogle(t *testing.T) {
	for name, test := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"universal analytics": {map[string]any{"propertyType": "universal", "propertyId": "123456"}, "Universal Analytics"},
		"user activity":       {map[string]any{"resource": "userActivity", "operation": "search"}, "userActivity: search"},
		"no property":         {map[string]any{}, "property is required"},
		"a property name":     {map[string]any{"propertyId": "Shop"}, "not a GA4 property ID"},
		"a dot path":          {map[string]any{"propertyId": ".."}, "not a GA4 property ID"},
		"another address":     {map[string]any{"propertyId": map[string]any{"mode": "url", "value": "https://example.com/p1/"}}, "not a Google Analytics address"},
		"unknown preset":      {map[string]any{"propertyId": "123456", "dateRange": "lastCalendarYear"}, `no date range "lastCalendarYear"`},
		"a metric twice": {map[string]any{"propertyId": "123456", "metricsGA4": map[string]any{"metricValues": []any{
			map[string]any{"listName": "sessions"}, map[string]any{"listName": "other", "name": "sessions"},
		}}}, "metric sessions is listed more than once"},
		"an unknown aggregation": {map[string]any{"propertyId": "123456", "additionalFields": map[string]any{"metricAggregations": []any{"AVERAGE"}}}, `"AVERAGE"`},
		"an empty in-list filter": {map[string]any{"propertyId": "123456", "additionalFields": map[string]any{"dimensionFiltersUI": map[string]any{
			"filterExpressions": map[string]any{"expression": map[string]any{"inListFilter": []any{map[string]any{"listName": "city", "values": " , "}}}},
		}}}, "at least one value"},
		"an other metric left blank": {map[string]any{"propertyId": "123456", "metricsGA4": map[string]any{"metricValues": []any{
			map[string]any{"listName": "other", "name": "  "},
		}}}, "a metric has no name"},
		"a derived metric whose name came out empty": {map[string]any{"propertyId": "123456", "metricsGA4": map[string]any{"metricValues": []any{
			map[string]any{"listName": "custom", "name": "={{ $json.missing }}", "expression": "sessions/totalUsers"},
		}}}, "a metric has no name"},
		"an other dimension left blank": {map[string]any{"propertyId": "123456", "dimensionsGA4": map[string]any{"dimensionValues": []any{
			map[string]any{"listName": "other", "name": ""},
		}}}, "a dimension has no name"},
		"a blank numeric value": {map[string]any{"propertyId": "123456", "additionalFields": map[string]any{"metricsFiltersUI": map[string]any{
			"filterExpressions": map[string]any{"expression": map[string]any{"numericFilter": []any{map[string]any{"listName": "sessions", "value": ""}}}},
		}}}, "value is empty"},
		"a fraction for a whole-number filter": {map[string]any{"propertyId": "123456", "additionalFields": map[string]any{"metricsFiltersUI": map[string]any{
			"filterExpressions": map[string]any{"expression": map[string]any{"betweenFilter": []any{
				map[string]any{"listName": "sessions", "valueType": "int64Value", "fromValue": "1.5", "toValue": "3"}}}},
		}}}, "not a whole number"},
		"text for a number": {map[string]any{"propertyId": "123456", "additionalFields": map[string]any{"metricsFiltersUI": map[string]any{
			"filterExpressions": map[string]any{"expression": map[string]any{"numericFilter": []any{map[string]any{"listName": "sessions", "value": "many"}}}},
		}}}, "not a number"},
		"an order with no metric": {map[string]any{"propertyId": "123456", "additionalFields": map[string]any{"orderByUI": map[string]any{
			"metricOrderBy": []any{map[string]any{"desc": true}},
		}}}, "no metric name"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFakeAnalytics(t)
			_, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, test.parameters)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Execute() error = %v, want it to say %q", err, test.want)
			}
			if !strings.Contains(err.Error(), `"Analytics"`) {
				t.Errorf("error = %v, want it to name the node", err)
			}
			if calls := fake.recorded(); len(calls) != 0 {
				t.Errorf("calls = %#v, want none", calls)
			}
		})
	}
}

func TestGoogleAnalyticsNamesGooglesRefusal(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on(analyticsReportPath, func(fakeGoogleCall) (int, any) {
		return http.StatusForbidden, map[string]any{"error": map[string]any{
			"code": 403, "status": "PERMISSION_DENIED", "message": "User does not have sufficient permissions for this property.",
		}}
	})
	_, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{"propertyId": "123456"})
	var refusal *nodes.GoogleAPIError
	if !errors.As(err, &refusal) {
		t.Fatalf("Execute() error = %v, want a GoogleAPIError", err)
	}
	if refusal.Service != "Google Analytics" || refusal.Action != "properties.runReport" || refusal.Status != http.StatusForbidden ||
		!strings.Contains(refusal.Message, "sufficient permissions") || refusal.Hint == "" {
		t.Errorf("refusal = %#v", refusal)
	}
}

func TestGoogleAnalyticsValidateRefusesWhatTheNodeDoesNotRun(t *testing.T) {
	definition := findDefinition(t, nodes.GoogleAnalyticsNodeType)
	for _, test := range []struct {
		parameters map[string]any
		refused    bool
	}{
		{map[string]any{"propertyType": "universal"}, true},
		{map[string]any{"resource": "userActivity"}, true},
		{map[string]any{"dateRange": "last365days"}, true},
		{map[string]any{"dateRange": "lastCalendarWeek"}, false},
		// A choice an expression makes is judged when the node runs.
		{map[string]any{"propertyType": map[string]any{"mode": "expression", "value": "{{ $json.kind }}"}}, false},
		{map[string]any{}, false},
	} {
		err := definition.Validate(workflow.Node{Parameters: test.parameters})
		if (err != nil) != test.refused {
			t.Errorf("%v: Validate() error = %v, want refused = %v", test.parameters, err, test.refused)
		}
	}
}

// n8n's default name applies only to a row that leaves the name out: an
// other metric with no name key reports totalUsers, a derived one is
// custom_metric, and an in-list filter given a list from an expression sends
// each entry rather than the list's text.
func TestGoogleAnalyticsDefaultsANameOnlyWhenTheRowLeavesItOut(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on("POST /v1beta/properties/123456:runReport", func(fakeGoogleCall) (int, any) { return http.StatusOK, analyticsReport() })
	if _, err := runAnalytics(t, fake, "UTC", analyticsNow, map[string]any{"pages": []any{"/a", " /b "}}, map[string]any{
		"propertyId": "123456",
		"metricsGA4": map[string]any{"metricValues": []any{
			map[string]any{"listName": "other"},
			map[string]any{"listName": "custom", "expression": "sessions/totalUsers"},
		}},
		"additionalFields": map[string]any{"dimensionFiltersUI": map[string]any{"filterExpressions": map[string]any{"expression": map[string]any{
			"inListFilter": []any{map[string]any{"listName": "pagePath", "values": "={{ $json.pages }}"}},
		}}}},
	}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	body := fake.recorded()[0].Body
	wantMetrics := []any{
		map[string]any{"name": "totalUsers"},
		map[string]any{"name": "custom_metric", "expression": "sessions/totalUsers"},
	}
	if !reflect.DeepEqual(body["metrics"], wantMetrics) {
		t.Errorf("metrics = %#v, want %#v", body["metrics"], wantMetrics)
	}
	filter, _ := body["dimensionFilter"].(map[string]any)
	got := fmt.Sprint(filter)
	if !strings.Contains(got, "values:[/a /b]") {
		t.Errorf("dimensionFilter = %v, want the list's two entries", filter)
	}
}

// A whole number for an integer comparison goes as the API's text form of
// int64, and a cell Google leaves out (it omits "") comes out as "".
func TestGoogleAnalyticsSendsWholeNumbersAsInt64TextAndKeepsEmptyCells(t *testing.T) {
	fake := newFakeAnalytics(t)
	fake.on("POST /v1beta/properties/123456:runReport", func(fakeGoogleCall) (int, any) {
		answer := analyticsReport([]string{"20261220", "ID", "5", "7"})
		row := answer["rows"].([]any)[0].(map[string]any)
		row["dimensionValues"].([]any)[1] = map[string]any{}
		return http.StatusOK, answer
	})
	items, err := runAnalytics(t, fake, "UTC", analyticsNow, nil, map[string]any{
		"propertyId": "123456",
		"additionalFields": map[string]any{"metricsFiltersUI": map[string]any{"filterExpressions": map[string]any{"expression": map[string]any{
			"numericFilter": []any{map[string]any{"listName": "sessions", "valueType": "int64Value", "value": 40.0, "operation": "GREATER_THAN"}},
		}}}},
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	filter := fmt.Sprint(fake.recorded()[0].Body["metricFilter"])
	if !strings.Contains(filter, "int64Value:40]") {
		t.Errorf("metricFilter = %v, want int64Value 40 as text", filter)
	}
	if len(items) != 1 || items[0].JSON["country"] != "" || items[0].JSON["date"] != "20261220" {
		t.Errorf("items = %#v, want the missing country as \"\"", items)
	}
}
