package datastore

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestParseSortKeys(t *testing.T) {
	got, err := ParseSortKeys([]string{"name", "score:desc, due:ASC", "", " active:descending "})
	if err != nil {
		t.Fatalf("ParseSortKeys: %v", err)
	}
	want := []SortKey{{Column: "name"}, {Column: "score", Desc: true}, {Column: "due"}, {Column: "active", Desc: true}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("ParseSortKeys = %v, want %v", got, want)
	}
	for _, bad := range []string{":desc", "name:sideways"} {
		if _, err := ParseSortKeys([]string{bad}); err == nil {
			t.Errorf("ParseSortKeys(%q) accepted, want an error", bad)
		}
	}
	if keys, err := ParseSortKeys(nil); err != nil || len(keys) != 0 {
		t.Errorf("ParseSortKeys(nil) = %v, %v; want no keys", keys, err)
	}
}

// sortFixture builds a table whose values tie, hold NULLs, and mix types, so
// every keyset branch is exercised.
func sortFixture(t *testing.T, drv testDriver) (*Engine, *Datastore) {
	t.Helper()
	eng, ds := mustCreateRowStore(t, drv, "sorted", []ColumnInput{
		{Name: "name", Type: "string"},
		{Name: "score", Type: "number"},
		{Name: "active", Type: "boolean"},
		{Name: "due", Type: "date"},
	})
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	fixture := []map[string]any{
		{"name": "delta", "score": 3.5, "active": true, "due": base},
		{"name": "alpha", "score": nil, "active": false, "due": base.Add(1500 * time.Millisecond)},
		{"name": "charlie", "score": 3.5, "active": nil, "due": nil},
		{"name": "bravo", "score": -1.25, "active": true, "due": base},
		{"name": "alpha", "score": 10, "active": true, "due": base.Add(-time.Hour)},
		{"name": nil, "score": 3.5, "active": false, "due": base.Add(1500 * time.Millisecond)},
		{"name": "echo", "score": nil, "active": true, "due": nil},
		{"name": "bravo", "score": 0, "active": false, "due": base.Add(250 * time.Millisecond)},
		{"name": "foxtrot", "score": 3.5, "active": true, "due": base.Add(250 * time.Millisecond)},
		{"name": "alpha", "score": 3.5, "active": nil, "due": base},
		{"name": nil, "score": nil, "active": nil, "due": nil},
	}
	for _, values := range fixture {
		mustInsertRow(t, eng, ds, values)
	}
	return eng, ds
}

// compareSortValue orders two row values with NULL as the smallest value.
func compareSortValue(a, b any) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	switch x := a.(type) {
	case string:
		return strings.Compare(x, b.(string))
	case float64:
		y := b.(float64)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	case int64:
		y := b.(int64)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	case bool:
		y := b.(bool)
		switch {
		case x == y:
			return 0
		case !x:
			return -1
		}
		return 1
	case time.Time:
		return x.Compare(b.(time.Time))
	}
	panic(fmt.Sprintf("compareSortValue: unexpected %T", a))
}

// expectedOrder sorts rows in Go by the documented rule: the keys, NULL
// smallest, then id ascending.
func expectedOrder(rows []Row, keys []SortKey) []int64 {
	sorted := append([]Row(nil), rows...)
	sort.SliceStable(sorted, func(i, j int) bool {
		for _, key := range keys {
			c := compareSortValue(sorted[i][key.Column], sorted[j][key.Column])
			if key.Desc {
				c = -c
			}
			if c != 0 {
				return c < 0
			}
		}
		return sorted[i]["id"].(int64) < sorted[j]["id"].(int64)
	})
	ids := make([]int64, len(sorted))
	for i, row := range sorted {
		ids[i] = row["id"].(int64)
	}
	return ids
}

func idsOf(rows []Row) []int64 {
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row["id"].(int64)
	}
	return ids
}

// Every sort, read whole or paged at any size, returns the order the Go
// reference computes: NULL first ascending and last descending, ties broken
// by id, and no row skipped or repeated across pages.
func TestSortedListingMatchesReferenceOrderOnEveryPageSize(t *testing.T) {
	specs := [][]SortKey{
		{{Column: "name"}},
		{{Column: "name", Desc: true}},
		{{Column: "score", Desc: true}, {Column: "name"}},
		{{Column: "score"}, {Column: "due", Desc: true}},
		{{Column: "active"}, {Column: "score", Desc: true}},
		{{Column: "due"}, {Column: "name", Desc: true}},
		{{Column: "due", Desc: true}},
		{{Column: "active", Desc: true}, {Column: "due"}, {Column: "name"}},
		{{Column: "id", Desc: true}},
		{{Column: "createdAt", Desc: true}},
		{{Column: "name"}, {Column: "id", Desc: true}},
	}
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			ctx := context.Background()
			eng, ds := sortFixture(t, drv)
			all, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatalf("List all: %v", err)
			}
			for _, spec := range specs {
				name := fmt.Sprint(spec)
				want := expectedOrder(all.Rows, spec)
				whole, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true, Sort: spec})
				if err != nil {
					t.Fatalf("%s: List all sorted: %v", name, err)
				}
				if got := idsOf(whole.Rows); fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("%s: whole listing %v, want %v", name, got, want)
				}
				for _, size := range []int{1, 2, 3, 5} {
					var got []int64
					cursor := ""
					for pages := 0; ; pages++ {
						if pages > len(want)+1 {
							t.Fatalf("%s size %d: paging did not terminate", name, size)
						}
						page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Sort: spec, Limit: size, Cursor: cursor})
						if err != nil {
							t.Fatalf("%s size %d: page after %q: %v", name, size, cursor, err)
						}
						got = append(got, idsOf(page.Rows)...)
						if page.NextCursor == "" {
							break
						}
						cursor = page.NextCursor
					}
					if fmt.Sprint(got) != fmt.Sprint(want) {
						t.Errorf("%s size %d: paged %v, want %v", name, size, got, want)
					}
				}
			}
		})
	}
}

// A sorted listing composes with an OR filter: the keyset predicate is
// ANDed with the whole filter, not with its last condition.
func TestSortedPagingComposesWithOrFilter(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			ctx := context.Background()
			eng, ds := sortFixture(t, drv)
			filter := &Filter{Type: "or", Conditions: []FilterCondition{
				{Column: "name", Condition: CondEq, Value: "alpha"},
				{Column: "score", Condition: CondEq, Value: 3.5},
			}}
			spec := []SortKey{{Column: "score", Desc: true}, {Column: "name"}}
			all, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true, Filter: filter, Sort: spec})
			if err != nil {
				t.Fatalf("List all: %v", err)
			}
			var got []int64
			cursor := ""
			for {
				page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Filter: filter, Sort: spec, Limit: 2, Cursor: cursor})
				if err != nil {
					t.Fatalf("page: %v", err)
				}
				got = append(got, idsOf(page.Rows)...)
				if page.NextCursor == "" {
					break
				}
				cursor = page.NextCursor
			}
			if want := idsOf(all.Rows); fmt.Sprint(got) != fmt.Sprint(want) || len(want) != 7 {
				t.Errorf("paged %v, want %v (7 rows)", got, want)
			}
		})
	}
}

// A cursor is bound to the order that issued it: replaying it under another
// sort, or crossing between sorted and unsorted listings, is refused rather
// than silently skipping rows.
func TestSortedCursorIsBoundToItsOrder(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			ctx := context.Background()
			eng, ds := sortFixture(t, drv)
			byName := []SortKey{{Column: "name"}}
			sorted, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Sort: byName, Limit: 2})
			if err != nil || sorted.NextCursor == "" {
				t.Fatalf("sorted page: %v, cursor %q", err, sorted.NextCursor)
			}
			plain, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Limit: 2})
			if err != nil || plain.NextCursor == "" {
				t.Fatalf("plain page: %v, cursor %q", err, plain.NextCursor)
			}
			cases := map[string]RowQuery{
				"other sort":          {Sort: []SortKey{{Column: "name", Desc: true}}, Cursor: sorted.NextCursor},
				"sorted cursor bare":  {Cursor: sorted.NextCursor},
				"plain cursor sorted": {Sort: byName, Cursor: plain.NextCursor},
				"garbage":             {Sort: byName, Cursor: "not-a-cursor"},
			}
			for name, q := range cases {
				if _, err := eng.List(ctx, "tenant-1", ds.ID, q); !errors.Is(err, ErrInvalidRowCursor) {
					t.Errorf("%s: err = %v, want ErrInvalidRowCursor", name, err)
				}
			}
			// The column spelling is canonicalised, so a case variant of the
			// same sort replays the cursor.
			if _, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Sort: []SortKey{{Column: "NAME"}}, Cursor: sorted.NextCursor}); err != nil {
				t.Errorf("case variant of the same sort: %v", err)
			}
		})
	}
}

func TestSortKeysAreValidatedBeforeSQL(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			ctx := context.Background()
			eng, ds := sortFixture(t, drv)
			cases := map[string][]SortKey{
				"unknown column": {{Column: "nope"}},
				"duplicate":      {{Column: "name"}, {Column: "Name", Desc: true}},
				"too many": {{Column: "name"}, {Column: "score"}, {Column: "active"}, {Column: "due"},
					{Column: "createdAt"}, {Column: "updatedAt"}},
				"injection": {{Column: `name" DESC; DROP TABLE x; --`}},
			}
			for name, keys := range cases {
				if _, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Sort: keys}); err == nil {
					t.Errorf("%s: accepted, want an error", name)
				}
			}
		})
	}
}

// Rows inserted while a client pages a sorted listing never repeat a row
// already read and never hide one that existed when paging started.
func TestSortedPagingStableUnderInterleavedInsert(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			ctx := context.Background()
			eng, ds := sortFixture(t, drv)
			spec := []SortKey{{Column: "score", Desc: true}}
			before, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			seen := map[int64]bool{}
			cursor := ""
			for i := 0; ; i++ {
				page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{Sort: spec, Limit: 3, Cursor: cursor})
				if err != nil {
					t.Fatalf("page: %v", err)
				}
				for _, id := range idsOf(page.Rows) {
					if seen[id] {
						t.Fatalf("row %d repeated", id)
					}
					seen[id] = true
				}
				// Land one row before the read position and one after it.
				mustInsertRow(t, eng, ds, map[string]any{"name": fmt.Sprintf("late-%d", i), "score": 100.0})
				mustInsertRow(t, eng, ds, map[string]any{"name": fmt.Sprintf("later-%d", i), "score": -100.0})
				if page.NextCursor == "" {
					break
				}
				cursor = page.NextCursor
			}
			for _, id := range idsOf(before.Rows) {
				if !seen[id] {
					t.Errorf("row %d present before paging was never visited", id)
				}
			}
		})
	}
}
