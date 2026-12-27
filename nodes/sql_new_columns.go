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

// withNewColumns is the parameters of a write with the columns that the table got after
// the step kept its list of them. A field for such a column would be left out without a
// word until somebody opens the step again. The table is only asked where a field is in
// no column of the list, and what is in none of the table either is named on the run.
func (executor *SQLOperationExecutor) withNewColumns(ctx context.Context, ir workflow.IRNode, items []workflow.Item,
	credential engine.Credential, guard sqlnode.Guard, options sqlOptions, request engine.Request) map[string]any {
	switch textValue(ir.Parameters["operation"], PostgresOperationExecuteQuery) {
	case PostgresOperationInsert, PostgresOperationUpdate, PostgresOperationUpsert:
	default:
		return ir.Parameters
	}
	mapping, ok := property.ReadMapping(ir.Parameters["columns"])
	// With an expression each item may go to a table of its own.
	if !ok || holdsExpressionMarker(ir.Parameters["schema"]) || holdsExpressionMarker(ir.Parameters["table"]) {
		return ir.Parameters
	}
	kept := make(map[string]bool, len(mapping.Schema))
	for _, field := range mapping.Schema {
		kept[field.ID] = true
	}
	unknown := map[string]bool{}
	note := func(fields map[string]any) {
		for name := range fields {
			if !kept[name] {
				unknown[name] = true
			}
		}
	}
	if mapping.Mode == property.MappingAuto {
		for _, item := range items {
			note(item.JSON)
		}
	} else {
		note(mapping.Values)
	}
	if len(unknown) == 0 {
		return ir.Parameters
	}

	schema, table := strings.TrimSpace(locatorText(ir.Parameters["schema"])), strings.TrimSpace(locatorText(ir.Parameters["table"]))
	if schema == "" && executor.driver == sqlnode.DriverMySQL {
		schema = strings.TrimSpace(credential.Fields["database"])
	}
	if schema == "" || table == "" {
		return ir.Parameters
	}
	key := strings.Join([]string{request.Execution.TenantID, credential.ID, credential.Fields["host"], credential.Fields["port"],
		credential.Fields["database"], credential.Fields["user"], schema, table}, "\x00")
	columns, err := executor.columns.Get(ctx, key, func(ctx context.Context) ([]sqlnode.Column, error) {
		connection, err := executor.open(ctx, ir, credential, guard, options)
		if err != nil {
			return nil, err
		}
		defer connection.Close()
		return connection.ColumnsWithoutKeys(ctx, schema, table)
	})
	// The write itself says what is wrong with a database or a table that does not
	// answer here.
	if err != nil || len(columns) == 0 {
		warnOnRun(ir, request, "Not saved, because this step's list of columns does not have them and the table's columns could not be read: "+
			fieldList(slices.Sorted(maps.Keys(unknown))))
		return ir.Parameters
	}
	var added []any
	for _, column := range columns {
		if unknown[column.Name] {
			delete(unknown, column.Name)
			added = append(added, map[string]any{"id": column.Name, "displayName": column.Name, "readOnly": column.Generated})
		}
	}
	if len(unknown) > 0 {
		warnOnRun(ir, request, "Not saved, because the table has no column with this name: "+fieldList(slices.Sorted(maps.Keys(unknown))))
	}
	if len(added) == 0 {
		return ir.Parameters
	}
	stored, _ := ir.Parameters["columns"].(map[string]any)
	stored = maps.Clone(stored)
	fields, _ := stored["schema"].([]any)
	stored["schema"] = append(slices.Clone(fields), added...)
	parameters := maps.Clone(ir.Parameters)
	parameters["columns"] = stored
	return parameters
}
