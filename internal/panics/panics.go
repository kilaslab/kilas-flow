// Package panics keeps a panic inside the piece of work it happened in. Go ends
// the whole process on a panic nobody recovers, and with it the work of every
// other tenant.
//
// A concurrent map write, a stack overflow and running out of memory are not
// panics but fatal errors: no recover sees them, and they still end the process.
package panics

import (
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
)

// ErrStopped is all a tenant is told of a panic. Its own text can quote the
// item or the credential the code was working on.
var ErrStopped = errors.New("stopped because of a bug in KilasFlow; the server's log has the details")

// Carried is a panic taken out of the goroutine it happened in, where nothing
// above it could recover it, to be raised again on the caller's.
type Carried struct {
	value any
	stack []byte
}

// Carry keeps a recovered value with the stack it was raised on. It is called
// by the deferred function that recovered it.
func Carry(value any) *Carried {
	if carried, ok := value.(*Carried); ok {
		return carried
	}
	return &Carried{value: value, stack: debug.Stack()}
}

func (carried *Carried) Error() string {
	return fmt.Sprintf("%v\n%s", carried.value, carried.stack)
}

// Log tells the operator of a recovered panic: where it was raised, and what
// it was. The Go runtime's own panics name types and sizes, never values, and
// are written out; of any other only the type is, since the log is no place for
// item data. It is called by the deferred function that recovered value.
func Log(log *slog.Logger, doing string, value any, attrs ...any) {
	carried := Carry(value)
	what := fmt.Sprintf("a value of type %T", carried.value)
	if fault, ok := carried.value.(runtime.Error); ok {
		what = fmt.Sprintf("%T: %v", fault, fault)
	}
	if log == nil {
		log = slog.Default()
	}
	log.Error(doing+" panicked", append(attrs, "panic", what, "stack", string(carried.stack))...)
}

// Catch does a piece of work that has no caller to recover its panic, and
// answers with ErrStopped when it has one.
func Catch(log *slog.Logger, doing string, work func() error, attrs ...any) (err error) {
	defer func() {
		if value := recover(); value != nil {
			Log(log, doing, value, attrs...)
			err = ErrStopped
		}
	}()
	return work()
}
