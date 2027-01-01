package expression_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// The values below are what n8n 2.50 gave for the same expressions. Each of
// them used to be another value here, or null, without an error.
func TestExpressionsGiveWhatTheyGiveInN8n(t *testing.T) {
	t.Parallel()

	ctx := parityContext()
	ctx.Timezone = "Asia/Jakarta"
	for template, want := range map[string]any{
		// A difference read by its unit, which is how Luxon hands it out.
		"{{ DateTime.fromISO('2026-03-15T12:00').diff(DateTime.fromISO('2026-03-14'), 'days').days }}":             1.5,
		"{{ Math.floor(DateTime.fromISO('2026-03-15T12:00').diff(DateTime.fromISO('2026-03-14'), 'days').days) }}": 1.0,
		"{{ $now.diff($now.minus({days: 3}), 'days').days > 2 }}":                                                  true,
		"{{ DateTime.fromISO('2026-03-15').diff(DateTime.fromISO('2026-03-14')).milliseconds }}":                   86400000.0,
		// Asked in one unit, another one of it is zero.
		"{{ DateTime.fromISO('2026-03-15').diff(DateTime.fromISO('2026-03-14')).days }}":          0.0,
		"{{ DateTime.fromISO('2026-03-15').diff(DateTime.fromISO('2026-03-14'), 'days').hours }}": 0.0,
		// Months and years are counted on the calendar.
		"{{ DateTime.fromISO('2026-02-15').diff(DateTime.fromISO('2026-01-15'), 'months').months }}":               1.0,
		"{{ DateTime.fromISO('2026-01-15').diff(DateTime.fromISO('2026-02-15'), 'months').months }}":               -1.0,
		"{{ Math.floor(DateTime.fromISO('2026-12-26').diff(DateTime.fromISO('1990-12-27'), 'years').years) }}":     35.0,
		"{{ DateTime.fromISO('2026-12-26').diff(DateTime.fromISO('1990-12-26'), 'years').years }}":                 36.0,
		"{{ DateTime.fromISO('2026-03-15T12:00').diff(DateTime.fromISO('2026-01-31'), ['months', 'days']).days }}": 15.5,
		"{{ DateTime.fromISO('2026-03-15T12:00').diff(DateTime.fromISO('2026-01-31'), ['days', 'months']).toObject() }}": map[string]any{
			"months": 1.0, "days": 15.5},

		"{{ DateTime.fromISO('2026-12-31').quarter }}":      4.0,
		"{{ DateTime.fromISO('2027-01-01').weekNumber }}":   53.0,
		"{{ DateTime.fromISO('2027-01-01').weekYear }}":     2026.0,
		"{{ DateTime.fromISO('2024-12-31').ordinal }}":      366.0,
		"{{ DateTime.fromISO('2024-02-01').daysInMonth }}":  29.0,
		"{{ DateTime.fromISO('2026-09-09').daysInYear }}":   365.0,
		"{{ DateTime.fromISO('2024-02-01').isInLeapYear }}": true,
		"{{ DateTime.fromISO('2026-09-09').monthLong }}":    "September",
		"{{ DateTime.fromISO('2026-09-09').monthShort }}":   "Sep",
		"{{ DateTime.fromISO('2026-09-09').weekdayLong }}":  "Wednesday",
		"{{ DateTime.fromISO('2026-09-09').weekdayShort }}": "Wed",
		"{{ DateTime.fromISO('2026-01-01').ts }}":           1767200400000.0,
		"{{ $now.zone.name }}":                              "Asia/Jakarta",

		// Half a unit is not lost.
		"{{ DateTime.fromISO('2026-01-31T10:00').plus({days: 1.5}).toISO() }}":     "2026-02-01T22:00:00.000+07:00",
		"{{ DateTime.fromISO('2026-01-31T10:00').minus(1.5, 'weeks').toISO() }}":   "2026-01-20T22:00:00.000+07:00",
		"{{ DateTime.fromISO('2026-01-31T10:00').plus({months: -1.5}).toISO() }}":  "2025-12-16T10:00:00.000+07:00",
		"{{ DateTime.fromISO('2026-01-31T10:00').plus({quarters: 1.5}).toISO() }}": "2026-06-14T22:00:00.000+07:00",
		"{{ DateTime.fromISO('2026-01-31T10:00').plus({years: 0.25}).toISO() }}":   "2026-05-02T16:00:00.000+07:00",

		// Nor is what a float cannot say to the last digit.
		"{{ DateTime.fromISO('2026-01-31T10:00').plus({days: 2.3}).toISO() }}":  "2026-02-02T17:12:00.000+07:00",
		"{{ DateTime.fromISO('2026-01-31T10:00').plus(2.3, 'hours').toISO() }}": "2026-01-31T12:18:00.000+07:00",

		"{{ 'false'.toBoolean() }}": false,
		"{{ 'FALSE'.toBoolean() }}": false,
		"{{ '0'.toBoolean() }}":     false,
		"{{ 'No'.toBoolean() }}":    false,
		"{{ ''.toBoolean() }}":      false,
		"{{ 'off'.toBoolean() }}":   true,
		"{{ 'yes'.toBoolean() }}":   true,
		"{{ (0).toBoolean() }}":     false,

		"{{ [1, [2, [3, [4]]]].flat(2) }}": []any{1.0, 2.0, 3.0, []any{4.0}},
		"{{ [1, [2, [3, [4]]]].flat(9) }}": []any{1.0, 2.0, 3.0, 4.0},
		"{{ [1, [2]].flat(0) }}":           []any{1.0, []any{2.0}},

		"{{ [1, null, undefined, '', [null, 2]].join('-') }}": "1----,2",
		"x{{ [1, null, 2] }}y":                                "x1,,2y",
	} {
		if got := evaluateOne(t, template, ctx); !reflect.DeepEqual(got, want) {
			t.Errorf("Evaluate(%s) = %#v, want %#v", template, got, want)
		}
	}
	split := evaluateOne(t, "{{ DateTime.fromISO('2026-03-14').diff(DateTime.fromISO('2026-03-15'), ['months', 'days']) }}", ctx)
	if written, _ := json.Marshal(split); string(written) != `{"days":-1,"months":0}` {
		t.Errorf("a difference of a day before = %s, want no negative zero in it", written)
	}
	if got, err := expression.Evaluate("{{ $now.diff($today, ['days', 'moons']) }}", ctx); err == nil {
		t.Errorf("a unit nobody knows gave %#v, want an error", got)
	}
}

// Dates far apart are counted without walking there.
func TestADifferenceOverAgesIsQuick(t *testing.T) {
	t.Parallel()
	for template, want := range map[string]any{
		"{{ DateTime.fromISO('9999-01-01').diff(DateTime.fromISO('0001-01-01'), 'days').days }}":   3651694.0,
		"{{ DateTime.fromISO('9999-01-01').diff(DateTime.fromISO('0001-01-01'), 'years').years }}": 9998.0,
	} {
		if got := evaluateOne(t, template, parityContext()); got != want {
			t.Errorf("Evaluate(%s) = %#v, want %#v", template, got, want)
		}
	}
}

// A part without a value is left out, as in Luxon. It led to the year 1734.
func TestADateIsNotMovedByNothing(t *testing.T) {
	const at = "DateTime.fromISO('2026-01-31T10:00', { zone: 'UTC' })"
	for moved, want := range map[string]string{
		".plus({ days: $json.gone })": "2026-01-31T10:00:00.000+00:00", ".plus({ days: null, hours: 1 })": "2026-01-31T11:00:00.000+00:00",
		".minus({ months: undefined })": "2026-01-31T10:00:00.000+00:00", ".plus($json.gone, 'days')": "2026-01-31T10:00:00.000+00:00",
		".plus({ hours: 2628000 })": "2325-11-20T10:00:00.000+00:00",
	} {
		if got, err := expression.Evaluate("{{ "+at+moved+".toISO() }}", expression.Context{JSON: map[string]any{}}); err != nil || got != want {
			t.Errorf("%s = %v, %v, want %s", moved, got, err, want)
		}
	}
	for _, moved := range []string{".plus({ days: 'abc' })", ".plus({ months: 1e18 })", ".minus({ days: 1e18 })", ".plus({ milliseconds: 1e300 })", ".plus({ years: 300000 })", ".plusDays(1e18)", ".plus('abc', 'days')"} {
		if got, err := expression.Evaluate("{{ "+at+moved+" }}", expression.Context{}); err == nil || !strings.Contains(err.Error(), "needs a number that leads to a date") {
			t.Errorf("%s = %v, %v, want it refused", moved, got, err)
		}
	}
}
