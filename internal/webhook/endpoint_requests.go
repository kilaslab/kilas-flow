package webhook

import (
	"net/http"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/repository"
)

// EndpointRequestRecorder receives one row for every request an API endpoint
// answered. Record is called on the request's goroutine after the answer is
// written, so it must not block: endpointlog.Writer queues and returns.
type EndpointRequestRecorder interface {
	Record(request repository.EndpointRequest)
}

// WithEndpointRequests keeps a log of the requests API endpoints answer.
func (handler *Handler) WithEndpointRequests(recorder EndpointRequestRecorder) *Handler {
	handler.endpointRequests = recorder
	return handler
}

// endpointTraceContext carries what a request's log row learns along the
// pipeline that the writer cannot see: the run it queued.
type endpointTraceContext struct{}

// endpointTrace is what the pipeline learns about a request that the record
// written after it needs. It travels as a pointer in the request's context,
// so a step that runs on a copy of the request (serveBinding runs on one the
// shutdown signal does not end) still writes to the same trace.
type endpointTrace struct {
	executionID string
	// keyPrefix is the verified endpoint key's prefix, never the secret.
	keyPrefix string
	// record writes the request's row once. An event stream has it written
	// when it opens: how long a caller listened is not how long the endpoint
	// took to answer.
	record func()
}

func noteEndpointExecution(r *http.Request, executionID string) {
	if trace, ok := r.Context().Value(endpointTraceContext{}).(*endpointTrace); ok {
		trace.executionID = executionID
	}
}

// noteEndpointAnswered has the request's row written now rather than when its
// response ends.
func noteEndpointAnswered(r *http.Request) {
	if trace, ok := r.Context().Value(endpointTraceContext{}).(*endpointTrace); ok && trace.record != nil {
		trace.record()
	}
}

// statusWriter remembers the status a response was sent with.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	// An informational status is followed by the real one.
	if w.status == 0 && status >= http.StatusOK {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(body)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// recordEndpointRequest hands the log one row for a finished request. Only
// what identifies the route and how it went is kept; nothing the caller sent.
//
// panicked marks a handler that is unwinding: its caller is about to be
// answered 500 by whatever recovers it, so the row says 500, not the empty
// 200 an unwritten status would read as.
func (handler *Handler) recordEndpointRequest(r *http.Request, binding repository.WebhookBinding, status *statusWriter, trace *endpointTrace, started time.Time, panicked bool) {
	code := status.status
	if panicked && code == 0 {
		code = http.StatusInternalServerError
	}
	if code == 0 {
		// Nothing was written. A caller that went away is told apart from a
		// handler that returned without answering, which net/http sends as an
		// empty 200.
		code = http.StatusOK
		if r.Context().Err() != nil {
			code = repository.StatusClientClosed
		}
	}
	pattern := binding.Route
	if binding.Endpoint != nil {
		pattern = binding.Endpoint.Pattern
	}
	request := repository.EndpointRequest{
		TenantID: binding.TenantID, WorkflowID: binding.WorkflowID, WorkflowVersionID: binding.WorkflowVersionID,
		NodeID: binding.NodeID, Method: strings.ToUpper(r.Method), Pattern: pattern, Status: code,
		DurationMS: time.Since(started).Milliseconds(), ExecutionID: trace.executionID, At: started.UTC(),
	}
	request.KeyPrefix = trace.keyPrefix
	if verified, ok := endpointKeyFrom(r); ok {
		request.KeyPrefix = verified.key.Prefix
	}
	handler.endpointRequests.Record(request)
}
