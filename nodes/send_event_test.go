package nodes_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/eventstream"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

func fromItem(source string) map[string]any {
	return map[string]any{"mode": "expression", "value": source}
}

// sendEvents runs a Send Event node and returns what it published, call by call.
func sendEvents(t *testing.T, parameters map[string]any, items []workflow.Item, request engine.Request) ([][]eventstream.Event, workflow.NodeOutput, error) {
	t.Helper()
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	executor, _ := executors.Lookup(nodes.SendEventExecutorID)
	var calls [][]eventstream.Event
	if request.SendEvents == nil {
		request.SendEvents = func(events []eventstream.Event) error {
			calls = append(calls, slices.Clone(events))
			return nil
		}
	}
	output, err := executor.Execute(context.Background(), workflow.IRNode{ID: "send", Name: "Send", Type: nodes.SendEventNodeType, Parameters: parameters},
		workflow.NodeInput{"main": items}, request)
	return calls, output, err
}

func TestSendEventSendsOneEventForEachItemInOneCall(t *testing.T) {
	items := []workflow.Item{{JSON: map[string]any{"user": "a", "n": 1.0}}, {JSON: map[string]any{"user": "b", "n": 2.0}}}
	for name, tc := range map[string]struct {
		parameters map[string]any
		want       []eventstream.Event
	}{
		"the item": {map[string]any{"channel": fromItem("user-{{ $json.user }}")},
			[]eventstream.Event{{Channel: "user-a", Data: `{"n":1,"user":"a"}`}, {Channel: "user-b", Data: `{"n":2,"user":"b"}`}}},
		"json": {map[string]any{"channel": "all", "eventName": "count", "send": "json", "json": fromItem(`{ "n": {{ $json.n }} }`)},
			[]eventstream.Event{{Channel: "all", Name: "count", Data: `{"n":1}`}, {Channel: "all", Name: "count", Data: `{"n":2}`}}},
		"an object": {map[string]any{"channel": "all", "send": "json", "json": fromItem("{{ $json }}")},
			[]eventstream.Event{{Channel: "all", Data: `{"n":1,"user":"a"}`}, {Channel: "all", Data: `{"n":2,"user":"b"}`}}},
		"text": {map[string]any{"channel": "all", "eventName": fromItem("{{ $json.user }}"), "send": "text", "text": "two\nlines"},
			[]eventstream.Event{{Channel: "all", Name: "a", Data: "two\nlines"}, {Channel: "all", Name: "b", Data: "two\nlines"}}},
	} {
		calls, output, err := sendEvents(t, tc.parameters, items, engine.Request{})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(calls) != 1 || !slices.Equal(calls[0], tc.want) {
			t.Errorf("%s: published %+v, want %+v together", name, calls, tc.want)
		}
		if len(output) != 1 || len(output[0]) != 2 || output[0][1].JSON["user"] != "b" {
			t.Errorf("%s: output = %+v, want the items as they came", name, output)
		}
	}
}

func TestSendEventSendsNothingWhenAnItemCannotBeSent(t *testing.T) {
	items := []workflow.Item{{JSON: map[string]any{"v": "good"}}, {JSON: map[string]any{"v": "a\nb"}}}
	for name, tc := range map[string]struct {
		parameters map[string]any
		want       string
	}{
		"a channel over two lines": {map[string]any{"channel": fromItem("{{ $json.v }}")}, "item 2: the channel holds a line break"},
		"a name over two lines":    {map[string]any{"channel": "c", "eventName": fromItem("{{ $json.v }}")}, "item 2: the event name holds a line break"},
		"no JSON":                  {map[string]any{"channel": "c", "send": "json", "json": "{nope"}, "item 1: the data is not valid JSON"},
		"too much":                 {map[string]any{"channel": "c", "send": "text", "text": strings.Repeat("x", eventstream.MaxDataBytes+1)}, "at most 65536"},
	} {
		calls, _, err := sendEvents(t, tc.parameters, items, engine.Request{})
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(calls) != 0 {
			t.Errorf("%s: error %v after %d calls, want %q and none", name, err, len(calls), tc.want)
		}
	}

	// Tolerated, the good item goes out and the bad one is reported.
	calls, _, err := sendEvents(t, map[string]any{"channel": fromItem("{{ $json.v }}")}, items, engine.Request{TolerateItemFailures: true})
	var outcomes engine.ItemOutcomes
	if !errors.As(err, &outcomes) || outcomes[0].Err != nil || outcomes[1].Err == nil || len(calls) != 1 || len(calls[0]) != 1 {
		t.Errorf("tolerated: %v after %+v", err, calls)
	}
}

func TestSendEventFailsWhenTheOthersCouldNotBeTold(t *testing.T) {
	away := errors.New("the database is away")
	_, _, err := sendEvents(t, map[string]any{"channel": "c"}, []workflow.Item{{}}, engine.Request{SendEvents: func([]eventstream.Event) error { return away }})
	var batch *engine.BatchFailure
	if !errors.Is(err, away) || !errors.As(err, &batch) {
		t.Errorf("error = %v, want the batch to fail with it", err)
	}
}

func TestRespondWithAnEventStreamNamesItsChannel(t *testing.T) {
	items := []workflow.Item{{JSON: map[string]any{"user": "a"}}}
	detail, err := respondFixture(t, map[string]any{
		"respondWith": "eventStream", "channel": fromItem("user-{{ $json.user }}"), "firstEvent": fromItem("{{ $json }}"),
	}, items, nil)
	if err != nil || detail["channel"] != "user-a" || detail["body"] != `{"user":"a"}` || detail["statusCode"] != 200.0 {
		t.Errorf("answer = %v, %v", detail, err)
	}
	// Another answer never carries a channel, whatever is left in the field.
	if detail, err = respondFixture(t, map[string]any{"respondWith": "text", "channel": "left over"}, items, nil); err != nil || detail["channel"] != nil {
		t.Errorf("a text answer = %v, %v", detail, err)
	}
	for name, parameters := range map[string]map[string]any{
		"an empty channel":        {"channel": fromItem("{{ $json.nothing }}")},
		"another status":          {"channel": "c", "responseCode": fromItem("{{ 201 }}")},
		"too large a first event": {"channel": "c", "firstEvent": strings.Repeat("x", eventstream.MaxDataBytes+1)},
	} {
		parameters["respondWith"] = "eventStream"
		if _, err := respondFixture(t, parameters, items, nil); err == nil {
			t.Errorf("%s was answered", name)
		}
	}
}
