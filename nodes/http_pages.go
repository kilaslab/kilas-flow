package nodes

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// This file has the two settings of the HTTP Request step that make it send more or
// slower than one request for each item: pages and batches.

// How the step gets the next page.
const (
	HTTPPagesOff         = "off"
	HTTPPagesByParameter = "parameter"
	HTTPPagesByNextURL   = "nextUrl"
)

// When there is no next page.
const (
	HTTPPagesDoneEmpty      = "empty"
	HTTPPagesDoneCodes      = "statusCodes"
	HTTPPagesDoneExpression = "expression"
)

// Where a parameter of each page goes, and the group its rows are in.
const (
	HTTPPageQuery          = "query"
	HTTPPageHeader         = "header"
	HTTPPageBody           = "body"
	HTTPPageParameterGroup = "parameters"
)

const (
	// HTTPMaxPages is the most pages one item gets, whatever the step says.
	HTTPMaxPages = 1000
	// HTTPDefaultPages is the most a step gets that says nothing.
	HTTPDefaultPages = 100
	// httpSameAnswers is how often the same answer may come in a row. A service
	// that does not know the parameter of a page gives the first one for ever.
	httpSameAnswers = 5
	// httpBatchInterval is the pause between two batches unless the step says
	// otherwise, in milliseconds.
	httpBatchInterval = 1000
)

// httpPageKeys are the settings that are worked out between two pages, since they may
// read the last answer.
var httpPageKeys = []string{
	"pageParameters", "nextPageUrl", "pagesDoneWhen", "pagesDoneStatusCodes", "pagesDoneExpression", "maxPages", "pageIntervalMs",
}

// ReadsPages reports whether a setting of a node is worked out for each page, and so may
// read $response, $request and $pageCount.
func ReadsPages(nodeType, key string) bool {
	return (nodeType == "kilasflow.httpRequest" || nodeType == HTTPToolNodeType) && slices.Contains(httpPageKeys, key)
}

// httpPageProperties are the settings for more than one page.
func httpPageProperties() []node.PropertyDefinition {
	when := func(key string, value any) []node.VisibilityCondition {
		return []node.VisibilityCondition{{Key: key, Equals: value}}
	}
	paged := node.Visibility{Show: []node.Condition{{Key: "pagination", Values: []any{HTTPPagesByParameter, HTTPPagesByNextURL}}}}
	done := func(value string) node.Visibility {
		return node.Visibility{Show: append(slices.Clone(paged.Show), node.Condition{Key: "pagesDoneWhen", Values: []any{value}})}
	}
	least := 0.0
	return []node.PropertyDefinition{
		{
			Key: "pagination", Label: "More pages", Kind: node.PropertyOptions, Default: HTTPPagesOff,
			Options: []node.PropertyOption{
				{Label: "Off: one request", Value: HTTPPagesOff},
				{Label: "Change a parameter in each request", Value: HTTPPagesByParameter},
				{Label: "The answer has the address of the next page", Value: HTTPPagesByNextURL},
			},
			Description: "For a service that gives a long list in pages. The step asks for one page after the other and puts out the items of all of them. " +
				"The fields below can read the last answer with $response.body, $response.headers and $response.statusCode, the last request with $request, " +
				"and how many pages have come with $pageCount.",
		},
		{
			Key: "pageParameters", Label: "Parameters of each page", Kind: node.PropertyFixedCollection, Required: true,
			TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add parameter"},
			Description: "What changes from page to page. $pageCount is 0 in the first request, so an expression with $pageCount + 1 asks for page 1 first. " +
				"A value that comes to nothing is left out, as $response.body.next_cursor is in the first request.",
			VisibleWhen: when("pagination", HTTPPagesByParameter),
			Groups: []node.PropertyGroup{{
				Key: HTTPPageParameterGroup, Label: "Parameter",
				Fields: []node.PropertyDefinition{
					{
						Key: "type", Label: "Goes in", Kind: node.PropertyOptions, Default: HTTPPageQuery,
						Options: []node.PropertyOption{
							{Label: "Query", Value: HTTPPageQuery}, {Label: "Header", Value: HTTPPageHeader}, {Label: "Body", Value: HTTPPageBody},
						},
					},
					{Key: "name", Label: "Name", Kind: node.PropertyString, Required: true},
					{Key: "value", Label: "Value", Kind: node.PropertyString},
				},
			}},
		},
		{
			Key: "nextPageUrl", Label: "Address of the next page", Kind: node.PropertyString, Required: true,
			Description: "An expression that reads the address from the last answer, such as $response.body.next. The step ends when it comes to nothing. " +
				"An address without a host belongs to the last one. Query parameters of this step that the address does not have are added to it.",
			VisibleWhen: when("pagination", HTTPPagesByNextURL),
		},
		{
			Key: "pagesDoneWhen", Label: "Last page", Kind: node.PropertyOptions, Default: HTTPPagesDoneEmpty,
			Options: []node.PropertyOption{
				{Label: "When the answer is empty", Value: HTTPPagesDoneEmpty},
				{Label: "When the answer has one of these status codes", Value: HTTPPagesDoneCodes},
				{Label: "When an expression is true", Value: HTTPPagesDoneExpression},
			},
			Description: "Empty is an answer without a body, or with an empty list or object. " +
				"For an answer that is never empty, such as one with an empty list inside it, use an expression. " +
				"An empty answer and one with such a status code give no items. The one for which the expression is true does.",
			DisplayOptions: paged,
		},
		{
			Key: "pagesDoneStatusCodes", Label: "Status codes of the last page", Kind: node.PropertyString, Required: true,
			Description:    "One or more, with a comma between them, such as 404,410. They do not fail the step.",
			DisplayOptions: done(HTTPPagesDoneCodes),
		},
		{
			Key: "pagesDoneExpression", Label: "Done when this is true", Kind: node.PropertyString, Required: true,
			Description:    "An expression that is worked out after each page, such as !$response.body.has_more or $response.body.items.length === 0.",
			DisplayOptions: done(HTTPPagesDoneExpression),
		},
		{
			Key: "maxPages", Label: "Maximum pages", Kind: node.PropertyNumber, Default: HTTPDefaultPages, TypeOptions: &node.TypeOptions{MinValue: &least},
			Description: "The step stops after this many pages for each item, also when there are more. With 0 it gets all of them, and fails if there are more than " +
				strconv.Itoa(HTTPMaxPages) + ".",
			DisplayOptions: paged,
		},
		{
			Key: "pageIntervalMs", Label: "Pause between pages (ms)", Kind: node.PropertyNumber, Default: 0, TypeOptions: &node.TypeOptions{MinValue: &least},
			Description:    "For a service that limits how fast it is called.",
			DisplayOptions: paged,
		},
	}
}

// httpBatchProperties are the settings for a pause after every few items. An agent's
// tool has one item for each call, and so none of them.
func httpBatchProperties() []node.PropertyDefinition {
	least := 0.0
	return []node.PropertyDefinition{
		{
			Key: "batchSize", Label: "Items per batch", Kind: node.PropertyNumber, Default: 0, TypeOptions: &node.TypeOptions{MinValue: &least},
			Description: "How many items are sent before the step pauses, for a service that limits how fast it is called. With 0 it does not pause.",
		},
		{
			Key: "batchIntervalMs", Label: "Pause between batches (ms)", Kind: node.PropertyNumber, Default: httpBatchInterval,
			TypeOptions:    &node.TypeOptions{MinValue: &least},
			DisplayOptions: node.Visibility{Show: []node.Condition{{Key: "batchSize", Operator: property.OperatorGreater, Values: []any{0}}}},
		},
	}
}

// ValidateHTTPPages checks the settings for more than one page that would fail each run.
func ValidateHTTPPages(parameters map[string]any) error {
	mode := textValue(parameters["pagination"], HTTPPagesOff)
	if expression.IsExpression(parameters["pagination"]) || mode == HTTPPagesOff {
		return nil
	}
	switch mode {
	case HTTPPagesByParameter:
		rows, err := httpPageRows(parameters["pageParameters"])
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errors.New("pageParameters is required: name what changes from page to page")
		}
		for _, row := range rows {
			if row["type"] == HTTPPageBody && switchedOn(parameters["sendBody"], false) {
				if kind := textValue(parameters["bodyType"], "json"); kind == "raw" || kind == HTTPBodyBinary {
					return noPageInBody(kind)
				}
			}
		}
	case HTTPPagesByNextURL:
		if err := readsTheAnswer(parameters, "nextPageUrl", "{{ $response.body.next }}"); err != nil {
			return err
		}
	default:
		return fmt.Errorf("pagination %q is not supported; use %s, %s or %s", mode, HTTPPagesOff, HTTPPagesByParameter, HTTPPagesByNextURL)
	}
	switch done := textValue(parameters["pagesDoneWhen"], HTTPPagesDoneEmpty); done {
	case HTTPPagesDoneEmpty:
	case HTTPPagesDoneCodes:
		if expression.IsExpression(parameters["pagesDoneStatusCodes"]) {
			return nil
		}
		_, err := httpStatusCodes(parameters["pagesDoneStatusCodes"])
		return err
	case HTTPPagesDoneExpression:
		return readsTheAnswer(parameters, "pagesDoneExpression", "{{ !$response.body.has_more }}")
	default:
		if !expression.IsExpression(parameters["pagesDoneWhen"]) {
			return noSuchEnd(done)
		}
	}
	return nil
}

func noSuchEnd(done string) error {
	return fmt.Errorf("pagesDoneWhen %q is not supported; use %s, %s or %s", done, HTTPPagesDoneEmpty, HTTPPagesDoneCodes, HTTPPagesDoneExpression)
}

// readsTheAnswer refuses a fixed text for what has to change with each answer.
func readsTheAnswer(parameters map[string]any, key, such string) error {
	if expression.IsExpression(parameters[key]) {
		return nil
	}
	if textValue(parameters[key], "") == "" {
		return fmt.Errorf("%s is required", key)
	}
	return fmt.Errorf("%s has to be an expression that reads the last answer, such as %s", key, such)
}

func noPageInBody(kind string) error {
	return fmt.Errorf("a parameter of each page cannot go into a body of the type %s: send it in the query or a header, or choose a JSON or form body", kind)
}

// httpPageRows are the rows of pageParameters. One that is empty is none.
func httpPageRows(value any) ([]map[string]any, error) {
	collection, isCollection := value.(map[string]any)
	if value != nil && (!isCollection || expression.IsExpression(value)) {
		return nil, fmt.Errorf("pageParameters must be rows with a type, a name and a value")
	}
	entries, _ := collection[HTTPPageParameterGroup].([]any)
	rows := make([]map[string]any, 0, len(entries))
	for index, entry := range entries {
		row, isRow := entry.(map[string]any)
		if !isRow {
			return nil, fmt.Errorf("parameter %d of each page must have a type, a name and a value", index+1)
		}
		name, isText := row["name"].(string)
		if !isText && row["name"] != nil {
			return nil, fmt.Errorf("the name of parameter %d of each page must be fixed text", index+1)
		}
		if name = strings.TrimSpace(name); name == "" {
			if row["value"] == nil || row["value"] == "" {
				continue
			}
			return nil, fmt.Errorf("parameter %d of each page has no name", index+1)
		}
		where := textValue(row["type"], HTTPPageQuery)
		if where != HTTPPageQuery && where != HTTPPageHeader && where != HTTPPageBody {
			return nil, fmt.Errorf("the parameter %s of each page goes in %q; use %s, %s or %s", name, where, HTTPPageQuery, HTTPPageHeader, HTTPPageBody)
		}
		rows = append(rows, map[string]any{"type": where, "name": name, "value": row["value"]})
	}
	return rows, nil
}

// httpStatusCodes reads "404, 410".
func httpStatusCodes(value any) ([]int, error) {
	var codes []int
	for _, text := range strings.Split(textValue(value, ""), ",") {
		if text = strings.TrimSpace(text); text == "" {
			continue
		}
		code, err := strconv.Atoi(text)
		if err != nil || code < 100 || code > 599 {
			return nil, fmt.Errorf("pagesDoneStatusCodes must be status codes with a comma between them, such as 404,410, and %q is none", text)
		}
		codes = append(codes, code)
	}
	if len(codes) == 0 {
		return nil, errors.New("pagesDoneStatusCodes is required")
	}
	return codes, nil
}

// apartFromPages parts the settings that are worked out between two pages from those
// that are worked out before the first request.
func apartFromPages(authored map[string]any) (before, between map[string]any) {
	if !slices.ContainsFunc(httpPageKeys, func(key string) bool { _, set := authored[key]; return set }) {
		return authored, nil
	}
	before, between = maps.Clone(authored), map[string]any{}
	for _, key := range httpPageKeys {
		if value, set := before[key]; set {
			between[key] = value
			delete(before, key)
		}
	}
	return before, between
}

// pauseBetweenBatches waits before the first item of each batch but the first. position
// counts from the first item of the step, which the engine may hand over one at a time.
func pauseBetweenBatches(ctx context.Context, authored, resolved map[string]any, position int) error {
	if authored["batchSize"] == nil {
		return nil
	}
	size, err := countParameter(authored, resolved, "batchSize", "Items per batch", 0, 0)
	if err != nil || size == 0 || position == 0 || position%size != 0 {
		return err
	}
	wait, err := countParameter(authored, resolved, "batchIntervalMs", "Pause between batches (ms)", 0, httpBatchInterval)
	if err != nil {
		return err
	}
	return awaiting.Pause(ctx, time.Duration(wait)*time.Millisecond)
}

// httpAnswer is what one request came to.
type httpAnswer struct {
	items  []workflow.Item
	status int
	// What follows is for a step with more than one page. from is the address that
	// answered, response what $response reads, and sum tells one answer from another.
	from     *url.URL
	response map[string]any
	sum      [sha256.Size]byte
	// empty is an answer with nothing in it, and done one with a status code that
	// ends the pages.
	empty, done bool
}

// endsPages reports an answer that says there are no more pages. An error or a redirect
// says nothing of the kind, also when it has no body.
func (answer httpAnswer) endsPages(page *httpPage) bool {
	return answer.done || answer.empty && page.endsEmpty && answer.status < http.StatusMultipleChoices
}

// redirects reports an answer that sends the step elsewhere, and was not followed.
func (answer httpAnswer) redirects() bool {
	return answer.status >= http.StatusMultipleChoices && answer.status < http.StatusBadRequest
}

// httpPage is the request for one page.
type httpPage struct {
	// number counts from 1.
	number int
	// next is its address, where the last answer gave one.
	next *url.URL
	// query and headers are its own parameters. Those for the body are in the
	// parameters of the request.
	query, headers map[string]string
	// doneCodes are the status codes that end the pages, and endsEmpty is set where
	// an empty answer does.
	doneCodes []int
	endsEmpty bool
	// first is where the first page came from.
	first *url.URL
	// shown is what $request reads, for a step that reads it.
	wanted bool
	shown  map[string]any
}

// sendPages asks for one page after the other for one item, and answers the items of all
// of them.
func (executor *HTTPExecutor) sendPages(ctx context.Context, ir workflow.IRNode, mode string, resolved, settings map[string]any, scope expression.Context, request engine.Request, item workflow.Item) ([]workflow.Item, error) {
	results, err := executor.pages(ctx, ir, mode, resolved, settings, scope, request, item)
	if err != nil {
		if named := fmt.Sprintf("node %q: ", ir.Name); !strings.HasPrefix(err.Error(), named) {
			err = fmt.Errorf("%s%w", named, err)
		}
		return nil, err
	}
	if len(results) == 0 {
		return nothingFound(ir, item), nil
	}
	return results, nil
}

func (executor *HTTPExecutor) pages(ctx context.Context, ir workflow.IRNode, mode string, resolved, settings map[string]any, scope expression.Context, request engine.Request, item workflow.Item) ([]workflow.Item, error) {
	// An expression may have chosen what the compiler did not see.
	checked := maps.Clone(resolved)
	maps.Copy(checked, settings)
	if err := ValidateHTTPPages(checked); err != nil {
		return nil, err
	}
	rows, err := httpPageRows(settings["pageParameters"])
	if err != nil {
		return nil, err
	}
	state := &expression.Page{Request: map[string]any{"url": resolved["url"]}}
	scope.Page = state
	// read works one setting out, on the last answer.
	read := func(key string) (any, error) {
		value, err := expression.Resolve(map[string]any{key: settings[key]}, scope)
		return value[key], err
	}
	count := func(key, label string, otherwise int) (int, error) {
		value, err := read(key)
		if err != nil {
			return 0, err
		}
		if number, ok := numberIn(value); ok && number > 0 {
			// Half a page is one, and not 0, which means all of them.
			value = math.Ceil(number)
		}
		return countParameter(settings, map[string]any{key: value}, key, label, 0, otherwise)
	}

	// What no answer changes is checked before anything is sent.
	for key, label := range map[string]string{"maxPages": "Maximum pages", "pageIntervalMs": "Pause between pages (ms)"} {
		if readsAny(map[string]any{key: settings[key]}, "$response", "$request", "$pageCount") {
			continue
		}
		if _, err := count(key, label, 0); err != nil {
			return nil, err
		}
	}

	page := httpPage{wanted: readsAny(settings, "$request")}
	var results []workflow.Item
	var last [sha256.Size]byte
	same := 0
	for {
		done, err := read("pagesDoneWhen")
		if err != nil {
			return nil, err
		}
		doneWhen := textValue(done, HTTPPagesDoneEmpty)
		page.endsEmpty, page.doneCodes = doneWhen == HTTPPagesDoneEmpty, nil
		switch doneWhen {
		case HTTPPagesDoneEmpty, HTTPPagesDoneExpression:
		case HTTPPagesDoneCodes:
			codes, err := read("pagesDoneStatusCodes")
			if err != nil {
				return nil, err
			}
			if page.doneCodes, err = httpStatusCodes(codes); err != nil {
				return nil, err
			}
		default:
			return nil, noSuchEnd(doneWhen)
		}
		parameters := resolved
		if mode == HTTPPagesByParameter {
			if parameters, err = page.change(resolved, rows, scope); err != nil {
				return nil, err
			}
		}

		page.number = state.Count + 1
		answer, err := executor.sendOne(ctx, ir, parameters, request, item, &page)
		if err != nil {
			return nil, err
		}
		state.Count++
		if answer.endsPages(&page) {
			return results, nil
		}
		results = append(results, answer.items...)
		if answer.status >= http.StatusMultipleChoices {
			// The step takes an error or a redirect for an answer. It is no page, and
			// has no next.
			if len(answer.items) == 0 {
				// Its body is an empty list. Without an item nobody would see it.
				results = append(results, workflow.Item{JSON: map[string]any{}})
			}
			return results, nil
		}
		state.Response, state.Request = answer.response, page.shown

		if doneWhen == HTTPPagesDoneExpression {
			value, err := read("pagesDoneExpression")
			if err != nil {
				return nil, err
			}
			if isSo(value) {
				return results, nil
			}
		}
		if mode == HTTPPagesByNextURL {
			value, err := read("nextPageUrl")
			if err != nil {
				return nil, err
			}
			if page.next, err = nextAddress(answer.from, value); err != nil || page.next == nil {
				return results, err
			}
		}
		most, err := count("maxPages", "Maximum pages", HTTPDefaultPages)
		if err != nil {
			return nil, err
		}
		if most > 0 && state.Count >= most {
			return results, nil
		}
		if state.Count >= HTTPMaxPages {
			return nil, fmt.Errorf("%d pages came, the most one item gets, and none was the last. Ask the service for larger pages, or set \"Maximum pages\" to stop earlier", HTTPMaxPages)
		}
		if answer.sum != last {
			same = 0
		}
		last = answer.sum
		if same++; same >= httpSameAnswers {
			return nil, fmt.Errorf("the same answer came %d times in a row, so the step stopped. "+
				"Check what changes from page to page, and how the step knows the last page", same)
		}
		wait, err := count("pageIntervalMs", "Pause between pages (ms)", 0)
		if err != nil {
			return nil, err
		}
		if err := awaiting.Pause(ctx, time.Duration(wait)*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

// change puts the parameters of one page into its request, and answers the parameters
// with the body changed. One without a value is left out.
func (page *httpPage) change(resolved map[string]any, rows []map[string]any, scope expression.Context) (map[string]any, error) {
	scope.KeepUndefined = true
	page.query, page.headers = map[string]string{}, map[string]string{}
	var body map[string]any
	for index, row := range rows {
		// Under the path the row has in the document, which the error names.
		at := make([]any, index+1)
		at[index] = map[string]any{"value": row["value"]}
		found, err := expression.Resolve(map[string]any{"pageParameters": map[string]any{HTTPPageParameterGroup: at}}, scope)
		if err != nil {
			return nil, err
		}
		value := found["pageParameters"].(map[string]any)[HTTPPageParameterGroup].([]any)[index].(map[string]any)["value"]
		name := row["name"].(string)
		switch {
		case expression.IsUndefined(value) || value == nil && row["type"] != HTTPPageBody:
		case row["type"] == HTTPPageHeader:
			page.headers[name] = textValue(value, "")
		case row["type"] == HTTPPageBody:
			if body == nil {
				body = map[string]any{}
			}
			body[name] = value
		default:
			page.query[name] = textValue(value, "")
		}
	}
	if body == nil {
		return resolved, nil
	}
	return withPageInBody(resolved, body)
}

// withPageInBody is a request's parameters with more fields in its body.
func withPageInBody(resolved, fields map[string]any) (map[string]any, error) {
	changed := maps.Clone(resolved)
	if !boolValue(resolved["sendBody"]) {
		changed["sendBody"], changed["bodyType"], changed["bodyFields"] = true, "json", fields
		return changed, nil
	}
	switch kind := textValue(resolved["bodyType"], "json"); kind {
	case "json", "form":
		if rows, _ := objectValue(resolved["bodyFields"]); len(rows) > 0 {
			rows = maps.Clone(rows)
			maps.Copy(rows, fields)
			changed["bodyFields"] = rows
			return changed, nil
		}
		whole := map[string]any{}
		if text := textValue(resolved["body"], ""); strings.TrimSpace(text) != "" {
			// A number keeps its digits, and is not rounded on the way.
			decoder := json.NewDecoder(strings.NewReader(text))
			decoder.UseNumber()
			if err := decoder.Decode(&whole); err != nil || whole == nil {
				return nil, fmt.Errorf("the body must be a JSON object for a parameter of each page to go in it")
			}
		}
		maps.Copy(whole, fields)
		encoded, err := json.Marshal(whole)
		if err != nil {
			return nil, fmt.Errorf("the parameters of a page cannot be written as JSON")
		}
		changed["body"] = string(encoded)
		return changed, nil
	case "multipart":
		parts, err := httpFormRows(resolved["formParts"])
		if err != nil {
			return nil, err
		}
		rows := make([]any, 0, len(parts)+len(fields))
		for _, part := range parts {
			if _, replaced := fields[strings.TrimSpace(textValue(part["name"], ""))]; !replaced {
				rows = append(rows, part)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			rows = append(rows, map[string]any{"parameterType": httpFormText, "name": name, "value": fields[name]})
		}
		changed["formParts"] = map[string]any{httpFormPartsGroup: rows}
		return changed, nil
	default:
		return nil, noPageInBody(kind)
	}
}

// nextAddress is the address an answer gave for the next page, and nil for none. from is
// the address that answered, to which a relative one belongs.
func nextAddress(from *url.URL, value any) (*url.URL, error) {
	if value == nil || value == false || expression.IsUndefined(value) {
		return nil, nil
	}
	if number, ok := value.(float64); ok && number == 0 {
		return nil, nil
	}
	text, isText := value.(string)
	if !isText {
		return nil, fmt.Errorf("the address of the next page is %s, and not text", shownValue(value))
	}
	if text = strings.TrimSpace(text); text == "" {
		return nil, nil
	}
	next, err := url.Parse(encodeURL(text))
	if err != nil {
		return nil, errors.New("the address of the next page is not a valid URL")
	}
	// Without its query, where a credential may be.
	base := *from
	base.RawQuery, base.User = "", nil
	return base.ResolveReference(next), nil
}

// isSo reads what an expression came to as true or false.
func isSo(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != "" && !strings.EqualFold(strings.TrimSpace(typed), "false")
	}
	if number, ok := numberIn(value); ok {
		return number != 0 && !math.IsNaN(number)
	}
	return !expression.IsUndefined(value)
}

// nothingIn reports an answer without anything in it.
func nothingIn(contents []byte, body any) bool {
	switch typed := body.(type) {
	case nil:
		return true
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	}
	return len(bytes.TrimSpace(contents)) == 0
}

func sumOfAnswer(status int, contents []byte) [sha256.Size]byte {
	sum := sha256.New()
	_, _ = sum.Write(contents)
	return sumWithStatus(sum, status)
}

func sumWithStatus(sum hash.Hash, status int) (whole [sha256.Size]byte) {
	_, _ = fmt.Fprintf(sum, " %d", status)
	sum.Sum(whole[:0])
	return whole
}

// readsAny reports whether a setting reads one of the roots. $request costs a copy of each.
func readsAny(settings map[string]any, roots ...string) bool {
	return slices.ContainsFunc(expression.ParameterExpressions(settings), func(site expression.ExpressionSite) bool {
		return slices.ContainsFunc(roots, func(root string) bool { return strings.Contains(site.Template, root) })
	})
}

// sentBody is the text of a body that is about to be sent, for $request.
func (page *httpPage) sentBody(body *io.Reader, contentType string) (any, error) {
	if page == nil || !page.wanted || *body == nil {
		return nil, nil
	}
	contents, err := io.ReadAll(*body)
	if err != nil {
		return nil, err
	}
	// A reader whose length the request can tell.
	*body = bytes.NewReader(contents)
	if contentType == "application/x-www-form-urlencoded" {
		if form, err := url.ParseQuery(string(contents)); err == nil {
			return firstValues(form), nil
		}
	}
	return decodeBody(contents, "autodetect", contentType), nil
}

// sent keeps what $request reads.
func (page *httpPage) sent(address string, request *http.Request, body any) {
	if !page.wanted {
		return
	}
	if body == nil {
		body = map[string]any{}
	}
	headers := map[string]any{}
	for name, values := range request.Header {
		headers[strings.ToLower(name)] = strings.Join(values, ", ")
	}
	page.shown = map[string]any{"url": address, "method": request.Method, "qs": firstValues(safehttp.Query(request.URL.RawQuery)), "headers": headers, "body": body}
}

// firstValues is a query or a form as an object.
func firstValues(values url.Values) map[string]any {
	fields := make(map[string]any, len(values))
	for name, list := range values {
		if len(list) == 1 {
			fields[name] = list[0]
			continue
		}
		all := make([]any, len(list))
		for index, value := range list {
			all[index] = value
		}
		fields[name] = all
	}
	return fields
}

// httpPlainHeaders are the typed headers that go to a next page on another host: what
// the answer should look like. Any other may be a key, whatever it is called, and stays
// with the host it was typed for.
var httpPlainHeaders = []string{
	"Accept", "Accept-Charset", "Accept-Encoding", "Accept-Language", "Cache-Control", "Content-Type", "Pragma", "User-Agent",
}

// leaves reports whether target, which an answer named, is not at the service of the
// first page.
func (page *httpPage) leaves(target *url.URL) bool {
	return page != nil && page.next != nil && page.first != nil && !safehttp.SameService(page.first, target)
}

// notSentTo says that something of the step does not go to where the next page is.
func (page *httpPage) notSentTo(target *url.URL, what, instead string) error {
	if page.first.Hostname() == target.Hostname() {
		return fmt.Errorf("the next page is at an http address, where %s would go unencrypted: "+
			"change the address in the expression, as with .replace('http://', 'https://')", what)
	}
	return fmt.Errorf("the next page is at %s, and %s may go only to %s, where the first one was. %s", target.Hostname(), what, page.first.Hostname(), instead)
}

// notFollowed says that a page cannot be read, and so the list would not be whole.
func (page *httpPage) notFollowed(status int, follows bool) error {
	if follows {
		return fmt.Errorf("page %d was answered with status %d, which leads to no page that this request may go to", page.number, status)
	}
	return fmt.Errorf("page %d was answered with status %d, and not with a list: turn on \"Follow redirects\", "+
		"or \"Never fail on HTTP error status\" to get this answer as the last item", page.number, status)
}

// keepUser puts the user name and password of the step's own address into that of a next
// page at the same scheme, host and port.
func (page *httpPage) keepUser(target *url.URL) {
	if page == nil || page.next == nil || page.first == nil || target.User != nil {
		return
	}
	if strings.EqualFold(page.first.Scheme, target.Scheme) && strings.EqualFold(page.first.Host, target.Host) {
		target.User = page.first.User
	}
}

// keepsCredential refuses to send a credential where an answer sent the step, as a
// redirect there is not followed with one.
func (page *httpPage) keepsCredential(request *http.Request) error {
	if page == nil {
		return nil
	}
	if page.first == nil {
		page.first = request.URL
		return nil
	}
	scope, signed := safehttp.CredentialScopeFrom(request.Context())
	if !signed || scope.AllowsNext(page.first, request.URL) {
		return nil
	}
	if page.first.Hostname() == request.URL.Hostname() {
		return fmt.Errorf("the next page is at an http address, where the credential would go unencrypted: " +
			"change the address in the expression, as with .replace('http://', 'https://')")
	}
	return fmt.Errorf("the next page is at %s, and the credential was used for %s: add both to its Allowed hosts to send it there too",
		request.URL.Hostname(), page.first.Hostname())
}

// httpPageFile is the answer of a page that is stored as a file.
type httpPageFile struct {
	empty bool
	hash  hash.Hash
}

// newHTTPPageFile looks whether there is anything in an answer, and has what is read of it
// from then on counted into its sum.
func newHTTPPageFile(response *http.Response) (*httpPageFile, error) {
	file := &httpPageFile{hash: sha256.New()}
	source := bufio.NewReader(response.Body)
	if _, err := source.Peek(1); errors.Is(err, io.EOF) {
		file.empty = true
	} else if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.TeeReader(source, file.hash), response.Body}
	return file, nil
}

func (file *httpPageFile) sum(status int) [sha256.Size]byte { return sumWithStatus(file.hash, status) }
