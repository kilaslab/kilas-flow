package sqlnode

import (
	"context"
	"encoding/json"
	"strconv"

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
	types.TryWrapEncodePlanFuncs = append(types.TryWrapEncodePlanFuncs[:len(types.TryWrapEncodePlanFuncs):len(types.TryWrapEncodePlanFuncs)], writeAsText)
	return nil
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
