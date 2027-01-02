package sqlnode

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// textForText lets a number, a boolean, an object or a list be the value of a text
// parameter, as PostgreSQL's own literals and other drivers allow. This one
// refuses a value whose Go type is not the parameter's, so a phone number or an
// order number that arrived as a number could not go into a text column.
//
// It stands behind the driver's own conversions, and so only meets a value
// that none of them takes.
func textForText(_ context.Context, session *pgx.Conn) error {
	types := session.TypeMap()
	types.TryWrapEncodePlanFuncs = append(append([]pgtype.TryWrapEncodePlanFunc{writeDateAsText, writeLevels}, types.TryWrapEncodePlanFuncs...), writeAsText)
	for _, name := range []string{"_json", "_jsonb"} {
		if list, ok := types.TypeForName(name); ok {
			if codec, ok := list.Codec.(*pgtype.ArrayCodec); ok {
				types.RegisterType(&pgtype.Type{Name: list.Name, OID: list.OID, Codec: listsOfJSON{codec}})
			}
		}
	}
	return nil
}

// writeLevels lets a list of lists be the value of an array with as many levels, as
// a step reads one from such a column. The driver knows that only of a list whose Go
// type says how deep it is. Lists of different lengths are no array: they are left to
// the driver.
func writeLevels(value any) (pgtype.WrappedEncodePlanNextSetter, any, bool) {
	list, ok := value.([]any)
	if !ok {
		return nil, nil, false
	}
	array, ok := levelsOf(list)
	return &levelsPlan{}, array, ok
}

// levelsOf is the array that a list of lists is, and false where it is none.
func levelsOf(list []any) (array pgtype.Array[any], ok bool) {
	array = pgtype.Array[any]{Elements: list, Dims: []pgtype.ArrayDimension{{Length: int32(len(list)), LowerBound: 1}}, Valid: true}
	for len(array.Elements) > 0 {
		first, nested := array.Elements[0].([]any)
		if !nested {
			break
		}
		next := make([]any, 0, len(array.Elements)*len(first))
		for _, entry := range array.Elements {
			row, nested := entry.([]any)
			if !nested || len(row) != len(first) {
				return array, false
			}
			next = append(next, row...)
		}
		array.Elements = next
		array.Dims = append(array.Dims, pgtype.ArrayDimension{Length: int32(len(first)), LowerBound: 1})
	}
	return array, len(array.Dims) > 1
}

type levelsPlan struct{ next pgtype.EncodePlan }

func (plan *levelsPlan) SetNext(next pgtype.EncodePlan) { plan.next = next }

func (plan *levelsPlan) Encode(value any, buffer []byte) ([]byte, error) {
	array, _ := levelsOf(value.([]any))
	return plan.next.Encode(array, buffer)
}

// listsOfJSON is a json[] or jsonb[], in which a list is an element like any other.
type listsOfJSON struct{ *pgtype.ArrayCodec }

func (codec listsOfJSON) PlanEncode(types *pgtype.Map, oid uint32, format int16, value any) pgtype.EncodePlan {
	list, ok := value.([]any)
	if !ok {
		return codec.ArrayCodec.PlanEncode(types, oid, format, value)
	}
	plan := codec.ArrayCodec.PlanEncode(types, oid, format, pgtype.FlatArray[any](list))
	if plan == nil {
		return nil
	}
	return &flatPlan{plan}
}

type flatPlan struct{ next pgtype.EncodePlan }

func (plan *flatPlan) Encode(value any, buffer []byte) ([]byte, error) {
	return plan.next.Encode(pgtype.FlatArray[any](value.([]any)), buffer)
}

// writeDateAsText lets a date be the value of a text parameter. It goes before
// the driver's own conversions, the last of which writes a time as Go prints
// one: 2026-02-01 00:30:00 +0700 WIB. For a column that holds dates it finds no
// plan, and the driver goes on to its own.
func writeDateAsText(value any) (pgtype.WrappedEncodePlanNextSetter, any, bool) {
	at, ok := value.(time.Time)
	return &datePlan{}, dateText{at}, ok
}

// dateText is a time that has a text and is nothing else to the driver.
type dateText struct{ at time.Time }

// TextValue writes the date as an expression does in a text.
func (date dateText) TextValue() (pgtype.Text, error) {
	return pgtype.Text{String: date.at.Format("2006-01-02T15:04:05.000-07:00"), Valid: true}, nil
}

type datePlan struct{ next pgtype.EncodePlan }

func (plan *datePlan) SetNext(next pgtype.EncodePlan) { plan.next = next }

func (plan *datePlan) Encode(value any, buffer []byte) ([]byte, error) {
	return plan.next.Encode(dateText{value.(time.Time)}, buffer)
}

func writeAsText(value any) (pgtype.WrappedEncodePlanNextSetter, any, bool) {
	text, ok := parameterText(value)
	return &textPlan{}, text, ok
}

func parameterText(value any) (string, bool) {
	switch typed := value.(type) {
	case bool:
		return strconv.FormatBool(typed), true
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), true
	case int:
		return strconv.Itoa(typed), true
	case int64:
		return strconv.FormatInt(typed, 10), true
	case map[string]any, []any:
		written, err := json.Marshal(typed)
		return string(written), err == nil
	}
	return "", false
}

// textPlan writes a value as its text.
type textPlan struct{ next pgtype.EncodePlan }

func (plan *textPlan) SetNext(next pgtype.EncodePlan) { plan.next = next }

func (plan *textPlan) Encode(value any, buffer []byte) ([]byte, error) {
	text, _ := parameterText(value)
	return plan.next.Encode(text, buffer)
}
