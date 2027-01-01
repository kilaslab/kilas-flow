package expression_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/expression"
)

// Every language writes numbers and dates as Node does, which recorded them (see
// scripts/expression-locales.mjs). What it cannot write is an error, and never
// another text.
func TestLanguagesWriteAsNodeDoes(t *testing.T) {
	t.Parallel()
	text, err := os.ReadFile("testdata/locales.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded [][2]string
	if err := json.Unmarshal(text, &recorded); err != nil {
		t.Fatal(err)
	}
	refused := 0
	for _, c := range recorded {
		got, err := expression.Evaluate("{{ "+c[0]+" }}", expression.Context{})
		if err != nil {
			refused++
			for _, name := range []string{"'en-US'", "'id-ID'", "'de-DE'", "'fr-FR'", "'es-ES'", "'pt-BR'", "'ja-JP'", "'en-IN'"} {
				if strings.Contains(c[0], name) {
					t.Errorf("%s: %v", c[0], err)
				}
			}
		} else if got != c[1] {
			t.Errorf("%s = %q, Node has %q", c[0], got, c[1])
		}
	}
	if refused > len(recorded)/50 {
		t.Errorf("%d of %d are refused", refused, len(recorded))
	}
}

// Dates, lengths of time and stretches of it are Luxon's own, in every language it
// is asked for.
func TestMomentsAreLuxons(t *testing.T) {
	t.Parallel()
	text, err := os.ReadFile("testdata/moments.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded [][2]any
	if err := json.Unmarshal(text, &recorded); err != nil {
		t.Fatal(err)
	}
	ctx := expression.Context{Timezone: "Asia/Jakarta", Now: time.Date(2026, 9, 5, 14, 30, 0, 250e6, time.UTC)}
	for _, c := range recorded {
		value, err := expression.Evaluate("{{ "+c[0].(string)+" }}", ctx)
		if err != nil {
			t.Errorf("%s: %v, Luxon has %v", c[0], err, c[1])
			continue
		}
		written, _ := json.Marshal(value)
		var got any
		// Luxon writes UTC as Z.
		_ = json.Unmarshal([]byte(strings.ReplaceAll(string(written), `+00:00"`, `Z"`)), &got)
		if !reflect.DeepEqual(got, c[1]) {
			t.Errorf("%s = %v, Luxon has %v", c[0], got, c[1])
		}
	}
}
