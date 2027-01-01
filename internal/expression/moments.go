package expression

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

// What n8n and Luxon have for dates besides the methods in methods.go: questions
// about a date, dates made of parts, and how long ago one is in words. Lengths of
// time are in durations.go.

// momentOf is a date of Luxon's, or of JavaScript's, which n8n's own functions
// take as well.
func momentOf(receiver any, name string) (dateValue, error) {
	if date, isJSDate := receiver.(*jsDate); isJSDate && date.valid() {
		return dateValue{at: date.local()}, nil
	}
	return needDate(receiver, name)
}

// inLocaleOf is a date with the language that options at index name, if any.
func (value dateValue) inLocaleOf(args []any, index int) (dateValue, error) {
	if len(args) <= index {
		return value, nil
	}
	options, _ := args[index].(map[string]any)
	if name, given := options["locale"]; given && !isNullish(name) {
		return value.inLanguage(name)
	}
	return value, nil
}

func (value dateValue) inLanguage(name any) (dateValue, error) {
	if _, err := languageOf([]any{name}); err != nil {
		return dateValue{}, err
	}
	value.locale, _ = name.(string)
	return value, nil
}

// withoutDate is what a method of a date answers when there is none, as Luxon
// has it. A date made of it is none either.
func (value dateValue) withoutDate(name string) (any, error) {
	switch name {
	case "isValid", "equals", "hasSame", "isBetween", "isInLast", "isWeekend", "isDst", "inFuture", "isToday", "isTomorrow", "isYesterday", "isEmpty":
		return false, nil
	case "isNotEmpty":
		return true, nil
	case "toISO", "toISODate", "toISOTime", "toJSON", "toSQL", "toSQLDate", "toSQLTime", "toRFC2822", "toHTTP", "toRelative", "toRelativeCalendar":
		return nil, nil
	case "toFormat", "format", "toLocaleString", "toString":
		return invalidText, nil
	case "toMillis", "valueOf", "toSeconds", "toUnixInteger", "extract":
		return math.NaN(), nil
	case "toObject":
		return map[string]any{}, nil
	case "plus", "minus", "plusDays", "minusDays", "startOf", "beginningOf", "endOf", "endOfMonth", "set", "setZone", "setLocale", "toUTC", "toLocal", "toDateTime":
		return value, nil
	}
	return nil, value.invalid
}

func registerMoments() {
	// moment is a method of a date, with the work of one counted.
	moment := func(name string, bounds arity, call func(e *evaluator, date dateValue, args []any) (any, error)) {
		registerE(name, bounds, func(e *evaluator, receiver any, args []any) (any, error) {
			date, err := momentOf(receiver, name)
			if err != nil {
				return nil, err
			}
			if err := e.charge(dateSteps); err != nil {
				return nil, err
			}
			return call(e, date, args)
		})
	}
	moment("extract", noneOrOne, func(e *evaluator, date dateValue, args []any) (any, error) {
		part := "week"
		if len(args) > 0 && !IsUndefined(args[0]) {
			var err error
			if part, err = e.argument(args[0]); err != nil {
				return nil, err
			}
		}
		switch part {
		case "week":
			part = "weekNumber"
		case "yearDayNumber", "dayOfYear":
			part = "ordinal"
		case "dayOfMonth":
			part = "day"
		}
		if single := durationUnit(part); single != "" && single != "week" {
			part = single
		}
		value, err := date.property(part)
		if _, isNumber := value.(float64); err != nil || !isNumber {
			return nil, fmt.Errorf("extract() does not know the part %s; 'year', 'month', 'week', 'day', 'hour', 'minute' and 'second' are some", describeValue(part))
		}
		return value, nil
	})
	registerE("beginningOf", spaces, func(e *evaluator, receiver any, args []any) (any, error) {
		date, err := momentOf(receiver, "beginningOf")
		if err != nil {
			return nil, err
		}
		if len(args) == 0 || isNullish(args[0]) {
			args = []any{"week"}
		}
		return dateBound("beginningOf", false)(e, date, args)
	})
	moment("endOfMonth", fixed(0), func(_ *evaluator, date dateValue, _ []any) (any, error) {
		return date.moved(boundOf(date.at, "month", true)), nil
	})
	moment("isBetween", fixed(2), func(e *evaluator, date dateValue, args []any) (any, error) {
		first, err := e.dateIn(args[0])
		if err != nil {
			return nil, fmt.Errorf("isBetween(): %w", err)
		}
		last, err := e.dateIn(args[1])
		if err != nil {
			return nil, fmt.Errorf("isBetween(): %w", err)
		}
		if last.at.Before(first.at) {
			first, last = last, first
		}
		return date.at.After(first.at) && date.at.Before(last.at), nil
	})
	moment("isInLast", oneOrTwo, func(e *evaluator, date dateValue, args []any) (any, error) {
		count, ok := toCount(args[0])
		unit := "minutes"
		if len(args) > 1 && !isNullish(args[1]) {
			unit, _ = args[1].(string)
		}
		if !ok || math.IsNaN(count) || durationUnit(unit) == "" {
			return nil, fmt.Errorf("isInLast() needs a number and a unit, such as isInLast(7, 'days')")
		}
		var back dateDuration
		back.add(-count, unit)
		now := e.ctx.clock()
		return !date.at.Before(back.from(now)) && !date.at.After(now), nil
	})
	moment("isDst", fixed(0), func(_ *evaluator, date dateValue, _ []any) (any, error) { return date.at.IsDST(), nil })
	moment("inFuture", fixed(0), func(e *evaluator, date dateValue, _ []any) (any, error) {
		return date.at.After(e.ctx.clock()), nil
	})
	for name, days := range map[string]int{"isYesterday": -1, "isToday": 0, "isTomorrow": 1} {
		moment(name, fixed(0), func(e *evaluator, date dateValue, _ []any) (any, error) {
			day := e.ctx.clock().In(date.at.Location()).AddDate(0, 0, days)
			return date.at.Year() == day.Year() && date.at.YearDay() == day.YearDay(), nil
		})
	}
	for _, name := range []string{"diffTo", "diffToNow"} {
		bounds, units := oneOrTwo, 1
		if name == "diffToNow" {
			bounds, units = noneOrOne, 0
		}
		moment(name, bounds, func(e *evaluator, date dateValue, args []any) (any, error) {
			other := dateValue{at: e.ctx.clock()}
			if units == 1 {
				var err error
				if other, err = e.dateIn(args[0]); err != nil {
					return nil, fmt.Errorf("diffTo(): %w", err)
				}
			}
			var asked any = "days"
			if len(args) > units && !isNullish(args[units]) {
				asked = args[units]
			}
			if several, isList := asked.([]any); isList && len(several) == 0 {
				asked = "days"
			} else if isList && len(several) > 1 {
				return e.splitDifference(other.at, date.at, several)
			} else if isList {
				asked = several[0]
			}
			unit, _ := asked.(string)
			if unit = durationUnit(unit); unit == "" {
				return nil, fmt.Errorf("%s() does not know the unit %s", name, describeValue(asked))
			}
			return difference(other.at, date.at, unit), nil
		})
	}
	moment("diffNow", spaces, func(e *evaluator, date dateValue, args []any) (any, error) {
		return methods["diff"].apply(e, date, append([]any{dateValue{at: e.ctx.clock()}}, args...))
	})
	moment("until", fixed(1), func(e *evaluator, date dateValue, args []any) (any, error) {
		end, err := e.dateIn(args[0])
		if err != nil {
			return nil, fmt.Errorf("until(): %w", err)
		}
		return &interval{start: date, end: end}, e.hold(collectionSize)
	})
	// The same moment in the same zone and the same language.
	moment("equals", fixed(1), func(_ *evaluator, date dateValue, args []any) (any, error) {
		other, isDate := args[0].(dateValue)
		if at, isTime := args[0].(time.Time); isTime {
			other, isDate = dateValue{at: at}, true
		}
		return isDate && other.invalid == nil && date.at.Equal(other.at) && sameZone(date.at, other.at) &&
			cmp.Or(date.locale, americanEnglish) == cmp.Or(other.locale, americanEnglish), nil
	})
	// The same day, or month, on the two clocks.
	moment("hasSame", arity{min: 2, max: 3}, func(e *evaluator, date dateValue, args []any) (any, error) {
		other, err := needDate(args[0], "hasSame")
		if err != nil {
			return nil, err
		}
		name, _ := args[1].(string)
		unit := durationUnit(name)
		if unit == "" {
			return nil, fmt.Errorf("hasSame() does not know the unit %s", describeValue(args[1]))
		}
		at := date.at
		here := dateOnWall(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), at.Second(), at.Nanosecond(), other.at.Location())
		return boundOf(here, unit, false).UnixMilli() == boundOf(other.at, unit, false).UnixMilli(), nil
	})
	moment("toLocal", fixed(0), func(e *evaluator, date dateValue, _ []any) (any, error) {
		return date.moved(date.at.In(e.ctx.location())), nil
	})
	moment("setLocale", fixed(1), func(_ *evaluator, date dateValue, args []any) (any, error) {
		return date.inLanguage(args[0])
	})
	moment("set", fixed(1), func(e *evaluator, date dateValue, args []any) (any, error) {
		units, err := e.dateUnits(args[0], "set")
		if err != nil {
			return nil, err
		}
		at, err := setUnits(date.at, units)
		return date.moved(at), err
	})
	for name, layout := range map[string]string{
		"toSQL": "2006-01-02 15:04:05.000 -07:00", "toSQLTime": "15:04:05.000 -07:00", "toSQLDate": "2006-01-02", "toRFC2822": "Mon, 02 Jan 2006 15:04:05 -0700",
	} {
		moment(name, noneOrOne, func(_ *evaluator, date dateValue, args []any) (any, error) {
			if len(args) > 0 {
				options, _ := args[0].(map[string]any)
				if offset, given := options["includeOffset"]; given && !truthy(offset) && name != "toRFC2822" {
					return date.at.Format(strings.TrimSuffix(layout, " -07:00")), nil
				}
			}
			return date.at.Format(layout), nil
		})
	}
	moment("toHTTP", fixed(0), func(_ *evaluator, date dateValue, _ []any) (any, error) {
		return date.at.UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT"), nil
	})
	moment("toRelative", noneOrOne, func(e *evaluator, date dateValue, args []any) (any, error) { return e.relative(date, args, false) })
	moment("toRelativeCalendar", noneOrOne, func(e *evaluator, date dateValue, args []any) (any, error) { return e.relative(date, args, true) })
	// toDate is JavaScript's Date of a text. n8n starts a day alone at midnight here,
	// where new Date() starts it in UTC.
	registerE("toDate", fixed(0), func(e *evaluator, receiver any, _ []any) (any, error) {
		switch typed := receiver.(type) {
		case *jsDate:
			return typed, nil
		case dateValue, time.Time:
			return e.newDate([]any{typed})
		case string:
			if at, _, err := isoDate(typed, e.ctx.location()); err == nil && !strings.Contains(typed, "T") {
				return e.newDate([]any{dateValue{at: at}})
			}
			return e.newDate([]any{typed})
		}
		return nil, fmt.Errorf("toDate() needs a text such as '2026-02-01', not %s", describeValue(receiver))
	})
	registerDateMakers()
	registerDurations()
}

// sameZone is whether two dates are on one clock: of the same zone, or at a fixed
// offset that is the same.
func sameZone(left, right time.Time) bool {
	if left.Location() == right.Location() {
		return true
	}
	_, leftOffset := left.Zone()
	_, rightOffset := right.Zone()
	return left.Location().String() == right.Location().String() && leftOffset == rightOffset
}

// weeksIn is how many weeks a week year has: the 28th of December is always in
// the last one.
func weeksIn(year int) int {
	_, weeks := time.Date(year, 12, 28, 0, 0, 0, 0, time.UTC).ISOWeek()
	return weeks
}

// relative is how long ago a date is, in words: "3 days ago", or in the calendar's
// own, "yesterday".
func (e *evaluator) relative(date dateValue, args []any, calendar bool) (any, error) {
	name := "toRelative"
	units := []string{"year", "month", "day", "hour", "minute", "second"}
	if calendar {
		name, units = "toRelativeCalendar", units[:3]
	}
	var options map[string]any
	if len(args) > 0 && !isNullish(args[0]) {
		given, isObject := args[0].(map[string]any)
		if !isObject {
			return nil, fmt.Errorf("%s() takes its options, such as { unit: 'days' }", name)
		}
		options = given
	}
	base := dateValue{at: e.ctx.clock()}
	rounds, only := true, false
	for option, value := range members(options) {
		var err error
		switch {
		case IsUndefined(value):
		case option == "base":
			base, err = needDate(value, name)
		case option == "locale":
			date, err = date.inLanguage(value)
		case option == "round" && !calendar:
			rounds = truthy(value)
		case option == "unit":
			several, isList := value.([]any)
			if !isList {
				several = []any{value}
			}
			units = nil
			for _, unit := range several {
				text, _ := unit.(string)
				if text = durationUnit(text); text == "" || text == "quarter" || text == "millisecond" {
					return nil, fmt.Errorf("%s() cannot write the unit %s", name, describeValue(unit))
				}
				units = append(units, text)
			}
			if len(units) == 0 {
				return nil, fmt.Errorf("%s() needs a unit", name)
			}
			only = !isList
		case option == "style" && value == "long", option == "numeric":
		default:
			return nil, fmt.Errorf("%s() does not know the option %s here", name, describeValue(option))
		}
		if err != nil {
			return nil, err
		}
	}
	for _, unit := range units {
		if amount := relativeAmount(date.at, base.at, unit, calendar); only || math.Abs(amount) >= 1 {
			// The one that is asked for, however little of it there is.
			return e.relativeText(date, base, amount, unit, rounds, calendar)
		}
	}
	return e.relativeText(date, base, 0, units[len(units)-1], rounds, calendar)
}

// relativeAmount is how many of a unit a date is from another one. On the calendar
// it is how often the unit begins between them: late yesterday is a day ago.
func relativeAmount(at, base time.Time, unit string, calendar bool) float64 {
	if !calendar {
		return difference(at, base, unit)
	}
	return math.Round(difference(boundOf(at, unit, false), boundOf(base.In(at.Location()), unit, false), unit))
}

func (e *evaluator) relativeText(date, base dateValue, amount float64, unit string, rounds, calendar bool) (any, error) {
	in := languageNamed(cmp.Or(date.locale, americanEnglish))
	past := amount < 0 || amount == 0 && date.at.Before(base.at)
	if calendar {
		if text, ok := in.nextTo(int(max(-2, min(2, amount))), unit); ok {
			return text, e.holdText(len(text))
		}
	}
	amount = math.Abs(amount)
	if rounds {
		amount = math.Trunc(amount)
	} else {
		amount = math.Trunc(amount*100) / 100
	}
	text, ok := in.since(amount, past, unit)
	if !ok {
		return nil, fmt.Errorf("expressions cannot write how long ago a date is in %s; use .diffToNow('days')", in.name)
	}
	return text, e.holdText(len(text))
}

// dateUnits reads `{ year: 2026, month: 2 }`, by the names of the units and of
// the parts of a week date. What it does not know is an error.
func (e *evaluator) dateUnits(value any, name string) (map[string]float64, error) {
	given, isObject := value.(map[string]any)
	if !isObject {
		return nil, fmt.Errorf("%s() needs an object such as { year: 2026, month: 2 }", name)
	}
	if err := e.charge(len(given)); err != nil {
		return nil, err
	}
	units := map[string]float64{}
	for key, entry := range members(given) {
		if IsUndefined(entry) {
			continue
		}
		unit := durationUnit(key)
		switch lower := strings.TrimSuffix(strings.ToLower(brief(key)), "s"); lower {
		case "weekday", "weeknumber", "weekyear", "ordinal":
			unit = lower
		}
		if unit == "" || unit == "week" {
			return nil, fmt.Errorf("%s() does not know the unit %q", name, brief(key))
		}
		number, err := e.number(entry)
		if err != nil {
			return nil, err
		}
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, fmt.Errorf("%s(): %s is %s, which is no number", name, key, describeValue(entry))
		}
		units[unit] = math.Trunc(number)
	}
	_, hasOrdinal := units["ordinal"]
	_, hasMonth := units["month"]
	_, hasDay := units["day"]
	_, hasYear := units["year"]
	if weekly := isWeekly(units); weekly && (hasYear || hasOrdinal || hasMonth || hasDay) || hasOrdinal && (hasMonth || hasDay) {
		return nil, fmt.Errorf("%s() cannot mix the parts of a week, the day of a year, and a month with its day", name)
	}
	return units, nil
}

func isWeekly(units map[string]float64) bool {
	for _, unit := range []string{"weekday", "weeknumber", "weekyear"} {
		if _, given := units[unit]; given {
			return true
		}
	}
	return false
}

// setUnits is a date with some of its units changed. A day is moved only where
// its month is too short, and one that is asked for and is not there is in the
// next month, as in Luxon.
func setUnits(at time.Time, units map[string]float64) (time.Time, error) {
	parts := wallTimeOf(at)
	unit := func(name string, into *float64) {
		if value, given := units[name]; given {
			*into = value
		}
	}
	for name, into := range map[string]*float64{"hour": &parts.hour, "minute": &parts.minute, "second": &parts.second, "millisecond": &parts.millisecond} {
		unit(name, into)
	}
	_, hasOrdinal := units["ordinal"]
	switch {
	case isWeekly(units):
		year, week := at.ISOWeek()
		weekYear, weekNumber, weekday := float64(year), float64(week), float64((int(at.Weekday())+6)%7+1)
		unit("weekyear", &weekYear)
		unit("weeknumber", &weekNumber)
		unit("weekday", &weekday)
		parts.year, parts.month, parts.day = weekYear, 0, 4
		fourth := time.UnixMilli(int64(wallTime{year: weekYear, day: 4}.utc())).UTC()
		if math.IsNaN((wallTime{year: weekYear}).utc()) {
			return at, errors.New("the year is out of range")
		}
		parts.day += 7*(weekNumber-1) + weekday - 1 - float64((int(fourth.Weekday())+6)%7)
	case hasOrdinal:
		unit("year", &parts.year)
		parts.month, parts.day = 0, units["ordinal"]
	default:
		unit("year", &parts.year)
		if month, given := units["month"]; given {
			parts.month = month - 1
		}
		if day, given := units["day"]; given {
			parts.day = day
		} else if last := (wallTime{year: parts.year, month: parts.month + 1}).utc(); !math.IsNaN(last) {
			parts.day = min(parts.day, float64(time.UnixMilli(int64(last)).UTC().Day()))
		}
	}
	made := parts.in(at.Location())
	if math.IsNaN(made) {
		return at, errors.New("the date is out of range")
	}
	moved := time.UnixMilli(int64(made)).In(at.Location())
	if moved.Year() < 0 || moved.Year() > 9999 {
		return at, errors.New("the date is out of range")
	}
	return moved, nil
}

// sqlDate is what a database writes: a day, and perhaps a time with an offset or
// a zone.
var sqlDate = regexp.MustCompile(`^(\d{4}-\d\d-\d\d)(?: (\d\d:\d\d(?::\d\d(?:\.\d{1,30})?)?)(?: ?(Z|[+-]\d\d:?\d\d)| ([A-Za-z_]+(?:/[A-Za-z_+-]+){0,2}))?)?$`)

// mailDate reads the date of a mail or of HTTP: Sun, 01 Feb 2026 09:30:00 +0700.
func (e *evaluator) mailDate(text string) (dateValue, bool) {
	text = strings.TrimSpace(text)
	if len(text) > maxJSDateLength || !dayNameDate.MatchString(text) {
		return dateValue{}, false
	}
	millis, err := parseJSDate(text, e.ctx.location())
	if err != nil || math.IsNaN(millis) {
		return dateValue{}, false
	}
	return dateOnClock(time.UnixMilli(int64(millis)), e.ctx.location()), true
}

// registerDateMakers adds the other functions of DateTime that make a date.
func registerDateMakers() {
	define := func(name string, bounds arity, call func(*evaluator, []any) (any, error)) {
		namespaceFuncs["DateTime"][name] = builtinFunc{bounds: bounds, call: func(e *evaluator, args []any) (any, error) {
			if err := e.charge(dateSteps); err != nil {
				return nil, err
			}
			return call(e, args)
		}}
	}
	// DateTime.local(2026, 2, 1, 9, 30) and utc: now without a number.
	parts := []string{"year", "month", "day", "hour", "minute", "second", "millisecond"}
	for _, name := range []string{"local", "utc"} {
		define(name, arity{min: 0, max: 8}, func(e *evaluator, args []any) (any, error) {
			options := dateOptions{zone: e.ctx.location()}
			var language any
			if len(args) > 0 {
				if last, isObject := args[len(args)-1].(map[string]any); isObject {
					var err error
					if options, err = dateOptionsAt(e, args, len(args)-1); err != nil {
						return nil, fmt.Errorf("DateTime.%s(): %w", name, err)
					}
					language, args = last["locale"], args[:len(args)-1]
				}
			}
			if name == "utc" {
				options.zone = time.UTC
			}
			date := dateValue{at: e.ctx.clock().In(options.zone)}
			if len(args) > 0 && !IsUndefined(args[0]) {
				units := map[string]any{}
				for index, part := range parts[:min(len(args), len(parts))] {
					units[part] = args[index]
				}
				read, err := e.dateUnits(units, "DateTime."+name)
				if err != nil {
					return nil, err
				}
				date = dateOfUnits(read, date.at)
			}
			if isNullish(language) || date.invalid != nil {
				return date, nil
			}
			return date.inLanguage(language)
		})
	}
	define("fromObject", oneOrTwo, func(e *evaluator, args []any) (any, error) {
		options, err := dateOptionsAt(e, args, 1)
		if err != nil {
			return nil, fmt.Errorf("DateTime.fromObject(): %w", err)
		}
		units, err := e.dateUnits(args[0], "DateTime.fromObject")
		if err != nil {
			return nil, err
		}
		date := dateOfUnits(units, e.ctx.clock().In(options.zone))
		if date.invalid != nil {
			return date, nil
		}
		return date.inLocaleOf(args, 1)
	})
	// A text in a form of its own, or a date that is none.
	from := func(name string, read func(e *evaluator, text string, options dateOptions) (dateValue, bool)) {
		define(name, oneOrTwo, func(e *evaluator, args []any) (any, error) {
			options, err := dateOptionsAt(e, args, 1)
			if err != nil {
				return nil, fmt.Errorf("DateTime.%s(): %w", name, err)
			}
			if isNullish(args[0]) {
				return unparsable(fmt.Errorf("DateTime.%s() was given no text", name)), nil
			}
			text, isText := args[0].(string)
			if !isText {
				return nil, fmt.Errorf("DateTime.%s() needs a text, not %s", name, describeValue(args[0]))
			}
			date, ok := read(e, text, options)
			if !ok {
				return unparsable(fmt.Errorf("%q is not a date that DateTime.%s() reads", brief(text), name)), nil
			}
			return date.inLocaleOf(args, 1)
		})
	}
	from("fromSQL", func(e *evaluator, text string, options dateOptions) (dateValue, bool) {
		if len(text) > maxISOLength {
			return dateValue{}, false
		}
		found := sqlDate.FindStringSubmatch(text)
		if found == nil {
			return dateValue{}, false
		}
		zone := options.zone
		if found[4] != "" {
			if zone = zones.get(found[4]); zone == nil {
				return dateValue{}, false
			}
		}
		written := found[1]
		if found[2] != "" {
			written += "T" + found[2] + found[3]
		}
		at, ownOffset, err := isoDate(written, zone)
		return options.date(at, ownOffset || found[4] != ""), err == nil
	})
	for _, name := range []string{"fromRFC2822", "fromHTTP"} {
		from(name, func(e *evaluator, text string, options dateOptions) (dateValue, bool) {
			date, ok := e.mailDate(text)
			return dateOnClock(date.at, options.zone), ok
		})
	}
	for name, sign := range map[string]int{"min": -1, "max": 1} {
		define(name, anyArguments, func(_ *evaluator, args []any) (any, error) {
			var found any = Undefined
			var best dateValue
			for _, argument := range args {
				date, err := needDate(argument, "DateTime."+name)
				if err != nil {
					return nil, err
				}
				if IsUndefined(found) || date.at.Compare(best.at) == sign {
					found, best = date, date
				}
			}
			return found, nil
		})
	}
	define("isDateTime", fixed(1), func(_ *evaluator, args []any) (any, error) { return isDate(args[0]), nil })
}

// unparsable is the date that a text is not.
func unparsable(why error) dateValue {
	return dateValue{invalid: &notADate{reason: "unparsable", explanation: why.Error()}}
}

// dateOfUnits is the date of some units. What is left out in front of the largest
// of them is today's, and what is left out after is the least there is. now says
// the zone too.
func dateOfUnits(units map[string]float64, now time.Time) dateValue {
	order := []string{"year", "month", "day", "hour", "minute", "second", "millisecond"}
	least := map[string]float64{"month": 1, "day": 1, "weeknumber": 1, "weekday": 1, "ordinal": 1}
	year, week := now.ISOWeek()
	today := map[string]float64{
		"year": float64(now.Year()), "month": float64(now.Month()), "day": float64(now.Day()), "ordinal": float64(now.YearDay()),
		"weekyear": float64(year), "weeknumber": float64(week), "weekday": float64((int(now.Weekday())+6)%7 + 1),
		"hour": float64(now.Hour()), "minute": float64(now.Minute()), "second": float64(now.Second()), "millisecond": float64(now.Nanosecond() / 1e6),
	}
	_, hasOrdinal := units["ordinal"]
	if isWeekly(units) {
		order = append([]string{"weekyear", "weeknumber", "weekday"}, order[3:]...)
	} else if hasOrdinal {
		order = append([]string{"year", "ordinal"}, order[3:]...)
	}
	whole, given := map[string]float64{}, false
	for _, unit := range order {
		value, asked := units[unit]
		given = given || asked
		switch {
		case asked:
			whole[unit] = value
		case given:
			whole[unit] = least[unit]
		default:
			whole[unit] = today[unit]
		}
	}
	days, weeks := 31.0, 53.0
	if value := whole["weekyear"]; value > 0 && value < 10_000 {
		weeks = float64(weeksIn(int(value)))
	}
	if month := (wallTime{year: whole["year"], month: whole["month"]}).utc(); !math.IsNaN(month) {
		days = float64(time.UnixMilli(int64(month)).UTC().Day())
	}
	yearDays := 365.0
	if end := (wallTime{year: whole["year"], month: 12}).utc(); !math.IsNaN(end) {
		yearDays = float64(time.UnixMilli(int64(end)).UTC().YearDay())
	}
	for unit, most := range map[string]float64{
		"year": 9999, "weekyear": 9999, "month": 12, "day": days, "ordinal": yearDays, "weeknumber": weeks, "weekday": 7,
		"hour": 23, "minute": 59, "second": 59, "millisecond": 999,
	} {
		value, used := whole[unit]
		if unit == "hour" && value == 24 && whole["minute"]+whole["second"]+whole["millisecond"] == 0 {
			// The midnight a day ends on.
			continue
		}
		if used && (value < least[unit] || value > most) {
			return dateValue{invalid: &notADate{reason: "unit out of range", explanation: fmt.Sprintf("there is no %s %s in that date", unit, jsNumber(value))}}
		}
	}
	at, err := setUnits(time.Date(2000, 1, 1, 0, 0, 0, 0, now.Location()), whole)
	if err != nil {
		return dateValue{invalid: &notADate{reason: "unit out of range", explanation: err.Error()}}
	}
	return dateValue{at: at}
}
