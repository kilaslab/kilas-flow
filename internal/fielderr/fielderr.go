// Package fielderr marks a validation failure with the request field it is
// about, so the API can place the message on that field instead of on the
// whole form.
//
// It is a leaf package on purpose: the packages that validate (the datastore
// engine, the repositories) return it and the API handlers recognise it, and
// neither side has to import the other to agree on the shape.
package fielderr

import (
	"errors"
	"fmt"
)

// Error is one refused field.
type Error struct {
	// Field is the path of the field inside the request body, in the notation
	// the API's validator uses for its own failures: "cron", "columns[1].name".
	Field string
	// Message is a sentence for a person. It names the field by the label the
	// dashboard shows ("Column name", "Cron expression"), never by its JSON key,
	// and says the rule in words rather than as a pattern.
	Message string
}

func (failure *Error) Error() string { return failure.Message }

// New builds an Error for a field.
func New(field, format string, args ...any) *Error {
	return &Error{Field: field, Message: fmt.Sprintf(format, args...)}
}

// At returns err with its field renamed, for a caller whose request names the
// same value under another path: the datastore engine validates a column list,
// and the request that adds one column calls that column's name "name", not
// "columns[3].name". An error that carries no field is returned unchanged.
func At(err error, field string) error {
	var failure *Error
	if !errors.As(err, &failure) {
		return err
	}
	return &Error{Field: field, Message: failure.Message}
}
