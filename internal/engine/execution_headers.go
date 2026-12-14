package engine

import (
	"net/http"
	"strconv"
)

// The execution headers every pack request carries (FEAT-mh4e8g): the dry-run
// contract for host APIs. A host whose product a node pack calls reads them to
// tell an editor's trial from real traffic, and to tie a call back to the run
// that made it.
const (
	// HeaderExecutionID names the execution that made the request.
	HeaderExecutionID = "X-KilasFlow-Execution-Id"
	// HeaderExecutionMode is the execution's trigger: manual, webhook,
	// schedule, subworkflow and so on, the value $execution.mode reads.
	HeaderExecutionMode = "X-KilasFlow-Execution-Mode"
	// HeaderExecutionTest is "true" for a run its caller marked as a trial and
	// "false" otherwise, the value $execution.test reads.
	HeaderExecutionTest = "X-KilasFlow-Execution-Test"
)

// SetExecutionHeaders stamps the execution headers onto an outgoing pack
// request. It runs after the pack's own headers are applied, so a pack cannot
// claim a run is a test when it is not, or the other way round. A request
// made outside an execution (an ID of "") carries none.
func SetExecutionHeaders(header http.Header, execution ExecutionContext) {
	if execution.ID == "" {
		return
	}
	header.Set(HeaderExecutionID, execution.ID)
	header.Set(HeaderExecutionMode, execution.Mode)
	header.Set(HeaderExecutionTest, strconv.FormatBool(execution.Test))
}
