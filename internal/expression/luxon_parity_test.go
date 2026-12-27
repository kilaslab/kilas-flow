package expression_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// luxonZones hold an offset with minutes in it, both hemispheres' clock
// changes, and a workflow that names no zone.
var luxonZones = []string{"", "Asia/Jakarta", "Asia/Kolkata", "America/New_York", "Europe/Berlin", "Australia/Sydney"}

// toDateTimeOnLuxon gives text the toDateTime of an expression, which Luxon
// doesn't have. n8n reads a pattern with fromFormat, so into the workflow's zone,
// and text without one in the offset it has.
const toDateTimeOnLuxon = `String.prototype.toDateTime = function (pattern) {
	return pattern ? DateTime.fromFormat(String(this), pattern) : DateTime.fromISO(String(this), { setZone: true });
};
`

// sameAsLuxon evaluates each source as an expression and as JavaScript on
// Luxon itself, the bundle the Code node runs, in the same zone. The two have
// to answer alike. A date Luxon calls invalid answers null; here it is an error.
func sameAsLuxon(t *testing.T, sources []string) {
	t.Helper()
	// One Code node may not be longer than 128 KiB.
	for len(sources) > 300 {
		sameAsLuxon(t, sources[:300])
		sources = sources[300:]
	}
	encoded, err := json.Marshal(sources)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var list []string
	for _, source := range sources {
		list = append(list, "() => "+source)
	}
	code := toDateTimeOnLuxon + "const sources = " + string(encoded) + "\nreturn [" + strings.Join(list, ",\n") + "].map((read, index) => ({ json: { source: sources[index], value: read() ?? null } }))"
	for _, zone := range luxonZones {
		result, err := jsrun.NewRunner(jsrun.Options{}).Run(context.Background(), jsrun.Task{Source: code, Roots: jsrun.Roots{Timezone: zone}})
		if err != nil {
			t.Fatalf("zone %q: Luxon: %v", zone, err)
		}
		if len(result.Items) != len(sources) {
			t.Fatalf("zone %q: Luxon answered %d of %d", zone, len(result.Items), len(sources))
		}
		for index, source := range sources {
			ctx := parityContext()
			ctx.Timezone = zone
			ctx.Now = time.Date(2026, 9, 5, 14, 30, 0, 0, time.UTC)
			got, err := expression.Evaluate("{{ "+source+" }}", ctx)
			if err != nil {
				got = nil
			}
			// Luxon writes UTC as Z where an expression writes +00:00.
			if text, ok := got.(string); ok && strings.HasSuffix(source, ".toISO()") {
				got = strings.Replace(text, "+00:00", "Z", 1)
			}
			if want := result.Items[index].JSON["value"]; got != want {
				t.Errorf("zone %q: %s = %#v (%v), Luxon has %#v", zone, source, got, err, want)
			}
		}
	}
}

// Every format token this package documents, on instants that show padding,
// noon and midnight, both sides of a clock change and an ISO week that belongs
// to the year before.
func TestFormatTokensAreLuxons(t *testing.T) {
	t.Parallel()

	tokens := []string{
		"y", "yy", "yyyy", "M", "MM", "MMM", "MMMM", "L", "LL", "LLL", "LLLL", "d", "dd", "E", "EEE", "EEEE", "c", "ccc", "cccc",
		"H", "HH", "h", "hh", "m", "mm", "s", "ss", "S", "SSS", "a", "Z", "ZZ", "ZZZ", "z", "q", "o", "ooo", "W", "WW", "kkkk", "X", "x",
		"D", "DD", "DDD", "DDDD", "T", "TT",
		"yyyy-MM-dd'T'HH:mm:ssZZ", "d. MMM. y", "'on' cccc",
	}
	var sources []string
	for _, millis := range []string{"1767229509007", "1772355600250", "1772953200000", "1782885600000", "1793512800000", "1798718399999"} {
		for _, token := range tokens {
			sources = append(sources, "DateTime.fromMillis("+millis+").setZone('Asia/Jakarta').toFormat("+quoted(token)+")",
				"DateTime.fromMillis("+millis+").setZone('America/New_York').toFormat("+quoted(token)+")",
				"DateTime.fromMillis("+millis+").setZone('Asia/Kolkata').toFormat("+quoted(token)+")")
		}
	}
	sameAsLuxon(t, sources)
}

// A text without an offset is a time on the workflow's own clock, or on the one
// the options name. Every reading is compared as the instant it stands for.
func TestTextWithoutAnOffsetIsReadInTheWorkflowsZone(t *testing.T) {
	t.Parallel()

	var sources []string
	for _, text := range []string{
		"2026-12-23", "20261223", "2026-12", "2026", "2026-W53-5", "2026W01", "2027-W53-1", "2026-357", "2026357", "2028-366", "2026-366",
		"2026-12-23T09", "2026-12-23T09:30", "2026-12-23T0930", "2026-12-23T09:30:15", "2026-12-23T09:30:15.5", "2026-12-23T09:30:15,250", "20261223T093015",
		"2026-12-23T24:00", "2026-12-23T24:01", "2026-12-23T23:60", "2026-02-30", "2026-13-01", "2026-12-23 09:30", "nonsense", "",
		// With one, the text says which moment it means.
		"2026-12-23T09:30Z", "2026-12-23T09:30:15.123+07:00", "2026-12-23T09:30-0530", "2026-12-23T09:30+07",
		// The hour a clock skips when it is put forward: New York, Berlin, Sydney.
		"2026-03-08T02:30", "2026-03-29T02:30", "2026-10-04T02:30", "2026-03-08T03:00", "2026-03-08T01:59",
	} {
		sources = append(sources, "DateTime.fromISO("+quoted(text)+").toMillis()")
		if text != "" && text != "nonsense" {
			sources = append(sources, "DateTime.fromISO("+quoted(text)+", {zone: 'America/New_York'}).toMillis()", "DateTime.fromISO("+quoted(text)+", {zone: 'utc'}).toMillis()")
		}
	}
	sameAsLuxon(t, sources)
}

// fromFormat reads a pattern as Luxon does, and refuses what Luxon refuses.
func TestFromFormatReadsWhatLuxonReads(t *testing.T) {
	t.Parallel()

	var sources []string
	for _, read := range [][2]string{
		{"2026-12-23 09:30", "yyyy-MM-dd HH:mm"}, {"23/12/2026", "dd/MM/yyyy"}, {"3/2/2026", "d/M/yyyy"}, {"3/2/2026", "dd/MM/yyyy"}, {"2026", "yyyy"}, {"2026-12", "yyyy-MM"},
		{"231226", "ddMMyy"}, {"01/02/60", "dd/MM/yy"}, {"01/02/61", "dd/MM/yy"}, {"01/02/2026", "dd/MM/yy"}, {"20261223093015250", "yyyyMMddHHmmssSSS"},
		{"2026-12-23 09:30:15.250", "yyyy-MM-dd HH:mm:ss.SSS"}, {"2026-12-23 09:30:15,007", "yyyy-MM-dd HH:mm:ss,SSS"}, {"2026-12-23 09:30:15.7", "yyyy-MM-dd HH:mm:ss.S"},
		{"23 Dec 2026", "d MMM yyyy"}, {"23 december 2026", "d MMMM yyyy"}, {"May 5, 2026", "MMMM d, yyyy"}, {"23 Des 2026", "d MMM yyyy"},
		{"2026-12-23 12:05 AM", "yyyy-MM-dd hh:mm a"}, {"2026-12-23 12:05 pm", "yyyy-MM-dd h:mm a"}, {"2026-12-23 7:05 PM", "yyyy-MM-dd h:mm a"},
		{"2026-12-23 09:30 +7", "yyyy-MM-dd HH:mm Z"}, {"2026-12-23 09:30 +07", "yyyy-MM-dd HH:mm Z"}, {"2026-12-23 09:30 +7:00", "yyyy-MM-dd HH:mm ZZ"}, {"2026-12-23 09:30 +07:00", "yyyy-MM-dd HH:mm ZZ"},
		{"2026-12-23 09:30 -0330", "yyyy-MM-dd HH:mm ZZZ"}, {"2026-12-23 09:30 +0700", "yyyy-MM-dd HH:mm ZZ"}, {"2026-12-23 09:30 +07:00", "yyyy-MM-dd HH:mm ZZZ"},
		{"2026-12-23T09:30", "yyyy-MM-dd'T'HH:mm"}, {"2026-02-30", "yyyy-MM-dd"}, {"2026-13-01", "yyyy-MM-dd"}, {"2026-12-23 24:00", "yyyy-MM-dd HH:mm"}, {"2026-12-23 25:00", "yyyy-MM-dd HH:mm"},
		{"2026-12-23 09:60", "yyyy-MM-dd HH:mm"}, {"2026-12-23 more", "yyyy-MM-dd"}, {"", "yyyy-MM-dd"},
		// The hour a clock skips when it is put forward.
		{"2026-03-08 02:30", "yyyy-MM-dd HH:mm"}, {"2026-03-29 02:30", "yyyy-MM-dd HH:mm"}, {"2026-10-04 02:30", "yyyy-MM-dd HH:mm"},
	} {
		sources = append(sources, "DateTime.fromFormat("+quoted(read[0])+", "+quoted(read[1])+").toMillis()", "DateTime.fromFormat("+quoted(read[0])+", "+quoted(read[1])+", {zone: 'Asia/Tokyo'}).toMillis()")
	}
	// A zone may be an offset, as text or as minutes.
	for _, zone := range []string{"'UTC+7'", "'utc-03:30'", "420", "-210", "0", "'utc'", "null", "undefined", "''", "'Mars/Base'"} {
		sources = append(sources, "DateTime.fromISO('2026-12-23T09:30', {zone: "+zone+"}).toMillis()")
		if zone != "''" {
			sources = append(sources, "DateTime.fromMillis(1766457000000).setZone("+zone+").toISO()")
		}
	}
	// The same clock in another zone, also in the hour that zone's clock skips.
	for _, options := range []string{"{keepLocalTime: true}", "{keepCalendarTime: true}", "{keepLocalTime: false}", "{}"} {
		for _, clock := range []string{"2026-02-01T00:30", "2026-03-08T02:30", "2026-07-15T23:59:59.999"} {
			sources = append(sources, "DateTime.fromISO('"+clock+"').setZone('America/New_York', "+options+").toISO()", "DateTime.fromISO('"+clock+"').setZone('Asia/Kolkata', "+options+").toMillis()")
		}
	}
	sameAsLuxon(t, sources)

	// What toFormat writes, fromFormat reads back.
	ctx := parityContext()
	ctx.Timezone = "Asia/Jakarta"
	for _, pattern := range []string{"yyyy-MM-dd Z", "d MMMM yyyy ZZ", "yyyyMMddHHmmssSSSZZZ", "yyyy-MM-dd'T'HH:mm:ss.SSSZZ", "dd LLL yy hh:mm:ss a"} {
		template := "{{ DateTime.fromFormat($now.toFormat(" + quoted(pattern) + "), " + quoted(pattern) + ").toFormat(" + quoted(pattern) + ") === $now.toFormat(" + quoted(pattern) + ") }}"
		if got := evaluateOne(t, template, ctx); got != true {
			t.Errorf("%s = %v", template, got)
		}
	}
	for template, want := range map[string]any{
		// What a pattern leaves out in front is today's.
		"{{ DateTime.fromFormat('09:30', 'HH:mm').toISODate() === $now.toISODate() }}":                 true,
		"{{ DateTime.fromFormat('23/12', 'dd/MM').toFormat('dd-MM HH:mm') }}":                          "23-12 00:00",
		"{{ DateTime.fromFormat('23/12', 'dd/MM').year === $now.year }}":                               true,
		"{{ '2026-12-23T09:30:15.250Z'.toDateTime(\"yyyy-MM-dd'T'HH:mm:ss.SSSZZ\").toUTC().toISO() }}": "2026-12-23T09:30:15.250+00:00",
		"{{ '2026-12-23 9:30:15.5'.toDateTime('yyyy-MM-dd HH:mm:ss').millisecond }}":                   float64(500),
		"{{ '2026-12-23T9:30:00Z'.toDateTime().toISO() }}":                                             "2026-12-23T09:30:00.000+00:00",
		"{{ '2026-12-23'.toDateTime({}).toISODate() }}":                                                "2026-12-23",
		"{{ $now.setZone('').toISO() === $now.toUTC().toISO() }}":                                      true,
	} {
		if got := evaluateOne(t, template, ctx); got != want {
			t.Errorf("Evaluate(%s) = %#v, want %#v", template, got, want)
		}
	}
	for _, template := range []string{
		"{{ ''.toDateTime('s') }}", "{{ '2026-12-23T09:30:00+99:00'.toDateTime() }}", "{{ '2026-12-23T09:30:00+24:00'.toDateTime() }}", "{{ DateTime.fromFormat('x', 'y'.repeat(100000)) }}",
	} {
		if got, err := expression.Evaluate(template, ctx); err == nil {
			t.Errorf("Evaluate(%s) = %#v, want an error", template, got)
		}
	}
}

// toDateTime reads text the same way, also with a space for the T, and is told
// what a number counts.
func TestToDateTimeReadsWhatItIsTold(t *testing.T) {
	t.Parallel()

	ctx := parityContext()
	ctx.Timezone = "Asia/Jakarta"
	for template, want := range map[string]any{
		"{{ '2026-12-23T09:30'.toDateTime().toISO() }}":                    "2026-12-23T09:30:00.000+07:00",
		"{{ '2026-12-23 09:30:00'.toDateTime().toISO() }}":                 "2026-12-23T09:30:00.000+07:00",
		"{{ '2026-12-23'.toDateTime().toISO() }}":                          "2026-12-23T00:00:00.000+07:00",
		"{{ '2026-12-23T09:30:00+01:00'.toDateTime().toISO() }}":           "2026-12-23T09:30:00.000+01:00",
		"{{ '23.12.2026'.toDateTime('dd.MM.yyyy').toISO() }}":              "2026-12-23T00:00:00.000+07:00",
		"{{ $today.diff('2020-01-01', 'days') > 0 }}":                      true,
		"{{ '2026-12-23'.toDateTime().diff('2026-12-22', 'hours') }}":      float64(24),
		"{{ (1766457000).toDateTime('s').toMillis() }}":                    float64(1766457000000),
		"{{ '1766457000'.toDateTime('s').toMillis() }}":                    float64(1766457000000),
		"{{ (1766457000123456).toDateTime('us').toMillis() }}":             float64(1766457000123),
		"{{ (45345.5).toDateTime('excel').setZone('Etc/UTC').toISO() }}":   "2024-02-23T12:00:00.000+00:00",
		"{{ (1766457000000).toDateTime('ms').toMillis() }}":                float64(1766457000000),
		"{{ (1766457000000).toDateTime().toMillis() }}":                    float64(1766457000000),
		"{{ $now.toDateTime('s').toMillis() === $now.toMillis() }}":        true,
		"{{ $json.missing?.toDateTime('s') ?? 'none' }}":                   "none",
		"{{ DateTime.fromISO('2026-12-23T09:30').toUTC().toISO() }}":       "2026-12-23T02:30:00.000+00:00",
		"{{ DateTime.fromISO('2026-12-23').toISODate() }}":                 "2026-12-23",
		"{{ DateTime.fromISO('2026-12-23').plus({days: 1}).toISODate() }}": "2026-12-24",
	} {
		if got := evaluateOne(t, template, ctx); got != want {
			t.Errorf("Evaluate(%s) = %#v, want %#v", template, got, want)
		}
	}
	for _, template := range []string{"{{ 'soon'.toDateTime('s') }}", "{{ (5).toDateTime('yyyy') }}", "{{ (1e300).toDateTime('s') }}", "{{ DateTime.fromISO('2026-12-23', {zone: 'Mars/Base'}) }}"} {
		if got, err := expression.Evaluate(template, ctx); err == nil {
			t.Errorf("Evaluate(%s) = %#v, want an error", template, got)
		}
	}
}

func quoted(text string) string {
	encoded, _ := json.Marshal(text)
	return string(encoded)
}

// Whatever a date is made from, it is on the workflow's clock, or on the one the
// options name. Only setZone keeps the offset a text came with.
func TestADateIsOnTheWorkflowsClock(t *testing.T) {
	t.Parallel()

	var sources []string
	for _, made := range []string{
		"DateTime.fromISO('2026-12-23T02:30:00Z')", "DateTime.fromISO('2026-07-04T23:30:00-05:00')", "DateTime.fromISO('2026-12-23')", "DateTime.fromISO('2026-12-23T09:30')",
		"DateTime.fromISO('2026-12-23T02:30:00Z', {zone: 'Asia/Tokyo'})", "DateTime.fromISO('2026-12-23T02:30:00Z', {zone: 'utc'})", "DateTime.fromISO('2026-12-23T02:30:00Z', {zone: 'default'})",
		"DateTime.fromISO('2026-12-23T09:30:00+05:30', {setZone: true})", "DateTime.fromISO('2026-12-23T09:30:00Z', {setZone: true})", "DateTime.fromISO('2026-12-23T09:30', {setZone: true})",
		"DateTime.fromISO('2026-12-23T09:30', {setZone: true, zone: 'Asia/Tokyo'})", "DateTime.fromISO('2026-12-23T09:30:00+05:30', {setZone: true, zone: 'Asia/Tokyo'})", "DateTime.fromISO('2026-12-23T02:30:00Z', {setZone: false})",
		"DateTime.fromMillis(1766457000123)", "DateTime.fromMillis(1783200600000)", "DateTime.fromMillis(1766457000123, {zone: 'America/New_York'})", "DateTime.fromMillis(0)",
		"DateTime.fromSeconds(1766457000)", "DateTime.fromSeconds(1766457000.5)", "DateTime.fromSeconds(1766457000, {zone: 'utc'})",
		"DateTime.fromFormat('2026-12-23 09:30 +07:00', 'yyyy-MM-dd HH:mm ZZ')", "DateTime.fromFormat('2026-12-23 09:30 +07:00', 'yyyy-MM-dd HH:mm ZZ', {setZone: true})", "DateTime.fromFormat('2026-12-23 09:30 -0330', 'yyyy-MM-dd HH:mm ZZZ', {zone: 'Asia/Tokyo'})",
		"DateTime.fromFormat('2026-12-23 09:30', 'yyyy-MM-dd HH:mm', {zone: 'Asia/Tokyo'})", "DateTime.fromFormat('2026-12-23 09:30', 'yyyy-MM-dd HH:mm')",
		// The days clocks change: New York, Berlin and Sydney, twice each.
		"DateTime.fromISO('2026-03-08T06:59:59Z')", "DateTime.fromISO('2026-03-08T07:00:00Z')", "DateTime.fromISO('2026-11-01T05:30:00Z')", "DateTime.fromISO('2026-11-01T06:30:00Z')",
		"DateTime.fromISO('2026-03-29T01:00:00Z')", "DateTime.fromISO('2026-10-25T00:30:00Z')", "DateTime.fromISO('2026-10-25T01:30:00Z')", "DateTime.fromISO('2026-04-04T16:30:00Z')", "DateTime.fromISO('2026-10-03T16:30:00Z')",
	} {
		for _, read := range []string{
			".toISO()", ".toFormat('yyyy-MM-dd HH:mm:ss.SSS ZZ')", ".zoneName", ".offset", ".hour", ".weekday", ".toISODate()", ".toMillis()", ".startOf('day').toISO()", ".endOf('month').toISO()",
			".plus({days: 1}).toISO()", ".plus({hours: 24}).toISO()", ".setZone('Asia/Jakarta').toISO()", ".setZone('Asia/Jakarta').hour", ".toUTC().toISO()",
		} {
			sources = append(sources, made+read)
		}
	}
	sameAsLuxon(t, sources)
}

// toDateTime keeps the offset of a text it reads by itself, and moves a text it
// is given a pattern for to the workflow's zone.
func TestToDateTimeReadsTextAsLuxonDoes(t *testing.T) {
	t.Parallel()

	var sources []string
	for _, call := range []string{
		"'2026-12-23T23:30:00+01:00'.toDateTime()", "'2026-12-23T23:30:00Z'.toDateTime()", "'2026-12-23T23:30'.toDateTime()", "'2026-12-23'.toDateTime()",
		"'2026-12-23 23:30 +01:00'.toDateTime('yyyy-MM-dd HH:mm ZZ')", "'2026-12-23 23:30 -0800'.toDateTime('yyyy-MM-dd HH:mm ZZZ')",
		"'23/12/2026 23:30 +9'.toDateTime('dd/MM/yyyy HH:mm Z')", "'2026-07-01 00:15 +00:00'.toDateTime('yyyy-MM-dd HH:mm ZZ')",
		"'23/12/2026'.toDateTime('dd/MM/yyyy')", "'2026-07-01 08:15'.toDateTime('yyyy-MM-dd HH:mm')",
	} {
		sources = append(sources, call+".toISO()", call+".toISODate()", call+".hour", call+".toMillis()")
	}
	sameAsLuxon(t, sources)
}

// What makes no date keeps its zone: $now, $today and a zone somebody set are
// as they were, and so is text with an offset under toDateTime without a
// pattern, which n8n leaves in it.
func TestWhatAlreadyHasAZoneKeepsIt(t *testing.T) {
	t.Parallel()

	ctx := dateContext()
	for template, want := range map[string]any{
		"{{ $now.toISO() }}":                                                        "2026-09-05T21:30:00.250+07:00",
		"{{ $today.toISO() }}":                                                      "2026-09-05T00:00:00.000+07:00",
		"{{ DateTime.now().toISO() }}":                                              "2026-09-05T21:30:00.250+07:00",
		"{{ DateTime.utc().toISO() }}":                                              "2026-09-05T14:30:00.250+00:00",
		"{{ $now.setZone('America/New_York').toISO() }}":                            "2026-09-05T10:30:00.250-04:00",
		"{{ $now.setZone('America/New_York').toDateTime().toISO() }}":               "2026-09-05T10:30:00.250-04:00",
		"{{ $json.at.toDateTime().toISO() }}":                                       "2026-09-05T14:30:00.250+00:00",
		"{{ $json.due.toDateTime().toISO() }}":                                      "2026-09-04T17:00:00.000+00:00",
		"{{ '2026-12-23T09:30:00+01:00'.toDateTime().hour }}":                       float64(9),
		"{{ '2026-12-23 23:30 +01:00'.toDateTime('yyyy-MM-dd HH:mm ZZ').toISO() }}": "2026-12-24T05:30:00.000+07:00",
		"{{ (1766457000000).toDateTime().toISO() }}":                                "2025-12-23T09:30:00.000+07:00",
		"{{ (1766457000).toDateTime('s').hour }}":                                   float64(9),
		"{{ DateTime.fromJSDate($json.at).toISO() }}":                               "2026-09-05T21:30:00.250+07:00",
		"{{ DateTime.fromMillis(1766457000000).toFormat('HH:mm') }}":                "09:30",
		"{{ DateTime.fromISO($json.due).toFormat('dd LLL yyyy HH:mm') }}":           "05 Sep 2026 00:00",
		"{{ DateTime.fromISO($json.due).toISODate() }}":                             "2026-09-05",
		"{{ DateTime.fromISO($json.due) }}":                                         time.Date(2026, 9, 5, 0, 0, 0, 0, mustZone(t, "Asia/Jakarta")),
		"{{ DateTime.fromMillis(1766457000000).toMillis() === 1766457000000 }}":     true,
		// "Never" in many an API. Jakarta's year 10000 could not be saved as JSON.
		"{{ DateTime.fromISO('9999-12-31T23:59:59Z').toISO() }}": "9999-12-31T23:59:59.000+00:00",
		"{{ (253402300799000).toDateTime().toISO() }}":           "9999-12-31T23:59:59.000+00:00",
	} {
		got := evaluateOne(t, template, ctx)
		if at, ok := want.(time.Time); ok {
			if read, isTime := got.(time.Time); !isTime || !read.Equal(at) || read.Format(time.RFC3339) != at.Format(time.RFC3339) {
				t.Errorf("Evaluate(%s) = %v, want %v", template, got, at)
			}
			continue
		}
		if got != want {
			t.Errorf("Evaluate(%s) = %#v, want %#v", template, got, want)
		}
	}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%s) error = %v", name, err)
	}
	return zone
}

// A month is not a number of days: from the 31st it ends on a shorter month's
// last day, and a duration's largest unit goes first however it is written.
func TestDatesMoveAsLuxonMovesThem(t *testing.T) {
	t.Parallel()

	durations := []string{
		"{ months: 1 }", "{ months: 13 }", "{ quarters: 1 }", "{ years: 1 }", "{ years: 1, months: 1 }", "{ weeks: 1 }", "{ days: 40 }",
		"{ days: 1, months: 1 }", "{ hours: 5, days: 1, months: 1 }", "{ minutes: 90 }", "{ hours: 24 }", "{ months: 0 }",
	}
	var sources []string
	for _, start := range []string{"2026-01-31T09:30", "2026-03-31T23:59", "2028-02-29T00:00", "2026-12-31T12:00", "2026-03-28T02:30", "2026-10-24T02:30", "2026-08-15T08:00"} {
		for _, duration := range durations {
			for _, move := range []string{"plus", "minus"} {
				sources = append(sources, "DateTime.fromISO("+quoted(start)+")."+move+"("+duration+").toISO()")
			}
		}
	}
	sameAsLuxon(t, sources)
}
