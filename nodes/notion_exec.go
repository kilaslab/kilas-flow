package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Notion's API limits that shape how the node calls it.
const (
	notionAPIRoot = "https://api.notion.com/v1"
	// notionPageSize is the most results one list request returns, and the
	// most blocks one append carries.
	notionPageSize = 100
	// notionMaxResults bounds one listing: a query stops at ten thousand
	// results on Notion's side too, and a search or a block list that keeps
	// answering cannot hold a run or its memory forever.
	notionMaxResults = 10000
	// notionMaxDepth bounds how far nested blocks are followed. A block
	// deeper down keeps has_children true and its children unread.
	notionMaxDepth = 10
	// notionDefaultLimit is n8n's own default for a listing's limit.
	notionDefaultLimit = 50
	// notionMaxRetryAfter caps a Retry-After the node will honour.
	notionMaxRetryAfter = 60 * time.Second
)

// NotionExecutor runs the Notion node. Every request goes to one fixed API
// root through the instance's egress policy, carries the pinned
// Notion-Version, and is signed with the attached notionApi credential only
// after the credential's host scope has admitted the address. A request Notion
// rate limits (429) is sent again after the Retry-After it gives, a bounded
// number of times.
type NotionExecutor struct {
	api *chatAPI
	// sleep is a seam so a test does not wait out a rate limit.
	sleep func(context.Context, time.Duration) error
	// retryWaits are the waits before each retry of a rate-limited request
	// that came without a Retry-After; their count bounds the retries.
	retryWaits []time.Duration
	maxResults int
	maxDepth   int
}

// NewNotionExecutor builds the Notion node over the egress policy.
func NewNotionExecutor(policy safehttp.Policy) *NotionExecutor {
	return newNotionExecutor(policy, notionAPIRoot)
}

func newNotionExecutor(policy safehttp.Policy, root string) *NotionExecutor {
	return &NotionExecutor{
		api:   newChatAPI("Notion", strings.TrimRight(root, "/"), policy),
		sleep: awaiting.Pause,
		// Notion allows about three requests a second per integration and
		// says how long to wait; these are for an answer that does not.
		retryWaits: []time.Duration{1 * time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second},
		maxResults: notionMaxResults,
		maxDepth:   notionMaxDepth,
	}
}

// notionRun is one Execute call: the executor and what it learned on the way,
// the data source each database resolved to and each data source's schema,
// so a batch asks once.
type notionRun struct {
	executor    *NotionExecutor
	ctx         context.Context
	request     engine.Request
	dataSources map[string]string
	schemas     map[string]map[string]any
	// location is the workflow's zone, for a date without an offset.
	location *time.Location
}

// Execute runs the operation once for each item, with that item's parameters
// resolved.
func (executor *NotionExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	location, _, err := workflowLocation("", request.Workflow.Timezone)
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	run := &notionRun{
		executor: executor, ctx: ctx, request: request, location: location,
		dataSources: map[string]string{}, schemas: map[string]map[string]any{},
	}
	return chatItems(ctx, ir, input, request, func(resolved workflow.IRNode, item workflow.Item) ([]workflow.Item, error) {
		produced, err := run.item(resolved)
		if err != nil {
			return nil, err
		}
		for index := range produced {
			produced[index].Paired = item.Paired
		}
		return produced, nil
	})
}

func (run *notionRun) item(ir workflow.IRNode) ([]workflow.Item, error) {
	if err := run.ctx.Err(); err != nil {
		return nil, err
	}
	resource, operation := chatOperation(ir, NotionDefaultResource, "")
	if operation == "" {
		operation = notionDefaultOperation[resource]
	}
	if !NotionSupports(resource, operation) {
		return nil, unsupportedChatOperation(ir, "Notion", resource, operation)
	}
	switch resource + "." + operation {
	case "block.append":
		return run.appendBlocks(ir)
	case "block.getAll":
		return run.listBlocks(ir)
	case "database.get":
		return run.getDatabase(ir)
	case "database.getAll", "database.search":
		return run.searchDatabases(ir, operation == NotionOperationSearch)
	case "databasePage.create":
		return run.createDatabasePage(ir)
	case "databasePage.get", "page.get":
		return run.getPage(ir)
	case "databasePage.getAll":
		return run.queryDatabase(ir)
	case "databasePage.update":
		return run.updateDatabasePage(ir)
	case "page.create":
		return run.createPage(ir)
	case "page.archive":
		return run.archivePage(ir)
	case "page.search":
		return run.searchPages(ir)
	}
	return nil, unsupportedChatOperation(ir, "Notion", resource, operation)
}

// --- Requests ---------------------------------------------------------------

// notionError is a request Notion refused, with the code and message it gave.
type notionError struct {
	node, action, code, message string
	status, retries             int
}

func (failure *notionError) Error() string {
	text := fmt.Sprintf("node %q: Notion answered %d", failure.node, failure.status)
	if failure.code != "" {
		text += " " + failure.code
	}
	text += " to " + failure.action
	if failure.message != "" {
		text += ": " + failure.message
	}
	if failure.status == http.StatusTooManyRequests {
		text += fmt.Sprintf(" (still rate limited after %d retries; Notion allows about three requests a second per integration)", failure.retries)
	}
	return text
}

// ItemErrorFields is what an error item carries beside the message, in the
// shape the HTTP Request node uses, so a flow can branch on httpCode.
func (failure *notionError) ItemErrorFields() map[string]any {
	return map[string]any{"httpCode": strconv.Itoa(failure.status), "description": failure.message, "errorType": failure.code}
}

// notionFailure reads Notion's error answer, {"object":"error","status",
// "code","message"}, scrubbed of any secret the run knows.
func (run *notionRun) failure(ir workflow.IRNode, action string, status int, contents []byte) *notionError {
	failure := &notionError{node: ir.Name, action: action, status: status}
	var answer struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(contents, &answer) == nil {
		failure.code, failure.message = answer.Code, answer.Message
	} else if text := strings.TrimSpace(string(contents)); text != "" && !strings.HasPrefix(text, "<") {
		failure.message = text
	}
	failure.message = truncateUTF8(strings.TrimSpace(run.request.Scrub(failure.message)), 500)
	if failure.message == "" {
		switch status {
		case http.StatusUnauthorized:
			failure.message = "the integration secret is not valid"
		case http.StatusNotFound:
			failure.message = "it does not exist, or it was not shared with the integration"
		}
	}
	return failure
}

// call sends one request and decodes Notion's JSON object answer, waiting
// out a rate limit a bounded number of times.
func (run *notionRun) call(ir workflow.IRNode, action, method, path string, query url.Values, body any) (map[string]any, error) {
	executor := run.executor
	for attempt := 0; ; attempt++ {
		if err := run.ctx.Err(); err != nil {
			return nil, err
		}
		target, err := url.Parse(executor.api.root + path)
		if err != nil {
			return nil, fmt.Errorf("node %q: the Notion address could not be built", ir.Name)
		}
		if len(query) > 0 {
			target.RawQuery = query.Encode()
		}
		httpRequest, err := executor.api.newRequest(run.ctx, ir, method, target, body)
		if err != nil {
			return nil, err
		}
		// Set before the credential is applied, which adds its own default
		// version only to a request that names none.
		httpRequest.Header.Set("Notion-Version", NotionAPIVersion)
		httpRequest.Header.Set("Accept", "application/json")
		if err := run.request.AuthenticateAs(run.ctx, ir, NotionCredentialType, httpRequest); err != nil {
			return nil, err
		}
		contents, response, err := executor.api.send(ir, httpRequest)
		if err != nil {
			return nil, err
		}
		if response.StatusCode == http.StatusTooManyRequests && attempt < len(executor.retryWaits) {
			wait := notionRetryAfter(response.Header.Get("Retry-After"), executor.retryWaits[attempt])
			if err := executor.sleep(run.ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		if response.StatusCode < 200 || response.StatusCode > 299 {
			failure := run.failure(ir, action, response.StatusCode, contents)
			failure.retries = attempt
			return nil, failure
		}
		return executor.api.decodeObject(ir, contents)
	}
}

// notionRetryAfter reads a Retry-After in seconds, capped, or falls back.
func notionRetryAfter(header string, fallback time.Duration) time.Duration {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(header), 64)
	if err != nil || seconds < 0 {
		return fallback
	}
	wait := time.Duration(seconds * float64(time.Second))
	if wait > notionMaxRetryAfter {
		return notionMaxRetryAfter
	}
	return wait
}

// notionLimit reads Return All and Limit: 0 for all.
func notionLimit(ir workflow.IRNode) (int, error) {
	if outlookTruthy(ir.Parameters["returnAll"]) {
		return 0, nil
	}
	raw, present := ir.Parameters["limit"]
	if !present || raw == nil || textValue(raw, "") == "" {
		return notionDefaultLimit, nil
	}
	limit, err := strconv.ParseFloat(strings.TrimSpace(textValue(raw, "")), 64)
	if err != nil || limit < 1 || limit != float64(int(limit)) {
		return 0, fmt.Errorf("node %q: limit must be a whole number of at least 1, got %s", ir.Name, truncateUTF8(textValue(raw, ""), 40))
	}
	return int(limit), nil
}

// paged reads a list a page at a time, following next_cursor while has_more,
// up to the limit (0 for all) or the run's bound. send makes one request for
// a page of the size and cursor given.
func (run *notionRun) paged(ir workflow.IRNode, limit int, action string, send func(size int, cursor string) (map[string]any, error)) ([]map[string]any, error) {
	bound := run.executor.maxResults
	collected := []map[string]any{}
	cursor := ""
	for {
		size := notionPageSize
		if limit > 0 && limit-len(collected) < size {
			size = limit - len(collected)
		}
		answer, err := send(size, cursor)
		if err != nil {
			return nil, err
		}
		for _, entry := range listValue(answer["results"]) {
			if object := mapValue(entry); object != nil {
				collected = append(collected, object)
			}
		}
		if limit > 0 && len(collected) >= limit {
			return collected[:limit], nil
		}
		next, _ := answer["next_cursor"].(string)
		if !outlookTruthy(answer["has_more"]) || next == "" {
			return collected, nil
		}
		if len(collected) >= bound {
			return nil, fmt.Errorf("node %q: %s passed %d results, the most one run of this node reads; set a limit", ir.Name, action, bound)
		}
		cursor = next
	}
}

func notionItems(objects []map[string]any, simplify func(map[string]any) map[string]any) []workflow.Item {
	items := make([]workflow.Item, 0, len(objects))
	for _, object := range objects {
		if simplify != nil {
			object = simplify(object)
		}
		items = append(items, workflow.Item{JSON: object})
	}
	return items
}

// notionSimple reads Simplify, on unless set off.
func notionSimple(ir workflow.IRNode) bool {
	raw, present := ir.Parameters["simple"]
	if !present || raw == nil {
		return true
	}
	return outlookTruthy(raw)
}

// notionSimplifier is how the node simplifies a page: its Property values.
func notionSimplifier(ir workflow.IRNode) func(map[string]any) map[string]any {
	if strings.TrimSpace(textValue(ir.Parameters["propertyValues"], "")) == notionValuesDetailed {
		return func(page map[string]any) map[string]any { return notionSimplifyPage(page, notionDetailedValue) }
	}
	return NotionSimplifyPage
}

func notionPageOutput(ir workflow.IRNode, page map[string]any) []workflow.Item {
	if notionSimple(ir) {
		page = notionSimplifier(ir)(page)
	}
	return []workflow.Item{{JSON: page}}
}

// --- Databases --------------------------------------------------------------

// dataSource resolves a Database parameter to the data source a query or a
// new page goes to. A database with one data source answers it; one with
// several must be named by the data source's own ID, which is taken as is.
func (run *notionRun) dataSource(ir workflow.IRNode) (string, error) {
	id, err := notionIDParameter(ir, "databaseId", "database", false)
	if err != nil {
		return "", err
	}
	if known, found := run.dataSources[id]; found {
		return known, nil
	}
	database, err := run.call(ir, "read the database", http.MethodGet, "/databases/"+id, nil, nil)
	if err != nil {
		var refused *notionError
		if !notionAs(err, &refused) || refused.status != http.StatusNotFound {
			return "", err
		}
		// Not a database: perhaps one of a database's data sources, which
		// a search lists and a multi-source database is named by.
		source, sourceErr := run.call(ir, "read the data source", http.MethodGet, "/data_sources/"+id, nil, nil)
		if sourceErr != nil {
			return "", err
		}
		run.dataSources[id] = id
		run.schemas[id] = mapValue(source["properties"])
		return id, nil
	}
	sources := listValue(database["data_sources"])
	switch len(sources) {
	case 0:
		return "", fmt.Errorf("node %q: the database %s has no data source to read or write", ir.Name, id)
	case 1:
		source, _ := mapValue(sources[0])["id"].(string)
		if source == "" {
			return "", fmt.Errorf("node %q: Notion named the database's data source without an ID", ir.Name)
		}
		run.dataSources[id] = source
		return source, nil
	}
	names := make([]string, 0, len(sources))
	for _, entry := range sources {
		source := mapValue(entry)
		names = append(names, fmt.Sprintf("%s (%s)", textValue(source["name"], "unnamed"), textValue(source["id"], "")))
	}
	return "", fmt.Errorf("node %q: the database %s has %d data sources, %s; put the ID of the one to use in Database",
		ir.Name, id, len(sources), strings.Join(names, ", "))
}

// schema reads a data source's properties, once per run.
func (run *notionRun) schema(ir workflow.IRNode, source string) (map[string]any, error) {
	if known, found := run.schemas[source]; found && known != nil {
		return known, nil
	}
	answer, err := run.call(ir, "read the database's properties", http.MethodGet, "/data_sources/"+source, nil, nil)
	if err != nil {
		return nil, err
	}
	properties := mapValue(answer["properties"])
	run.schemas[source] = properties
	return properties, nil
}

func (run *notionRun) getDatabase(ir workflow.IRNode) ([]workflow.Item, error) {
	id, err := notionIDParameter(ir, "databaseId", "database", false)
	if err != nil {
		return nil, err
	}
	database, err := run.call(ir, "read the database", http.MethodGet, "/databases/"+id, nil, nil)
	if err != nil {
		var refused *notionError
		if !notionAs(err, &refused) || refused.status != http.StatusNotFound {
			return nil, err
		}
		source, sourceErr := run.call(ir, "read the data source", http.MethodGet, "/data_sources/"+id, nil, nil)
		if sourceErr != nil {
			return nil, err
		}
		database = source
	} else if sources := listValue(database["data_sources"]); len(sources) == 1 && !notionSimple(ir) {
		// A database's schema lives on its data source since API version
		// 2025-09-03; a database with one carries it where it used to.
		if source, _ := mapValue(sources[0])["id"].(string); source != "" {
			properties, err := run.schema(ir, source)
			if err != nil {
				return nil, err
			}
			database["properties"] = properties
		}
	}
	if notionSimple(ir) {
		return []workflow.Item{{JSON: notionSimplifyDatabase(database)}}, nil
	}
	return []workflow.Item{{JSON: database}}, nil
}

// searchDatabases lists the databases shared with the integration, by search
// text when searching. Each comes as its data source, which since API version
// 2025-09-03 is what a search names.
func (run *notionRun) searchDatabases(ir workflow.IRNode, byText bool) ([]workflow.Item, error) {
	text := ""
	if byText {
		text = textValue(ir.Parameters["text"], "")
	}
	options := mapValue(ir.Parameters["options"])
	found, err := run.search(ir, text, "data_source", options, "search the databases")
	if err != nil {
		return nil, err
	}
	if notionSimple(ir) {
		return notionItems(found, notionSimplifyDatabase), nil
	}
	return notionItems(found, nil), nil
}

func (run *notionRun) search(ir workflow.IRNode, text, object string, options map[string]any, action string) ([]map[string]any, error) {
	limit, err := notionLimit(ir)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if strings.TrimSpace(text) != "" {
		body["query"] = text
	}
	if object != "" {
		body["filter"] = map[string]any{"property": "object", "value": object}
	}
	if rows := notionSortRows(options); len(rows) > 0 {
		if len(rows) > 1 {
			return nil, fmt.Errorf("node %q: a search sorts by one timestamp only", ir.Name)
		}
		direction, err := notionDirection(rows[0]["direction"])
		if err != nil {
			return nil, fmt.Errorf("node %q: %v", ir.Name, err)
		}
		if timestamp := textValue(rows[0]["timestamp"], "last_edited_time"); timestamp != "last_edited_time" {
			return nil, fmt.Errorf("node %q: a search sorts by last_edited_time only, not %q", ir.Name, truncateUTF8(timestamp, 40))
		}
		body["sort"] = map[string]any{"direction": direction, "timestamp": "last_edited_time"}
	}
	return run.paged(ir, limit, action, func(size int, cursor string) (map[string]any, error) {
		body["page_size"] = size
		if cursor != "" {
			body["start_cursor"] = cursor
		} else {
			delete(body, "start_cursor")
		}
		return run.call(ir, action, http.MethodPost, "/search", nil, body)
	})
}

// --- Database pages ---------------------------------------------------------

// pageExtras reads the icon option and, for an update, the trash option.
func notionIcon(ir workflow.IRNode, options map[string]any) (map[string]any, error) {
	icon := strings.TrimSpace(textValue(options["icon"], ""))
	if icon == "" {
		return nil, nil
	}
	switch kind := strings.TrimSpace(textValue(options["iconType"], "emoji")); kind {
	case "emoji":
		return map[string]any{"type": "emoji", "emoji": icon}, nil
	case "file":
		if parsed, err := url.Parse(icon); err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return nil, fmt.Errorf("node %q: an icon of type file must be an https link to an image", ir.Name)
		}
		return map[string]any{"type": "external", "external": map[string]any{"url": icon}}, nil
	default:
		return nil, fmt.Errorf("node %q: icon type %q is not emoji or file", ir.Name, truncateUTF8(kind, 40))
	}
}

func (run *notionRun) createDatabasePage(ir workflow.IRNode) ([]workflow.Item, error) {
	source, err := run.dataSource(ir)
	if err != nil {
		return nil, err
	}
	kindOf := func(name string) (string, error) {
		schema, err := run.schema(ir, source)
		if err != nil {
			return "", err
		}
		kind, _ := mapValue(schema[name])["type"].(string)
		if kind == "" {
			return "", fmt.Errorf("node %q: the database has no property named %q", ir.Name, truncateUTF8(name, 60))
		}
		return kind, nil
	}
	properties, err := notionProperties(ir.Parameters["propertiesUi"], run.location, kindOf)
	if err != nil {
		return nil, fmt.Errorf("node %q: %v", ir.Name, err)
	}
	if title := textValue(ir.Parameters["title"], ""); title != "" {
		schema, err := run.schema(ir, source)
		if err != nil {
			return nil, err
		}
		name := ""
		for _, key := range sortedMapKeys(schema) {
			if mapValue(schema[key])["type"] == "title" {
				name = key
				break
			}
		}
		if name == "" {
			return nil, fmt.Errorf("node %q: the database has no title property to put the title in", ir.Name)
		}
		properties[name] = map[string]any{"title": notionTextRuns(title)}
	}
	body := map[string]any{
		"parent":     map[string]any{"type": "data_source_id", "data_source_id": source},
		"properties": properties,
	}
	return run.createWithBlocks(ir, body)
}

// createWithBlocks creates a page with its first hundred blocks and appends
// the rest, as Notion takes a hundred to a request.
func (run *notionRun) createWithBlocks(ir workflow.IRNode, body map[string]any) ([]workflow.Item, error) {
	blocks, err := notionBlocks(ir.Parameters["blockUi"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %v", ir.Name, err)
	}
	icon, err := notionIcon(ir, mapValue(ir.Parameters["options"]))
	if err != nil {
		return nil, err
	}
	if icon != nil {
		body["icon"] = icon
	}
	first, rest := blocks, []any(nil)
	if len(blocks) > notionPageSize {
		first, rest = blocks[:notionPageSize], blocks[notionPageSize:]
	}
	if len(first) > 0 {
		body["children"] = first
	}
	page, err := run.call(ir, "create the page", http.MethodPost, "/pages", nil, body)
	if err != nil {
		return nil, err
	}
	if len(rest) > 0 {
		id, _ := page["id"].(string)
		if _, err := run.appendChunks(ir, id, rest); err != nil {
			return nil, err
		}
	}
	return notionPageOutput(ir, page), nil
}

func (run *notionRun) getPage(ir workflow.IRNode) ([]workflow.Item, error) {
	id, err := notionIDParameter(ir, "pageId", "page", false)
	if err != nil {
		return nil, err
	}
	page, err := run.call(ir, "read the page", http.MethodGet, "/pages/"+id, nil, nil)
	if err != nil {
		return nil, err
	}
	return notionPageOutput(ir, page), nil
}

func (run *notionRun) queryDatabase(ir workflow.IRNode) ([]workflow.Item, error) {
	limit, err := notionLimit(ir)
	if err != nil {
		return nil, err
	}
	options := mapValue(ir.Parameters["options"])
	if outlookTruthy(options["downloadFiles"]) {
		return nil, fmt.Errorf("node %q: Download files is not supported by this node; turn it off and fetch the files' links with an HTTP Request node", ir.Name)
	}
	body := map[string]any{}
	switch filterType := strings.TrimSpace(textValue(ir.Parameters["filterType"], "none")); filterType {
	case "none":
	case "manual":
		filter, err := notionManualFilter(ir.Parameters["filters"], strings.TrimSpace(textValue(ir.Parameters["matchType"], "anyFilter")), run.location)
		if err != nil {
			return nil, fmt.Errorf("node %q: %v", ir.Name, err)
		}
		if filter != nil {
			body["filter"] = filter
		}
	case "json":
		filter, err := NotionFilterJSON(ir.Parameters["filterJson"])
		if err != nil {
			return nil, fmt.Errorf("node %q: %v", ir.Name, err)
		}
		if filter != nil {
			body["filter"] = filter
		}
	default:
		return nil, fmt.Errorf("node %q: filter type %q is not none, manual or json", ir.Name, truncateUTF8(filterType, 40))
	}
	sorts, err := notionQuerySorts(options)
	if err != nil {
		return nil, fmt.Errorf("node %q: %v", ir.Name, err)
	}
	if len(sorts) > 0 {
		body["sorts"] = sorts
	}
	source, err := run.dataSource(ir)
	if err != nil {
		return nil, err
	}
	pages, err := run.paged(ir, limit, "query the database", func(size int, cursor string) (map[string]any, error) {
		body["page_size"] = size
		if cursor != "" {
			body["start_cursor"] = cursor
		} else {
			delete(body, "start_cursor")
		}
		return run.call(ir, "query the database", http.MethodPost, "/data_sources/"+source+"/query", nil, body)
	})
	if err != nil {
		return nil, err
	}
	if notionSimple(ir) {
		return notionItems(pages, notionSimplifier(ir)), nil
	}
	return notionItems(pages, nil), nil
}

func (run *notionRun) updateDatabasePage(ir workflow.IRNode) ([]workflow.Item, error) {
	id, err := notionIDParameter(ir, "pageId", "page", false)
	if err != nil {
		return nil, err
	}
	properties, err := notionProperties(ir.Parameters["propertiesUi"], run.location, func(name string) (string, error) {
		return run.pageKind(ir, id, name)
	})
	if err != nil {
		return nil, fmt.Errorf("node %q: %v", ir.Name, err)
	}
	options := mapValue(ir.Parameters["options"])
	body := map[string]any{"properties": properties}
	icon, err := notionIcon(ir, options)
	if err != nil {
		return nil, err
	}
	if icon != nil {
		body["icon"] = icon
	}
	if outlookTruthy(options["archive"]) {
		body["in_trash"] = true
	}
	page, err := run.call(ir, "update the page", http.MethodPatch, "/pages/"+id, nil, body)
	if err != nil {
		return nil, err
	}
	return notionPageOutput(ir, page), nil
}

// pageKind answers the type of a page's property, for a row whose key names
// none, by reading the page.
func (run *notionRun) pageKind(ir workflow.IRNode, id, name string) (string, error) {
	cacheKey := "page:" + id
	properties, found := run.schemas[cacheKey]
	if !found {
		page, err := run.call(ir, "read the page", http.MethodGet, "/pages/"+id, nil, nil)
		if err != nil {
			return "", err
		}
		properties = mapValue(page["properties"])
		run.schemas[cacheKey] = properties
	}
	kind, _ := mapValue(properties[name])["type"].(string)
	if kind == "" {
		return "", fmt.Errorf("the page has no property named %q", truncateUTF8(name, 60))
	}
	return kind, nil
}

// --- Pages ------------------------------------------------------------------

func (run *notionRun) createPage(ir workflow.IRNode) ([]workflow.Item, error) {
	parent, err := notionIDParameter(ir, "pageId", "parent page", false)
	if err != nil {
		return nil, err
	}
	body := map[string]any{
		"parent":     map[string]any{"type": "page_id", "page_id": parent},
		"properties": map[string]any{"title": map[string]any{"title": notionTextRuns(textValue(ir.Parameters["title"], ""))}},
	}
	return run.createWithBlocks(ir, body)
}

func (run *notionRun) archivePage(ir workflow.IRNode) ([]workflow.Item, error) {
	id, err := notionIDParameter(ir, "pageId", "page", false)
	if err != nil {
		return nil, err
	}
	page, err := run.call(ir, "move the page to the trash", http.MethodPatch, "/pages/"+id, nil, map[string]any{"in_trash": true})
	if err != nil {
		return nil, err
	}
	return notionPageOutput(ir, page), nil
}

func (run *notionRun) searchPages(ir workflow.IRNode) ([]workflow.Item, error) {
	options := mapValue(ir.Parameters["options"])
	object := ""
	if filter := mapValue(mapValue(options["filter"])["filters"]); filter != nil {
		if property := textValue(filter["property"], "object"); property != "object" {
			return nil, fmt.Errorf("node %q: a search filters by object only, not %q", ir.Name, truncateUTF8(property, 40))
		}
		switch value := textValue(filter["value"], ""); value {
		case "page":
			object = "page"
		case "database", "data_source":
			// What API version 2025-09-03 calls a database in a search.
			object = "data_source"
		case "":
		default:
			return nil, fmt.Errorf("node %q: a search keeps pages or databases, not %q", ir.Name, truncateUTF8(value, 40))
		}
	}
	found, err := run.search(ir, textValue(ir.Parameters["text"], ""), object, options, "search the pages")
	if err != nil {
		return nil, err
	}
	if !notionSimple(ir) {
		return notionItems(found, nil), nil
	}
	simplify := notionSimplifier(ir)
	return notionItems(found, func(object map[string]any) map[string]any {
		if object["object"] == "page" {
			return simplify(object)
		}
		return notionSimplifyDatabase(object)
	}), nil
}

// --- Blocks -----------------------------------------------------------------

func (run *notionRun) appendBlocks(ir workflow.IRNode) ([]workflow.Item, error) {
	id, err := notionIDParameter(ir, "blockId", "block", true)
	if err != nil {
		return nil, err
	}
	blocks, err := notionBlocks(ir.Parameters["blockUi"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %v", ir.Name, err)
	}
	if len(blocks) == 0 {
		return nil, fmt.Errorf("node %q: there are no blocks to append", ir.Name)
	}
	answer, err := run.appendChunks(ir, id, blocks)
	if err != nil {
		return nil, err
	}
	return []workflow.Item{{JSON: answer}}, nil
}

// appendChunks appends blocks a hundred at a time and answers with the list
// of every block added.
func (run *notionRun) appendChunks(ir workflow.IRNode, id string, blocks []any) (map[string]any, error) {
	added := []any{}
	var last map[string]any
	for start := 0; start < len(blocks); start += notionPageSize {
		end := min(start+notionPageSize, len(blocks))
		answer, err := run.call(ir, "append the blocks", http.MethodPatch, "/blocks/"+id+"/children", nil, map[string]any{"children": blocks[start:end]})
		if err != nil {
			return nil, err
		}
		added = append(added, listValue(answer["results"])...)
		last = answer
	}
	last["results"] = added
	return last, nil
}

// listBlocks reads a block's children in order and, with Also Fetch Nested
// Blocks, each child's own children after it, depth first, down to the depth
// bound: one flat list, as n8n's node outputs it. Every block carries
// parent_id, the ID of the block it was read under (the asked-for block for
// its own children), as n8n's does; Notion's own parent field is kept too.
//
// The limit counts every block output, nested ones included, as n8n's does,
// and reading stops as soon as it is reached. Every block read, at any depth,
// counts towards the run's bound on results, and a list of children is never
// read past what the limit or that bound still allows, so a deep or wide tree
// costs at most a bounded number of requests. A child page's or an
// unsupported block's children are not read: they are another page's content
// or nothing Notion will list.
func (run *notionRun) listBlocks(ir workflow.IRNode) ([]workflow.Item, error) {
	id, err := notionIDParameter(ir, "blockId", "block", true)
	if err != nil {
		return nil, err
	}
	limit, err := notionLimit(ir)
	if err != nil {
		return nil, err
	}
	children, err := run.children(ir, id, limit)
	if err != nil {
		return nil, err
	}
	notionParentID(children, id)
	var simplify func(map[string]any) map[string]any
	if outlookTruthy(ir.Parameters["simplifyOutput"]) {
		simplify = func(block map[string]any) map[string]any { return NotionSimplifyBlock(block, id) }
	}
	if !outlookTruthy(ir.Parameters["fetchNestedBlocks"]) {
		return notionItems(children, simplify), nil
	}
	bound := run.executor.maxResults
	read := len(children)
	collected := []map[string]any{}
	full := func() bool { return limit > 0 && len(collected) >= limit }
	var walk func(blocks []map[string]any, depth int) error
	walk = func(blocks []map[string]any, depth int) error {
		for _, block := range blocks {
			if full() {
				return nil
			}
			collected = append(collected, block)
			if !notionDescends(block) || depth >= run.executor.maxDepth || full() {
				continue
			}
			child, _ := block["id"].(string)
			// One more than the bound allows is asked for, so a tree that
			// passes it is named rather than cut short silently.
			want := bound - read + 1
			if limit > 0 {
				want = min(want, limit-len(collected))
			}
			nested, err := run.children(ir, child, want)
			if err != nil {
				return err
			}
			read += len(nested)
			if read > bound {
				return fmt.Errorf("node %q: the nested blocks passed %d, the most one run of this node reads; set a limit", ir.Name, bound)
			}
			notionParentID(nested, child)
			if err := walk(nested, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(children, 1); err != nil {
		return nil, err
	}
	return notionItems(collected, simplify), nil
}

// notionDescends reports whether a block's children are read: it has some,
// it has an ID to ask with, and it is not a child page or a block Notion
// does not support, whose children n8n's node does not read either.
func notionDescends(block map[string]any) bool {
	if !outlookTruthy(block["has_children"]) {
		return false
	}
	if id, _ := block["id"].(string); id == "" {
		return false
	}
	switch block["type"] {
	case "child_page", "unsupported":
		return false
	}
	return true
}

// notionParentID sets parent_id on each block to the ID it was read under,
// unless Notion's answer already has one of its own.
func notionParentID(blocks []map[string]any, parent string) {
	for _, block := range blocks {
		if _, present := block["parent_id"]; !present {
			block["parent_id"] = parent
		}
	}
}

func (run *notionRun) children(ir workflow.IRNode, id string, limit int) ([]map[string]any, error) {
	return run.paged(ir, limit, "read the blocks", func(size int, cursor string) (map[string]any, error) {
		query := url.Values{"page_size": {strconv.Itoa(size)}}
		if cursor != "" {
			query.Set("start_cursor", cursor)
		}
		return run.call(ir, "read the blocks", http.MethodGet, "/blocks/"+id+"/children", query, nil)
	})
}

func notionAs(err error, target **notionError) bool {
	return errors.As(err, target)
}
