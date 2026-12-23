package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// streamRunner is a Runner whose one execution the test finishes by hand.
type streamRunner struct {
	mu     sync.Mutex
	record execution.Record
	// reads counts Get calls, so a test can wait until the stream is polling.
	reads int
	// onRead, when set, runs inside the first Get, before it answers.
	onRead func(*execution.Record)
	// broker, when set, hears the run's terminal event as finish writes the
	// status, as the engine publishes it after the terminal write.
	broker *events.Broker
}

func (runner *streamRunner) QueueWebhook(context.Context, repository.WebhookBinding, json.RawMessage) (execution.Record, error) {
	return execution.Record{}, errors.New("not used")
}

func (runner *streamRunner) Get(_ context.Context, tenant repository.TenantScope, id string) (execution.Record, error) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	runner.reads++
	if runner.onRead != nil {
		hook := runner.onRead
		runner.onRead = nil
		hook(&runner.record)
	}
	if tenant.ID != runner.record.TenantID || id != runner.record.ID {
		return execution.Record{}, repository.ErrNotFound
	}
	return runner.record, nil
}

func (runner *streamRunner) finish(status execution.Status, runs ...execution.NodeRun) {
	runner.mu.Lock()
	runner.record.Status = status
	runner.record.NodeRuns = runs
	record := runner.record
	runner.mu.Unlock()
	runner.broker.Publish(events.Event{
		TenantID: record.TenantID, ExecutionID: record.ID, Type: terminalEventType(status), Status: status,
	})
}

func terminalEventType(status execution.Status) events.Type {
	switch status {
	case execution.StatusFailed:
		return events.ExecutionFailed
	case execution.StatusCancelled:
		return events.ExecutionCancelled
	default:
		return events.ExecutionCompleted
	}
}

func (runner *streamRunner) waitPolling(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runner.mu.Lock()
		reads := runner.reads
		runner.mu.Unlock()
		if reads > 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the stream never read the execution")
}

const (
	streamTenant    = "tenant-a"
	streamExecution = "exec-1"
)

func streamBinding(parameters map[string]any) repository.WebhookBinding {
	values := map[string]any{"responseMode": "streaming"}
	for key, value := range parameters {
		values[key] = value
	}
	return repository.WebhookBinding{
		TenantID: streamTenant, WorkflowID: "wf", NodeID: "trigger",
		Parameters: values, Endpoint: &repository.EndpointRoute{Version: "v1", Pattern: "/v1/chat", Key: "/v1/chat"},
	}
}

func outputRun(sequence int, items ...map[string]any) execution.NodeRun {
	port := make([]workflow.Item, 0, len(items))
	for _, item := range items {
		port = append(port, workflow.Item{JSON: item})
	}
	output, _ := json.Marshal([][]workflow.Item{port})
	return execution.NodeRun{NodeID: "last", Sequence: sequence, Status: execution.StatusSucceeded, Output: output}
}

func delta(nodeID, text string) events.Event {
	data, _ := json.Marshal(map[string]any{"kind": modelDeltaEvent, "iteration": 1, "model": "secret-model-name", "delta": text})
	return events.Event{
		TenantID: streamTenant, ExecutionID: streamExecution, NodeID: nodeID,
		Type: events.Type(modelDeltaEvent), Data: data,
	}
}

// sseEvent is one parsed server-sent event.
type sseEvent struct {
	name string
	data string
}

func parseSSE(t *testing.T, body string) []sseEvent {
	t.Helper()
	var parsed []sseEvent
	for _, block := range strings.Split(body, "\n\n") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		var event sseEvent
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, ":"):
				// A comment: the keep-alive.
			case strings.HasPrefix(line, "event: "):
				event.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				event.data = strings.TrimPrefix(line, "data: ")
			default:
				t.Fatalf("unexpected line %q in stream %q", line, body)
			}
		}
		if event.name != "" {
			parsed = append(parsed, event)
		}
	}
	return parsed
}

func deltaTexts(t *testing.T, parsed []sseEvent) []string {
	t.Helper()
	var texts []string
	for _, event := range parsed {
		if event.name != "delta" {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(event.data), &payload); err != nil {
			t.Fatalf("delta data %q is not JSON: %v", event.data, err)
		}
		if len(payload) != 1 {
			t.Errorf("delta = %v, want the text alone: no node, model or run detail", payload)
		}
		texts = append(texts, payload["text"].(string))
	}
	return texts
}

// runStream serves one streaming request; publish runs once the stream is
// open, and finish once publish has returned.
func runStream(t *testing.T, handler *Handler, runner *streamRunner, binding repository.WebhookBinding, publish func(), finish func()) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/endpoints/h/v1/chat", nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.streamResponse(recorder, request, binding, execution.Record{ID: streamExecution, TenantID: streamTenant}, nil)
	}()
	runner.waitPolling(t)
	if publish != nil {
		publish()
	}
	if finish != nil {
		finish()
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end")
	}
	return recorder
}

func newStreamHandler(runner *streamRunner, broker *events.Broker, limits Limits) *Handler {
	runner.broker = broker
	return NewHandler(nil, runner, nil, broker, limits)
}

func runningRunner() *streamRunner {
	return &streamRunner{record: execution.Record{ID: streamExecution, TenantID: streamTenant, Status: execution.StatusRunning}}
}

// The whole contract: deltas in the order the model produced them, the
// result last, headers that keep proxies from buffering, and nothing about the
// workflow's insides on the wire.
func TestAStreamSendsEachDeltaThenTheResult(t *testing.T) {
	t.Parallel()
	broker := events.NewBroker(events.BrokerOptions{})
	runner := runningRunner()
	handler := newStreamHandler(runner, broker, Limits{})

	// Published before the request: a run that started generating while the
	// response was being opened loses none of it.
	broker.Publish(delta("writer", "Hal"))
	binding := streamBinding(map[string]any{"options": map[string]any{
		"responseCode": float64(201),
		"responseHeaders": map[string]any{"entries": []any{
			map[string]any{"name": "X-Request-Source", "value": "kilas"},
			map[string]any{"name": "Content-Type", "value": "application/json"},
			map[string]any{"name": "Set-Cookie", "value": "a=1"},
			map[string]any{"name": "Set-Cookie", "value": "b=2"},
		}},
	}})
	started := time.Now()
	recorder := runStream(t, handler, runner, binding, func() {
		broker.Publish(delta("writer", "o, "))
		broker.Publish(events.Event{TenantID: streamTenant, ExecutionID: streamExecution, NodeID: "writer", Type: events.NodeStarted})
		broker.Publish(delta("writer", ""))
		broker.Publish(delta("writer", "dunia\n\"!\""))
	}, func() {
		runner.finish(execution.StatusSucceeded, outputRun(3, map[string]any{"text": "Halo, dunia"}))
	})
	// The terminal event came through the feed, so the result goes out at
	// once rather than after the grace a missing one is given.
	if elapsed := time.Since(started); elapsed >= streamTailGrace {
		t.Errorf("the stream took %v, as long as the tail grace, though its terminal event arrived", elapsed)
	}

	if recorder.Code != http.StatusCreated {
		t.Errorf("status = %d, want the configured 201", recorder.Code)
	}
	for header, want := range map[string]string{
		"Content-Type":      "text/event-stream; charset=utf-8",
		"Cache-Control":     "no-cache",
		"X-Accel-Buffering": "no",
		"X-Request-Source":  "kilas",
	} {
		if got := recorder.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if got := recorder.Header().Values("Set-Cookie"); !slices.Equal(got, []string{"a=1", "b=2"}) {
		t.Errorf("Set-Cookie = %q, want both", got)
	}
	body := recorder.Body.String()
	if strings.Contains(body, "writer") || strings.Contains(body, "secret-model-name") {
		t.Errorf("stream %q names a node or a model", body)
	}
	parsed := parseSSE(t, body)
	if got := strings.Join(deltaTexts(t, parsed), "|"); got != "Hal|o, |dunia\n\"!\"" {
		t.Errorf("deltas = %q, want each piece in order and none empty", got)
	}
	last := parsed[len(parsed)-1]
	if last.name != "done" || last.data != `{"text":"Halo, dunia"}` {
		t.Errorf("last event = %+v, want done with the last node's first item", last)
	}
	if count := strings.Count(body, "event: done"); count != 1 {
		t.Errorf("done sent %d times, want once", count)
	}
}

// A stream reads only its own tenant's execution: another tenant's run with
// the same execution ID publishes into a separate stream.
func TestAStreamNeverCarriesAnotherTenantsText(t *testing.T) {
	t.Parallel()
	broker := events.NewBroker(events.BrokerOptions{})
	runner := runningRunner()
	handler := newStreamHandler(runner, broker, Limits{})

	foreign := delta("writer", "someone else's secret")
	foreign.TenantID = "tenant-b"
	broker.Publish(foreign)
	recorder := runStream(t, handler, runner, streamBinding(nil), func() {
		broker.Publish(foreign)
		broker.Publish(delta("writer", "mine"))
	}, func() {
		runner.finish(execution.StatusSucceeded, outputRun(1, map[string]any{"ok": true}))
	})

	if strings.Contains(recorder.Body.String(), "someone else") {
		t.Fatalf("stream %q carried another tenant's text", recorder.Body)
	}
	if got := deltaTexts(t, parseSSE(t, recorder.Body.String())); len(got) != 1 || got[0] != "mine" {
		t.Errorf("deltas = %q, want this tenant's only", got)
	}
}

// Stream From Nodes keeps a private model's text, a classifier's say, off the
// wire; a list that resolved to no node streams nothing rather than all.
func TestAStreamShowsOnlyTheNodesItNames(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		filter any
		want   string
	}{
		"no list streams every node":     {filter: nil, want: "label|answer"},
		"listed IDs as stored":           {filter: []any{"writer"}, want: "answer"},
		"listed IDs as extracted":        {filter: []string{"writer", "other"}, want: "answer"},
		"a list that resolved to nobody": {filter: []any{}, want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			broker := events.NewBroker(events.BrokerOptions{})
			runner := runningRunner()
			handler := newStreamHandler(runner, broker, Limits{})
			parameters := map[string]any{}
			if test.filter != nil {
				parameters[streamNodesParameter] = test.filter
			}
			recorder := runStream(t, handler, runner, streamBinding(parameters), func() {
				broker.Publish(delta("classifier", "label"))
				broker.Publish(delta("writer", "answer"))
			}, func() {
				runner.finish(execution.StatusSucceeded, outputRun(1, map[string]any{"ok": true}))
			})
			if got := strings.Join(deltaTexts(t, parseSSE(t, recorder.Body.String())), "|"); got != test.want {
				t.Errorf("deltas = %q, want %q", got, test.want)
			}
		})
	}
}

// The result takes the shape Response Data names, and a run that did not
// succeed ends in the same generic error the other modes give.
func TestAStreamEndsInTheResultItsResponseDataAsksFor(t *testing.T) {
	t.Parallel()
	two := outputRun(2, map[string]any{"n": float64(1)}, map[string]any{"n": float64(2)})
	for name, test := range map[string]struct {
		responseData string
		status       execution.Status
		runs         []execution.NodeRun
		wantName     string
		wantData     string
	}{
		"first entry by default": {status: execution.StatusSucceeded, runs: []execution.NodeRun{two}, wantName: "done", wantData: `{"n":1}`},
		"all entries":            {responseData: "allEntries", status: execution.StatusSucceeded, runs: []execution.NodeRun{two}, wantName: "done", wantData: `[{"n":1},{"n":2}]`},
		"all entries of nothing": {responseData: "allEntries", status: execution.StatusSucceeded, wantName: "done", wantData: `[]`},
		"no data":                {responseData: "noData", status: execution.StatusSucceeded, runs: []execution.NodeRun{two}, wantName: "done", wantData: `{}`},
		"no item to return":      {status: execution.StatusSucceeded, wantName: "error", wantData: `{"message":"No item to return was found"}`},
		"a failed run":           {status: execution.StatusFailed, runs: []execution.NodeRun{two}, wantName: "error", wantData: `{"message":"Error in workflow"}`},
		"a cancelled run":        {status: execution.StatusCancelled, wantName: "error", wantData: `{"message":"Error in workflow"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runner := runningRunner()
			handler := newStreamHandler(runner, events.NewBroker(events.BrokerOptions{}), Limits{})
			parameters := map[string]any{}
			if test.responseData != "" {
				parameters["responseData"] = test.responseData
			}
			recorder := runStream(t, handler, runner, streamBinding(parameters), nil, func() {
				runner.finish(test.status, test.runs...)
			})
			parsed := parseSSE(t, recorder.Body.String())
			if len(parsed) != 1 || parsed[0].name != test.wantName || parsed[0].data != test.wantData {
				t.Errorf("events = %+v, want one %s %s", parsed, test.wantName, test.wantData)
			}
		})
	}
}

// A run that never ends cannot hold a connection forever.
func TestAStreamEndsAtItsTimeLimit(t *testing.T) {
	t.Parallel()
	runner := runningRunner()
	handler := newStreamHandler(runner, events.NewBroker(events.BrokerOptions{}), Limits{StreamTimeout: 60 * time.Millisecond})
	started := time.Now()
	recorder := runStream(t, handler, runner, streamBinding(nil), nil, nil)
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Errorf("stream ended after %s, want near its 60ms limit", elapsed)
	}
	parsed := parseSSE(t, recorder.Body.String())
	if len(parsed) != 1 || parsed[0].name != "error" || !strings.Contains(parsed[0].data, "time limit") {
		t.Errorf("events = %+v, want one error naming the time limit", parsed)
	}
}

// A caller that leaves ends the stream at once and leaves the run alone.
func TestAStreamStopsWhenItsCallerLeaves(t *testing.T) {
	t.Parallel()
	runner := runningRunner()
	handler := newStreamHandler(runner, events.NewBroker(events.BrokerOptions{}), Limits{})
	ctx, cancel := context.WithCancel(context.Background())
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/endpoints/h/v1/chat", nil).WithContext(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.streamResponse(recorder, request, streamBinding(nil), execution.Record{ID: streamExecution, TenantID: streamTenant}, nil)
	}()
	runner.waitPolling(t)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the stream outlived its caller")
	}
	if strings.Contains(recorder.Body.String(), "event:") {
		t.Errorf("stream %q wrote an event after its caller left", recorder.Body)
	}
}

// Without an events broker (a split deployment's API process that hears no
// text) the stream still ends with the run's result.
func TestAStreamWithoutLiveEventsStillDeliversTheResult(t *testing.T) {
	t.Parallel()
	runner := runningRunner()
	handler := newStreamHandler(runner, nil, Limits{})
	recorder := runStream(t, handler, runner, streamBinding(nil), nil, func() {
		runner.finish(execution.StatusSucceeded, outputRun(1, map[string]any{"text": "whole answer"}))
	})
	parsed := parseSSE(t, recorder.Body.String())
	if len(parsed) != 1 || parsed[0].name != "done" || parsed[0].data != `{"text":"whole answer"}` {
		t.Errorf("events = %+v, want the result alone", parsed)
	}
}

// A configured status that forbids a body would leave a stream unreadable.
func TestAStreamOpensWithAStatusThatCarriesABody(t *testing.T) {
	t.Parallel()
	for configured, want := range map[float64]int{204: 200, 304: 200, 101: 200, 202: 202, 0: 200} {
		options := map[string]any{}
		if configured != 0 {
			options["responseCode"] = configured
		}
		if got := streamStatus(streamBinding(map[string]any{"options": options})); got != want {
			t.Errorf("responseCode %v opens with %d, want %d", configured, got, want)
		}
	}
}

// Only an API endpoint streams: a webhook binding that carries the mode
// anyway waits for its run, as it would for a Respond node.
func TestOnlyAnAPIEndpointStreams(t *testing.T) {
	t.Parallel()
	endpoint := streamBinding(nil)
	if responseMode(endpoint) != modeStreaming {
		t.Errorf("endpoint mode = %v, want streaming", responseMode(endpoint))
	}
	hook := streamBinding(nil)
	hook.Endpoint = nil
	if responseMode(hook) != modeResponseNode {
		t.Errorf("webhook mode = %v, want responseNode", responseMode(hook))
	}
}

func TestStreamNodeNamesResolveToIDs(t *testing.T) {
	t.Parallel()
	document := workflow.Document{Nodes: []workflow.Node{
		{ID: "n1", Name: "Writer"}, {ID: "n2", Name: "Classifier"}, {ID: "n3", Name: "Other"},
	}}
	got := streamNodeIDs(document, []string{"Classifier", "Writer", "Missing"})
	if strings.Join(got, ",") != "n1,n2" {
		t.Errorf("IDs = %v, want the two named nodes and nothing for the missing one", got)
	}
	if got := streamNodeIDs(document, []string{"Missing"}); got == nil || len(got) != 0 {
		t.Errorf("IDs = %#v, want an empty list, not nil, so nothing streams", got)
	}
}

// The last words a model produced land on the subscription in the same
// instant the run ends. They are sent ahead of the result, not dropped
// because the stream noticed the end first.
func TestAStreamSendsTheTailItHeardAsTheRunEnded(t *testing.T) {
	t.Parallel()
	broker := events.NewBroker(events.BrokerOptions{})
	runner := runningRunner()
	runner.onRead = func(record *execution.Record) {
		// Inside the status read the stream is not reading its
		// subscription, so these wait there while the run is reported done.
		for _, text := range []string{"last ", "words"} {
			broker.Publish(delta("writer", text))
		}
		record.Status = execution.StatusSucceeded
		record.NodeRuns = []execution.NodeRun{outputRun(1, map[string]any{"text": "last words"})}
		broker.Publish(events.Event{TenantID: streamTenant, ExecutionID: streamExecution, Type: events.ExecutionCompleted})
	}
	handler := newStreamHandler(runner, broker, Limits{})
	recorder := runStream(t, handler, runner, streamBinding(nil), nil, nil)
	parsed := parseSSE(t, recorder.Body.String())
	if got := strings.Join(deltaTexts(t, parsed), ""); got != "last words" {
		t.Errorf("deltas = %q, want the tail sent", got)
	}
	if last := parsed[len(parsed)-1]; last.name != "done" {
		t.Errorf("last event = %+v, want done after the tail", last)
	}
}

// Relayed from a worker in another process, the last deltas can still be on
// their way when this process reads the run as finished: they come ahead of
// the terminal event, so the stream waits for that before the result.
func TestAStreamWaitsForTheTailStillOnItsWay(t *testing.T) {
	t.Parallel()
	broker := events.NewBroker(events.BrokerOptions{})
	runner := runningRunner()
	relayed := make(chan struct{})
	runner.onRead = func(record *execution.Record) {
		record.Status = execution.StatusSucceeded
		record.NodeRuns = []execution.NodeRun{outputRun(1, map[string]any{"text": "late words"})}
		go func() {
			defer close(relayed)
			time.Sleep(100 * time.Millisecond)
			for _, text := range []string{"late ", "words"} {
				broker.Publish(delta("writer", text))
			}
			broker.Publish(events.Event{TenantID: streamTenant, ExecutionID: streamExecution, Type: events.ExecutionCompleted})
		}()
	}
	handler := newStreamHandler(runner, broker, Limits{})
	started := time.Now()
	recorder := runStream(t, handler, runner, streamBinding(nil), nil, nil)
	<-relayed
	if elapsed := time.Since(started); elapsed >= streamTailGrace {
		t.Errorf("the stream took %v: it waited out the grace after the terminal event arrived", elapsed)
	}
	parsed := parseSSE(t, recorder.Body.String())
	if got := strings.Join(deltaTexts(t, parsed), ""); got != "late words" {
		t.Errorf("deltas = %q, want the tail that arrived after the status", got)
	}
	if last := parsed[len(parsed)-1]; last.name != "done" {
		t.Errorf("last event = %+v, want done after the tail", last)
	}
}

// A run that ends without a terminal event on the feed (settled as crashed,
// or a relay that lost it) still ends the stream with its result, after the
// grace.
func TestAStreamEndsWithItsResultWhenNoTerminalEventComes(t *testing.T) {
	t.Parallel()
	broker := events.NewBroker(events.BrokerOptions{})
	runner := runningRunner()
	runner.onRead = func(record *execution.Record) {
		record.Status = execution.StatusFailed
	}
	handler := newStreamHandler(runner, broker, Limits{})
	started := time.Now()
	recorder := runStream(t, handler, runner, streamBinding(nil), nil, nil)
	parsed := parseSSE(t, recorder.Body.String())
	if len(parsed) != 1 || parsed[0].name != "error" {
		t.Fatalf("stream = %+v, want the failure's error event alone", parsed)
	}
	if elapsed := time.Since(started); elapsed < streamTailGrace {
		t.Errorf("the stream ended after %v, before the %v grace: it did not wait for the tail", elapsed, streamTailGrace)
	}
}

func recoveredStart() events.Event {
	return events.Event{
		TenantID: streamTenant, ExecutionID: streamExecution, Type: events.ExecutionStarted,
		Data: events.RecoveredStartData(),
	}
}

// When the worker running the stream's run dies and another recovers it, the
// text already sent is generated again: the caller is told to start over,
// once, and done still carries the one result.
func TestARecoveredRunResetsWhatTheStreamShowed(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		publish func(broker *events.Broker)
		want    []string
	}{
		"recovered after text": {
			publish: func(broker *events.Broker) {
				broker.Publish(events.Event{TenantID: streamTenant, ExecutionID: streamExecution, Type: events.ExecutionStarted})
				broker.Publish(delta("writer", "half an ans"))
				broker.Publish(recoveredStart())
				broker.Publish(delta("writer", "a whole answer"))
			},
			want: []string{"delta", "reset", "delta", "done"},
		},
		"recovered before any text": {
			publish: func(broker *events.Broker) {
				broker.Publish(recoveredStart())
				broker.Publish(delta("writer", "a whole answer"))
			},
			want: []string{"delta", "done"},
		},
		// A run resuming from a Wait node starts again without producing its
		// earlier text again, so the caller keeps it.
		"resumed after a wait": {
			publish: func(broker *events.Broker) {
				broker.Publish(delta("writer", "before the wait "))
				broker.Publish(events.Event{TenantID: streamTenant, ExecutionID: streamExecution, Type: events.ExecutionStarted})
				broker.Publish(delta("writer", "after it"))
			},
			want: []string{"delta", "delta", "done"},
		},
		// Text the caller never saw is nothing to take back.
		"recovered after text it filtered out": {
			publish: func(broker *events.Broker) {
				broker.Publish(delta("private", "hidden"))
				broker.Publish(recoveredStart())
				broker.Publish(delta("writer", "a whole answer"))
			},
			want: []string{"delta", "done"},
		},
		"recovered twice": {
			publish: func(broker *events.Broker) {
				broker.Publish(delta("writer", "one"))
				broker.Publish(recoveredStart())
				broker.Publish(delta("writer", "two"))
				broker.Publish(recoveredStart())
				broker.Publish(delta("writer", "three"))
			},
			want: []string{"delta", "reset", "delta", "reset", "delta", "done"},
		},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			broker := events.NewBroker(events.BrokerOptions{})
			runner := runningRunner()
			handler := newStreamHandler(runner, broker, Limits{})
			binding := streamBinding(map[string]any{streamNodesParameter: []string{"writer"}})
			recorder := runStream(t, handler, runner, binding,
				func() { test.publish(broker) },
				func() {
					runner.finish(execution.StatusSucceeded, outputRun(1, map[string]any{"text": "a whole answer"}))
				})
			var names []string
			for _, event := range parseSSE(t, recorder.Body.String()) {
				names = append(names, event.name)
				if event.name == "reset" && event.data != "{}" {
					t.Errorf("reset data = %q, want {}", event.data)
				}
			}
			if strings.Join(names, ",") != strings.Join(test.want, ",") {
				t.Fatalf("events = %v, want %v", names, test.want)
			}
		})
	}
}
