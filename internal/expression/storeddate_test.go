package expression_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// A data table hands its dates on as times, and what stores the item makes
// texts of them. An expression answers the same for both.
func TestAnItemsDateReadsLikeItsText(t *testing.T) {
	t.Parallel()
	live := map[string]any{"at": time.Date(2026, 1, 31, 17, 30, 0, 0, time.UTC)}
	encoded, err := json.Marshal(live)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(encoded, &stored); err != nil {
		t.Fatal(err)
	}
	for source, want := range map[string]any{
		"{{ $json.at.split('T')[0] }}":                         "2026-01-31",
		"{{ $json.at.slice(0, 10) }}":                          "2026-01-31",
		"{{ $json.at.substring(0, 7) }}":                       "2026-01",
		"{{ $json.at.replace('T', ' ') }}":                     "2026-01-31 17:30:00Z",
		"{{ $json.at.includes('2026-01') }}":                   true,
		"{{ $json.at.length }}":                                float64(20),
		"{{ $json.at['length'] }}":                             float64(20),
		"{{ $json.at[3] + $json.at['0'] }}":                    "62",
		"{{ $json.at.at(-1) }}":                                "Z",
		"{{ $json.at.concat(' UTC') }}":                        "2026-01-31T17:30:00Z UTC",
		"{{ $json.at.startsWith('2026') }}":                    true,
		"{{ $json.at.indexOf('T') }}":                          float64(10),
		"{{ DateTime.fromISO($json.at).toISODate() }}":         "2026-02-01",
		"{{ new Date(Date.parse($json.at)).getDate() }}":       float64(1),
		"{{ $json.at == '2026-01-31T17:30:00Z' }}":             true,
		"{{ $json.at === '2026-01-31T17:30:00Z' }}":            true,
		"{{ $json.at !== '2026-01-31T17:30:00Z' }}":            false,
		"{{ $json.at != '2026-02-01' }}":                       true,
		"{{ $json.at > '2026-01-31' }}":                        true,
		"{{ '2026-02-01' > $json.at }}":                        true,
		"{{ $json.at >= '2026-02-01' }}":                       false,
		"{{ $json.at.toDateTime().toFormat('dd MMM HH:mm') }}": "31 Jan 17:30",
	} {
		for form, item := range map[string]map[string]any{"a time": live, "its text": stored} {
			got, err := expression.Evaluate(source, expression.Context{JSON: item, Timezone: "Asia/Jakarta"})
			if err != nil || got != want {
				t.Errorf("%s of %s = %v, %v; want %v", source, form, got, err, want)
			}
		}
	}
}

// As a date it stays one, as saved workflows have it.
func TestAnItemsDateStaysADate(t *testing.T) {
	t.Parallel()
	item := map[string]any{"at": time.Date(2026, 1, 31, 17, 30, 0, 0, time.UTC)}
	for source, want := range map[string]any{
		"{{ $json.at.toFormat('dd MMM') }}":                 "31 Jan",
		"{{ $json.at.hour }}":                               float64(17),
		"{{ $json.at < $now }}":                             true,
		"{{ $json.at > 0 }}":                                true,
		"{{ $json.at + '' }}":                               "2026-01-31T17:30:00.000+00:00",
		"{{ $json.at == '2026-01-31T17:30:00.000+00:00' }}": true,
	} {
		got, err := expression.Evaluate(source, expression.Context{JSON: item, Now: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)})
		if err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", source, got, err, want)
		}
	}
}

// A step gave its item an object with a date in it. The next step reads the same from it
// in the run as from the stored item.
func TestADateInAnObjectReadsLikeItsTextInTheNextStep(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 2, 1, 0, 30, 0, 0, time.FixedZone("WIB", 7*60*60))
	made, err := expression.Evaluate("{{ {at: $now, all: [$today]} }}", expression.Context{Now: now, Timezone: "Asia/Jakarta"})
	if err != nil {
		t.Fatal(err)
	}
	live := made.(map[string]any)
	encoded, err := json.Marshal(live)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(encoded, &stored); err != nil {
		t.Fatal(err)
	}
	for source, want := range map[string]any{
		"{{ $json.at.slice(0, 10) }}":                        "2026-02-01",
		"{{ $json.at.split('T')[0] }}":                       "2026-02-01",
		"{{ $json.at.length }}":                              float64(29),
		"{{ $json.at[3] }}":                                  "6",
		"{{ $json.at.concat('!') }}":                         "2026-02-01T00:30:00.000+07:00!",
		"{{ $json.all[0].slice(11, 16) }}":                   "00:00",
		"{{ $json.at > '2026-01-31' }}":                      true,
		"{{ $json.at === '2026-02-01T00:30:00.000+07:00' }}": true,
	} {
		for name, item := range map[string]map[string]any{"in the run": live, "stored": stored} {
			got, err := expression.Evaluate(source, expression.Context{JSON: item, Now: now})
			if err != nil || got != want {
				t.Errorf("%s: %s = %v, %v; want %v", name, source, got, err, want)
			}
		}
	}
	// It is still a date, and one that the next expression moved is no text.
	if got, err := expression.Evaluate("{{ $json.at.plus({days: 1}).toFormat('dd MMM') }}", expression.Context{JSON: live}); err != nil || got != "02 Feb" {
		t.Errorf("a day later = %v, %v", got, err)
	}
	if got, err := expression.Evaluate("{{ $now.slice(0, 10) }}", expression.Context{Now: now}); err == nil {
		t.Errorf("$now.slice() = %v, want it refused", got)
	}
}
