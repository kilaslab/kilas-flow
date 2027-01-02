package datetime

import "time"

// Midnight is when a day begins in a zone. In some, such as Chile, Cuba, Lebanon and
// Egypt, the clocks go from 23:59 to 01:00 on one day of the year: it begins at 01:00
// then. time.Date gives 23:00 of the day before, which is another day.
func Midnight(year int, month time.Month, day int, location *time.Location) time.Time {
	at := time.Date(year, month, day, 0, 0, 0, 0, location)
	if at.Hour() < 12 {
		return at
	}
	return at.Add(24*time.Hour - time.Duration(at.Hour())*time.Hour - time.Duration(at.Minute())*time.Minute)
}
