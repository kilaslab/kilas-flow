package expression

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datetime"
)

// What a language writes: its numbers and amounts, its dates and the time since
// one. The table is recorded from Node (see scripts/expression-locales.mjs).

// language is one of them, read.
type language struct {
	name    string
	minus   string
	numbers map[string]numberForm
	// signs are the currencies with a sign, each with the space it has beside a
	// number, and sign is what the others have around their letters.
	signs map[string]string
	sign  string
	// names are the months and the days, by the token of a pattern.
	names map[string][]string
	// patterns are dates and times by the parts that are asked for.
	patterns map[string]string
	// between is what stands between a date and a time, by the date's key, and
	// usual what does where that says nothing.
	between map[string]string
	usual   string
	// relative is the time since a date, by its unit.
	relative map[string][]string
}

type numberForm struct {
	group, point string
	// least is how many digits stand before the first mark at least, and second
	// how many after it: three, and two in India.
	least, second      int
	positive, negative string
}

// grouped puts the marks between the thousands.
func (form numberForm) grouped(digits string) string {
	if len(digits) < 3+form.least {
		return digits
	}
	first := len(digits) - 3
	var groups strings.Builder
	for index, digit := range digits {
		if before := first - index; index > 0 && before >= 0 && before%form.second == 0 {
			groups.WriteString(form.group)
		}
		groups.WriteRune(digit)
	}
	return groups.String()
}

// languageTexts is the table by the names of the languages in small letters. A
// language without a country is the first one it has.
var languageTexts = sync.OnceValue(func() map[string]string {
	texts := map[string]string{}
	for _, text := range strings.Split(localeLines, "@")[1:] {
		name, _, _ := strings.Cut(text, "\n")
		name = strings.ToLower(name)
		texts[name] = text
		if short, _, _ := strings.Cut(name, "-"); texts[short] == "" {
			texts[short] = text
		}
	}
	texts["no"], texts["tl"] = texts["nb"], texts["fil"]
	return texts
})

// languages are the ones that were asked for, read once.
var languages sync.Map

// languageNamed is the language of a name such as id-ID or id, or nil.
func languageNamed(name string) *language {
	if len(name) > 20 {
		return nil
	}
	text, known := languageTexts()[strings.ToLower(name)]
	if !known {
		return nil
	}
	tag, _, _ := strings.Cut(text, "\n")
	if found, read := languages.Load(tag); read {
		return found.(*language)
	}
	found, _ := languages.LoadOrStore(tag, readLanguage(text))
	return found.(*language)
}

func readLanguage(text string) *language {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	in := &language{
		name: lines[0], minus: "-", numbers: map[string]numberForm{}, signs: map[string]string{}, names: map[string][]string{},
		patterns: map[string]string{}, between: map[string]string{}, relative: map[string][]string{},
	}
	pairs := func(into map[string]string, fields []string) {
		for _, field := range fields {
			key, value, _ := strings.Cut(field, "=")
			into[key] = value
		}
	}
	for _, line := range lines[1:] {
		kind, rest, _ := strings.Cut(line, "|")
		fields := strings.Split(rest, "|")
		switch kind {
		case "decimal", "percent", "currency":
			in.numbers[kind] = numberForm{group: fields[0], point: fields[1], least: wholeNumber(fields[2]), second: wholeNumber(fields[3]), positive: fields[4], negative: fields[5]}
		case "m":
			in.minus = fields[0]
		case "$":
			in.sign = fields[0]
			pairs(in.signs, fields[1:])
		case "p":
			pairs(in.patterns, fields)
		case "+":
			in.usual = fields[0]
			pairs(in.between, fields[1:])
		default:
			if unit, isUnit := strings.CutPrefix(kind, "~"); isUnit {
				in.relative[unit] = fields
			} else {
				in.names[kind] = fields
			}
		}
	}
	return in
}

// languageOf is the language a call asks for. None is American English, which is
// what a server without a language of its own writes.
func languageOf(args []any) (*language, error) {
	if len(args) == 0 || IsUndefined(args[0]) {
		return languageNamed(americanEnglish), nil
	}
	asked := args[0]
	if several, isList := asked.([]any); isList && len(several) > 0 {
		// The first is the one that is wanted most.
		asked = several[0]
	}
	if name, isText := asked.(string); isText {
		if in := languageNamed(name); in != nil {
			return in, nil
		}
	}
	return nil, fmt.Errorf("expressions cannot write numbers and dates in the language %s; 'en-US' and 'id-ID' are two that they can", describeValue(asked))
}

// currencySign is how an amount in a currency is marked, with its space.
func (in *language) currencySign(code string) string {
	if sign, known := in.signs[code]; known {
		return sign
	}
	return strings.Replace(in.sign, "*", code, 1)
}

// pattern is the one for a key. The table leaves out what follows from another.
func (in *language) pattern(key string) (string, bool) {
	if pattern, known := in.patterns[key]; known {
		return pattern, true
	}
	if trimmed := strings.TrimRight(key, "hH"); trimmed != key {
		return in.pattern(trimmed)
	}
	if len(key) > 1 && len(key) < 4 && key[1] == 'n' {
		pattern, known := in.patterns[key[:1]+"2"+key[2:]]
		return pattern, known
	}
	if day, two := strings.CutSuffix(key, "2"); two && len(key) == 4 {
		pattern, known := in.patterns[day+"n"]
		return strings.Replace(pattern, "{d}", "{dd}", 1), known
	}
	return "", false
}

// parts writes the parts of a date that are asked for.
func (in *language) parts(at time.Time, part map[string]string, half any) (string, bool) {
	width := map[string]string{"": "-", "numeric": "n", "2-digit": "2", "short": "s", "long": "l"}
	date, clock := "", ""
	for _, name := range dateOptionNames {
		date += width[part[name]]
	}
	if date == "----" {
		date = ""
	}
	if part["hour"]+part["minute"]+part["second"] != "" {
		if part["hour"] == "" || part["minute"] == "" {
			return "", false
		}
		clock = width[part["hour"]] + width[part["minute"]]
		if part["second"] != "" {
			clock += "s"
		}
		switch half {
		case true:
			clock += "h"
		case false:
			clock += "H"
		case nil:
		default:
			return "", false
		}
	}
	return in.together(at, date, clock)
}

// styled writes a dateStyle, a timeStyle or both.
func (in *language) styled(at time.Time, dateStyle, timeStyle any) (string, bool) {
	date, clock := "", ""
	if name, isText := dateStyle.(string); isText {
		date = "D" + name
	} else if dateStyle != nil {
		return "", false
	}
	if name, isText := timeStyle.(string); isText {
		clock = "T" + name
	} else if timeStyle != nil {
		return "", false
	}
	return in.together(at, date, clock)
}

func (in *language) together(at time.Time, date, clock string) (string, bool) {
	if whole, known := in.patterns[date+"+"+clock]; known {
		return in.fill(at, whole), whole != "?"
	}
	text := ""
	if date != "" {
		pattern, known := in.pattern(date)
		if !known {
			return "", false
		}
		text = in.fill(at, pattern)
	}
	if clock == "" {
		return text, date != ""
	}
	pattern, known := in.pattern(clock)
	if !known {
		return "", false
	}
	if date != "" {
		between, known := in.between[date]
		if !known {
			between = in.usual
			if single, two := strings.CutSuffix(date, "2"); two && in.between[single+"n"] != "" {
				between = in.between[single+"n"]
			}
		}
		if between == "?" {
			return "", false
		}
		text += between
	}
	return text + in.fill(at, pattern), true
}

// fill writes a pattern of the table, whose tokens stand in braces.
func (in *language) fill(at time.Time, pattern string) string {
	var text strings.Builder
	for pattern != "" {
		before, rest, found := strings.Cut(pattern, "{")
		text.WriteString(before)
		if !found {
			break
		}
		token, after, _ := strings.Cut(rest, "}")
		text.WriteString(in.token(at, token))
		pattern = after
	}
	return text.String()
}

// wholePatterns are Luxon's tokens for a whole date or time, by their keys here.
var wholePatterns = map[string][2]string{
	"D": {"-nnn", ""}, "DD": {"-nsn", ""}, "DDD": {"-nln", ""}, "DDDD": {"lnln", ""},
	"t": {"", "nn"}, "tt": {"", "nns"},
	"f": {"-nnn", "nn"}, "ff": {"-nsn", "nn"}, "F": {"-nnn", "nns"}, "FF": {"-nsn", "nns"},
}

// token writes one token of a pattern in this language.
func (in *language) token(at time.Time, token string) string {
	switch token {
	case "MMMM", "LLLL", "MMM", "LLL":
		return in.nameOf(token, int(at.Month())-1)
	case "EEEE", "cccc", "EEE", "ccc":
		return in.nameOf(token, (int(at.Weekday())+6)%7)
	case "K":
		// The hours of the half of a day from 0, as Japan counts them.
		return strconv.Itoa(at.Hour() % 12)
	case "KK":
		return fmt.Sprintf("%02d", at.Hour()%12)
	case "a":
		return in.nameOf(token, at.Hour()/12)
	}
	if keys, whole := wholePatterns[token]; whole {
		if text, known := in.together(at, keys[0], keys[1]); known {
			return text
		}
	}
	return datetime.Token(at, token, datetime.English)
}

// nameOf is a month or a day by its token. One that stands alone is most often
// written as it is in a date, and the table says only where it is not.
func (in *language) nameOf(token string, index int) string {
	for _, token := range []string{token, map[string]string{"LLLL": "MMMM", "LLL": "MMM", "cccc": "EEEE", "ccc": "EEE"}[token]} {
		if names := in.names[token]; index < len(names) {
			return names[index]
		}
	}
	return ""
}

// monthNames are the names a token of a pattern reads, or nil for what English
// has or is no name of a month.
func (in *language) monthNames(token string) []string {
	if in == nil {
		return nil
	}
	switch token {
	case "MMMM", "LLLL", "MMM", "LLL":
		names := make([]string, 12)
		for index := range names {
			names[index] = in.nameOf(token, index)
		}
		return names
	}
	return nil
}

// since is an amount of time from now in words, or ok is false where the language
// has more words for it than the table can hold.
func (in *language) since(amount float64, past bool, unit string) (text string, ok bool) {
	forms := in.relative[unit]
	if len(forms) < 5 {
		return "", false
	}
	at := 2
	if amount == 1 || amount == 0 && forms[0] == "one" {
		at = 1
	}
	if past {
		at += 2
	}
	whole, fraction := decimalDigits(amount, 0, 2)
	number := in.numbers["decimal"]
	whole = number.grouped(whole)
	if fraction = strings.TrimRight(fraction, "0"); fraction != "" {
		whole += number.point + fraction
	}
	return strings.Replace(forms[at], "{n}", whole, 1), true
}

// nextTo is the word for the unit before, this one or the next: yesterday, today
// and tomorrow.
func (in *language) nextTo(which int, unit string) (string, bool) {
	forms := in.relative[unit]
	if len(forms) < 8 || which < -1 || which > 1 {
		return "", false
	}
	return forms[6+which], true
}
