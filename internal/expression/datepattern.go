package expression

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// patternPart is one run of a Luxon pattern: a token such as `yyyy`, or text
// that stands for itself.
type patternPart struct {
	text    string
	literal bool
}

// patternParts splits a pattern of Luxon's tokens. Text inside single quotes or
// square brackets is literal, and so is anything that is not a letter.
func patternParts(pattern string) []patternPart {
	var parts []patternPart
	for index := 0; index < len(pattern); {
		char, end := pattern[index], index+1
		if char == '\'' || char == '[' {
			closing := byte('\'')
			if char == '[' {
				closing = ']'
			}
			for end < len(pattern) && pattern[end] != closing {
				if pattern[end] == '\\' {
					end++
				}
				end++
			}
			parts = append(parts, patternPart{strings.ReplaceAll(pattern[index+1:min(end, len(pattern))], "''", "'"), true})
			index = end + 1
			continue
		}
		letter := isFormatLetter(char)
		for end < len(pattern) && (letter && pattern[end] == char || !letter && !isFormatLetter(pattern[end]) && pattern[end] != '\'' && pattern[end] != '[') {
			end++
		}
		parts = append(parts, patternPart{pattern[index:end], !letter})
		index = end
	}
	return parts
}

// maxReadPattern is far beyond any date somebody writes down. A pattern is
// compiled, so its length is work.
const maxReadPattern = 200

// maxReadText is longer than any text such a pattern matches.
const maxReadText = 4096

// maxWrittenPattern is how long a pattern may be that a date is written in. It
// can have whole sentences in quotes around the date.
const maxWrittenPattern = 10_000

var (
	monthNames = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

	// readTokens is what each token a date can be read with matches. Three are
	// more generous than Luxon: HH takes one digit, seconds may have a fraction
	// the pattern does not mention, and an offset may be the Z of ISO text.
	readTokens = map[string]string{
		"y": `\d{1,4}`, "yy": `\d{2,4}`, "yyyy": `\d{4}`,
		"M": `\d{1,2}`, "L": `\d{1,2}`, "MM": `\d\d`, "LL": `\d\d`,
		"MMM": shortNames(monthNames), "LLL": shortNames(monthNames),
		"MMMM": strings.Join(monthNames, "|"), "LLLL": strings.Join(monthNames, "|"),
		"d": `\d{1,2}`, "dd": `\d\d`,
		"H": `\d{1,2}`, "HH": `\d{1,2}`, "h": `\d{1,2}`, "hh": `\d\d`,
		"m": `\d{1,2}`, "mm": `\d\d`, "s": `\d{1,2}(?:[.,]\d{1,9})?`, "ss": `\d\d(?:[.,]\d{1,9})?`,
		"S": `\d{1,3}`, "SSS": `\d{3}`, "a": `AM|PM`,
		"Z": `Z|[+-]\d{1,2}(?::\d\d)?`, "ZZ": `Z|[+-]\d{1,2}(?::\d\d)?`, "ZZZ": `Z|[+-]\d{1,2}(?:\d\d)?`,
	}
)

func shortNames(names []string) string {
	short := make([]string, len(names))
	for index, name := range names {
		short[index] = name[:3]
	}
	return strings.Join(short, "|")
}

var errDateRead = errors.New("could not read the date")

// readDate reads text written in a pattern of Luxon's tokens.
//
// Text that says nothing of its offset is a time on the wall of now's zone, and
// ownOffset reports that it did. What the pattern leaves out in front of its
// largest unit is today's, and what it leaves out after is the least there is,
// so `HH:mm` is a time today and `yyyy` the first of January.
//
// in is the language of the names in it, or nil for English.
func readDate(text, pattern string, now time.Time, in *language) (at time.Time, ownOffset bool, err error) {
	if len(pattern) > maxReadPattern {
		return time.Time{}, false, fmt.Errorf("the pattern is longer than %d characters", maxReadPattern)
	}
	if len(text) > maxReadText {
		return time.Time{}, false, errDateRead
	}
	var (
		expression strings.Builder
		tokens     []string
	)
	expression.WriteString(`(?i)^`)
	for _, part := range patternParts(pattern) {
		matches, known := readTokens[part.text]
		if names := in.monthNames(part.text); names != nil {
			escaped := make([]string, len(names))
			for index, name := range names {
				escaped[index] = regexp.QuoteMeta(name)
			}
			matches = strings.Join(escaped, "|")
		}
		if part.literal || !known {
			expression.WriteString(regexp.QuoteMeta(part.text))
			continue
		}
		expression.WriteString("(" + matches + ")")
		tokens = append(tokens, part.text)
	}
	compiled, err := regexp.Compile(expression.String() + `$`)
	if err != nil {
		return time.Time{}, false, errDateRead
	}
	found := compiled.FindStringSubmatch(text)
	if found == nil {
		return time.Time{}, false, errDateRead
	}

	// The units from the largest down, and the least each can be.
	const year, month, day, hour, minute, second, nanosecond = 0, 1, 2, 3, 4, 5, 6
	unit, given := [7]int{0, 1, 1}, [7]bool{}
	set := func(which, value int) { unit[which], given[which] = value, true }
	zone, meridiem, twelve := now.Location(), "", false
	for index, token := range tokens {
		value := found[index+1]
		switch token[0] {
		case 'y':
			set(year, wholeNumber(value))
			// Luxon puts 61 to 99 in the last century.
			if token == "yy" && len(value) == 2 {
				unit[year] += 2000
				if unit[year] > 2060 {
					unit[year] -= 100
				}
			}
		case 'M', 'L':
			set(month, wholeNumber(value))
			if names := in.monthNames(token); names != nil {
				set(month, 1+slices.IndexFunc(names, func(name string) bool { return strings.EqualFold(name, value) }))
			} else if len(token) > 2 {
				set(month, 1+strings.Index(strings.ToLower(shortNames(monthNames)), strings.ToLower(value[:3]))/4)
			}
		case 'd':
			set(day, wholeNumber(value))
		case 'H', 'h':
			set(hour, wholeNumber(value))
			twelve = token[0] == 'h'
		case 'm':
			set(minute, wholeNumber(value))
		case 's':
			whole, fraction, _ := strings.Cut(strings.Replace(value, ",", ".", 1), ".")
			set(second, wholeNumber(whole))
			if fraction != "" {
				set(nanosecond, wholeNumber((fraction + "000000000")[:9]))
			}
		case 'S':
			set(nanosecond, wholeNumber(value)*int(time.Millisecond))
		case 'a':
			meridiem = strings.ToUpper(value)
		case 'Z':
			if zone, ownOffset = offsetZone(value); !ownOffset {
				return time.Time{}, false, errDateRead
			}
		}
	}
	if twelve && unit[hour] > 12 {
		return time.Time{}, false, errDateRead
	}
	if meridiem == "AM" && unit[hour] == 12 {
		unit[hour] = 0
	} else if meridiem == "PM" && unit[hour] < 12 {
		unit[hour] += 12
	}
	now = now.In(zone)
	for which, today := range []int{now.Year(), int(now.Month()), now.Day()} {
		if given[which] {
			break
		}
		unit[which] = today
	}
	calendar := time.Date(unit[year], time.Month(unit[month]), unit[day], 0, 0, 0, 0, time.UTC)
	if calendar.Day() != unit[day] || int(calendar.Month()) != unit[month] || !isTimeOfDay(unit[hour], unit[minute], unit[second], unit[nanosecond]) {
		return time.Time{}, false, errDateRead
	}
	return dateOnWall(unit[year], time.Month(unit[month]), unit[day], unit[hour], unit[minute], unit[second], unit[nanosecond], zone), ownOffset, nil
}
