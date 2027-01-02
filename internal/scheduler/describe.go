package scheduler

import (
	"fmt"
	"math/bits"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// MaxUpcoming bounds how many fire times one preview computes.
const MaxUpcoming = 10

// Upcoming returns the next `count` fire times of an expression strictly after
// `after`, in UTC.
//
// It walks Next, the function the scheduler advances a stored schedule with,
// so a preview shows the times the schedule will be claimed at — the repeated
// hour of a clock change included — rather than a second reading of the
// expression that could disagree with it.
func Upcoming(expression string, after time.Time, count int) ([]time.Time, error) {
	if count < 1 {
		count = 1
	}
	if count > MaxUpcoming {
		count = MaxUpcoming
	}
	times := make([]time.Time, 0, count)
	for len(times) < count {
		next, err := Next(expression, after)
		if err != nil {
			// An expression that came due at least once and then stops is
			// still a real schedule: report what it has.
			if len(times) > 0 {
				break
			}
			return nil, err
		}
		times = append(times, next)
		after = next
	}
	return times, nil
}

// Zone is the IANA zone an expression is read in: the one its TZ= or CRON_TZ=
// prefix names, and UTC without one.
func Zone(expression string) string {
	return zoneOf(expression).String()
}

// Describe reads a cron expression back in plain words, in English ("en") or
// Indonesian ("id"); any other locale reads as English.
//
// The words are written from the schedule the parser built, not from the text
// of the expression: `1-5`, `MON-FRI` and `1,2,3,4,5` are one set of weekdays
// to the parser and read as one sentence here. An expression the parser
// refuses is an error, and the sentence carries no zone: Zone names it.
func Describe(expression, locale string) (string, error) {
	return DescribeEvery(expression, 1, "", locale)
}

// DescribeEvery is Describe for a schedule that leaves out some of what its
// expression matches: it runs every `every` of `unit` ("weeks", "days", "months",
// "hours" or "minutes"), counted from its last run. `*/2` in the day field says
// every 2 days there, and not the 1st, the 3rd and the 5th.
func DescribeEvery(expression string, every int, unit, locale string) (string, error) {
	parsed, err := parser.Parse(expression)
	if err != nil {
		return "", fmt.Errorf("invalid cron expression: %w", err)
	}
	spec, ok := parsed.(*cron.SpecSchedule)
	if !ok {
		return "", nil
	}
	words := english
	if locale == "id" {
		words = indonesian
	}

	seconds := values(spec.Second, 0, 59)
	minutes := values(spec.Minute, 0, 59)
	hours := values(spec.Hour, 0, 23)
	everyMinute := len(minutes) == 60 && len(hours) == 24

	var sentence string
	frequency := false
	switch secondStep := stepOf(seconds, 0, 59); {
	case everyMinute && len(seconds) == 60:
		sentence, frequency = words.everySecond, true
	case everyMinute && secondStep > 1:
		sentence, frequency = fmt.Sprintf(words.everySeconds, secondStep), true
	default:
		sentence, frequency = words.clock(minutes, hours)
		if len(seconds) != 1 || seconds[0] != 0 {
			sentence += fmt.Sprintf(words.atSeconds, words.list(numbers(seconds, "%d")))
		}
	}

	// A day the parser was given as `*` restricts nothing. When both day
	// fields are restricted, the schedule fires on a day matching either one,
	// which is what "or" says.
	monthDays := values(spec.Dom, 1, 31)
	weekDays := values(spec.Dow, 0, 6)
	counted := every > 1
	anyMonthDay := spec.Dom&starBit != 0 || (counted && unit == "days")
	anyWeekDay := spec.Dow&starBit != 0
	var days []string
	if !anyMonthDay {
		format := words.monthDays
		if counted && unit == "months" {
			format = words.monthDay
		}
		days = append(days, fmt.Sprintf(format, words.list(numbers(monthDays, "%d"))))
	}
	if !anyWeekDay {
		days = append(days, words.list(names(weekDays, words.weekdays)))
	}
	switch {
	case len(days) > 0:
		sentence += ", " + strings.Join(days, words.or)
	case counted && unit == "days":
		sentence += ", " + fmt.Sprintf(words.everyDays, every)
	case !frequency:
		sentence += ", " + words.everyDay
	}

	if counted && unit == "months" {
		sentence += ", " + fmt.Sprintf(words.everyMonths, every)
	} else if months := values(spec.Month, 1, 12); len(months) < 12 {
		sentence += ", " + fmt.Sprintf(words.inMonths, words.list(names(offset(months, -1), words.months)))
	}
	if counted && unit == "weeks" {
		sentence += ", " + fmt.Sprintf(words.everyWeeks, every)
	}
	return sentence, nil
}

// starBit is the bit robfig/cron sets on a field written as `*` or `?`. It is
// the parser's own record that the field restricts nothing, and what its day
// matching reads to decide between "both" and "either".
const starBit = 1 << 63

// vocabulary is the words of one language. Every format takes what its name
// says and nothing else, so a translation changes words, not logic.
type vocabulary struct {
	everySecond, everySeconds string
	everyMinute, everyMinutes string
	everyHourAt, everyHoursAt string
	at                        string
	hourlyBetween             string
	minutesPastEveryHour      string
	duringHours               string
	minutesPastHours          string
	atSeconds                 string
	everyDay, everyDays       string
	everyWeeks, everyMonths   string
	monthDays, monthDay       string
	inMonths                  string
	or, and, to               string
	clockTime                 string
	weekdays, months          []string
}

var english = vocabulary{
	everySecond: "Every second", everySeconds: "Every %d seconds",
	everyMinute: "Every minute", everyMinutes: "Every %d minutes",
	everyHourAt: "Every hour at :%02d", everyHoursAt: "Every %d hours at :%02d",
	at:                   "At %s",
	hourlyBetween:        "Every hour from %s to %s",
	minutesPastEveryHour: "At minutes %s past every hour",
	duringHours:          "%s during hours %s",
	minutesPastHours:     "At minutes %s past hours %s",
	atSeconds:            ", at seconds %s",
	everyDay:             "every day",
	everyDays:            "every %d days", everyWeeks: "every %d weeks", everyMonths: "every %d months",
	monthDays: "on day %s of the month", monthDay: "on day %s",
	inMonths: "in %s",
	or:       " or ", and: " and ", to: " to ",
	clockTime: "%02d:%02d",
	weekdays:  []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"},
	months: []string{"January", "February", "March", "April", "May", "June",
		"July", "August", "September", "October", "November", "December"},
}

var indonesian = vocabulary{
	everySecond: "Setiap detik", everySeconds: "Setiap %d detik",
	everyMinute: "Setiap menit", everyMinutes: "Setiap %d menit",
	everyHourAt: "Setiap jam pada menit %02d", everyHoursAt: "Setiap %d jam pada menit %02d",
	at:                   "Pukul %s",
	hourlyBetween:        "Setiap jam dari pukul %s sampai %s",
	minutesPastEveryHour: "Pada menit %s setiap jam",
	duringHours:          "%s selama jam %s",
	minutesPastHours:     "Pada menit %s di jam %s",
	atSeconds:            ", pada detik %s",
	everyDay:             "setiap hari",
	everyDays:            "setiap %d hari", everyWeeks: "setiap %d minggu", everyMonths: "setiap %d bulan",
	monthDays: "tanggal %s setiap bulan", monthDay: "tanggal %s",
	inMonths: "pada bulan %s",
	or:       " atau ", and: " dan ", to: " sampai ",
	clockTime: "%02d.%02d",
	weekdays:  []string{"Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"},
	months: []string{"Januari", "Februari", "Maret", "April", "Mei", "Juni",
		"Juli", "Agustus", "September", "Oktober", "November", "Desember"},
}

// clock words the minute and hour fields, and reports whether the result is a
// frequency ("Every 5 minutes") that needs no "every day" after it.
func (words vocabulary) clock(minutes, hours []int) (string, bool) {
	allHours := len(hours) == 24
	minuteStep := stepOf(minutes, 0, 59)
	hourList := words.list(numbers(hours, "%d"))
	if len(minutes) == 1 {
		minute := minutes[0]
		hourStep := stepOf(hours, 0, 23)
		switch {
		case allHours:
			return fmt.Sprintf(words.everyHourAt, minute), true
		case hourStep > 1:
			return fmt.Sprintf(words.everyHoursAt, hourStep, minute), true
		case len(hours) > 4 && contiguous(hours):
			first := fmt.Sprintf(words.clockTime, hours[0], minute)
			last := fmt.Sprintf(words.clockTime, hours[len(hours)-1], minute)
			return fmt.Sprintf(words.hourlyBetween, first, last), false
		case len(hours) <= 4:
			times := make([]string, 0, len(hours))
			for _, hour := range hours {
				times = append(times, fmt.Sprintf(words.clockTime, hour, minute))
			}
			return fmt.Sprintf(words.at, words.join(times)), false
		}
		return fmt.Sprintf(words.minutesPastHours, fmt.Sprint(minute), hourList), false
	}

	every := ""
	switch {
	case len(minutes) == 60:
		every = words.everyMinute
	case minuteStep > 1:
		every = fmt.Sprintf(words.everyMinutes, minuteStep)
	}
	minuteList := words.list(numbers(minutes, "%d"))
	switch {
	case every != "" && allHours:
		return every, true
	case every != "":
		return fmt.Sprintf(words.duringHours, every, hourList), false
	case allHours:
		return fmt.Sprintf(words.minutesPastEveryHour, minuteList), true
	}
	return fmt.Sprintf(words.minutesPastHours, minuteList, hourList), false
}

// list words a set of already-named values: a run of three or more
// neighbours becomes "first to last", and the parts are joined as a sentence
// joins them.
func (words vocabulary) list(items []named) string {
	parts := make([]string, 0, len(items))
	for start := 0; start < len(items); {
		end := start
		for end+1 < len(items) && items[end+1].value == items[end].value+1 {
			end++
		}
		if end-start >= 2 {
			parts = append(parts, items[start].name+words.to+items[end].name)
			start = end + 1
			continue
		}
		parts = append(parts, items[start].name)
		start++
	}
	return words.join(parts)
}

func (words vocabulary) join(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + words.and + parts[len(parts)-1]
}

// named is one value of a field beside the word a sentence uses for it.
type named struct {
	value int
	name  string
}

func numbers(set []int, format string) []named {
	items := make([]named, 0, len(set))
	for _, value := range set {
		items = append(items, named{value, fmt.Sprintf(format, value)})
	}
	return items
}

func names(set []int, words []string) []named {
	items := make([]named, 0, len(set))
	for _, value := range set {
		items = append(items, named{value, words[value]})
	}
	return items
}

func offset(set []int, by int) []int {
	moved := make([]int, len(set))
	for index, value := range set {
		moved[index] = value + by
	}
	return moved
}

// values lists the values a parsed field holds, in order. The parser folds a
// weekday written as 7 onto Sunday's 0 itself, so the range is the field's own.
func values(field uint64, low, high int) []int {
	set := make([]int, 0, bits.OnesCount64(field&^starBit))
	for value := low; value <= high; value++ {
		if field&(1<<uint(value)) != 0 {
			set = append(set, value)
		}
	}
	return set
}

// stepOf is n when the set is exactly what `*/n` produces over low..high, and
// 0 otherwise. A step that happens to start elsewhere (`5-55/10`) is a list.
func stepOf(set []int, low, high int) int {
	if len(set) < 2 || set[0] != low {
		return 0
	}
	step := set[1] - set[0]
	for index := 1; index < len(set); index++ {
		if set[index]-set[index-1] != step {
			return 0
		}
	}
	if set[len(set)-1]+step <= high {
		return 0
	}
	return step
}

func contiguous(set []int) bool {
	return len(set) > 0 && set[len(set)-1]-set[0] == len(set)-1
}
