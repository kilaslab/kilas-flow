package nodes

import (
	"context"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
)

// A step hands a data table what came in, and every value of a CSV file or a form is
// text. Here "2" becomes the number that a number column holds, and 5 the text of a text
// column, when nothing is lost by it. Anything else goes on as it is, and the table
// refuses it with its own message. The REST API converts nothing.
//
// A date without an offset, such as "2026-02-01 08:00", is one of the workflow's time zone,
// as it is to the conditions of an If step. The table by itself reads it in UTC, and a step
// from before 0.2.0 goes on with that: its zone here is nil.

// oldDatesKey marks the descriptor of a tool whose dates are read as before 0.2.0.
const oldDatesKey = "oldDates"

// datastoreZone is the zone of a date without an offset, or nil where the table reads it.
func datastoreZone(old bool, request engine.Request) *time.Location {
	if old {
		return nil
	}
	return (&expression.Context{Timezone: request.Workflow.Timezone}).Location()
}

// fitColumns converts the values of a row in place. Names are matched as the table does.
func fitColumns(columns []datastore.ColumnDef, values map[string]any, zone *time.Location) {
	for name, value := range values {
		if column, found := columnNamed(columns, name); found {
			values[name] = fitRowValue(column, value, zone)
		}
	}
}

func columnNamed(columns []datastore.ColumnDef, name string) (datastore.ColumnDef, bool) {
	for _, column := range columns {
		if strings.EqualFold(column.Name, name) {
			return column, true
		}
	}
	return datastore.ColumnDef{}, false
}

// filterColumnNamed knows the two dates as well that every row has, and no step writes.
func filterColumnNamed(columns []datastore.ColumnDef, name string) (datastore.ColumnDef, bool) {
	if strings.EqualFold(name, "createdAt") || strings.EqualFold(name, "updatedAt") {
		return datastore.ColumnDef{Name: name, Type: datastore.ColumnDate}, true
	}
	return columnNamed(columns, name)
}

// fitRowValue is fitValue for a cell. An empty text is no number and no date: the cell is
// left empty, as a CSV import leaves it. In a required column it stays, to be refused.
func fitRowValue(column datastore.ColumnDef, value any, zone *time.Location) any {
	if text, isText := value.(string); isText && strings.TrimSpace(text) == "" && !column.Required {
		switch column.Type {
		case datastore.ColumnNumber, datastore.ColumnInteger, datastore.ColumnDecimal, datastore.ColumnBoolean,
			datastore.ColumnDate, datastore.ColumnDateOnly, datastore.ColumnReference:
			return nil
		}
	}
	return fitValue(column, value, zone)
}

func fitValue(column datastore.ColumnDef, value any, zone *time.Location) any {
	switch typed := value.(type) {
	case string:
		switch column.Type {
		case datastore.ColumnNumber, datastore.ColumnInteger:
			if number, exact := exactNumber(typed); exact {
				return number
			}
		case datastore.ColumnDate:
			if zone == nil {
				return value
			}
			if at, err := datastore.ReadDate(typed, zone); err == nil {
				return at
			}
		case datastore.ColumnBoolean:
			switch strings.ToLower(strings.TrimSpace(typed)) {
			case "true":
				return true
			case "false":
				return false
			}
		}
	case float64, int, int64, bool:
		if column.Type != datastore.ColumnString && column.Type != datastore.ColumnOptions {
			return value
		}
		switch number := typed.(type) {
		case int:
			return strconv.Itoa(number)
		case int64:
			return strconv.FormatInt(number, 10)
		case float64:
			if math.IsNaN(number) || math.IsInf(number, 0) {
				return value
			}
		}
		return textValue(value, "")
	}
	return value
}

// exactNumber reads a text that is plainly a number and that a float64 keeps whole. The 20
// digits of some order numbers are not: they would come back as another number.
func exactNumber(text string) (float64, bool) {
	number, plain := plainNumberText(text)
	if !plain {
		return 0, false
	}
	written, ok := new(big.Rat).SetString(strings.TrimSpace(text))
	kept, _ := new(big.Rat).SetString(strconv.FormatFloat(number, 'g', -1, 64))
	return number, ok && written.Cmp(kept) == 0
}

// itemFilter compiles one item's conditions, with their values fitted to their columns.
func (executor *DatastoreExecutor) itemFilter(ctx context.Context, tenant, id string, parameters map[string]any, zone *time.Location) (*datastore.Filter, error) {
	filter, err := datastoreItemFilter(parameters)
	if err != nil || filter == nil || !mayNotFit(*filter, zone) {
		return filter, err
	}
	definition, err := executor.store.GetDatastore(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	fitted := fitFilter(definition.Columns, *filter, zone)
	return &fitted, nil
}

// mayNotFit reports whether a condition has a value that fitFilter may change, so that one
// on a name or an e-mail address needs no look at the columns.
func mayNotFit(filter datastore.Filter, zone *time.Location) bool {
	for _, condition := range filter.Conditions {
		if !convertible(condition) {
			continue
		}
		switch typed := condition.Value.(type) {
		case string:
			if _, plain := plainNumberText(typed); plain || strings.EqualFold(strings.TrimSpace(typed), "true") || strings.EqualFold(strings.TrimSpace(typed), "false") {
				return true
			}
			if zone != nil {
				if _, err := datastore.ReadDate(typed, zone); err == nil {
					return true
				}
			}
		case float64, int, int64, bool:
			return true
		}
	}
	for _, group := range filter.Groups {
		if mayNotFit(group, zone) {
			return true
		}
	}
	return false
}

// convertible leaves out the patterns, which are text, and the two that take no value.
func convertible(condition datastore.FilterCondition) bool {
	switch condition.Condition {
	case datastore.CondLike, datastore.CondILike, datastore.CondIsEmpty, datastore.CondIsNotEmpty:
		return false
	default:
		return true
	}
}

// fitFilter is a copy of a filter with its values converted. An empty text stays and is
// refused: as no value it would match every row with an empty cell.
func fitFilter(columns []datastore.ColumnDef, filter datastore.Filter, zone *time.Location) datastore.Filter {
	conditions := make([]datastore.FilterCondition, len(filter.Conditions))
	for index, condition := range filter.Conditions {
		if column, found := filterColumnNamed(columns, condition.Column); found && convertible(condition) {
			condition.Value = fitValue(column, condition.Value, zone)
		}
		conditions[index] = condition
	}
	filter.Conditions = conditions
	groups := make([]datastore.Filter, len(filter.Groups))
	for index, group := range filter.Groups {
		groups[index] = fitFilter(columns, group, zone)
	}
	if len(groups) > 0 {
		filter.Groups = groups
	}
	return filter
}
