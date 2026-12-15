package shutdown_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/shutdown"
)

func TestMarginIsAQuarterOfTheWindowCappedAtASecond(t *testing.T) {
	for _, tc := range []struct {
		window, want time.Duration
	}{
		{0, 0},
		{-time.Second, 0},
		{400 * time.Millisecond, 100 * time.Millisecond},
		{4 * time.Second, time.Second},
		// The default server.shutdown_timeout.
		{15 * time.Second, time.Second},
		{time.Hour, time.Second},
	} {
		if got := shutdown.Margin(tc.window); got != tc.want {
			t.Errorf("Margin(%s) = %s, want %s", tc.window, got, tc.want)
		}
	}
}

// serveOnce runs one request through Release with a client context the test
// controls, and hands the handler's own context to inspect while the handler is
// still running. inspect runs inside the handler, so the request is live.
func serveOnce(t *testing.T, stopping context.Context, client context.Context, inspect func(ctx context.Context)) {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/webhook/x", nil).WithContext(client)
	ran := false
	shutdown.Release(stopping, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		ran = true
		inspect(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), request)
	if !ran {
		t.Fatal("the handler behind Release never ran")
	}
}

func TestReleaseEndsTheRequestAtTheSignalWithTheStoppingCause(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	client, leave := context.WithCancel(context.Background())
	defer leave()

	serveOnce(t, stopping, client, func(ctx context.Context) {
		if ctx.Err() != nil {
			t.Fatalf("the request context was done before the signal: %v", context.Cause(ctx))
		}
		stop(shutdown.Cause(time.Now(), 10*time.Second))
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the request context was not released at the signal")
		}
		if !shutdown.Stopping(ctx) {
			t.Errorf("cause = %v, want one matching ErrStopping", context.Cause(ctx))
		}
		if !errors.Is(context.Cause(ctx), shutdown.ErrStopping) {
			t.Errorf("errors.Is(cause, ErrStopping) = false for %v", context.Cause(ctx))
		}
		// The client is still connected: a release is not a disconnect.
		if client.Err() != nil {
			t.Error("releasing the request cancelled the client's own context")
		}
	})
}

func TestARequestArrivingAfterTheSignalIsReleasedAtOnce(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	stop(shutdown.Cause(time.Now(), 10*time.Second))

	serveOnce(t, stopping, context.Background(), func(ctx context.Context) {
		// Already ended when the handler first looks, not a moment later: a
		// handler that checks on entry must never take a request that arrived
		// after the signal for one the server still accepts.
		if ctx.Err() == nil {
			t.Fatal("a request served after the signal reached the handler with a live context")
		}
		if !shutdown.Stopping(ctx) {
			t.Errorf("cause = %v, want ErrStopping", context.Cause(ctx))
		}
	})
}

func TestHoldDeclinesEverythingButAServerStop(t *testing.T) {
	live := context.Background()
	if _, _, ok := shutdown.Hold(live); ok {
		t.Error("Hold held a context that had not ended")
	}

	gone, leave := context.WithCancel(context.Background())
	leave()
	if _, _, ok := shutdown.Hold(gone); ok {
		t.Error("Hold held a context whose client went away")
	}

	// Stopped with the right cause but never served through Release: there is
	// no client context to watch, so there is nothing safe to hold.
	bare, stopBare := context.WithCancelCause(context.Background())
	stopBare(shutdown.Cause(time.Now(), 10*time.Second))
	if _, _, ok := shutdown.Hold(bare); ok {
		t.Error("Hold held a stopped context that carried no client")
	}

	// Served through Release, but the server was stopped without a Cause: the
	// window is unknown, so the request is released as before.
	stopping, stop := context.WithCancel(context.Background())
	serveOnce(t, stopping, context.Background(), func(ctx context.Context) {
		stop()
		<-ctx.Done()
		if shutdown.Stopping(ctx) {
			t.Error("a plain cancel was reported as a server stop")
		}
		if _, _, ok := shutdown.Hold(ctx); ok {
			t.Error("Hold held a request released by a plain cancel")
		}
	})
}

type valueKey struct{}

func TestHoldWaitsUntilTheWindowLessItsMarginAndSaysSo(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	client := context.WithValue(context.Background(), valueKey{}, "kept")

	serveOnce(t, stopping, client, func(ctx context.Context) {
		now := time.Now()
		// Long enough that a loaded CI runner descheduling this goroutine
		// between the signal and Hold cannot use up the hold before the
		// assertion that it is still live; short enough to wait out.
		window := 2 * time.Second
		stop(shutdown.Cause(now, window))
		<-ctx.Done()

		held, release, ok := shutdown.Hold(ctx)
		if !ok {
			t.Fatalf("Hold declined a request released by a server stop (cause %v)", context.Cause(ctx))
		}
		defer release()
		if held.Err() != nil {
			t.Fatalf("the held context was already done: %v", context.Cause(held))
		}
		if got := held.Value(valueKey{}); got != "kept" {
			t.Errorf("held context value = %v, want the request's own values carried", got)
		}
		deadline, has := held.Deadline()
		if want := now.Add(window - shutdown.Margin(window)); !has || !deadline.Equal(want) {
			t.Errorf("held deadline = %v (set %v), want %v: the window less its margin", deadline, has, want)
		}

		select {
		case <-held.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the held context outlived the shutdown window")
		}
		if !shutdown.WindowClosed(held) {
			t.Errorf("cause = %v, want ErrWindowClosed", context.Cause(held))
		}
	})
}

func TestHoldEndsTheMomentTheClientLeavesAndDoesNotCallItTheWindow(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	client, leave := context.WithCancel(context.Background())
	defer leave()

	serveOnce(t, stopping, client, func(ctx context.Context) {
		stop(shutdown.Cause(time.Now(), time.Hour))
		<-ctx.Done()
		held, release, ok := shutdown.Hold(ctx)
		if !ok {
			t.Fatal("Hold declined a request released by a server stop")
		}
		defer release()

		leave()
		select {
		case <-held.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the held context did not end when the client left")
		}
		if shutdown.WindowClosed(held) {
			t.Error("a client leaving was reported as the window closing, which would answer nobody")
		}
		if !errors.Is(context.Cause(held), context.Canceled) {
			t.Errorf("cause = %v, want the client's own cancellation", context.Cause(held))
		}
	})
}

func TestHoldOfAClientAlreadyGoneIsDoneBeforeItReturns(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	client, leave := context.WithCancel(context.Background())

	serveOnce(t, stopping, client, func(ctx context.Context) {
		// The window has already run out and the client has already left. Both
		// end the wait; only the client leaving is true of the connection, so
		// that is the reason reported — never one that would write a 503 to a
		// socket nobody reads.
		stop(shutdown.Cause(time.Now().Add(-time.Hour), time.Second))
		<-ctx.Done()
		leave()

		held, release, ok := shutdown.Hold(ctx)
		if !ok {
			t.Fatal("Hold declined a request released by a server stop")
		}
		defer release()
		if held.Err() == nil {
			t.Fatal("Hold returned a live context for a client that had already left")
		}
		if shutdown.WindowClosed(held) {
			t.Error("a gone client was reported as owed an answer")
		}
	})
}

func TestReleasingAHoldIsNotTheWindowClosing(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)

	serveOnce(t, stopping, context.Background(), func(ctx context.Context) {
		stop(shutdown.Cause(time.Now(), time.Hour))
		<-ctx.Done()
		held, release, ok := shutdown.Hold(ctx)
		if !ok {
			t.Fatal("Hold declined a request released by a server stop")
		}
		release()
		if held.Err() == nil {
			t.Fatal("release left the held context running")
		}
		if shutdown.WindowClosed(held) {
			t.Error("release was reported as the window closing")
		}
	})
}

func TestUnstoppedOutlivesTheSignalAndKeepsTheRequestsValues(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	client, leave := context.WithCancel(context.Background())
	defer leave()

	request := httptest.NewRequest(http.MethodPost, "/webhook/x", nil).WithContext(client)
	shutdown.Release(stopping, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// A value a middleware added after Release, as a router does.
		ctx := context.WithValue(r.Context(), valueKey{}, "kept")
		unstopped, release := shutdown.Unstopped(ctx)
		defer release()

		stop(shutdown.Cause(time.Now(), time.Hour))
		<-ctx.Done()
		if !shutdown.Stopping(ctx) {
			t.Fatalf("the request context ended with %v, want the stop", context.Cause(ctx))
		}
		if unstopped.Err() != nil {
			t.Fatalf("the signal ended the unstopped context: %v", context.Cause(unstopped))
		}
		if got, _ := unstopped.Value(valueKey{}).(string); got != "kept" {
			t.Errorf("value = %q, want the request's own values carried over", got)
		}
		// Hold still sees the request as released by the stop: Unstopped
		// changes nothing about the request's own context.
		if _, releaseHold, ok := shutdown.Hold(ctx); !ok {
			t.Error("Hold declined the request after Unstopped was taken from it")
		} else {
			releaseHold()
		}
	})).ServeHTTP(httptest.NewRecorder(), request)
}

func TestUnstoppedEndsWhenTheClientLeaves(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	client, leave := context.WithCancelCause(context.Background())
	defer leave(nil)
	gone := errors.New("the client hung up")

	serveOnce(t, stopping, client, func(ctx context.Context) {
		unstopped, release := shutdown.Unstopped(ctx)
		defer release()
		// The stop first, then the client: only the second ends it.
		stop(shutdown.Cause(time.Now(), time.Hour))
		<-ctx.Done()
		if unstopped.Err() != nil {
			t.Fatalf("the signal ended the unstopped context: %v", context.Cause(unstopped))
		}
		leave(gone)
		select {
		case <-unstopped.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the unstopped context outlived its client")
		}
		if !errors.Is(context.Cause(unstopped), gone) {
			t.Errorf("cause = %v, want the client's own", context.Cause(unstopped))
		}
		if shutdown.Stopping(unstopped) {
			t.Error("a client leaving was reported as the server stopping")
		}
	})
}

func TestUnstoppedOfAClientAlreadyGoneIsDoneBeforeItReturns(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	client, leave := context.WithCancel(context.Background())

	serveOnce(t, stopping, client, func(ctx context.Context) {
		leave()
		unstopped, release := shutdown.Unstopped(ctx)
		defer release()
		if unstopped.Err() == nil {
			t.Fatal("Unstopped returned a live context for a client that had already left")
		}
	})
}

func TestReleasingUnstoppedEndsIt(t *testing.T) {
	stopping, stop := context.WithCancelCause(context.Background())
	defer stop(nil)

	serveOnce(t, stopping, context.Background(), func(ctx context.Context) {
		unstopped, release := shutdown.Unstopped(ctx)
		release()
		if unstopped.Err() == nil {
			t.Fatal("release left the unstopped context running")
		}
	})
}

func TestUnstoppedLeavesAContextThatDidNotComeThroughReleaseAsItIs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), valueKey{}, "own"))
	unstopped, release := shutdown.Unstopped(ctx)
	defer release()
	if unstopped != ctx {
		t.Fatal("Unstopped replaced a context that has no client of its own")
	}
	// It is the caller's context, so its cancellation is still the caller's.
	cancel()
	if unstopped.Err() == nil {
		t.Error("the returned context ignored its own cancellation")
	}
}
