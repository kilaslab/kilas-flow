package datetime

import (
	"fmt"
	"strings"
	"time"
)

// Language is the language that a date's names are written in.
type Language string

// The languages that there are names for. Luxon takes them from the browser or from
// Node.js, which know hundreds.
const (
	English    Language = "en"
	Indonesian Language = "id"
)

// LanguageOf reads the name of a language as a workflow writes it: id, or id-ID with the
// country. A name that is not here is refused, since a date in English would look right.
func LanguageOf(name string) (Language, error) {
	switch strings.ToLower(name) {
	case "", "en", "en-us":
		return English, nil
	case "id", "id-id":
		return Indonesian, nil
	}
	return English, fmt.Errorf("dates are written in 'en' and 'id' here, not in %q", name)
}

// The names, as Node.js 22 writes them.
var (
	indonesianMonths   = [12]string{"Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli", "Agustus", "September", "Oktober", "November", "Desember"}
	indonesianWeekdays = [7]string{"Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"}
)

// indonesianMacros are Luxon's tokens for a whole date or time in Indonesian. An hour that
// has seconds and a zone beside it goes without its zero.
var indonesianMacros = map[string]string{
	"D": "d/M/yyyy", "DD": "d MMM yyyy", "DDD": "d MMMM yyyy", "DDDD": "cccc, d MMMM yyyy",
	"t": "HH.mm", "tt": "HH.mm.ss", "ttt": "H.mm.ss ZZZZ",
	"T": "HH.mm", "TT": "HH.mm.ss", "TTT": "H.mm.ss ZZZZ",
	"f": "d/M/yyyy, HH.mm", "ff": "d MMM yyyy, HH.mm", "fff": "d MMMM yyyy 'pukul' HH.mm ZZZZ",
	"F": "d/M/yyyy, HH.mm.ss", "FF": "d MMM yyyy, HH.mm.ss", "FFF": "d MMMM yyyy 'pukul' H.mm.ss ZZZZ",
}

// indonesianToken is a token that Indonesian writes in its own way, and false for one that
// is the same in every language, such as yyyy.
func indonesianToken(instant time.Time, token string) (string, bool) {
	switch token {
	case "MMM", "LLL":
		return MonthName(instant, Indonesian, false), true
	case "MMMM", "LLLL":
		return MonthName(instant, Indonesian, true), true
	case "ccc", "EEE":
		return WeekdayName(instant, Indonesian, false), true
	case "cccc", "EEEE":
		return WeekdayName(instant, Indonesian, true), true
	case "ccccc", "EEEEE":
		return WeekdayName(instant, Indonesian, true)[:1], true
	case "G", "GGGGG":
		return era(instant, "M", "SM"), true
	case "GG":
		return era(instant, "Masehi", "Sebelum Masehi"), true
	case "ZZZZ":
		return indonesianZone(instant), true
	}
	if layout, isMacro := indonesianMacros[token]; isMacro {
		return FormatIn(instant, layout, Indonesian), true
	}
	return "", false
}

// indonesianZone is the short name of a zone. Indonesia's own three have one.
func indonesianZone(instant time.Time) string {
	name, offset := instant.Zone()
	if hours, own := map[string]int{"WIB": 7, "WITA": 8, "WIT": 9}[name]; own && offset == hours*3600 {
		return name
	}
	switch name := zoneAbbreviation(instant); name {
	case "GMT":
		return "GMT+0"
	case "HST":
		return "HAST"
	default:
		return strings.ReplaceAll(name, ":", ".")
	}
}

// MonthName is the name of a date's month, whole or its first three letters.
func MonthName(instant time.Time, language Language, whole bool) string {
	name := instant.Month().String()
	if language == Indonesian {
		name = indonesianMonths[instant.Month()-1]
	}
	if !whole {
		return name[:3]
	}
	return name
}

// WeekdayName is the name of a date's weekday, whole or its first three letters.
func WeekdayName(instant time.Time, language Language, whole bool) string {
	name := instant.Weekday().String()
	if language == Indonesian {
		name = indonesianWeekdays[instant.Weekday()]
	}
	if !whole {
		return name[:3]
	}
	return name
}
