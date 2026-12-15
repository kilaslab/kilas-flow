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

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Airtable's REST API limits that shape how the node calls it.
const (
	// airtableWriteBatch is the most records one create, update, upsert or
	// delete request may carry.
	airtableWriteBatch = 10
	// airtablePageSize is the most records one list request returns.
	airtablePageSize = 100
	// airtableMaxRetryAfter caps a Retry-After the node will honour, so a
	// misbehaving answer cannot hold a run for hours.
	airtableMaxRetryAfter = 60 * time.Second
)

// AirtableExecutor runs the Airtable node's six record operations.
//
// One Execute call is the node's whole batch against one table: the base and
// the table come from the first item, as in n8n, and everything else is read
// per item. Writes go ten records to a request, which is Airtable's limit and
// a tenth of the requests a per-item call would spend against its five
// requests a second per base. Each item still gets its own outcome: a request
// Airtable refuses as a whole is sent again one record at a time, so the item
// at fault is the one that fails.
type AirtableExecutor struct {
	api *chatAPI
	// sleep and now are seams so a test does not wait out a rate limit.
	sleep func(context.Context, time.Duration) error
	now   func() time.Time
	// retryWaits are the waits before each retry of a rate-limited request
	// that came without a Retry-After; their count bounds the retries.
	retryWaits []time.Duration
	// pace is the least time between two requests of one run.
	pace time.Duration
}

// NewAirtableExecutor builds the Airtable node over the egress policy. It only
// ever calls api.airtable.com, and the credential's own host scope holds the
// token to that host too.
func NewAirtableExecutor(policy safehttp.Policy) *AirtableExecutor {
	return newAirtableExecutor(policy, airtableAPIBase)
}

func newAirtableExecutor(policy safehttp.Policy, root string) *AirtableExecutor {
	return &AirtableExecutor{
		api:   newChatAPI("Airtable", root, policy),
		sleep: sleepWithContext,
		now:   time.Now,
		// Airtable asks a client that went over its limit to wait thirty
		// seconds, so the last wait is that long.
		retryWaits: []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second},
		pace:       200 * time.Millisecond,
	}
}

func sleepWithContext(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Execute runs the batch. Under Continue on fail, a failure of one item is that
// item's error item (engine.ItemOutcomes), and a failure of the node as a whole
// — a missing base, a refused token — is one error item (engine.BatchFailure).
func (executor *AirtableExecutor) Execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	output, err := executor.execute(ctx, ir, input, request)
	if err != nil && request.TolerateItemFailures && ctx.Err() == nil {
		var outcomes engine.ItemOutcomes
		if !errors.As(err, &outcomes) {
			return nil, &engine.BatchFailure{Err: err}
		}
	}
	return output, err
}

func (executor *AirtableExecutor) execute(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		return workflow.NodeOutput{nil}, nil
	}
	run := &airtableRun{
		executor: executor, ctx: ctx, request: request, ir: ir,
		strict: !request.TolerateItemFailures, items: items,
		resolved: make([]map[string]any, len(items)), outcomes: make(engine.ItemOutcomes, len(items)),
	}
	for index, item := range items {
		node, err := resolveGoogleIR(ir, item, input, request, index)
		if err != nil {
			if index == 0 {
				return nil, err
			}
			run.fail(index, err)
			continue
		}
		run.resolved[index] = node.Parameters
	}
	first := run.resolved[0]
	if authentication := textValue(first["authentication"], AirtableCredentialType); authentication != AirtableCredentialType {
		return nil, fmt.Errorf("node %q: %w", ir.Name, airtableAuthenticationRefusal(authentication))
	}
	if resource := textValue(first["resource"], "record"); resource != "record" {
		return nil, fmt.Errorf("node %q: resource %q is not supported, only record", ir.Name, resource)
	}
	operation := textValue(first["operation"], AirtableOperationGet)
	if !airtableOperations[operation] {
		return nil, fmt.Errorf("node %q: unsupported Airtable operation %q", ir.Name, operation)
	}
	base, err := airtableBaseID(first["base"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	table, err := airtableTableRef(first["table"])
	if err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	run.path = "/" + url.PathEscape(base) + "/" + url.PathEscape(table)

	switch operation {
	case AirtableOperationGet:
		err = run.get()
	case AirtableOperationSearch:
		err = run.search()
	case AirtableOperationDelete:
		err = run.deleteRecords()
	case AirtableOperationCreate:
		err = run.create()
	case AirtableOperationUpdate:
		err = run.update()
	case AirtableOperationUpsert:
		err = run.upsert()
	}
	if err != nil {
		return nil, err
	}
	failed := false
	produced := make([]workflow.Item, 0, len(items))
	for _, outcome := range run.outcomes {
		if outcome.Err != nil {
			if run.strict {
				return nil, outcome.Err
			}
			failed = true
			continue
		}
		produced = append(produced, outcome.Items...)
	}
	if failed {
		return nil, run.outcomes
	}
	return workflow.NodeOutput{produced}, nil
}

// airtableRun is the state of one Execute call.
type airtableRun struct {
	executor *AirtableExecutor
	ctx      context.Context
	request  engine.Request
	ir       workflow.IRNode
	// strict is true when a failure stops the node: nothing more is sent
	// after the first item fails.
	strict   bool
	items    []workflow.Item
	resolved []map[string]any
	outcomes engine.ItemOutcomes
	// path is /{base}/{table}, escaped.
	path string
	// last is when the previous request went out, for pacing, and sent says
	// whether one has.
	last time.Time
	sent bool
	// table is the table's records as matching reads them, fetched once.
	table []airtableRecord
}

// fail records an item's failure, keeping the first if it fails twice.
func (run *airtableRun) fail(index int, err error) {
	if run.outcomes[index].Err == nil {
		run.outcomes[index] = engine.ItemOutcome{Err: err}
	}
}

func (run *airtableRun) failed(index int) bool { return run.outcomes[index].Err != nil }

// stopped is true once a failure has decided a strict run's result.
func (run *airtableRun) stopped() bool {
	if !run.strict {
		return false
	}
	for _, outcome := range run.outcomes {
		if outcome.Err != nil {
			return true
		}
	}
	return false
}

// emit adds a produced record to an item's output, paired with the item.
func (run *airtableRun) emit(index int, fields map[string]any) {
	item := run.items[index]
	run.outcomes[index].Items = append(run.outcomes[index].Items, workflow.Item{JSON: fields, Paired: clonePaired(item.Paired)})
}

// itemError names the item an error belongs to when the batch has several.
func (run *airtableRun) itemError(index int, err error) error {
	if len(run.items) < 2 {
		return err
	}
	return &airtableItemError{index: index, err: err}
}

type airtableItemError struct {
	index int
	err   error
}

func (failure *airtableItemError) Error() string {
	return failure.err.Error() + fmt.Sprintf(" (item %d)", failure.index)
}

func (failure *airtableItemError) Unwrap() error { return failure.err }

// --- Requests ----------------------------------------------------------------

// airtableError is a request Airtable refused, with the error type and message
// it gave. Neither ever holds the token: Airtable does not echo it, and the
// request's headers are never part of the text.
type airtableError struct {
	node    string
	action  string
	status  int
	kind    string
	message string
	retries int
}

func (failure *airtableError) Error() string {
	text := fmt.Sprintf("node %q: Airtable answered %d", failure.node, failure.status)
	if failure.kind != "" {
		text += " " + failure.kind
	}
	text += " to " + failure.action
	if failure.message != "" {
		text += ": " + failure.message
	}
	if failure.status == http.StatusTooManyRequests {
		text += fmt.Sprintf(" (still rate limited after %d retries; Airtable allows five requests a second per base)", failure.retries)
	}
	return text
}

// ItemErrorFields is what an error item carries beside the message, in the
// shape the HTTP Request node uses, so a flow can branch on httpCode.
func (failure *airtableError) ItemErrorFields() map[string]any {
	description := failure.kind
	if failure.message != "" {
		if description != "" {
			description += ": "
		}
		description += failure.message
	}
	return map[string]any{
		"httpCode":    strconv.Itoa(failure.status),
		"description": description,
		"errorType":   failure.kind,
	}
}

// recordScoped is a refusal that concerns the records sent rather than the
// request as a whole, so sending them one at a time finds the one at fault.
func (failure *airtableError) recordScoped() bool {
	return failure.status == http.StatusUnprocessableEntity || failure.status == http.StatusNotFound
}

// missingRecord is a refusal that says the record addressed does not exist.
func (failure *airtableError) missingRecord() bool {
	if failure.status == http.StatusNotFound {
		return true
	}
	switch failure.kind {
	case "ROW_DOES_NOT_EXIST", "MODEL_ID_NOT_FOUND", "NOT_FOUND":
		return true
	}
	return false
}

// airtableFailure reads Airtable's error answer. It comes as
// {"error":{"type","message"}}, or as {"error":"NOT_FOUND"} for a missing
// table or record.
func airtableFailure(node, action string, status int, contents []byte) *airtableError {
	failure := &airtableError{node: node, action: action, status: status}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(contents, &envelope) == nil && len(envelope.Error) > 0 {
		var detail struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		var kind string
		switch {
		case json.Unmarshal(envelope.Error, &detail) == nil:
			failure.kind, failure.message = detail.Type, detail.Message
		case json.Unmarshal(envelope.Error, &kind) == nil:
			failure.kind = kind
		}
	} else if text := strings.TrimSpace(string(contents)); text != "" && !strings.HasPrefix(text, "<") {
		failure.message = text
	}
	if len(failure.message) > 500 {
		failure.message = failure.message[:500] + "…"
	}
	if failure.message == "" {
		switch {
		case status == http.StatusNotFound:
			failure.message = "the base, table or record does not exist, or the token was not granted it"
		case status == http.StatusUnauthorized:
			failure.message = "the token is not valid"
		case status == http.StatusForbidden:
			failure.message = "the token may not do this; check its scopes and the bases it was granted"
		}
	}
	return failure
}

// call sends one request, waiting out a rate limit a bounded number of times,
// and decodes Airtable's JSON object answer.
func (run *airtableRun) call(action, method, path string, query url.Values, body any) (map[string]any, error) {
	executor := run.executor
	for attempt := 0; ; attempt++ {
		if err := run.wait(); err != nil {
			return nil, err
		}
		contents, response, err := executor.api.call(run.ctx, run.request, run.ir, AirtableCredentialType, method, run.path+path, query, body)
		if err != nil {
			return nil, err
		}
		if response.StatusCode == http.StatusTooManyRequests && attempt < len(executor.retryWaits) {
			wait := airtableRetryAfter(response.Header.Get("Retry-After"), executor.retryWaits[attempt])
			if err := executor.sleep(run.ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		if response.StatusCode < 200 || response.StatusCode > 299 {
			failure := airtableFailure(run.ir.Name, action, response.StatusCode, contents)
			failure.retries = attempt
			return nil, failure
		}
		return executor.api.decodeObject(run.ir, contents)
	}
}

// wait keeps requests of one run at least the pace apart.
func (run *airtableRun) wait() error {
	executor := run.executor
	if run.sent {
		if gap := executor.pace - executor.now().Sub(run.last); gap > 0 {
			if err := executor.sleep(run.ctx, gap); err != nil {
				return err
			}
		}
	}
	run.last, run.sent = executor.now(), true
	return nil
}

// airtableRetryAfter reads a Retry-After in seconds, capped, or falls back.
func airtableRetryAfter(header string, fallback time.Duration) time.Duration {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(header), 64)
	if err != nil || seconds < 0 {
		return fallback
	}
	wait := time.Duration(seconds * float64(time.Second))
	if wait > airtableMaxRetryAfter {
		return airtableMaxRetryAfter
	}
	return wait
}

// --- Parameters --------------------------------------------------------------

// airtableLocatorText is a locator's value as text, with its mode.
func airtableLocatorText(raw any) (mode, value string) {
	locator, ok := property.ReadLocator(raw)
	if !ok {
		return "", ""
	}
	return locator.Mode, strings.TrimSpace(textValue(locator.Value, ""))
}

// airtableBaseID reads the base locator: an ID, or a link that holds one.
func airtableBaseID(raw any) (string, error) {
	_, value := airtableLocatorText(raw)
	if value == "" {
		return "", fmt.Errorf("the base is not set")
	}
	if match := airtableBaseInURL.FindStringSubmatch(value); match != nil {
		return match[1], nil
	}
	if !airtableBaseIDPattern.MatchString(value) {
		return "", fmt.Errorf("the base %q is not a base ID: a base ID starts with app and has 17 characters", airtableClip(value))
	}
	return value, nil
}

// airtableTableRef reads the table locator: an ID or a name, or a link that
// holds the ID.
func airtableTableRef(raw any) (string, error) {
	mode, value := airtableLocatorText(raw)
	if value == "" {
		return "", fmt.Errorf("the table is not set")
	}
	if match := airtableTableInURL.FindStringSubmatch(value); match != nil {
		return match[1], nil
	}
	if mode == "url" || strings.Contains(value, "://") {
		return "", fmt.Errorf("the table link %q holds no table ID (tbl…)", airtableClip(value))
	}
	return value, nil
}

// airtableRecordID reads and checks a record ID.
func airtableRecordID(raw any) (string, error) {
	value := strings.TrimSpace(textValue(raw, ""))
	if value == "" {
		return "", fmt.Errorf("the record ID is empty")
	}
	if !airtableRecordIDPattern.MatchString(value) {
		return "", fmt.Errorf("%q is not a record ID: a record ID starts with rec and has 17 characters", airtableClip(value))
	}
	return value, nil
}

func airtableClip(value string) string {
	if len(value) > 80 {
		return value[:80] + "…"
	}
	return value
}

func airtableOptions(parameters map[string]any) map[string]any {
	options, _ := parameters["options"].(map[string]any)
	if options == nil {
		return map[string]any{}
	}
	return options
}

// airtableNames reads a list of names given as a list or as comma-separated
// text.
func airtableNames(raw any) []string {
	var names []string
	if text, ok := raw.(string); ok {
		for _, part := range strings.Split(text, ",") {
			if part = strings.TrimSpace(part); part != "" {
				names = append(names, part)
			}
		}
		return names
	}
	for _, name := range stringList(raw) {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// --- Records -----------------------------------------------------------------

type airtableRecord struct {
	ID          string
	CreatedTime any
	Fields      map[string]any
}

func readAirtableRecord(raw any) airtableRecord {
	object, _ := raw.(map[string]any)
	record := airtableRecord{CreatedTime: object["createdTime"]}
	record.ID, _ = object["id"].(string)
	record.Fields, _ = object["fields"].(map[string]any)
	if record.Fields == nil {
		record.Fields = map[string]any{}
	}
	return record
}

func airtableRecords(answer map[string]any) []airtableRecord {
	raw, _ := answer["records"].([]any)
	records := make([]airtableRecord, 0, len(raw))
	for _, entry := range raw {
		records = append(records, readAirtableRecord(entry))
	}
	return records
}

// nested is Airtable's own shape: {id, createdTime, fields}.
func (record airtableRecord) nested() map[string]any {
	out := map[string]any{"id": record.ID, "fields": record.Fields}
	if record.CreatedTime != nil {
		out["createdTime"] = record.CreatedTime
	}
	return out
}

// flattened puts the fields beside id and createdTime; a field of the same
// name replaces them, as it did in n8n.
func (record airtableRecord) flattened() map[string]any {
	out := map[string]any{"id": record.ID}
	if record.CreatedTime != nil {
		out["createdTime"] = record.CreatedTime
	}
	for key, value := range record.Fields {
		out[key] = value
	}
	return out
}

func (run *airtableRun) shaped(index int, record airtableRecord) map[string]any {
	if textValue(run.resolved[index]["outputLayout"], AirtableLayoutNested) == AirtableLayoutFlattened {
		return record.flattened()
	}
	return record.nested()
}

// --- Get, search and delete ----------------------------------------------------

func (run *airtableRun) get() error {
	for index := range run.items {
		if run.failed(index) {
			continue
		}
		if run.stopped() {
			return nil
		}
		id, err := airtableRecordID(run.resolved[index]["id"])
		if err != nil {
			run.fail(index, run.itemError(index, fmt.Errorf("node %q: %w", run.ir.Name, err)))
			continue
		}
		answer, err := run.call("get record "+id, http.MethodGet, "/"+id, nil, nil)
		if err != nil {
			run.fail(index, run.itemError(index, err))
			continue
		}
		run.emit(index, run.shaped(index, readAirtableRecord(answer)))
	}
	return nil
}

func (run *airtableRun) search() error {
	for index := range run.items {
		if run.failed(index) {
			continue
		}
		if run.stopped() {
			return nil
		}
		if err := run.searchItem(index); err != nil {
			run.fail(index, run.itemError(index, err))
		}
	}
	return nil
}

func (run *airtableRun) searchItem(index int) error {
	parameters := run.resolved[index]
	query := url.Values{}
	if formula := strings.TrimSpace(textValue(parameters["filterByFormula"], "")); formula != "" {
		query.Set("filterByFormula", formula)
	}
	options := airtableOptions(parameters)
	for _, field := range airtableNames(options["fields"]) {
		query.Add("fields[]", field)
	}
	if _, view := airtableLocatorText(options["view"]); view != "" {
		if match := airtableViewInURL.FindStringSubmatch(view); match != nil {
			view = match[1]
		}
		query.Set("view", view)
	} else if view, ok := options["view"].(string); ok && strings.TrimSpace(view) != "" {
		query.Set("view", strings.TrimSpace(view))
	}
	sortRules, _ := mapValue(parameters["sort"])["property"].([]any)
	position := 0
	for _, raw := range sortRules {
		rule := mapValue(raw)
		field := strings.TrimSpace(textValue(rule["field"], ""))
		if field == "" {
			continue
		}
		direction := textValue(rule["direction"], "asc")
		if direction != "asc" && direction != "desc" {
			return fmt.Errorf("node %q: sort direction %q is neither asc nor desc", run.ir.Name, direction)
		}
		query.Set(fmt.Sprintf("sort[%d][field]", position), field)
		query.Set(fmt.Sprintf("sort[%d][direction]", position), direction)
		position++
	}
	returnAll := true
	if value, ok := parameters["returnAll"].(bool); ok {
		returnAll = value
	}
	limit := 0
	if !returnAll {
		limit = intOr(parameters["limit"], 100)
		if limit < 1 {
			return fmt.Errorf("node %q: the limit must be at least 1", run.ir.Name)
		}
		query.Set("maxRecords", strconv.Itoa(limit))
	}
	pageSize := airtablePageSize
	if limit > 0 && limit < pageSize {
		pageSize = limit
	}
	query.Set("pageSize", strconv.Itoa(pageSize))
	produced := 0
	seen := map[string]bool{}
	for {
		answer, err := run.call("search records", http.MethodGet, "", query, nil)
		if err != nil {
			return err
		}
		for _, record := range airtableRecords(answer) {
			if limit > 0 && produced >= limit {
				return nil
			}
			run.emit(index, run.shaped(index, record))
			produced++
		}
		offset, _ := answer["offset"].(string)
		if offset == "" || (limit > 0 && produced >= limit) {
			return nil
		}
		if err := run.nextPage(query, offset, seen); err != nil {
			return err
		}
	}
}

// nextPage asks for the page after offset. An offset Airtable already gave
// would read the same page forever, so it ends the read instead.
func (run *airtableRun) nextPage(query url.Values, offset string, seen map[string]bool) error {
	if seen[offset] {
		return fmt.Errorf("node %q: Airtable gave the same page offset twice; the read was stopped", run.ir.Name)
	}
	seen[offset] = true
	query.Set("offset", offset)
	return nil
}

func (run *airtableRun) deleteRecords() error {
	var pending []airtableWrite
	for index := range run.items {
		if run.failed(index) {
			continue
		}
		id, err := airtableRecordID(run.resolved[index]["id"])
		if err != nil {
			run.fail(index, run.itemError(index, fmt.Errorf("node %q: %w", run.ir.Name, err)))
			continue
		}
		pending = append(pending, airtableWrite{index: index, id: id})
	}
	run.sendBatches(pending, "delete records", func(batch []airtableWrite) (map[string]any, error) {
		query := url.Values{}
		for _, write := range batch {
			query.Add("records[]", write.id)
		}
		return run.call("delete records", http.MethodDelete, "", query, nil)
	}, func(write airtableWrite, answered any) {
		object, _ := answered.(map[string]any)
		id, _ := object["id"].(string)
		deleted, _ := object["deleted"].(bool)
		run.emit(write.index, map[string]any{"id": id, "deleted": deleted})
	})
	return nil
}

// --- Writes ------------------------------------------------------------------

// airtableWrite is one record a request carries, and the item it is for.
type airtableWrite struct {
	index    int
	id       string
	fields   map[string]any
	typecast bool
}

// sendBatches sends writes ten at a time, a run of writes with one typecast
// setting to a request, and hands each record Airtable answered to done, in
// the order sent. A request refused for its records is sent again one record
// at a time, so only the item at fault fails. Every other refusal fails the
// items the request carried.
func (run *airtableRun) sendBatches(writes []airtableWrite, action string, send func([]airtableWrite) (map[string]any, error), done func(airtableWrite, any)) {
	for start := 0; start < len(writes); {
		if run.stopped() {
			return
		}
		end := start + 1
		for end < len(writes) && end-start < airtableWriteBatch && writes[end].typecast == writes[start].typecast {
			end++
		}
		batch := writes[start:end]
		start = end
		run.sendBatch(batch, action, send, done)
	}
}

func (run *airtableRun) sendBatch(batch []airtableWrite, action string, send func([]airtableWrite) (map[string]any, error), done func(airtableWrite, any)) {
	answer, err := send(batch)
	if err != nil {
		var refusal *airtableError
		if len(batch) > 1 && errors.As(err, &refusal) && refusal.recordScoped() {
			for _, write := range batch {
				if run.stopped() {
					return
				}
				run.sendBatch([]airtableWrite{write}, action, send, done)
			}
			return
		}
		for _, write := range batch {
			run.fail(write.index, run.itemError(write.index, err))
		}
		return
	}
	answered, _ := answer["records"].([]any)
	if len(answered) != len(batch) {
		err := fmt.Errorf("node %q: Airtable answered %d records to %s for the %d sent", run.ir.Name, len(answered), action, len(batch))
		for _, write := range batch {
			run.fail(write.index, run.itemError(write.index, err))
		}
		return
	}
	for position, write := range batch {
		if !run.failed(write.index) {
			done(write, answered[position])
		}
	}
}

// writeBody is the JSON body of a create, update or upsert request.
func writeBody(batch []airtableWrite, withIDs bool) map[string]any {
	records := make([]any, 0, len(batch))
	for _, write := range batch {
		record := map[string]any{"fields": write.fields}
		if withIDs {
			record["id"] = write.id
		}
		records = append(records, record)
	}
	body := map[string]any{"records": records}
	if len(batch) > 0 && batch[0].typecast {
		body["typecast"] = true
	}
	return body
}

// airtableItemFields is what an item writes: under automatic mapping the
// item's own fields less the ones to ignore, and under manual mapping the
// values set, converted to the column's type where the column has one.
func (run *airtableRun) itemFields(index int, mapping property.Mapping) map[string]any {
	parameters := run.resolved[index]
	fields := map[string]any{}
	if mapping.Mode == property.MappingAuto {
		ignored := map[string]bool{}
		for _, name := range airtableNames(airtableOptions(parameters)["ignoreFields"]) {
			ignored[name] = true
		}
		for key, value := range run.items[index].JSON {
			if !ignored[key] {
				fields[key] = value
			}
		}
		return fields
	}
	types := map[string]string{}
	for _, field := range mapping.Schema {
		if field.ReadOnly && field.ID != "id" {
			types[field.ID] = "readOnly"
			continue
		}
		types[field.ID] = field.Type
	}
	for key, value := range mapping.Values {
		// A value that resolves to nothing is left out, as n8n leaves out an
		// undefined one; an empty text clears the field.
		if types[key] == "readOnly" || value == nil {
			continue
		}
		fields[key] = airtableConvert(value, types[key])
	}
	return fields
}

// airtableConvert turns text set for a typed column into that type when the
// text says so plainly; anything else is sent as it is, for Airtable (or its
// typecast) to judge. An empty text for a column that is not text clears it.
func airtableConvert(value any, columnType string) any {
	text, isText := value.(string)
	if !isText || columnType == "" || columnType == "string" || columnType == "dateTime" {
		return value
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	switch columnType {
	case "number":
		if number, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return number
		}
	case "boolean":
		if flag, err := strconv.ParseBool(trimmed); err == nil {
			return flag
		}
	case "array", "object":
		var decoded any
		if json.Unmarshal([]byte(trimmed), &decoded) == nil {
			switch decoded.(type) {
			case []any:
				if columnType == "array" {
					return decoded
				}
			case map[string]any:
				if columnType == "object" {
					return decoded
				}
			}
		}
	}
	return value
}

func (run *airtableRun) mapping(index int) property.Mapping {
	return mappingOf(run.resolved[index])
}

func (run *airtableRun) typecast(index int) bool {
	return boolValue(airtableOptions(run.resolved[index])["typecast"])
}

func (run *airtableRun) emitRecord(write airtableWrite, answered any) {
	run.emit(write.index, readAirtableRecord(answered).nested())
}

func (run *airtableRun) create() error {
	var writes []airtableWrite
	for index := range run.items {
		if run.failed(index) {
			continue
		}
		fields := run.itemFields(index, run.mapping(index))
		if run.mapping(index).Mode == property.MappingAuto {
			// A record's own ID is never a field to write.
			delete(fields, "id")
		}
		writes = append(writes, airtableWrite{index: index, fields: fields, typecast: run.typecast(index)})
	}
	run.sendBatches(writes, "create records", func(batch []airtableWrite) (map[string]any, error) {
		return run.call("create records", http.MethodPost, "", nil, writeBody(batch, false))
	}, run.emitRecord)
	return nil
}

// matchesByID is true when the matching columns address records by their ID.
func matchesByID(mapping property.Mapping) bool {
	for _, column := range mapping.MatchingColumns {
		if column == "id" {
			return true
		}
	}
	return false
}

// matchValue is the value an item gives a matching column.
func (run *airtableRun) matchValue(index int, mapping property.Mapping, column string) (any, bool) {
	if mapping.Mode == property.MappingAuto {
		value, ok := run.items[index].JSON[column]
		return value, ok
	}
	value, ok := mapping.Values[column]
	return value, ok
}

// itemUpdates resolves an item's update into the records it writes, by ID or
// by matching the table's records on the matching columns.
func (run *airtableRun) itemUpdates(index int, all bool) ([]airtableWrite, error) {
	mapping := run.mapping(index)
	if len(mapping.MatchingColumns) == 0 {
		return nil, fmt.Errorf("node %q: no column to match records on is set", run.ir.Name)
	}
	fields := run.itemFields(index, mapping)
	for _, column := range mapping.MatchingColumns {
		delete(fields, column)
	}
	delete(fields, "id")
	typecast := run.typecast(index)
	if matchesByID(mapping) {
		raw, _ := run.matchValue(index, mapping, "id")
		id, err := airtableRecordID(raw)
		if err != nil {
			return nil, fmt.Errorf("node %q: %w", run.ir.Name, err)
		}
		return []airtableWrite{{index: index, id: id, fields: fields, typecast: typecast}}, nil
	}
	matched, err := run.matching(index, mapping)
	if err != nil {
		return nil, err
	}
	if len(matched) == 0 {
		return nil, fmt.Errorf("node %q: no record matches %s", run.ir.Name, run.describeMatch(index, mapping))
	}
	if !all {
		matched = matched[:1]
	}
	writes := make([]airtableWrite, 0, len(matched))
	for _, id := range matched {
		writes = append(writes, airtableWrite{index: index, id: id, fields: fields, typecast: typecast})
	}
	return writes, nil
}

func (run *airtableRun) describeMatch(index int, mapping property.Mapping) string {
	parts := make([]string, 0, len(mapping.MatchingColumns))
	for _, column := range mapping.MatchingColumns {
		value, _ := run.matchValue(index, mapping, column)
		parts = append(parts, fmt.Sprintf("%s = %s", column, airtableClip(textValue(value, `""`))))
	}
	return strings.Join(parts, " and ")
}

// matching finds the records whose matching columns hold the item's values.
// The table is read once per run, with only the matching columns.
func (run *airtableRun) matching(index int, mapping property.Mapping) ([]string, error) {
	if run.table == nil {
		query := url.Values{}
		for _, column := range mapping.MatchingColumns {
			query.Add("fields[]", column)
		}
		query.Set("pageSize", strconv.Itoa(airtablePageSize))
		records := []airtableRecord{}
		seen := map[string]bool{}
		for {
			answer, err := run.call("read the records to match", http.MethodGet, "", query, nil)
			if err != nil {
				return nil, err
			}
			records = append(records, airtableRecords(answer)...)
			offset, _ := answer["offset"].(string)
			if offset == "" {
				break
			}
			if err := run.nextPage(query, offset, seen); err != nil {
				return nil, err
			}
		}
		run.table = records
	}
	var matched []string
	for _, record := range run.table {
		all := true
		for _, column := range mapping.MatchingColumns {
			want, _ := run.matchValue(index, mapping, column)
			if !airtableValuesMatch(record.Fields[column], want) {
				all = false
				break
			}
		}
		if all {
			matched = append(matched, record.ID)
		}
	}
	return matched, nil
}

// airtableValuesMatch compares a record's value with an item's: as text, so
// the number 5 matches the text "5"; a list matches a value it holds, or a
// list with the same members in the same order. Airtable leaves an empty
// field out of a record, so an absent field matches an empty value.
func airtableValuesMatch(have, want any) bool {
	if list, ok := have.([]any); ok {
		if wanted, ok := want.([]any); ok {
			if len(list) != len(wanted) {
				return false
			}
			for position := range list {
				if !airtableValuesMatch(list[position], wanted[position]) {
					return false
				}
			}
			return true
		}
		for _, member := range list {
			if airtableValuesMatch(member, want) {
				return true
			}
		}
		return false
	}
	return airtableMatchText(have) == airtableMatchText(want)
}

func airtableMatchText(value any) string {
	if value == nil {
		return ""
	}
	return textValue(value, "")
}

func (run *airtableRun) update() error {
	var writes []airtableWrite
	for index := range run.items {
		if run.failed(index) {
			continue
		}
		if run.stopped() {
			return nil
		}
		all := boolValue(airtableOptions(run.resolved[index])["updateAllMatches"])
		updates, err := run.itemUpdates(index, all)
		if err != nil {
			var refusal *airtableError
			if errors.As(err, &refusal) && !strings.HasPrefix(refusal.action, "update") {
				// The table could not be read: no item can match.
				return err
			}
			run.fail(index, run.itemError(index, err))
			continue
		}
		writes = append(writes, updates...)
	}
	run.sendBatches(writes, "update records", func(batch []airtableWrite) (map[string]any, error) {
		return run.call("update records", http.MethodPatch, "", nil, writeBody(batch, true))
	}, run.emitRecord)
	return nil
}

func (run *airtableRun) upsert() error {
	var byID, created, merged []airtableWrite
	var mergeOn []string
	for index := range run.items {
		if run.failed(index) {
			continue
		}
		mapping := run.mapping(index)
		if len(mapping.MatchingColumns) == 0 {
			run.fail(index, run.itemError(index, fmt.Errorf("node %q: no column to match records on is set", run.ir.Name)))
			continue
		}
		fields := run.itemFields(index, mapping)
		typecast := run.typecast(index)
		if matchesByID(mapping) {
			raw, _ := run.matchValue(index, mapping, "id")
			delete(fields, "id")
			if strings.TrimSpace(textValue(raw, "")) == "" {
				// No ID yet: the record is new.
				created = append(created, airtableWrite{index: index, fields: fields, typecast: typecast})
				continue
			}
			id, err := airtableRecordID(raw)
			if err != nil {
				run.fail(index, run.itemError(index, fmt.Errorf("node %q: %w", run.ir.Name, err)))
				continue
			}
			byID = append(byID, airtableWrite{index: index, id: id, fields: fields, typecast: typecast})
			continue
		}
		if mapping.Mode == property.MappingAuto {
			delete(fields, "id")
		}
		// The merge columns are one setting of the request, so items that
		// set others go in requests of their own.
		if mergeOn != nil && strings.Join(mergeOn, "\x00") != strings.Join(mapping.MatchingColumns, "\x00") {
			run.fail(index, run.itemError(index, fmt.Errorf("node %q: every item must match on the same columns (%s)", run.ir.Name, strings.Join(mergeOn, ", "))))
			continue
		}
		mergeOn = mapping.MatchingColumns
		merged = append(merged, airtableWrite{index: index, fields: fields, typecast: typecast})
	}

	// By ID: update the record, and create it when Airtable has no such record.
	var missing []airtableWrite
	run.sendBatches(byID, "update records", func(batch []airtableWrite) (map[string]any, error) {
		answer, err := run.call("update records", http.MethodPatch, "", nil, writeBody(batch, true))
		var refusal *airtableError
		if len(batch) == 1 && errors.As(err, &refusal) && refusal.missingRecord() {
			missing = append(missing, airtableWrite{index: batch[0].index, fields: batch[0].fields, typecast: batch[0].typecast})
			// The record is answered by the create below, not here.
			return map[string]any{"records": []any{nil}}, nil
		}
		return answer, err
	}, func(write airtableWrite, answered any) {
		if answered != nil {
			run.emitRecord(write, answered)
		}
	})
	created = append(created, missing...)
	run.sendBatches(created, "create records", func(batch []airtableWrite) (map[string]any, error) {
		return run.call("create records", http.MethodPost, "", nil, writeBody(batch, false))
	}, run.emitRecord)

	// By other columns: Airtable merges on them itself. A value that matches
	// several records is refused; those items fall back to matching here and
	// updating the first, or every, match.
	var ambiguous []int
	run.sendBatches(merged, "create or update records", func(batch []airtableWrite) (map[string]any, error) {
		body := writeBody(batch, false)
		body["performUpsert"] = map[string]any{"fieldsToMergeOn": mergeOn}
		answer, err := run.call("create or update records", http.MethodPatch, "", nil, body)
		var refusal *airtableError
		if len(batch) == 1 && errors.As(err, &refusal) && refusal.status == http.StatusUnprocessableEntity &&
			strings.Contains(strings.ToLower(refusal.message), "more than one record") {
			ambiguous = append(ambiguous, batch[0].index)
			return map[string]any{"records": []any{nil}}, nil
		}
		return answer, err
	}, func(write airtableWrite, answered any) {
		if answered != nil {
			run.emitRecord(write, answered)
		}
	})
	if len(ambiguous) == 0 {
		return nil
	}
	var updates []airtableWrite
	for _, index := range ambiguous {
		if run.stopped() {
			return nil
		}
		all := boolValue(airtableOptions(run.resolved[index])["updateAllMatches"])
		writes, err := run.itemUpdates(index, all)
		if err != nil {
			run.fail(index, run.itemError(index, err))
			continue
		}
		updates = append(updates, writes...)
	}
	run.sendBatches(updates, "update records", func(batch []airtableWrite) (map[string]any, error) {
		return run.call("update records", http.MethodPatch, "", nil, writeBody(batch, true))
	}, run.emitRecord)
	return nil
}
