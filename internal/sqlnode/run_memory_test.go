package sqlnode_test

import (
	"context"
	"errors"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/sqlnode"
)

// Rows count for the run as they are read, so a query with far too many of them
// ends with a message, and not with the server.
func TestAQueryStopsWhenItsRunHasNoMoreRoom(t *testing.T) {
	_, guard := confinedGuard(t, "acme")
	db, err := sqlnode.Open(t.Context(), sqlnode.DriverSQLite, map[string]string{"path": "large.db"}, guard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	const thousand = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 1000) SELECT i, hex(zeroblob(500000)) AS text FROM n"

	account := runmemory.New(64<<20, false).Account()
	t.Cleanup(account.Close)
	ctx, step := runmemory.Begin(context.Background(), account)
	_, err = db.Query(ctx, thousand, nil, sqlnode.Limits{MaxRows: 5000})
	var tooMuch *runmemory.TooMuch
	if !errors.As(err, &tooMuch) {
		t.Fatalf("a gigabyte of rows in a run with 64 MB ended with %v", err)
	}
	step.End()

	ctx, step = runmemory.Begin(context.Background(), account)
	defer step.End()
	result, err := db.Query(ctx, thousand+" LIMIT 20", nil, sqlnode.Limits{MaxRows: 5000})
	if err != nil || len(result.Rows) != 20 {
		t.Fatalf("20 MB of rows after it: %d rows, %v", len(result.Rows), err)
	}
}
