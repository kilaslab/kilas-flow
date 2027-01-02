package expression

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// toLocaleString and its kind. English has written the forms below the same in
// every version of JavaScript. Every other language, and what else English can be
// asked for, is read from a table (see languages.go). What neither has is refused
// by name.

const (
	americanEnglish = "en-US"
	britishEnglish  = "en-GB"
)

// optionsOf is the object with options of a call, without those that are
// undefined, and an error for one that is not known.
func optionsOf(args []any, at int, known ...string) (map[string]any, error) {
	if len(args) <= at || IsUndefined(args[at]) {
		return nil, nil
	}
	given, ok := args[at].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the options of toLocaleString() are an object, such as { month: 'long' }")
	}
	options := map[string]any{}
	for name, value := range members(given) {
		if IsUndefined(value) {
			continue
		}
		if !slices.Contains(known, name) {
			return nil, fmt.Errorf("toLocaleString() does not know the option %q here", brief(name))
		}
		options[name] = value
	}
	return options, nil
}

// localNumber is a number as a language writes it: 1,234.5 in English.
func localNumber(value float64, args []any) (string, error) {
	in, err := languageOf(args)
	if err != nil {
		return "", err
	}
	options, err := optionsOf(args, 1, "minimumFractionDigits", "maximumFractionDigits", "style", "currency", "useGrouping")
	if err != nil {
		return "", err
	}
	sign, shift, least, most := "", 0, 0, 3
	form := in.numbers["decimal"]
	switch style := options["style"]; style {
	case nil, "decimal":
	case "percent":
		form, shift, most = in.numbers["percent"], 2, 0
	case "currency":
		name, _ := options["currency"].(string)
		if !currencyCode.MatchString(name) {
			return "", fmt.Errorf("toLocaleString() needs a currency such as 'USD', not %s", describeValue(options["currency"]))
		}
		name = strings.ToUpper(name)
		form, sign, least = in.numbers["currency"], in.currencySign(name), 2
		if digits, known := currencyDigits[name]; known {
			least = digits
		}
		most = least
	default:
		return "", fmt.Errorf("toLocaleString() does not know the style %s", describeValue(style))
	}
	digits := func(name string) (int, bool, error) {
		given, found := options[name]
		if !found {
			return 0, false, nil
		}
		count, ok := given.(float64)
		if !ok || count != math.Trunc(count) || count < 0 || count > 20 {
			return 0, false, fmt.Errorf("toLocaleString(): %s is a whole number from 0 to 20", name)
		}
		return int(count), true, nil
	}
	min, hasMin, err := digits("minimumFractionDigits")
	if err != nil {
		return "", err
	}
	max, hasMax, err := digits("maximumFractionDigits")
	switch {
	case err != nil:
		return "", err
	case hasMin && hasMax && min > max:
		return "", fmt.Errorf("toLocaleString(): maximumFractionDigits is below minimumFractionDigits")
	}
	if hasMin {
		least = min
		if !hasMax && most < min {
			most = min
		}
	}
	if hasMax {
		if most = max; !hasMin && least > max {
			least = max
		}
	}
	grouped, isBool := options["useGrouping"].(bool)
	if options["useGrouping"] != nil && !isBool {
		return "", fmt.Errorf("toLocaleString(): useGrouping is true or false")
	}
	grouped = grouped || !isBool
	template := form.positive
	if math.Signbit(value) && !math.IsNaN(value) {
		template, value = form.negative, -value
	}
	write := func(number string) (string, error) {
		return strings.NewReplacer("{n}", number, "{c}", sign, "{C}", strings.TrimFunc(sign, unicode.IsSpace), "{m}", in.minus).Replace(template), nil
	}
	switch {
	case math.IsNaN(value):
		return write("NaN")
	case math.IsInf(value, 0):
		return write("∞")
	}
	whole, fraction := decimalDigits(value, shift, most)
	for len(fraction) > least && strings.HasSuffix(fraction, "0") {
		fraction = fraction[:len(fraction)-1]
	}
	if grouped {
		whole = form.grouped(whole)
	}
	if fraction != "" {
		whole += form.point + fraction
	}
	return write(whole)
}

// currencyCode is the three letters a currency is asked for by.
var currencyCode = regexp.MustCompile(`^[A-Za-z]{3}$`)

// decimalDigits is a number, its point moved to the right by shift, with that many
// digits after the point. It rounds the digits the number is written with, half of
// one up: 1.005 is 1.01 here and 1.00 in toFixed, which rounds what the number
// really is.
func decimalDigits(value float64, shift, places int) (whole, fraction string) {
	mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(value, 'e', -1, 64), "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	point, _ := strconv.Atoi(exponent)
	point += 1 + shift
	if point < 0 {
		digits, point = strings.Repeat("0", -point)+digits, 0
	}
	if missing := point + places + 1 - len(digits); missing > 0 {
		digits += strings.Repeat("0", missing)
	}
	kept := []byte("0" + digits[:point+places])
	if digits[point+places] >= '5' {
		at := len(kept) - 1
		for ; kept[at] == '9'; at-- {
			kept[at] = '0'
		}
		kept[at]++
	}
	text := string(kept)
	whole = strings.TrimLeft(text[:point+1], "0")
	if whole == "" {
		whole = "0"
	}
	return whole, text[point+1:]
}

// The parts of a date that toLocaleString can be asked for.
var (
	dateOptionNames = []string{"weekday", "year", "month", "day"}
	timeOptionNames = []string{"hour", "minute", "second"}
)

// localDate is a date as a language writes it. want is what a call writes that asks
// for no part itself, "date", "time" or both, and always what it adds even then.
func (e *evaluator) localDate(at time.Time, args []any, want, always string) (string, error) {
	in, err := languageOf(args)
	if err != nil {
		return "", err
	}
	locale := in.name
	options, err := optionsOf(args, 1, append(append([]string{"timeZone", "hour12", "hourCycle", "dateStyle", "timeStyle"}, dateOptionNames...), timeOptionNames...)...)
	if err != nil {
		return "", err
	}
	if name, given := options["timeZone"]; given {
		zone, err := zoneNamed(e, name)
		if err != nil {
			return "", err
		}
		at = at.In(zone)
	}
	if cycle, given := options["hourCycle"]; given && options["hour12"] == nil {
		switch cycle {
		case "h12":
			options["hour12"] = true
		case "h23":
			options["hour12"] = false
		default:
			return "", fmt.Errorf("toLocaleString() does not know hourCycle: %s", describeValue(cycle))
		}
	}
	part := map[string]string{}
	asked := map[string]bool{}
	for kind, names := range map[string][]string{"date": dateOptionNames, "time": timeOptionNames} {
		for _, name := range names {
			value, given := options[name]
			if !given {
				continue
			}
			text, _ := value.(string)
			allowed := []string{"numeric", "2-digit"}
			switch name {
			case "weekday":
				allowed = []string{"short", "long"}
			case "month":
				allowed = append(allowed, "short", "long")
			}
			if !slices.Contains(allowed, text) {
				return "", fmt.Errorf("toLocaleString() does not know %s: %s", name, describeValue(value))
			}
			part[name], asked[kind] = text, true
		}
	}
	if at.Year() < 1 || at.Year() > 9999 {
		return "", fmt.Errorf("toLocaleString() writes the years 1 to 9999")
	}
	unknown := fmt.Errorf("toLocaleString() cannot write these parts together in %s; use .toDateTime().toFormat('d MMM yyyy')", locale)
	if options["dateStyle"] != nil || options["timeStyle"] != nil {
		if len(asked) > 0 {
			return "", fmt.Errorf("toLocaleString() takes dateStyle and timeStyle, or the parts of a date, and not both")
		}
		text, ok := in.styled(at, options["dateStyle"], options["timeStyle"])
		if !ok {
			return "", fmt.Errorf("toLocaleString() knows dateStyle: 'full', 'long', 'medium' and 'short', and timeStyle: 'medium' and 'short'")
		}
		return text, nil
	}
	fill := func(names []string) {
		for _, name := range names {
			part[name] = "numeric"
		}
	}
	plain := len(asked) == 0
	if plain && strings.Contains(want, "date") || always == "date" && !asked["date"] {
		fill(dateOptionNames[1:])
	}
	if plain && strings.Contains(want, "time") || always == "time" && !asked["time"] {
		fill(timeOptionNames)
	}
	if text, ok := inEnglish(at, locale, part, options["hour12"]); ok {
		return text, nil
	}
	if text, ok := in.parts(at, part, options["hour12"]); ok {
		return text, nil
	}
	return "", unknown
}

// inEnglish is a date as the two Englishes write it that have no need of a table.
func inEnglish(at time.Time, locale string, part map[string]string, half any) (text string, ok bool) {
	if locale != americanEnglish && locale != britishEnglish {
		return "", false
	}
	date, ok := dayInEnglish(at, locale, part)
	if !ok {
		return "", false
	}
	clock, ok := timeInEnglish(at, locale, part, half)
	switch {
	case !ok:
		return "", false
	case date == "" || clock == "":
		return date + clock, true
	case part["month"] == "" || part["day"] == "":
		return "", false
	case part["month"] == "long":
		return date + " at " + clock, true
	}
	return date + ", " + clock, true
}

func dayInEnglish(at time.Time, locale string, part map[string]string) (text string, ok bool) {
	weekday, year, month, day := part["weekday"], part["year"], part["month"], part["day"]
	british := locale == britishEnglish
	two := func(value int) string { return fmt.Sprintf("%02d", value) }
	wrote := func(value int, how string) string {
		if how == "2-digit" {
			return two(value % 100)
		}
		return strconv.Itoa(value)
	}
	switch {
	case british && (weekday != "" || (month == "numeric" || month == "2-digit") && day != "" && day != month):
		return "", false
	case weekday != "" && year+month+day != "" && (month == "" || day == ""), year != "" && day != "" && month == "":
		return "", false
	}
	if weekday != "" {
		if text = at.Weekday().String(); weekday == "short" {
			text = text[:3]
		}
		if year+month+day == "" {
			return text, true
		}
		text += ", "
	}
	if month != "short" && month != "long" {
		if british && month != "" && year+day != "" {
			month = "2-digit"
			if day != "" {
				day = "2-digit"
			}
		}
		var pieces []string
		if month != "" {
			pieces = append(pieces, wrote(int(at.Month()), month))
		}
		if day != "" {
			pieces = append(pieces, wrote(at.Day(), day))
			if british && len(pieces) == 2 {
				slices.Reverse(pieces)
			}
		}
		if year != "" {
			pieces = append(pieces, wrote(at.Year(), year))
		}
		return text + strings.Join(pieces, "/"), true
	}
	name := at.Month().String()
	if month == "short" {
		if name = name[:3]; british && at.Month() == time.September {
			name = "Sept"
		}
	}
	switch {
	case day == "":
		text += name
	case british:
		text += wrote(at.Day(), day) + " " + name
	default:
		text += name + " " + wrote(at.Day(), day)
	}
	switch {
	case year == "":
		return text, true
	case british || day == "":
		return text + " " + wrote(at.Year(), year), true
	}
	return text + ", " + wrote(at.Year(), year), true
}

func timeInEnglish(at time.Time, locale string, part map[string]string, half any) (text string, ok bool) {
	hour, minute, second := part["hour"], part["minute"], part["second"]
	british := locale == britishEnglish
	twelve, isBool := half.(bool)
	switch {
	case hour+minute+second == "":
		return "", true
	case half != nil && !isBool, isBool && british, british && hour == "numeric" && (minute == "2-digit" || second == "2-digit"), hour == "" && (minute == "" || second == ""), second != "" && minute == "":
		return "", false
	}
	if !isBool {
		twelve = !british
	}
	if minute != "" {
		text = at.Format("04")
		if second != "" {
			text += at.Format(":05")
		}
	}
	if hour == "" {
		return text, true
	}
	if text != "" {
		text = ":" + text
	}
	switch {
	case !twelve:
		return at.Format("15") + text, true
	case hour == "2-digit":
		text = at.Format("03") + text
	default:
		text = at.Format("3") + text
	}
	return text + " " + at.Format("PM"), true
}
