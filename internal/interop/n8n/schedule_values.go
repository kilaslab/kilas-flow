package n8n

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
)

// A schedule is set when its workflow is activated, before there is a run to
// evaluate an expression in. The scheduler read one as zero, so "every day at
// {{ 9 }}" ran at midnight and "every {{ 6 }} hours" every hour. n8n's
// expressions here are nearly always such a constant, which is taken; any other
// leaves the rule out and says so, because a schedule that runs at the wrong
// time is worse than one that does not run.

// scheduleRuleFields are the fields a Schedule Trigger's rule reads for each
// kind of interval. n8n hides the others and ignores what is left in them.
func scheduleRuleFields(field string) []string {
	switch field {
	case scheduler.FieldSeconds:
		return []string{"secondsInterval"}
	case scheduler.FieldMinutes:
		return []string{"minutesInterval"}
	case scheduler.FieldHours:
		return []string{"hoursInterval", "triggerAtMinute"}
	case scheduler.FieldWeeks:
		return []string{"weeksInterval", "triggerAtDay", "triggerAtHour", "triggerAtMinute"}
	case scheduler.FieldMonths:
		return []string{"monthsInterval", "triggerAtDayOfMonth", "triggerAtHour", "triggerAtMinute"}
	case scheduler.FieldCronExpression:
		return []string{"expression"}
	}
	return []string{"daysInterval", "triggerAtHour", "triggerAtMinute"}
}

// cronTimeFields are the fields a legacy Cron node's trigger time reads for
// each mode.
func cronTimeFields(mode string) []string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "everyminute":
		return nil
	case "everyhour":
		return []string{"minute"}
	case "everyweek":
		return []string{"weekday", "hour", "minute"}
	case "everymonth":
		return []string{"dayOfMonth", "hour", "minute"}
	case "everyx":
		return []string{"value", "unit"}
	case "custom":
		return []string{"cronExpression"}
	}
	return []string{"hour", "minute"}
}

// fixedTrigger is one entry of a schedule with its constant expressions read
// as the values they say, and an entry for the report on each field that the
// schedule reads and has no fixed value. at is the entry's place in the n8n
// node, name what the report calls it, and selector the field that says which
// others are read.
func fixedTrigger(entry map[string]any, at, name, selector string, read func(string) []string) (map[string]any, []Unsupported) {
	settled := make(map[string]any, len(entry))
	for key, value := range entry {
		settled[key] = settledValue(value)
	}
	if expression.IsExpression(settled[selector]) {
		return settled, []Unsupported{unfixedTime(at+"."+selector, name, entry[selector])}
	}
	var issues []Unsupported
	for _, key := range read(textOf(settled[selector])) {
		if !fixedTime(key, settled[key]) {
			issues = append(issues, unfixedTime(at+"."+key, name, entry[key]))
		}
	}
	return settled, issues
}

// settledValue reads n8n's mark in a value and in each value of a list.
func settledValue(value any) any {
	list, isList := value.([]any)
	if !isList {
		return constantOrMarker(value)
	}
	settled := make([]any, len(list))
	for index, nested := range list {
		settled[index] = settledValue(nested)
	}
	return settled
}

// fixedTime reports a value the scheduler reads as what it says: text for the
// two fields that hold text, else a whole number or a list of them. A field
// that was left out has n8n's default.
func fixedTime(key string, value any) bool {
	if value == nil || value == "" {
		return true
	}
	if expression.IsExpression(value) {
		return false
	}
	if key == "expression" || key == "cronExpression" || key == "unit" {
		_, isText := value.(string)
		return isText
	}
	if list, isList := value.([]any); isList {
		return key == "triggerAtDay" && !slices.ContainsFunc(list, func(day any) bool { return !wholeTime(day) })
	}
	return wholeTime(value)
}

func wholeTime(value any) bool {
	if text, isText := value.(string); isText {
		number, isNumber := numberInText(strings.TrimSpace(text))
		// The scheduler reads digits only: "9", not "9.0" or "1e1".
		return isNumber && !strings.ContainsAny(text, ".eExX_") && number == math.Trunc(number)
	}
	number, isNumber := numberParameter(map[string]any{"value": value}, "value")
	return isNumber && number == math.Trunc(number)
}

// unfixedTime is the entry for a field a schedule cannot be set from.
func unfixedTime(field, name string, value any) Unsupported {
	if list, _ := value.([]any); len(list) > 0 {
		// Of a list of weekdays, the one to look at.
		at := slices.IndexFunc(list, func(day any) bool { return !wholeTime(settledValue(day)) })
		return unfixedTime(field, name, list[max(at, 0)])
	}
	reason := fmt.Sprintf("%s holds %s here, which is not a value a schedule can be set from", name, shownText(textOf(value)))
	if isMarkedExpression(value) {
		reason = fmt.Sprintf("%s takes this from an expression, %s, and a schedule is set when the workflow is activated, before there "+
			"is a run to evaluate it in", name, shownText(textOf(value)))
	}
	return Unsupported{
		Severity: SeverityBlocking, Field: field,
		Reason: reason + ". It was left out rather than run at another time: set a fixed value before activating",
	}
}
