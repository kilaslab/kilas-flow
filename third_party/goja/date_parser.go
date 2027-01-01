package goja

import (
	"unicode"
	"unicode/utf8"
)

// How Node.js reads a date: as the ISO 8601 form of the specification, and what is
// not that by a few loose rules. Text in front of the first number is ignored, and
// so is everything in parentheses, but a word behind it that is no month, zone or
// "pm" makes it no date. Up to three numbers are the month, day and year, or the
// year first where the first can't be a day.
//
// A few forms more are read: a comma before the milliseconds, the names of Europe's
// zones, and "GMT" right behind the time.

type date struct {
	year, month, day     int
	hour, min, sec, msec int
	timeZoneOffset       int // time zone offset in minutes
	isLocal              bool
}

type dateTokenKind uint8

const (
	dateEnd    dateTokenKind = iota
	dateNumber               // value and length
	dateSymbol               // value is one of : - + . ) ,
	dateMonth                // value is 1 to 12
	dateHalf                 // am or pm, value is the hours to add
	dateZone                 // value is its offset in minutes
	dateT                    // the T before a time
	dateWord                 // any other
	dateSpace
	dateOther
)

type dateToken struct {
	kind          dateTokenKind
	value, length int
}

func (t dateToken) is(symbol byte) bool {
	return t.kind == dateSymbol && t.value == int(symbol)
}

func (t dateToken) isSign() bool { return t.is('-') || t.is('+') }

func (t dateToken) digits(length int) bool { return t.kind == dateNumber && t.length == length }

// two reports whether it is two digits with a value in the range.
func (t dateToken) two(from, to int) bool {
	return t.digits(2) && t.value >= from && t.value <= to
}

var dateWords = map[string]dateToken{
	"jan": {kind: dateMonth, value: 1}, "feb": {kind: dateMonth, value: 2}, "mar": {kind: dateMonth, value: 3},
	"apr": {kind: dateMonth, value: 4}, "may": {kind: dateMonth, value: 5}, "jun": {kind: dateMonth, value: 6},
	"jul": {kind: dateMonth, value: 7}, "aug": {kind: dateMonth, value: 8}, "sep": {kind: dateMonth, value: 9},
	"oct": {kind: dateMonth, value: 10}, "nov": {kind: dateMonth, value: 11}, "dec": {kind: dateMonth, value: 12},
	"am": {kind: dateHalf}, "pm": {kind: dateHalf, value: 12}, "t": {kind: dateT},
	"z": {kind: dateZone}, "ut": {kind: dateZone}, "utc": {kind: dateZone}, "gmt": {kind: dateZone},
	"edt": {kind: dateZone, value: -4 * 60}, "est": {kind: dateZone, value: -5 * 60},
	"cdt": {kind: dateZone, value: -5 * 60}, "cst": {kind: dateZone, value: -6 * 60},
	"mdt": {kind: dateZone, value: -6 * 60}, "mst": {kind: dateZone, value: -7 * 60},
	"pdt": {kind: dateZone, value: -7 * 60}, "pst": {kind: dateZone, value: -8 * 60},
	"wet": {kind: dateZone}, "west": {kind: dateZone, value: 60},
	"cet": {kind: dateZone, value: 60}, "cest": {kind: dateZone, value: 2 * 60},
	"eet": {kind: dateZone, value: 2 * 60}, "eest": {kind: dateZone, value: 3 * 60},
}

// dateScanner takes the text apart, one token ahead.
type dateScanner struct {
	text string
	next dateToken
}

func (s *dateScanner) take() dateToken {
	token := s.next
	s.next = s.scan()
	return token
}

func (s *dateScanner) skip(symbol byte) bool {
	if s.next.is(symbol) {
		s.take()
		return true
	}
	return false
}

// inWord reports whether the character belongs to a word: everything from A on that
// is no space.
func inWord(r rune) bool { return r >= 'A' && !dateIsSpace(r) }

func dateIsSpace(r rune) bool { return r == 0xfeff || r != 0x85 && unicode.IsSpace(r) }

func (s *dateScanner) scan() dateToken {
	text := s.text
	if text == "" {
		return dateToken{}
	}
	c, size := utf8.DecodeRuneInString(text)
	switch {
	case c >= '0' && c <= '9':
		end, value, significant := 0, 0, 0
		for ; end < len(text) && text[end] >= '0' && text[end] <= '9'; end++ {
			if significant > 0 || text[end] != '0' {
				if significant < 9 {
					value = value*10 + int(text[end]-'0')
				}
				significant++
			}
		}
		s.text = text[end:]
		return dateToken{kind: dateNumber, value: value, length: end}
	case c == ':' || c == '-' || c == '+' || c == '.' || c == ')' || c == ',':
		s.text = text[1:]
		return dateToken{kind: dateSymbol, value: int(c)}
	case inWord(c):
		end, length := 0, 0
		var lower [4]byte
		for end < len(text) {
			c, size := utf8.DecodeRuneInString(text[end:])
			if !inWord(c) {
				break
			}
			if length < len(lower) && c < utf8.RuneSelf {
				lower[length] = byte(c) | 0x20
			}
			end += size
			length++
		}
		s.text = text[end:]
		if length <= len(lower) {
			if word, known := dateWords[string(lower[:length])]; known {
				word.length = length
				return word
			}
		}
		if month := dateWords[string(lower[:3])]; length > 3 && month.kind == dateMonth {
			return month
		}
		return dateToken{kind: dateWord}
	case dateIsSpace(c):
		for size < len(text) {
			c, more := utf8.DecodeRuneInString(text[size:])
			if !dateIsSpace(c) {
				break
			}
			size += more
		}
		s.text = text[size:]
		return dateToken{kind: dateSpace}
	case c == '(':
		open, end := 0, 0
		for ; end < len(text); end++ {
			if text[end] == '(' {
				open++
			} else if text[end] == ')' {
				if open--; open == 0 {
					end++
					break
				}
			}
		}
		s.text = text[end:]
		return dateToken{kind: dateOther}
	}
	s.text = text[size:]
	return dateToken{kind: dateOther}
}

// dateReader gathers what the text says.
type dateReader struct {
	dateScanner

	// days are the numbers that are the date, in their order, and month one by name.
	days  [3]int
	day   int
	month int
	iso   bool

	// times are the hour, minute, second and millisecond, and half what am or pm add.
	times   [4]int
	time    int
	half    int
	hasHalf bool

	// The zone is local without a sign.
	sign, hours, minutes int
	hasHours, hasMinutes bool
}

func (r *dateReader) addDay(n int) bool {
	if r.day == len(r.days) {
		return false
	}
	r.days[r.day] = n
	r.day++
	return true
}

func (r *dateReader) addTime(n int) bool {
	if r.time == len(r.times) {
		return false
	}
	r.times[r.time] = n
	r.time++
	return true
}

// endTime adds the last part that the time has.
func (r *dateReader) endTime(n int) {
	r.addTime(n)
	r.time = len(r.times)
}

// expectsTime reports whether the number can be the next part of the time.
func (r *dateReader) expectsTime(n int) bool {
	return (r.time == 1 || r.time == 2) && n < 60 || r.time == 3 && n < 1000
}

func (r *dateReader) setZone(minutes int) {
	r.sign = 1
	if minutes < 0 {
		r.sign, minutes = -1, -minutes
	}
	r.setOffset(minutes/60, minutes%60)
}

func (r *dateReader) setOffset(hours, minutes int) {
	r.hours, r.minutes, r.hasHours, r.hasMinutes = hours, minutes, true, true
}

func parseDate(text string) (date, bool) {
	r := dateReader{dateScanner: dateScanner{text: text}}
	r.take()
	rest, ok := r.readISO()
	if !ok {
		return date{}, false
	}
	for hasNumber := r.day > 0; rest.kind != dateEnd; rest = r.take() {
		switch {
		case rest.kind == dateNumber:
			hasNumber = true
			if !r.readNumber(rest) {
				return date{}, false
			}
		case rest.kind == dateHalf && r.time > 0:
			r.half, r.hasHalf = rest.value, true
		case rest.kind == dateMonth:
			r.month = rest.value
			r.skip('-')
		case rest.kind == dateZone && hasNumber:
			r.setZone(rest.value)
		case rest.kind == dateHalf || rest.kind == dateZone || rest.kind == dateT || rest.kind == dateWord:
			// A word, which has to be in front, and apart from the number.
			if hasNumber || r.next.kind == dateNumber {
				return date{}, false
			}
		case rest.isSign() && (r.time > 0 || r.hasHours && r.hasMinutes && r.hours == 0 && r.minutes == 0):
			hasNumber = true
			if !r.readOffset(rest) {
				return date{}, false
			}
		case hasNumber && (rest.isSign() || rest.is(')')):
			return date{}, false
		}
	}
	return r.date()
}

// readISO reads the form of the specification. What it could not go on with is the
// next token for the loose rules, which keep the numbers that it had. After a T there
// are no loose rules.
func (r *dateReader) readISO() (rest dateToken, ok bool) {
	if r.next.isSign() {
		sign := r.take()
		if !r.next.digits(6) {
			return sign, true
		}
		year := r.take().value
		if sign.is('-') {
			if year == 0 {
				return sign, true
			}
			year = -year
		}
		r.addDay(year)
	} else if r.next.digits(4) {
		r.addDay(r.take().value)
	} else {
		return r.take(), true
	}
	if r.skip('-') {
		if !r.next.two(1, 12) {
			return r.take(), true
		}
		r.addDay(r.take().value)
		if r.skip('-') {
			if !r.next.two(1, 31) {
				return r.take(), true
			}
			r.addDay(r.take().value)
		}
	}
	if r.next.kind != dateT {
		if r.next.kind != dateEnd {
			return r.take(), true
		}
		r.setZone(0)
		r.iso = true
		return dateToken{}, true
	}
	r.take()
	if !r.next.two(0, 24) {
		return dateToken{}, false
	}
	midnight := r.next.value == 24
	r.addTime(r.take().value)
	minute := func() bool {
		if !r.next.two(0, 59) || midnight && r.next.value > 0 {
			return false
		}
		r.addTime(r.take().value)
		return true
	}
	if !r.skip(':') || !minute() {
		return dateToken{}, false
	}
	if r.skip(':') {
		if !minute() {
			return dateToken{}, false
		}
		if r.skip('.') || r.skip(',') {
			if r.next.kind != dateNumber || midnight && r.next.value > 0 {
				return dateToken{}, false
			}
			r.addTime(r.take().milliseconds())
		}
	}
	if r.next.kind == dateZone && r.next.length == 1 {
		r.take()
		r.setZone(0)
	} else if r.next.isSign() {
		sign := r.take()
		var hours, minutes int
		if r.next.digits(4) {
			offset := r.take().value
			hours, minutes = offset/100, offset%100
		} else if r.next.digits(2) {
			hours = r.take().value
			if r.skip(':') {
				if !r.next.digits(2) {
					return dateToken{}, false
				}
				minutes = r.take().value
			}
		} else {
			return dateToken{}, false
		}
		if hours > 23 || minutes > 59 {
			return dateToken{}, false
		}
		r.sign = 1
		if sign.is('-') {
			r.sign = -1
		}
		r.setOffset(hours, minutes)
	}
	r.iso = true
	return dateToken{}, r.next.kind == dateEnd
}

// milliseconds reads the digits behind the point of the seconds.
func (t dateToken) milliseconds() int {
	value := t.value
	switch {
	case t.length == 1:
		return value * 100
	case t.length == 2:
		return value * 10
	}
	for length := min(t.length, 9); length > 3; length-- {
		value /= 10
	}
	return value
}

func (r *dateReader) readNumber(token dateToken) bool {
	n := token.value
	switch {
	case r.skip(':'):
		if r.skip(':') {
			if r.time > 0 {
				return false
			}
			r.addTime(n)
			return r.addTime(0)
		}
		if !r.addTime(n) {
			return false
		}
		r.skip('.')
		return true
	case r.expectsTime(n) && (r.next.is('.') || r.time == 2 && r.next.is(',')):
		r.take()
		if r.next.kind != dateNumber {
			return false
		}
		r.addTime(n)
		r.endTime(r.take().milliseconds())
		return true
	case r.hasHours && !r.hasMinutes && n < 60:
		r.minutes, r.hasMinutes = n, true
		return true
	case r.expectsTime(n):
		r.endTime(n)
		return r.next.kind == dateEnd || r.next.kind == dateSpace || r.next.isSign() || r.next.kind == dateZone && r.next.value == 0
	}
	// A point behind the number is skipped too.
	r.skip('.')
	if !r.addDay(n) {
		return false
	}
	r.skip('-')
	return true
}

// readOffset reads what follows a sign behind the time or "GMT".
func (r *dateReader) readOffset(sign dateToken) bool {
	r.sign = 1
	if sign.is('-') {
		r.sign = -1
	}
	var n, length int
	if r.next.kind == dateNumber {
		token := r.take()
		n, length = token.value, token.length
	}
	switch {
	case r.next.is(':'):
		r.hours, r.hasHours, r.minutes, r.hasMinutes = n, true, 0, false
		r.take()
	case length == 1 || length == 2:
		r.setOffset(n, 0)
	case length == 3 || length == 4:
		r.setOffset(n/100, n%100)
	default:
		return false
	}
	return true
}

func (r *dateReader) date() (date, bool) {
	var d date
	if r.day == 0 {
		return d, false
	}
	for r.day < len(r.days) {
		r.addDay(1)
	}
	isDay := func(n int) bool { return n >= 1 && n <= 31 }
	first, second, third := r.days[0], r.days[1], r.days[2]
	switch {
	case r.month == 0 && (r.iso || !isDay(first)):
		d.year, d.month, d.day = first, second, third
	case r.month == 0:
		d.month, d.day, d.year = first, second, third
	case !isDay(first):
		d.year, d.month, d.day = first, r.month, second
	default:
		d.day, d.month, d.year = first, r.month, second
	}
	if !r.iso {
		if d.year >= 0 && d.year < 50 {
			d.year += 2000
		} else if d.year >= 50 && d.year < 100 {
			d.year += 1900
		}
	}
	d.hour, d.min, d.sec, d.msec = r.times[0], r.times[1], r.times[2], r.times[3]
	if r.hasHalf {
		if d.hour > 12 {
			return d, false
		}
		d.hour = d.hour%12 + r.half
	}
	d.isLocal = r.sign == 0
	d.timeZoneOffset = r.sign * (r.hours*60 + r.minutes)
	return d, d.month >= 1 && d.month <= 12 && isDay(d.day)
}
