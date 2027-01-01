package datetime

import (
	"math"
	"time"
)

// AddMonths moves an instant by calendar months and keeps its day and its time
// on the clock. Where the month is too short for the day it is the month's
// last one, as Luxon has it: a month after 31 January is the end of February,
// not the third of March that time.Time.AddDate makes of it. A year is twelve
// months, which gives 29 February the 28th a year later.
func AddMonths(at time.Time, months int) time.Time {
	year, month, day := at.Date()
	first := time.Date(year, month+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	hour, minute, second := at.Clock()

	return time.Date(first.Year(), first.Month(), min(day, last), hour, minute, second, at.Nanosecond(), at.Location())
}

// maxMillis is how far from 1970 a date can be, in JavaScript and so in Luxon: the year
// 275760, and as far back.
const maxMillis = 8.64e15

// Move adds calendar months, then days, then a length of time in nanoseconds. It answers
// false where that is no date a program can hold, or an amount that is no number.
func Move(at time.Time, months, days, clock float64) (time.Time, bool) {
	// Compared this way round, so that NaN is refused as well. Past these a whole number
	// or a time.Duration would run over and give some other date.
	if !(math.Abs(months) <= 1e7 && math.Abs(days) <= 1e9 && math.Abs(clock) <= 2*maxMillis*1e6) {
		return time.Time{}, false
	}
	// A date that stays where it is keeps its offset: worked out again, the hour a clock
	// runs through twice would be the first of the two.
	if months != 0 {
		at = AddMonths(at, int(months))
	}
	if days != 0 {
		at = at.AddDate(0, 0, int(days))
	}
	if clock != 0 {
		seconds := math.Trunc(clock / 1e9)
		at = time.Unix(at.Unix()+int64(seconds), int64(at.Nanosecond())+int64(clock-seconds*1e9)).In(at.Location())
	}
	if moved := at.UnixMilli(); at.Year() > 300000 || at.Year() < -300000 || moved > maxMillis || moved < -maxMillis {
		return time.Time{}, false
	}
	return at, true
}
