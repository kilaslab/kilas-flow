package webhook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/eventstream"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// eventStreamTimes is how long the parts of an event stream take.
type eventStreamTimes struct {
	// lifetime is the longest a connection stays open. The browser then opens
	// it again by itself, and the workflow checks its caller again.
	lifetime time.Duration
	// keepAlive is how often a quiet stream sends a comment.
	keepAlive time.Duration
	// write is how long a caller may take to accept what is sent.
	write time.Duration
	// retry is how long a browser waits before it connects again, half as much
	// again for some, so that those a restart cut off do not all come back at
	// once.
	retry time.Duration
}

var defaultEventStreamTimes = eventStreamTimes{
	lifetime: time.Hour, keepAlive: streamKeepAlive, write: 15 * time.Second, retry: 2 * time.Second,
}

// heldStream is the event stream a request's workflow answered with, until the
// pipeline that ran the workflow has returned.
//
// The pipeline holds the request's body, its item and its place among the
// uploads. An answer is over in a moment and a stream lasts for an hour, so what
// is opened from inside it would keep all of that for as long.
type heldStream struct {
	w        http.ResponseWriter
	response *nodeResponse
	lifetime time.Duration
}

type heldStreamContext struct{}

// serveBinding answers a request to a found binding, and stays with a caller
// whose answer is an event stream.
//
// r is the request as the server handed it over: its context ends when the
// client leaves or the server starts to stop.
func (handler *Handler) serveBinding(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, params map[string]any) {
	held := &heldStream{}
	handler.answerBinding(w, r.WithContext(context.WithValue(r.Context(), heldStreamContext{}, held)), binding, params)
	if held.response != nil {
		if binding.Staging {
			held.response.channel = eventstream.StagingChannel(held.response.channel)
		}
		handler.serveEventStream(r, binding.TenantID, held)
	}
}

// openEventStream leaves a stream for serveBinding to open. r is the request the
// answer is for.
func (handler *Handler) openEventStream(w http.ResponseWriter, r *http.Request, tenantID, executionID string, response nodeResponse) {
	held, found := r.Context().Value(heldStreamContext{}).(*heldStream)
	if !found {
		problem(w, http.StatusInternalServerError, streamMisplacedDetail)
		return
	}
	lifetime := handler.streamTimes.lifetime
	if kept, ok := w.(*keptAnswer); ok {
		// Held back until it is whole, the stream would never go out.
		w = kept.to
		if kept.replayed {
			// The run let its caller in once, and a repeat does not ask it
			// again. So the repeat has what is left of that stream's time.
			record, err := handler.runHead(r.Context(), repository.TenantScope{ID: tenantID}, executionID)
			if err != nil {
				handler.logger.Error("the run behind a repeated event stream could not be read", "execution", executionID, "error", err)
				problem(w, http.StatusServiceUnavailable, streamsUnavailableDetail)
				return
			}
			if lifetime -= time.Since(record.StartedAt); lifetime <= 0 {
				codedProblem(w, http.StatusConflict, idempotencyStreamOverCode,
					"This Idempotency-Key opened an event stream whose time is over. Send a new key to open another.")
				return
			}
		}
		w = kept.pass()
	}
	// Its listen holds the request of the pipeline.
	response.listen = nil
	held.w, held.response, held.lifetime = w, &response, lifetime
}

// streamMisplacedDetail answers where no connection can stay open: a form's page.
const streamMisplacedDetail = "The workflow answered with an event stream, which cannot be opened here."

const streamsUnavailableDetail = "The workflow answered with an event stream, but this server cannot open one right now."

// WithEventStreams lets a Respond to Webhook node answer with an event stream.
func (handler *Handler) WithEventStreams(hub *eventstream.Hub) *Handler {
	handler.streams = hub
	return handler
}

// serveEventStream keeps a caller connected to the channel its workflow named,
// and sends what is published to it until the caller leaves, the server stops
// or the stream has lived long enough.
//
// The caller is told that the stream is open only once it has its place on the
// channel. From then on it misses nothing: a page that loads the current state
// when it is told so, and then applies the events, is never behind.
//
// r is the request as the server handed it over, whose context ends with the
// stop: like a run's live events, and unlike an answer that is still owed, a
// stream is let go at once.
func (handler *Handler) serveEventStream(r *http.Request, tenantID string, held *heldStream) {
	ctx, w, response := r.Context(), held.w, *held.response
	// gone answers a request that ended before its stream was open: a caller
	// that left is owed nothing, one the stop cut off is told to come back.
	gone := func() {
		if shutdown.Stopping(ctx) {
			w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
			problem(w, http.StatusServiceUnavailable, "The server is shutting down. Connect again.")
		}
	}
	if ctx.Err() != nil {
		gone()
		return
	}
	if handler.streams == nil {
		problem(w, http.StatusServiceUnavailable, streamsUnavailableDetail)
		return
	}
	times := handler.streamTimes
	if r.Method == http.MethodHead {
		eventStreamHeaders(w, r, response)
		return
	}
	listener, err := handler.streams.Listen(ctx, tenantID, response.channel)
	if err != nil {
		if ctx.Err() != nil {
			gone()
			return
		}
		handler.refuseEventStream(w, response, err)
		return
	}
	defer listener.Close()

	controller := http.NewResponseController(w)
	// A caller that stopped reading would otherwise hold a write, and with it
	// this request, for as long as its connection lasts. The last write is the
	// server's own, after this returns, so its deadline stays; and as it would
	// also end a later request on the connection, there is none. Between two
	// writes there is no deadline: over HTTP/2 one that passes ends the stream.
	allow := func() { _ = controller.SetWriteDeadline(time.Now().Add(times.write)) }
	defer allow()
	send := func(text string) bool {
		allow()
		if _, err := io.WriteString(w, text); err != nil {
			return false
		}
		if controller.Flush() != nil {
			return false
		}
		_ = controller.SetWriteDeadline(time.Time{})
		return true
	}

	eventStreamHeaders(w, r, response)
	first := fmt.Sprintf("retry: %d\n\n", (times.retry + rand.N(times.retry/2+1)).Milliseconds())
	if response.body != "" {
		first += eventstream.Frame("", response.body)
	}
	opened := send(first)
	noteEndpointAnswered(r)
	if !opened {
		return
	}

	// Not the same moment for everyone who connected together.
	end := time.NewTimer(held.lifetime - rand.N(held.lifetime/10+1))
	defer end.Stop()
	keepAlive := time.NewTicker(times.keepAlive)
	defer keepAlive.Stop()
	for {
		text := ": ping\n\n"
		select {
		case <-listener.Ready():
			text = strings.Join(listener.Take(), "")
			keepAlive.Reset(times.keepAlive)
		case <-keepAlive.C:
		case <-listener.Dropped():
			return
		case <-end.C:
			return
		case <-ctx.Done():
			return
		}
		if text != "" && !send(text) {
			return
		}
	}
}

// eventStreamHeaders sends the headers a stream opens with: the node's own, and
// over them the ones without which it is no stream.
func eventStreamHeaders(w http.ResponseWriter, r *http.Request, response nodeResponse) {
	replaceHeaders(w.Header(), response.headers)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	// A proxy that compresses or buffers would hold events back.
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	for _, name := range []string{"Content-Length", "Content-Encoding", "Transfer-Encoding", "Trailer", "Connection"} {
		w.Header().Del(name)
	}
	if r.ProtoMajor == 1 {
		w.Header().Set("Connection", "close")
	}
	w.WriteHeader(http.StatusOK)
}

// refuseEventStream answers a caller there is no place for. The workflow ran and
// let it in, so what stands in the way is the server's.
func (handler *Handler) refuseEventStream(w http.ResponseWriter, response nodeResponse, err error) {
	status, detail := http.StatusServiceUnavailable, streamsUnavailableDetail
	switch {
	case errors.Is(err, eventstream.ErrTenantFull):
		status, detail = http.StatusTooManyRequests, "This workspace has as many open event streams as this server allows. Try again later."
	case errors.Is(err, eventstream.ErrFull):
		detail = "This server has as many open event streams as it allows. Try again later."
	}
	handler.logger.Warn("an event stream was refused", "execution", response.executionID, "error", err)
	w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
	problem(w, status, detail)
}

// EventStreamParameter is the reserved binding key that marks an endpoint whose
// workflow may answer with an event stream.
const EventStreamParameter = "$eventStream"

func answersWithEventStream(catalog Catalog, document workflow.Document) bool {
	for _, node := range document.Nodes {
		definition, found := catalog.Resolve(node.Type, node.TypeVersion)
		if with, _ := node.Parameters["respondWith"].(string); found && !node.Disabled && definition.Answers && with == "eventStream" {
			return true
		}
	}
	return false
}
