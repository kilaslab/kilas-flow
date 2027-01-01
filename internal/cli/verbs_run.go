package cli

import (
	"encoding/json"
	"flag"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// runWaitDefault is how long `run --wait` watches before giving up when the
// caller names no deadline of its own. It is longer than the default --timeout
// on purpose: waiting for a run is the one thing this CLI does that is expected
// to take minutes, and an agent that wants a shorter leash passes --timeout.
const runWaitDefault = 5 * time.Minute

// runPollDefault is how often a waited-for execution is read back. It is a
// read of one row, so polling it twice a second is cheaper than the request
// that started the run.
const runPollDefault = 500 * time.Millisecond

// runTerminalStatuses are the statuses a waited-for run can end in.
//
// The names are the wire values, not the server's Go constants: the CLI talks
// to whatever server the caller points it at, and importing the server's types
// to compare strings would tie the two together for no gain. `cancelling` and
// `waiting` are deliberately absent — a cancellation that has been requested is
// not a cancellation that happened, and a run waiting on an external resume has
// not finished.
var runTerminalStatuses = map[string]bool{
	"succeeded": true,
	"failed":    true,
	"cancelled": true,
}

// runVerbs is the one verb that starts work rather than reading it.
func runVerbs() []Verb {
	return []Verb{
		{
			Path:      "run",
			NotBlank:  []string{"trigger", "revision", "idempotency-key", "destination-node", "destination-mode"},
			Example:   `kilasflow run "$WORKFLOW_ID" --input '{"n":1}' --trigger manual`,
			Operation: "run-workflow",
			Summary:   "start a workflow run (`--wait` to watch it finish)",
			Args:      []Arg{arg("workflow id")},
			Flags:     registerRunFlags,
			Choices:   map[string]Choice{"destination-mode": choice(destinationModes...)},
			Run:       runWorkflow,
			Human:     humanExecution,
		},
	}
}

// runFlags are the run verb's own parameters.
type runFlags struct {
	input     string
	inputFile string
	trigger   string
	revision  string
	wait      bool
	poll      time.Duration
	key       string
	// destination and destinationMode say how far to run, and test marks the
	// run as a test run.
	destination     string
	destinationMode string
	test            bool
}

// destinationModes are the values of --destination-mode.
var destinationModes = []string{"inclusive", "exclusive"}

// registerDestinationFlags attaches what a run and a draft run share: how far
// to go, and that it is a test.
func registerDestinationFlags(fs *flag.FlagSet, flags *runFlags) {
	fs.StringVar(&flags.destination, "destination-node", "", "run only up to this node; without --input and --trigger it starts as the last manual run did")
	fs.StringVar(&flags.destinationMode, "destination-mode", "", "with --destination-node: inclusive (the default) runs that node, exclusive stops before it")
	fs.BoolVar(&flags.test, "test", false, "mark the run as a test run")
}

// destinationOf reads the two destination flags together.
func (f *runFlags) destinationOf() (node, mode string, err error) {
	node, mode = strings.TrimSpace(f.destination), strings.TrimSpace(f.destinationMode)
	if mode != "" && node == "" {
		return "", "", usageError("--destination-mode says how to treat --destination-node: pass that too")
	}

	return node, mode, nil
}

// registerRunFlags attaches the run parameters.
//
// --timeout stays the global flag it already is: the deadline for this
// invocation. For `run` that deadline is the wait, and its default is raised to
// five minutes when the caller does not name one.
func registerRunFlags(fs *flag.FlagSet) any {
	flags := &runFlags{}
	fs.StringVar(&flags.input, "input", "", "manual-run input: a JSON object, or @<file>")
	fs.StringVar(&flags.inputFile, "input-file", "", "read the input from a file, or - for stdin")
	fs.StringVar(&flags.trigger, "trigger", "", "trigger node to start from; omit to run every trigger")
	fs.StringVar(&flags.revision, "revision", "", "run this revision of the workflow instead of the latest saved one")
	fs.BoolVar(&flags.wait, "wait", false, "watch the run until it reaches a terminal state")
	durationFlag(fs, &flags.poll, "poll", runPollDefault, "how often to read a waited-for execution back")
	registerDestinationFlags(fs, flags)
	registerIdempotencyFlag(fs, &flags.key)

	return flags
}

// runWorkflow starts a run and, when asked, waits for it.
func runWorkflow(ctx *Context, args []string) error {
	id, err := requireOneID(args, "workflow id")
	if err != nil {
		return err
	}

	flags, ok := ctx.VerbFlags.(*runFlags)
	if !ok {
		return usageError("the run verb was registered without its flags")
	}

	body, err := flags.request(ctx)
	if err != nil {
		return err
	}

	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodPost,
		apiPath("/workflows/"+url.PathEscape(id)+"/run"), nil, idempotencyHeader(flags.key), body)
	if err != nil {
		return err
	}

	executionID := fieldValue(resp.Body, "id")
	ctx.Primary = executionID

	if !flags.wait {
		ctx.Data = jsonOrText(resp.Body)

		return nil
	}

	return waitForRun(ctx, flags, executionID)
}

// waitForRun watches one execution until it ends, the deadline passes, or the
// server stops answering.
func waitForRun(ctx *Context, flags *runFlags, executionID string) error {
	// The id goes out before the first poll, so a pipeline that traps it can
	// still find the run even when this process is interrupted mid-wait. It is
	// the whole of a --quiet invocation's output, so no envelope follows it.
	if ctx.Flags.Quiet && !ctx.Flags.JSON {
		if _, err := stdout(ctx.Env).Write([]byte(executionID + "\n")); err != nil {
			return outputWriteError("could not write the execution id: %v", err)
		}
		ctx.Streamed = true
	}

	deadline := runWaitDefault
	if ctx.Flags.wasProvided("timeout") {
		deadline = ctx.Flags.Timeout
	}
	cancel := ctx.bound(deadline)
	defer cancel()

	poll := flags.poll
	if poll <= 0 {
		poll = runPollDefault
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	for {
		record, status, err := readExecution(ctx, executionID, false)
		if err == nil && runTerminalStatuses[status] {
			// It has ended, so its data is read now, once.
			record, status, err = readExecution(ctx, executionID, true)
		}
		switch {
		case err == nil && status == "succeeded":
			ctx.Data = jsonOrText(record)

			return nil
		case err == nil && runTerminalStatuses[status]:
			return executionFailed(executionID, status, record)
		case err != nil && ctx.deadlineExceeded():
			return runTimedOut(executionID, deadline)
		case err != nil:
			return err
		}

		select {
		case <-ctx.Ctx.Done():
			return runTimedOut(executionID, deadline)
		case <-ticker.C:
		}
	}
}

// readExecution reads one execution record back, with what the run and its
// steps took in and gave out, or without. Data that is too much to read here is
// left out, with a warning that says so.
func readExecution(ctx *Context, executionID string, withData bool) (json.RawMessage, string, error) {
	var query url.Values
	if !withData {
		query = url.Values{"data": {"false"}}
	}
	record, status, err := readExecutionWith(ctx, executionID, query)
	if withData && tooLarge(err) {
		ctx.Warnings = append(ctx.Warnings, "the data of this run is too much to read here, so only its steps are shown")

		return readExecution(ctx, executionID, false)
	}

	return record, status, err
}

func readExecutionWith(ctx *Context, executionID string, query url.Values) (json.RawMessage, string, error) {
	resp, err := ctx.Client.Do(ctx.Ctx, http.MethodGet, apiPath("/executions/"+url.PathEscape(executionID)), query, nil, nil)
	if err != nil {
		return nil, "", err
	}

	return json.RawMessage(resp.Body), fieldValue(resp.Body, "status"), nil
}

// executionFailed is the failure a run that ended badly produces.
//
// It exits non-zero rather than reporting ok:true with a failed status: a
// pipeline that ran `kilasflow run --wait` asked a question and the answer is
// "no", and an exit code of zero would make every `&&` chain continue past a
// failed run. The record travels in error.detail.execution, so a caller that
// wants to know why does not have to ask again, and the message names the first
// node that failed and what it said, so a caller that reads only the message
// still learns the reason.
func executionFailed(executionID, status string, record json.RawMessage) *ExitError {
	message := "execution " + executionID + " " + status
	var parsed executionRecord
	if json.Unmarshal(record, &parsed) == nil {
		nodeID, reason := parsed.failure()
		switch {
		case nodeID != "" && reason != "":
			message += " at node " + strconv.Quote(nodeID) + ": " + reason
		case nodeID != "":
			message += " at node " + strconv.Quote(nodeID)
		case reason != "":
			message += ": " + reason
		}
	}

	return &ExitError{
		Code:    ExitFailure,
		ErrCode: "execution_failed",
		Message: message,
		Next: "read its node runs with `kilasflow exec get " + executionID + "`; `kilasflow exec retry " +
			executionID + "` runs it again",
		Execution: record,
	}
}

// runTimedOut is the failure of a run that had not finished in time.
func runTimedOut(executionID string, deadline time.Duration) *ExitError {
	return &ExitError{
		Code:    ExitFailure,
		ErrCode: "timeout",
		Message: "execution " + executionID + " did not finish within " + deadline.String(),
		Next:    "keep watching it with `kilasflow exec get " + executionID + "`",
	}
}

// request builds the run body.
//
// The input is checked for being JSON before it is sent: the API carries it as
// a raw JSON value, so a malformed one is a 422 the caller would have to read
// a problem document to understand.
func (f *runFlags) request(ctx *Context) ([]byte, error) {
	input, err := f.inputJSON(ctx)
	if err != nil {
		return nil, err
	}

	trigger := strings.TrimSpace(f.trigger)
	revision := strings.TrimSpace(f.revision)
	destination, mode, err := f.destinationOf()
	if err != nil {
		return nil, err
	}
	if len(input) == 0 && trigger == "" && revision == "" && destination == "" && !f.test {
		// Nothing to say: the API reads an absent body as "every trigger, no
		// input, the active revision", which is what a bare `run` means.
		return nil, nil
	}

	body := struct {
		Input             json.RawMessage `json:"input,omitempty"`
		TriggerNodeID     string          `json:"triggerNodeId,omitempty"`
		WorkflowVersionID string          `json:"workflowVersionId,omitempty"`
		DestinationNodeID string          `json:"destinationNodeId,omitempty"`
		DestinationMode   string          `json:"destinationMode,omitempty"`
		Test              bool            `json:"test,omitempty"`
	}{
		Input: input, TriggerNodeID: trigger, WorkflowVersionID: revision,
		DestinationNodeID: destination, DestinationMode: mode, Test: f.test,
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, usageError("could not render the run request: %v", err)
	}

	return encoded, nil
}

// inputJSON resolves --input and --input-file into the raw JSON value to send.
func (f *runFlags) inputJSON(ctx *Context) (json.RawMessage, error) {
	switch {
	case f.input != "" && f.inputFile != "":
		return nil, usageError("--input and --input-file are mutually exclusive")
	case f.inputFile != "":
		raw, err := readDocument(ctx.Env.localFS(), f.inputFile, ctx.Env.Stdin)
		if err != nil {
			return nil, err
		}

		return raw, nil
	case f.input == "":
		return nil, nil
	case strings.HasPrefix(f.input, "@"):
		raw, err := readDocument(ctx.Env.localFS(), strings.TrimPrefix(f.input, "@"), ctx.Env.Stdin)
		if err != nil {
			return nil, err
		}

		return raw, nil
	default:
		if !json.Valid([]byte(f.input)) {
			return nil, usageError("--input is not valid JSON: %s", f.input)
		}

		return json.RawMessage(f.input), nil
	}
}
