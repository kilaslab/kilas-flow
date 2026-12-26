package handlers

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgconn"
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

// sqliteError is an error of the SQLite driver.
type sqliteError struct {
	error
	code int
}

func (err sqliteError) Code() int { return err.code }

// A database that another program has locked, or whose disk is full, is asked
// for again, and is no fault of the server or of the row.
func TestADatabaseThatDoesNotWriteAsksForTheRequestAgain(t *testing.T) {
	for _, cause := range []error{
		sqliteError{errors.New("database is locked (5) (SQLITE_BUSY)"), 5},
		sqliteError{errors.New("database or disk is full (13)"), 13},
		&pgconn.PgError{Code: "53100", Message: "could not extend file"},
	} {
		for name, err := range map[string]error{
			"any handler": serverProblem(t.Context(), "workflow operation failed", fmt.Errorf("store: %w", cause)),
			"data store":  (&Datastores{}).problem(t.Context(), fmt.Errorf("store: %w", cause)),
		} {
			var answer huma.StatusError
			var headers huma.HeadersError
			if !errors.As(err, &answer) || answer.GetStatus() != 503 || !errors.As(err, &headers) || headers.GetHeaders().Get("Retry-After") == "" {
				t.Errorf("%v: %s answers %v, want 503 with Retry-After", cause, name, err)
			}
			if name == "any handler" && err.Error() != "workflow operation failed. The server cannot store anything right now. Try again shortly." {
				t.Errorf("%s says %q, without what the handler had to say", name, err)
			}
		}
	}
}
