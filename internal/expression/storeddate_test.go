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
