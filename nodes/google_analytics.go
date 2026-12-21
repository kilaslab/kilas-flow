package nodes

import (
	"context"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Google Analytics node: a Google Analytics 4 report, read through the
// Analytics Data API's runReport. Its parameter keys are the ones n8n's
// version 2 node writes for a GA4 report (propertyId, dateRange, metricsGA4,
// dimensionsGA4, returnAll, limit, simple, additionalFields), so an imported
// workflow runs as written. Universal Analytics, which Google switched off in
// 2024, and the User Activity resource that only it served are not run.
const (
	GoogleAnalyticsExecutorID = "core.googleAnalytics"
	GoogleAnalyticsNodeType   = "kilasflow.googleAnalytics"
	// GoogleAnalyticsCredentialType is the read-only Analytics OAuth2 type.
	// n8n calls its own googleAnalyticsOAuth2; the importer names this one
	// in its place.
	GoogleAnalyticsCredentialType = "googleAnalyticsOAuth2Api"

	googleAnalyticsDataAPIBase = "https://analyticsdata.googleapis.com/v1beta"
	// analyticsDefaultLimit is how many rows a report asks for without
	// Return All, as in n8n.
	analyticsDefaultLimit = 50
	// analyticsPageSize is the rows one page of a Return All read asks for,
	// and analyticsMaxPages bounds how many pages it reads.
	analyticsPageSize = 100000
	analyticsMaxPages = 100
)

// analyticsAPIRoot is a variable only so a test can aim it at a stub.
var analyticsAPIRoot = googleAnalyticsDataAPIBase

var googleAnalyticsAPI = googleService{name: "Google Analytics", credentialType: GoogleAnalyticsCredentialType}

// AnalyticsDateRanges are the Date Range presets the node computes, under
// n8n's values. The importer's list is kept equal to this one by a test.
var AnalyticsDateRanges = map[string]bool{
	"today": true, "yesterday": true, "last7days": true, "last30days": true,
	"lastCalendarWeek": true, "lastCalendarMonth": true, "custom": true,
}

// GoogleAnalyticsSupports reports whether the node runs a resource, operation
// and property type: the GA4 report, and nothing else.
func GoogleAnalyticsSupports(resource, operation, propertyType string) bool {
	return resource == "report" && operation == "get" && propertyType == "ga4"
}

// The metrics and dimensions the pickers offer by name. "other" names any
// metric or dimension the property has; "custom" defines a metric by an
// expression over others.
func analyticsMetricChoices() []node.PropertyOption {
	return []node.PropertyOption{
		{Label: "1 Day Active Users", Value: "active1DayUsers"},
		{Label: "28 Day Active Users", Value: "active28DayUsers"},
		{Label: "7 Day Active Users", Value: "active7DayUsers"},
		{Label: "Checkouts", Value: "checkouts"},
		{Label: "Events", Value: "eventCount"},
		{Label: "Page Views", Value: "screenPageViews"},
		{Label: "Session Duration", Value: "userEngagementDuration"},
		{Label: "Sessions", Value: "sessions"},
		{Label: "Sessions per User", Value: "sessionsPerUser"},
		{Label: "Total Users", Value: "totalUsers"},
		{Label: "Another metric (by API name)", Value: "other"},
		{Label: "Derived metric (expression)", Value: "custom"},
	}
}

func analyticsDimensionChoices() []node.PropertyOption {
	return []node.PropertyOption{
		{Label: "Browser", Value: "browser"},
		{Label: "Campaign", Value: "campaignName"},
		{Label: "City", Value: "city"},
		{Label: "Country", Value: "country"},
		{Label: "Date", Value: "date"},
		{Label: "Device Category", Value: "deviceCategory"},
		{Label: "Item Name", Value: "itemName"},
		{Label: "Language", Value: "language"},
		{Label: "Page Location", Value: "pageLocation"},
		{Label: "Source / Medium", Value: "sourceMedium"},
		{Label: "Another dimension (by API name)", Value: "other"},
	}
}

// analyticsFieldPicker is a metric or dimension picker row: the list, and the
// API name typed in when the list says other (or custom, for a metric).
func analyticsFieldPicker(metric bool) []node.PropertyDefinition {
	if metric {
		return []node.PropertyDefinition{
			{Key: "listName", Label: "Metric", Kind: node.PropertyOptions, Default: "totalUsers", Options: analyticsMetricChoices()},
			// No prefilled name: one field serves both choices, and a name
			// fit for one (totalUsers) would clash as the other's.
			{Key: "name", Label: "Name", Kind: node.PropertyString,
				Description: "The metric's API name, such as newUsers; for a derived metric, a label of your choosing that names its column in the answer.",
				VisibleWhen: []node.VisibilityCondition{{Key: "listName", Equals: "other"}, {Key: "listName", Equals: "custom"}}},
		}
	}
	return []node.PropertyDefinition{
		{Key: "listName", Label: "Dimension", Kind: node.PropertyOptions, Default: "date", Options: analyticsDimensionChoices()},
		{Key: "name", Label: "Name", Kind: node.PropertyString, Default: "date",
			Description: "The dimension's API name, such as pagePath.",
			VisibleWhen: []node.VisibilityCondition{{Key: "listName", Equals: "other"}}},
	}
}

func analyticsValueTypeField() node.PropertyDefinition {
	return node.PropertyDefinition{Key: "valueType", Label: "Value Type", Kind: node.PropertyOptions, Default: "doubleValue",
		Options: []node.PropertyOption{{Label: "Decimal", Value: "doubleValue"}, {Label: "Whole Number", Value: "int64Value"}}}
}

func analyticsNumericOperationField() node.PropertyDefinition {
	return node.PropertyDefinition{Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "EQUAL",
		Options: []node.PropertyOption{
			{Label: "Equal", Value: "EQUAL"},
			{Label: "Greater Than", Value: "GREATER_THAN"},
			{Label: "Greater Than or Equal", Value: "GREATER_THAN_OR_EQUAL"},
			{Label: "Less Than", Value: "LESS_THAN"},
			{Label: "Less Than or Equal", Value: "LESS_THAN_OR_EQUAL"},
		}}
}

// analyticsFilterField is Dimensions Filters or Metrics Filters: one group of
// conditions, all of which (And) or any of which (Or) a row must meet.
func analyticsFilterField(key, label string, metric bool) node.PropertyDefinition {
	var kinds []node.PropertyGroup
	numeric := node.PropertyGroup{Key: "numericFilter", Label: "Numeric Filter",
		Fields: append(analyticsFieldPicker(metric), analyticsValueTypeField(),
			node.PropertyDefinition{Key: "value", Label: "Value", Kind: node.PropertyString},
			analyticsNumericOperationField())}
	if metric {
		kinds = []node.PropertyGroup{
			{Key: "betweenFilter", Label: "Between Filter", Fields: append(analyticsFieldPicker(true), analyticsValueTypeField(),
				node.PropertyDefinition{Key: "fromValue", Label: "From Value", Kind: node.PropertyString},
				node.PropertyDefinition{Key: "toValue", Label: "To Value", Kind: node.PropertyString})},
			numeric,
		}
	} else {
		kinds = []node.PropertyGroup{
			{Key: "stringFilter", Label: "String Filter", Fields: append(analyticsFieldPicker(false),
				node.PropertyDefinition{Key: "value", Label: "Value", Kind: node.PropertyString},
				node.PropertyDefinition{Key: "caseSensitive", Label: "Case Sensitive", Kind: node.PropertyBoolean, Default: true},
				node.PropertyDefinition{Key: "matchType", Label: "Match Type", Kind: node.PropertyOptions, Default: "EXACT",
					Options: []node.PropertyOption{
						{Label: "Begins With", Value: "BEGINS_WITH"},
						{Label: "Contains", Value: "CONTAINS"},
						{Label: "Ends With", Value: "ENDS_WITH"},
						{Label: "Exact Match", Value: "EXACT"},
						{Label: "Regular Expression (Whole Value)", Value: "FULL_REGEXP"},
						{Label: "Regular Expression (Part of Value)", Value: "PARTIAL_REGEXP"},
					}})},
			{Key: "inListFilter", Label: "In List Filter", Fields: append(analyticsFieldPicker(false),
				node.PropertyDefinition{Key: "values", Label: "Values", Kind: node.PropertyString,
					Description: "The values to match, separated by commas."},
				node.PropertyDefinition{Key: "caseSensitive", Label: "Case Sensitive", Kind: node.PropertyBoolean, Default: true})},
			numeric,
		}
	}
	return node.PropertyDefinition{
		Key: key, Label: label, Kind: node.PropertyFixedCollection,
		Groups: []node.PropertyGroup{{
			Key: "filterExpressions", Label: "Filter Expressions",
			Fields: []node.PropertyDefinition{
				{Key: "filterExpressionType", Label: "Rows Must Match", Kind: node.PropertyOptions, Default: "andGroup",
					Options: []node.PropertyOption{{Label: "All Conditions", Value: "andGroup"}, {Label: "Any Condition", Value: "orGroup"}}},
				{Key: "expression", Label: "Conditions", Kind: node.PropertyFixedCollection,
					TypeOptions: &node.TypeOptions{MultipleValues: true}, Groups: kinds},
			},
		}},
	}
}

func googleAnalyticsNode() node.Definition {
	custom := []node.VisibilityCondition{{Key: "dateRange", Equals: "custom"}}
	return node.Definition{
		Type:        GoogleAnalyticsNodeType,
		Version:     workflow.V(1),
		DisplayName: "Google Analytics",
		Description: "Reads a Google Analytics 4 report: metrics over a date range, split by dimensions.",
		Category:    "Analytics",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:chart-column"},
		IconColor:   "#e37400",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: GoogleAnalyticsCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: "report",
				Options: []node.PropertyOption{{Label: "Report", Value: "report"}}},
			{Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: "get",
				Options: []node.PropertyOption{{Label: "Get", Value: "get"}}},
			{Key: "propertyType", Label: "Property Type", Kind: node.PropertyOptions, Default: "ga4",
				Options:     []node.PropertyOption{{Label: "Google Analytics 4", Value: "ga4"}},
				Description: "Universal Analytics properties stopped collecting and answering in 2024, so only GA4 is offered."},
			{
				Key: "propertyId", Label: "Property", Kind: node.PropertyResourceLocator, Required: true,
				Default:     map[string]any{"__rl": true, "mode": "id", "value": ""},
				Description: "The GA4 property to report on: its numeric ID, or an analytics.google.com address that names it (…/p123456/…).",
				Modes: []node.PropertyMode{
					{Name: "id", Label: "By ID", Kind: node.PropertyString, Placeholder: "123456"},
					{Name: "url", Label: "By URL", Kind: node.PropertyString, Placeholder: "https://analytics.google.com/analytics/web/#/p123456/"},
				},
			},
			{
				Key: "dateRange", Label: "Date Range", Kind: node.PropertyOptions, Required: true, Default: "last7days",
				Description: "Days are counted in the workflow's time zone. Last 7 Days runs from seven days ago through today, Last 30 Days from thirty days ago through today, and a calendar week from Monday to Sunday.",
				Options: []node.PropertyOption{
					{Label: "Last 7 Days", Value: "last7days"},
					{Label: "Last 30 Days", Value: "last30days"},
					{Label: "Today", Value: "today"},
					{Label: "Yesterday", Value: "yesterday"},
					{Label: "Last Complete Calendar Week", Value: "lastCalendarWeek"},
					{Label: "Last Complete Calendar Month", Value: "lastCalendarMonth"},
					{Label: "Custom", Value: "custom"},
				},
			},
			{Key: "startDate", Label: "Start", Kind: node.PropertyDateTime, VisibleWhen: custom,
				Description: "The first day of the report. Empty is eight days ago."},
			{Key: "endDate", Label: "End", Kind: node.PropertyDateTime, VisibleWhen: custom,
				Description: "The last day of the report, included. Empty is yesterday."},
			{
				Key: "metricsGA4", Label: "Metrics", Kind: node.PropertyFixedCollection,
				Default:     map[string]any{"metricValues": []any{map[string]any{"listName": "totalUsers"}}},
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add Metric"},
				Description: "What the report counts. Google takes up to 10 metrics.",
				Groups: []node.PropertyGroup{{Key: "metricValues", Label: "Metric", Fields: append(analyticsFieldPicker(true),
					node.PropertyDefinition{Key: "expression", Label: "Expression", Kind: node.PropertyString,
						Description: "The derived metric's formula over other metrics, such as eventCount/totalUsers.",
						VisibleWhen: []node.VisibilityCondition{{Key: "listName", Equals: "custom"}}},
					node.PropertyDefinition{Key: "invisible", Label: "Leave Out of the Report", Kind: node.PropertyBoolean, Default: false,
						Description: "Use the metric in a filter, an order or another expression without a column of its own.",
						VisibleWhen: []node.VisibilityCondition{{Key: "listName", Equals: "custom"}}},
				)}},
			},
			{
				Key: "dimensionsGA4", Label: "Dimensions to Split By", Kind: node.PropertyFixedCollection,
				Default:     map[string]any{"dimensionValues": []any{map[string]any{"listName": "date"}}},
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add Dimension"},
				Description: "What the rows are split by. Google takes up to 9 dimensions.",
				Groups:      []node.PropertyGroup{{Key: "dimensionValues", Label: "Dimension", Fields: analyticsFieldPicker(false)}},
			},
			{Key: "returnAll", Label: "Return All", Kind: node.PropertyBoolean, Default: false,
				Description: "Read every row of the report, a page at a time."},
			{Key: "limit", Label: "Limit", Kind: node.PropertyNumber, Default: analyticsDefaultLimit,
				TypeOptions: &node.TypeOptions{MinValue: numberBound(1)},
				VisibleWhen: []node.VisibilityCondition{{Key: "returnAll", Equals: false}}},
			{Key: "simple", Label: "Simplify Output", Kind: node.PropertyBoolean, Default: true,
				Description: "One item per row, keyed by dimension and metric name. Off returns Google's whole answer as one item."},
			{
				Key: "additionalFields", Label: "Additional Fields", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{
					{Key: "currencyCode", Label: "Currency Code", Kind: node.PropertyString,
						Description: "An ISO 4217 code for money metrics. Empty uses the property's own currency."},
					analyticsFilterField("dimensionFiltersUI", "Dimensions Filters", false),
					{Key: "metricAggregations", Label: "Metric Aggregation", Kind: node.PropertyMultiOptions,
						Description: "Totals, minimums or maximums over all rows, returned beside the rows (seen with Simplify Output off).",
						Options: []node.PropertyOption{
							{Label: "Maximum", Value: "MAXIMUM"}, {Label: "Minimum", Value: "MINIMUM"}, {Label: "Total", Value: "TOTAL"},
						}},
					analyticsFilterField("metricsFiltersUI", "Metrics Filters", true),
					{Key: "keepEmptyRows", Label: "Keep Empty Rows", Kind: node.PropertyBoolean, Default: false,
						Description: "Return rows whose metrics are all zero, which Google leaves out by default."},
					{
						Key: "orderByUI", Label: "Order By", Kind: node.PropertyFixedCollection,
						TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add Order"},
						Groups: []node.PropertyGroup{
							{Key: "metricOrderBy", Label: "By Metric", Fields: []node.PropertyDefinition{
								{Key: "desc", Label: "Descending", Kind: node.PropertyBoolean, Default: false},
								{Key: "metricName", Label: "Metric Name", Kind: node.PropertyString, Description: "The metric's API name, such as totalUsers."},
							}},
							{Key: "dimmensionOrderBy", Label: "By Dimension", Fields: []node.PropertyDefinition{
								{Key: "desc", Label: "Descending", Kind: node.PropertyBoolean, Default: false},
								{Key: "dimensionName", Label: "Dimension Name", Kind: node.PropertyString, Description: "The dimension's API name, such as date."},
								{Key: "orderType", Label: "Order Type", Kind: node.PropertyOptions, Default: "ORDER_TYPE_UNSPECIFIED",
									Options: []node.PropertyOption{
										{Label: "Alphanumeric", Value: "ALPHANUMERIC"},
										{Label: "Alphanumeric, Ignoring Case", Value: "CASE_INSENSITIVE_ALPHANUMERIC"},
										{Label: "Numeric", Value: "NUMERIC"},
										{Label: "Unspecified", Value: "ORDER_TYPE_UNSPECIFIED"},
									}},
							}},
						},
					},
					{Key: "returnPropertyQuota", Label: "Return Property Quota", Kind: node.PropertyBoolean, Default: false,
						Description: "Include how much of the property's API quota is left (seen with Simplify Output off)."},
				},
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     GoogleAnalyticsExecutorID,
		Validate:       validateGoogleAnalytics,
	}
}

func validateGoogleAnalytics(n workflow.Node) error {
	if chatSelectionIsLiteral(n.Parameters, "resource", "operation", "propertyType") {
		resource := strings.TrimSpace(textValue(n.Parameters["resource"], "report"))
		operation := strings.TrimSpace(textValue(n.Parameters["operation"], "get"))
		propertyType := strings.TrimSpace(textValue(n.Parameters["propertyType"], "ga4"))
		if !GoogleAnalyticsSupports(resource, operation, propertyType) {
			return analyticsUnsupported(resource, operation, propertyType)
		}
	}
	if chatSelectionIsLiteral(n.Parameters, "dateRange") {
		if period := strings.TrimSpace(textValue(n.Parameters["dateRange"], "last7days")); !AnalyticsDateRanges[period] {
			return fmt.Errorf("the Google Analytics node has no date range %q; for your own dates choose custom", period)
		}
	}
	return nil
}

func analyticsUnsupported(resource, operation, propertyType string) error {
	if resource == "report" && propertyType == "universal" {
		return fmt.Errorf("the Google Analytics node does not read Universal Analytics reports, which Google stopped serving in 2024; choose a Google Analytics 4 property")
	}
	return fmt.Errorf("the Google Analytics node does not implement %s: %s (%s); it reads Google Analytics 4 reports", resource, operation, propertyType)
}

// GoogleAnalyticsExecutor runs the Google Analytics node.
type GoogleAnalyticsExecutor struct {
	google *GoogleClient
}

// NewGoogleAnalyticsExecutor builds the node over the egress policy.
func NewGoogleAnalyticsExecutor(policy safehttp.Policy) *GoogleAnalyticsExecutor {
	return &GoogleAnalyticsExecutor{google: NewGoogleClient(policy)}
}

func (executor *GoogleAnalyticsExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	return workspaceItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		run := &analyticsRun{executor: executor, ctx: ctx, request: request, ir: resolved}
		produced, err := run.execute()
		if err != nil {
			return nil, err
		}
		for index := range produced {
			produced[index].Paired = item.Paired
		}
		return produced, nil
	})
}

// analyticsRun is one item's report.
type analyticsRun struct {
	executor *GoogleAnalyticsExecutor
	ctx      context.Context
	request  engine.Request
	ir       workflow.IRNode
}

func (run *analyticsRun) errorf(format string, args ...any) error {
	return fmt.Errorf("node %q: %s", run.ir.Name, fmt.Sprintf(format, args...))
}

func (run *analyticsRun) execute() ([]workflow.Item, error) {
	resource, operation := chatOperation(run.ir, "report", "get")
	propertyType := strings.TrimSpace(textValue(run.ir.Parameters["propertyType"], "ga4"))
	if !GoogleAnalyticsSupports(resource, operation, propertyType) {
		return nil, run.errorf("%v", analyticsUnsupported(resource, operation, propertyType))
	}
	propertyID, err := analyticsPropertyID(run.ir.Parameters["propertyId"])
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	body, err := run.reportBody()
	if err != nil {
		return nil, err
	}
	endpoint := analyticsAPIRoot + "/properties/" + url.PathEscape(propertyID) + ":runReport"

	var answer map[string]any
	if boolParameter(run.ir.Parameters["returnAll"], false) {
		answer, err = run.allRows(endpoint, body)
	} else {
		limit := intOr(run.ir.Parameters["limit"], analyticsDefaultLimit)
		if limit < 1 {
			return nil, run.errorf("the limit is %d; it must be at least 1, or turn Return All on", limit)
		}
		body["limit"] = limit
		err = run.call(endpoint, body, &answer)
	}
	if err != nil {
		return nil, err
	}
	if answer == nil {
		answer = map[string]any{}
	}
	if !boolParameter(run.ir.Parameters["simple"], true) {
		return []workflow.Item{{JSON: answer}}, nil
	}
	return analyticsRows(answer), nil
}

func (run *analyticsRun) call(endpoint string, body map[string]any, dest any) error {
	return googleAnalyticsAPI.call(run.ctx, run.executor.google, run.request, run.ir, "properties.runReport", http.MethodPost, endpoint, nil, body, dest)
}

// allRows is Return All: pages of analyticsPageSize rows from offset 0 until
// the rows read reach the rowCount Google reports. The answer is the last
// page's, holding every row.
func (run *analyticsRun) allRows(endpoint string, body map[string]any) (map[string]any, error) {
	rows := make([]any, 0)
	var last map[string]any
	for page := 0; ; page++ {
		if page >= analyticsMaxPages {
			return nil, run.errorf("the report ran past %d pages of %d rows; narrow the date range or the dimensions, or turn Return All off", analyticsMaxPages, analyticsPageSize)
		}
		pageBody := maps.Clone(body)
		pageBody["limit"] = analyticsPageSize
		pageBody["offset"] = len(rows)
		var answer map[string]any
		if err := run.call(endpoint, pageBody, &answer); err != nil {
			return nil, err
		}
		if answer == nil {
			answer = map[string]any{}
		}
		pageRows, _ := answer["rows"].([]any)
		rows = append(rows, pageRows...)
		last = answer
		total := intOr(answer["rowCount"], 0)
		if len(rows) >= total {
			break
		}
		if len(pageRows) == 0 {
			// Google said more rows exist and sent none from this offset:
			// asking again would get the same empty page forever.
			return nil, run.errorf("Google Analytics reported %d rows but sent none from row %d, so the report would never finish", total, len(rows))
		}
	}
	if len(rows) > 0 {
		last["rows"] = rows
	}
	return last, nil
}

// analyticsRows flattens a report: one item per row, each dimension and
// metric under its own name, its value as Google gives it (text).
func analyticsRows(answer map[string]any) []workflow.Item {
	rows, _ := answer["rows"].([]any)
	dimensions := analyticsHeaderNames(answer["dimensionHeaders"])
	metrics := analyticsHeaderNames(answer["metricHeaders"])
	items := make([]workflow.Item, 0, len(rows))
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row == nil {
			continue
		}
		flat := map[string]any{}
		for _, side := range []struct {
			names  []string
			values any
		}{{dimensions, row["dimensionValues"]}, {metrics, row["metricValues"]}} {
			values, _ := side.values.([]any)
			for index, name := range side.names {
				if index >= len(values) {
					break
				}
				if cell, ok := values[index].(map[string]any); ok {
					// Google leaves out a value that is "", so a missing one is "".
					flat[name] = textValue(cell["value"], "")
				}
			}
		}
		items = append(items, workflow.Item{JSON: flat})
	}
	return items
}

func analyticsHeaderNames(raw any) []string {
	headers, _ := raw.([]any)
	names := make([]string, 0, len(headers))
	for _, header := range headers {
		entry, _ := header.(map[string]any)
		names = append(names, textValue(entry["name"], ""))
	}
	return names
}

var analyticsPropertyInURL = regexp.MustCompile(`analytics\.google\.com/analytics.*/p([0-9]+)(?:[/?#]|$)`)

// analyticsPropertyID reads the property: a numeric ID, properties/ID, or
// (in n8n's By URL mode) an Analytics address with /p<ID>/ in it.
func analyticsPropertyID(raw any) (string, error) {
	value := locatorValue(raw)
	mode := ""
	if locator, ok := raw.(map[string]any); ok {
		mode = strings.TrimSpace(textValue(locator["mode"], ""))
	}
	if value == "" {
		return "", fmt.Errorf("the property is required: its numeric GA4 property ID")
	}
	if mode == "url" || strings.Contains(value, "analytics.google.com") {
		match := analyticsPropertyInURL.FindStringSubmatch(value)
		if match == nil {
			return "", fmt.Errorf("%q is not a Google Analytics address that names a property (…/p123456/…)", value)
		}
		return match[1], nil
	}
	value = strings.TrimPrefix(value, "properties/")
	if _, err := strconv.ParseUint(value, 10, 64); err != nil {
		return "", fmt.Errorf("%q is not a GA4 property ID, which is a number such as 123456789", value)
	}
	return value, nil
}

// reportBody is the runReport request without its paging.
func (run *analyticsRun) reportBody() (map[string]any, error) {
	parameters := run.ir.Parameters
	dateRange, err := run.dateRange()
	if err != nil {
		return nil, err
	}
	body := map[string]any{"dateRanges": []any{dateRange}}

	metrics, err := analyticsMetrics(parameters)
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	if len(metrics) > 0 {
		body["metrics"] = metrics
	}
	dimensions, err := analyticsDimensions(parameters)
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	if len(dimensions) > 0 {
		body["dimensions"] = dimensions
	}

	fields := mapValue(parameters["additionalFields"])
	if currency := strings.TrimSpace(textValue(fields["currencyCode"], "")); currency != "" {
		body["currencyCode"] = currency
	}
	for _, filter := range []struct {
		key, field string
		metric     bool
	}{{"dimensionFiltersUI", "dimensionFilter", false}, {"metricsFiltersUI", "metricFilter", true}} {
		expression, err := analyticsFilter(fields[filter.key], filter.metric)
		if err != nil {
			return nil, run.errorf("%s: %v", filter.key, err)
		}
		if expression != nil {
			body[filter.field] = expression
		}
	}
	aggregations, err := analyticsAggregations(fields["metricAggregations"])
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	if len(aggregations) > 0 {
		body["metricAggregations"] = aggregations
	}
	if boolParameter(fields["keepEmptyRows"], false) {
		body["keepEmptyRows"] = true
	}
	orderBys, err := analyticsOrderBys(fields["orderByUI"])
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	if len(orderBys) > 0 {
		body["orderBys"] = orderBys
	}
	if boolParameter(fields["returnPropertyQuota"], false) {
		body["returnPropertyQuota"] = true
	}
	return body, nil
}

// dateRange turns the Date Range preset into the first and last day of the
// report, counted in the workflow's time zone.
func (run *analyticsRun) dateRange() (map[string]any, error) {
	location, _, err := workflowLocation("", run.request.Workflow.Timezone)
	if err != nil {
		return nil, run.errorf("%v", err)
	}
	now := time.Now()
	if run.request.Now != nil {
		now = run.request.Now()
	}
	now = now.In(location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	day := func(t time.Time) string { return t.Format(time.DateOnly) }
	span := func(start, end time.Time) map[string]any {
		return map[string]any{"startDate": day(start), "endDate": day(end)}
	}
	switch period := strings.TrimSpace(textValue(run.ir.Parameters["dateRange"], "last7days")); period {
	case "today":
		return span(today, today), nil
	case "yesterday":
		yesterday := today.AddDate(0, 0, -1)
		return span(yesterday, yesterday), nil
	case "last7days":
		return span(today.AddDate(0, 0, -7), today), nil
	case "last30days":
		return span(today.AddDate(0, 0, -30), today), nil
	case "lastCalendarWeek":
		// Weeks start on Monday.
		sinceMonday := (int(today.Weekday()) + 6) % 7
		monday := today.AddDate(0, 0, -sinceMonday-7)
		return span(monday, monday.AddDate(0, 0, 6)), nil
	case "lastCalendarMonth":
		firstOfThisMonth := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, location)
		return span(firstOfThisMonth.AddDate(0, -1, 0), firstOfThisMonth.AddDate(0, 0, -1)), nil
	case "custom":
		start, present, err := parseGoogleTime(run.ir.Parameters["startDate"], location)
		if err != nil {
			return nil, run.errorf("startDate: %v", err)
		}
		if !present {
			start = today.AddDate(0, 0, -8)
		}
		end, present, err := parseGoogleTime(run.ir.Parameters["endDate"], location)
		if err != nil {
			return nil, run.errorf("endDate: %v", err)
		}
		if !present {
			end = today.AddDate(0, 0, -1)
		}
		if start.After(end) {
			return nil, run.errorf("the start %s is after the end %s", start.In(location).Format(time.RFC3339), end.In(location).Format(time.RFC3339))
		}
		return span(start.In(location), end.In(location)), nil
	default:
		return nil, run.errorf("there is no date range %q; choose custom to give your own start and end", period)
	}
}

// analyticsRowsOf reads a fixed collection's rows under its one group key. An
// absent collection is nil, so the caller can apply n8n's default.
func analyticsRowsOf(raw any, group string) ([]map[string]any, bool) {
	if raw == nil {
		return nil, false
	}
	collection := mapValue(raw)
	rows := make([]map[string]any, 0)
	switch typed := collection[group].(type) {
	case []any:
		for _, entry := range typed {
			if row, ok := entry.(map[string]any); ok {
				rows = append(rows, row)
			}
		}
	case map[string]any:
		rows = append(rows, typed)
	}
	return rows, true
}

// analyticsFieldName is the API name a picker row chooses: the list's value,
// or the typed name for other (and custom).
func analyticsFieldName(row map[string]any, metric bool) string {
	fallback := "date"
	if metric {
		fallback = "totalUsers"
	}
	listName := strings.TrimSpace(textValue(row["listName"], fallback))
	switch {
	case listName == "other":
		return analyticsTypedName(row, fallback)
	case listName == "custom" && metric:
		return analyticsTypedName(row, "custom_metric")
	}
	return listName
}

// analyticsTypedName is a typed name, with n8n's default only when the row
// leaves the field out. A name that is there but blank, or an expression that
// found nothing (which resolves to nil), is "" so the caller refuses it rather
// than reporting on a field nobody asked for.
func analyticsTypedName(row map[string]any, fallback string) string {
	raw, present := row["name"]
	if !present {
		return fallback
	}
	return strings.TrimSpace(textValue(raw, ""))
}

func analyticsMetrics(parameters map[string]any) ([]any, error) {
	rows, present := analyticsRowsOf(parameters["metricsGA4"], "metricValues")
	if !present {
		rows = []map[string]any{{"listName": "totalUsers"}}
	}
	metrics := make([]any, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		name := analyticsFieldName(row, true)
		if name == "" {
			return nil, fmt.Errorf("a metric has no name")
		}
		if seen[name] {
			return nil, fmt.Errorf("the metric %s is listed more than once", name)
		}
		seen[name] = true
		metric := map[string]any{"name": name}
		if strings.TrimSpace(textValue(row["listName"], "")) == "custom" {
			if expression := textValue(row["expression"], ""); expression != "" {
				metric["expression"] = expression
			}
			if boolParameter(row["invisible"], false) {
				metric["invisible"] = true
			}
		}
		metrics = append(metrics, metric)
	}
	return metrics, nil
}

func analyticsDimensions(parameters map[string]any) ([]any, error) {
	rows, present := analyticsRowsOf(parameters["dimensionsGA4"], "dimensionValues")
	if !present {
		rows = []map[string]any{{"listName": "date"}}
	}
	dimensions := make([]any, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		name := analyticsFieldName(row, false)
		if name == "" {
			return nil, fmt.Errorf("a dimension has no name")
		}
		if seen[name] {
			return nil, fmt.Errorf("the dimension %s is listed more than once", name)
		}
		seen[name] = true
		dimensions = append(dimensions, map[string]any{"name": name})
	}
	return dimensions, nil
}

// analyticsFilter builds a dimensionFilter or metricFilter: an andGroup or
// orGroup of one filter per condition. No conditions is no filter.
func analyticsFilter(raw any, metric bool) (map[string]any, error) {
	if raw == nil {
		return nil, nil
	}
	groups, _ := analyticsRowsOf(raw, "filterExpressions")
	if len(groups) == 0 {
		return nil, nil
	}
	if len(groups) > 1 {
		return nil, fmt.Errorf("only one filter group can be given")
	}
	group := groups[0]
	kind := strings.TrimSpace(textValue(group["filterExpressionType"], "andGroup"))
	if kind != "andGroup" && kind != "orGroup" {
		return nil, fmt.Errorf("%q is not andGroup (every condition) or orGroup (any condition)", kind)
	}
	allowed := []string{"stringFilter", "inListFilter", "numericFilter"}
	if metric {
		allowed = []string{"betweenFilter", "numericFilter"}
	}
	conditions := mapValue(group["expression"])
	expressions := make([]any, 0)
	for _, filterType := range allowed {
		rows, _ := analyticsRowsOf(conditions, filterType)
		for _, row := range rows {
			filter, err := analyticsCondition(filterType, row)
			if err != nil {
				return nil, err
			}
			fieldName := analyticsFieldName(row, metric)
			if fieldName == "" {
				return nil, fmt.Errorf("a %s has no field name", filterType)
			}
			expressions = append(expressions, map[string]any{
				"filter": map[string]any{"fieldName": fieldName, filterType: filter},
			})
		}
	}
	for key := range conditions {
		if !containsString(allowed, key) {
			return nil, fmt.Errorf("%s is not a condition this filter takes; it takes %s", key, strings.Join(allowed, ", "))
		}
	}
	if len(expressions) == 0 {
		return nil, nil
	}
	return map[string]any{kind: map[string]any{"expressions": expressions}}, nil
}

// analyticsCondition is one condition's own part of a Filter.
func analyticsCondition(filterType string, row map[string]any) (map[string]any, error) {
	switch filterType {
	case "stringFilter":
		return map[string]any{
			"value":         textValue(row["value"], ""),
			"caseSensitive": boolParameter(row["caseSensitive"], true),
			"matchType":     strings.TrimSpace(textValue(row["matchType"], "EXACT")),
		}, nil
	case "inListFilter":
		values := make([]any, 0)
		listed := []string{}
		if array, isArray := row["values"].([]any); isArray {
			for _, entry := range array {
				listed = append(listed, textValue(entry, ""))
			}
		} else {
			listed = strings.Split(textValue(row["values"], ""), ",")
		}
		for _, value := range listed {
			if value = strings.TrimSpace(value); value != "" {
				values = append(values, value)
			}
		}
		if len(values) == 0 {
			return nil, fmt.Errorf("an in-list filter needs at least one value")
		}
		return map[string]any{"values": values, "caseSensitive": boolParameter(row["caseSensitive"], true)}, nil
	case "numericFilter":
		valueType, err := analyticsValueType(row)
		if err != nil {
			return nil, err
		}
		value, err := analyticsNumber(row["value"], valueType, "value")
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"operation": strings.TrimSpace(textValue(row["operation"], "EQUAL")),
			"value":     map[string]any{valueType: value},
		}, nil
	default: // betweenFilter
		valueType, err := analyticsValueType(row)
		if err != nil {
			return nil, err
		}
		from, err := analyticsNumber(row["fromValue"], valueType, "from value")
		if err != nil {
			return nil, err
		}
		to, err := analyticsNumber(row["toValue"], valueType, "to value")
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"fromValue": map[string]any{valueType: from},
			"toValue":   map[string]any{valueType: to},
		}, nil
	}
}

func analyticsValueType(row map[string]any) (string, error) {
	valueType := strings.TrimSpace(textValue(row["valueType"], "doubleValue"))
	if valueType != "doubleValue" && valueType != "int64Value" {
		return "", fmt.Errorf("value type %q is not doubleValue or int64Value", valueType)
	}
	return valueType, nil
}

// analyticsNumber reads a filter's number for its value type: a whole
// number for int64Value, sent as text as the API's JSON form of int64 is, and
// any number for doubleValue. A blank or unreadable value is refused here,
// where Google would answer only that the value is invalid.
func analyticsNumber(raw any, valueType, field string) (any, error) {
	text := strings.TrimSpace(textValue(raw, ""))
	if text == "" {
		return nil, fmt.Errorf("a numeric filter's %s is empty", field)
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil, fmt.Errorf("a numeric filter's %s %q is not a number", field, text)
	}
	if valueType == "int64Value" {
		if number != math.Trunc(number) || math.Abs(number) > 1<<53 {
			return nil, fmt.Errorf("a numeric filter's %s %q is not a whole number, which an integer comparison needs", field, text)
		}
		return strconv.FormatInt(int64(number), 10), nil
	}
	return number, nil
}

var analyticsAggregationNames = map[string]bool{"TOTAL": true, "MAXIMUM": true, "MINIMUM": true}

func analyticsAggregations(raw any) ([]any, error) {
	var names []string
	switch typed := raw.(type) {
	case nil:
		return nil, nil
	case []any:
		for _, entry := range typed {
			names = append(names, textValue(entry, ""))
		}
	default:
		names = strings.Split(textValue(raw, ""), ",")
	}
	aggregations := make([]any, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !analyticsAggregationNames[name] {
			return nil, fmt.Errorf("metric aggregation %q is not TOTAL, MAXIMUM or MINIMUM", name)
		}
		aggregations = append(aggregations, name)
	}
	return aggregations, nil
}

// analyticsOrderBys lists the metric orders first, then the dimension orders,
// each as the author put them.
func analyticsOrderBys(raw any) ([]any, error) {
	orderBys := make([]any, 0)
	metricRows, _ := analyticsRowsOf(raw, "metricOrderBy")
	for _, row := range metricRows {
		name := strings.TrimSpace(textValue(row["metricName"], ""))
		if name == "" {
			return nil, fmt.Errorf("an order by metric has no metric name")
		}
		orderBys = append(orderBys, map[string]any{
			"desc": boolParameter(row["desc"], false), "metric": map[string]any{"metricName": name},
		})
	}
	dimensionRows, _ := analyticsRowsOf(raw, "dimmensionOrderBy")
	for _, row := range dimensionRows {
		name := strings.TrimSpace(textValue(row["dimensionName"], ""))
		if name == "" {
			return nil, fmt.Errorf("an order by dimension has no dimension name")
		}
		orderBys = append(orderBys, map[string]any{
			"desc": boolParameter(row["desc"], false),
			"dimension": map[string]any{
				"dimensionName": name,
				"orderType":     strings.TrimSpace(textValue(row["orderType"], "ORDER_TYPE_UNSPECIFIED")),
			},
		})
	}
	return orderBys, nil
}
