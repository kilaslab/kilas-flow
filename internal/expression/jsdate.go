package expression

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

// jsDate is JavaScript's own Date, which `new Date()` makes. It is another thing
// than the dates of Luxon that `$now` and DateTime give (see luxon.go): it has
// other methods, a set of them change it, and beside a `+` it is a text.
//
// Its hours and days are read in the workflow's time zone. JavaScript reads them
// in the zone of the process, which for n8n is the one its owner set for both.
type jsDate struct {
	// time is milliseconds since 1970, or NaN for a date that is none.
	time float64
	zone *time.Location
}

// maxDateTime is the last moment a Date holds.
const maxDateTime = 8.64e15

func dateTimeOf(milliseconds float64) float64 {
	if !(math.Abs(milliseconds) <= maxDateTime) {
		return math.NaN()
	}
	// Adding zero turns a negative zero into one.
	return math.Trunc(milliseconds) + 0
}

func (date *jsDate) valid() bool { return !math.IsNaN(date.time) }

func (date *jsDate) utc() time.Time { return time.UnixMilli(int64(date.time)).UTC() }

func (date *jsDate) local() time.Time { return time.UnixMilli(int64(date.time)).In(date.zone) }

// iso is toISOString().
func (date *jsDate) iso() (string, error) {
	if !date.valid() {
		return "", fmt.Errorf("toISOString() was given an invalid date")
	}
	at := date.utc()
	if at.Year() < 0 || at.Year() > 9999 {
		return fmt.Sprintf("%+07d", at.Year()) + at.Format("-01-02T15:04:05.000Z"), nil
	}
	return at.Format("2006-01-02T15:04:05.000Z"), nil
}

// json is the date as JSON has it: its ISO text, and null for one that is none.
func (date *jsDate) json() any {
	if text, err := date.iso(); err == nil {
		return text
	}
	return nil
}

// JSDate is a `new Date()` that a step was handed as it is (Context.KeepJSDate): the
// moment on the workflow's clock, and the text in UTC that it has everywhere else.
type JSDate struct {
	At   time.Time
	Text string
}

// writable refuses to write the date into a text where JavaScript names the time
// zone in full, which nothing here knows but for UTC.
func (date *jsDate) writable() error {
	if !date.valid() {
		return nil
	}
	at := date.local()
	if name, offset := at.Zone(); offset != 0 || name != "UTC" || at.Year() < 0 || at.Year() > 9999 {
		return fmt.Errorf("expression cannot write a Date into a text with the name of its time zone; say how it is written: .toISOString(), .toLocaleDateString() or .toDateTime().toFormat('yyyy-MM-dd')")
	}
	return nil
}

func (date *jsDate) String() string {
	if !date.valid() {
		return "Invalid Date"
	}
	return date.local().Format("Mon Jan 02 2006 15:04:05") + " GMT+0000 (Coordinated Universal Time)"
}

// newDate is `new Date(…)`.
func (e *evaluator) newDate(args []any) (any, error) {
	if err := e.charge(dateSteps); err != nil {
		return nil, err
	}
	if err := e.hold(collectionSize); err != nil {
		return nil, err
	}
	made := &jsDate{zone: e.ctx.location()}
	switch len(args) {
	case 0:
		made.time = float64(e.ctx.clock().UnixMilli())
	case 1:
		at, err := e.dateFrom(args[0])
		if err != nil {
			return nil, err
		}
		made.time = at
	default:
		parts, err := e.dateParts(args)
		if err != nil {
			return nil, err
		}
		made.time = parts.in(made.zone)
	}
	return made, nil
}

// dateFrom is the time of a Date made of one value.
func (e *evaluator) dateFrom(value any) (float64, error) {
	switch typed := value.(type) {
	case string:
		if err := e.scanNumbers(typed); err != nil {
			return 0, err
		}
		return parseJSDate(typed, e.ctx.location())
	case nil, undefinedValue, bool, float64, int, int64, dateValue, time.Time, *jsDate:
		number, _ := toNumber(value)
		return dateTimeOf(number), nil
	}
	return 0, fmt.Errorf("new Date() needs a text, a number or a date, not %s", brief(value))
}

// wallTime is a time as a clock and a calendar show it, before it is known where.
// Every part may be larger than there is room for: day 0 is the last of the month
// before.
type wallTime struct{ year, month, day, hour, minute, second, millisecond float64 }

func wallTimeOf(at time.Time) wallTime {
	return wallTime{
		year: float64(at.Year()), month: float64(at.Month() - 1), day: float64(at.Day()),
		hour: float64(at.Hour()), minute: float64(at.Minute()), second: float64(at.Second()), millisecond: float64(at.Nanosecond() / 1e6),
	}
}

func (parts *wallTime) all() []*float64 {
	return []*float64{&parts.year, &parts.month, &parts.day, &parts.hour, &parts.minute, &parts.second, &parts.millisecond}
}

// utc is the time in UTC, or NaN.
func (parts wallTime) utc() float64 {
	for _, part := range parts.all() {
		if math.IsNaN(*part) || math.Abs(*part) > 1e16 {
			return math.NaN()
		}
		*part = math.Trunc(*part)
	}
	year := parts.year + math.Floor(parts.month/12)
	if math.Abs(year) > 400_000 {
		return math.NaN()
	}
	month := parts.month - 12*math.Floor(parts.month/12)
	days := float64(time.Date(int(year), time.Month(int(month)+1), 1, 0, 0, 0, 0, time.UTC).Unix())/86400 + parts.day - 1
	return days*864e5 + parts.hour*36e5 + parts.minute*6e4 + parts.second*1000 + parts.millisecond
}

// in is the moment a clock in a zone shows the time.
func (parts wallTime) in(zone *time.Location) float64 {
	utc := parts.utc()
	if !(math.Abs(utc) <= maxDateTime+864e5) {
		return math.NaN()
	}
	at := time.UnixMilli(int64(utc)).UTC()
	return dateTimeOf(float64(clockShows(at, zone).UnixMilli()))
}

// clockShows is the moment a clock in a zone shows the time that at has in UTC.
// In an hour the clock runs through twice it is the first of the two, and in one
// it skips the time goes on by what was skipped.
func clockShows(at time.Time, zone *time.Location) time.Time {
	const near = 36 * time.Hour // Past any change, and before the next one.
	_, before := at.Add(-near).In(zone).Zone()
	_, after := at.Add(near).In(zone).Zone()
	first, second := at.Add(-time.Duration(before)*time.Second), at.Add(-time.Duration(after)*time.Second)
	if _, offset := second.In(zone).Zone(); before != after && offset == after {
		if _, offset := first.In(zone).Zone(); offset != before {
			return second
		}
	}
	return first
}

// dateParts reads a year, a month and what may follow them.
func (e *evaluator) dateParts(args []any) (wallTime, error) {
	parts := wallTime{day: 1}
	for index, part := range parts.all() {
		if index == len(args) {
			break
		}
		number, err := e.number(args[index])
		if err != nil {
			return parts, err
		}
		*part = number
	}
	if year := math.Trunc(parts.year); year >= 0 && year <= 99 {
		parts.year = 1900 + year
	}
	return parts, nil
}

const (
	clockPattern = `(\d{1,2}):(\d\d)(?::(\d\d)(?:\.(\d+))?)?(?: ([AaPp][Mm]))?`
	zonePattern  = `(?: ?(Z|UTC|GMT|EST|EDT|CST|CDT|MST|MDT|PST|PDT|(?:GMT|UTC)?[+-]\d\d:?\d\d)(?: \([^()]*\))?)?`
	dayPattern   = `(?:(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun)[a-z]{0,6},? )?`
	monthPattern = `(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)(?:uary|ruary|ch|il|e|y|ust|t|tember|ober|ember)?`
	afterDay     = `(?:,? ` + clockPattern + zonePattern + `)?$`
)

var (
	// isoJSDate is what JavaScript itself says of a date as text. A day alone is in
	// UTC, and a day with a time in the local zone.
	isoJSDate = regexp.MustCompile(`^(\d{4})(?:-(\d\d)(?:-(\d\d)(?:[Tt](\d\d):(\d\d)(?::(\d\d)(?:\.(\d+))?)?([Zz]|[+-]\d\d:?\d\d)?)?)?)?$`)
	// The others are what every browser reads besides, always in the local zone.
	yearFirstDate  = regexp.MustCompile(`^(\d{4})[-/](\d{1,2})[-/](\d{1,2})` + afterDay)
	monthFirstDate = regexp.MustCompile(`^(\d{1,2})/(\d{1,2})/(\d{4})` + afterDay)
	dayNameDate    = regexp.MustCompile(`^` + dayPattern + `(\d{1,2}) ` + monthPattern + ` (\d{4})` + afterDay)
	monthNameDate  = regexp.MustCompile(`^` + dayPattern + monthPattern + ` (\d{1,2}),? (\d{4})` + afterDay)
)

// maxJSDateLength is more than any date somebody writes.
const maxJSDateLength = 100

// parseJSDate reads a text as Date.parse does. What it does not know it refuses:
// JavaScript reads some of those too, each in its own way.
func parseJSDate(text string, zone *time.Location) (float64, error) {
	unreadable := fmt.Errorf("new Date() cannot read %q; read it with DateTime.fromFormat(text, 'dd.MM.yyyy')", brief(text))
	if len(text) > maxJSDateLength {
		return 0, unreadable
	}
	number := func(digits string) float64 { return float64(wholeNumber(digits)) }
	if parts := isoJSDate.FindStringSubmatch(text); parts != nil {
		wall := wallTime{
			year: number(parts[1]), month: max(number(parts[2]), 1) - 1, day: max(number(parts[3]), 1),
			hour: number(parts[4]), minute: number(parts[5]), second: number(parts[6]), millisecond: number((parts[7] + "000")[:3]),
		}
		midnight := wall.hour == 24 && wall.minute+wall.second+wall.millisecond == 0
		if parts[2] == "00" || parts[3] == "00" || wall.month > 11 || wall.day > 31 || wall.hour > 23 && !midnight || wall.minute > 59 || wall.second > 59 {
			return 0, unreadable
		}
		switch {
		case parts[4] == "" || strings.EqualFold(parts[8], "z"):
			return dateTimeOf(wall.utc()), nil
		case parts[8] == "":
			return wall.in(zone), nil
		}
		seconds, ok := dateOffset(parts[8])
		if !ok {
			return 0, unreadable
		}
		return dateTimeOf(wall.utc() - 1000*seconds), nil
	}
	var wall wallTime
	var clock []string
	month := func(name string) float64 {
		return float64(strings.Index("JanFebMarAprMayJunJulAugSepOctNovDec", name) / 3)
	}
	if parts := yearFirstDate.FindStringSubmatch(text); parts != nil {
		wall, clock = wallTime{year: number(parts[1]), month: number(parts[2]) - 1, day: number(parts[3])}, parts[4:]
	} else if parts := monthFirstDate.FindStringSubmatch(text); parts != nil {
		wall, clock = wallTime{year: number(parts[3]), month: number(parts[1]) - 1, day: number(parts[2])}, parts[4:]
	} else if parts := dayNameDate.FindStringSubmatch(text); parts != nil {
		wall, clock = wallTime{year: number(parts[3]), month: month(parts[2]), day: number(parts[1])}, parts[4:]
	} else if parts := monthNameDate.FindStringSubmatch(text); parts != nil {
		wall, clock = wallTime{year: number(parts[3]), month: month(parts[1]), day: number(parts[2])}, parts[4:]
	} else {
		return 0, unreadable
	}
	wall.hour, wall.minute, wall.second, wall.millisecond = number(clock[0]), number(clock[1]), number(clock[2]), number((clock[3] + "000")[:3])
	if wall.year < 100 || wall.month < 0 || wall.month > 11 || wall.day < 1 || wall.day > 31 || wall.hour > 23 || wall.minute > 59 || wall.second > 59 {
		return 0, unreadable
	}
	if half := strings.ToUpper(clock[4]); half != "" {
		if wall.hour < 1 || wall.hour > 12 {
			return 0, unreadable
		}
		if wall.hour = math.Mod(wall.hour, 12); half == "PM" {
			wall.hour += 12
		}
	}
	if clock[5] == "" {
		return wall.in(zone), nil
	}
	seconds, ok := dateOffset(clock[5])
	if !ok {
		return 0, unreadable
	}
	return dateTimeOf(wall.utc() - 1000*seconds), nil
}

// dateOffset is how many seconds a zone is ahead of UTC.
func dateOffset(name string) (seconds float64, ok bool) {
	switch name {
	case "Z", "UTC", "GMT":
		return 0, true
	}
	if hours, known := map[string]float64{"EDT": -4, "EST": -5, "CDT": -5, "CST": -6, "MDT": -6, "MST": -7, "PDT": -7, "PST": -8}[name]; known {
		return hours * 3600, true
	}
	zone, ok := offsetZone(strings.TrimPrefix(strings.TrimPrefix(name, "GMT"), "UTC"))
	if !ok {
		return 0, false
	}
	_, offset := time.Unix(0, 0).In(zone).Zone()
	return float64(offset), true
}

func needJSDate(receiver any, name string) (*jsDate, error) {
	date, ok := receiver.(*jsDate)
	if !ok {
		return nil, fmt.Errorf("%s() needs a Date, as new Date() makes one", name)
	}
	return date, nil
}

// dateGetters are the parts of a Date that get… and getUTC… read.
var dateGetters = map[string]func(at time.Time) int{
	"FullYear": time.Time.Year,
	"Month":    func(at time.Time) int { return int(at.Month()) - 1 },
	"Date":     time.Time.Day,
	"Day":      func(at time.Time) int { return int(at.Weekday()) },
	"Hours":    time.Time.Hour, "Minutes": time.Time.Minute, "Seconds": time.Time.Second,
	"Milliseconds": func(at time.Time) int { return at.Nanosecond() / 1e6 },
}

// datePlaces are the parts that set… and setUTC… write: the first of them, by its
// place in a wallTime, and how many may be given.
var datePlaces = map[string]struct{ first, most int }{
	"FullYear": {0, 3}, "Month": {1, 2}, "Date": {2, 1}, "Hours": {3, 4}, "Minutes": {4, 3}, "Seconds": {5, 2}, "Milliseconds": {6, 1},
}

// dateSetters are the methods that change a Date. A call of one is a statement.
var dateSetters = map[string]bool{"setTime": true}

func registerJSDates() {
	getter := func(name string, get func(date *jsDate) (any, error)) {
		register(name, fixed(0), func(receiver any, _ []any) (any, error) {
			date, err := needJSDate(receiver, name)
			if err != nil {
				return nil, err
			}
			return get(date)
		})
	}
	getter("getTime", func(date *jsDate) (any, error) { return date.time, nil })
	getter("getTimezoneOffset", func(date *jsDate) (any, error) {
		if !date.valid() {
			return math.NaN(), nil
		}
		_, seconds := date.local().Zone()
		return -float64(seconds/60) + 0, nil
	})
	for part, get := range dateGetters {
		getter("get"+part, func(date *jsDate) (any, error) {
			if !date.valid() {
				return math.NaN(), nil
			}
			return float64(get(date.local())), nil
		})
		getter("getUTC"+part, func(date *jsDate) (any, error) {
			if !date.valid() {
				return math.NaN(), nil
			}
			return float64(get(date.utc())), nil
		})
	}
	for name, layout := range map[string]string{"toDateString": "Mon Jan 02 2006", "toUTCString": "Mon, 02 Jan 2006 15:04:05 GMT"} {
		getter(name, func(date *jsDate) (any, error) {
			if !date.valid() {
				return "Invalid Date", nil
			}
			at := date.local()
			if name == "toUTCString" {
				at = date.utc()
			}
			if at.Year() < 0 || at.Year() > 9999 {
				return nil, fmt.Errorf("a Date is written as text only in the years 0 to 9999")
			}
			return at.Format(layout), nil
		})
	}
	setter := func(name string, bounds arity, set func(date *jsDate, given []float64) float64) {
		dateSetters[name] = true
		registerE(name, bounds, func(e *evaluator, receiver any, args []any) (any, error) {
			date, err := needJSDate(receiver, name)
			if err != nil {
				return nil, err
			}
			// A spread may hand over more than it reads.
			given := make([]float64, min(len(args), bounds.max))
			for index := range given {
				if given[index], err = e.number(args[index]); err != nil {
					return nil, err
				}
			}
			date.time = set(date, given)
			return date.time, nil
		})
	}
	setter("setTime", fixed(1), func(_ *jsDate, given []float64) float64 { return dateTimeOf(given[0]) })
	for part, place := range datePlaces {
		change := func(date *jsDate, given []float64, zone *time.Location) float64 {
			at, read := date.time, zone
			if !date.valid() {
				if part != "FullYear" {
					return math.NaN()
				}
				// The start of 1970, on whatever clock.
				at, read = 0, time.UTC
			}
			wall := wallTimeOf(time.UnixMilli(int64(at)).In(read))
			for index, value := range given {
				*wall.all()[place.first+index] = value
			}
			return wall.in(zone)
		}
		bounds := arity{min: 1, max: place.most}
		setter("set"+part, bounds, func(date *jsDate, given []float64) float64 { return change(date, given, date.zone) })
		setter("setUTC"+part, bounds, func(date *jsDate, given []float64) float64 { return change(date, given, time.UTC) })
	}
	globals["Date"] = namespaceValue{name: "Date"}
	namespaceFuncs["Date"] = map[string]builtinFunc{
		"now": {bounds: fixed(0), call: func(e *evaluator, _ []any) (any, error) {
			return float64(e.ctx.clock().UnixMilli()), nil
		}},
		"parse": {bounds: fixed(1), call: func(e *evaluator, args []any) (any, error) {
			if err := e.charge(dateSteps); err != nil {
				return nil, err
			}
			text, isText := storedText(args[0]).(string)
			if !isText {
				return nil, fmt.Errorf("Date.parse() needs a text")
			}
			return parseJSDate(text, e.ctx.location())
		}},
		"UTC": {bounds: arity{min: 1, max: 7}, call: func(e *evaluator, args []any) (any, error) {
			parts, err := e.dateParts(args)
			if err != nil {
				return nil, err
			}
			return dateTimeOf(parts.utc()), nil
		}},
	}
}
