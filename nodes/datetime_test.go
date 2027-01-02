package nodes_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
	"github.com/kilaslab/kilas-flow/nodes"
)

// runNode executes one registered node over the given items.
func runNode(t *testing.T, nodeType string, parameters map[string]any, items []workflow.Item) workflow.NodeOutput {
	t.Helper()
	output, err := tryNode(t, nodeType, parameters, items)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	return output
}

func tryNode(t *testing.T, nodeType string, parameters map[string]any, items []workflow.Item) (workflow.NodeOutput, error) {
	t.Helper()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, found := registry.Lookup(nodeType, workflow.V(1))
	if !found {
		t.Fatalf("node type %q is not registered", nodeType)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, found := executors.Lookup(definition.ExecutorID)
	if !found {
		t.Fatalf("executor %q is not registered", definition.ExecutorID)
	}
	ir := workflow.IRNode{
		ID: "n1", Name: "Node", Type: nodeType, TypeVersion: workflow.V(1),
		Parameters: parameters, Definition: definition,
	}
	return executor.Execute(context.Background(), ir, workflow.NodeInput{"main": items}, engine.Request{})
}

func TestTheDateNodeDoesEachOperationInAnExplicitZone(t *testing.T) {
	t.Parallel()

	for name, testCase := range map[string]struct {
		parameters map[string]any
		want       any
	}{
		"add milliseconds": {
			parameters: map[string]any{"operation": "addToDate", "date": "2026-01-31T00:00:00Z",
				"duration": float64(1500), "unit": "milliseconds"},
			want: "2026-01-31T00:00:01.500Z",
		},
		"subtract half a second": {
			parameters: map[string]any{"operation": "subtractFromDate", "date": "2026-01-31T00:00:00Z",
				"duration": 0.5, "unit": "seconds"},
			want: "2026-01-30T23:59:59.500Z",
		},
		"round to the millisecond": {
			parameters: map[string]any{"operation": "roundDate", "date": "2026-01-31T00:00:00.1239Z", "roundTo": "milliseconds"},
			want:       "2026-01-31T00:00:00.123Z",
		},
		"add two months lands on the calendar day": {
			parameters: map[string]any{"operation": "addToDate", "date": "2026-01-31T00:00:00Z",
				"duration": float64(2), "unit": "months"},
			want: "2026-03-31T00:00:00.000Z",
		},
		"subtract seven days": {
			parameters: map[string]any{"operation": "subtractFromDate", "date": "2026-03-08T12:00:00Z",
				"duration": float64(7), "unit": "days"},
			want: "2026-03-01T12:00:00.000Z",
		},
		"format uses Luxon tokens": {
			parameters: map[string]any{"operation": "formatDate", "date": "2026-09-05T14:30:00Z",
				"format": "cccc d MMMM yyyy 'at' HH:mm"},
			want: "Saturday 5 September 2026 at 14:30",
		},
		// A zoneless date is read in the node's zone; an offset in the value
		// wins, because the sender already said which instant they meant.
		"a zoneless date is read in the configured zone": {
			parameters: map[string]any{"operation": "formatDate", "date": "2026-09-05 09:00:00",
				"timezone": "Asia/Jakarta", "format": "yyyy-MM-dd HH:mm ZZ"},
			want: "2026-09-05 09:00 +07:00",
		},
		"an offset in the value wins over the zone": {
			parameters: map[string]any{"operation": "formatDate", "date": "2026-09-05T00:00:00Z",
				"timezone": "Asia/Jakarta", "format": "yyyy-MM-dd HH:mm"},
			want: "2026-09-05 07:00",
		},
		"round down to the start of the month": {
			parameters: map[string]any{"operation": "roundDate", "date": "2026-09-17T13:45:12Z",
				"roundTo": "months", "roundMode": "roundDown"},
			want: "2026-09-01T00:00:00.000Z",
		},
		"round up to the start of the next hour": {
			parameters: map[string]any{"operation": "roundDate", "date": "2026-09-17T13:45:12Z",
				"roundTo": "hours", "roundMode": "roundUp"},
			want: "2026-09-17T14:00:00.000Z",
		},
		"extract the weekday as cron numbers it": {
			parameters: map[string]any{"operation": "extractDate", "date": "2026-09-05T00:00:00Z", "part": "weekday"},
			want:       float64(6),
		},
		"extract the ISO week": {
			parameters: map[string]any{"operation": "extractDate", "date": "2026-09-05T00:00:00Z", "part": "week"},
			want:       float64(36),
		},
		// n8n answers a duration object keyed by unit, so a downstream
		// `{{ $json.timeDifference.days }}` resolves rather than failing.
		"compare gives a signed distance": {
			parameters: map[string]any{"operation": "getTimeBetweenDates", "date": "2026-09-05T00:00:00Z",
				"endDate": "2026-09-12T00:00:00Z", "unit": "days"},
			want: map[string]any{"days": float64(7)},
		},
		"comparing backwards is negative": {
			parameters: map[string]any{"operation": "getTimeBetweenDates", "date": "2026-09-12T00:00:00Z",
				"endDate": "2026-09-05T00:00:00Z", "unit": "days"},
			want: map[string]any{"days": float64(-7)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			output := runNode(t, nodes.DateTimeNodeType, testCase.parameters, []workflow.Item{{JSON: map[string]any{}}})
			if len(output[0]) != 1 {
				t.Fatalf("output = %#v, want one item", output[0])
			}
			got := output[0][0].JSON["date"]
			// A duration object compares by its JSON encoding rather than by
			// Go equality: test maps and expected maps are different values
			// with the same content.
			if wantMap, ok := testCase.want.(map[string]any); ok {
				gotMap, _ := got.(map[string]any)
				if len(gotMap) != len(wantMap) {
					t.Fatalf("date = %#v, want %#v", got, testCase.want)
				}
				for key, want := range wantMap {
					if gotMap[key] != want {
						t.Errorf("date[%q] = %#v, want %#v", key, gotMap[key], want)
					}
				}
				return
			}
			if got != testCase.want {
				t.Errorf("date = %#v, want %#v", got, testCase.want)
			}
		})
	}
}

// An import from n8n writes the workflow's zone as this expression when the file
// names none, because only the run knows it.
func TestTheDateNodeReadsTheWorkflowsZoneFromAnExpression(t *testing.T) {
	t.Parallel()
	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatal(err)
	}
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	executor, _ := executors.Lookup(nodes.DateTimeExecutorID)
	definition, _ := registry.Lookup("kilasflow.dateTime", workflow.V(1))
	for zone, want := range map[string]string{"Asia/Jakarta": "2026-03-02T00:00:00.000+07:00", "UTC": "2026-03-01T00:00:00.000Z", "": "2026-03-01T00:00:00.000Z"} {
		output, err := executor.Execute(context.Background(), workflow.IRNode{
			ID: "n1", Name: "Today", Type: "kilasflow.dateTime", TypeVersion: workflow.V(1), Definition: definition,
			Parameters: map[string]any{
				"operation": "roundDate", "date": "2026-03-01T20:00:00Z", "roundTo": "days", "outputField": "currentDate",
				"timezone": map[string]any{"mode": "expression", "value": "{{ $now.zoneName }}"},
			},
		}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{Workflow: expression.WorkflowContext{Timezone: zone}})
		if err != nil {
			t.Fatal(err)
		}
		if got := output[0][0].JSON["currentDate"]; got != want {
			t.Errorf("in %q: %v, want %s", zone, got, want)
		}
	}
}

// The day, the month and the distance are those of the node's zone, whatever
// offset the date came with. A node in UTC, which is also one whose zone nobody
// chose, counts in the date's own offset as it always did.
// A unit that is none left the date as it was, and an empty time zone was UTC: a reminder
// went out at once, or seven hours off.
func TestTheDateNodeRefusesASettingThatAnExpressionGotWrong(t *testing.T) {
	t.Parallel()
	given := map[string]any{"mode": "expression", "value": "{{ $json.given }}"}
	for name, test := range map[string]struct {
		parameters map[string]any
		given      any
		want       any
		says       string
	}{
		"unit":              {map[string]any{"operation": "addToDate", "duration": 1.0, "unit": given}, "fortnight", nil, `"Unit" must be one of years, months`},
		"one unit":          {map[string]any{"operation": "addToDate", "duration": 1.0, "unit": given}, "day", "2026-01-02T10:20:30.000Z", ""},
		"no unit":           {map[string]any{"operation": "subtractFromDate", "duration": 1.0, "unit": given}, "", nil, `the expression in "Unit" came to nothing`},
		"units to compare":  {map[string]any{"operation": "getTimeBetweenDates", "endDate": "2026-01-03T10:20:30Z", "unit": given}, "days,hour", map[string]any{"days": 2.0, "hours": 0.0}, ""},
		"a unit to compare": {map[string]any{"operation": "getTimeBetweenDates", "endDate": "2026-01-03", "unit": given}, "days,moons", nil, `"Unit" must be`},
		"round to":          {map[string]any{"operation": "roundDate", "roundTo": given}, "decade", nil, `"Round to" must be`},
		"round to one day":  {map[string]any{"operation": "roundDate", "roundTo": given}, "day", "2026-01-01T00:00:00.000Z", ""},
		"direction":         {map[string]any{"operation": "roundDate", "roundMode": given}, "up", nil, `"Direction" must be`},
		"part":              {map[string]any{"operation": "extractDate", "part": given}, "century", nil, `"Part" must be`},
		"no time zone":      {map[string]any{"operation": "formatDate", "timezone": given}, nil, nil, `the expression in "Timezone" came to nothing`},
		"a time zone":       {map[string]any{"operation": "formatDate", "format": "HH:mm", "timezone": given}, "Asia/Jakarta", "17:20", ""},
		"another's setting": {map[string]any{"operation": "formatDate", "format": "HH:mm", "unit": given}, "fortnight", "10:20", ""},
	} {
		test.parameters["date"] = "2026-01-01T10:20:30Z"
		output, err := tryNode(t, "kilasflow.dateTime", test.parameters, []workflow.Item{{JSON: map[string]any{"given": test.given}}})
		if test.says != "" {
			if err == nil || !strings.Contains(err.Error(), test.says) {
				t.Errorf("%s: error = %v, want %s", name, err, test.says)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(output[0][0].JSON["date"], test.want) {
			t.Errorf("%s: %v, %v, want %v", name, output, err, test.want)
		}
	}
}

func TestTheDateNodeCountsInItsZone(t *testing.T) {
	t.Parallel()
	const jakarta = "Asia/Jakarta"
	for name, test := range map[string]struct {
		zone       any
		parameters map[string]any
		want       any
	}{
		"the day":                    {jakarta, map[string]any{"operation": "extractDate", "part": "day", "date": "2026-03-01T20:00:00Z"}, 2.0},
		"the day, another offset":    {jakarta, map[string]any{"operation": "extractDate", "part": "day", "date": "2026-03-01T20:00:00-02:00"}, 2.0},
		"the day, no offset":         {jakarta, map[string]any{"operation": "extractDate", "part": "day", "date": "2026-03-01T20:00:00"}, 1.0},
		"the day, from Unix":         {jakarta, map[string]any{"operation": "extractDate", "part": "day", "date": float64(1772395200)}, 2.0},
		"the day in UTC":             {"UTC", map[string]any{"operation": "extractDate", "part": "day", "date": "2026-03-02T03:00:00+07:00"}, 2.0},
		"the day, no zone":           {nil, map[string]any{"operation": "extractDate", "part": "day", "date": "2026-03-02T03:00:00+07:00"}, 2.0},
		"a month more":               {jakarta, map[string]any{"operation": "addToDate", "unit": "months", "duration": 1.0, "date": "2026-01-31T20:00:00Z"}, "2026-03-01T03:00:00.000+07:00"},
		"a month after the 31st":     {jakarta, map[string]any{"operation": "addToDate", "unit": "months", "duration": 1.0, "date": "2026-01-31T09:00:00"}, "2026-02-28T09:00:00.000+07:00"},
		"a year after 29 February":   {jakarta, map[string]any{"operation": "addToDate", "unit": "years", "duration": 1.0, "date": "2028-02-29T09:00:00"}, "2029-02-28T09:00:00.000+07:00"},
		"a month more, no zone":      {nil, map[string]any{"operation": "addToDate", "unit": "months", "duration": 1.0, "date": "2026-02-01T03:00:00+07:00"}, "2026-02-28T20:00:00.000Z"},
		"a month less":               {jakarta, map[string]any{"operation": "subtractFromDate", "unit": "months", "duration": 1.0, "date": "2026-03-31T20:00:00Z"}, "2026-03-01T03:00:00.000+07:00"},
		"a day more over the change": {"Europe/Berlin", map[string]any{"operation": "addToDate", "unit": "days", "duration": 1.0, "date": "2026-03-28T08:00:00Z"}, "2026-03-29T09:00:00.000+02:00"},
		"months apart, no zone":      {nil, map[string]any{"operation": "getTimeBetweenDates", "unit": "months", "date": "2026-02-01T03:00:00+07:00", "endDate": "2026-02-28T20:00:00Z"}, map[string]any{"months": 1.0}},
		"months apart":               {jakarta, map[string]any{"operation": "getTimeBetweenDates", "unit": "months", "date": "2026-02-01T03:00:00+07:00", "endDate": "2026-02-28T20:00:00Z"}, map[string]any{"months": 1.0}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if test.zone != nil {
				test.parameters["timezone"] = test.zone
			}
			got := runNode(t, nodes.DateTimeNodeType, test.parameters, []workflow.Item{{JSON: map[string]any{}}})[0][0].JSON["date"]
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("date = %#v, want %#v", got, test.want)
			}
		})
	}
}

// With the zone left as it is, a date such as {{ $now }} counts in its own offset,
// as its text does. It was turned into UTC first: at 00:30 on 1 March in Jakarta
// the day was 29, the hour 17, and a month later 29 March.
func TestTheDateNodeCountsADateLikeItsText(t *testing.T) {
	t.Parallel()
	const at = "2024-03-01T00:30:00+07:00"
	for name, testCase := range map[string]struct {
		parameters map[string]any
		want       any
	}{
		"day":            {map[string]any{"operation": "extractDate", "part": "day"}, 1},
		"hour":           {map[string]any{"operation": "extractDate", "part": "hour"}, 0},
		"a month later":  {map[string]any{"operation": "addToDate", "duration": 1.0, "unit": "months"}, "2024-03-31T17:30:00.000Z"},
		"months between": {map[string]any{"operation": "getTimeBetweenDates", "endDate": "2024-04-01T00:30:00+07:00", "unit": "months"}, map[string]any{"months": 1.0}},
	} {
		for _, date := range []any{at, expr(`{{ DateTime.fromISO($json.at, {setZone: true}) }}`)} {
			testCase.parameters["date"] = date
			output := runNode(t, nodes.DateTimeNodeType, testCase.parameters, []workflow.Item{{JSON: map[string]any{"at": at}}})
			if got := output[0][0].JSON["date"]; fmt.Sprint(got) != fmt.Sprint(testCase.want) {
				t.Errorf("%s of %v = %v, want %v", name, date, got, testCase.want)
			}
		}
	}
}

func TestTheDateNodeKeepsTheIncomingItemAndNamesItsOutputField(t *testing.T) {
	t.Parallel()

	output := runNode(t, nodes.DateTimeNodeType, map[string]any{
		"operation": "extractDate", "date": "2026-09-05T00:00:00Z", "part": "year",
		"outputField": "meta.year",
	}, []workflow.Item{{JSON: map[string]any{"id": float64(7), "name": "Ada"}}})

	item := output[0][0].JSON
	if item["id"] != float64(7) || item["name"] != "Ada" {
		t.Errorf("item = %#v, want the incoming fields kept", item)
	}
	// Dot notation on, as the Set node has it, so the result nests.
	meta, _ := item["meta"].(map[string]any)
	if meta == nil || meta["year"] != float64(2026) {
		t.Errorf("item = %#v, want the year nested under meta", item)
	}
}

func TestTheDateNodeRefusesAZoneThatDependsOnTheServer(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Get(nodes.DateTimeNodeType, workflow.V(1))

	for name, zone := range map[string]string{
		"a misspelled zone":  "Asia/Jakata",
		"the server's local": "Local",
	} {
		t.Run(name, func(t *testing.T) {
			err := definition.Validate(workflow.Node{
				ID: "n1", Name: "Date", Type: nodes.DateTimeNodeType, TypeVersion: workflow.V(1),
				Parameters: map[string]any{"operation": "getCurrentDate", "timezone": zone},
			})
			if err == nil {
				t.Fatalf("Validate() accepted timezone %q", zone)
			}
		})
	}
	// A real zone is accepted, and so is one supplied by an expression, which
	// cannot be checked until the node runs.
	for _, zone := range []any{"Asia/Jakarta", "UTC", map[string]any{"mode": "expression", "value": "{{ $json.zone }}"}} {
		if err := definition.Validate(workflow.Node{
			ID: "n1", Name: "Date", Type: nodes.DateTimeNodeType, TypeVersion: workflow.V(1),
			Parameters: map[string]any{"operation": "getCurrentDate", "timezone": zone},
		}); err != nil {
			t.Errorf("Validate() with timezone %#v = %v, want accepted", zone, err)
		}
	}
}

func TestTheWaitNodeSuspendsInsteadOfHoldingAWorker(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.WaitNodeType, workflow.V(1))
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, _ := executors.Lookup(definition.ExecutorID)

	items := []workflow.Item{
		{JSON: map[string]any{"id": float64(1)}},
		{JSON: map[string]any{"id": float64(2)}},
	}
	before := time.Now()
	// One suspension for the node, not one per item: the expiry is a single
	// instant computed once, and the per-item reading would be a bug nobody
	// notices until a workflow that used to finish stopped finishing.
	_, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "n1", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"resume": "timeInterval", "amount": float64(0.15), "unit": "seconds"},
		Definition: definition,
	}, workflow.NodeInput{"main": items}, engine.Request{})
	var suspended *engine.SuspendError
	if !errors.As(err, &suspended) {
		t.Fatalf("Execute() error = %v, want suspension", err)
	}
	if suspended.Mode != engine.WaitModeInterval {
		t.Errorf("suspension mode = %q, want %q", suspended.Mode, engine.WaitModeInterval)
	}
	if until := suspended.ExpiresAt.Sub(before); until < 100*time.Millisecond || until > 5*time.Second {
		t.Errorf("suspension expires in %s, want about 0.15 seconds", until)
	}

	// A pause of zero passes straight through with no suspension.
	output := runNode(t, nodes.WaitNodeType, map[string]any{
		"resume": "timeInterval", "amount": float64(0), "unit": "seconds",
	}, items)
	if len(output[0]) != 2 || output[0][0].JSON["id"] != float64(1) {
		t.Fatalf("output = %#v, want the items passed through unchanged", output[0])
	}
}

func TestAWaitLongerThanTheServerAllowsIsRefusedRatherThanHeld(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.WaitNodeType, workflow.V(1))
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, _ := executors.Lookup(definition.ExecutorID)

	// A two-day pause is what the durable suspension exists for: it parks in
	// storage and costs no worker while it waits, so the old one-hour ceiling
	// refused exactly the waits people write.
	_, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "n1", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"resume": "timeInterval", "amount": float64(2), "unit": "days"},
		Definition: definition,
	}, workflow.NodeInput{}, engine.Request{})
	var suspended *engine.SuspendError
	if !errors.As(err, &suspended) {
		t.Fatalf("a two-day wait was not suspended: error = %v", err)
	}
	if suspended.Mode != engine.WaitModeInterval {
		t.Errorf("suspension mode = %q, want %q", suspended.Mode, engine.WaitModeInterval)
	}

	// Past the ceiling the wait still fails up front, with the limit named: a
	// wait that cannot resolve is a leak, not a pause.
	_, err = executor.Execute(context.Background(), workflow.IRNode{
		ID: "n1", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"resume": "timeInterval", "amount": float64(30), "unit": "days"},
		Definition: definition,
	}, workflow.NodeInput{}, engine.Request{})
	if err == nil {
		t.Fatal("a thirty-day wait was accepted")
	}
	if !strings.Contains(err.Error(), nodes.MaxWaitDuration.String()) {
		t.Errorf("error = %v, want the server's limit named", err)
	}
}

func TestAWaitUntilATimeAlreadyPastResumesImmediately(t *testing.T) {
	t.Parallel()

	started := time.Now()
	output := runNode(t, nodes.WaitNodeType, map[string]any{
		"resume": "specificTime", "dateTime": "2020-01-01T00:00:00Z", "timezone": "UTC",
	}, []workflow.Item{{JSON: map[string]any{"id": float64(1)}}})
	// A workflow that waits until 09:00 and runs late is simply already there.
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("a past time held the execution for %s", elapsed)
	}
	if len(output[0]) != 1 {
		t.Fatalf("output = %#v, want the item passed through", output[0])
	}
}

func TestTheWaitNodeSuspendsOnTheModesThatWaitForACall(t *testing.T) {
	t.Parallel()

	registry := node.NewRegistry()
	if err := nodes.RegisterAll(registry); err != nil {
		t.Fatalf("RegisterAll() error = %v", err)
	}
	definition, _ := registry.Lookup(nodes.WaitNodeType, workflow.V(1))
	executors := engine.NewRegistry()
	if err := nodes.RegisterExecutors(executors, localPolicy(), sqlGuard(), nil, nil, nil); err != nil {
		t.Fatalf("RegisterExecutors() error = %v", err)
	}
	executor, _ := executors.Lookup(definition.ExecutorID)
	items := []workflow.Item{{JSON: map[string]any{"id": float64(1)}}}

	suspend := func(parameters map[string]any) *engine.SuspendError {
		t.Helper()
		_, err := executor.Execute(context.Background(), workflow.IRNode{
			ID: "n1", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
			Parameters: parameters, Definition: definition,
		}, workflow.NodeInput{"main": items}, engine.Request{})
		var suspended *engine.SuspendError
		if !errors.As(err, &suspended) {
			t.Fatalf("Execute(%v) error = %v, want a suspension", parameters["resume"], err)
		}
		return suspended
	}

	// A webhook wait with no limit is held as a webhook wait: it ends when
	// something calls the resume URL, and the engine's own wait lifetime is
	// what stops it outliving everyone's memory of it.
	webhook := suspend(map[string]any{"resume": "webhook"})
	if webhook.Mode != engine.WaitModeWebhook {
		t.Errorf("webhook mode = %q, want %q", webhook.Mode, engine.WaitModeWebhook)
	}
	if !webhook.ExpiresAt.IsZero() {
		t.Errorf("webhook expiry = %s, want the engine's default lifetime applied at the service boundary", webhook.ExpiresAt)
	}

	// A form wait is this installation's approval page: a human approves or
	// rejects, and the run continues with that decision.
	form := suspend(map[string]any{"resume": "form"})
	if form.Mode != engine.WaitModeApproval {
		t.Errorf("form mode = %q, want %q", form.Mode, engine.WaitModeApproval)
	}

	// With a limit it is held as a timer instead, because the limit is what
	// resumes it: a call may still end it early, but nothing arriving is no
	// longer a failure the way an unanswered approval is.
	limited := suspend(map[string]any{
		"resume": "webhook", "limitWaitTime": true, "limitType": "afterTimeInterval",
		"limitAmount": float64(30), "limitUnit": "minutes",
	})
	if limited.Mode != engine.WaitModeInterval {
		t.Errorf("limited webhook mode = %q, want %q", limited.Mode, engine.WaitModeInterval)
	}
	if until := time.Until(limited.ExpiresAt); until < 29*time.Minute || until > 31*time.Minute {
		t.Errorf("limited webhook expires in %s, want about 30 minutes", until)
	}

	// Either one goes on with a POST unless it says otherwise, and a timer asks for none.
	for _, test := range []struct {
		parameters map[string]any
		want       string
	}{
		{map[string]any{"resume": "webhook"}, "POST"},
		{map[string]any{"resume": "webhook", "httpMethod": "GET"}, "GET"},
		{map[string]any{"resume": "webhook", "httpMethod": "any", "limitWaitTime": true}, "ANY"},
		{map[string]any{"resume": "timeInterval", "httpMethod": "GET"}, ""},
		{map[string]any{"resume": "form", "httpMethod": "GET"}, ""},
	} {
		if got := suspend(test.parameters).ResumeMethod; got != test.want {
			t.Errorf("%v asks for %q, want %q", test.parameters, got, test.want)
		}
	}

	// An approval stays one with a limit, so the answer keeps its page and its
	// shape; the limit goes with it.
	asked := suspend(map[string]any{"resume": "form", "limitWaitTime": true, "limitAmount": float64(1), "limitUnit": "days"})
	if asked.Mode != engine.WaitModeApproval || !asked.ContinueAtLimit || time.Until(asked.ExpiresAt) < 23*time.Hour {
		t.Errorf("limited approval = %+v, want an approval that continues at its limit", asked)
	}

	// The same limit written as a clock time is an absolute one.
	at := suspend(map[string]any{
		"resume": "webhook", "limitWaitTime": true, "limitType": "atSpecifiedTime",
		"limitAt": time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339),
	})
	if at.Mode != engine.WaitModeUntil {
		t.Errorf("at-specified-time limit mode = %q, want %q", at.Mode, engine.WaitModeUntil)
	}

	// A limit already past resumes the node immediately, exactly as a pause of
	// zero does: there is nothing left to wait for.
	if _, err := executor.Execute(context.Background(), workflow.IRNode{
		ID: "n1", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{
			"resume": "webhook", "limitWaitTime": true, "limitType": "atSpecifiedTime",
			"limitAt": "2020-01-01T00:00:00Z",
		},
		Definition: definition,
	}, workflow.NodeInput{"main": items}, engine.Request{}); err != nil {
		t.Fatalf("Execute(past limit) error = %v, want the items passed through", err)
	}

	// Every mode above must validate: the node's own validation is what the
	// editor shows before a workflow is activated.
	for _, parameters := range []map[string]any{
		{"resume": "webhook"},
		{"resume": "form"},
		{"resume": "webhook", "limitWaitTime": true, "limitType": "afterTimeInterval", "limitAmount": float64(1), "limitUnit": "hours"},
		{"resume": "webhook", "limitWaitTime": true, "limitType": "atSpecifiedTime", "limitAt": "2026-01-01T00:00:00Z"},
	} {
		if err := definition.Validate(workflow.Node{ID: "n1", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1), Parameters: parameters}); err != nil {
			t.Errorf("Validate(%v) error = %v", parameters, err)
		}
	}
	// A limit at a specified time with no time is the one shape worth refusing
	// before it runs: the wait would otherwise never end on its own.
	err := definition.Validate(workflow.Node{
		ID: "n1", Name: "Wait", Type: nodes.WaitNodeType, TypeVersion: workflow.V(1),
		Parameters: map[string]any{"resume": "webhook", "limitWaitTime": true, "limitType": "atSpecifiedTime"},
	})
	if err == nil {
		t.Error("Validate() accepted a limit at a specified time with no time")
	}
}

// An hour and a half is an hour and a half: the node added one hour and said
// nothing. What is left of a whole unit is counted on the clock, as n8n does.
func TestTheDateNodeMovesADateByAFraction(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		amount float64
		unit   string
		want   string
	}{
		{1.5, "hours", "2026-03-15T12:00:00.000Z"},
		{-2.25, "minutes", "2026-03-15T10:27:45.000Z"},
		{1.5, "days", "2026-03-16T22:30:00.000Z"},
		{0.5, "weeks", "2026-03-18T22:30:00.000Z"},
		{0.5, "months", "2026-03-30T10:30:00.000Z"},
		{-1.5, "months", "2026-01-31T10:30:00.000Z"},
		{1.5, "years", "2027-09-13T22:30:00.000Z"},
		{2, "days", "2026-03-17T10:30:00.000Z"},
	} {
		output := runNode(t, nodes.DateTimeNodeType, map[string]any{
			"operation": "addToDate", "date": "2026-03-15T10:30:00Z", "duration": test.amount, "unit": test.unit, "outputField": "moved",
		}, []workflow.Item{{JSON: map[string]any{}}})
		if got := output[0][0].JSON["moved"]; got != test.want {
			t.Errorf("%v %s = %v, want %s", test.amount, test.unit, got, test.want)
		}
	}
}

// Hours and days are those of the clock on the wall, in a zone with a half hour
// and on the days the clocks change, and what a step adds is what it counts.
func TestTheDateNodeCountsOnTheWallClock(t *testing.T) {
	t.Parallel()

	round := func(zone, date, unit, mode string) map[string]any {
		return map[string]any{"operation": "roundDate", "timezone": zone, "date": date, "roundTo": unit, "roundMode": mode}
	}
	between := func(zone, date, end, unit string) map[string]any {
		return map[string]any{"operation": "getTimeBetweenDates", "timezone": zone, "date": date, "endDate": end, "unit": unit}
	}
	for name, test := range map[string]struct {
		parameters map[string]any
		want       any
	}{
		"an hour in Kolkata":        {round("Asia/Kolkata", "2026-02-01T10:45:12.5", "hours", "roundDown"), "2026-02-01T10:00:00+05:30"},
		"the next hour in Kolkata":  {round("Asia/Kolkata", "2026-02-01T10:15:00", "hours", "roundUp"), "2026-02-01T11:00:00+05:30"},
		"an hour in Kathmandu":      {round("Asia/Kathmandu", "2026-02-01T10:40:00", "hours", "roundDown"), "2026-02-01T10:00:00+05:45"},
		"an hour in Jakarta":        {round("Asia/Jakarta", "2026-02-01T10:45:00", "hours", "roundDown"), "2026-02-01T10:00:00+07:00"},
		"days over a short one":     {between("America/New_York", "2026-03-07", "2026-03-09", "days"), map[string]any{"days": 2.0}},
		"back over a short one":     {between("America/New_York", "2026-03-09", "2026-03-07", "days"), map[string]any{"days": -2.0}},
		"a week with a short day":   {between("America/New_York", "2026-03-06", "2026-03-13", "weeks"), map[string]any{"weeks": 1.0}},
		"days over a long one":      {between("America/New_York", "2026-10-31", "2026-11-02", "days"), map[string]any{"days": 2.0}},
		"two hours over midnight":   {between("Asia/Jakarta", "2026-02-01T23:00:00", "2026-02-02T01:00:00", "days"), map[string]any{"days": 0.0}},
		"a month to its last day":   {between("Asia/Jakarta", "2026-01-31", "2026-02-28", "months"), map[string]any{"months": 1.0}},
		"a month but for an hour":   {between("Asia/Jakarta", "2026-01-15T10:00:00", "2026-02-15T09:00:00", "months"), map[string]any{"months": 0.0}},
		"a month back":              {between("Asia/Jakarta", "2026-03-31", "2026-02-28", "months"), map[string]any{"months": -1.0}},
		"a year from the leap day":  {between("Asia/Jakarta", "2024-02-29", "2025-02-28", "years"), map[string]any{"years": 1.0}},
		"offsets of two dates, UTC": {between("UTC", "2026-02-02T01:00:00+07:00", "2026-02-02T20:00:00Z", "days"), map[string]any{"days": 1.0}},
	} {
		// The differences are those of a step from before 0.2.0, in whole units.
		ir := flowNode(t, nodes.DateTimeNodeType, test.parameters)
		ir.Settings = map[string]any{workflow.OldResultsSetting: true}
		output, err := flowExecutor(t, nodes.DateTimeExecutorID).Execute(t.Context(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{})
		if err != nil {
			t.Fatal(err)
		}
		if got := output[0][0].JSON["date"]; !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s = %v, want %v", name, got, test.want)
		}
	}
}

// What n8n's Date & Time gives for the time between two dates, which is Luxon's diff():
// the wanted values are from Luxon itself.
func TestTheTimeBetweenTwoDatesIsLuxons(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		zone, from, to, units string
		want                  map[string]float64
	}{
		{"America/New_York", "2026-03-07", "2026-03-09", "days", map[string]float64{"days": 2}},
		{"America/New_York", "2026-03-09", "2026-03-07", "days", map[string]float64{"days": -2}},
		{"America/New_York", "2026-03-06", "2026-03-13", "weeks", map[string]float64{"weeks": 1}},
		{"America/New_York", "2026-10-31", "2026-11-02T06:00:00", "days", map[string]float64{"days": 2.25}},
		{"Asia/Jakarta", "2026-02-01T23:00:00", "2026-02-02T01:00:00", "days", map[string]float64{"days": 0.08333333333333333}},
		{"Asia/Jakarta", "2026-01-31", "2026-02-28", "months", map[string]float64{"months": 1}},
		{"Asia/Jakarta", "2026-01-15T10:00:00", "2026-02-15T09:00:00", "months", map[string]float64{"months": 0.9986559139784946}},
		{"Asia/Jakarta", "2026-03-31", "2026-02-28", "months", map[string]float64{"months": -1.096774193548387}},
		{"Asia/Jakarta", "2024-02-29", "2025-02-28", "years", map[string]float64{"years": 1}},
		{"UTC", "2026-02-02T01:00:00+07:00", "2026-02-02T20:00:00Z", "days", map[string]float64{"days": 1.0833333333333333}},
		{"Asia/Jakarta", "2026-01-01T00:00:00", "2026-02-13T10:30:00", "days", map[string]float64{"days": 43.4375}},
		{"Asia/Jakarta", "2026-02-01", "2026-02-02T03:00:00", "days,hours", map[string]float64{"days": 1, "hours": 3}},
		{"Asia/Jakarta", "2026-02-02T03:30:00", "2026-02-01", "days,hours", map[string]float64{"days": -1, "hours": -3.5}},
		{"Asia/Jakarta", "2024-01-31T08:00:00", "2026-04-15T20:15:30.250", "years,months,days,hours,minutes", map[string]float64{"years": 2, "months": 2, "days": 15, "hours": 12, "minutes": 15.50416666666672}},
		{"UTC", "2026-02-01T03:00:00+07:00", "2026-02-28T20:00:00Z", "months", map[string]float64{"months": 1}},
		{"UTC", "2026-01-31T20:00:00Z", "2026-03-15T03:00:00+07:00", "months,days", map[string]float64{"months": 1, "days": 14}},
		{"Asia/Jakarta", "2026-02-01", "2026-02-01T00:00:01.5", "seconds", map[string]float64{"seconds": 1.5}},
		{"Asia/Jakarta", "2026-02-01", "2026-02-01T00:45:00", "hours", map[string]float64{"hours": 0.75}},
	} {
		got := runNode(t, nodes.DateTimeNodeType, map[string]any{
			"operation": "getTimeBetweenDates", "timezone": test.zone, "date": test.from, "endDate": test.to, "unit": test.units,
		}, []workflow.Item{{JSON: map[string]any{}}})[0][0].JSON["date"].(map[string]any)
		same := len(got) == len(test.want)
		for unit, want := range test.want {
			number, _ := got[unit].(float64)
			same = same && math.Abs(number-want) < 1e-9
		}
		if !same {
			t.Errorf("from %s to %s in %s = %v, want %v", test.from, test.to, test.units, got, test.want)
		}
	}
}

// The milliseconds of a date were dropped, and its text was not the one that an
// expression and n8n write.
func TestTheDateNodeWritesMilliseconds(t *testing.T) {
	t.Parallel()
	for operation, want := range map[string][2]string{
		"addToDate": {"2026-02-02T00:30:00.250+07:00", "2026-02-02T00:30:00+07:00"},
		"roundDate": {"2026-02-01T00:00:00.000+07:00", "2026-02-01T00:00:00+07:00"},
	} {
		for index, settings := range []map[string]any{nil, {workflow.OldResultsSetting: true}} {
			ir := flowNode(t, nodes.DateTimeNodeType, map[string]any{"operation": operation, "date": "2026-02-01T00:30:00.250+07:00", "timezone": "Asia/Jakarta", "duration": 1.0, "unit": "days"})
			ir.Settings = settings
			output, err := flowExecutor(t, nodes.DateTimeExecutorID).Execute(t.Context(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{})
			if err != nil {
				t.Fatal(err)
			}
			if got := output[0][0].JSON["date"]; got != want[index] {
				t.Errorf("%s with %v = %v, want %s", operation, settings, got, want[index])
			}
		}
	}
}

// A reminder in {{ $json.days }} days went out today when an item had no days.
func TestAnAmountThatCameToNothingIsRefused(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]string{
		"{{ $json.days }}": "2026-03-18T10:30:00.000Z", "{{ $json.text }}": "2026-03-18T10:30:00.000Z", "{{ $json.zero }}": "2026-03-15T10:30:00.000Z",
		"{{ $json.gone ?? 1 }}": "2026-03-16T10:30:00.000Z", "{{ $json.gone }}": "", "{{ $json.empty }}": "", "{{ $json.list }}": "",
	} {
		for _, operation := range []string{"addToDate", "subtractFromDate"} {
			ir := flowNode(t, nodes.DateTimeNodeType, map[string]any{"operation": operation, "date": "2026-03-15T10:30:00Z", "duration": asExpression(value), "unit": "days"})
			run := func() (any, error) {
				output, err := flowExecutor(t, nodes.DateTimeExecutorID).Execute(t.Context(), ir, workflow.NodeInput{"main": {{JSON: map[string]any{
					"days": 3, "text": "3", "zero": 0, "empty": "", "list": []any{}}}}}, engine.Request{})
				if err != nil {
					return nil, err
				}
				return output[0][0].JSON["date"], nil
			}
			got, err := run()
			switch {
			case want == "":
				if err == nil || !strings.Contains(err.Error(), `"Amount" must be a number, not`) {
					t.Errorf("%s by %s = %v, %v, want it refused", operation, value, got, err)
				}
				ir.Settings = map[string]any{workflow.OldResultsSetting: true}
				if got, err := run(); err != nil || got != "2026-03-15T10:30:00Z" {
					t.Errorf("a saved step, %s by %s = %v, %v", operation, value, got, err)
				}
			case err != nil || operation == "addToDate" && got != want:
				t.Errorf("%s by %s = %v, %v, want %s", operation, value, got, err, want)
			}
		}
	}
}

// 1e18 months after a date was some other date, and 300 years in hours one in 1734.
func TestAnAmountThatLeadsToNoDateIsRefused(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		amount float64
		unit   string
		want   string
	}{
		{1e18, "months", ""}, {-1e18, "days", ""}, {1e300, "seconds", ""}, {9000, "years", ""}, {-2100, "years", ""},
		{300 * 365 * 24, "hours", "2326-01-02T10:30:00.000Z"}, {7973, "years", "9999-03-15T10:30:00.000Z"}, {-1000, "years", "1026-03-15T10:30:00.000Z"},
	} {
		output, err := flowExecutor(t, nodes.DateTimeExecutorID).Execute(t.Context(), flowNode(t, nodes.DateTimeNodeType, map[string]any{
			"operation": "addToDate", "date": "2026-03-15T10:30:00Z", "duration": test.amount, "unit": test.unit}), nil, engine.Request{})
		if test.want == "" {
			if err == nil || !strings.Contains(err.Error(), "outside the years 0 to 9999") {
				t.Errorf("%v %s = %v, %v, want it refused", test.amount, test.unit, output, err)
			}
		} else if err != nil || output[0][0].JSON["date"] != test.want {
			t.Errorf("%v %s = %v, %v, want %s", test.amount, test.unit, output, err, test.want)
		}
	}
}

func TestTheDateNodeWritesIndonesian(t *testing.T) {
	t.Parallel()
	for language, want := range map[any]string{nil: "Monday, 3 August 2026", "en": "Monday, 3 August 2026", "id": "Senin, 3 Agustus 2026"} {
		parameters := map[string]any{"operation": "formatDate", "date": "2026-08-03T13:05:09+07:00", "format": "cccc, d MMMM yyyy", "timezone": "Asia/Jakarta"}
		if language != nil {
			parameters["locale"] = language
		}
		if got := runNode(t, nodes.DateTimeNodeType, parameters, []workflow.Item{{JSON: map[string]any{}}})[0][0].JSON["date"]; got != want {
			t.Errorf("language %v = %v, want %s", language, got, want)
		}
	}
}

// n8n gives the result alone unless it is told to keep the item's fields, and can write
// the time between two dates as text.
func TestTheDateNodeGivesItsResultAlone(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		from, to, units, want string
	}{
		"nothing between":  {"2026-01-01", "2026-01-01", "years,weeks", "PT0S"},
		"backwards":        {"2026-01-02", "2026-01-01", "days,hours", "P-1D"},
		"milliseconds":     {"2026-01-01T00:00:00Z", "2026-01-01T00:01:07.123Z", "minutes,seconds,milliseconds", "PT1M7.123S"},
		"every unit":       {"2026-01-01T00:00:00Z", "2027-09-13T01:00:01.5Z", "years,months,weeks,days,hours,minutes,seconds,milliseconds", "P1Y8M1W5DT1H1.5S"},
		"part of a second": {"2026-01-01T00:00:00Z", "2026-01-01T00:00:01.123Z", "seconds", "PT1.123S"},
	} {
		got := runNode(t, nodes.DateTimeNodeType, map[string]any{
			"operation": "getTimeBetweenDates", "date": test.from, "endDate": test.to, "unit": test.units,
			"isoString": true, "includeInputFields": false, "outputField": "apart",
		}, []workflow.Item{{JSON: map[string]any{"id": 7.0}}})[0][0].JSON
		if want := map[string]any{"apart": test.want}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
}

// In Santiago the clocks go from 23:59 to 01:00 on 6 September 2026.
func TestTheDateNodeRoundsToADayWithoutAMidnight(t *testing.T) {
	t.Parallel()
	for mode, want := range map[string]string{"roundDown": "2026-09-06T01:00:00.000-03:00", "roundUp": "2026-09-07T00:00:00.000-03:00"} {
		got := runNode(t, nodes.DateTimeNodeType, map[string]any{
			"operation": "roundDate", "date": "2026-09-06T12:00:00", "timezone": "America/Santiago", "roundTo": "days", "roundMode": mode,
		}, []workflow.Item{{JSON: map[string]any{}}})[0][0].JSON["date"]
		if got != want {
			t.Errorf("%s = %v, want %s", mode, got, want)
		}
	}
}
