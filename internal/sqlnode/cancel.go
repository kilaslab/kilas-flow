package sqlnode

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// cancelWaits are the times between the requests to cancel. The driver keeps a
// connection it gave up on open for 15 seconds, and for no longer does its end
// say that the query ended.
var cancelWaits = []time.Duration{100 * time.Millisecond, 400 * time.Millisecond, 1500 * time.Millisecond, 4 * time.Second, 8 * time.Second}

// cancelUntilEnded sees to it that PostgreSQL stops working on a query the
// driver gave up on, because its time was up or the run was stopped. The driver
// asks the server once, and the server ignores a request that comes before the
// query does: it would then work on it to its end, with nobody to answer.
func cancelUntilEnded(server *pgconn.PgConn) {
	if !server.IsClosed() {
		return
	}
	go func() {
		for _, wait := range cancelWaits {
			select {
			case <-server.CleanupDone():
				return
			case <-time.After(wait):
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = server.CancelRequest(ctx)
			cancel()
		}
	}()
}
