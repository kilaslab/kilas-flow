package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func TestANumberWrittenAsTextIsThatNumber(t *testing.T) {
	for value, want := range map[any]float64{
		"3": 3, " 3 ": 3, "1.5": 1.5, "0.500": 0.5, "1.25": 1.25, "1000.500": 1000.5, "1e3": 1000, "-1": -1, "+2": 2,
		3.5: 3.5, 4: 4, json.Number("7"): 7,
	} {
		if got, ok := numberIn(value); !ok || got != want {
			t.Errorf("numberIn(%#v) = %v, %v, want %v", value, got, ok, want)
		}
	}
	// None, and never another number: "1.000" is one here and a thousand there.
	for _, value := range []any{"", " ", nil, "abc", "3 days", "0x10", "0x1p4", "3,5", "1.000", "-6.200", "1.000.000", "1,000", "1_000", "NaN", "Infinity", "1e999", true, []any{3.0}, json.Number("x")} {
		if got, ok := numberIn(value); ok || got != 0 || numberValue(value) != 0 {
			t.Errorf("numberIn(%#v) = %v, %v, want no number", value, got, ok)
		}
	}
}

func TestWaitTakesItsAmountAsText(t *testing.T) {
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	marked := func(value string) any { return map[string]any{"mode": "expression", "value": value} }
	item := workflow.Item{JSON: map[string]any{"text": "3", "number": 3.0, "word": "abc", "comma": "1,5", "dot": "1.500", "past": -2.0, "huge": "1e300"}}
	for name, test := range map[string]struct {
		amount any
		pause  time.Duration
		says   string
	}{
		"number":       {marked("{{ $json.number }}"), 3 * time.Minute, ""},
		"text":         {marked("{{ $json.text }}"), 3 * time.Minute, ""},
		"written out":  {"3", 3 * time.Minute, ""},
		"already past": {marked("{{ $json.past }}"), 0, ""},
		"zero":         {0.0, 0, ""},
		"zero as text": {"0", 0, ""},
		"not set":      {nil, time.Minute, ""},
		"nothing":      {marked("{{ $json.gone }}"), 0, "must be a number, not empty"},
		"left empty":   {"", 0, `must be a number, not ""`},
		"a word":       {marked("{{ $json.word }}"), 0, `must be a number, not "abc"`},
		"a comma":      {marked("{{ $json.comma }}"), 0, `must be a number, not "1,5"`},
		"two readings": {marked("{{ $json.dot }}"), 0, `is "1.500", which can be 1.5 or 1500: write {{ Number(…) }}`},
		"braces":       {"{{ $json.text }}", 0, "as plain text: switch it to Expression"},
		"too long":     {marked("{{ $json.huge }}"), 0, "longer than this server's limit"},
	} {
		for label, parameters := range map[string]map[string]any{
			"Wait amount":  {"resume": "timeInterval", "unit": "minutes", "amount": test.amount},
			"Limit amount": {"resume": "webhook", "limitWaitTime": true, "limitUnit": "minutes", "limitAmount": test.amount},
		} {
			output, err := executeWait(context.Background(), workflow.IRNode{ID: "w", Name: "Pause", Parameters: parameters},
				workflow.NodeInput{"main": {item}}, engine.Request{Now: func() time.Time { return now }})
			var suspended *engine.SuspendError
			switch {
			case test.says != "":
				if err == nil || errors.As(err, &suspended) || !strings.Contains(err.Error(), test.says) ||
					!strings.Contains(err.Error(), label) && name != "too long" {
					t.Errorf("%s, %s: %v, want %s", label, name, err, test.says)
				}
			case test.pause == 0:
				if err != nil || len(output[0]) != 1 {
					t.Errorf("%s, %s: %v %v, want its items at once", label, name, output, err)
				}
			default:
				if !errors.As(err, &suspended) || !suspended.ExpiresAt.Equal(now.Add(test.pause)) {
					t.Errorf("%s, %s: %v, want a pause of %s", label, name, err, test.pause)
				}
			}
		}
	}
}

func TestOtherSettingsTakeANumberAsText(t *testing.T) {
	for duration, want := range map[any]string{"3": "2026-02-03", 3.0: "2026-02-03", " -1 ": "2026-01-30", "": "2026-01-31", nil: "2026-01-31"} {
		got, err := applyDateOperation(map[string]any{"operation": dateOperationAdd, "date": "2026-01-31", "duration": duration, "unit": "days"}, time.Time{}, false)
		if text, _ := got.(string); err != nil || !strings.HasPrefix(text, want) {
			t.Errorf("add %#v days = %v, %v, want %s", duration, got, err, want)
		}
	}
	if got, err := applyDateOperation(map[string]any{"operation": dateOperationSubtract, "date": "2026-01-31", "duration": "1.000", "unit": "days"}, time.Time{}, false); err == nil || !strings.Contains(err.Error(), "can be 1 or 1000") {
		t.Errorf("subtract 1.000 days = %v, %v, want it refused, and why", got, err)
	}
	for value, want := range map[any]float64{"-6.200": -6.2, " 106.816 ": 106.816, 3.0: 3, "0": 0} {
		if got, err := whatsAppDegrees(value, "Latitude"); err != nil || got != want {
			t.Errorf("degrees %#v = %v, %v, want %v", value, got, err, want)
		}
	}
	for _, value := range []any{nil, "", "abc", "6,2", "NaN", "Inf"} {
		if got, err := whatsAppDegrees(value, "Latitude"); err == nil {
			t.Errorf("degrees %#v = %v, want it refused", value, got)
		}
	}
}

func TestSetDuplicatesNoMoreThanFits(t *testing.T) {
	for _, count := range []any{9.3e18, "1e300"} {
		ctx, _ := runmemory.Begin(t.Context(), runmemory.New(1<<20, false).Account())
		output, err := executeSet(ctx, workflow.IRNode{ID: "s", Name: "Copies", Parameters: map[string]any{
			"assignments": map[string]any{"a": "1"}, "duplicateItem": true, "duplicateCount": count,
		}}, workflow.NodeInput{"main": {{JSON: map[string]any{}}}}, engine.Request{})
		if err == nil {
			t.Errorf("%v copies gave %d items, want them refused", count, len(output[0]))
		}
	}
}
