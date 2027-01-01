package scheduler

import (
	"fmt"
	"strings"
)

// CheckRule refuses what ReadRule would replace without a word: a fraction, a zero, a
// text that is no number, or an expression, which no schedule can evaluate because it is
// read before there is a run. "Every 0 minutes" ran every five, and an hour worked out by
// an expression was midnight.
//
// It is for a rule that is to be let in. One that runs already goes on as ReadRule
// reads it.
func CheckRule(parameters map[string]any) error {
	rule, _ := parameters["rule"].(map[string]any)
	entries, _ := rule["interval"].([]any)
	for index, entry := range entries {
		fields, _ := entry.(map[string]any)
		field := strings.TrimSpace(text(fields["field"]))
		if field != "" && !known(field) {
			return fmt.Errorf("trigger rule %d: %q is not an interval; use one of %s", index+1, field, strings.Join(KnownFields(), ", "))
		}
		if err := checkInterval(field, fields); err != nil {
			return fmt.Errorf("trigger rule %d: %w", index+1, err)
		}
	}
	return nil
}

func checkInterval(field string, fields map[string]any) error {
	type bound struct {
		key       string
		low, high int
	}
	hour, minute := bound{"triggerAtHour", 0, 23}, bound{"triggerAtMinute", 0, 59}
	var bounds []bound
	switch field {
	case FieldSeconds:
		bounds = []bound{{"secondsInterval", 1, 59}}
	case FieldMinutes:
		bounds = []bound{{"minutesInterval", 1, 59}}
	case FieldHours:
		bounds = []bound{{"hoursInterval", 1, 23}, minute}
	case "", FieldDays:
		bounds = []bound{{"daysInterval", 1, 31}, hour, minute}
	case FieldWeeks:
		bounds = []bound{{"weeksInterval", 1, maximumWeeks}, hour, minute}
		days, isList := fields["triggerAtDay"].([]any)
		if !isList && fields["triggerAtDay"] != nil {
			days = []any{fields["triggerAtDay"]}
		}
		for _, day := range days {
			if number, err := fixedNumber(map[string]any{"triggerAtDay": day}, "triggerAtDay", -1); err != nil || number < 0 || number > 6 {
				return fmt.Errorf("triggerAtDay must be numbers from 0 to 6, Sunday to Saturday, got %v", day)
			}
		}
	case FieldMonths:
		bounds = []bound{{"monthsInterval", 1, maximumMonths}, {"triggerAtDayOfMonth", 1, 31}, hour, minute}
	case FieldCronExpression:
		if _, isText := fields["expression"].(string); !isText && fields["expression"] != nil {
			return fmt.Errorf("expression must be a cron expression written as text; a schedule is read before there is a run to work one out")
		}
	}
	for _, limits := range bounds {
		number, err := fixedNumber(fields, limits.key, limits.low)
		if err != nil || number < limits.low || number > limits.high {
			return fmt.Errorf("%s must be a whole number from %d to %d, not %s", limits.key, limits.low, limits.high, written(fields[limits.key]))
		}
	}
	return nil
}

// written is a refused value as its author knows it.
func written(value any) string {
	if marker, isMap := value.(map[string]any); isMap {
		if template, isText := marker["value"].(string); isText {
			return "the expression " + template + ", which no run is there to work out"
		}
	}
	return fmt.Sprint(value)
}
