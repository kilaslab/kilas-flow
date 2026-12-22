package sqlnode

import (
	"errors"
	"strconv"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// Answered is a statement's failure as the database described it: which rule
// was broken, beside the text that says so. A workflow branches on these where
// it would otherwise search the message for a name.
type Answered struct {
	cause  error
	fields map[string]any
}

func (answer *Answered) Error() string { return answer.cause.Error() }
func (answer *Answered) Unwrap() error { return answer.cause }

// sanitized is the same description on a message that Sanitize has cleaned. It
// lets go of the driver's own error, which may still hold the DSN.
func sanitized(err error, message string) error {
	var answer *Answered
	if errors.As(err, &answer) {
		return &Answered{cause: errors.New(message), fields: answer.fields}
	}
	return errors.New(message)
}

// ItemErrorFields puts the description on the error item: code is the
// PostgreSQL SQLSTATE or the MySQL error number, as text, with the constraint,
// table and column where the server names them.
func (answer *Answered) ItemErrorFields() map[string]any { return answer.fields }

// answered keeps what the server said about a failed statement. An error that
// did not come from the server is returned as it is.
func answered(err error) error {
	var (
		postgres *pgconn.PgError
		mariadb  *mysql.MySQLError
	)
	switch {
	case errors.As(err, &postgres):
		fields := map[string]any{"code": postgres.Code}
		for name, value := range map[string]string{
			"constraint": postgres.ConstraintName, "table": postgres.TableName, "column": postgres.ColumnName,
		} {
			if value != "" {
				fields[name] = value
			}
		}
		return &Answered{cause: err, fields: fields}
	case errors.As(err, &mariadb):
		return &Answered{cause: err, fields: map[string]any{"code": strconv.Itoa(int(mariadb.Number))}}
	}
	return err
}
