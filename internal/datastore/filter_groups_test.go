package datastore

import (
	"context"
	"strings"
	"testing"
)

func condition(column string, cond Condition, value any) FilterCondition {
	return FilterCondition{Column: column, Condition: cond, Value: value}
}

// status = open AND (tier = pro OR seats > 10): the shape a flat any/all
// filter could not say.
func openAndBigOrPro() *Filter {
	return &Filter{
		Type:       "and",
		Conditions: []FilterCondition{condition("status", CondEq, "open")},
		Groups: []Filter{{
			Type: "or",
			Conditions: []FilterCondition{
				condition("tier", CondEq, "pro"),
				condition("seats", CondGt, 10.0),
			},
		}},
	}
}

func groupColumns() []ColumnInput {
	return []ColumnInput{{Name: "status", Type: "string"}, {Name: "tier", Type: "string"}, {Name: "seats", Type: "number"}}
}

func seedGroupRows(t *testing.T, eng *Engine, ds *Datastore) {
	t.Helper()
	for _, values := range []map[string]any{
		{"status": "open", "tier": "pro", "seats": 2.0},    // matches through tier
		{"status": "open", "tier": "free", "seats": 50.0},  // matches through seats
		{"status": "open", "tier": "free", "seats": 3.0},   // open but neither
		{"status": "closed", "tier": "pro", "seats": 99.0}, // closed
		{"status": "closed", "tier": "free", "seats": 1.0}, // closed
	} {
		mustInsertRow(t, eng, ds, values)
	}
}

func TestFilterGroupsClauseShape(t *testing.T) {
	cols := []ColumnDef{{Name: "status", Type: ColumnString}, {Name: "tier", Type: ColumnString, Position: 1}, {Name: "seats", Type: ColumnNumber, Position: 2}}
	for _, dialect := range []string{"sqlite", "postgres"} {
		clause, args, err := buildFilterClause(dialect, cols, openAndBigOrPro())
		if err != nil {
			t.Fatalf("%s: %v", dialect, err)
		}
		q := func(name string) string { return quoteIdent(dialect, name) }
		want := " WHERE (" + q("status") + " = ? AND (" + q("tier") + " = ? OR " + q("seats") + " > ?))"
		if clause != want {
			t.Errorf("%s: clause = %q, want %q", dialect, clause, want)
		}
		if len(args) != 3 || args[0] != "open" || args[1] != "pro" || args[2] != 10.0 {
			t.Errorf("%s: args = %v", dialect, args)
		}
	}
}

func TestFilterGroupsSelectTheRightRows(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "groups", groupColumns())
			ctx := context.Background()
			seedGroupRows(t, eng, ds)

			page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Filter: openAndBigOrPro(), ReturnAll: true})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(page.Rows) != 2 {
				t.Fatalf("rows = %v, want the two open rows that are pro or big", page.Rows)
			}
			count, err := eng.Count(ctx, "tenant-1", ds.ID, openAndBigOrPro())
			if err != nil || count != 2 {
				t.Fatalf("Count = %d (%v), want 2", count, err)
			}

			updated, err := eng.Update(ctx, "tenant-1", ds.ID, openAndBigOrPro(), map[string]any{"status": "flagged"}, false)
			if err != nil || updated.Matched != 2 {
				t.Fatalf("Update = %+v (%v), want 2 matched", updated, err)
			}
			deleted, err := eng.Delete(ctx, "tenant-1", ds.ID, &Filter{Type: "or", Groups: []Filter{{Type: "and", Conditions: []FilterCondition{condition("status", CondEq, "flagged")}}}}, false)
			if err != nil || deleted.Deleted != 2 {
				t.Fatalf("Delete through a group = %+v (%v), want 2", deleted, err)
			}
			left, _ := eng.countRows(ctx, ds.Table)
			if left != 3 {
				t.Errorf("rows left = %d, want 3", left)
			}
		})
	}
}

func TestFilterGroupsAreBounded(t *testing.T) {
	cols := []ColumnDef{{Name: "n", Type: ColumnNumber}}
	deep := &Filter{Type: "and", Conditions: []FilterCondition{condition("n", CondEq, 1.0)}}
	level := deep
	for i := 0; i < MaxFilterDepth; i++ {
		level.Groups = []Filter{{Type: "or", Conditions: []FilterCondition{condition("n", CondEq, 1.0)}}}
		level = &level.Groups[0]
	}
	if _, _, err := buildFilterClause("sqlite", cols, deep); err == nil || !strings.Contains(err.Error(), "levels deep") {
		t.Errorf("%d levels = %v, want a depth refusal", MaxFilterDepth+1, err)
	}

	wide := &Filter{Type: "or"}
	for i := 0; i < 60; i++ {
		wide.Conditions = append(wide.Conditions, condition("n", CondEq, float64(i)))
	}
	wide.Groups = []Filter{{Type: "or", Conditions: append([]FilterCondition(nil), wide.Conditions...)}}
	if _, _, err := buildFilterClause("sqlite", cols, wide); err == nil || !strings.Contains(err.Error(), "at most 100 conditions") {
		t.Errorf("120 conditions = %v, want a size refusal", err)
	}

	hollow := &Filter{Type: "and", Conditions: []FilterCondition{condition("n", CondEq, 1.0)}, Groups: []Filter{{Type: "or"}}}
	if _, _, err := buildFilterClause("sqlite", cols, hollow); err == nil || !strings.Contains(err.Error(), "needs at least one condition") {
		t.Errorf("an empty group = %v, want a refusal", err)
	}
	if !(&Filter{Type: "and", Groups: []Filter{{Type: "or"}}}).IsEmpty() {
		t.Error("a filter of empty groups is not empty")
	}
	if (&Filter{Type: "and", Groups: []Filter{{Type: "or", Conditions: []FilterCondition{condition("n", CondEq, 1.0)}}}}).IsEmpty() {
		t.Error("a filter with a condition in a group reads as empty")
	}
}

// A group beside the one condition means the filter no longer addresses one
// row, so neither single-statement upsert may take it.
func TestAGroupKeepsAnUpsertOffTheSingleStatementPaths(t *testing.T) {
	cols := []ColumnDef{{Name: "email", Type: ColumnString, Unique: true}}
	byID := &Filter{Type: "and", Conditions: []FilterCondition{condition("id", CondEq, 5.0)}, Groups: []Filter{{Type: "or", Conditions: []FilterCondition{condition("email", CondEq, "a")}}}}
	if _, ok := idAddressed(byID); ok {
		t.Error("an id condition with a group was taken as id-addressed")
	}
	byKey := &Filter{Type: "and", Conditions: []FilterCondition{condition("email", CondEq, "a")}, Groups: []Filter{{Type: "or", Conditions: []FilterCondition{condition("email", CondEq, "b")}}}}
	if _, _, ok := uniqueAddressed(byKey, cols); ok {
		t.Error("a unique condition with a group was taken as unique-addressed")
	}
}

func TestAWriteRefusesAFilterOfEmptyGroups(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			eng, ds := mustCreateRowStore(t, drv, "hollow", groupColumns())
			ctx := context.Background()
			seedGroupRows(t, eng, ds)
			hollow := &Filter{Type: "and", Groups: []Filter{{Type: "or"}}}
			if _, err := eng.Upsert(ctx, "tenant-1", ds.ID, hollow, map[string]any{"status": "x"}, false); err == nil {
				t.Error("upsert over empty groups succeeded")
			}
			if _, err := eng.Update(ctx, "tenant-1", ds.ID, hollow, map[string]any{"status": "x"}, false); err == nil {
				t.Error("update over empty groups succeeded")
			}
			if n, _ := eng.countRows(ctx, ds.Table); n != 5 {
				t.Errorf("rows = %d, want 5 untouched", n)
			}
		})
	}
}

// Flatten is what the n8n export leans on: a filter whose groups join the
// way their parent does is a flat filter written longhand, and one that
// mixes and with or is not, whatever its shape.
func TestFilterFlatten(t *testing.T) {
	a := condition("status", CondEq, "open")
	b := condition("tier", CondEq, "pro")
	c := condition("seats", CondGt, 10.0)
	cases := []struct {
		name   string
		filter *Filter
		want   *Filter // nil when it must not flatten
	}{
		{"already flat", &Filter{Type: "and", Conditions: []FilterCondition{a, b}},
			&Filter{Type: "and", Conditions: []FilterCondition{a, b}}},
		{"same join folds", &Filter{Type: "and", Conditions: []FilterCondition{a},
			Groups: []Filter{{Type: "all", Conditions: []FilterCondition{b, c}}}},
			&Filter{Type: "and", Conditions: []FilterCondition{a, b, c}}},
		{"a one-condition group folds whatever its join", &Filter{Type: "or", Conditions: []FilterCondition{a},
			Groups: []Filter{{Type: "and", Conditions: []FilterCondition{b}}}},
			&Filter{Type: "or", Conditions: []FilterCondition{a, b}}},
		{"a lone group lends its join", &Filter{Type: "or",
			Groups: []Filter{{Type: "and", Conditions: []FilterCondition{a, b}}}},
			&Filter{Type: "and", Conditions: []FilterCondition{a, b}}},
		{"deep same join folds", &Filter{Type: "or", Conditions: []FilterCondition{a},
			Groups: []Filter{{Type: "or", Groups: []Filter{{Type: "any", Conditions: []FilterCondition{b, c}}}}}},
			&Filter{Type: "or", Conditions: []FilterCondition{a, b, c}}},
		{"and over or does not", openAndBigOrPro(), nil},
		{"two groups of the other join do not", &Filter{Type: "or", Groups: []Filter{
			{Type: "and", Conditions: []FilterCondition{a, b}},
			{Type: "and", Conditions: []FilterCondition{b, c}},
		}}, nil},
		{"an empty group does not", &Filter{Type: "and", Conditions: []FilterCondition{a}, Groups: []Filter{{Type: "or"}}}, nil},
		{"an unknown join does not", &Filter{Type: "xor", Conditions: []FilterCondition{a}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.filter.Flatten()
			if tc.want == nil {
				if ok {
					t.Fatalf("flattened to %+v, want no flat equivalent", got)
				}
				return
			}
			if !ok {
				t.Fatalf("did not flatten, want %+v", tc.want)
			}
			if got.Type != tc.want.Type || len(got.Groups) != 0 || len(got.Conditions) != len(tc.want.Conditions) {
				t.Fatalf("flattened to %+v, want %+v", got, tc.want)
			}
			for i := range got.Conditions {
				if got.Conditions[i] != tc.want.Conditions[i] {
					t.Fatalf("condition %d = %+v, want %+v", i, got.Conditions[i], tc.want.Conditions[i])
				}
			}
		})
	}
}
