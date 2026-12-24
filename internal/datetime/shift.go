package datetime

import "time"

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
