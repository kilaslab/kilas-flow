package datastore

import (
	"slices"
	"sort"
	"strings"
)

// MisfitKind is why a stored write, condition or sort can never work.
type MisfitKind int

const (
	// MisfitNoColumn names a column the table does not have.
	MisfitNoColumn MisfitKind = iota
	// MisfitNotWritable is a value for a column no row write fills: a system
	// column or a file column.
	MisfitNotWritable
	// MisfitValue is a value its column refuses.
	MisfitValue
	// MisfitCondition is a condition its column refuses, by its operator or by
	// its value.
	MisfitCondition
	// MisfitRequired is a required column a new row would be without.
	MisfitRequired
	// MisfitSort is a sort by a column whose type has no order.
	MisfitSort
	// MisfitCounter is an increment of a column that is not a counter.
	MisfitCounter
)

// Misfit is one thing a workflow step says about a table that the table
// refuses each time the step runs.
type Misfit struct {
	Kind   MisfitKind
	Column string
	// Type is the column's type, empty for a column that is not there.
	Type  ColumnType
	Value any
}

// WriteMisfits checks the values of a row write against the columns by the
// rules the write itself is held to, one misfit for each value that is
// refused, by column name. inserting says that the write adds a row, which a
// required column has to be part of. later reports a value that is only known when the
// step runs, of which nothing but its column can be checked.
func WriteMisfits(cols []ColumnDef, values map[string]any, inserting bool, later func(any) bool) []Misfit {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	var misfits []Misfit
	for _, name := range names {
		value := values[name]
		col, err := resolveFilterColumn(name, cols)
		_, reserved := reservedColumns[strings.ToLower(name)]
		switch {
		case reserved || (err == nil && col.Type == ColumnFile):
			misfits = append(misfits, Misfit{Kind: MisfitNotWritable, Column: name, Type: col.Type, Value: value})
		case err != nil:
			misfits = append(misfits, Misfit{Kind: MisfitNoColumn, Column: name, Value: value})
		case later(value):
		default:
			if _, err := CoerceValue(col, value); err != nil {
				misfits = append(misfits, Misfit{Kind: MisfitValue, Column: col.Name, Type: col.Type, Value: value})
			} else if col.Required && value == nil {
				misfits = append(misfits, Misfit{Kind: MisfitRequired, Column: col.Name, Type: col.Type})
			}
		}
	}
	if !inserting {
		return misfits
	}
	for _, col := range cols {
		same := func(name string) bool { return strings.EqualFold(name, col.Name) }
		if col.Required && col.Default == nil && !slices.ContainsFunc(names, same) {
			misfits = append(misfits, Misfit{Kind: MisfitRequired, Column: col.Name, Type: col.Type})
		}
	}
	return misfits
}

// FilterMisfits is WriteMisfits for the conditions of a filter, at every level,
// in the order they are written.
func FilterMisfits(cols []ColumnDef, filter *Filter, later func(any) bool) []Misfit {
	if filter == nil {
		return nil
	}
	var misfits []Misfit
	for _, condition := range filter.Conditions {
		col, err := resolveFilterColumn(condition.Column, cols)
		if err != nil {
			misfits = append(misfits, Misfit{Kind: MisfitNoColumn, Column: condition.Column, Value: condition.Value})
			continue
		}
		if later(condition.Value) {
			continue
		}
		// The statement is built and thrown away: what it is built from is the
		// one place that knows which conditions each type takes.
		alone := &Filter{Type: "and", Conditions: []FilterCondition{condition}}
		if _, _, err := buildFilterClause("postgres", cols, alone); err != nil {
			misfits = append(misfits, Misfit{Kind: MisfitCondition, Column: col.Name, Type: col.Type, Value: condition.Value})
		}
	}
	for index := range filter.Groups {
		misfits = append(misfits, FilterMisfits(cols, &filter.Groups[index], later)...)
	}
	return misfits
}

// SortMisfits finds the sort keys that name no column, or one that cannot be
// sorted by.
func SortMisfits(cols []ColumnDef, keys []SortKey) []Misfit {
	var misfits []Misfit
	for _, key := range keys {
		if col, err := resolveFilterColumn(key.Column, cols); err != nil {
			misfits = append(misfits, Misfit{Kind: MisfitNoColumn, Column: key.Column})
		} else if _, _, err := resolveSortKeys(cols, []SortKey{key}); err != nil {
			misfits = append(misfits, Misfit{Kind: MisfitSort, Column: col.Name, Type: col.Type})
		}
	}
	return misfits
}

// CounterMisfits checks the column an increment adds to.
func CounterMisfits(cols []ColumnDef, name string) []Misfit {
	for _, col := range cols {
		if !strings.EqualFold(col.Name, name) {
			continue
		}
		if !countable(col.Type) {
			return []Misfit{{Kind: MisfitCounter, Column: col.Name, Type: col.Type}}
		}
		return nil
	}
	if _, reserved := reservedColumns[strings.ToLower(name)]; reserved {
		return []Misfit{{Kind: MisfitNotWritable, Column: name}}
	}
	return []Misfit{{Kind: MisfitNoColumn, Column: name}}
}
