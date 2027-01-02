package datastore

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Both databases keep and refuse the same.
func TestBothDatabasesGiveTheSameAnswers(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ds, err := eng.Create(t.Context(), "tenant-1", "same", []ColumnInput{{Name: "at", Type: "date"}, {Name: "n", Type: "number"}, {Name: "a", Type: "number"}})
			if err != nil {
				t.Fatal(err)
			}
			for text, want := range map[string]string{
				"2026-12-31T23:59:59.999999Z":      "2026-12-31T23:59:59.999Z",
				"2026-12-31T23:59:59.999500+00:00": "2026-12-31T23:59:59.999Z",
				"2026-12-31T23:59:59.5Z":           "2026-12-31T23:59:59.5Z",
			} {
				row, err := eng.Insert(t.Context(), "tenant-1", ds.ID, map[string]any{"at": text})
				if err != nil {
					t.Fatal(err)
				}
				if got := row["at"].(time.Time).UTC().Format(time.RFC3339Nano); got != want {
					t.Errorf("%s is kept as %s, want %s", text, got, want)
				}
			}
			if got := matching(t, eng, ds.ID, FilterCondition{Column: "at", Condition: CondLte, Value: "2026-12-31T23:59:59.999999Z"}); got != "[1 2 3]" {
				t.Errorf("until the end of the year = %s, want all three", got)
			}
			if got := matching(t, eng, ds.ID, FilterCondition{Column: "at", Condition: CondEq, Value: "2026-12-31T23:59:59.999999Z"}); !strings.Contains(got, " ") {
				t.Errorf("the same moment = %s, want the two rows with it", got)
			}

			row, err := eng.Insert(t.Context(), "tenant-1", ds.ID, map[string]any{"a": "-0"})
			if err == nil {
				t.Errorf("a text for a number is kept as %v", row)
			}
			minus := 1.0
			for range 400 {
				minus /= -10 // Until nothing but the sign is left.
			}
			if row, err = eng.Insert(t.Context(), "tenant-1", ds.ID, map[string]any{"n": -minus, "a": minus}); err != nil {
				t.Fatal(err)
			}
			if text, _ := json.Marshal([]any{row["n"], row["a"]}); string(text) != "[0,0]" {
				t.Errorf("zero without and with a sign = %s, want [0,0]", text)
			}

			for range 30 {
				_, err := eng.Insert(t.Context(), "tenant-1", ds.ID, map[string]any{"a": "x", "n": "x", "at": "x"})
				if err == nil || !strings.Contains(err.Error(), `"at"`) {
					t.Fatalf("three faulty columns: %v, want the first of the table each time", err)
				}
				_, err = eng.Insert(t.Context(), "tenant-1", ds.ID, map[string]any{"a": "x", "z": 1, "y": 1})
				if err == nil || !strings.Contains(err.Error(), `"y"`) {
					t.Fatalf("two unknown columns: %v, want the same each time", err)
				}
			}
		})
	}
}
