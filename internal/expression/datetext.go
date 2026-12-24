package expression

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// isoDatePattern is a calendar date (2026-12-23, 20261223, 2026-12, 2026), a
// week date (2026-W52-3) or an ordinal one (2026-357), which are the three ways
// ISO 8601 and Luxon write a day.
var isoDatePattern = regexp.MustCompile(`^(?:(\d{4})(?:-?(\d\d)(?:-?(\d\d))?)?|(\d{4})-?W(\d\d)(?:-?(\d))?|(\d{4})-?(\d{3}))$`)

// isoTimePattern is a time of day with an optional offset.
var isoTimePattern = regexp.MustCompile(`^(\d\d)(?::?(\d\d)(?::?(\d\d)(?:[.,](\d{1,30}))?)?)?(Z|z|[+-]\d\d(?::?\d\d)?)?$`)

// maxISOLength is more than the longest date the patterns above match.
const maxISOLength = 100

// isoDate reads an ISO 8601 date or date and time.
//
// A text that says nothing about its offset is a time on the wall of the
// workflow's zone, which is what zone is: 09:30 in a workflow in Jakarta is
// 02:30 UTC. Text with an offset keeps it, and ownOffset reports that.
func isoDate(text string, zone *time.Location) (at time.Time, ownOffset bool, err error) {
	unreadable := fmt.Errorf("%q is not a date", brief(text))
	text = strings.TrimSpace(text)
	if len(text) > maxISOLength {
		return time.Time{}, false, unreadable
	}
	day, clock, timed := strings.Cut(text, "T")
	year, month, dayOfMonth, ok := isoDay(day)
	if !ok {
		return time.Time{}, false, unreadable
	}
	if !timed {
		return dateOnWall(year, month, dayOfMonth, 0, 0, 0, 0, zone), false, nil
	}
	// 9:30 is 09:30 written by hand, which ISO 8601 does not allow.
	if len(clock) > 1 && clock[1] == ':' {
		clock = "0" + clock
	}
	parts := isoTimePattern.FindStringSubmatch(clock)
	if parts == nil {
		return time.Time{}, false, unreadable
	}
	hour, minute, second := wholeNumber(parts[1]), wholeNumber(parts[2]), wholeNumber(parts[3])
	nanosecond := wholeNumber((parts[4] + "000000000")[:9])
	if !isTimeOfDay(hour, minute, second, nanosecond) {
		return time.Time{}, false, unreadable
	}
	if parts[5] == "" {
		return dateOnWall(year, month, dayOfMonth, hour, minute, second, nanosecond, zone), false, nil
	}
	own, ok := offsetZone(parts[5])
	if !ok {
		return time.Time{}, false, unreadable
	}
	return time.Date(year, month, dayOfMonth, hour, minute, second, nanosecond, own), true, nil
}

// isTimeOfDay allows 24:00, the midnight a day ends on, and nothing after it.
func isTimeOfDay(hour, minute, second, nanosecond int) bool {
	return hour < 24 && minute < 60 && second < 60 || hour == 24 && minute+second+nanosecond == 0
}

func isoDay(text string) (year int, month time.Month, day int, ok bool) {
	parts := isoDatePattern.FindStringSubmatch(text)
	switch {
	case parts == nil:
		return 0, 0, 0, false
	case parts[1] != "":
		year, month, day = wholeNumber(parts[1]), 1, 1
		if parts[2] != "" {
			month = time.Month(wholeNumber(parts[2]))
		}
		if parts[3] != "" {
			day = wholeNumber(parts[3])
		}
		// 2026-02-30 is not the second of March.
		read := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
		return year, month, day, read.Month() == month && read.Day() == day
	case parts[4] != "":
		week, weekday := wholeNumber(parts[5]), 1
		if parts[6] != "" {
			weekday = wholeNumber(parts[6])
		}
		// The week that holds 4 January is the first one, and weeks start on
		// Monday.
		fourth := time.Date(wholeNumber(parts[4]), 1, 4, 0, 0, 0, 0, time.UTC)
		monday := fourth.AddDate(0, 0, -(int(fourth.Weekday())+6)%7)
		read := monday.AddDate(0, 0, 7*(week-1)+weekday-1)
		weekYear, readWeek := read.ISOWeek()
		return read.Year(), read.Month(), read.Day(), weekday >= 1 && weekday <= 7 && weekYear == wholeNumber(parts[4]) && readWeek == week
	default:
		read := time.Date(wholeNumber(parts[7]), 1, wholeNumber(parts[8]), 0, 0, 0, 0, time.UTC)
		return read.Year(), read.Month(), read.Day(), read.Year() == wholeNumber(parts[7]) && parts[8] != "000"
	}
}

// dateOnWall is the moment a clock in zone shows this time.
//
// A clock that is put forward skips an hour. A time inside that hour moves on
// by it, so 02:30 becomes 03:30: Go alone would answer 01:30.
func dateOnWall(year int, month time.Month, day, hour, minute, second, nanosecond int, zone *time.Location) time.Time {
	at := time.Date(year, month, day, hour, minute, second, nanosecond, zone)
	if hour == 24 || at.Hour() == hour && at.Minute() == minute {
		return at
	}
	_, before := at.Add(-24 * time.Hour).Zone()
	return time.Date(year, month, day, hour, minute, second, nanosecond, time.UTC).Add(-time.Duration(before) * time.Second).In(zone)
}

// offsetZone is the zone an offset names: Z, +7, +07, +0700 or +07:00. There is
// no offset of a day or more, and a date with one could not be written as JSON.
func offsetZone(text string) (*time.Location, bool) {
	if strings.EqualFold(text, "z") {
		return time.UTC, true
	}
	digits := strings.ReplaceAll(text[1:], ":", "")
	hours, minutes := digits, 0
	if len(digits) > 2 {
		hours, minutes = digits[:len(digits)-2], wholeNumber(digits[len(digits)-2:])
	}
	if wholeNumber(hours) > 23 || minutes > 59 {
		return nil, false
	}
	seconds := (wholeNumber(hours)*60 + minutes) * 60
	if text[0] == '-' {
		seconds = -seconds
	}
	return fixedZone(seconds), true
}

func fixedZone(seconds int) *time.Location {
	if seconds == 0 {
		return time.UTC
	}
	return time.FixedZone("UTC"+offsetText(seconds, offsetNarrow), seconds)
}

func wholeNumber(digits string) int {
	number, _ := strconv.Atoi(digits)
	return number
}

type offsetStyle int

const (
	offsetNarrow offsetStyle = iota // +7, +5:30
	offsetShort                     // +07:00
	offsetTechie                    // +0700
)

// offsetText writes an offset the three ways Luxon does.
func offsetText(seconds int, style offsetStyle) string {
	sign := "+"
	if seconds < 0 {
		sign, seconds = "-", -seconds
	}
	hours, minutes := seconds/3600, seconds%3600/60
	switch {
	case style == offsetShort:
		return fmt.Sprintf("%s%02d:%02d", sign, hours, minutes)
	case style == offsetTechie:
		return fmt.Sprintf("%s%02d%02d", sign, hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%s%d:%d", sign, hours, minutes)
	default:
		return fmt.Sprintf("%s%d", sign, hours)
	}
}

// dateOptions is the options object a DateTime constructor may end with.
type dateOptions struct {
	zone *time.Location
	// keepOffset is Luxon's setZone: a text with an offset stays in it.
	keepOffset bool
}

// dateOptionsAt reads `{zone: 'Asia/Tokyo', setZone: true}` at index, or the
// workflow's zone when there is none.
func dateOptionsAt(e *evaluator, args []any, index int) (dateOptions, error) {
	if len(args) <= index {
		return dateOptions{zone: e.ctx.location()}, nil
	}
	options, _ := args[index].(map[string]any)
	zone, err := zoneNamed(e, options["zone"])
	return dateOptions{zone: zone, keepOffset: truthy(options["setZone"])}, err
}

// zoneOffsetPattern is an offset where a zone is asked for: UTC+7, utc-03:30.
var zoneOffsetPattern = regexp.MustCompile(`(?i)^utc([+-]\d{1,2}(?::\d\d)?)$`)

// zoneNamed is what Luxon takes for a zone: a name, an offset (UTC+7) or the
// minutes of one. Nothing at all is the workflow's zone, and so is Luxon's
// "local", the server's, which says nothing about whose clock is meant.
func zoneNamed(e *evaluator, value any) (*time.Location, error) {
	if isNullish(value) {
		return e.ctx.location(), nil
	}
	if minutes, ok := value.(float64); ok && math.Abs(minutes) < 24*60 {
		return fixedZone(int(minutes) * 60), nil
	}
	name, err := e.text(value)
	if err != nil {
		return nil, err
	}
	unknown := fmt.Errorf("%q is not a known IANA zone", brief(name))
	if len(name) > 100 {
		return nil, unknown
	}
	switch strings.ToLower(name) {
	case "utc", "gmt":
		return time.UTC, nil
	case "local", "system", "default":
		return e.ctx.location(), nil
	}
	if offset := zoneOffsetPattern.FindStringSubmatch(name); offset != nil {
		if zone, ok := offsetZone(offset[1]); ok {
			return zone, nil
		}
	}
	if zone := zones.get(name); zone != nil && name != "" {
		return zone, nil
	}
	return nil, unknown
}

// zones remembers the time zones the expressions read. `$now` asks for the
// workflow's each time, and to load one is to read a file.
var zones = zoneCache{found: map[string]*time.Location{}}

type zoneCache struct {
	mu    sync.RWMutex
	found map[string]*time.Location
}

// get is the zone of a name, or nil when there is none.
func (cache *zoneCache) get(name string) *time.Location {
	cache.mu.RLock()
	zone, known := cache.found[name]
	cache.mu.RUnlock()
	if known {
		return zone
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		zone = nil
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	// There are some six hundred zones. More names than that are no zones.
	if len(cache.found) >= 1000 {
		clear(cache.found)
	}
	cache.found[name] = zone
	return zone
}

// date is a moment on the clock these options ask for. ownOffset says that the
// moment came from a text with an offset, which only setZone keeps.
func (options dateOptions) date(at time.Time, ownOffset bool) dateValue {
	if ownOffset && options.keepOffset {
		return dateValue{at: at}
	}
	return dateOnClock(at, options.zone)
}

// dateOnClock moves a date to zone's clock. The last evening of the year 9999
// in UTC, which stands for "never" in many an API, is already the year 10000
// further east, and a date there can't be written as JSON: it stays as it is.
func dateOnClock(at time.Time, zone *time.Location) dateValue {
	if moved := at.In(zone); moved.Year() >= 0 && moved.Year() <= 9999 {
		return dateValue{at: moved}
	}
	return dateValue{at: at.UTC()}
}

// fromFormat reads a date written in a pattern of Luxon's tokens.
func fromFormat(e *evaluator, text, pattern string, options dateOptions) (dateValue, error) {
	// The pattern is compiled for every date.
	if err := e.charge(20 + 3*min(len(pattern), maxReadPattern)); err != nil {
		return dateValue{}, err
	}
	at, ownOffset, err := readDate(text, pattern, e.ctx.clock().In(options.zone))
	if err != nil {
		return dateValue{}, fmt.Errorf("DateTime.fromFormat(%q, %q): %w", brief(text), brief(pattern), err)
	}
	return options.date(at, ownOffset), nil
}

// excelEpoch is the day a spreadsheet counts from, as it stands for every date
// after February 1900.
var excelEpoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

// dateInFormat is toDateTime() told what it is given.
func dateInFormat(e *evaluator, receiver any, format string) (dateValue, error) {
	unit := map[string]float64{"us": 1, "ms": 1e3, "s": 1e6, "excel": 24 * 3600 * 1e6}[format]
	if unit == 0 {
		text, ok := receiver.(string)
		if !ok {
			return dateValue{}, fmt.Errorf("toDateTime(%q) on a number needs 'ms', 's', 'us' or 'excel'", brief(format))
		}
		return fromFormat(e, text, format, dateOptions{zone: e.ctx.location()})
	}
	amount, ok := toNumber(receiver)
	if text, isText := receiver.(string); isText && strings.TrimSpace(text) == "" {
		// JavaScript's Number('') is 0, which would be 1970.
		ok = false
	}
	if !ok || math.IsNaN(amount) || math.Abs(amount*unit) > 1e18 {
		return dateValue{}, fmt.Errorf("toDateTime(%q) needs a number", format)
	}
	epoch := time.Unix(0, 0)
	if format == "excel" {
		epoch = excelEpoch
	}
	return dateOnClock(time.UnixMicro(epoch.UnixMicro()+int64(math.Round(amount*unit))), e.ctx.location()), nil
}
