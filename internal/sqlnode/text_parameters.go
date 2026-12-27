package sqlnode

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// textForText lets a number, a boolean or an object be the value of a text
// parameter, as PostgreSQL's own literals and other drivers allow. This one
// refuses a value whose Go type is not the parameter's, so a phone number or an
// order number that arrived as a number could not go into a text column.
//
// It stands behind the driver's own conversions, and so only meets a value
// that none of them takes.
func textForText(_ context.Context, session *pgx.Conn) error {
	types := session.TypeMap()
	types.TryWrapEncodePlanFuncs = append(append([]pgtype.TryWrapEncodePlanFunc{writeDateAsText}, types.TryWrapEncodePlanFuncs...), writeAsText)
	return nil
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
	case map[string]any:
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
