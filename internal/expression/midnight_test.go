package expression_test

import (
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// Where the clocks go from 23:59 to 01:00, a day begins at 01:00 and the one before
// ends at 23:59. The answers are Luxon's.
func TestADayWithoutMidnightBeginsWithItsFirstHour(t *testing.T) {
	t.Parallel()
	for call, want := range map[string]string{
		"DateTime.fromISO('2026-09-06T12:00:00', {zone: 'America/Santiago'}).startOf('day')":                     "2026-09-06T01:00:00.000-03:00",
		"DateTime.fromISO('2026-09-06T12:00:00', {zone: 'America/Santiago'}).endOf('day')":                       "2026-09-06T23:59:59.999-03:00",
		"DateTime.fromISO('2026-09-06T12:00:00', {zone: 'America/Santiago'}).startOf('week')":                    "2026-08-31T00:00:00.000-04:00",
		"DateTime.fromISO('2026-09-06T12:00:00', {zone: 'America/Santiago'}).endOf('week')":                      "2026-09-06T23:59:59.999-03:00",
		"DateTime.fromISO('2026-09-05T12:00:00', {zone: 'America/Santiago'}).endOf('day')":                       "2026-09-05T23:59:59.999-04:00",
		"DateTime.fromISO('2026-03-29T12:00:00', {zone: 'Asia/Beirut'}).startOf('week')":                         "2026-03-23T00:00:00.000+02:00",
		"DateTime.fromISO('2026-03-08T12:00:00', {zone: 'America/Havana'}).startOf('day')":                       "2026-03-08T01:00:00.000-04:00",
		"DateTime.fromISO('2026-02-11T12:00:00', {zone: 'Asia/Jakarta'}).endOf('quarter')":                       "2026-03-31T23:59:59.999+07:00",
		"DateTime.fromISO('2026-12-11T12:00:00', {zone: 'Asia/Jakarta'}).endOf('year')":                          "2026-12-31T23:59:59.999+07:00",
		"DateTime.fromISO('2026-12-11T12:00:00', {zone: 'Asia/Jakarta'}).endOf('month').plus({milliseconds: 1})": "2027-01-01T00:00:00.000+07:00",
	} {
		got, err := expression.Evaluate("{{ "+call+".toISO() }}", expression.Context{})
		if err != nil || got != want {
			t.Errorf("%s = %v, %v; want %s", call, got, err, want)
		}
	}
}
