package expression

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Luxon's Duration and Interval: a length of time in units, and the stretch from
// one date to another.

// duration holds each unit by itself, as Luxon does: 90 minutes are not an hour
// and a half until somebody asks.
type duration struct{ units map[string]float64 }

// casual is how many of each unit there are in the one before it, by Luxon's
// rough calendar: 30 days in a month and 365 in a year.
var casual = map[string]map[string]float64{
	"year":    {"quarter": 4, "month": 12, "week": 52, "day": 365, "hour": 365 * 24},
	"quarter": {"month": 3, "week": 13, "day": 91, "hour": 91 * 24},
	"month":   {"week": 4, "day": 30, "hour": 30 * 24},
	"week":    {"day": 7, "hour": 7 * 24},
	"day":     {"hour": 24},
	"hour":    {"hour": 1},
}

var clockUnits = map[string]float64{"hour": 3_600_000, "minute": 60_000, "second": 1000, "millisecond": 1}

// unitsIn is how many of the smaller unit are in the larger one.
func unitsIn(larger, smaller string) float64 {
	if larger == smaller {
		return 1
	}
	if count, known := casual[larger][smaller]; known {
		return count
	}
	if length, isClock := clockUnits[larger]; isClock {
		return length / clockUnits[smaller]
	}
	return casual[larger]["hour"] * clockUnits["hour"] / clockUnits[smaller]
}

// shifted is the same length in other units: whole ones, and what is left in the
// smallest.
func (length *duration) shifted(units []string) *duration {
	made, left := map[string]float64{}, map[string]float64{}
	last := ""
	for _, unit := range durationUnits {
		own, given := length.units[unit]
		if !slices.Contains(units, unit) {
			if given {
				left[unit] = own
			}
			continue
		}
		last = unit
		for _, larger := range durationUnits {
			if amount := left[larger]; amount != 0 {
				own += unitsIn(larger, unit) * amount
				left[larger] = 0
			}
		}
		made[unit] = math.Trunc(own)
		// Rounded, or a tenth of a second would be 99.99 milliseconds.
		left[unit] = (own*1000 - made[unit]*1000) / 1000
	}
	for unit, amount := range left {
		if amount == 0 || last == "" {
			continue
		}
		if slices.Index(durationUnits, unit) <= slices.Index(durationUnits, last) {
			made[last] += amount * unitsIn(unit, last)
		} else {
			made[last] += amount / unitsIn(last, unit)
		}
	}
	// Too much of a unit goes into the next larger one, and one of another sign is
	// taken from it: 90 minutes are 1 hour 30, and an hour less 10 minutes is 50.
	sign := 1.0
	if (&duration{made}).in("millisecond") < 0 {
		sign = -1
	}
	smaller := ""
	for _, unit := range slices.Backward(durationUnits) {
		if _, given := made[unit]; !given {
			continue
		}
		if smaller != "" {
			per := unitsIn(unit, smaller)
			whole := math.Floor(made[smaller] * sign / per)
			made[unit] += sign * whole
			made[smaller] -= sign * whole * per
		}
		smaller = unit
	}
	return &duration{made}
}

// in is the whole length in one unit.
func (length *duration) in(unit string) float64 {
	total := 0.0
	for index, own := range durationUnits {
		amount := length.units[own]
		if amount == 0 {
			continue
		}
		if index <= slices.Index(durationUnits, unit) {
			total += amount * unitsIn(own, unit)
		} else {
			total += amount / unitsIn(unit, own)
		}
	}
	return total
}

func (length *duration) property(name string) any {
	if name == "isValid" {
		return true
	}
	unit := durationUnit(name)
	if unit == "" || unit == name {
		return Undefined
	}
	return length.units[unit]
}

// String is a length as ISO 8601 writes it: P1DT2H.
func (length *duration) String() string {
	var text strings.Builder
	text.WriteByte('P')
	write := func(amount float64, letter string) {
		if amount != 0 {
			text.WriteString(jsNumber(amount) + letter)
		}
	}
	units := length.units
	write(units["year"], "Y")
	write(units["month"]+3*units["quarter"], "M")
	write(units["week"], "W")
	write(units["day"], "D")
	seconds := math.Round(units["second"]*1000+units["millisecond"]) / 1000
	if units["hour"] != 0 || units["minute"] != 0 || seconds != 0 {
		text.WriteByte('T')
		write(units["hour"], "H")
		write(units["minute"], "M")
		write(seconds, "S")
	}
	if text.Len() == 1 {
		return "PT0S"
	}
	return text.String()
}

// DurationText is what Difference gives as ISO 8601 writes it: P1DT2H.
func DurationText(between map[string]any) string {
	length := &duration{map[string]float64{}}
	for name, amount := range between {
		length.units[durationUnit(name)], _ = amount.(float64)
	}
	return length.String()
}

// object is the units by their names, as toObject() has them.
func (length *duration) object() map[string]any {
	object := make(map[string]any, len(length.units))
	for unit, amount := range length.units {
		object[unit+"s"] = amount + 0
	}
	return object
}

// durationTokens are the letters of a pattern.
var durationTokens = map[byte]string{'y': "year", 'M': "month", 'w': "week", 'd': "day", 'h': "hour", 'm': "minute", 's': "second", 'S': "millisecond"}

func unitOfToken(part patternPart) string {
	if part.literal {
		return ""
	}
	return durationTokens[part.text[0]]
}

// format writes a length by a pattern: hh:mm. The units in it share all of it.
func (length *duration) format(pattern string) string {
	parts := patternParts(pattern)
	var units []string
	for _, part := range parts {
		if unit := unitOfToken(part); unit != "" {
			units = append(units, unit)
		}
	}
	shifted := length.shifted(units)
	var text strings.Builder
	for _, part := range parts {
		unit := unitOfToken(part)
		if unit == "" {
			text.WriteString(part.text)
			continue
		}
		amount := math.Floor(shifted.units[unit])
		if amount < 0 {
			text.WriteByte('-')
		}
		number := jsNumber(math.Abs(amount))
		if missing := len(part.text) - len(number); missing > 0 {
			number = strings.Repeat("0", missing) + number
		}
		text.WriteString(number)
	}
	return text.String()
}

// isoDuration is P1Y2M3W4DT5H6M7.5S. Each may have a sign.
var isoDuration = regexp.MustCompile(`^([-+]?)P(?:(-?\d{1,9}(?:\.\d{1,9})?)Y)?(?:(-?\d{1,9}(?:\.\d{1,9})?)M)?(?:(-?\d{1,9}(?:\.\d{1,9})?)W)?(?:(-?\d{1,9}(?:\.\d{1,9})?)D)?(?:T(?:(-?\d{1,9}(?:\.\d{1,9})?)H)?(?:(-?\d{1,9}(?:\.\d{1,9})?)M)?(?:(-?\d{1,20})(?:[.,](\d{1,9}))?S)?)?$`)

func durationFromISO(text string) (*duration, error) {
	var found []string
	if len(text) < 200 {
		found = isoDuration.FindStringSubmatch(text)
	}
	if found == nil || len(strings.TrimLeft(text, "+-P")) == 0 {
		return nil, fmt.Errorf("%q is not a length of time such as 'PT1H30M'", brief(text))
	}
	sign := 1.0
	if found[1] == "-" {
		sign = -1
	}
	units := map[string]float64{}
	for index, unit := range []string{"year", "month", "week", "day", "hour", "minute", "second"} {
		if written := found[index+2]; written != "" {
			number, _ := strconv.ParseFloat(written, 64)
			units[unit] = sign * number
		}
	}
	if fraction := found[9]; fraction != "" {
		millis := float64(wholeNumber((fraction + "00")[:3]))
		if units["second"] < 0 || strings.HasPrefix(found[8], "-") != (sign < 0) {
			millis = -millis
		}
		units["millisecond"] = millis
	}
	return &duration{units}, nil
}

// durationOf reads what Luxon takes for a length of time: one, an object of
// units, or milliseconds.
func (e *evaluator) durationOf(value any, name string) (*duration, error) {
	switch typed := value.(type) {
	case *duration:
		return typed, nil
	case float64:
		return &duration{map[string]float64{"millisecond": typed}}, nil
	case map[string]any:
		if err := e.charge(len(typed)); err != nil {
			return nil, err
		}
		units := map[string]float64{}
		for key, entry := range members(typed) {
			if isNullish(entry) {
				continue
			}
			unit := durationUnit(key)
			if unit == "" {
				return nil, fmt.Errorf("%s() does not know the unit %q", name, brief(key))
			}
			number, err := e.number(entry)
			if err != nil {
				return nil, err
			}
			if math.IsNaN(number) || math.IsInf(number, 0) {
				return nil, fmt.Errorf("%s(): %s is %s, which is no number", name, brief(key), describeValue(entry))
			}
			units[unit] = number
		}
		return &duration{units}, nil
	}
	return nil, fmt.Errorf("%s() needs a length of time such as { hours: 5 }, not %s", name, describeValue(value))
}

// unitNames reads units that are arguments, one by one or in a list.
func unitNames(args []any, name string) ([]string, error) {
	if len(args) == 1 {
		if list, isList := args[0].([]any); isList {
			args = list
		}
	}
	units := make([]string, 0, len(durationUnits))
	for _, argument := range args {
		text, _ := argument.(string)
		unit := durationUnit(text)
		if unit == "" {
			return nil, fmt.Errorf("%s() does not know the unit %s", name, describeValue(argument))
		}
		if !slices.Contains(units, unit) {
			units = append(units, unit)
		}
	}
	return units, nil
}

type durationMethod struct {
	bounds arity
	call   func(e *evaluator, length *duration, args []any) (any, error)
}

var durationMethods = map[string]durationMethod{}

// interval is from one date to another. One that ends before it begins is none.
type interval struct{ start, end dateValue }

func (stretch *interval) valid() bool { return !stretch.end.at.Before(stretch.start.at) }

func (stretch *interval) property(name string) any {
	switch name {
	case "start", "s":
		return stretch.start
	case "end", "e":
		return stretch.end
	case "isValid":
		return stretch.valid()
	}
	return Undefined
}

func (stretch *interval) String() string {
	if !stretch.valid() {
		return "Invalid Interval"
	}
	return stretch.start.String() + "/" + stretch.end.String()
}

var intervalMethods = map[string]durationMethod{}

// ofDuration is a method of a length of time.
func (e *evaluator) ofDuration(length *duration, name string, args []any) (any, error) {
	method, found := durationMethods[name]
	if !found {
		return nil, fmt.Errorf("a length of time has no %s()", name)
	}
	if err := method.bounds.checkLeast(name, len(args)); err != nil {
		return nil, err
	}
	if err := e.charge(4 * dateSteps); err != nil {
		return nil, err
	}
	return method.call(e, length, args)
}

// dateIn is parseDate with the work of a text counted, since it trims one of
// any length.
func (e *evaluator) dateIn(value any) (dateValue, error) {
	if text, isText := value.(string); isText {
		if err := e.scan(len(text), searchRate); err != nil {
			return dateValue{}, err
		}
	}
	return parseDate(value, e.ctx.location())
}

func (e *evaluator) ofInterval(stretch *interval, name string, args []any) (any, error) {
	method, found := intervalMethods[name]
	if !found {
		return nil, fmt.Errorf("an Interval has no %s() here", name)
	}
	if err := method.bounds.checkLeast(name, len(args)); err != nil {
		return nil, err
	}
	if err := e.charge(4 * dateSteps); err != nil {
		return nil, err
	}
	return method.call(e, nil, append([]any{stretch}, args...))
}

// differenceAsDuration is what diff() gave, as the length of time it is in Luxon.
// diff() answers with the number itself, so that it can be compared, and a method
// of a Duration that is called right there, `.diff(other).as('hours')`, reads it
// with the unit it was asked in.
func (e *evaluator) differenceAsDuration(call callNode, value any, method string) (any, error) {
	callee, isMethod := call.callee.(memberNode)
	if !isMethod || callee.name != "diff" && callee.name != "diffNow" {
		return value, nil
	}
	switch typed := value.(type) {
	case map[string]any:
		if method == "toObject" {
			return value, nil
		}
		return e.durationOf(typed, "diff")
	case float64:
		switch method {
		case "toString", "valueOf", "toJSON", "toLocaleString":
			return value, nil
		}
		unit, err := e.unitOfDifference(call)
		if err != nil {
			return nil, err
		}
		return &duration{map[string]float64{unit: typed}}, nil
	}
	return value, nil
}

func registerDurations() {
	define := func(name string, bounds arity, call func(e *evaluator, length *duration, args []any) (any, error)) {
		durationMethods[name] = durationMethod{bounds, call}
	}
	define("as", fixed(1), func(_ *evaluator, length *duration, args []any) (any, error) {
		units, err := unitNames(args[:1], "as")
		if err != nil || len(units) != 1 {
			return nil, cmp.Or(err, errors.New("as() needs one unit, such as as('hours')"))
		}
		return length.in(units[0]), nil
	})
	define("get", fixed(1), func(_ *evaluator, length *duration, args []any) (any, error) {
		units, err := unitNames(args[:1], "get")
		if err != nil || len(units) != 1 {
			return nil, cmp.Or(err, errors.New("get() needs one unit, such as get('hours')"))
		}
		return length.units[units[0]], nil
	})
	define("shiftTo", anyArguments, func(_ *evaluator, length *duration, args []any) (any, error) {
		units, err := unitNames(args, "shiftTo")
		if err != nil || len(units) == 0 {
			return length, err
		}
		return length.shifted(units), nil
	})
	define("normalize", fixed(0), func(_ *evaluator, length *duration, _ []any) (any, error) {
		units := make([]string, 0, len(length.units))
		for unit := range length.units {
			units = append(units, unit)
		}
		return length.shifted(units), nil
	})
	define("toObject", noneOrOne, func(_ *evaluator, length *duration, _ []any) (any, error) { return length.object(), nil })
	define("toFormat", oneOrTwo, func(e *evaluator, length *duration, args []any) (any, error) {
		pattern, err := e.argument(args[0])
		if err != nil {
			return nil, err
		}
		if len(pattern) > maxWrittenPattern {
			return nil, fmt.Errorf("toFormat(): the pattern is longer than %d bytes", maxWrittenPattern)
		}
		if err := e.charge(len(pattern)); err != nil {
			return nil, err
		}
		written := length.format(pattern)
		return written, e.holdText(len(written))
	})
	for _, name := range []string{"toMillis", "valueOf"} {
		define(name, fixed(0), func(_ *evaluator, length *duration, _ []any) (any, error) { return length.in("millisecond"), nil })
	}
	for _, name := range []string{"toISO", "toString", "toJSON"} {
		define(name, noneOrOne, func(_ *evaluator, length *duration, _ []any) (any, error) { return length.String(), nil })
	}
	define("isValid", fixed(0), func(*evaluator, *duration, []any) (any, error) { return true, nil })
	define("negate", fixed(0), func(_ *evaluator, length *duration, _ []any) (any, error) {
		return length.plus(&duration{}, -1, 1), nil
	})
	for name, sign := range map[string]float64{"plus": 1, "minus": -1} {
		define(name, fixed(1), func(e *evaluator, length *duration, args []any) (any, error) {
			other, err := e.durationOf(args[0], name)
			if err != nil {
				return nil, err
			}
			return length.plus(other, 1, sign), nil
		})
	}
	define("equals", fixed(1), func(_ *evaluator, length *duration, args []any) (any, error) {
		other, isDuration := args[0].(*duration)
		if !isDuration {
			return false, nil
		}
		for _, unit := range durationUnits {
			if length.units[unit] != other.units[unit] {
				return false, nil
			}
		}
		return true, nil
	})
	define("toHuman", noneOrOne, func(e *evaluator, length *duration, args []any) (any, error) {
		if len(args) > 0 && !isNullish(args[0]) {
			return nil, fmt.Errorf("toHuman() takes no options here")
		}
		var pieces []string
		for _, unit := range durationUnits {
			amount, given := length.units[unit]
			if !given {
				continue
			}
			if math.Abs(amount) != 1 {
				unit += "s"
			}
			pieces = append(pieces, jsNumber(math.Round(amount*1000)/1000)+" "+unit)
		}
		text := strings.Join(pieces, ", ")
		return text, e.holdText(len(text))
	})

	stretch := func(name string, bounds arity, call func(e *evaluator, stretch *interval, args []any) (any, error)) {
		intervalMethods[name] = durationMethod{bounds, func(e *evaluator, _ *duration, args []any) (any, error) {
			of, _ := args[0].(*interval)
			return call(e, of, args[1:])
		}}
	}
	lengthIn := func(stretch *interval, args []any, name string) (float64, string, error) {
		unit := "millisecond"
		if len(args) > 0 && !isNullish(args[0]) {
			units, err := unitNames(args[:1], name)
			if err != nil || len(units) != 1 {
				return 0, "", cmp.Or(err, errors.New(name+"() needs one unit, such as 'hours'"))
			}
			unit = units[0]
		}
		if !stretch.valid() {
			return math.NaN(), unit, nil
		}
		return difference(stretch.end.at, stretch.start.at, unit), unit, nil
	}
	stretch("length", noneOrOne, func(_ *evaluator, stretch *interval, args []any) (any, error) {
		amount, _, err := lengthIn(stretch, args, "length")
		return amount, err
	})
	stretch("toDuration", spaces, func(e *evaluator, stretch *interval, args []any) (any, error) {
		if len(args) > 0 {
			if units, several := args[0].([]any); several {
				split, err := e.splitDifference(stretch.end.at, stretch.start.at, units)
				if err != nil {
					return nil, err
				}
				return e.durationOf(split, "toDuration")
			}
		}
		amount, unit, err := lengthIn(stretch, args, "toDuration")
		return &duration{map[string]float64{unit: amount}}, err
	})
	stretch("contains", fixed(1), func(e *evaluator, stretch *interval, args []any) (any, error) {
		date, err := e.dateIn(args[0])
		if err != nil {
			return nil, fmt.Errorf("contains(): %w", err)
		}
		return stretch.valid() && !date.at.Before(stretch.start.at) && date.at.Before(stretch.end.at), nil
	})
	stretch("overlaps", fixed(1), func(_ *evaluator, stretch *interval, args []any) (any, error) {
		other, isInterval := args[0].(*interval)
		if !isInterval {
			return nil, fmt.Errorf("overlaps() needs another Interval")
		}
		return stretch.valid() && other.valid() && stretch.end.at.After(other.start.at) && stretch.start.at.Before(other.end.at), nil
	})
	stretch("isEmpty", fixed(0), func(_ *evaluator, stretch *interval, _ []any) (any, error) {
		return stretch.valid() && stretch.start.at.Equal(stretch.end.at), nil
	})
	stretch("isValid", fixed(0), func(_ *evaluator, stretch *interval, _ []any) (any, error) { return stretch.valid(), nil })
	for _, name := range []string{"toISO", "toString"} {
		stretch(name, noneOrOne, func(_ *evaluator, stretch *interval, _ []any) (any, error) { return stretch.String(), nil })
	}

	// The names the parser has to know, where no date, list or text has them.
	for _, own := range []map[string]durationMethod{durationMethods, intervalMethods} {
		for name, method := range own {
			if _, known := methods[name]; known {
				continue
			}
			what := "a length of time, as Duration.fromObject({ hours: 5 }) makes one"
			if _, isLength := durationMethods[name]; !isLength {
				what = "an Interval, as Interval.fromDateTimes(start, end) makes one"
			}
			register(name, method.bounds, func(receiver any, _ []any) (any, error) {
				if name == "length" {
					return nil, fmt.Errorf("length() needs %s; a text and a list have .length, without parentheses", what)
				}
				return nil, fmt.Errorf("%s() needs %s, not %s", name, what, brief(receiver))
			})
		}
	}

	makes := func(owner, name string, bounds arity, call func(e *evaluator, args []any) (any, error)) {
		if namespaceFuncs[owner] == nil {
			namespaceFuncs[owner] = map[string]builtinFunc{}
		}
		namespaceFuncs[owner][name] = builtinFunc{bounds: bounds, call: func(e *evaluator, args []any) (any, error) {
			if err := e.charge(dateSteps); err != nil {
				return nil, err
			}
			if err := e.hold(4 * collectionSize); err != nil {
				return nil, err
			}
			return call(e, args)
		}}
	}
	makes("Duration", "fromObject", oneOrTwo, func(e *evaluator, args []any) (any, error) {
		if _, isObject := args[0].(map[string]any); !isObject {
			return nil, fmt.Errorf("Duration.fromObject() needs an object such as { hours: 5 }")
		}
		return e.durationOf(args[0], "Duration.fromObject")
	})
	makes("Duration", "fromMillis", oneOrTwo, func(e *evaluator, args []any) (any, error) {
		millis, ok := toCount(args[0])
		if !ok || math.IsNaN(millis) || math.IsInf(millis, 0) {
			return nil, fmt.Errorf("Duration.fromMillis() needs milliseconds")
		}
		return e.durationOf(millis, "Duration.fromMillis")
	})
	makes("Duration", "fromISO", oneOrTwo, func(_ *evaluator, args []any) (any, error) {
		text, _ := args[0].(string)
		return orNothing(durationFromISO(text))
	})
	makes("Duration", "isDuration", fixed(1), func(_ *evaluator, args []any) (any, error) {
		_, isDuration := args[0].(*duration)
		return isDuration, nil
	})
	makes("Interval", "fromDateTimes", fixed(2), func(e *evaluator, args []any) (any, error) {
		start, err := e.dateIn(args[0])
		if err != nil {
			return nil, fmt.Errorf("Interval.fromDateTimes(): %w", err)
		}
		end, err := e.dateIn(args[1])
		if err != nil {
			return nil, fmt.Errorf("Interval.fromDateTimes(): %w", err)
		}
		return &interval{start: start, end: end}, nil
	})
	for name, sign := range map[string]int{"after": 1, "before": -1} {
		makes("Interval", name, fixed(2), func(e *evaluator, args []any) (any, error) {
			date, err := e.dateIn(args[0])
			if err != nil {
				return nil, fmt.Errorf("Interval.%s(): %w", name, err)
			}
			length, err := e.durationOf(args[1], "Interval."+name)
			if err != nil {
				return nil, err
			}
			other, err := length.total(sign).moved(date, name)
			if err != nil {
				return nil, err
			}
			if sign < 0 {
				date, other = other, date
			}
			return &interval{start: date, end: other}, nil
		})
	}
}

// total is a length of time as what moves a date, forwards or back.
func (length *duration) total(sign int) *dateDuration {
	total := &dateDuration{}
	for unit, amount := range length.units {
		total.add(float64(sign)*amount, unit)
	}
	return total
}

// plus is the two lengths, each times a factor, unit by unit.
func (length *duration) plus(other *duration, own, others float64) *duration {
	sum := map[string]float64{}
	for unit, amount := range length.units {
		sum[unit] = own*amount + 0
	}
	for unit, amount := range other.units {
		sum[unit] += others * amount
	}
	return &duration{sum}
}

// orNothing keeps a nil of a type of its own out of a value.
func orNothing(length *duration, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return length, nil
}
