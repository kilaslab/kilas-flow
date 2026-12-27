package nodes

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// columnsAge is how old the columns of a table may be. They are used for up to twice as
// long, so that is how long a write may miss a column that was just added.
const columnsAge = 5 * time.Second

// newColumns adds to a write the columns that its table got after the step kept its list
// of them. A field for such a column would be left out without a word until somebody changes
// the step's mapping. The table is only asked where a field is in no column of the list, and
// what is in none of the table either is named on the run.
type newColumns struct {
	executor   *SQLOperationExecutor
	ir         workflow.IRNode
	credential engine.Credential
	guard      sqlnode.Guard
	options    sqlOptions
	request    engine.Request

	// kept is the step's list, and true for a column that the database fills.
	kept map[string]bool
	// tables are the columns of those asked about, nil for one that did not answer.
	tables map[[2]string][]sqlnode.Column
	// unreachable is a database that could not be asked, so it is not asked once per table.
	unreachable bool
	// unknown, unread and filled are the fields that are not saved, by the reason.
	unknown, unread, filled map[string]bool
}

func (executor *SQLOperationExecutor) newColumns(ir workflow.IRNode, credential engine.Credential, guard sqlnode.Guard, options sqlOptions, request engine.Request) *newColumns {
	columns := &newColumns{
		executor: executor, ir: ir, credential: credential, guard: guard, options: options, request: request,
		tables: map[[2]string][]sqlnode.Column{}, unknown: map[string]bool{}, unread: map[string]bool{}, filled: map[string]bool{},
	}
	if mapping, ok := property.ReadMapping(ir.Parameters["columns"]); ok {
		columns.kept = make(map[string]bool, len(mapping.Schema))
		for _, field := range mapping.Schema {
			columns.kept[field.ID] = field.ReadOnly
		}
	}
	return columns
}

// addTo is an item's parameters with the columns that it needs and the step does not have.
func (columns *newColumns) addTo(ctx context.Context, parameters map[string]any, item workflow.Item) map[string]any {
	switch textValue(parameters["operation"], PostgresOperationExecuteQuery) {
	case PostgresOperationInsert, PostgresOperationUpdate, PostgresOperationUpsert:
	default:
		return parameters
	}
	mapping, ok := property.ReadMapping(parameters["columns"])
	if !ok || len(columns.kept) == 0 {
		// Without a list of its own, as a workflow written over the API has none, the
		// step writes every field it names, and the database refuses one it does not have.
		return parameters
	}
	fields := mapping.Values
	if mapping.Mode == property.MappingAuto {
		if columns.request.FromAIArguments != nil {
			return parameters // Refused: refuseToolAutoMapping.
		}
		fields = item.JSON
	}
	var missing, filled []string
	for name := range fields {
		if readOnly, kept := columns.kept[name]; !kept {
			missing = append(missing, name)
		} else if readOnly && columns.executor.driver == sqlnode.DriverMySQL {
			// A list from before a default such as CURRENT_TIMESTAMP was told from a
			// computed column.
			filled = append(filled, name)
		}
	}
	if len(missing)+len(filled) == 0 {
		return parameters
	}

	table := columns.of(ctx, strings.TrimSpace(locatorText(parameters["schema"])), strings.TrimSpace(locatorText(parameters["table"])))
	if len(table) == 0 {
		// The write itself says what is wrong with a database or a table that does not
		// answer here.
		for _, name := range missing {
			columns.unread[name] = true
		}
		return parameters
	}
	find := func(name string) int {
		return slices.IndexFunc(table, func(column sqlnode.Column) bool { return column.Name == name })
	}
	for _, name := range filled {
		if index := find(name); index >= 0 && !table[index].Generated {
			columns.filled[name] = true
		}
	}
	var added []any
	for _, name := range missing {
		if index := find(name); index >= 0 {
			added = append(added, map[string]any{"id": name, "displayName": name, "readOnly": table[index].Generated})
		} else {
			columns.unknown[name] = true
		}
	}
	if len(added) == 0 {
		return parameters
	}
	stored, _ := parameters["columns"].(map[string]any)
	stored = maps.Clone(stored)
	schema, _ := stored["schema"].([]any)
	stored["schema"] = append(slices.Clone(schema), added...)
	parameters = maps.Clone(parameters)
	parameters["columns"] = stored
	return parameters
}

// of is the columns of a table, or none where they cannot be read.
func (columns *newColumns) of(ctx context.Context, schema, table string) []sqlnode.Column {
	name := [2]string{schema, table}
	if known, asked := columns.tables[name]; asked || columns.unreachable || table == "" {
		return known
	}
	fields := columns.credential.Fields
	load := func(ctx context.Context) ([]sqlnode.Column, error) {
		connection, err := columns.executor.open(ctx, columns.ir, columns.credential, columns.guard, columns.options)
		if err != nil {
			return nil, err
		}
		defer connection.Close()
		return connection.ColumnsWithoutKeys(ctx, schema, table)
	}
	var found []sqlnode.Column
	var err error
	if sqlnode.InTransaction(ctx, columns.executor.driver, fields, columns.guard) {
		// What it changed is for nobody else to see yet, and may be undone.
		found, err = load(ctx)
	} else {
		key := strings.Join([]string{columns.request.Execution.TenantID, columns.credential.ID, fields["host"], fields["port"],
			fields["database"], fields["user"], schema, table}, "\x00")
		found, err = columns.executor.columns.Get(ctx, key, load)
	}
	columns.unreachable = err != nil
	columns.tables[name] = found
	return found
}

// warn names on the run what was not saved.
func (columns *newColumns) warn() {
	for _, told := range []struct {
		fields map[string]bool
		why    string
	}{
		{columns.unknown, "Not saved, because the table has no column with this name: "},
		{columns.unread, "Not saved, because this step's list of columns does not have them and the table's columns could not be read: "},
		{columns.filled, "Not saved, because this step has them as columns that the database fills. To load the table's columns again, change the step's column mapping once: "},
	} {
		if len(told.fields) > 0 {
			warnOnRun(columns.ir, columns.request, told.why+fieldList(slices.Sorted(maps.Keys(told.fields))))
		}
	}
}
