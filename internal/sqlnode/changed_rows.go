package sqlnode

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
)

// A written query is read for its rows, and database/sql then says nothing of how many an
// UPDATE without RETURNING changed. PostgreSQL's driver tells its tracer; MySQL is asked.

type changesKey struct{}

// countChanges has changeCounter write into the number what the next statement changed.
func countChanges(ctx context.Context) (context.Context, *int64) {
	changed := new(int64)
	return context.WithValue(ctx, changesKey{}, changed), changed
}

type changeCounter struct{}

func (changeCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (changeCounter) TraceQueryEnd(ctx context.Context, session *pgx.Conn, ended pgx.TraceQueryEndData) {
	if ended.Err != nil {
		cancelUntilEnded(session.PgConn())
	}
	if changed, asked := ctx.Value(changesKey{}).(*int64); asked {
		*changed = ended.CommandTag.RowsAffected()
	}
}

// changedRows is how many rows a statement without a result set changed, asked on the
// connection that ran it. A server that cannot say leaves 0.
func changedRows(ctx context.Context, driver Driver, on statements, answered *sql.Rows, changed *int64) int64 {
	if driver != DriverMySQL || answered.Close() != nil {
		return *changed
	}
	count, err := on.QueryContext(ctx, "SELECT ROW_COUNT()")
	if err != nil {
		return 0
	}
	defer count.Close()
	if count.Next() {
		_ = count.Scan(changed)
	}
	return max(*changed, 0)
}
