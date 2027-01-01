package datetime

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Format renders an instant using Luxon's token vocabulary.
//
// Luxon rather than Go's reference-date layout because that is what a workflow
// author writes: n8n's Date & Time node takes Luxon strings, and an imported
// workflow carries them verbatim. Translating here means an import does not
// have to rewrite anything, and a format that is wrong is wrong in the same way
// it was wrong in n8n.
//
// Text inside single quotes is emitted literally, as Luxon does, so a format
// can contain a word that would otherwise be read as tokens.
//
// One thing is not Luxon's: the T of an ISO date, `yyyy-MM-ddTHH:mm`, may go
// without its quotes. Luxon writes the time there twice, and formats saved
// before T was a token have it.
func Format(instant time.Time, layout string) string {
	return FormatIn(instant, layout, English)
}

// FormatIn is Format with the names of months and weekdays in a language, and
// whole dates as it writes them.
func FormatIn(instant time.Time, layout string, language Language) string {
	var out strings.Builder
	eachPart(layout, func(text string, isToken bool, _ int) {
		if isToken {
			text = Token(instant, text, language)
		}
		out.WriteString(text)
	})
	return out.String()
}

// eachPart walks a layout: the tokens of it, and the text between them as it is
// written, with the bytes of the layout it stands in.
func eachPart(layout string, visit func(text string, isToken bool, width int)) {
	for index := 0; index < len(layout); {
		if layout[index] == '\'' {
			literal, width := quotedLiteral(layout[index:])
			visit(literal, false, width)
			index += width
			continue
		}
		token, width := nextToken(layout[index:])
		if width == 0 {
			visit(layout[index:index+1], false, 1)
			index++
			continue
		}
		visit(token, !isBareT(layout, index, token), width)
		index += width
	}
}

// isBareT reports the T between a date and a time that stands without quotes.
func isBareT(layout string, index int, token string) bool {
	if token != "T" || index == 0 || layout[index-1] != 'd' {
		return false
	}
	after := layout[index+1:]
	return strings.HasPrefix(after, "H") || strings.HasPrefix(after, "h")
}

// ForLuxon is a layout as Luxon itself reads it: the T that needs no quotes
// here is in quotes.
func ForLuxon(layout string) string {
	var out strings.Builder
	at := 0
	eachPart(layout, func(text string, isToken bool, width int) {
		written := layout[at : at+width]
		if text == "T" && !isToken && written == "T" {
			written = "'T'"
		}
		out.WriteString(written)
		at += width
	})
	return out.String()
}

// MissingTokens are the tokens of a layout that Luxon has and Token does not,
// each once.
func MissingTokens(layout string) []string {
	var missing []string
	eachPart(layout, func(text string, isToken bool, _ int) {
		if isToken && slices.Contains(luxonOnly, text) && !slices.Contains(missing, text) {
			missing = append(missing, text)
		}
	})
	return missing
}

// luxonOnly are the weeks of a locale, and the zone's long name with the whole
// dates and times that end in it.
var luxonOnly = []string{"n", "nn", "ii", "iiii", "ZZZZZ", "tttt", "TTTT", "ffff", "FFFF"}

// quotedLiteral reads a '…' run, returning its contents and how much of the
// layout it consumed. Luxon spells a literal quote as ” inside a literal.
func quotedLiteral(layout string) (string, int) {
	if len(layout) > 1 && layout[1] == '\'' {
		return "'", 2
	}
	end := strings.IndexByte(layout[1:], '\'')
	if end < 0 {
		// Unterminated: the rest of the layout is literal, which is a kinder
		// answer than emitting a stray quote and then formatting the words.
		return layout[1:], len(layout)
	}
	return layout[1 : 1+end], end + 2
}

// nextToken reads the longest run of one repeated letter, which is how Luxon's
// grammar works: `M`, `MM`, `MMM` and `MMMM` are four different tokens.
func nextToken(layout string) (string, int) {
	first := layout[0]
	if !isTokenLetter(first) {
		return "", 0
	}
	width := 1
	for width < len(layout) && layout[width] == first {
		width++
	}
	return layout[:width], width
}

func isTokenLetter(character byte) bool {
	return (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
}

// macros are Luxon's tokens for a whole date or time, as American English
// writes them.
var macros = map[string]string{
	"D": "M/d/yyyy", "DD": "MMM d, yyyy", "DDD": "MMMM d, yyyy", "DDDD": "cccc, MMMM d, yyyy",
	"t": "h:mm a", "tt": "h:mm:ss a", "ttt": "h:mm:ss a ZZZZ",
	"T": "HH:mm", "TT": "HH:mm:ss", "TTT": "HH:mm:ss ZZZZ",
	"f": "M/d/yyyy, h:mm a", "ff": "MMM d, yyyy, h:mm a", "fff": "MMMM d, yyyy 'at' h:mm a ZZZZ",
	"F": "M/d/yyyy, h:mm:ss a", "FF": "MMM d, yyyy, h:mm:ss a", "FFF": "MMMM d, yyyy 'at' h:mm:ss a ZZZZ",
}

// Token renders one token of Luxon's: a run of one letter. It is the one table
// of them, which toFormat in an expression reads as well.
//
// The ones it lacks are luxonOnly, which come out as written.
func Token(instant time.Time, token string, language Language) string {
	if language == Indonesian {
		if text, own := indonesianToken(instant, token); own {
			return text
		}
	}
	number := func(value int) string {
		return fmt.Sprintf("%0*d", len(token), value)
	}
	millisecond := instant.Nanosecond() / int(time.Millisecond)
	switch token {
	case "y":
		return strconv.Itoa(instant.Year())
	case "yyyy", "yyyyyy":
		return number(instant.Year())
	case "yy":
		return number(instant.Year() % 100)
	case "G":
		return era(instant, "AD", "BC")
	case "GG":
		return era(instant, "Anno Domini", "Before Christ")
	case "GGGGG":
		return era(instant, "A", "B")
	case "M", "MM", "L", "LL":
		return number(int(instant.Month()))
	case "MMM", "LLL":
		return instant.Format("Jan")
	case "MMMM", "LLLL":
		return instant.Format("January")
	case "MMMMM", "LLLLL":
		return instant.Format("Jan")[:1]
	case "d", "dd":
		return number(instant.Day())
	case "c", "E":
		// Luxon numbers the ISO week from Monday as 1; Go's Weekday puts
		// Sunday at 0, which is the same list rotated.
		return strconv.Itoa(isoWeekday(instant))
	case "ccc", "EEE":
		return instant.Format("Mon")
	case "cccc", "EEEE":
		return instant.Format("Monday")
	case "ccccc", "EEEEE":
		return instant.Format("Mon")[:1]
	case "H", "HH":
		return number(instant.Hour())
	case "h", "hh":
		return number(hour12(instant))
	case "m", "mm":
		return number(instant.Minute())
	case "s", "ss":
		return number(instant.Second())
	case "S":
		return strconv.Itoa(millisecond)
	case "SSS", "u":
		return fmt.Sprintf("%03d", millisecond)
	case "uu":
		return number(millisecond / 10)
	case "uuu":
		return strconv.Itoa(millisecond / 100)
	case "a":
		if instant.Hour() < 12 {
			return "AM"
		}
		return "PM"
	case "Z":
		_, offset := instant.Zone()
		return NarrowOffset(offset)
	case "ZZ":
		return offsetLabel(instant, ":")
	case "ZZZ":
		return offsetLabel(instant, "")
	case "ZZZZ":
		return zoneAbbreviation(instant)
	case "z":
		return instant.Location().String()
	case "X":
		return strconv.FormatInt(instant.Unix(), 10)
	case "x":
		return strconv.FormatInt(instant.UnixMilli(), 10)
	case "o", "ooo":
		return number(instant.YearDay())
	case "q", "qq":
		return number((int(instant.Month())-1)/3 + 1)
	case "W", "WW":
		_, week := instant.ISOWeek()
		return number(week)
	case "kk":
		year, _ := instant.ISOWeek()
		return number(year % 100)
	case "kkkk":
		year, _ := instant.ISOWeek()
		return number(year)
	}
	if layout, isMacro := macros[token]; isMacro {
		return Format(instant, layout)
	}
	// An unknown token is emitted as written rather than dropped. A format
	// that comes out with `QQQ` in it is a bug someone can see; one that
	// silently loses a field is a bug they find in a report months later.
	return token
}

func era(instant time.Time, after, before string) string {
	if instant.Year() > 0 {
		return after
	}
	return before
}

// NarrowOffset renders an offset in seconds as +7 or +5:30.
func NarrowOffset(offset int) string {
	sign := "+"
	if offset < 0 {
		sign, offset = "-", -offset
	}
	if minutes := offset % 3600 / 60; minutes != 0 {
		return fmt.Sprintf("%s%d:%02d", sign, offset/3600, minutes)
	}
	return fmt.Sprintf("%s%d", sign, offset/3600)
}

// abbreviations are the zones American English has short names for, with the
// hours each is from UTC. The zone database gives other places the same
// letters, such as CST in Shanghai and IST in Kolkata, and Luxon writes those
// zones as an offset.
var abbreviations = map[string]int{
	"GMT": 0, "AST": -4, "ADT": -3, "EST": -5, "EDT": -4, "CST": -6, "CDT": -5,
	"MST": -7, "MDT": -6, "PST": -8, "PDT": -7, "AKST": -9, "AKDT": -8, "HST": -10,
}

// zoneAbbreviation renders the zone's short name, EST or GMT+7.
func zoneAbbreviation(instant time.Time) string {
	name, offset := instant.Zone()
	if strings.HasPrefix(name, "UTC") {
		// UTC itself, or a fixed offset, which Luxon names UTC+7.
		return name
	}
	if hours, known := abbreviations[name]; known && hours*3600 == offset {
		return name
	}
	return "GMT" + NarrowOffset(offset)
}

// isoWeekday numbers Monday 1 through Sunday 7.
func isoWeekday(instant time.Time) int {
	if day := int(instant.Weekday()); day != 0 {
		return day
	}
	return 7
}

func hour12(instant time.Time) int {
	hour := instant.Hour() % 12
	if hour == 0 {
		return 12
	}
	return hour
}

// offsetLabel renders the zone offset as +07:00 or +0700.
func offsetLabel(instant time.Time, separator string) string {
	_, offset := instant.Zone()
	sign := "+"
	if offset < 0 {
		sign, offset = "-", -offset
	}
	return fmt.Sprintf("%s%02d%s%02d", sign, offset/3600, separator, (offset%3600)/60)
}

// Ordinal renders 1st, 2nd, 3rd, 4th — the `Do` in the readable date a
// Schedule Trigger emits, which Luxon has no token for.
func Ordinal(number int) string {
	suffix := "th"
	// 11th, 12th and 13th are the exceptions the naive rule gets wrong.
	if number%100 < 11 || number%100 > 13 {
		switch number % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(number) + suffix
}
