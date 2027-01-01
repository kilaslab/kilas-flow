package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// execTraceTimeoutDefault is how long `exec trace` watches a live feed before
// answering with what it has. It is the global --timeout's own default, stated
// here so the verb's contract does not depend on a flag elsewhere.
const execTraceTimeoutDefault = 30 * time.Second

// execVerbs are the observe verbs: the history of what ran, and the live feed
// of what is running.
func execVerbs() []Verb {
	return []Verb{
		{
			Path:      "exec list",
			NotBlank:  []string{"workflow"},
			Example:   `kilasflow exec list --workflow "$WORKFLOW_ID" --status failed --limit 10`,
			Operation: "list-executions",
			Summary:   "list executions, newest first (`--workflow`, `--status`, `--trigger`, `--custom-data`, `--environment`, `--started-after`, `--started-before`, `--limit`, `--cursor`)",
			Flags:     registerExecListFlags,
			Choices:   map[string]Choice{"status": choice(executionStatuses...), "environment": choice(environments...)},
			Run:       runExecList,
			Human:     humanResourceList("id", "status", "workflowId", "startedAt", "durationMs"),
		},
		{
			Path:      "exec get",
			Example:   `kilasflow exec get "$EXECUTION_ID"`,
			Operation: "get-execution",
			Summary:   "read one execution, with its node-run trace (`--no-data` or `--max-data` for a run with much data)",
			Args:      []Arg{arg("execution id")},
			Flags:     registerExecGetFlags,
			Run:       runExecGet,
			Human:     humanExecution,
		},
		{
			Path:      "exec cancel",
			Example:   `kilasflow exec cancel "$EXECUTION_ID"`,
			Operation: "cancel-execution",
			Summary:   "request cancellation of a queued or running execution",
			Args:      []Arg{arg("execution id")},
			Run:       runExecCancel,
			Human:     humanExecution,
		},
		{
			Path:      "exec retry",
			Example:   `kilasflow exec retry "$EXECUTION_ID" --quiet`,
			Operation: "retry-execution",
			Summary:   "start a fresh execution of the same workflow, input and trigger as one that finished (`--current-revision` runs the workflow's newest revision)",
			Args:      []Arg{arg("execution id")},
			Flags:     registerExecRetryFlags,
			Run:       runExecRetry,
			Human:     humanExecution,
		},
		{
			Path:      "exec delete",
			Example:   `kilasflow exec delete "$EXECUTION_ID" --yes`,
			Operation: "delete-execution",
			Summary:   "delete a finished execution with its trace and stored payloads (guarded)",
			Args:      []Arg{arg("execution id")},
			Guarded:   true,
			Refusal:   "deletes an execution and its trace for good",
			Run:       runExecDelete,
			Human:     humanDeletion,
		},
		{
			Path:      "exec trace",
			Example:   `kilasflow exec trace "$EXECUTION_ID" --json`,
			Operation: "stream-execution-events",
			Summary:   "collect an execution's events into one envelope, stopping at its outcome",
			Args:      []Arg{arg("execution id")},
			Flags:     registerStreamFlags,
			Run:       runExecTrace,
			Human:     humanTrace,
		},
		{
			Path:      "exec tail",
			Example:   `kilasflow exec tail "$EXECUTION_ID"`,
			Operation: "stream-execution-events",
			Summary:   "stream an execution's events as they arrive (one object per line; the documented exception)",
			Args:      []Arg{arg("execution id")},
			Flags:     registerStreamFlags,
			Run:       runExecTail,
		},
	}
}

// executionStatuses are the states an execution is listed in, which is what
// `--status` filters on. The CLI may not import the server's execution package,
// so they are spelled here, and TestExecutionStatusesMatchTheEngine holds them
// to the engine's own constants.
var executionStatuses = []string{"queued", "running", "cancelling", "waiting", "succeeded", "failed", "cancelled"}

// execListFlags are the filters the execution listing takes.
type execListFlags struct {
	workflow string
	statuses stringListFlag
	trigger  string
	// customData are key=value pairs, or a bare key for any value.
	customData stringListFlag
	// startedAfter and startedBefore are RFC 3339 times, passed through as
	// written: the server parses them and names the flag's query parameter in
	// its refusal.
	startedAfter  string
	startedBefore string
	limit         int
	cursor        string
	environmentFlag
}

// registerExecListFlags attaches the listing's filters.
func registerExecListFlags(fs *flag.FlagSet) any {
	flags := &execListFlags{}
	fs.StringVar(&flags.workflow, "workflow", "", "only executions of this workflow")
	fs.Var(&flags.statuses, "status", "only executions in this status (repeatable)")
	fs.StringVar(&flags.trigger, "trigger", "", "only executions started by this trigger")
	flags.register(fs, "only runs of this side: production or staging (both when left out)")
	fs.Var(&flags.customData, "custom-data", "only executions with this custom data: key=value, or a key alone for any value (repeatable; all must match)")
	fs.StringVar(&flags.startedAfter, "started-after", "", "only executions that started at or after this RFC 3339 time")
	fs.StringVar(&flags.startedBefore, "started-before", "", "only executions that started before this RFC 3339 time")
	fs.IntVar(&flags.limit, "limit", 0, "maximum executions to return (server default when 0)")
	fs.StringVar(&flags.cursor, "cursor", "", "opaque cursor from a previous page")

	return flags
}

// query renders the listing's filters, omitting what the caller did not set.
func (f *execListFlags) query() url.Values {
	query := url.Values{}
	if strings.TrimSpace(f.workflow) != "" {
		query.Set("workflowId", f.workflow)
	}
	for _, status := range f.statuses {
		query.Add("status", status)
	}
	if strings.TrimSpace(f.trigger) != "" {
		query.Set("trigger", f.trigger)
	}
	f.addTo(query)
	for _, pair := range f.customData {
		query.Add("customData", pair)
	}
	if strings.TrimSpace(f.startedAfter) != "" {
		query.Set("startedAfter", strings.TrimSpace(f.startedAfter))
	}
	if strings.TrimSpace(f.startedBefore) != "" {
		query.Set("startedBefore", strings.TrimSpace(f.startedBefore))
	}
	if f.limit > 0 {
		query.Set("limit", strconv.Itoa(f.limit))
	}
	if strings.TrimSpace(f.cursor) != "" {
		query.Set("cursor", f.cursor)
	}

	return query
}

// execGetFlags choose how much of a run's data comes along.
type execGetFlags struct {
	noData  bool
	maxData int64
}

// registerExecGetFlags attaches --no-data and --max-data.
func registerExecGetFlags(fs *flag.FlagSet) any {
	flags := &execGetFlags{}
	fs.BoolVar(&flags.noData, "no-data", false, "leave out what the run and its steps took in and gave out")
	fs.Int64Var(&flags.maxData, "max-data", 0, "at most this many bytes of data; the largest inputs and outputs are left out first, and omitted says which (0 reads all of it)")

	return flags
}

// execRetryFlags choose which revision a retry runs.
type execRetryFlags struct {
	currentRevision bool
}

// registerExecRetryFlags attaches --current-revision.
func registerExecRetryFlags(fs *flag.FlagSet) any {
	flags := &execRetryFlags{}
	fs.BoolVar(&flags.currentRevision, "current-revision", false, "run the workflow's newest revision instead of the one the execution ran")

	return flags
}

// streamFlags are what both streaming verbs take.
type streamFlags struct {
	from uint64
}

// registerStreamFlags attaches --from.
func registerStreamFlags(fs *flag.FlagSet) any {
	flags := &streamFlags{}
	fs.Uint64Var(&flags.from, "from", 0, "resume after this event id, from a previous trace's lastEventId")

	return flags
}

// stringListFlag collects a repeatable string flag in the order it was given.
type stringListFlag []string

// String renders the flag as it would be written on a command line.
func (f *stringListFlag) String() string { return strings.Join(*f, ",") }

// Set records one value.
func (f *stringListFlag) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("a value is required")
	}
	*f = append(*f, value)

	return nil
}

// runExecList reads one page of execution history.
func runExecList(ctx *Context, args []string) error {
	if err := refusePositional(args, "exec list"); err != nil {
		return err
	}

	flags, ok := ctx.VerbFlags.(*execListFlags)
	if !ok {
		return usageError("the exec list verb was registered without its flags")
	}

	list, err := ctx.listPage("/executions", flags.query())
	if err != nil {
		return err
	}

	return listPageResult(ctx, list)
}

// runExecGet reads one execution.
func runExecGet(ctx *Context, args []string) error {
	id, err := requireOneID(args, "execution id")
	if err != nil {
		return err
	}

	flags, err := verbFlags[execGetFlags](ctx)
	if err != nil {
		return err
	}
	if flags.maxData < 0 {
		return usageError("--max-data takes a number of bytes, 0 or more")
	}
	if flags.noData && flags.maxData > 0 {
		return usageError("--no-data leaves out all the data, so --max-data has nothing to limit: pass one of them")
	}

	var record json.RawMessage
	if flags.maxData > 0 {
		record, _, err = readExecutionWith(ctx, id, url.Values{"maxDataBytes": {strconv.FormatInt(flags.maxData, 10)}})
	} else {
		record, _, err = readExecution(ctx, id, !flags.noData)
	}
	if err != nil {
		return err
	}
	ctx.Data, ctx.Primary = jsonOrText(record), id

	return nil
}

// runExecCancel asks the server to stop a run.
//
// It is not a guarded verb: cancelling a run stops work rather than publishing
// or destroying anything, and the answer is 202 because the server has accepted
// the request, not because the run has stopped.
func runExecCancel(ctx *Context, args []string) error {
	id, err := requireOneID(args, "execution id")
	if err != nil {
		return err
	}

	return ctx.readResource(http.MethodPost, "/executions/"+url.PathEscape(id)+"/cancel", nil, id)
}

// runExecRetry starts a fresh execution from a finished one.
//
// It is not a guarded verb: a retry spends a run rather than publishing or
// destroying anything, and the server refuses one that is still running with
// 409 — which the exit contract maps to exit 5, "re-read, then decide".
func runExecRetry(ctx *Context, args []string) error {
	id, err := requireOneID(args, "execution id")
	if err != nil {
		return err
	}

	flags, ok := ctx.VerbFlags.(*execRetryFlags)
	if !ok {
		return usageError("the exec retry verb was registered without its flags")
	}

	// No body by default: the operation reads the workflow, the input and the
	// trigger from the execution it copies. The one thing a caller chooses is
	// the revision, and only that choice is sent.
	var body []byte
	if flags.currentRevision {
		body = []byte(`{"useCurrentRevision":true}`)
	}
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodPost,
		apiPath("/executions/"+url.PathEscape(id)+"/retry"), nil, nil, body)
	if err != nil {
		return err
	}

	ctx.Data = jsonOrText(resp.Body)
	// The new execution's own id, so a --quiet caller pipes the run it just
	// started rather than the one it retried.
	ctx.Primary = locationID(resp.Header.Get("Location"))
	if ctx.Primary == "" {
		ctx.Primary = fieldValue(resp.Body, "id")
	}

	return nil
}

// runExecDelete removes one finished execution.
//
// It is a guarded verb: the trace and the payloads the run stored are gone for
// good, and nothing reads them back. The server refuses a run that has not
// finished with 409 — cancel it first — and refuses every scoped token.
func runExecDelete(ctx *Context, args []string) error {
	id, err := requireOneID(args, "execution id")
	if err != nil {
		return err
	}

	return ctx.deleteResource("/executions/"+url.PathEscape(id), id)
}

// tracePayload is one collected trace.
type tracePayload struct {
	ExecutionID string        `json:"executionId"`
	Events      []streamEvent `json:"events"`
	Terminal    bool          `json:"terminal"`
	LastEventID uint64        `json:"lastEventId"`
	// Truncated says the trace does not hold every event after --from: the
	// server marked a frame, or the ids skip. The execution's node runs
	// (`exec get`) are then the complete record.
	Truncated bool `json:"truncated"`
}

// runExecTrace collects an execution's feed into one envelope.
//
// The deadline is not a failure here: a run that is still going when the trace
// ends answers with terminal:false and the id to resume from, which is a fact
// about the run rather than an error in the call. `exec tail` is the verb that
// reports "still running" in its exit code, because it has no envelope to say
// it in.
func runExecTrace(ctx *Context, args []string) error {
	id, err := requireOneID(args, "execution id")
	if err != nil {
		return err
	}
	flags, ok := ctx.VerbFlags.(*streamFlags)
	if !ok {
		return usageError("the exec trace verb was registered without its flags")
	}

	deadline := execTraceTimeoutDefault
	if ctx.Flags.wasProvided("timeout") {
		deadline = ctx.Flags.Timeout
	}
	cancel := ctx.bound(deadline)
	defer cancel()

	payload := tracePayload{ExecutionID: id, Events: []streamEvent{}}
	// The feed numbers an execution's events one apart, so the next id is
	// known in advance; a frame that skips past it means events were lost.
	next := flags.from + 1
	terminal, err := ctx.stream("/executions/"+url.PathEscape(id)+"/events", nil, resumeHeader(flags.from),
		func(event streamEvent) bool {
			payload.Events = append(payload.Events, event)
			payload.LastEventID = event.ID
			if event.Truncated || (event.ID != 0 && event.ID != next) {
				payload.Truncated = true
			}
			if event.ID != 0 {
				next = event.ID + 1
			}

			return true
		})
	payload.Terminal = terminal

	if err != nil && !ctx.deadlineExceeded() {
		return err
	}

	ctx.Data = payload
	ctx.Primary = id

	return nil
}

// runExecTail streams an execution's feed as it arrives.
//
// This is one of the documented exceptions to the one-envelope rule: an
// envelope cannot be written until the run ends, and the point of tailing is to
// see events before that. Each event is one JSON object per line in JSON mode
// and one line of text otherwise.
func runExecTail(ctx *Context, args []string) error {
	id, err := requireOneID(args, "execution id")
	if err != nil {
		return err
	}
	flags, ok := ctx.VerbFlags.(*streamFlags)
	if !ok {
		return usageError("the exec tail verb was registered without its flags")
	}

	// No --timeout means no deadline: tailing is what a caller does when a run
	// is long, and cutting it off after the thirty seconds that bound every
	// other verb would make the verb useless for its one purpose. --timeout 0
	// says the same thing explicitly.
	deadline := time.Duration(0)
	if ctx.Flags.wasProvided("timeout") {
		deadline = ctx.Flags.Timeout
	}
	cancel := ctx.bound(deadline)
	defer cancel()

	writer := stdout(ctx.Env)
	ctx.Streamed = true

	jsonMode := resolveMode(ctx.Flags, ctx.Env.TTY) == modeJSON
	terminal, err := ctx.stream("/executions/"+url.PathEscape(id)+"/events", nil, resumeHeader(flags.from),
		func(event streamEvent) bool {
			if writeErr := writeStreamEvent(writer, event, jsonMode); writeErr != nil {
				return false
			}

			return true
		})

	switch {
	case err != nil && !ctx.deadlineExceeded():
		return err
	case terminal:
		return nil
	case ctx.deadlineExceeded():
		return &ExitError{
			Code:    ExitNotReady,
			ErrCode: "timeout",
			Message: "execution " + id + " had not finished within " + deadline.String(),
			Next:    "tail it again to keep watching: `kilasflow exec tail " + id + "`",
		}
	default:
		// The server closed the feed without an outcome: the run is not over,
		// so the caller should come back rather than believe it finished.
		return &ExitError{
			Code:    ExitNotReady,
			ErrCode: "stream_closed",
			Message: "the event feed for execution " + id + " closed before the run finished",
			Next:    "tail it again to keep watching: `kilasflow exec tail " + id + "`",
		}
	}
}

// resumeHeader asks the server to resume after an event id.
//
// The Last-Event-ID header is the standard way to resume an event stream and
// the one the API reads first, so a caller that has a previous trace's
// lastEventId does not lose the events in between.
func resumeHeader(from uint64) http.Header {
	header := http.Header{}
	if from > 0 {
		header.Set("Last-Event-ID", strconv.FormatUint(from, 10))
	}

	return header
}

// writeStreamEvent writes one frame of a tailed stream.
func writeStreamEvent(w io.Writer, event streamEvent, jsonMode bool) error {
	var line string
	if jsonMode {
		encoded, err := json.Marshal(event)
		if err != nil {
			return outputWriteError("could not render an event: %v", err)
		}
		line = string(encoded)
	} else {
		line = humanEventLine(event)
	}

	if _, err := fmt.Fprintln(w, line); err != nil {
		return outputWriteError("could not write an event: %v", err)
	}

	return nil
}

// humanEventLine renders one event for a terminal: its name, the node it
// belongs to when it has one, the status it reports, and, for the event that
// ends a failed run, why it failed.
//
// Only execution.failed carries a reason: its data is the run's error, where a
// node.failed event's data is the node's output.
func humanEventLine(event streamEvent) string {
	var payload struct {
		NodeID string          `json:"nodeId"`
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	_ = json.Unmarshal(event.Data, &payload)

	line := event.Name
	if payload.NodeID != "" {
		line += " node=" + payload.NodeID
	}
	if payload.Status != "" {
		line += " status=" + payload.Status
	}
	if event.Name == executionFailedEvent {
		if reason := errorMessage(payload.Data); reason != "" {
			line += " error=" + strconv.Quote(reason)
		}
	}

	return line
}

// executionFailedEvent is the event that ends a failed run.
const executionFailedEvent = "execution.failed"

// executionRecord is the part of an execution the human views and the
// execution_failed message read.
type executionRecord struct {
	ID         string          `json:"id"`
	WorkflowID string          `json:"workflowId"`
	Status     string          `json:"status"`
	Trigger    string          `json:"trigger"`
	StartedAt  string          `json:"startedAt"`
	CreatedAt  string          `json:"createdAt"`
	FinishedAt string          `json:"finishedAt"`
	DurationMs *int64          `json:"durationMs"`
	Error      json.RawMessage `json:"error"`
	NodeRuns   []nodeRunRecord `json:"nodeRuns"`
}

// nodeRunRecord is one node run of an execution's trace.
type nodeRunRecord struct {
	NodeID     string          `json:"nodeId"`
	Attempt    int             `json:"attempt"`
	RunIndex   int             `json:"runIndex"`
	Status     string          `json:"status"`
	Error      json.RawMessage `json:"error"`
	StartedAt  string          `json:"startedAt"`
	FinishedAt string          `json:"finishedAt"`
}

// failure is why a run ended badly: the first node run that failed and what it
// said. A run that failed with no failed node run (one refused before it
// reached the graph) answers with the record's own error and no node.
func (record executionRecord) failure() (nodeID, reason string) {
	for _, run := range record.NodeRuns {
		if run.Status == "failed" {
			return run.NodeID, errorMessage(run.Error)
		}
	}

	return "", errorMessage(record.Error)
}

// errorMessage reads the sentence out of a stored error, which the engine
// writes as {"code","message"}. Any other shape is shown as it is rather than
// dropped, because a reason in an unexpected shape is still the reason.
func errorMessage(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}

	var structured struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &structured) == nil && structured.Message != "" {
		return structured.Message
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}

	return trimmed
}

// elapsed renders the time between two RFC 3339 instants, or "-" when either
// is absent or unreadable: a run that has not finished has no duration yet.
func elapsed(startedAt, finishedAt string) string {
	started, err := time.Parse(time.RFC3339Nano, startedAt)
	if err != nil {
		return "-"
	}
	finished, err := time.Parse(time.RFC3339Nano, finishedAt)
	if err != nil {
		return "-"
	}

	return strconv.FormatInt(finished.Sub(started).Milliseconds(), 10) + "ms"
}

// humanExecution prints an execution as the lines a person needs to decide what
// to do next. It renders both shapes the run and exec verbs return: the request
// the server accepted, and the record of a run that finished. A record that
// carries an error says so and names the node that failed, and one that carries
// node runs lists them with how long each took.
func humanExecution(w io.Writer, data any) {
	raw, ok := data.(json.RawMessage)
	if !ok {
		printJSONValue(w, data)

		return
	}

	var record executionRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		printJSONValue(w, raw)

		return
	}

	// The record of one execution carries its two instants and no duration;
	// a summary carries the duration. Either way the line is filled.
	duration := elapsed(record.StartedAt, record.FinishedAt)
	if record.DurationMs != nil {
		duration = strconv.FormatInt(*record.DurationMs, 10) + "ms"
	}

	started := record.StartedAt
	if started == "" {
		// A queued request has not started yet; when it was accepted is the
		// closest thing to a time that exists.
		started = record.CreatedAt
	}

	pairs := [][2]string{
		{"id", record.ID},
		{"workflow", record.WorkflowID},
		{"status", record.Status},
		{"trigger", record.Trigger},
		{"started", started},
		{"finished", record.FinishedAt},
		{"duration", duration},
	}
	if reason := errorMessage(record.Error); reason != "" {
		pairs = append(pairs, [2]string{"error", reason})
	}
	if nodeID, reason := record.failure(); nodeID != "" {
		pairs = append(pairs, [2]string{"failed node", nodeID + ": " + reason})
	}
	printKV(w, pairs)

	if len(record.NodeRuns) == 0 {
		return
	}

	rows := make([][]string, 0, len(record.NodeRuns))
	for _, run := range record.NodeRuns {
		rows = append(rows, []string{
			run.NodeID,
			strconv.Itoa(run.RunIndex),
			strconv.Itoa(run.Attempt),
			run.Status,
			elapsed(run.StartedAt, run.FinishedAt),
			errorMessage(run.Error),
		})
	}
	fmt.Fprintln(w)
	printTable(w, []string{"node", "run", "attempt", "status", "duration", "error"}, rows)
}

// humanTrace prints a collected trace as one line per event.
func humanTrace(w io.Writer, data any) {
	payload, ok := data.(tracePayload)
	if !ok {
		printJSONValue(w, data)

		return
	}

	failed := false
	for _, event := range payload.Events {
		fmt.Fprintln(w, humanEventLine(event))
		failed = failed || event.Name == executionFailedEvent
	}
	if failed {
		fmt.Fprintf(w, "the run failed; `kilasflow exec get %s` shows each node run and its error\n", payload.ExecutionID)
	}
	if payload.Truncated {
		fmt.Fprintln(w, "some events were not delivered; `exec get` has the complete node runs")
	}
	if !payload.Terminal {
		fmt.Fprintf(w, "the run had not finished; resume with --from %d\n", payload.LastEventID)
	}
}
