package database

import (
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// OutOfSpace reports whether a write failed because the disk under the
// database is full. Reads still work then, and the same write succeeds once
// there is room, so it is not a write the database refuses.
func OutOfSpace(err error) bool {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		return postgres.Code == "53100" // disk_full
	}
	// The SQLite driver's error, whose extended codes keep the primary one in
	// the low byte: SQLITE_FULL.
	var sqlite interface{ Code() int }
	return errors.As(err, &sqlite) && sqlite.Code()&0xff == 13
}

// RowRefused reports whether the database refused what a write holds, such as a
// value out of range or a reference to a row that is gone. Written again it is
// refused again, and what was written beside it is not to blame.
func RowRefused(err error) bool {
	if errors.Is(err, gorm.ErrForeignKeyViolated) || errors.Is(err, gorm.ErrDuplicatedKey) || errors.Is(err, gorm.ErrCheckConstraintViolated) {
		return true
	}
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		// Data exceptions and integrity constraints.
		return strings.HasPrefix(postgres.Code, "22") || strings.HasPrefix(postgres.Code, "23")
	}
	// SQLITE_TOOBIG, SQLITE_CONSTRAINT and SQLITE_MISMATCH.
	var sqlite interface{ Code() int }
	return errors.As(err, &sqlite) && slices.Contains([]int{18, 19, 20}, sqlite.Code()&0xff)
}

// Locked reports whether SQLite gave up on a write because another program held
// the file's write lock for longer than a write waits. The same write succeeds
// once the other is done.
func Locked(err error) bool {
	// SQLITE_BUSY and SQLITE_LOCKED.
	var sqlite interface{ Code() int }
	return errors.As(err, &sqlite) && slices.Contains([]int{5, 6}, sqlite.Code()&0xff)
}

// Refused reports whether the database answered that it did not write, because
// its disk is full or another program holds its lock. Nothing of the statement or
// its transaction is stored then, and the same write succeeds later.
func Refused(err error) bool { return OutOfSpace(err) || Locked(err) }

// Passing reports whether a write failed for a reason that has nothing to do with it
// and passes: besides what Refused knows, a server that goes down, has no connection
// left, stands by for another one or cannot reach its disk, and a write that lost
// against others at the same time. It may be stored all the same.
func Passing(err error) bool {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		switch postgres.Code {
		case "25006", "53300", "40001", "40P01", "57P01", "57P02", "57P03":
			return true
		}
		return Refused(err) || strings.HasPrefix(postgres.Code, "08") || strings.HasPrefix(postgres.Code, "58")
	}
	// SQLITE_READONLY, SQLITE_IOERR and SQLITE_CANTOPEN.
	var sqlite interface{ Code() int }
	return Refused(err) || (errors.As(err, &sqlite) && slices.Contains([]int{8, 10, 14}, sqlite.Code()&0xff))
}
