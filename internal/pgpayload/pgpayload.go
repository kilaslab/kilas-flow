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

// Option teaches the connections of a pool the parameter.
func Option() stdlib.OptionOpenDB {
	return stdlib.OptionAfterConnect(func(_ context.Context, connection *pgx.Conn) error {
		types := connection.TypeMap()
		types.TryWrapEncodePlanFuncs = slices.Insert(types.TryWrapEncodePlanFuncs, 0, pgtype.TryWrapEncodePlanFunc(wrapArray))
		return nil
	})
}
