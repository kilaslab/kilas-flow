package sqlnode

import (
	"context"
	"database/sql/driver"
	"testing"
	"time"
)

// broken is a value that panics inside the driver.
type broken struct{}

func (broken) Value() (driver.Value, error) { panic("a bug in the driver") }

// After a panic in the driver, database/sql takes the connection to be in use
// for ever and does not close it with the rest. It has to end all the same, or
// each such run would take one of the server's connections for good.
func TestAPanicInTheDriverDoesNotLeaveTheConnectionOpen(t *testing.T) {
	onEachMySQL(t, func(t *testing.T, live *liveMySQL) {
		watcher := live.open(t)
		defer live.end(watcher)
		open := func(id int64) (count int) {
			t.Helper()
			if err := watcher.db.QueryRow("SELECT COUNT(*) FROM information_schema.processlist WHERE id = ?", id).Scan(&count); err != nil {
				t.Fatalf("look for the connection: %v", err)
			}
			return count
		}
		for name, prepare := range map[string]struct {
			perCredential int
			before        string
		}{
			"kept by the pool":     {4, ""},
			"a pool that is off":   {0, ""},
			"one it may not clean": {4, "SELECT 'setseed'"},
		} {
			t.Run(name, func(t *testing.T) {
				guard := live.guard
				guard.Pool = NewPool(prepare.perCredential, time.Minute)
				defer guard.Pool.Close()
				connection, err := Open(context.Background(), DriverMySQL, live.fields, guard)
				if err != nil {
					t.Fatalf("Open() error = %v", err)
				}
				id := thread(t, connection)
				if prepare.before != "" {
					if _, err := connection.Query(context.Background(), prepare.before, nil, Limits{}); err != nil {
						t.Fatalf("Query() error = %v", err)
					}
				}
				func() {
					defer func() {
						if recover() == nil {
							t.Error("the driver did not panic")
						}
					}()
					defer connection.Close()
					_, _ = connection.Query(context.Background(), "SELECT ?", []any{broken{}}, Limits{})
				}()
				for deadline := time.Now().Add(5 * time.Second); open(id) != 0; time.Sleep(20 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal("the connection is still open")
					}
				}
			})
		}
	})
}
