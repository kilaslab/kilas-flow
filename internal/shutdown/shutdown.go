// Package shutdown tells a request handler why its context ended, and lets the
// few handlers that owe their caller an answer keep waiting for it while the
// server drains.
//
// The HTTP server releases every request at the shutdown signal: an event
// stream only returns when its context is done, so without that one open editor
// tab held the whole shutdown window and then reported failure. That is the
// right default and it stays the default. It is wrong for one kind of request:
// a webhook whose response mode holds the caller until the workflow answers.
// Released at the signal, it returned without writing anything and net/http
// sent an empty 200, so the sender recorded a delivery as answered when it had
// been given nothing — while the run it was waiting on often went on to finish
// inside the window.
//
// The two causes of a done request context therefore have to be told apart:
// the client went away, or the server is stopping. Release cancels the request
// context with ErrStopping as its cause and keeps the client's own context on
// the request, and Hold turns a request that was released that way back into
// one that waits, bounded by the shutdown window and still ended the moment the
// client goes.
package shutdown

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// ErrStopping is the cause a request context carries when it was ended because
// the server is shutting down rather than because the client went away. Match
// it with errors.Is on context.Cause.
var ErrStopping = errors.New("the server is shutting down")

// ErrWindowClosed is the cause a held context carries when the shutdown window
// ran out before the handler finished waiting. A handler that sees it still has
// a caller to answer; one that sees any other cause does not.
var ErrWindowClosed = errors.New("the shutdown window closed before the answer was ready")

// MaxMargin caps how long before the shutdown deadline a held request stops
// waiting. See Margin.
const MaxMargin = time.Second

// Margin is how long before the shutdown deadline a held request stops waiting:
// a quarter of the window, at most MaxMargin.
//
// The margin is what makes a held request end inside the window rather than at
// its edge. http.Server.Shutdown notices a finished request by polling its
// connections at intervals that grow to 500ms, so a request that answers at the
// deadline is reported as a shutdown that did not finish even though the
// caller was answered. A second is twice the longest poll interval. A short
// window gets a quarter of itself instead, so the wait is never cut to nothing.
func Margin(window time.Duration) time.Duration {
	if window <= 0 {
		return 0
	}
	return min(MaxMargin, window/4)
}

// stopping is the cause Release cancels requests with. It carries when a held
// request has to stop waiting, so a handler several layers down needs no
// configuration of its own to stay inside the window.
type stopping struct {
	holdUntil time.Time
}

func (cause *stopping) Error() string { return ErrStopping.Error() }

func (cause *stopping) Unwrap() error { return ErrStopping }

// Cause is the error a server cancels its requests with when it begins a
// shutdown at now that may last window. A request held through Hold waits until
// now + window - Margin(window) at the latest.
func Cause(now time.Time, window time.Duration) error {
	return &stopping{holdUntil: now.Add(window - Margin(window))}
}

// clientKey carries the request context net/http created, which is cancelled
// only when the client's connection goes away or the request ends.
type clientKey struct{}

// Release serves next with a request context that is cancelled, with
// stopping's cause, the moment stopping is done. Every handler behind it sees
// its context end at the shutdown signal, which is what releases event streams.
// The client's own context stays on the request for Hold.
//
// stopping is expected to be cancelled with Cause; a plain cancel still
// releases every request, and Hold then declines to hold any of them.
func Release(stopping context.Context, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client := r.Context()
		ctx, cancel := context.WithCancelCause(context.WithValue(client, clientKey{}, client))
		defer cancel(context.Canceled)
		// A request that arrives after the signal — on a connection that was
		// already open — is released at once: AfterFunc on a done context runs
		// immediately.
		unhook := context.AfterFunc(stopping, func() { cancel(context.Cause(stopping)) })
		defer unhook()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// Stopping reports whether ctx ended because the server is shutting down.
func Stopping(ctx context.Context) bool {
	return ctx.Err() != nil && errors.Is(context.Cause(ctx), ErrStopping)
}

// Hold returns a context that keeps a request released by a shutdown waiting.
//
// It holds only when ctx ended because the server is stopping and the request
// came through Release; otherwise ok is false and the caller should treat ctx
// as the client being gone, which is what every done context meant before.
//
// The held context keeps ctx's values and ends when the first of these
// happens: the client goes away (its cause is then the client context's), the
// shutdown window reaches its margin (ErrWindowClosed), or release is called.
// A client that is already gone yields a context that is already done, so a
// handler never mistakes it for one it can still answer. Call release when the
// wait is over.
func Hold(ctx context.Context) (held context.Context, release context.CancelFunc, ok bool) {
	var cause *stopping
	if ctx.Err() == nil || !errors.As(context.Cause(ctx), &cause) {
		return nil, nil, false
	}
	client, found := ctx.Value(clientKey{}).(context.Context)
	if !found {
		return nil, nil, false
	}

	waiting, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	if client.Err() != nil {
		// Decided here rather than left to AfterFunc, which would run it on
		// another goroutine: in the meantime the handler could read a finished
		// run and write to a connection that is already closed. Decided before
		// the deadline is attached, too, so a client that left after the window
		// closed is still reported as gone rather than as owed an answer.
		cancel(context.Cause(client))
	}
	bounded, cancelBound := context.WithDeadlineCause(waiting, cause.holdUntil, ErrWindowClosed)
	unhook := context.AfterFunc(client, func() { cancel(context.Cause(client)) })
	return bounded, func() {
		unhook()
		cancelBound()
		cancel(context.Canceled)
	}, true
}

// WindowClosed reports whether a held context ended because the shutdown window
// ran out, which is the one ending that still leaves a caller to answer.
func WindowClosed(ctx context.Context) bool {
	return ctx.Err() != nil && errors.Is(context.Cause(ctx), ErrWindowClosed)
}
