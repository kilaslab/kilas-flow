package n8n

import (
	"fmt"
	"slices"
	"strings"
)

// Version 1 of n8n's Date & Time node formats with Moment, whose tokens are
// not Luxon's, the ones the node here and n8n's version 2 read.

// momentToken is one token of Moment's and the Luxon layout that writes it.
type momentToken struct {
	from, to string
	// differs is what the layout writes in place of what Moment wrote, for a
	// token Luxon has no equal of.
	differs string
}

// momentTokens is read in one pass, the first match winning, so a token comes
// before every shorter one it starts with.
//
// The offset rows are the ones worth stating: moment's `Z` is `+07:00` and its
// `ZZ` is `+0700`, while Luxon's `Z` is the narrow `+7`, `ZZ` is `+07:00` and
// `ZZZ` is `+0700`. So moment's `Z` lands on Luxon's `ZZ` and moment's `ZZ` on
// Luxon's `ZZZ` — one row further along, not on the token of the same name.
var momentTokens = []momentToken{
	// The whole dates and times of Moment's English.
	{from: "LTS", to: "h:mm:ss a"}, {from: "LT", to: "h:mm a"},
	{from: "LLLL", to: "cccc, MMMM d, yyyy h:mm a"}, {from: "LLL", to: "MMMM d, yyyy h:mm a"}, {from: "LL", to: "MMMM d, yyyy"}, {from: "L", to: "MM/dd/yyyy"},
	{from: "llll", to: "ccc, MMM d, yyyy h:mm a"}, {from: "lll", to: "MMM d, yyyy h:mm a"}, {from: "ll", to: "MMM d, yyyy"}, {from: "l", to: "M/d/yyyy"},

	{from: "YYYY", to: "yyyy"}, {from: "YY", to: "yy"}, {from: "Y", to: "y"}, {from: "y", to: "y"},
	{from: "Qo", to: "q", differs: "1, not 1st"}, {from: "Q", to: "q"},
	{from: "MMMM", to: "MMMM"}, {from: "MMM", to: "MMM"}, {from: "MM", to: "MM"}, {from: "Mo", to: "M", differs: "1, not 1st"}, {from: "M", to: "M"},
	{from: "DDDD", to: "ooo"}, {from: "DDDo", to: "o", differs: "1, not 1st"}, {from: "DDD", to: "o"},
	{from: "DD", to: "dd"}, {from: "Do", to: "d", differs: "1, not 1st"}, {from: "D", to: "d"},
	{from: "dddd", to: "cccc"}, {from: "ddd", to: "ccc"}, {from: "dd", to: "ccc", differs: "Sun, not Su"},
	{from: "do", to: "c", differs: "7 for Sunday, not 0th"}, {from: "d", to: "c", differs: "7 for Sunday, not 0"}, {from: "e", to: "c", differs: "7 for Sunday, not 0"}, {from: "E", to: "c"},
	{from: "GGGG", to: "kkkk"}, {from: "GG", to: "kk"}, {from: "WW", to: "WW"}, {from: "Wo", to: "W", differs: "1, not 1st"}, {from: "W", to: "W"},
	{from: "gggg", to: "kkkk", differs: "the year of ISO's week, which starts on Monday"}, {from: "gg", to: "kk", differs: "the year of ISO's week, which starts on Monday"},
	{from: "ww", to: "WW", differs: "ISO's week, which starts on Monday"}, {from: "wo", to: "W", differs: "ISO's week, and 1, not 1st"}, {from: "w", to: "W", differs: "ISO's week, which starts on Monday"},

	{from: "HH", to: "HH"}, {from: "H", to: "H"}, {from: "hh", to: "hh"}, {from: "h", to: "h"},
	{from: "kk", to: "HH", differs: "00 at midnight, not 24"}, {from: "k", to: "H", differs: "0 at midnight, not 24"},
	{from: "mm", to: "mm"}, {from: "m", to: "m"}, {from: "ss", to: "ss"}, {from: "s", to: "s"},
	{from: "SSSSSS", to: "SSS000"}, {from: "SSSS", to: "SSS0"}, {from: "SSS", to: "SSS"}, {from: "SS", to: "uu"}, {from: "S", to: "uuu"},
	{from: "A", to: "a"}, {from: "a", to: "a", differs: "AM, not am"},
	{from: "ZZ", to: "ZZZ"}, {from: "Z", to: "ZZ"},
	{from: "zz", to: "ZZZZ", differs: "GMT+7, not WIB"}, {from: "z", to: "ZZZZ", differs: "GMT+7, not WIB"},
	{from: "X", to: "X"}, {from: "x", to: "x"},
}

// momentToLuxon translates n8n v1's moment tokens to the Luxon tokens this
// node's `format` speaks, and names the ones that come out differently.
//
// One pass over the layout, and a replacement is never rescanned. It used to
// run the tokens as a sequence of ReplaceAll passes, and the output of one pass
// stayed matchable by the next: `DD` became `dd` and then `cc` — the ISO
// weekday — and `ZZ` became `ZZZZ`. A format was therefore silently translated
// into a different one, and `YYYY-MM-DD` rendered the weekday where the day of
// the month belongs: a wrong date rather than an error, which is the worst
// thing an import can produce.
//
// Text goes over in quotes, both what Moment keeps in [brackets] and a letter
// it has no token for: the T of an ISO date is the time in Luxon.
func momentToLuxon(layout string) (string, []string) {
	var translated, words strings.Builder
	flush := func() {
		if words.Len() == 0 {
			return
		}
		// A quote cannot stand inside a quoted text, so it goes between two.
		for index, part := range strings.Split(words.String(), "'") {
			if index > 0 {
				translated.WriteString("''")
			}
			if strings.ContainsFunc(part, isLetterRune) {
				part = "'" + part + "'"
			}
			translated.WriteString(part)
		}
		words.Reset()
	}
	var differs []string
	for index := 0; index < len(layout); {
		rest := layout[index:]
		if end := strings.IndexByte(rest, ']'); rest[0] == '[' && end > 0 {
			words.WriteString(rest[1:end])
			index += end + 1
			continue
		}
		if rest[0] == '\\' && len(rest) > 1 {
			// An escaped token is text as well.
			width := max(1, len(momentTokenAt(rest[1:]).from))
			words.WriteString(rest[1 : 1+width])
			index += 1 + width
			continue
		}
		token := momentTokenAt(rest)
		if token.from == "" {
			words.WriteByte(rest[0])
			index++
			continue
		}
		flush()
		translated.WriteString(token.to)
		index += len(token.from)
		if note := fmt.Sprintf("%s writes %s", token.from, token.differs); token.differs != "" && !slices.Contains(differs, note) {
			differs = append(differs, note)
		}
	}
	flush()
	return translated.String(), differs
}

// momentTokenAt is the token a layout starts with, and none for text.
func momentTokenAt(layout string) momentToken {
	for _, token := range momentTokens {
		if strings.HasPrefix(layout, token.from) {
			return token
		}
	}
	return momentToken{}
}

func isLetterRune(letter rune) bool {
	return (letter >= 'a' && letter <= 'z') || (letter >= 'A' && letter <= 'Z')
}
