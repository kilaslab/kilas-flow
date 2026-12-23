package n8n_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/interop/n8n"
)

// A schedule is set before there is a run, so of an expression in one only a
// constant can be taken. It used to be read as zero: {{ 9 }} ran at midnight.
func TestAScheduleTakesAConstantUnderAnExpressionMark(t *testing.T) {
	t.Parallel()
	day := func(hour, minute float64) map[string]any {
		return map[string]any{"field": "days", "daysInterval": 1.0, "triggerAtHour": hour, "triggerAtMinute": minute}
	}
	for name, test := range map[string]struct {
		nodeType   string
		parameters string
		want       map[string]any
	}{
		"hour and minute": {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"field":"days","daysInterval":1,"triggerAtHour":"={{ 9 }}","triggerAtMinute":"={{ 30 }}"}]}}`, day(9, 30)},
		"every six hours": {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"field":"hours","hoursInterval":"={{ 6 }}"}]}}`, map[string]any{"field": "hours", "hoursInterval": 6.0}},
		"weekday":         {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"field":"weeks","triggerAtDay":["={{ 1 }}",3]}]}}`, map[string]any{"field": "weeks", "triggerAtDay": []any{1.0, 3.0}}},
		"cron text":       {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"field":"cronExpression","expression":"=0 9 * * *"}]}}`, map[string]any{"field": "cronExpression", "expression": "0 9 * * *"}},
		// n8n hides the hour of an hourly rule and does not read it.
		"left in a hidden field": {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"field":"hours","hoursInterval":2,"triggerAtHour":"={{ $vars.h }}"}]}}`,
			map[string]any{"field": "hours", "hoursInterval": 2.0, "triggerAtHour": expressionMarker("{{ $vars.h }}")}},
		"legacy cron":          {"n8n-nodes-base.cron", `{"triggerTimes":{"item":[{"hour":"={{ 9 }}","minute":"=30"}]}}`, day(9, 30)},
		"legacy cron text":     {"n8n-nodes-base.cron", `{"triggerTimes":{"item":[{"mode":"custom","cronExpression":"={{ '0 9 * * *' }}"}]}}`, map[string]any{"field": "cronExpression", "expression": "0 9 * * *"}},
		"legacy interval":      {"n8n-nodes-base.interval", `{"interval":"={{ 6 }}","unit":"hours"}`, map[string]any{"field": "hours", "hoursInterval": 6.0, "triggerAtHour": 0.0, "triggerAtMinute": 0.0}},
		"legacy interval unit": {"n8n-nodes-base.interval", `{"interval":6,"unit":"=minutes"}`, map[string]any{"field": "minutes", "minutesInterval": 6.0, "triggerAtHour": 0.0, "triggerAtMinute": 0.0}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(test.nodeType, 1, test.parameters))
			if got := intervalAt(t, result.Document, "Legacy", 0); !reflect.DeepEqual(got, test.want) {
				t.Errorf("interval = %#v, want %#v", got, test.want)
			}
			if blocking := blockingFor(result, "Legacy"); len(blocking) > 0 {
				t.Errorf("blocking issues = %+v, want none", blocking)
			}
		})
	}
}

// Any other value leaves its rule out and says which field to set. The rules
// beside it are kept.
func TestAScheduleWithoutAFixedTimeIsRefused(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		nodeType   string
		parameters string
		field      string
		shown      string
		kept       int
	}{
		"hour":            {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"triggerAtHour":"={{ $vars.h }}"},{"triggerAtHour":7}]}}`, "rule.interval[0].triggerAtHour", "$vars.h", 1},
		"minute":          {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"field":"hours","triggerAtMinute":"={{ $vars.m }}"}]}}`, "rule.interval[0].triggerAtMinute", "$vars.m", 0},
		"interval amount": {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"triggerAtHour":7},{"field":"hours","hoursInterval":"={{ $vars.n }}"}]}}`, "rule.interval[1].hoursInterval", "$vars.n", 1},
		"weekday":         {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"field":"weeks","triggerAtDay":["={{ $vars.d }}"]}]}}`, "rule.interval[0].triggerAtDay", "$vars.d", 0},
		"kind":            {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"field":"={{ $vars.f }}"}]}}`, "rule.interval[0].field", "$vars.f", 0},
		"cron":            {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"field":"cronExpression","expression":"={{ $vars.c }}"}]}}`, "rule.interval[0].expression", "$vars.c", 0},
		"whole rule":      {"n8n-nodes-base.scheduleTrigger", `{"rule":"={{ $vars.r }}"}`, "rule", "$vars.r", 0},
		"every rule":      {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":"={{ $vars.r }}"}}`, "rule.interval", "$vars.r", 0},
		"no number":       {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"triggerAtHour":"nine"}]}}`, "rule.interval[0].triggerAtHour", "nine", 0},
		"a list":          {"n8n-nodes-base.scheduleTrigger", `{"rule":{"interval":[{"triggerAtHour":[]}]}}`, "rule.interval[0].triggerAtHour", "not a value", 0},
		"legacy cron":     {"n8n-nodes-base.cron", `{"triggerTimes":{"item":[{"hour":"={{ $vars.h }}"},{"hour":7}]}}`, "triggerTimes.item[0].hour", "$vars.h", 1},
		"legacy interval": {"n8n-nodes-base.interval", `{"interval":"={{ $vars.n }}","unit":"hours"}`, "interval", "$vars.n", 0},
		"legacy unit":     {"n8n-nodes-base.interval", `{"interval":6,"unit":"={{ $vars.u }}"}`, "unit", "$vars.u", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(test.nodeType, 1, test.parameters))
			blocking := blockingFor(result, "Legacy")
			if len(blocking) != 1 || blocking[0].Field != test.field || !strings.Contains(blocking[0].Reason, test.shown) {
				t.Fatalf("blocking issues = %+v, want one on %s that shows %q", blocking, test.field, test.shown)
			}
			rule, _ := nodeByName(result.Document, "Legacy").Parameters["rule"].(map[string]any)
			if kept, isList := rule["interval"].([]any); !isList || len(kept) != test.kept {
				t.Errorf("rule = %#v, want %d of its intervals", rule, test.kept)
			}
		})
	}
}

// A polling trigger looks between runs, so it evaluates nothing either: not
// when to look, and not what to look at.
func TestAPollingTriggerTakesConstantsAndRefusesExpressions(t *testing.T) {
	t.Parallel()
	for _, nodeType := range []string{
		"n8n-nodes-base.gmailTrigger", "n8n-nodes-base.emailReadImap", "n8n-nodes-base.googleCalendarTrigger",
		"n8n-nodes-base.googleDriveTrigger", "n8n-nodes-base.googleSheetsTrigger", "n8n-nodes-base.rssFeedReadTrigger",
	} {
		t.Run(nodeType, func(t *testing.T) {
			t.Parallel()
			result := importFixture(t, legacyNodeFixture(nodeType, 1,
				`{"pollTimes":{"item":[{"mode":"everyDay","hour":"={{ 9 }}"},{"mode":"custom","cronExpression":"=0 9 * * *"},{"mode":"everyX","value":"={{ $vars.v }}"}]}}`))
			times, _ := nodeByName(result.Document, "Legacy").Parameters["pollTimes"].(map[string]any)
			want := []any{
				map[string]any{"mode": "everyDay", "hour": 9.0}, map[string]any{"mode": "custom", "cronExpression": "0 9 * * *"},
				map[string]any{"mode": "everyX", "value": expressionMarker("{{ $vars.v }}")},
			}
			if !reflect.DeepEqual(times["item"], want) {
				t.Errorf("poll times = %#v, want %#v", times["item"], want)
			}
			if issue, found := issueOn(result, "pollTimes.item[2].value"); !found || issue.Severity != n8n.SeverityBlocking {
				t.Errorf("issues = %+v, want a blocking one on the third poll time", result.Unsupported)
			}
			if issue, found := issueOn(result, "pollTimes.item[0].hour"); found {
				t.Errorf("a constant hour was reported: %+v", issue)
			}
		})
	}

	_, own := importOne(t, "n8n-nodes-base.rssFeedReadTrigger", 1, `{"feedUrl":"=https://example.com/{{ $vars.feed }}"}`)
	if issue, found := issueOn(own, "feedUrl"); !found || issue.Severity != n8n.SeverityBlocking {
		t.Errorf("issues = %+v, want a blocking one on the feed's address", own.Unsupported)
	}
}
