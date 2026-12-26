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

// lockedDatabase is the SQLite driver's error for a database that another
// program is writing to.
type lockedDatabase struct{ error }

func (lockedDatabase) Code() int { return 5 }

// A database that another program has locked is asked for again, and is no fault
// of the server or of the row.
func TestALockedDatabaseAsksForTheRequestAgain(t *testing.T) {
	cause := fmt.Errorf("store: %w", lockedDatabase{errors.New("database is locked (5) (SQLITE_BUSY)")})
	for name, err := range map[string]error{
		"any handler": serverProblem(t.Context(), "workflow operation failed", cause),
		"data store":  (&Datastores{}).problem(t.Context(), cause),
	} {
		var answer huma.StatusError
		var headers huma.HeadersError
		if !errors.As(err, &answer) || answer.GetStatus() != 503 || !errors.As(err, &headers) || headers.GetHeaders().Get("Retry-After") == "" {
			t.Errorf("%s answers %v, want 503 with Retry-After", name, err)
		}
	}
}
