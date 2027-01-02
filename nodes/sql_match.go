package nodes

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// sqlMatching judges the columns that an Update or an Insert or update finds its row by.
type sqlMatching struct {
	columns *newColumns
	ctx     context.Context
	// authored is the columns mapping as it was written.
	authored property.Mapping
	old      bool
}

func (columns *newColumns) matching(ctx context.Context) *sqlMatching {
	authored, _ := property.ReadMapping(columns.ir.Parameters["columns"])
	return &sqlMatching{columns: columns, ctx: ctx, authored: authored, old: workflow.KeepsOldResults(columns.ir.Settings)}
}

// schema is the step's list of columns, with the matching ones not read-only. The editor has
// a serial id so, since the database fills it: without its value an Update found no row and
// an Insert or update added one on every run.
func (matching *sqlMatching) schema(operation string, mapping property.Mapping, item map[string]any) []property.MapperField {
	if matching == nil || operation == PostgresOperationInsert {
		return mapping.Schema
	}
	fields := slices.Clone(mapping.Schema)
	for index, field := range fields {
		if !field.ReadOnly || !slices.Contains(mapping.MatchingColumns, field.ID) {
			continue
		}
		if operation == PostgresOperationUpsert && matching.old {
			given := mapping.Values[field.ID]
			if mapping.Mode == property.MappingAuto {
				given = item[field.ID]
			}
			if !emptyText(given) {
				matching.columns.leftOut[field.ID] = true
			}
			continue
		}
		fields[index].ReadOnly = false
	}
	return fields
}

// check refuses a write whose matching columns have no value: an Insert or update added a row
// for it on every run, and with an empty text all such items wrote over one row. A column
// that the database fills is left to it, for a new row.
func (matching *sqlMatching) check(operation string, parameters map[string]any, mapping property.Mapping, values map[string]any) error {
	if matching == nil || operation == PostgresOperationInsert {
		return nil
	}
	var blank []string
	for _, column := range mapping.MatchingColumns {
		value, given := values[column]
		computed := mapping.Mode == property.MappingAuto || holdsExpressionMarker(matching.authored.Values[column]) || holdsFromAIText(matching.authored.Values[column])
		isBlank := given && value != nil && computed && emptyText(value)
		if given && value != nil && !isBlank {
			continue
		}
		if operation == PostgresOperationUpsert {
			columns := matching.columns
			known := columns.of(matching.ctx, strings.TrimSpace(locatorText(parameters["schema"])), strings.TrimSpace(locatorText(parameters["table"])))
			if index := slices.IndexFunc(known, func(entry sqlnode.Column) bool { return entry.Name == column }); index >= 0 {
				if known[index].Generated {
					delete(values, column)
					continue
				}
				if !isBlank && (given || known[index].Default == "") {
					return noMatchValue(operation, []string{column})
				}
			}
		}
		// An update finds nothing by a null, and sqlbuild refuses one without the column.
		if isBlank {
			blank = append(blank, column)
		}
	}
	// Part of a key may well be empty, such as the unit of an address.
	if len(blank) > 0 && len(blank) == len(mapping.MatchingColumns) {
		return noMatchValue(operation, blank)
	}
	if operation == PostgresOperationUpsert {
		return matching.unique(parameters, mapping)
	}
	return nil
}

func noMatchValue(operation string, columns []string) error {
	if operation == PostgresOperationUpdate {
		return fmt.Errorf("the row to update is found by %s, and this item has no value for it, so no row is changed", fieldList(columns))
	}
	return fmt.Errorf("the row to update is found by %s, and this item has no value for it, so nothing is written. "+
		"Give the item a value, or use Insert to add a row without one", fieldList(columns))
}

// unique refuses an Insert or update on MySQL by columns that no unique index covers. The
// server decides by its indexes alone, so every run added the rows again.
func (matching *sqlMatching) unique(parameters map[string]any, mapping property.Mapping) error {
	columns := matching.columns
	table := strings.TrimSpace(locatorText(parameters["table"]))
	if columns.executor.driver != sqlnode.DriverMySQL || table == "" || len(mapping.MatchingColumns) == 0 {
		return nil
	}
	keys := columns.uniqueKeys(matching.ctx, table)
	matched := func(column string) bool {
		// An index over an expression has no column to compare.
		return column == "" || slices.ContainsFunc(mapping.MatchingColumns, func(name string) bool { return strings.EqualFold(name, column) })
	}
	covers := func(key []string) bool {
		return !slices.ContainsFunc(key, func(column string) bool { return !matched(column) })
	}
	if keys == nil || slices.ContainsFunc(keys, covers) {
		return nil
	}
	named := fieldList(mapping.MatchingColumns)
	if matching.old {
		columns.notUnique[named] = true
		return nil
	}
	return fmt.Errorf("the table has no unique index on %s, and without one MySQL adds a new row every time. "+
		"Add a unique index, or match on a column that has one", named)
}

// uniqueKeys are the unique indexes of a MySQL table, and nil where they can't be read: the
// write itself says what is wrong with such a table.
func (columns *newColumns) uniqueKeys(ctx context.Context, table string) [][]string {
	if keys, asked := columns.uniques[table]; asked || columns.unreachable {
		return keys
	}
	load := func(ctx context.Context) ([][]string, error) {
		connection, err := columns.executor.open(ctx, columns.ir, columns.credential, columns.guard, columns.options)
		if err != nil {
			return nil, err
		}
		defer connection.Close()
		return connection.MySQLUniqueKeys(ctx, table)
	}
	var keys [][]string
	var err error
	if columns.inTransaction(ctx) {
		keys, err = load(ctx)
	} else {
		keys, err = columns.executor.uniques.Get(ctx, columns.key("", table), load)
	}
	columns.unreachable = err != nil
	columns.uniques[table] = keys
	return keys
}
