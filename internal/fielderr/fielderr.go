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
	"strings"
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

// List is several refused fields from one check, each placed under its own
// field. It unwraps to its entries, so a caller that asks errors.As for an
// *Error still finds the first one.
type List []*Error

// Error joins the entries' sentences, so a reader of the text alone loses none.
func (list List) Error() string {
	messages := make([]string, 0, len(list))
	for _, failure := range list {
		messages = append(messages, failure.Message)
	}
	return strings.Join(messages, " ")
}

// Unwrap returns the entries.
func (list List) Unwrap() []error {
	errs := make([]error, 0, len(list))
	for _, failure := range list {
		errs = append(errs, failure)
	}
	return errs
}

// Of returns the refusals as one error: nil for none, the entry itself for one
// (the shape a single refusal always had), and a List for more.
func Of(failures []*Error) error {
	switch len(failures) {
	case 0:
		return nil
	case 1:
		return failures[0]
	}
	return List(append([]*Error(nil), failures...))
}
