package handlers

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

// A database that goes away in the middle of an insert is no fault of the row.
func TestALostConnectionIsNotTheCallersMistake(t *testing.T) {
	for _, cause := range []error{io.ErrUnexpectedEOF, driver.ErrBadConn, &net.OpError{Op: "read", Err: errors.New("connection reset by peer")}} {
		var answer huma.StatusError
		err := (&Datastores{}).problem(t.Context(), fmt.Errorf("datastore: insert row: %w", cause))
		if !errors.As(err, &answer) || answer.GetStatus() != 500 {
			t.Errorf("%v is answered %v, want 500", cause, err)
		}
	}
	var answer huma.StatusError
	if err := (&Datastores{}).problem(t.Context(), errors.New("datastore: unknown column")); !errors.As(err, &answer) || answer.GetStatus() != 422 {
		t.Errorf("a refused column is answered %v, want 422", err)
	}
}
