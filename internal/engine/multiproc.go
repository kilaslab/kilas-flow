// Cross-process fan-out: live execution events and cancellation interrupts
// delivered over PostgreSQL LISTEN/NOTIFY.
//
// The durable queue (ClaimNext) and the transactional schedule claim
// (ClaimDue) already make a second process safe; what they cannot do is make
// it immediate or visible. Three things ride a notification channel instead:
//
//   - execution events: a worker publishes node progress into its own broker,
//     and every API process republishes the notice into its local broker so a
//     browser connected there sees the run live;
//   - cancellation: Cancel persists cancelling in the row (the floor is a
//     poll in runOnce plus a ctx check between nodes in the runner), and the
//     notice interrupts the process actually holding the lease without
//     waiting out the poll.
//
// Payloads carry identifiers, never the row. PostgreSQL caps a NOTIFY
// payload at roughly 8000 bytes and an event's Data holds a node's whole
// output, which exceeds that on any real workflow; a woken process re-reads
// the durable record it names. Two small facts ride along because nothing
// durable holds them: the text of an AI model's streamed delta (split across
// notices when it is long), so a streaming API endpoint served by another
// process still sends it, and whether a start recovered a dead worker's run. Delivery is best effort by design: a dropped
// wake or cancel costs latency (the poll tick stays the fallback), and a
// dropped event costs a live update (the GET surface still has the trace).
//
// Channels are derived from the table prefix for the same reason the wake
// channel is: advisory behaviour is per-database, not per-schema, so two
// prefixed installs sharing one database must not interrupt or render each
// other's runs.
package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/kilaslab/kilas-flow/internal/ai"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
)

// executionEventsBaseName is the unprefixed LISTEN/NOTIFY channel live
// execution events fan out on. The channel on the wire always carries the
// table prefix (see ExecutionEventsChannel); the base name never does.
const executionEventsBaseName = "execution_events"

// executionCancelBaseName is the unprefixed LISTEN/NOTIFY channel
// cancellation interrupts ride on. Prefixing works exactly as for events.
const executionCancelBaseName = "execution_cancel"

// ExecutionEventsChannel derives the PostgreSQL LISTEN/NOTIFY channel for
// live execution events from the configured table prefix, so two prefixed
// installs sharing one database do not render each other's runs.
func ExecutionEventsChannel(tablePrefix string) string {
	return tablePrefix + executionEventsBaseName
}

// ExecutionCancelChannel derives the PostgreSQL LISTEN/NOTIFY channel for
// cancellation interrupts from the configured table prefix, for the same
// reason.
func ExecutionCancelChannel(tablePrefix string) string {
	return tablePrefix + executionCancelBaseName
}

// EventStreamsChannel derives the PostgreSQL LISTEN/NOTIFY channel for what
// workflows send to open event streams (internal/eventstream), for the same
// reason. It is apart from the events of runs: those are a view of something
// stored and may be thinned out, these are all there is.
func EventStreamsChannel(tablePrefix string) string {
	return tablePrefix + "event_streams"
}

// eventNotice is one cross-process execution event: identifiers, never the
// node's output. A typical encoding is tens of bytes; one carrying a delta is
// held under noticeDeltaBudget for the text, far inside the ~8000-byte NOTIFY
// cap.
type eventNotice struct {
	TenantID    string           `json:"tenant_id"`
	ExecutionID string           `json:"execution_id"`
	WorkflowID  string           `json:"workflow_id,omitempty"`
	NodeID      string           `json:"node_id,omitempty"`
	Type        events.Type      `json:"type"`
	Status      execution.Status `json:"status,omitempty"`
	Sequence    int              `json:"sequence,omitempty"`
	RunIndex    int              `json:"run_index,omitempty"`
	Origin      string           `json:"origin,omitempty"`
	// At is when the event happened. It also tells the passes of a loop apart,
	// which are otherwise the same notice: PostgreSQL delivers equal ones of a
	// transaction once. A process of an earlier version sends none.
	At time.Time `json:"at,omitzero"`
	// Delta is a piece of the text an AI model streamed, on an
	// ai.model.delta notice only, taken from the event after redaction.
	Delta string `json:"delta,omitempty"`
	// Recovered marks the execution.started of a run taken over from a worker
	// whose lease expired.
	Recovered bool `json:"recovered,omitempty"`
	// Omitted says that the event has data this notice does not carry.
	Omitted bool `json:"omitted,omitempty"`
}

// noticeDeltaBudget bounds the encoded size of the delta text one notice
// carries. Identifiers add a few hundred bytes at most, so a notice stays
// well inside PostgreSQL's ~8000-byte payload cap whatever the text holds.
const noticeDeltaBudget = 4000

// noticePayloadLimit is the largest payload notifyEvents sends. PostgreSQL
// refuses a payload of 8000 bytes or more; a notice that would exceed this is
// dropped with a log line rather than sent and refused.
const noticePayloadLimit = 7900

// modelDeltaType is the node event an AI model publishes for each piece of
// streamed text.
const modelDeltaType = events.Type(ai.EventModelDelta)

// cancelNotice asks the process holding a lease to stop. Identifiers only,
// for the same payload-cap reason as events.
type cancelNotice struct {
	TenantID    string `json:"tenant_id"`
	ExecutionID string `json:"execution_id"`
	Origin      string `json:"origin,omitempty"`
}

// encodeEventNotices encodes one event as the notices that relay it. Every
// event is one notice except a model delta whose text is too long for one,
// which is split, in order, across as many as it needs.
func encodeEventNotices(origin string, event events.Event) ([]string, error) {
	notice := eventNotice{
		TenantID: event.TenantID, ExecutionID: event.ExecutionID,
		WorkflowID: event.WorkflowID, NodeID: event.NodeID,
		Type: event.Type, Status: event.Status, Sequence: event.Sequence, RunIndex: event.RunIndex,
		Origin: origin, At: event.At, Recovered: events.StartIsRecovery(event),
	}
	pieces := []string{""}
	if event.Type == modelDeltaType {
		if text := deltaText(event.Data); text != "" {
			pieces = splitDelta(text, noticeDeltaBudget)
		}
	}
	notice.Omitted = len(event.Data) > 0 && pieces[0] == "" && !notice.Recovered
	payloads := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		notice.Delta = piece
		out, err := json.Marshal(notice)
		if err != nil {
			return nil, err
		}
		payloads = append(payloads, string(out))
	}
	return payloads, nil
}

// deltaText reads the streamed text out of a model delta's Data, redacted
// exactly as the local broker redacts it, so a remote subscriber is shown
// nothing a local one would not be.
func deltaText(data json.RawMessage) string {
	var detail struct {
		Delta string `json:"delta"`
	}
	if json.Unmarshal(execution.Redact(data), &detail) != nil {
		return ""
	}
	return detail.Delta
}

// splitDelta cuts text into pieces whose JSON encoding is at most budget
// bytes each, never inside a UTF-8 sequence. The cost of a rune is what
// encoding/json writes for it, which for HTML-sensitive and control
// characters is a six-byte escape: counting it is what keeps a piece of
// "<<<<" from encoding to six times its length and past the payload cap.
func splitDelta(text string, budget int) []string {
	var pieces []string
	start, size := 0, 0
	for index, r := range text {
		cost := escapedRuneLen(r)
		if size+cost > budget && index > start {
			pieces = append(pieces, text[start:index])
			start, size = index, 0
		}
		size += cost
	}
	if start < len(text) {
		pieces = append(pieces, text[start:])
	}
	return pieces
}

// escapedRuneLen is the number of bytes encoding/json writes for one rune of
// a string, counting conservatively: every control character as a six-byte
// \u escape, though \n and a few others take two.
func escapedRuneLen(r rune) int {
	switch {
	case r == '"' || r == '\\':
		return 2
	case r < 0x20, r == '<', r == '>', r == '&', r == '\u2028', r == '\u2029':
		return 6
	case r == utf8.RuneError:
		// An invalid byte is written as the six-byte escape of U+FFFD.
		return 6
	default:
		return utf8.RuneLen(r)
	}
}

func decodeEventNotice(payload string) (eventNotice, error) {
	var notice eventNotice
	if err := json.Unmarshal([]byte(payload), &notice); err != nil {
		return eventNotice{}, err
	}
	if notice.TenantID == "" || notice.ExecutionID == "" || notice.Type == "" {
		return eventNotice{}, fmt.Errorf("execution event notice names no tenant, execution, or type")
	}
	return notice, nil
}

func encodeCancelNotice(origin, tenantID, executionID string) (string, error) {
	out, err := json.Marshal(cancelNotice{TenantID: tenantID, ExecutionID: executionID, Origin: origin})
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func decodeCancelNotice(payload string) (cancelNotice, error) {
	var notice cancelNotice
	if err := json.Unmarshal([]byte(payload), &notice); err != nil {
		return cancelNotice{}, err
	}
	if notice.TenantID == "" || notice.ExecutionID == "" {
		return cancelNotice{}, fmt.Errorf("execution cancel notice names no tenant or execution")
	}
	return notice, nil
}

// notifyEvents relays published events to every listening process, together. It
// is best effort: the local broker already has the events, so a relay failure
// costs a remote live update, never correctness. The caller does not wait for
// it; see eventRelay.
func (service *Service) notifyEvents(published []events.Event) {
	if service.relaySend == nil || len(published) == 0 {
		return
	}
	// In order: the pieces of a delta, and the deltas before the run's
	// terminal event, have to arrive as they were published. A sender keeps
	// the order of what it is given, and this one's calls follow each other.
	send, urgent := make([]string, 0, len(published)), false
	for _, event := range published {
		urgent = urgent || event.Type.Terminal() || event.Type == events.Type(ResponseEventName)
		payloads, err := encodeEventNotices(service.workerID, event)
		if err != nil {
			service.log.Error("encode cross-process execution event", "error", err)
			continue
		}
		for _, payload := range payloads {
			if len(payload) > noticePayloadLimit {
				service.log.Error("cross-process execution event is too large to relay", "type", string(event.Type), "bytes", len(payload))
				break
			}
			send = append(send, payload)
		}
	}
	if len(send) > 0 && service.relay.add(send, urgent) {
		go service.relayEvents()
	}
}

// notifyCancel relays one cancellation request to the process holding the
// lease. Best effort like events: the row already says cancelling, so a
// dropped notice costs latency (the holder's poll still finds it), never a
// stuck run.
func (service *Service) notifyCancel(tenantID, executionID string) {
	if service.relaySend == nil {
		return
	}
	payload, err := encodeCancelNotice(service.workerID, tenantID, executionID)
	if err != nil {
		service.log.Error("encode cross-process execution cancel", "error", err)
		return
	}
	if err := service.relaySend(ExecutionCancelChannel(service.relayPrefix), []string{payload}); err != nil {
		service.log.Error("relay cross-process execution cancel", "error", err)
	}
}

// WatchRemoteEvents LISTENs for execution events published by worker
// processes and republishes them into this process's broker, so a browser
// connected here sees runs executing elsewhere live.
//
// Run it on processes serving the API, not (only) on workers: a worker-only
// process has no browser audience, and a process that both publishes and
// watches skips its own origin rather than rendering every event twice. The
// workers' look at the queue has no equivalent here — there is nothing to fall
// back to — which is acceptable because events are live updates only: the
// durable trace behind GET stays complete whether or not a notice lands.
func (service *Service) WatchRemoteEvents(ctx context.Context, dsn, tablePrefix string, onError func(error)) error {
	return watchNotifyChannel(ctx, dsn, ExecutionEventsChannel(tablePrefix), onError, nil, func(payload string) {
		notice, err := decodeEventNotice(payload)
		if err != nil {
			if onError != nil {
				onError(err)
			}
			return
		}
		if notice.Origin != "" && notice.Origin == service.workerID {
			return
		}
		if service.events == nil {
			return
		}
		service.events.Publish(remoteEvent(notice))
	})
}

// remoteEvent rebuilds the event a notice relays. Its Data holds only what
// the notice carried: a delta's text, or that a start recovered a run.
func remoteEvent(notice eventNotice) events.Event {
	at := notice.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	event := events.Event{
		TenantID: notice.TenantID, ExecutionID: notice.ExecutionID,
		WorkflowID: notice.WorkflowID, NodeID: notice.NodeID,
		Type: notice.Type, Status: notice.Status, Sequence: notice.Sequence, RunIndex: notice.RunIndex,
		At: at, DataOmitted: notice.Omitted,
	}
	switch {
	case notice.Type == modelDeltaType && notice.Delta != "":
		data, err := json.Marshal(map[string]string{"kind": string(ai.EventModelDelta), "delta": notice.Delta})
		if err == nil {
			event.Data = data
		}
	case notice.Type == events.ExecutionStarted && notice.Recovered:
		event.Data = events.RecoveredStartData()
	}
	return event
}

// WatchCancellations LISTENs for cancellation interrupts and stops the local
// run holding the named lease, if any. A notice for an execution this process
// does not hold is simply ignored: the holder (if any) got its own copy.
func (service *Service) WatchCancellations(ctx context.Context, dsn, tablePrefix string, onError func(error)) error {
	return watchNotifyChannel(ctx, dsn, ExecutionCancelChannel(tablePrefix), onError, nil, func(payload string) {
		notice, err := decodeCancelNotice(payload)
		if err != nil {
			if onError != nil {
				onError(err)
			}
			return
		}
		service.activeMu.Lock()
		cancel := service.active[notice.ExecutionID]
		service.activeMu.Unlock()
		if cancel != nil {
			cancel()
		}
	})
}

// WatchEventStreams LISTENs for the events workflows send in other processes and
// hands them to the connections open here. Run it on processes serving the API.
// onError hears that the connection to the database broke, and onSkipped that one
// notice could not be read.
func (service *Service) WatchEventStreams(ctx context.Context, dsn, tablePrefix string, onError, onSkipped func(error)) error {
	hub := service.eventStreams
	if hub == nil {
		return nil
	}
	receiver := hub.Receiver()
	return watchNotifyChannel(ctx, dsn, EventStreamsChannel(tablePrefix), onError, func(listening bool) {
		if listening {
			receiver = hub.Receiver()
		}
		hub.Hearing(listening)
	}, func(payload string) {
		if err := receiver.Receive(payload); err != nil && onSkipped != nil {
			onSkipped(err)
		}
	})
}

// watchNotifyChannel holds one LISTEN connection until it drops, reconnecting
// with backoff. onListening, when it is given, is told when notifications begin
// to arrive and when they no longer do. It mirrors repository.WatchExecutions: a dropped listener
// reports to onError and retries, a malformed payload reports and drops the
// notification rather than the listener, and stopping the context stops
// quietly rather than as an error.
func watchNotifyChannel(ctx context.Context, dsn, channel string, onError func(error), onListening func(bool), onNotice func(string)) error {
	// Validated by config, but a listener built by hand should not turn an
	// odd prefix into SQL text: pgx quotes the identifier.
	listen := "LISTEN " + pgx.Identifier{channel}.Sanitize()
	backoff := time.Second
	const maxBackoff = 30 * time.Second
	listening := func(now bool) {
		if now {
			// The database was there: whatever comes next is a new failure.
			backoff = time.Second
		}
		if onListening != nil {
			onListening(now)
		}
	}
	for {
		if err := watchNotifyOnce(ctx, dsn, listen, channel, onError, listening, onNotice); err == nil {
			return nil
		} else if ctx.Err() != nil {
			return nil
		} else {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(backoff):
			}
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

func watchNotifyOnce(ctx context.Context, dsn, listen, channel string, onError func(error), onListening func(bool), onNotice func(string)) error {
	report := func(err error) {
		if onError != nil {
			onError(err)
		}
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		report(fmt.Errorf("execution notify listener connect: %w", err))
		return err
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, listen); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		report(fmt.Errorf("execution notify listener listen: %w", err))
		return err
	}
	onListening(true)
	defer onListening(false)
	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			report(fmt.Errorf("execution notify listener wait: %w", err))
			return err
		}
		if notification.Channel != channel {
			continue
		}
		onNotice(notification.Payload)
	}
}
