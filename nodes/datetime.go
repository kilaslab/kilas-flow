package nodes

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The date and time family.
const (
	DateTimeNodeType   = "kilasflow.dateTime"
	DateTimeExecutorID = "core.dateTime"
)

// Date & Time operations.
const (
	dateOperationCurrent  = "getCurrentDate"
	dateOperationAdd      = "addToDate"
	dateOperationSubtract = "subtractFromDate"
	dateOperationFormat   = "formatDate"
	dateOperationRound    = "roundDate"
	dateOperationExtract  = "extractDate"
	dateOperationCompare  = "getTimeBetweenDates"

	// dateKeepsInputKey is the setting that leaves the item's own fields in place.
	dateKeepsInputKey = "includeInputFields"
	// dateMillisecondsKey is the setting that writes a date with its milliseconds.
	dateMillisecondsKey = "milliseconds"
)

// dateUnits are the units every arithmetic and rounding operation shares.
func dateUnits() []node.PropertyOption {
	return []node.PropertyOption{
		{Label: "Years", Value: "years"},
		{Label: "Months", Value: "months"},
		{Label: "Weeks", Value: "weeks"},
		{Label: "Days", Value: "days"},
		{Label: "Hours", Value: "hours"},
		{Label: "Minutes", Value: "minutes"},
		{Label: "Seconds", Value: "seconds"},
		{Label: "Milliseconds", Value: "milliseconds"},
	}
}

// dateTimeNode does date arithmetic without an expression.
//
// It exists for the same reason n8n's does: a workflow that needs "thirty days
// ago, formatted for this API" should not have to be a programmer to say so.
// Every operation takes an explicit timezone, because a date node whose answer
// depended on where the server ran would produce workflows that behave
// differently in staging and production for no visible reason.
func dateTimeNode() node.Definition {
	shownFor := func(operations ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(operations))
		for _, operation := range operations {
			conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
		}
		return conditions
	}
	return node.Definition{
		Type:        DateTimeNodeType,
		Version:     workflow.V(1),
		DisplayName: "Date & Time",
		Description: "Reads, shifts, rounds, formats and compares dates.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:calendar-clock"},
		IconColor:   "#0ea5e9",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters: []node.PropertyDefinition{
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Required: true, Default: dateOperationCurrent,
				Options: []node.PropertyOption{
					{Label: "Get current date", Value: dateOperationCurrent},
					{Label: "Add to a date", Value: dateOperationAdd},
					{Label: "Subtract from a date", Value: dateOperationSubtract},
					{Label: "Format a date", Value: dateOperationFormat},
					{Label: "Round a date", Value: dateOperationRound},
					{Label: "Extract part of a date", Value: dateOperationExtract},
					{Label: "Compare two dates", Value: dateOperationCompare},
				},
			},
			{
				Key: "date", Label: "Date", Kind: node.PropertyString, Default: "={{ $json.date }}",
				Description: "The date to work on. Accepts ISO 8601, a Unix timestamp in seconds or " +
					"milliseconds, and the common human forms. Supports expressions.",
				VisibleWhen: shownFor(dateOperationAdd, dateOperationSubtract, dateOperationFormat,
					dateOperationRound, dateOperationExtract, dateOperationCompare),
			},
			{
				Key: "endDate", Label: "Second date", Kind: node.PropertyString,
				Description: "The date the first is compared against. Supports expressions.",
				VisibleWhen: shownFor(dateOperationCompare),
			},
			{
				Key: "duration", Label: "Amount", Kind: node.PropertyNumber, Default: 1,
				VisibleWhen: shownFor(dateOperationAdd, dateOperationSubtract),
			},
			{
				Key: "unit", Label: "Unit", Kind: node.PropertyOptions, Default: "days",
				Options:     dateUnits(),
				Description: "To compare two dates in several units, write them as an expression with commas: months,days,hours.",
				VisibleWhen: shownFor(dateOperationAdd, dateOperationSubtract, dateOperationCompare),
			},
			{
				Key: "roundTo", Label: "Round to", Kind: node.PropertyOptions, Default: "days",
				Options:     dateUnits(),
				VisibleWhen: shownFor(dateOperationRound),
			},
			{
				Key: "roundMode", Label: "Direction", Kind: node.PropertyOptions, Default: "roundDown",
				Options: []node.PropertyOption{
					{Label: "Round down (start of)", Value: "roundDown"},
					{Label: "Round up (start of the next)", Value: "roundUp"},
				},
				VisibleWhen: shownFor(dateOperationRound),
			},
			{
				Key: "part", Label: "Part", Kind: node.PropertyOptions, Default: "year",
				Options: []node.PropertyOption{
					{Label: "Year", Value: "year"},
					{Label: "Quarter", Value: "quarter"},
					{Label: "Month", Value: "month"},
					{Label: "Week", Value: "week"},
					{Label: "Day of year", Value: "dayOfYear"},
					{Label: "Day of month", Value: "day"},
					{Label: "Day of week", Value: "weekday"},
					{Label: "Hour", Value: "hour"},
					{Label: "Minute", Value: "minute"},
					{Label: "Second", Value: "second"},
				},
				VisibleWhen: shownFor(dateOperationExtract),
			},
			{
				Key: "format", Label: "Format", Kind: node.PropertyString, Default: "yyyy-MM-dd'T'HH:mm:ssZZ",
				Description: "Luxon's format tokens: yyyy-MM-dd for the date, cccc for the weekday, " +
					"HH:mm for the time, ZZ for an offset such as +07:00, X for Unix seconds. " +
					"Text inside single quotes is kept as written.",
				VisibleWhen: shownFor(dateOperationFormat),
			},
			{
				Key: "locale", Label: "Language", Kind: node.PropertyOptions, Default: string(datetime.English),
				Options: []node.PropertyOption{
					{Label: "English", Value: string(datetime.English)},
					{Label: "Indonesian", Value: string(datetime.Indonesian)},
				},
				Description: "The language of the names of months and weekdays, as in MMMM and cccc.",
				VisibleWhen: shownFor(dateOperationFormat),
			},
			{
				Key: "timezone", Label: "Timezone", Kind: node.PropertyString, Default: "UTC",
				// A node without the key counts in UTC, and those keep their results. A
				// new one counts in the workflow's zone, as its schedule and $now do.
				Initial: map[string]any{"mode": "expression", "value": "{{ $now.zoneName }}"},
				Description: "IANA zone name, such as UTC or Asia/Jakarta. A date that already carries an " +
					"offset keeps the instant it names; only a date without one is read in this zone. " +
					"With UTC, days and hours count in the offset the date came with. " +
					"A new step starts with the workflow's own zone.",
			},
			{
				Key: "outputField", Label: "Output field", Kind: node.PropertyString, Default: "date",
				Description: "Which field on the outgoing item the result is written to.",
			},
			{
				Key: "isoString", Label: "Write as ISO 8601 text", Kind: node.PropertyBoolean, Default: false,
				Description: "Gives the time between as one text, such as P1M3DT2H, and not as an object such as {months: 1, days: 3, hours: 2}.",
				VisibleWhen: shownFor(dateOperationCompare),
			},
			{
				Key: dateKeepsInputKey, Label: "Include input fields", Kind: node.PropertyBoolean, Default: true,
				Description: "Keeps the fields the item came with beside the result.",
			},
			{
				Key: dateMillisecondsKey, Label: "Write milliseconds", Kind: node.PropertyBoolean, Default: true,
				Description: "On, the date is 2026-02-01T09:30:00.000+07:00. Off, it is 2026-02-01T09:30:00+07:00.",
				VisibleWhen: shownFor(dateOperationCurrent, dateOperationAdd, dateOperationSubtract, dateOperationRound),
			},
		},
		SharedSettings: settingsSince020("An Amount whose expression comes to nothing leaves the date as it is, a date is written without milliseconds, and the time between two dates is counted in whole units."),
		ExecutorID:     DateTimeExecutorID,
		Validate:       validateDateTimeConfiguration,
	}
}

// DateTimeSupports reports whether the node runs an operation, by n8n's
// name for it. The importer asks, so the list an import is judged against is
// the list the executor runs.
func DateTimeSupports(operation string) bool {
	switch operation {
	case dateOperationCurrent, dateOperationAdd, dateOperationSubtract,
		dateOperationFormat, dateOperationRound, dateOperationExtract, dateOperationCompare:
		return true
	}
	return false
}

func validateDateTimeConfiguration(n workflow.Node) error {
	operation := textParameter(n.Parameters, "operation")
	if operation != "" && !DateTimeSupports(operation) {
		return fmt.Errorf("operation %q is not supported", operation)
	}
	// The zone is checked here, not at run time. A zone name is a fixed string
	// in almost every workflow, and finding out it was misspelled when the node
	// finally runs means finding out in production.
	if zone := textParameter(n.Parameters, "timezone"); zone != "" && !expression.IsExpression(n.Parameters["timezone"]) {
		if _, err := datetime.Zone(zone); err != nil {
			return err
		}
	}
	if textParameter(n.Parameters, "outputField") == "" && n.Parameters["outputField"] != nil {
		return fmt.Errorf("the output field needs a name")
	}
	return nil
}

// executeDateTime resolves and applies one operation per item.
func executeDateTime(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		// A Date & Time node with nothing upstream still has an answer for
		// "what time is it", which is the operation most likely to be first in
		// a workflow.
		items = []workflow.Item{{JSON: map[string]any{}}}
	}
	out := make([]workflow.Item, 0, len(items))
	gatherer := runmemory.Gatherer{Context: ctx}
	for index, item := range items {
		parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		if err := refuseNoAmount(ir, parameters); err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		old := workflow.KeepsOldResults(ir.Settings)
		value, err := applyDateOperation(parameters, time.Now(), old)
		if err == nil && !old {
			err = refuseEmptyDateSetting(ir.Parameters, parameters)
		}
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		produced := cloneMap(item.JSON)
		if produced == nil || request.FromAIArguments != nil || parameters[dateKeepsInputKey] == false {
			// Run as an agent's tool, the item is the agent's input: the
			// model reads the result alone (datetime_tool.go).
			produced = map[string]any{}
		}
		// Dot notation on, as the Set node does, so `result.date` writes a
		// nested object rather than a key with a dot in its name.
		if err := writeField(produced, defaultString(textValue(parameters["outputField"], ""), "date"), value, true); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		binary := item.Binary
		if request.FromAIArguments != nil {
			binary = nil
		}
		if err := gatherer.Add(runmemory.ItemOf(len(produced))); err != nil {
			return nil, fmt.Errorf("node %q: %w", ir.Name, err)
		}
		out = append(out, workflow.Item{JSON: produced, Binary: binary, Paired: item.Paired})
	}
	return workflow.NodeOutput{out}, nil
}

var dateTimeParameters = sync.OnceValue(func() []node.PropertyDefinition { return dateTimeNode().Parameters })

// dateSettings are the choices that an operation reads, beside the time zone.
var dateSettings = map[string][]string{
	dateOperationAdd: {"unit"}, dateOperationSubtract: {"unit"}, dateOperationCompare: {"unit"},
	dateOperationRound: {"roundTo", "roundMode"}, dateOperationExtract: {"part"}, dateOperationFormat: {"format"},
}

// refuseEmptyDateSetting refuses a setting whose expression came to nothing. Its default was
// taken, and a customer without a time zone got a time in UTC.
func refuseEmptyDateSetting(authored, resolved map[string]any) error {
	keys := append([]string{"timezone"}, dateSettings[textValue(resolved["operation"], dateOperationCurrent)]...)
	for _, declared := range dateTimeParameters() {
		if slices.Contains(keys, declared.Key) && holdsExpression(authored[declared.Key]) && emptyText(resolved[declared.Key]) {
			return fmt.Errorf("the expression in %q came to nothing. Write in it what to use instead: {{ $json.value || '%v' }}", declared.Label, declared.Default)
		}
	}
	return nil
}

// refuseNoAmount refuses an Amount whose expression came to nothing: the date would stay as
// it is, and a reminder in {{ $json.days }} days go out at once.
func refuseNoAmount(ir workflow.IRNode, parameters map[string]any) error {
	operation := textValue(parameters["operation"], dateOperationCurrent)
	if operation != dateOperationAdd && operation != dateOperationSubtract || !holdsExpression(ir.Parameters["duration"]) || workflow.KeepsOldResults(ir.Settings) {
		return nil
	}
	if _, isNumber := numberIn(parameters["duration"]); !isNumber {
		return notANumber("Amount", "a number", parameters["duration"])
	}
	return nil
}

// knownDateSettings refuses a choice that is not on its list, which only an expression can
// give. It left the date as it was, or gave null for a part. "day" counts as "days".
func knownDateSettings(operation string, parameters map[string]any) error {
	for _, declared := range dateTimeParameters() {
		if !slices.Contains(dateSettings[operation], declared.Key) || declared.Kind != node.PropertyOptions {
			continue
		}
		chosen := textValue(parameters[declared.Key], "")
		if chosen == "" {
			continue // Its default.
		}
		if declared.Key == "unit" || declared.Key == "roundTo" {
			names := splitFieldList(chosen)
			if operation != dateOperationCompare {
				names = []string{chosen}
			}
			for index, name := range names {
				names[index] = normalizeDateUnit(name)
				if err := onTheList(declared, names[index]); err != nil {
					return err
				}
			}
			parameters[declared.Key] = strings.Join(names, ",")
			continue
		}
		if err := onTheList(declared, chosen); err != nil {
			return err
		}
	}
	return nil
}

// applyDateOperation is the whole of the node's behaviour, over already
// resolved parameters. old is a step from before 0.2.0.
func applyDateOperation(parameters map[string]any, startedAt time.Time, old bool) (any, error) {
	location, err := datetime.Zone(textValue(parameters["timezone"], "UTC"))
	if err != nil {
		return nil, err
	}
	operation := textValue(parameters["operation"], dateOperationCurrent)
	if err := knownDateSettings(operation, parameters); err != nil {
		return nil, err
	}
	// With its milliseconds, as an expression writes a date and as n8n does. A step from
	// before 0.2.0 leaves them out.
	milliseconds, chosen := parameters[dateMillisecondsKey].(bool)
	written := "2006-01-02T15:04:05.000Z07:00"
	if chosen && !milliseconds || !chosen && old {
		written = time.RFC3339
	}

	if operation == dateOperationCurrent {
		now := startedAt
		if now.IsZero() {
			now = time.Now()
		}
		return now.In(location).Format(written), nil
	}

	read := func(key string) (time.Time, error) {
		value := parameters[key]
		if text, isText := value.(string); isText && unixTime.MatchString(text) {
			// The number a date is, written as a text.
			value, _ = numberIn(text)
		}
		instant, err := datetime.Parse(value, location)
		if err != nil || location == time.UTC {
			// UTC is also what every node holds whose zone nobody chose, and such
			// a node counts in the date's own offset, of a text and of a date such
			// as $now alike.
			if date, isDate := expression.DateOf(parameters[key]); isDate {
				instant = date
			}
			return instant, err
		}
		return instant.In(location), nil
	}
	instant, err := read("date")
	if err != nil {
		return nil, err
	}

	switch operation {
	case dateOperationAdd, dateOperationSubtract:
		duration, isNumber := numberIn(parameters["duration"])
		if text, isText := parameters["duration"].(string); isText && !isNumber && strings.TrimSpace(text) != "" {
			return nil, notANumber("Amount", "a number", text)
		}
		if operation == dateOperationSubtract {
			duration = -duration
		}
		moved, isDate := shift(instant, textValue(parameters["unit"], "days"), duration)
		// Written as text, a date has a year of four digits.
		if moved = moved.In(location); !isDate || moved.Year() < 0 || moved.Year() > 9999 {
			return nil, fmt.Errorf("\"Amount\" is %s %s, which leads outside the years 0 to 9999", shownValue(parameters["duration"]), textValue(parameters["unit"], "days"))
		}
		return moved.Format(written), nil
	case dateOperationFormat:
		language, err := datetime.LanguageOf(textValue(parameters["locale"], ""))
		if err != nil {
			return nil, err
		}
		return datetime.FormatIn(instant.In(location), textValue(parameters["format"], "yyyy-MM-dd'T'HH:mm:ssZZ"), language), nil
	case dateOperationRound:
		return round(instant.In(location), textValue(parameters["roundTo"], "days"), textValue(parameters["roundMode"], "roundDown")).Format(written), nil
	case dateOperationExtract:
		return extract(instant, textValue(parameters["part"], "year")), nil
	case dateOperationCompare:
		other, err := read("endDate")
		if err != nil {
			return nil, err
		}
		units := splitFieldList(textValue(parameters["unit"], "days"))
		if len(units) == 0 {
			units = []string{"days"}
		}
		var between map[string]any
		if old {
			between = compareDuration(instant, other, units)
		} else if between, err = expression.Difference(instant, other, units); err != nil {
			return nil, fmt.Errorf("\"Unit\" %w", err)
		}
		if parameters["isoString"] == true {
			return expression.DurationText(between), nil
		}
		return between, nil
	default:
		return nil, fmt.Errorf("operation %q is not supported", operation)
	}
}

// unixTime is a date as the seconds or milliseconds since 1970, from 2001 on. A
// number of another length may be a date as it is written, such as 202602011200.
var unixTime = regexp.MustCompile(`^\s*(?:\d{10}|\d{13})\s*$`)

// compareDuration is the time between two dates as steps from before 0.2.0 give it: a
// whole number for each unit, and the whole difference in every one of several.
func compareDuration(left, right time.Time, units []string) map[string]any {
	duration := make(map[string]any, len(units))
	for _, name := range units {
		duration[durationKey(name)] = compare(left, right, normalizeDateUnit(name))
	}
	return duration
}

// durationKey is n8n's plural key for one unit: days, hours, minutes.
func durationKey(unit string) string {
	switch normalizeDateUnit(unit) {
	case "days":
		return "days"
	case "hours":
		return "hours"
	case "minutes":
		return "minutes"
	case "seconds":
		return "seconds"
	case "weeks":
		return "weeks"
	case "months":
		return "months"
	case "years":
		return "years"
	default:
		return unit
	}
}

// shift moves an instant by an amount of a unit.
//
// Calendar units move the date, so a shift across a daylight saving boundary
// keeps the wall-clock time, and one month after 31 January is the last day of
// February (see datetime.AddMonths). Clock units are added as
// durations, because that is what "add two hours" means.
//
// Whole units are counted on the calendar and what is left of one on the
// clock, as an expression's plus() does: a day and a half is a day and 12
// hours, and half a month 15 days.
//
// It answers false where that leads to no date.
func shift(instant time.Time, unit string, amount float64) (time.Time, bool) {
	whole, rest := math.Modf(amount)
	const day = 24 * float64(time.Hour)
	var months, days, clock float64
	switch normalizeDateUnit(unit) {
	case "years":
		months, clock = 12*whole, rest*365*day
	case "months":
		months, clock = whole, rest*30*day
	case "weeks":
		days, clock = 7*whole, rest*7*day
	case "days":
		days, clock = whole, rest*day
	case "hours":
		clock = amount * float64(time.Hour)
	case "minutes":
		clock = amount * float64(time.Minute)
	case "seconds":
		clock = amount * float64(time.Second)
	case "milliseconds":
		clock = amount * float64(time.Millisecond)
	}
	return datetime.Move(instant, months, days, math.Round(clock))
}

// normalizeDateUnit accepts n8n's singular units beside the plural ones this
// node stores. A stored document always holds plural; an expression or an
// import may hand either.
func normalizeDateUnit(unit string) string {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "year":
		return "years"
	case "month":
		return "months"
	case "week":
		return "weeks"
	case "day":
		return "days"
	case "hour":
		return "hours"
	case "minute":
		return "minutes"
	case "second":
		return "seconds"
	case "millisecond":
		return "milliseconds"
	default:
		return unit
	}
}

// round moves an instant to the start of a unit, or to the start of the next.
func round(instant time.Time, unit, mode string) time.Time {
	down := startOf(instant, unit)
	if mode != "roundUp" {
		return down
	}
	// Already exactly on the boundary: rounding up still means the next one,
	// which is what "start of the next hour" says.
	next, _ := shift(down, nextUnit(unit), 1)
	return startOf(next, unit)
}

// nextUnit is the unit one step of `unit` is made of, for rounding up.
func nextUnit(unit string) string {
	if unit == "weeks" {
		// A week's step is seven days; AddDate handles that directly.
		return "weeks"
	}
	return unit
}

func startOf(instant time.Time, unit string) time.Time {
	year, month, day := instant.Date()
	location := instant.Location()
	switch unit {
	case "years":
		return datetime.Midnight(year, time.January, 1, location)
	case "months":
		return datetime.Midnight(year, month, 1, location)
	case "weeks":
		// ISO weeks start on Monday, which is what Luxon and n8n use.
		offset := (int(instant.Weekday()) + 6) % 7
		return datetime.Midnight(year, month, day-offset, location)
	case "days":
		return datetime.Midnight(year, month, day, location)
	case "hours":
		// On the wall clock: where the offset has half an hour, Truncate stops
		// at 10:30.
		return instant.Add(-time.Duration(instant.Minute())*time.Minute - time.Duration(instant.Second())*time.Second - time.Duration(instant.Nanosecond()))
	case "minutes":
		return instant.Truncate(time.Minute).In(location)
	case "seconds":
		return instant.Truncate(time.Second).In(location)
	case "milliseconds":
		return instant.Truncate(time.Millisecond).In(location)
	default:
		return instant
	}
}

// extract returns one component as a number.
func extract(instant time.Time, part string) any {
	switch part {
	case "year":
		return float64(instant.Year())
	case "quarter":
		return float64((int(instant.Month())-1)/3 + 1)
	case "month":
		return float64(int(instant.Month()))
	case "week":
		_, week := instant.ISOWeek()
		return float64(week)
	case "dayOfYear":
		return float64(instant.YearDay())
	case "day":
		return float64(instant.Day())
	case "weekday":
		// Sunday 0 through Saturday 6, matching the Schedule Trigger's own
		// weekday numbering and cron's, so the two are never off by one.
		return float64(int(instant.Weekday()))
	case "hour":
		return float64(instant.Hour())
	case "minute":
		return float64(instant.Minute())
	case "second":
		return float64(instant.Second())
	default:
		return nil
	}
}

// compare reports how far the second date is from the first, in whole units.
//
// Signed, and second-minus-first, so a future date is positive: "how long until
// this" is the question people ask, and an unsigned answer would need a second
// field to say which way round it was.
func compare(left, right time.Time, unit string) float64 {
	switch unit {
	case "years", "months", "weeks", "days":
		return float64(calendarUnits(left, right, unit))
	case "hours":
		return float64(int(right.Sub(left).Hours()))
	case "minutes":
		return float64(int(right.Sub(left).Minutes()))
	case "seconds":
		return float64(int(right.Sub(left).Seconds()))
	case "milliseconds":
		return float64(right.Sub(left).Milliseconds())
	default:
		return 0
	}
}

// calendarUnits counts how many whole years, months, weeks or days fit between
// two instants, in the steps that adding them takes: from midnight to midnight is
// a day when the clocks change too, and a month after 31 January is 28 February.
//
// Whole, not fractional: that is what a step from before 0.2.0 gives.
func calendarUnits(left, right time.Time, unit string) int {
	if right.Before(left) {
		return -calendarUnits(right, left, unit)
	}
	var units int
	switch unit {
	case "years":
		units = right.Year() - left.Year()
	case "months":
		units = (right.Year()-left.Year())*12 + int(right.Month()) - int(left.Month())
	default:
		units = int(utcDay(right.In(left.Location())).Sub(utcDay(left)).Hours()) / 24
		if unit == "weeks" {
			units /= 7
		}
	}
	// The last one is only complete once its own day and hour are reached.
	if reached, _ := shift(left, unit, float64(units)); units > 0 && reached.After(right) {
		units--
	}
	return units
}

// utcDay is the calendar day of a date, on a clock that never changes.
func utcDay(at time.Time) time.Time {
	return time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
}
