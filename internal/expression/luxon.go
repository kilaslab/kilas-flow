package expression

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
)

// dateValue is what `$now`, `$today` and `DateTime` produce.
//
// It is a distinct type so a date function can refuse a receiver that is not a
// date instead of re-parsing whatever it was given. Two things about it are
// load-bearing and were both wrong before:
//
//   - It never escapes the evaluator as this struct. A lone `{{ $now }}` is
//     converted to a time.Time, and nested in an object it marshals as an ISO
//     string, because the old unexported struct marshalled to `{}` — a Set node
//     wrote the literal text `{}` where n8n wrote a timestamp, and the DateTime
//     and IF nodes refused it as "not a date".
//   - It renders as ISO with milliseconds and an offset, which is the string
//     n8n produces (`2026-09-19T15:36:41.792+07:00`) and what an upstream API
//     accepts. Dropping the milliseconds made every round-tripped timestamp
//     compare unequal.
//
// locale is the language setLocale() asked for, and American English without one.
// invalid is why the date is none: DateTime.fromISO() answers with such a date for
// a text it cannot read, as Luxon does, so that `.isValid` can ask.
type dateValue struct {
	at      time.Time
	locale  string
	invalid *notADate
}

// notADate is why there is no date: Luxon's word for it, and ours.
type notADate struct{ reason, explanation string }

func (reason *notADate) Error() string { return reason.explanation }

// moved is another moment on the same terms.
func (value dateValue) moved(at time.Time) dateValue {
	value.at = at
	return value
}

// in is the language a date is written in, or nil for the English that the
// tokens are in by themselves.
func (value dateValue) in() *language {
	if value.locale == "" || value.locale == americanEnglish {
		return nil
	}
	return languageNamed(value.locale)
}

// isDate reports whether a value is a date: the evaluator's own, or one a node
// left in an item.
func isDate(value any) bool {
	switch value.(type) {
	case dateValue, time.Time:
		return true
	default:
		return false
	}
}

// isoMilliLayout is n8n's rendering of a DateTime: ISO 8601, milliseconds,
// numeric offset. See isoOffset for UTC.
const isoMilliLayout = "2006-01-02T15:04:05.000-07:00"

func (value dateValue) String() string {
	if value.invalid != nil {
		return invalidText
	}
	return DateText(value.at)
}

// invalidText is what Luxon writes for a date that is none.
const invalidText = "Invalid DateTime"

// DateText is a date as text, the way an expression writes one into a longer
// text. A node that puts a date it was handed into a text field uses it.
func DateText(at time.Time) string { return at.Format(isoOffset(at, isoMilliLayout)) }

// isoOffset is a layout that ends in the offset, for this date. As in Luxon, one
// in UTC itself ends in Z: the + of +00:00 is a space in an address, and some
// services do not read it. A zone that is at UTC for now, as London in winter,
// keeps the numbers.
func isoOffset(at time.Time, layout string) string {
	if _, offset := at.Zone(); offset != 0 || at.Location().String() != "UTC" && at.Location().String() != "" {
		return layout
	}
	if cut, ends := strings.CutSuffix(layout, "-07:00"); ends {
		return cut + "Z"
	}
	return layout
}

// DateOf is the moment of a date in an item or a parameter, and whether the value
// is one. A date that is a whole field reaches a node as a time.Time. Inside an
// object or a list, and so in an item made of one, it keeps this package's type,
// which no other package can name.
func DateOf(value any) (time.Time, bool) {
	switch typed := value.(type) {
	case dateValue:
		return typed.at, true
	case time.Time:
		return typed, true
	default:
		return time.Time{}, false
	}
}

// MarshalJSON keeps a date that ends up inside an object or a list readable.
func (value dateValue) MarshalJSON() ([]byte, error) {
	if value.invalid != nil {
		return []byte("null"), nil
	}
	return json.Marshal(value.String())
}

// property reads a Luxon getter: `$now.year`, `$now.weekday`.
//
// These are properties rather than method calls in Luxon, so `$now.year` has to
// work and `$now.year()` has to not.
func (value dateValue) property(name string) (any, error) {
	at := value.at
	if value.invalid != nil {
		switch name {
		case "isValid":
			return false, nil
		case "invalidReason":
			return value.invalid.reason, nil
		case "invalidExplanation":
			return value.invalid.explanation, nil
		case "zoneName", "monthLong", "monthShort", "weekdayLong", "weekdayShort":
			return nil, nil
		}
		property, err := dateValue{}.property(name)
		if _, isNumber := property.(float64); isNumber {
			property = math.NaN()
		}
		return property, err
	}
	switch name {
	case "year":
		return float64(at.Year()), nil
	case "month":
		return float64(at.Month()), nil
	case "day":
		return float64(at.Day()), nil
	case "hour":
		return float64(at.Hour()), nil
	case "minute":
		return float64(at.Minute()), nil
	case "second":
		return float64(at.Second()), nil
	case "millisecond":
		return float64(at.Nanosecond() / int(time.Millisecond)), nil
	case "weekday":
		// Luxon numbers Monday as 1 and Sunday as 7, where Go numbers Sunday 0.
		weekday := int(at.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		return float64(weekday), nil
	case "zoneName":
		return at.Location().String(), nil
	case "isValid":
		return true, nil
	case "offset":
		_, seconds := at.Zone()
		return float64(seconds / 60), nil
	case "quarter":
		return float64((at.Month() + 2) / 3), nil
	case "weekNumber":
		_, week := at.ISOWeek()
		return float64(week), nil
	case "weekYear":
		year, _ := at.ISOWeek()
		return float64(year), nil
	case "ordinal":
		return float64(at.YearDay()), nil
	case "daysInMonth":
		return float64(time.Date(at.Year(), at.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()), nil
	case "daysInYear":
		return float64(time.Date(at.Year(), 12, 31, 0, 0, 0, 0, time.UTC).YearDay()), nil
	case "isInLeapYear":
		return time.Date(at.Year(), 12, 31, 0, 0, 0, 0, time.UTC).YearDay() == 366, nil
	case "weeksInWeekYear":
		year, _ := at.ISOWeek()
		return float64(weeksIn(year)), nil
	case "offsetNameShort":
		return datetime.Token(at, "ZZZZ"), nil
	case "isInDST":
		return at.IsDST(), nil
	case "locale":
		return cmp.Or(value.locale, americanEnglish), nil
	case "invalidReason", "invalidExplanation":
		return nil, nil
	case "monthLong":
		return luxonFormat(at, "LLLL", value.in()), nil
	case "monthShort":
		return luxonFormat(at, "LLL", value.in()), nil
	case "weekdayLong":
		return luxonFormat(at, "cccc", value.in()), nil
	case "weekdayShort":
		return luxonFormat(at, "ccc", value.in()), nil
	case "ts":
		return float64(at.UnixMilli()), nil
	case "zone":
		return map[string]any{"name": at.Location().String()}, nil
	default:
		return Undefined, nil
	}
}

// luxonFormat renders a date with Luxon's format tokens rather than Go's.
//
// `$now.format('yyyy')` came back as the literal text `yyyy` because the pattern
// went straight to time.Format, and `$today.plus({days: 14}).format("d. MMM. y")`
// is a real imported expression. Echoing the pattern is the worst of the two
// possible behaviours: the workflow keeps running and writes the wrong value.
//
// The tokens are the Date & Time node's, from one table; one it does not know
// is emitted as written, and text inside single quotes or square brackets is
// literal, which is Luxon's own escaping. in is the language, or nil for English.
func luxonFormat(at time.Time, pattern string, in *language) string {
	var builder strings.Builder
	for _, part := range patternParts(pattern) {
		if part.literal {
			builder.WriteString(part.text)
		} else if in != nil {
			builder.WriteString(in.token(at, part.text))
		} else {
			builder.WriteString(datetime.Token(at, part.text))
		}
	}
	return builder.String()
}

func isFormatLetter(char byte) bool {
	return (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z')
}

func startOfDay(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

// parseDate reads the value types a workflow hands to a date function: an ISO
// string, epoch milliseconds, another date, or the item's own time value. zone
// is where a number stands and a text without an offset is read, see isoDate. A
// text with an offset and a date that has a zone keep them.
func parseDate(value any, zone *time.Location) (dateValue, error) {
	switch typed := value.(type) {
	case dateValue:
		if typed.invalid != nil {
			return dateValue{}, typed.invalid
		}
		return typed, nil
	case time.Time:
		return dateValue{at: typed}, nil
	case *jsDate:
		if !typed.valid() {
			return dateValue{}, fmt.Errorf("an invalid Date is not a date")
		}
		return dateOnClock(typed.utc(), zone), nil
	case float64:
		return dateOnClock(time.UnixMilli(int64(typed)), zone), nil
	case string:
		// A database writes the day and the time with a space between them.
		text := strings.TrimSpace(typed)
		if len(text) <= maxISOLength {
			text = strings.Replace(text, " ", "T", 1)
		}
		parsed, _, err := isoDate(text, zone)
		if err != nil {
			return dateValue{}, fmt.Errorf("%q is not a date", brief(typed))
		}
		return dateValue{at: parsed}, nil
	default:
		return dateValue{}, fmt.Errorf("%s is not a date", describeValue(value))
	}
}
