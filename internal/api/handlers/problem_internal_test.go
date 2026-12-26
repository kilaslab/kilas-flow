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
	fault := &pgconn.PgError{Code: "53100", Message: "disk full"}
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
