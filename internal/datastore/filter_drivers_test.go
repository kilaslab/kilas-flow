package datastore

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func matching(t *testing.T, eng *Engine, id string, conditions ...FilterCondition) string {
	t.Helper()
	page, err := eng.List(context.Background(), "tenant-1", id, RowQuery{ReturnAll: true, Filter: &Filter{Type: "and", Conditions: conditions}})
	if err != nil {
		t.Fatalf("List %v: %v", conditions, err)
	}
	ids := make([]int64, 0, len(page.Rows))
	for _, row := range page.Rows {
		ids = append(ids, row["id"].(int64))
	}
	return fmt.Sprint(ids)
}

// A sync that asks for the rows changed since the last one it saw compares a
// row's stamps with themselves, so both drivers have to answer that exactly.
func TestAStampFilterFindsItsOwnRow(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "stamps", []ColumnInput{{Name: "n", Type: "number"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if _, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"n": 1.0}); err != nil {
				t.Fatalf("Insert: %v", err)
			}
			// The update gives updatedAt milliseconds, which createdAt has none
			// of on SQLite.
			one := &Filter{Type: "and", Conditions: []FilterCondition{{Column: "id", Condition: CondEq, Value: int64(1)}}}
			changed, err := eng.Update(ctx, "tenant-1", ds.ID, one, map[string]any{"n": 2.0}, false)
			if err != nil {
				t.Fatalf("Update: %v", err)
			}
			for _, column := range []string{"createdAt", "updatedAt"} {
				stamp := changed.Rows[0][column].(time.Time)
				for cond, want := range map[Condition]string{
					CondEq: "[1]", CondGte: "[1]", CondLte: "[1]", CondNeq: "[]", CondGt: "[]", CondLt: "[]",
				} {
					// As a caller sends it back: text, in any zone.
					value := stamp.In(time.FixedZone("", 7*3600)).Format(time.RFC3339Nano)
					if got := matching(t, eng, ds.ID, FilterCondition{Column: column, Condition: cond, Value: value}); got != want {
						t.Errorf("%s %s %s = %s, want %s", column, cond, value, got, want)
					}
				}
				if got := matching(t, eng, ds.ID, FilterCondition{Column: column, Condition: CondGt, Value: stamp.Add(-time.Second).Format(time.RFC3339Nano)}); got != "[1]" {
					t.Errorf("%s gt a second earlier = %s, want [1]", column, got)
				}
			}
		})
	}
}

// Both hold milliseconds, and a bound between two of them is after the first.
func TestABoundBelowAMillisecondIsNotMoved(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ds, err := eng.Create(context.Background(), "tenant-1", "bounds", []ColumnInput{{Name: "at", Type: "date"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if _, err := eng.Insert(context.Background(), "tenant-1", ds.ID, map[string]any{"at": "2026-01-01T12:00:00Z"}); err != nil {
				t.Fatalf("Insert: %v", err)
			}
			for cond, want := range map[Condition]string{CondLt: "[1]", CondLte: "[1]", CondGt: "[]", CondGte: "[]"} {
				if got := matching(t, eng, ds.ID, FilterCondition{Column: "at", Condition: cond, Value: "2026-01-01T12:00:00.0005Z"}); got != want {
					t.Errorf("at %s half a millisecond later = %s, want %s", cond, got, want)
				}
			}
		})
	}
}

// Patterns match the same rows on both drivers: a backslash is text, and the
// text of a number, a time and the id takes a pattern too.
func TestPatternsAnswerTheSameOnBothDrivers(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "patterns", []ColumnInput{
				{Name: "path", Type: "string"}, {Name: "n", Type: "number"}, {Name: "at", Type: "date"}, {Name: "ok", Type: "boolean"},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			for _, row := range []map[string]any{
				{"path": `C:\files\a`, "n": 12.5, "at": "2026-01-31T20:00:00-05:00", "ok": true},
				{"path": `C:files`, "n": 7.0, "at": "2025-12-31T00:00:00Z", "ok": false},
			} {
				if _, err := eng.Insert(ctx, "tenant-1", ds.ID, row); err != nil {
					t.Fatalf("Insert: %v", err)
				}
			}
			for _, c := range []struct {
				column, pattern, want string
			}{
				{"path", `C:\f%`, "[1]"},
				{"path", `C:\files\a`, "[1]"},
				{"path", `c:f%`, "[2]"},
				{"path", `C:\`, "[]"},
				{"n", "12%", "[1]"},
				{"at", "2026-02-01%", "[1]"}, // the day in UTC, as it is read back
				{"id", "2", "[2]"},
				{"createdAt", "19%", "[]"},
				{"ok", "%maybe%", "[]"},
			} {
				if got := matching(t, eng, ds.ID, FilterCondition{Column: c.column, Condition: CondILike, Value: c.pattern}); got != c.want {
					t.Errorf("%s ilike %s = %s, want %s", c.column, c.pattern, got, c.want)
				}
			}
			if got := matching(t, eng, ds.ID, FilterCondition{Column: "path", Condition: CondLike, Value: `C:\files%`}); got != "[1]" {
				t.Errorf("path like = %s, want [1]", got)
			}
		})
	}
	// The escape PostgreSQL's users already write stays one.
	if got := likePatternForPostgres(`50\% \_ \\ \x \`); got != `50\% \_ \\ \\x \\` {
		t.Errorf("likePatternForPostgres = %s", got)
	}
}

// The two databases write these in their own ways. A table gives the same on both.
func TestDatesAndZeroAreTheSameOnBothDrivers(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "same", []ColumnInput{
				{Name: "n", Type: "number"}, {Name: "at", Type: "date"}, {Name: "b", Type: "boolean"},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			last := "2026-01-31T23:59:59.999999Z"
			for _, row := range []map[string]any{
				{"n": math.Copysign(0, -1), "at": last},
				{"n": 1.0, "at": "2026-02-01T13:45:00+07:00"},
			} {
				if _, err := eng.Insert(ctx, "tenant-1", ds.ID, row); err != nil {
					t.Fatalf("Insert: %v", err)
				}
			}
			page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if zero := page.Rows[0]["n"].(float64); zero != 0 || math.Signbit(zero) {
				t.Errorf("-0 is read as %v", zero)
			}
			if day := page.Rows[0]["at"].(time.Time).UTC().Format(time.DateOnly); day != "2026-01-31" {
				t.Errorf("the last microsecond of 31 January is on %s", day)
			}
			for _, c := range []struct {
				condition   Condition
				value, want string
			}{
				{CondEq, last, "[1]"},
				{CondLike, "2026-02-01 06:45:00.000", "[2]"},
				{CondILike, "%:45:00.000", "[2]"},
				{CondLike, "2026-01-31 23:59:59.999", "[1]"},
				{CondLike, "%+00:00", "[]"},
			} {
				if got := matching(t, eng, ds.ID, FilterCondition{Column: "at", Condition: c.condition, Value: c.value}); got != c.want {
					t.Errorf("at %s %s = %s, want %s", c.condition, c.value, got, c.want)
				}
			}
			for range 20 {
				_, err := eng.Insert(ctx, "tenant-1", ds.ID, map[string]any{"n": "x", "b": "y", "at": "z"})
				if err == nil || !strings.Contains(err.Error(), `"n"`) {
					t.Fatalf("a row with three faults = %v, want the first in the table", err)
				}
			}
		})
	}
}

// A condition's value comes from a text box or from an item where a number may
// be text, so one that spells a value of the column's type is read as it.
func TestAFilterValueMaySpellTheColumnsType(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "spelled", []ColumnInput{
				{Name: "n", Type: "number"}, {Name: "b", Type: "boolean"}, {Name: "s", Type: "string"},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			for _, row := range []map[string]any{{"n": 9.0, "b": true, "s": "9"}, {"n": 10.5, "b": false, "s": "true"}} {
				if _, err := eng.Insert(ctx, "tenant-1", ds.ID, row); err != nil {
					t.Fatalf("Insert: %v", err)
				}
			}
			for _, test := range []struct {
				column string
				cond   Condition
				value  any
				want   string
			}{
				{"n", CondEq, "9", "[1]"}, {"n", CondGt, " 9.5 ", "[2]"},
				{"b", CondEq, "true", "[1]"}, {"b", CondNeq, "true", "[2]"},
				{"s", CondEq, 9.0, "[1]"}, {"s", CondEq, true, "[2]"},
			} {
				if got := matching(t, eng, ds.ID, FilterCondition{Column: test.column, Condition: test.cond, Value: test.value}); got != test.want {
					t.Errorf("%s %s %#v = %s, want %s", test.column, test.cond, test.value, got, test.want)
				}
			}
			for _, refused := range []FilterCondition{
				{Column: "n", Condition: CondEq, Value: "nine"}, {Column: "n", Condition: CondEq, Value: ""},
				{Column: "n", Condition: CondEq, Value: "NaN"}, {Column: "b", Condition: CondEq, Value: "yes"},
			} {
				if _, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Filter: &Filter{Type: "and", Conditions: []FilterCondition{refused}}}); err == nil {
					t.Errorf("%+v was not refused", refused)
				}
			}
		})
	}
}
