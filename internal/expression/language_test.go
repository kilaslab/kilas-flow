package expression_test

import (
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

func TestADateInIndonesian(t *testing.T) {
	t.Parallel()
	const at = "DateTime.fromISO('2026-08-03T13:05:09', { zone: 'Asia/Jakarta' })"
	for written, want := range map[string]any{
		".setLocale('id').toFormat('cccc, d MMMM yyyy')":                          "Senin, 3 Agustus 2026",
		".setLocale('id-ID').format('ccc d MMM')":                                 "Sen 3 Agu",
		".toFormat('cccc, d MMMM yyyy', { locale: 'id' })":                        "Senin, 3 Agustus 2026",
		".format('EEEE', { locale: 'id' })":                                       "Senin",
		".setLocale('id').toFormat('MMMM', { locale: 'en' })":                     "August",
		".toFormat('MMMM', {})":                                                   "August",
		".toFormat('MMMM', { locale: $json.gone })":                               "August",
		".setLocale('id').toFormat('DDDD')":                                       "Senin, 3 Agustus 2026",
		".setLocale('id').toFormat(\"'August' MMMM\")":                            "August Agustus",
		".setLocale('id').plus({ months: 2 }).toFormat('MMMM')":                   "Oktober",
		".setLocale('id').minus(1, 'day').startOf('month').toFormat('cccc MMMM')": "Sabtu Agustus",
		".setLocale('id').endOf('year').toUTC().toFormat('MMMM')":                 "Desember",
		".setLocale('id').setZone('UTC').plusDays(1).toFormat('cccc')":            "Selasa",
		".setLocale('id').monthLong":                                              "Agustus",
		".setLocale('id').monthShort":                                             "Agu",
		".setLocale('id').weekdayLong":                                            "Senin",
		".setLocale('id').weekdayShort":                                           "Sen",
		".setLocale('id').locale":                                                 "id",
		".locale":                                                                 "en-US",
		".setLocale('id').toISO()":                                                "2026-08-03T13:05:09.000+07:00",
		".toFormat('cccc, d MMMM yyyy')":                                          "Monday, 3 August 2026",
	} {
		if got, err := expression.Evaluate("{{ "+at+written+" }}", expression.Context{JSON: map[string]any{}}); err != nil || got != want {
			t.Errorf("%s = %v, %v, want %v", written, got, err, want)
		}
	}
	for written, want := range map[string]string{
		".setLocale('de')": "dates are written in 'en' and 'id' here, not in \"de\"", ".toFormat('MMMM', { locale: 'fr' })": "toFormat(): dates are written in",
		".setLocale(5)": "a language is a text", ".setLocale('id').toLocaleString()": "writes dates in English only",
	} {
		if got, err := expression.Evaluate("{{ "+at+written+" }}", expression.Context{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v, %v, want %s", written, got, err, want)
		}
	}
	// The language is no part of the moment.
	if got, err := expression.Evaluate("{{ "+at+" == "+at+".setLocale('id') }} {{ "+at+".setLocale('id') >= "+at+" }}", expression.Context{}); err != nil || got != "true true" {
		t.Errorf("compared = %v, %v", got, err)
	}
	// Nor does the next step get it, on the live value or from storage.
	item, err := expression.Evaluate("{{ {at: "+at+".setLocale('id')} }}", expression.Context{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := expression.Evaluate("{{ $json.at.toDateTime().toFormat('MMMM') }}", expression.Context{JSON: item.(map[string]any)}); err != nil || got != "August" {
		t.Errorf("in the next step = %v, %v, want August", got, err)
	}
}
