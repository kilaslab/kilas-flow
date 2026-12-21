package n8n

import (
	"fmt"
	"strings"
)

// Google Analytics. n8n's version 2 node reads a Google Analytics 4 report
// under the keys the native node reads (propertyId, dateRange, metricsGA4,
// dimensionsGA4, returnAll, limit, simple, additionalFields), so the
// translator carries them across and writes down the selection an export
// leaves at its defaults. Universal Analytics, which version 1 only spoke and
// version 2 still offers beside GA4, and the User Activity resource that read
// it, have nothing left to call: Google stopped serving Universal Analytics in
// 2024. Those arrive as the unsupported placeholder naming why.

// GoogleAnalyticsNodeType mirrors the nodes package's;
// TestGoogleAnalyticsImportAgreesWithTheNode keeps them in step.
const GoogleAnalyticsNodeType = "kilasflow.googleAnalytics"

const googleAnalyticsRefusalTail = "; it was imported as an unsupported placeholder"

// googleAnalyticsFields are the Additional Fields the native node applies to
// a GA4 report.
var googleAnalyticsFields = map[string]bool{
	"currencyCode": true, "dimensionFiltersUI": true, "keepEmptyRows": true, "metricAggregations": true,
	"metricsFiltersUI": true, "orderByUI": true, "returnPropertyQuota": true,
}

// googleAnalyticsDateRanges are the Date Range presets the native node
// computes, the same list as nodes.AnalyticsDateRanges.
var googleAnalyticsDateRanges = map[string]bool{
	"today": true, "yesterday": true, "last7days": true, "last30days": true,
	"lastCalendarWeek": true, "lastCalendarMonth": true, "custom": true,
}

func refuseUnsupportedGoogleAnalytics(node Node) string {
	const universalGone = "Google stopped serving Universal Analytics in July 2024, so there is nothing left for it to call; rebuild it on a Google Analytics 4 property"
	if node.TypeVersion < 2 {
		return "this is n8n's version 1 Google Analytics node, which reads Universal Analytics reports only: " + universalGone + googleAnalyticsRefusalTail
	}
	resource, resourceIsExpression := chatSelector(node, "resource", "report")
	if resourceIsExpression {
		return ""
	}
	if resource != "report" {
		return fmt.Sprintf("this Google Analytics node works on the %s resource, which reads Universal Analytics data: ", resource) +
			universalGone + googleAnalyticsRefusalTail
	}
	operation, operationIsExpression := chatSelector(node, "operation", "get")
	if !operationIsExpression && operation != "get" {
		return fmt.Sprintf("this Google Analytics node runs %s, which KilasFlow's Google Analytics node does not: it gets GA4 reports", operation) + googleAnalyticsRefusalTail
	}
	propertyType, propertyTypeIsExpression := chatSelector(node, "propertyType", "ga4")
	if !propertyTypeIsExpression && propertyType != "ga4" {
		return fmt.Sprintf("this Google Analytics node reads a %s property's report, and KilasFlow's Google Analytics node reads Google Analytics 4 properties only: ", propertyType) +
			universalGone + googleAnalyticsRefusalTail
	}
	if period, isExpression := chatSelector(node, "dateRange", "last7days"); !isExpression && !googleAnalyticsDateRanges[period] {
		return fmt.Sprintf("this Google Analytics node asks for the date range %q, which KilasFlow's Google Analytics node does not compute", period) + googleAnalyticsRefusalTail
	}
	if unknown := unknownKeys(node.Parameters["additionalFields"], googleAnalyticsFields); len(unknown) > 0 {
		return "this Google Analytics node sets additionalFields." + strings.Join(unknown, ", additionalFields.") +
			", which KilasFlow's Google Analytics node does not apply" + googleAnalyticsRefusalTail
	}
	return ""
}

func googleAnalyticsToKilas(node Node) (map[string]any, []Unsupported) {
	parameters, _ := packToKilas(node)
	if parameters == nil {
		parameters = map[string]any{}
	}
	// The selection an export leaves out, written down, so the node does not
	// depend on having n8n's defaults.
	for key, fallback := range map[string]string{"resource": "report", "operation": "get", "propertyType": "ga4"} {
		if _, present := parameters[key]; !present {
			parameters[key] = fallback
		}
	}
	return parameters, nil
}
