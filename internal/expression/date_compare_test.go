package expression_test

import (
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func dateContext() expression.Context {
	ctx := parityContext()
	ctx.Timezone = "Asia/Jakarta"
	ctx.Now = time.Date(2026, 9, 5, 14, 30, 0, 250*int(time.Millisecond), time.UTC)
	ctx.JSON["due"] = "2026-09-04T17:00:00Z"
	// A lone date a node wrote in this run is still a time.Time in the item.
	ctx.JSON["at"] = time.Date(2026, 9, 5, 14, 30, 0, 250*int(time.Millisecond), time.UTC)
	ctx.JSON["dates"] = []any{
		time.Date(2026, 9, 9, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC),
	}
	return ctx
}

// TestDatesCompareByTheirInstant is JavaScript's valueOf: a date in a
// comparison is its milliseconds. Every one of the ordered comparisons was
// false, without an error, and an IF built on one took the wrong branch.
//
// What JavaScript gives for these is held by
// TestDatesCompareInTheCodeNodeAsInAnExpression in internal/jsrun, which runs
// the same comparisons on Luxon itself.
func TestDatesCompareByTheirInstant(t *testing.T) {
	t.Parallel()

	for template, want := range map[string]any{
		"{{ $now > $today }}":  true,
		"{{ $now >= $today }}": true,
		"{{ $now < $today }}":  false,
		"{{ $now <= $today }}": false,
		"{{ $today < $now }}":  true,
		"{{ $now >= $now }}":   true,
		"{{ $now <= $now }}":   true,
		"{{ $now > $now }}":    false,

		// Every way the language makes a date.
		"{{ $now.plus({days: 1}) > $now }}":                                           true,
		"{{ $now.minus(1, 'hour') < $now }}":                                          true,
		"{{ $now.plusDays(1) > $now }}":                                               true,
		"{{ $now.startOf('month') < $today }}":                                        true,
		"{{ $now.endOf('day') > $now }}":                                              true,
		"{{ DateTime.now() >= $now }}":                                                true,
		"{{ DateTime.utc() > $today }}":                                               true,
		"{{ DateTime.fromISO('2026-01-02') < DateTime.fromISO('2026-01-03') }}":       true,
		"{{ DateTime.fromMillis(0) < DateTime.fromSeconds(1) }}":                      true,
		"{{ DateTime.fromFormat('31/12/2026', 'dd/MM/yyyy') > $now }}":                true,
		"{{ $json.due.toDateTime() < $now }}":                                         true,
		"{{ $json.due.toDateTime() >= $today }}":                                      true,
		"{{ $json.at >= $now }}":                                                      true,
		"{{ $json.at > $today }}":                                                     true,
		"{{ $now.toJSDate() > $today.toJSDate() }}":                                   true,
		"{{ $json.dates.filter(d => d > $now.plusDays(2)).length }}":                  float64(1),
		"{{ $json.dates.sort((a, b) => a - b)[0].day }}":                              float64(7),
		"{{ $now > $today ? 'later' : 'earlier' }}":                                   "later",
		"{{ $today.setZone('America/New_York') < $now.setZone('Pacific/Auckland') }}": true,

		// A date against a number, and against text.
		"{{ $now > 0 }}":                      true,
		"{{ $now > $today.toMillis() }}":      true,
		"{{ $now.toMillis() <= $now }}":       true,
		"{{ $now > '1000' }}":                 true,
		"{{ $now > '2020-01-01T00:00:00Z' }}": false,
		"{{ $now < '2020-01-01T00:00:00Z' }}": false,
		"{{ $now > $json.missing }}":          false,
		"{{ $now < $json.missing }}":          false,
		"{{ $now > null }}":                   true,

		// Arithmetic.
		"{{ $now - $today }}":                            float64(21*3600*1000 + 30*60*1000 + 250),
		"{{ $today - $now < 0 }}":                        true,
		"{{ ($now - $now.minusDays(3)) / 86400000 }}":    float64(3),
		"{{ $now + 1000 - $now }}":                       float64(1000),
		"{{ -$now < 0 }}":                                true,
		"{{ +$now - $now.toMillis() }}":                  float64(0),
		"{{ Number($now) - $now.toMillis() }}":           float64(0),
		"{{ Math.max($today, $now) - $now.toMillis() }}": float64(0),
		"{{ 'at ' + $today }}":                           "at 2026-09-05T00:00:00.000+07:00",
		"{{ $today + ' is the day' }}":                   "2026-09-05T00:00:00.000+07:00 is the day",
	} {
		if got := evaluateOne(t, template, dateContext()); !sameValue(got, want) {
			t.Errorf("Evaluate(%s) = %#v, want %#v", template, got, want)
		}
	}
}

// TestDatesAreEqualOnlyToThemselves is the other half of JavaScript's rule:
// `==` between two objects asks whether they are one object, so two dates made
// separately differ even at the same instant, while `$now` is one date for a
// whole evaluation. Against a number or text a date is its milliseconds.
func TestDatesAreEqualOnlyToThemselves(t *testing.T) {
	t.Parallel()

	for template, want := range map[string]bool{
		"{{ $now === $now }}":                  true,
		"{{ $now == $now }}":                   true,
		"{{ $today === $today }}":              true,
		"{{ $now != $now }}":                   false,
		"{{ $now === $today }}":                false,
		"{{ $now === $now.plus(0) }}":          false,
		"{{ $today == $now.startOf('day') }}":  false,
		"{{ $today !== $now.startOf('day') }}": true,
		"{{ DateTime.fromISO('2026-01-02') == DateTime.fromISO('2026-01-02') }}": false,
		"{{ $today.toMillis() === $now.startOf('day').toMillis() }}":             true,
		"{{ $today <= $now.startOf('day') && $today >= $now.startOf('day') }}":   true,
		"{{ $now == $now.toMillis() }}":                                          true,
		"{{ $now === $now.toMillis() }}":                                         false,
		"{{ $now == $now.toMillis().toString() }}":                               true,
		"{{ $today == $today.toISO() }}":                                         false,
		"{{ $today != $today.toISO() }}":                                         true,
		"{{ $today == '2026-09-05' }}":                                           false,
		"{{ $now == null }}":                                                     false,
		"{{ $now == true }}":                                                     false,
		"{{ [$today, $now].includes($now) }}":                                    true,
		"{{ [$today].includes($now.startOf('day')) }}":                           false,
	} {
		if got := evaluateOne(t, template, dateContext()); got != want {
			t.Errorf("Evaluate(%s) = %#v, want %v", template, got, want)
		}
	}

	// unique() is n8n's extension, not JavaScript's, and it is about values:
	// a list of dates still loses the day that is in it twice.
	if got := evaluateOne(t, "{{ [$today, $now.startOf('day'), $now].unique().length }}", dateContext()); got != float64(2) {
		t.Errorf("unique() kept %#v dates, want 2", got)
	}
}

// Nothing pins the clock in a run, so without Resolve and Evaluate doing it
// `$now` was another instant at each read: `$now === $now` was false, and two
// fields of one node could disagree about the time.
func TestTheClockStandsStillWithinOneParameterTree(t *testing.T) {
	t.Parallel()

	ctx := parityContext()
	expr := func(body string) map[string]any { return map[string]any{"mode": "expression", "value": body} }
	parameters := map[string]any{"same": expr("{{ $now === $now }}")}
	for _, key := range []string{"a", "b", "c", "d", "e"} {
		parameters[key] = expr("{{ $now }}")
	}
	for range 200 {
		resolved, err := expression.Resolve(parameters, ctx)
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		if resolved["same"] != true {
			t.Fatalf("$now === $now = %#v, want true", resolved["same"])
		}
		first := resolved["a"].(time.Time)
		for _, key := range []string{"b", "c", "d", "e"} {
			if !resolved[key].(time.Time).Equal(first) {
				t.Fatalf("$now is %v in one field and %v in another", first, resolved[key])
			}
		}
		if lone := evaluateOne(t, "{{ $now === $now }}", ctx); lone != true {
			t.Fatalf("Evaluate($now === $now) = %#v, want true", lone)
		}
	}
	filled, err := expression.FillSlots("{{ $now === $now }}", true, nil, ctx)
	if err != nil || filled != "true" {
		t.Errorf("FillSlots($now === $now) = %q, %v, want true", filled, err)
	}
	if first := evaluateOne(t, "{{ $now }}", ctx).(time.Time); time.Since(first) > time.Minute {
		t.Errorf("$now = %v, want the present", first)
	}
}

// A function that takes a count is not given a date's milliseconds as one.
func TestADateIsNotACount(t *testing.T) {
	t.Parallel()

	for _, template := range []string{
		"{{ $now.plusDays($today) }}", "{{ DateTime.fromSeconds($now) }}", "{{ DateTime.fromMillis($now) }}", "{{ $now.toFixed(0) }}",
	} {
		if value, err := expression.Evaluate(template, dateContext()); err == nil {
			t.Errorf("Evaluate(%s) = %#v, want an error", template, value)
		}
	}
}

// `$now` is one date for the evaluation it is read in and no longer: a node
// that kept it in an object hands on a date, not the next node's `$now`.
func TestADateKeptInAnObjectIsNotTheNextNodesNow(t *testing.T) {
	t.Parallel()

	ctx := dateContext()
	ctx.JSON["kept"] = evaluateOne(t, "{{ {at: $now} }}", ctx)
	ctx.Now = ctx.Now.Add(time.Hour)
	for template, want := range map[string]bool{
		"{{ $json.kept.at === $now }}": false,
		"{{ $json.kept.at == $now }}":  false,
		"{{ $json.kept.at < $now }}":   true,
		"{{ $json.kept.at > $today }}": true,
	} {
		if got := evaluateOne(t, template, ctx); got != want {
			t.Errorf("Evaluate(%s) = %#v, want %v", template, got, want)
		}
	}
}
