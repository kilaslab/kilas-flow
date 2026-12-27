package engine

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
)

func deltaEvent(t *testing.T, text string) events.Event {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"kind": "ai.model.delta", "iteration": 1, "model": "secret-model-name", "delta": text,
	})
	if err != nil {
		t.Fatal(err)
	}
	return events.Event{
		TenantID: "tenant-a", ExecutionID: "exe_1", WorkflowID: "wf_1", NodeID: "node_writer",
		Type: modelDeltaType, Data: data,
	}
}

// relayed decodes every payload and rebuilds the events an API process would
// publish, failing on anything the listener would refuse.
func relayed(t *testing.T, payloads []string) []events.Event {
	t.Helper()
	out := make([]events.Event, 0, len(payloads))
	for _, payload := range payloads {
		notice, err := decodeEventNotice(payload)
		if err != nil {
			t.Fatalf("decodeEventNotice(%q) error = %v", payload, err)
		}
		out = append(out, remoteEvent(notice))
	}
	return out
}

func relayedText(t *testing.T, relayedEvents []events.Event) string {
	t.Helper()
	var text strings.Builder
	for _, event := range relayedEvents {
		var detail struct {
			Kind  string `json:"kind"`
			Delta string `json:"delta"`
		}
		if err := json.Unmarshal(event.Data, &detail); err != nil {
			t.Fatalf("relayed delta Data %q does not decode: %v", event.Data, err)
		}
		if detail.Kind != "ai.model.delta" {
			t.Fatalf("relayed delta kind = %q, want ai.model.delta", detail.Kind)
		}
		text.WriteString(detail.Delta)
	}
	return text.String()
}

// A delta's text crosses to the API process whole, in order, whatever it
// holds: the cases are the ones that change how long its encoding is.
func TestADeltaCrossesProcessesWholeAndInOrder(t *testing.T) {
	cases := map[string]string{
		"short":            "Hello, world.",
		"long ascii":       strings.Repeat("abcdefghij", 2000),
		"html escapes":     strings.Repeat("<a href=\"x\">&</a>", 900),
		"control chars":    strings.Repeat("line\n\ttab\x01\x1f", 1200),
		"multibyte":        strings.Repeat("é漢字😀", 2500),
		"line separators":  strings.Repeat("  ", 3000),
		"invalid utf8":     strings.Repeat("ok\xff\xfe", 3000),
		"quotes backslash": strings.Repeat(`"\`, 5000),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			payloads, err := encodeEventNotices("worker-1", deltaEvent(t, text))
			if err != nil {
				t.Fatalf("encodeEventNotices() error = %v", err)
			}
			for _, payload := range payloads {
				if len(payload) > noticePayloadLimit {
					t.Fatalf("a notice is %d bytes, over the %d-byte limit PostgreSQL would refuse", len(payload), noticePayloadLimit)
				}
			}
			got := relayedText(t, relayed(t, payloads))
			// JSON replaces each invalid byte with U+FFFD, which is what a
			// local subscriber is shown too: compare against that.
			var want string
			raw, _ := json.Marshal(text)
			_ = json.Unmarshal(raw, &want)
			if got != want {
				t.Fatalf("relayed text differs from the delta (%d pieces, got %d bytes, want %d)", len(payloads), len(got), len(want))
			}
		})
	}
}

func TestSplitDeltaNeverCutsARuneAndStaysInBudget(t *testing.T) {
	text := strings.Repeat("a<😀\n漢", 4000)
	pieces := splitDelta(text, 100)
	if len(pieces) < 2 {
		t.Fatalf("splitDelta() gave %d piece(s), want several", len(pieces))
	}
	if strings.Join(pieces, "") != text {
		t.Fatal("the pieces do not join back into the text")
	}
	for index, piece := range pieces {
		if !utf8.ValidString(piece) {
			t.Fatalf("piece %d cuts a UTF-8 sequence: %q", index, piece)
		}
		encoded, _ := json.Marshal(piece)
		if len(encoded)-2 > 100 {
			t.Fatalf("piece %d encodes to %d bytes, over the 100-byte budget", index, len(encoded)-2)
		}
	}
	// One rune larger than the budget still goes out, alone, rather than
	// looping or vanishing.
	if got := splitDelta("😀😀", 1); len(got) != 2 || got[0] != "😀" {
		t.Fatalf("splitDelta(over-budget runes) = %q, want one rune per piece", got)
	}
	if got := splitDelta("", 10); len(got) != 0 {
		t.Fatalf("splitDelta(\"\") = %q, want nothing", got)
	}
}

// Only the text crosses: the model's name, the iteration and anything else a
// delta's Data holds stay in the worker, as every other event's Data does.
func TestADeltaNoticeCarriesTheTextAlone(t *testing.T) {
	payloads, err := encodeEventNotices("worker-1", deltaEvent(t, "hi"))
	if err != nil || len(payloads) != 1 {
		t.Fatalf("encodeEventNotices() = %d payloads, %v", len(payloads), err)
	}
	if strings.Contains(payloads[0], "secret-model-name") || strings.Contains(payloads[0], "iteration") {
		t.Fatalf("notice %s carries more of the delta than its text", payloads[0])
	}
	event := relayed(t, payloads)[0]
	if event.TenantID != "tenant-a" || event.ExecutionID != "exe_1" || event.NodeID != "node_writer" || event.Type != modelDeltaType {
		t.Fatalf("relayed identifiers = %+v, want the delta's own", event)
	}
	if event.DataOmitted {
		t.Error("a relayed delta says that its data was left out, though it has the text")
	}
}

func TestOtherEventsCrossAsOneNoticeWithoutData(t *testing.T) {
	big := json.RawMessage(`{"items":"` + strings.Repeat("x", 20000) + `"}`)
	for _, event := range []events.Event{
		{TenantID: "t", ExecutionID: "e", Type: events.NodeOutput, NodeID: "n", Data: big},
		{TenantID: "t", ExecutionID: "e", Type: events.ExecutionCompleted, Status: execution.StatusSucceeded, Data: big},
		// A delta with no text says nothing worth relaying beyond the fact.
		{TenantID: "t", ExecutionID: "e", Type: modelDeltaType, NodeID: "n", Data: json.RawMessage(`{"delta":""}`)},
	} {
		payloads, err := encodeEventNotices("w", event)
		if err != nil || len(payloads) != 1 {
			t.Fatalf("encodeEventNotices(%s) = %d payloads, %v; want one", event.Type, len(payloads), err)
		}
		if strings.Contains(payloads[0], "xxxx") || strings.Contains(payloads[0], `"delta"`) {
			t.Fatalf("notice for %s carries Data: %s", event.Type, payloads[0])
		}
		if got := relayed(t, payloads)[0]; len(got.Data) != 0 || !got.DataOmitted {
			t.Fatalf("relayed %s has Data %s, left out %v, want none and a word of it", event.Type, got.Data, got.DataOmitted)
		}
	}
}

// Which run of its node an event is about is counted on in the editor, whichever
// process the reader is connected to.
func TestANodesRunCrossesWithItsEvent(t *testing.T) {
	event := events.Event{TenantID: "t", ExecutionID: "e", NodeID: "n", Type: events.NodeFailed, Status: execution.StatusFailed, Sequence: 7, RunIndex: 3}
	payloads, err := encodeEventNotices("w", event)
	if err != nil || len(payloads) != 1 {
		t.Fatalf("encodeEventNotices() = %d, %v", len(payloads), err)
	}
	if got := relayed(t, payloads)[0]; got.RunIndex != 3 || got.Sequence != 7 || got.DataOmitted {
		t.Errorf("relayed run %d of sequence %d, data left out %v, want 3 of 7 and none left out", got.RunIndex, got.Sequence, got.DataOmitted)
	}
}

func TestARecoveredStartCrossesAsOne(t *testing.T) {
	recovered := events.Event{TenantID: "t", ExecutionID: "e", Type: events.ExecutionStarted, Data: events.RecoveredStartData()}
	fresh := events.Event{TenantID: "t", ExecutionID: "e", Type: events.ExecutionStarted}
	for name, test := range map[string]struct {
		event events.Event
		want  bool
	}{"recovered": {recovered, true}, "fresh": {fresh, false}} {
		payloads, err := encodeEventNotices("w", test.event)
		if err != nil || len(payloads) != 1 {
			t.Fatalf("%s: encodeEventNotices() = %d, %v", name, len(payloads), err)
		}
		got := relayed(t, payloads)[0]
		if events.StartIsRecovery(got) != test.want || got.DataOmitted {
			t.Fatalf("%s: relayed StartIsRecovery = %v, data left out %v, want %v and none left out", name, events.StartIsRecovery(got), got.DataOmitted, test.want)
		}
	}
	// The mark means something only on a start.
	marked := events.Event{TenantID: "t", ExecutionID: "e", Type: events.NodeStarted, Data: events.RecoveredStartData()}
	if events.StartIsRecovery(marked) {
		t.Fatal("StartIsRecovery read a node event as a recovered start")
	}
}

func TestNotifyEventSendsThePiecesInOrderAndDropsWhatWouldBeRefused(t *testing.T) {
	var sent []string
	var logged bytes.Buffer
	service := &Service{
		workerID: "worker-1", relayPrefix: "p_",
		relaySend: func(channel string, payloads []string) error {
			if channel != "p_execution_events" {
				t.Fatalf("relay channel = %q, want the prefixed events channel", channel)
			}
			sent = append(sent, payloads...)
			return nil
		},
		log: slog.New(slog.NewTextHandler(&logged, nil)),
	}
	text := strings.Repeat("0123456789", 1500)
	service.notifyEvents([]events.Event{deltaEvent(t, text)})
	service.relay.wait(t.Context())
	if len(sent) < 2 {
		t.Fatalf("notifyEvents sent %d notice(s) for a 15000-byte delta, want it split", len(sent))
	}
	if got := relayedText(t, relayed(t, sent)); got != text {
		t.Fatal("the pieces sent do not rebuild the delta in order")
	}

	sent = nil
	huge := events.Event{TenantID: "t", ExecutionID: "e", Type: events.NodeStarted, NodeID: strings.Repeat("n", noticePayloadLimit)}
	service.notifyEvents([]events.Event{huge, {TenantID: "t", ExecutionID: "e", Type: events.NodeStarted}})
	service.relay.wait(t.Context())
	if len(sent) != 1 {
		t.Fatal("notifyEvents sent a payload PostgreSQL would refuse, or not the one after it")
	}
	if !strings.Contains(logged.String(), "too large to relay") {
		t.Fatalf("an oversized notice left no log line: %q", logged.String())
	}
}

// PostgreSQL drops the repeats of a payload within a transaction, so the passes
// of a loop have to be told apart to go out together.
func TestTheNoticesOfALoopAreTheirOwn(t *testing.T) {
	t.Parallel()
	calls, sent := 0, map[string]bool{}
	service := &Service{
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), workerID: "w",
		relaySend: func(_ string, payloads []string) error {
			calls++
			for _, payload := range payloads {
				sent[payload] = true
			}
			return nil
		},
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC)
	var passes []events.Event
	for pass := range 50 {
		passes = append(passes, events.Event{
			TenantID: "t", ExecutionID: "e", NodeID: "loop", Type: events.NodeStarted, At: at.Add(time.Duration(pass) * time.Microsecond),
		})
	}
	service.publish(passes...)
	service.relay.wait(t.Context())
	if calls != 1 || len(sent) != len(passes) {
		t.Errorf("%d passes went out as %d different notices in %d calls, want one call", len(passes), len(sent), calls)
	}

	payloads, err := encodeEventNotices("w", passes[7])
	if err != nil {
		t.Fatal(err)
	}
	notice, err := decodeEventNotice(payloads[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := remoteEvent(notice).At; !got.Equal(passes[7].At) {
		t.Errorf("a relayed event happened at %v, want %v", got, passes[7].At)
	}
	notice.At = time.Time{}
	if remoteEvent(notice).At.IsZero() {
		t.Error("a notice without a time, as an earlier version sends it, gives an event without one")
	}
}
