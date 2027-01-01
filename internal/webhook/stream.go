package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/paced"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// streamNodesParameter is the reserved binding key that holds the IDs of the
// nodes a streaming endpoint shows the caller. Absent means every node; an
// empty list means none, which is what a list of names that resolved to no
// node becomes, so a stale name never widens the stream to every node.
const streamNodesParameter = "$streamNodes"

// modelDeltaEvent is the nested event an AI node publishes for each piece of
// text a model streams. Named here rather than imported so this package keeps
// naming no node and no AI package, as the extractor does.
const modelDeltaEvent = "ai.model.delta"

// streamKeepAlive is how often an idle stream sends a comment line. Proxies
// and load balancers close a response that sends nothing for a minute or so,
// and a model that is thinking, or a slow tool, is silent for that long.
const streamKeepAlive = 15 * time.Second

// streamNodeIDs resolves the names a streaming endpoint lists to node IDs.
// A name that matches no node resolves to nothing; the compiler refuses such
// a document, so this only meets one that skipped validation.
func streamNodeIDs(document workflow.Document, names []string) []string {
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[name] = true
	}
	ids := make([]string, 0, len(names))
	for _, node := range document.Nodes {
		if wanted[node.Name] {
			ids = append(ids, node.ID)
		}
	}
	return ids
}

// streamFilter returns the node IDs a binding streams from, and whether it
// names any at all. A binding that names none streams every node.
func streamFilter(binding repository.WebhookBinding) (map[string]bool, bool) {
	value, present := binding.Parameters[streamNodesParameter]
	if !present {
		return nil, false
	}
	allowed := map[string]bool{}
	switch ids := value.(type) {
	case []string:
		for _, id := range ids {
			allowed[id] = true
		}
	case []any:
		// A binding read back from storage decodes the list as []any.
		for _, id := range ids {
			if text, ok := id.(string); ok {
				allowed[text] = true
			}
		}
	}
	return allowed, true
}

// streamResponse answers a streaming API endpoint with server-sent events.
//
// Each piece of text an AI node generates goes out as a `delta` event as soon
// as it is published, and the run's result goes out last as a `done` event in
// the shape the endpoint's Response Data names, or as an `error` event when
// the run did not succeed. The deltas are a preview: a caller that fell
// behind can miss some, and `done` always carries the complete result.
//
// The run may execute in another process; its deltas reach this one through
// the cross-process event relay. If the worker running it dies and another
// worker recovers the run, the text streamed so far is generated again, so
// the stream sends a `reset` event first and the caller starts its preview
// over.
//
// Nothing that names the workflow's structure reaches the caller: a delta
// carries its text alone, not the node it came from, and a failure is the same
// generic message the other response modes give.
//
// ended, when set, is given the finished run before the caller gets its result.
func (handler *Handler) streamResponse(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, record execution.Record, ended func(execution.Record)) {
	// Opened before the first byte goes out: subscribing replays what the run
	// already published, so text generated in the meantime is kept.
	subscription := handler.subscribe(binding, record)
	if subscription != nil {
		defer subscription.Close()
	}

	openStream(w, binding)
	controller := http.NewResponseController(w)
	send := func(name string, payload any) bool {
		return writeEvent(w, name, payload, nil) == nil && controller.Flush() == nil
	}
	if controller.Flush() != nil {
		return
	}

	finished, held, end := handler.followRun(r.Context(), subscription, binding, record, runFeed{
		delta: func(_, text string) bool { return send("delta", map[string]any{"text": text}) },
		reset: func() bool { return send("reset", map[string]any{}) },
		idle: func() bool {
			_, err := fmt.Fprint(w, ": ping\n\n")
			return err == nil && controller.Flush() == nil
		},
	})
	defer held.Close()
	switch end {
	case runFinished:
		if ended != nil {
			ended(finished)
		}
		name, payload := streamResult(binding, finished)
		if writeEvent(w, name, payload, held) == nil {
			_ = controller.Flush()
		}
	case runUnread:
		send("error", map[string]any{"message": unreadMessage(finished)})
	case runTimedOut:
		send("error", map[string]any{"message": "The workflow did not finish before the stream time limit."})
	}
}

// openStream sends the head of an event stream.
func openStream(w http.ResponseWriter, binding repository.WebhookBinding) {
	replaceHeaders(w.Header(), triggerHeaders(binding))
	// Set after the configured headers so a configured Content-Type cannot
	// turn the stream into something its caller would not parse as one.
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	// nginx buffers a proxied response unless told not to, which would hold
	// every delta until the run had finished.
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Del("Content-Length")
	w.WriteHeader(streamStatus(binding))
}

// writeEvent writes one event. held is the memory of the run that a large
// payload is from, or nil: only the event is held while it is sent.
func writeEvent(w http.ResponseWriter, name string, payload any, held *runmemory.Account) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if len(data) <= smallAnswer {
		_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data)
		return err
	}
	held.Keep(int64(cap(data)))
	head, end := "event: "+name+"\ndata: ", "\n\n"
	event := io.MultiReader(strings.NewReader(head), bytes.NewReader(data), strings.NewReader(end))
	if !paced.Send(w, event, int64(len(head)+len(data)+len(end)), held) {
		return errNotTaken
	}
	return nil
}

// streamAgain is the stream of a run that has ended: its result, without the
// text that led to it.
func streamAgain(w http.ResponseWriter, binding repository.WebhookBinding, finished execution.Record) {
	openStream(w, binding)
	name, payload := streamResult(binding, finished)
	_ = writeEvent(w, name, payload, nil)
}

// subscribe opens the run's live feed, or returns nil when this process has
// no broker; the durable record is then the only floor, as it is for every
// other wait on a run.
func (handler *Handler) subscribe(binding repository.WebhookBinding, record execution.Record) *events.Subscription {
	if handler.events == nil {
		return nil
	}
	return handler.events.Subscribe(binding.TenantID, record.ID, 0)
}

// runFeed is what a response that answers while its run goes on does with
// what the run publishes. Each callback reports whether the caller can still
// be written to; false ends the stream with nothing more sent.
type runFeed struct {
	// delta writes one piece of text a model generated, with the ID of the
	// node that published it. The ID is the stream's to use or to hide: it
	// is never meant for the caller as it is.
	delta func(nodeID, text string) bool
	// reset tells the caller that a recovered run starts over, so the text
	// it was sent so far is about to be generated again.
	reset func() bool
	// idle keeps a response open while the run publishes nothing.
	idle func() bool
	// timeout is how long the run is followed before the stream gives up on
	// it; zero means the stream ceiling (Limits.StreamTimeout).
	timeout time.Duration
}

// runEnd is how following a run ended.
type runEnd int

const (
	// runFinished is a run that reached a terminal state; its record is
	// returned whole.
	runFinished runEnd = iota
	// runUnread is a run that ended but whose record could not be read. Only its
	// ID and how it ended are returned.
	runUnread
	// runTimedOut is a run still going when the stream's ceiling was reached.
	runTimedOut
	// runGone is a caller that left, or a write that failed: nothing more can
	// be sent. The run goes on, queued like any other, and its record holds
	// the result.
	runGone
)

// followRun forwards a run's streamed text through feed until the run ends,
// and returns its finished record, with what its last node put out. held is the
// memory that is in, to be closed when the caller has it.
//
// It is the loop both streaming answers share: an API endpoint's server-sent
// events and a Chat Trigger's newline-delimited chunks. Only the wire format
// differs, so everything that decides what the caller is shown lives here
// once: the node filter an endpoint names, a recovered run's reset, the
// keep-alive, the wait for a relayed feed's tail, and the ceiling.
//
// The subscription, when there is one, must be opened before the response's
// first byte, so text the run published in the meantime is replayed rather
// than lost.
func (handler *Handler) followRun(ctx context.Context, subscription *events.Subscription, binding repository.WebhookBinding, record execution.Record, feed runFeed) (finished execution.Record, held *runmemory.Account, end runEnd) {
	allowed, filtered := streamFilter(binding)
	defer Awaits(handler.runner, repository.TenantScope{ID: binding.TenantID}, record.WorkflowID, record.ID, record.Status)()
	// streamed is whether text went out since the run last started: a
	// recovered start with nothing streamed before it has nothing to reset.
	streamed := false
	// ended is whether the run's terminal event has come through the feed:
	// everything published before it has, too.
	ended := false
	forward := func(event events.Event) bool {
		if event.Type.Terminal() {
			ended = true
			return true
		}
		if events.StartIsRecovery(event) {
			if !streamed {
				return true
			}
			streamed = false
			return feed.reset()
		}
		if string(event.Type) != modelDeltaEvent {
			return true
		}
		if filtered && !allowed[event.NodeID] {
			return true
		}
		var detail struct {
			Delta string `json:"delta"`
		}
		if json.Unmarshal(event.Data, &detail) != nil || detail.Delta == "" {
			return true
		}
		streamed = true
		return feed.delta(event.NodeID, detail.Delta)
	}

	ceiling := feed.timeout
	if ceiling <= 0 {
		ceiling = handler.limits.StreamTimeout
	}
	deadline := time.Now().Add(ceiling)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	keepAlive := time.NewTicker(streamKeepAlive)
	defer keepAlive.Stop()
	tenant := repository.TenantScope{ID: binding.TenantID}

	for {
		var stream <-chan events.Event
		if subscription != nil {
			stream = subscription.Events()
		}
		select {
		case event, open := <-stream:
			if !open {
				// The broker released the stream; the record is the floor.
				subscription = nil
				continue
			}
			if !forward(event) {
				return execution.Record{}, nil, runGone
			}
			continue
		case <-keepAlive.C:
			if !feed.idle() {
				return execution.Record{}, nil, runGone
			}
			continue
		case <-ticker.C:
		case <-ctx.Done():
			// The caller left. The run goes on: it was queued like any other,
			// and its record holds the result.
			return execution.Record{}, nil, runGone
		}

		status, err := handler.executionStatus(ctx, tenant, record.ID)
		if err == nil && terminal(status) {
			// Text published before the run ended goes out ahead of the result
			// it led to. In this process it is already queued; relayed from a
			// worker elsewhere it can still be on its way, ahead of the
			// run's terminal event, so wait for that.
			if subscription != nil && !ended && !awaitTail(ctx, subscription, forward, streamTailGrace) {
				return execution.Record{}, nil, runGone
			}
			finished, held, err := handler.finishedRun(ctx, tenant, record.ID, answerFrom{last: true, first: true})
			if err != nil {
				return execution.Record{ID: record.ID, Status: status}, nil, runUnread
			}
			return finished, held, runFinished
		}
		if time.Now().After(deadline) {
			return execution.Record{}, nil, runTimedOut
		}
	}
}

// streamTailGrace bounds how long a stream whose run has ended waits for
// the rest of its feed. The terminal event normally arrives within
// milliseconds of the status; the bound only matters when it never will (a
// run settled as crashed, a relay that dropped it), and then costs that much
// latency on the result, never the result.
const streamTailGrace = time.Second

// awaitTail forwards what the subscription still delivers until the run's
// terminal event arrives, the feed closes, the grace runs out, or the caller
// leaves.
// It reports false when the stream should end without a result.
func awaitTail(ctx context.Context, subscription *events.Subscription, forward func(events.Event) bool, grace time.Duration) bool {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	for {
		select {
		case event, open := <-subscription.Events():
			if !open {
				return true
			}
			if !forward(event) {
				return false
			}
			if event.Type.Terminal() {
				return true
			}
		case <-timer.C:
			return true
		case <-ctx.Done():
			return false
		}
	}
}

// streamStatus is the status a stream opens with. A configured status that
// forbids a body (1xx, 204, 304) would leave the caller nothing to read, so
// the stream opens with 200 instead.
func streamStatus(binding repository.WebhookBinding) int {
	status := responseStatus(binding)
	if status < http.StatusOK || status == http.StatusNoContent || status == http.StatusNotModified {
		return http.StatusOK
	}
	return status
}

// streamResult is the event a finished run ends its stream with, shaped as
// the endpoint's Response Data asks, as the Last Node mode shapes its body.
//
// An SSE event with an empty data line is not dispatched by a browser's
// EventSource, so "No Data" ends with an empty object rather than nothing.
func streamResult(binding repository.WebhookBinding, record execution.Record) (string, any) {
	if record.Status != execution.StatusSucceeded {
		return "error", map[string]any{"message": "Error in workflow"}
	}
	items := lastNodeItems(binding.NodeID, record)
	switch shape, _ := binding.Parameters["responseData"].(string); shape {
	case "noData":
		return "done", map[string]any{}
	case "allEntries":
		payload := make([]map[string]any, 0, len(items))
		for _, item := range items {
			payload = append(payload, itemJSON(item))
		}
		return "done", payload
	default:
		if len(items) == 0 {
			return "error", map[string]any{"message": "No item to return was found"}
		}
		return "done", itemJSON(items[0])
	}
}
