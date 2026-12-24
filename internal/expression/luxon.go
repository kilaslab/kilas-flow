package expression

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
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
type dateValue struct{ at time.Time }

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
// numeric offset.
const isoMilliLayout = "2006-01-02T15:04:05.000-07:00"

func (value dateValue) String() string { return DateText(value.at) }

// DateText is a date as text, the way an expression writes one into a longer
// text. A node that puts a date it was handed into a text field uses it.
func DateText(at time.Time) string { return at.Format(isoMilliLayout) }

// MarshalJSON keeps a date that ends up inside an object or a list readable.
func (value dateValue) MarshalJSON() ([]byte, error) {
	return json.Marshal(value.String())
}

// property reads a Luxon getter: `$now.year`, `$now.weekday`.
//
// These are properties rather than method calls in Luxon, so `$now.year` has to
// work and `$now.year()` has to not.
func (value dateValue) property(name string) (any, error) {
	at := value.at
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
// The subset below is what the corpus uses; a token this does not know is
// emitted as written, and text inside single quotes or square brackets is
// literal, which is Luxon's own escaping.
func luxonFormat(at time.Time, pattern string) string {
	var builder strings.Builder
	for _, part := range patternParts(pattern) {
		if part.literal {
			builder.WriteString(part.text)
		} else {
			builder.WriteString(luxonToken(at, part.text))
		}
	}
	return builder.String()
}

func isFormatLetter(char byte) bool {
	return (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z')
}

func luxonToken(at time.Time, token string) string {
	switch token {
	case "y":
		return strconv.Itoa(at.Year())
	case "yyyy":
		return fmt.Sprintf("%04d", at.Year())
	case "yy":
		return fmt.Sprintf("%02d", at.Year()%100)
	case "M", "L":
		return strconv.Itoa(int(at.Month()))
	case "MM", "LL":
		return fmt.Sprintf("%02d", int(at.Month()))
	case "MMM", "LLL":
		return at.Format("Jan")
	case "MMMM", "LLLL":
		return at.Format("January")
	case "d":
		return strconv.Itoa(at.Day())
	case "dd":
		return fmt.Sprintf("%02d", at.Day())
	case "E", "c":
		weekday := int(at.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		return strconv.Itoa(weekday)
	case "EEE", "ccc":
		return at.Format("Mon")
	case "EEEE", "cccc":
		return at.Format("Monday")
	case "H":
		return strconv.Itoa(at.Hour())
	case "HH":
		return fmt.Sprintf("%02d", at.Hour())
	case "h":
		return strconv.Itoa(hour12(at))
	case "hh":
		return fmt.Sprintf("%02d", hour12(at))
	case "m":
		return strconv.Itoa(at.Minute())
	case "mm":
		return fmt.Sprintf("%02d", at.Minute())
	case "s":
		return strconv.Itoa(at.Second())
	case "ss":
		return fmt.Sprintf("%02d", at.Second())
	case "S":
		return strconv.Itoa(at.Nanosecond() / int(time.Millisecond))
	case "SSS":
		return fmt.Sprintf("%03d", at.Nanosecond()/int(time.Millisecond))
	case "a":
		if at.Hour() < 12 {
			return "AM"
		}
		return "PM"
	case "Z", "ZZ", "ZZZ":
		_, seconds := at.Zone()
		return offsetText(seconds, offsetStyle(len(token)-1))
	case "z":
		return at.Location().String()
	case "q":
		return strconv.Itoa((int(at.Month())-1)/3 + 1)
	case "D":
		return fmt.Sprintf("%d/%d/%d", at.Month(), at.Day(), at.Year())
	case "DD":
		return at.Format("Jan 2, 2006")
	case "DDD":
		return at.Format("January 2, 2006")
	case "DDDD":
		return at.Format("Monday, January 2, 2006")
	case "o":
		return strconv.Itoa(at.YearDay())
	case "ooo":
		return fmt.Sprintf("%03d", at.YearDay())
	case "W", "WW":
		_, week := at.ISOWeek()
		return fmt.Sprintf("%0*d", len(token), week)
	case "kkkk":
		year, _ := at.ISOWeek()
		return fmt.Sprintf("%04d", year)
	case "X":
		return strconv.FormatInt(at.Unix(), 10)
	case "x":
		return strconv.FormatInt(at.UnixMilli(), 10)
	case "t":
		return fmt.Sprintf("%d:%02d %s", hour12(at), at.Minute(), luxonToken(at, "a"))
	case "tt":
		return fmt.Sprintf("%d:%02d:%02d %s", hour12(at), at.Minute(), at.Second(), luxonToken(at, "a"))
	case "T":
		return fmt.Sprintf("%02d:%02d", at.Hour(), at.Minute())
	case "TT":
		return fmt.Sprintf("%02d:%02d:%02d", at.Hour(), at.Minute(), at.Second())
	default:
		return token
	}
}

func hour12(at time.Time) int {
	hour := at.Hour() % 12
	if hour == 0 {
		return 12
	}
	return hour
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
		return typed, nil
	case time.Time:
		return dateValue{at: typed}, nil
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
