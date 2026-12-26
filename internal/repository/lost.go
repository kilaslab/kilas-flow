package repository

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"slices"

	"github.com/jackc/pgx/v5/pgconn"
)

// ConnectionLost reports whether the connection to the database ended in the middle of something.
// What was under way may be done all the same: a commit whose answer was lost is. The
// drivers report it with the standard library's own errors, so it is asked only where
// err cannot come from another connection, such as a request that is read.
func ConnectionLost(err error) bool {
	for _, lost := range []error{io.EOF, io.ErrUnexpectedEOF, driver.ErrBadConn, sql.ErrConnDone, sql.ErrTxDone, net.ErrClosed} {
		if errors.Is(err, lost) {
			return true
		}
	}
	var network *net.OpError
	var postgres *pgconn.PgError
	return errors.As(err, &network) || pgconn.SafeToRetry(err) ||
		// Terminated by an administrator, by a crash of another connection, or not up yet.
		(errors.As(err, &postgres) && slices.Contains([]string{"57P01", "57P02", "57P03"}, postgres.Code))
}
