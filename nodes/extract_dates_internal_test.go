package nodes

import "testing"

func TestReadDateFormat(t *testing.T) {
	day, clock, both := dateFormat{day: true}, dateFormat{clock: true}, dateFormat{day: true, clock: true}
	for code, want := range map[string]dateFormat{
		"yyyy-mm-dd": day, "d/m/yyyy": day, "mmm yyyy": day, "mmmm": day, `[$-421]dd\ mmmm\ yyyy;@`: day, "DD/MM/YYYY": day,
		"yyyy-mm-dd hh:mm": both, `m/d/yy\ h:mm\ AM/PM`: both,
		"h:mm": clock, "mm:ss": clock, "[h]:mm:ss": {clock: true, elapsed: true}, "[mm]:ss": {clock: true, elapsed: true},
		"General": {}, "0.00": {}, "#,##0": {}, "0%": {}, "0.00E+00": {}, "@": {}, "": {},
		`"Rp"#,##0`: {}, `"days "0`: {}, `[$Rp-421]#,##0`: {}, `[Red]0;[Blue]-0`: {}, `0\d`: {}, `0_d`: {}, `0;"d"`: {}, `0;yyyy`: {},
		`"open`: {}, "[open": {},
	} {
		if got := readDateFormat(code); got != want {
			t.Errorf("format %q reads as %+v, want %+v", code, got, want)
		}
	}
}

func TestISOOfSerial(t *testing.T) {
	day, clock, both, elapsed := dateFormat{day: true}, dateFormat{clock: true}, dateFormat{day: true, clock: true}, dateFormat{clock: true, elapsed: true}
	for _, test := range []struct {
		serial   float64
		format   dateFormat
		from1904 bool
		want     string // "" stays a number
	}{
		{46054, day, false, "2026-02-01"}, {46054.395833333336, both, false, "2026-02-01T09:30:00"}, {46054, both, false, "2026-02-01T00:00:00"},
		{46054.395833333336, day, false, "2026-02-01T09:30:00"}, // the format hides the time, the file has it
		{0.395833333333333, clock, false, "09:30:00"}, {46054.5, clock, false, "2026-02-01T12:00:00"}, {0, clock, false, "00:00:00"},
		{46054.99999999999, both, false, "2026-02-02T00:00:00"}, {0.00001158564815, clock, false, "00:00:01.001"},
		{1, day, false, "1900-01-01"}, {59, day, false, "1900-02-28"}, {61, day, false, "1900-03-01"}, {2958465, day, false, "9999-12-31"},
		{44592, day, true, "2026-02-01"}, {0, day, true, "1904-01-01"},
		{46054, dateFormat{}, false, ""}, {0, day, false, ""}, {-1, day, false, ""}, {2958466, day, false, ""}, {1.5, elapsed, false, ""}, {0.5, elapsed, false, "12:00:00"},
	} {
		got, isDate := isoOfSerial(test.serial, test.format, test.from1904)
		if got != test.want || isDate != (test.want != "") {
			t.Errorf("%v with %+v (1904: %v) = %q, %v, want %q", test.serial, test.format, test.from1904, got, isDate, test.want)
		}
	}
}
