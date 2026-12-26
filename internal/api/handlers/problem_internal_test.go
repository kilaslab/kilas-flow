package handlers

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgconn"
)

// A value the database cannot hold came with the request, so the caller is told
// to change it. A fault of the database itself stays the server's.
func TestADatabaseEncodingRefusalIsTheCallersMistake(t *testing.T) {
	encoding := &pgconn.PgError{Code: "22021", Message: `invalid byte sequence for encoding "UTF8": 0x00`}
	var answer huma.StatusError
	if err := serverProblem(t.Context(), "workflow operation failed", fmt.Errorf("save: %w", encoding)); !errors.As(err, &answer) || answer.GetStatus() != 422 {
		t.Errorf("an unstorable value is answered %v, want 422", err)
	}
	if strings.Contains(answer.Error(), "0x00") {
		t.Errorf("the answer holds the driver's text: %q", answer.Error())
	}

	// A value too long for its column is the same class: the caller's, not a fault.
	long := &pgconn.PgError{Code: "22001", Message: "value too long for type character varying(64)"}
	answer = nil
	if err := serverProblem(t.Context(), "schedule operation failed", fmt.Errorf("create schedule: %w", long)); !errors.As(err, &answer) || answer.GetStatus() != 422 {
		t.Errorf("an overlong value is answered %v, want 422", err)
	}
	fault := &pgconn.PgError{Code: "XX000", Message: "internal error"}
	answer = nil
	if err := serverProblem(t.Context(), "workflow operation failed", fault); !errors.As(err, &answer) || answer.GetStatus() != 500 {
		t.Errorf("a real driver fault is answered %v, want 500", err)
	}
}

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
