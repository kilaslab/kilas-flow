// Package pgpayload sends large values to PostgreSQL without copying them
// several times over on the way.
package pgpayload

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
)

// Array is a bytea[] parameter of PostgreSQL whose elements may be large.
//
// The driver appends each element to a buffer that starts out empty, so a run
// over a body of half a megabyte, stored as the input and output of each of its
// nodes, had what came before copied again and again. This one makes the room
// first. Any connection takes it; one without the wrapper below as the plain
// array it is.
type Array [][]byte

// arrayOverhead is more than an array's header and an element's length take.
const arrayOverhead = 32

type arrayPlan struct{ next pgtype.EncodePlan }

func (plan *arrayPlan) SetNext(next pgtype.EncodePlan) { plan.next = next }

func (plan *arrayPlan) Encode(value any, buffer []byte) ([]byte, error) {
	payloads := value.(Array)
	size := arrayOverhead
	for _, payload := range payloads {
		size += len(payload) + arrayOverhead
	}
	return plan.next.Encode([][]byte(payloads), slices.Grow(buffer, size))
}

func wrapArray(value any) (pgtype.WrappedEncodePlanNextSetter, any, bool) {
	payloads, ok := value.(Array)
	if !ok {
		return nil, nil, false
	}
	return &arrayPlan{}, [][]byte(payloads), true
}

// Options teach the connections of a pool the parameter, and to let go of large
// ones.
func Options() []stdlib.OptionOpenDB {
	return []stdlib.OptionOpenDB{
		stdlib.OptionAfterConnect(func(_ context.Context, connection *pgx.Conn) error {
			types := connection.TypeMap()
			types.TryWrapEncodePlanFuncs = slices.Insert(types.TryWrapEncodePlanFuncs, 0, pgtype.TryWrapEncodePlanFunc(wrapArray))
			return nil
		}),
		stdlib.OptionBeforeConnect(func(_ context.Context, config *pgx.ConnConfig) error {
			config.Tracer = letGo{}
			return nil
		}),
	}
}

// letGo has a connection drop the parameters of a query that had a large one.
// The driver forgets them only when later queries have as many, so every
// connection of a pool could hold on to the largest text it ever sent.
type letGo struct{}

type largeKey struct{}

// largeParameter is one that is worth dropping. Every connection of a pool may keep one
// that is a little smaller.
const largeParameter = 64 << 10

func (letGo) TraceQueryStart(ctx context.Context, _ *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
	for _, argument := range query.Args {
		if large(argument) {
			return context.WithValue(ctx, largeKey{}, true)
		}
	}
	return ctx
}

func large(argument any) bool {
	size := 0
	switch typed := argument.(type) {
	case []byte:
		size = len(typed)
	case string:
		size = len(typed)
	case Array:
		for _, payload := range typed {
			size += len(payload)
		}
	case [][]byte:
		for _, payload := range typed {
			size += len(payload)
		}
	}
	return size >= largeParameter
}

func (letGo) TraceQueryEnd(ctx context.Context, connection *pgx.Conn, _ pgx.TraceQueryEndData) {
	if ctx.Value(largeKey{}) != nil {
		// Not under ctx, which says that this one is large as well.
		_, _ = connection.Exec(context.Background(), "", unsendable...)
	}
}

// unsendable takes every place the driver keeps parameters in, and ends in one
// it cannot encode, so nothing is sent.
var unsendable = func() []any {
	arguments := []any{pgx.QueryExecModeExec}
	for range keptParameters {
		arguments = append(arguments, "")
	}
	return append(arguments, struct{}{})
}()

// keptParameters is how many places the driver keeps between two queries.
const keptParameters = 64
