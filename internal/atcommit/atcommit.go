// Package atcommit lets a caller have something recorded in the transaction
// that stores what it asked for, without the store knowing what that is.
//
// Request idempotency is the caller it exists for. An answer recorded after
// the work's own transaction leaves a gap: a server killed between the two has
// done the work and does not know it, and the client's retry does it again.
// Only the work's transaction can close that gap, and only the store that runs
// the transaction can offer it.
//
// The record travels in the context, because between the caller and the store
// lie layers that have no part in it.
package atcommit

import (
	"context"
	"sync/atomic"

	"gorm.io/gorm"
)

// Record writes what is to commit with made, the row or run tx has just
// stored. An error rolls the whole transaction back.
type Record func(tx *gorm.DB, made any) error

type contextKey struct{}

type pending struct {
	record Record
	used   atomic.Bool
}

// With returns ctx asking the first store that supports it to call record in
// its transaction.
func With(ctx context.Context, record Record) context.Context {
	return context.WithValue(ctx, contextKey{}, &pending{record: record})
}

// Wanted reports whether Run has something to do, for a store that only needs
// a transaction for that.
func Wanted(ctx context.Context) bool {
	waiting, ok := ctx.Value(contextKey{}).(*pending)
	return ok && !waiting.used.Load()
}

// Run calls the record ctx carries, if any, as the last thing a transaction
// does. Only the first call of a context does anything: what a caller asked
// for is one thing, and whatever is stored on the way to it later is another.
func Run(ctx context.Context, tx *gorm.DB, made any) error {
	waiting, ok := ctx.Value(contextKey{}).(*pending)
	if !ok || !waiting.used.CompareAndSwap(false, true) {
		return nil
	}
	return waiting.record(tx, made)
}
