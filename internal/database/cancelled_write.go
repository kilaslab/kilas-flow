package database

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// writeGrace is how long a write that has started may go on after its request
// or run has ended. A row takes a millisecond, so nearly every write finishes
// and says what it did, and a long one still stops.
const writeGrace = time.Second

// cancelledWrites makes a write on SQLite say what happened to it when its
// context ends meanwhile.
//
// The driver looks at the context once more right before it runs a statement.
// One that ended by then is skipped, and the answer is success with the row
// count of the statement before it, so the caller believes a row is stored that
// is not. A write therefore runs on a context that outlives its own by a moment:
// it is not started at all, or it runs and its answer is true, or it is cut off
// after writeGrace and fails.
//
// Statements inside a transaction are left alone. Its commit fails when the
// context has ended, and nothing of it is stored.
type cancelledWrites struct{}

func (cancelledWrites) Name() string { return "kilasflow:cancelled_writes" }

func (cancelledWrites) Initialize(db *gorm.DB) error {
	const start, finish = "kilasflow:start_write", "kilasflow:finish_write"
	callback := db.Callback()
	for _, err := range []error{
		callback.Create().Before("gorm:create").Register(start, startWrite),
		callback.Create().After("gorm:create").Register(finish, finishWrite),
		callback.Update().Before("gorm:update").Register(start, startWrite),
		callback.Update().After("gorm:update").Register(finish, finishWrite),
		callback.Delete().Before("gorm:delete").Register(start, startWrite),
		callback.Delete().After("gorm:delete").Register(finish, finishWrite),
		callback.Raw().Before("gorm:raw").Register(start, startWrite),
		callback.Raw().After("gorm:raw").Register(finish, finishWrite),
	} {
		if err != nil {
			return fmt.Errorf("watch cancelled writes: %w", err)
		}
	}
	return nil
}

// graceContext is the context a write runs on: caller's, and writeGrace more.
type graceContext struct {
	context.Context
	caller context.Context
	stop   func()
}

func startWrite(db *gorm.DB) {
	caller := db.Statement.Context
	if db.Error != nil || db.DryRun || caller.Done() == nil {
		return
	}
	if _, inTransaction := db.Statement.ConnPool.(gorm.TxCommitter); inTransaction {
		return
	}
	if err := caller.Err(); err != nil {
		_ = db.AddError(err)
		return
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(caller))
	unwatch := context.AfterFunc(caller, func() {
		select {
		case <-time.After(writeGrace):
			cancel()
		case <-ctx.Done():
		}
	})
	db.Statement.Context = graceContext{Context: ctx, caller: caller, stop: func() { unwatch(); cancel() }}
}

func finishWrite(db *gorm.DB) {
	grace, ok := db.Statement.Context.(graceContext)
	if !ok {
		return
	}
	cutOff := grace.Err() != nil
	grace.stop()
	db.Statement.Context = grace.caller
	if cutOff && db.Error == nil {
		db.RowsAffected = 0
		_ = db.AddError(grace.caller.Err())
	}
}
