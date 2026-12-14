package datastore

import (
	"context"
	"fmt"
	"sort"
	"testing"
)

func TestParseSelect(t *testing.T) {
	got := ParseSelect([]string{"name", " score , due", "", " , "})
	if fmt.Sprint(got) != "[name score due]" {
		t.Fatalf("ParseSelect = %v", got)
	}
	if got := ParseSelect(nil); len(got) != 0 {
		t.Fatalf("ParseSelect(nil) = %v, want none", got)
	}
}

func keysOf(row Row) []string {
	keys := make([]string, 0, len(row))
	for key := range row {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// A selection trims every row to the named columns plus the system three,
// in the table's own spelling, without changing which rows come back or how
// a sorted listing pages, even when the sort column is selected away.
func TestSelectTrimsRowsAndKeepsPaging(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			ctx := context.Background()
			eng, ds := sortFixture(t, drv)
			full, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true, Sort: []SortKey{{Column: "score", Desc: true}}})
			if err != nil {
				t.Fatalf("List all: %v", err)
			}
			selected, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true, Sort: []SortKey{{Column: "score", Desc: true}}, Select: []string{"NAME"}})
			if err != nil {
				t.Fatalf("List selected: %v", err)
			}
			if fmt.Sprint(idsOf(selected.Rows)) != fmt.Sprint(idsOf(full.Rows)) {
				t.Fatalf("selection changed the rows: %v vs %v", idsOf(selected.Rows), idsOf(full.Rows))
			}
			for _, row := range selected.Rows {
				if got := fmt.Sprint(keysOf(row)); got != "[createdAt id name updatedAt]" {
					t.Fatalf("row %v has keys %s", row["id"], got)
				}
			}

			var paged []int64
			cursor := ""
			for {
				page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{
					Sort: []SortKey{{Column: "score", Desc: true}}, Select: []string{"active"}, Limit: 3, Cursor: cursor,
				})
				if err != nil {
					t.Fatalf("page: %v", err)
				}
				for _, row := range page.Rows {
					if _, has := row["score"]; has {
						t.Fatalf("row %v kept score outside the selection", row["id"])
					}
				}
				paged = append(paged, idsOf(page.Rows)...)
				if page.NextCursor == "" {
					break
				}
				cursor = page.NextCursor
			}
			if fmt.Sprint(paged) != fmt.Sprint(idsOf(full.Rows)) {
				t.Errorf("paged %v, want %v", paged, idsOf(full.Rows))
			}

			for name, selection := range map[string][]string{
				"unknown":   {"nope"},
				"injection": {`name", "x`},
			} {
				if _, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Select: selection}); err == nil {
					t.Errorf("%s selection accepted, want an error", name)
				}
			}
		})
	}
}

func TestCountAgreesWithListing(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			ctx := context.Background()
			eng, ds := sortFixture(t, drv)
			filters := map[string]*Filter{
				"none":  nil,
				"empty": {Type: "and"},
				"or": {Type: "or", Conditions: []FilterCondition{
					{Column: "name", Condition: CondEq, Value: "alpha"},
					{Column: "score", Condition: CondEq, Value: 3.5},
				}},
				"and": {Type: "and", Conditions: []FilterCondition{
					{Column: "active", Condition: CondEq, Value: true},
					{Column: "score", Condition: CondGt, Value: 0},
				}},
				"nothing": {Type: "and", Conditions: []FilterCondition{{Column: "name", Condition: CondEq, Value: "zulu"}}},
			}
			for name, filter := range filters {
				listed, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true, Filter: filter})
				if err != nil {
					t.Fatalf("%s: List: %v", name, err)
				}
				count, err := eng.Count(ctx, "tenant-1", ds.ID, filter)
				if err != nil {
					t.Fatalf("%s: Count: %v", name, err)
				}
				if count != int64(len(listed.Rows)) {
					t.Errorf("%s: Count = %d, List returned %d", name, count, len(listed.Rows))
				}
			}
			if count, _ := eng.Count(ctx, "tenant-1", ds.ID, nil); count != 11 {
				t.Errorf("Count(all) = %d, want 11", count)
			}
			if _, err := eng.Count(ctx, "tenant-1", ds.ID, &Filter{Type: "and", Conditions: []FilterCondition{{Column: "nope", Condition: CondEq, Value: 1}}}); err == nil {
				t.Error("Count with an unknown column accepted")
			}
			if _, err := eng.Count(ctx, "tenant-2", ds.ID, nil); !IsUnknown(err) {
				t.Errorf("Count from another tenant: %v, want unknown datastore", err)
			}
		})
	}
}
