package datastore

import (
	"context"
	"fmt"
	"strings"
)

// MaxSelectColumns bounds a column selection. It is generous on purpose: a
// selection only trims what a listing returns, so the cap exists to keep a
// query string bounded, not to shape the query.
const MaxSelectColumns = 100

// systemColumns are returned with every row whatever the selection names:
// the id is what a caller pages, updates and deletes by, and the two stamps
// are what an optimistic write sends back as ifUpdatedAt.
var systemColumns = []string{"id", "createdAt", "updatedAt"}

// ParseSelect splits a selection the way ParseSortKeys splits a sort: each
// entry may be one column or a comma-separated list. Blank entries are
// dropped; an all-blank selection is no selection.
func ParseSelect(raw []string) []string {
	var out []string
	for _, entry := range raw {
		for _, part := range strings.Split(entry, ",") {
			if name := strings.TrimSpace(part); name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}

// resolveSelect maps a selection onto the table's columns, in the case the
// table spells them. Nil means no selection: every column is returned. An
// unknown or reserved name is refused before any statement runs, so a typo
// reads as an error rather than as a column that is always empty. Naming a
// system column is allowed and changes nothing, since those always come back.
func resolveSelect(cols []ColumnDef, selection []string) (map[string]bool, error) {
	if len(selection) == 0 {
		return nil, nil
	}
	if len(selection) > MaxSelectColumns {
		return nil, fmt.Errorf("datastore: at most %d selected columns, got %d", MaxSelectColumns, len(selection))
	}
	keep := make(map[string]bool, len(selection)+len(systemColumns))
	for _, name := range systemColumns {
		keep[name] = true
	}
	for _, name := range selection {
		col, err := resolveFilterColumn(name, cols)
		if err != nil {
			return nil, err
		}
		keep[col.Name] = true
	}
	return keep, nil
}

// applySelect drops the columns a selection leaves out. It runs after the
// page and its cursor are built, so a sorted listing can select away its own
// sort column and still page exactly.
func applySelect(rows []Row, keep map[string]bool) {
	if keep == nil {
		return
	}
	for _, row := range rows {
		for name := range row {
			if !keep[name] {
				delete(row, name)
			}
		}
	}
}

// Count returns how many rows match the filter; a nil or empty filter counts
// the whole table. The filter is resolved and bound exactly as List resolves
// it, so a count and a listing with the same filter agree.
func (e *Engine) Count(ctx context.Context, tenantID, dsID string, filter *Filter) (int64, error) {
	_, cols, table, err := e.gatedLookup(ctx, tenantID, dsID)
	if err != nil {
		return 0, err
	}
	dialect := e.dialect()
	clause, args, err := buildFilterClause(dialect, cols, filter)
	if err != nil {
		return 0, err
	}
	statement := "SELECT COUNT(*) FROM " + quoteIdent(dialect, table) + clause
	e.emit(statement)
	var count int64
	if err := e.db.WithContext(ctx).Raw(statement, args...).Scan(&count).Error; err != nil {
		return 0, fmt.Errorf("datastore: count rows: %w", err)
	}
	return count, nil
}
