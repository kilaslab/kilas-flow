// Package awaiting tells the engine when a step of a run does nothing but wait for
// another service to answer. Such a run needs none of the few places for runs that
// work at once, so others get on meanwhile.
//
// Only a step that says so counts as one. It may hold nothing that a run with a place
// could wait for, such as a lock or a process: the run may have to wait for one of
// those to have a place again.
package awaiting

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"
)

// Run is a run whose steps wait.
type Run interface {
	// Waits is called by a step that waits from now on and holds so many bytes for
	// that. It calls done, once, before it goes on, which may take until there is a
	// place for the run.
	Waits(holds int64) (done func())
	// Got is called with what a step has received and holds from now on, or no longer
	// where bytes is negative.
	Got(bytes int64)
	// Limit is context.WithTimeout without the time that the run waits for its place.
	Limit(ctx context.Context, most time.Duration) (context.Context, context.CancelFunc)
	// Kept is called once a step is over. What it received is in its data or gone.
	Kept()
}

type runKey struct{}

// With is ctx for the steps of a run. Those that work beside each other wait each for
// itself.
func With(ctx context.Context, run Run) context.Context {
	return context.WithValue(ctx, runKey{}, run)
}

// Stay is ctx for steps that hold what other runs wait for, such as a transaction.
func Stay(ctx context.Context) context.Context {
	if of(ctx) == nil {
		return ctx
	}
	return With(ctx, nil)
}

func of(ctx context.Context) Run {
	run, _ := ctx.Value(runKey{}).(Run)
	return run
}

// Got tells the run of a step that it holds so many bytes more of what it received, or
// less where bytes is negative.
func Got(ctx context.Context, bytes int64) {
	if run := of(ctx); run != nil {
		run.Got(bytes)
	}
}

// Limit is context.WithTimeout for something that waits more than once. The time that
// the run waits for its place in between is not counted.
func Limit(ctx context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	if run := of(ctx); run != nil {
		return run.Limit(ctx, most)
	}
	return context.WithTimeout(ctx, most)
}

// Kept is called once the step of ctx is over.
func Kept(ctx context.Context) {
	if run := of(ctx); run != nil {
		run.Kept()
	}
}

// Pause waits for so long, or until ctx ends, whose error it returns then.
func Pause(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		return ctx.Err()
	}
	if run := of(ctx); run != nil {
		defer run.Waits(0)()
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

const (
	// mostSent is how much a request may bring along for its sender to wait without a
	// place.
	mostSent = 1 << 20
	// sentCopies is how often a step holds what it sends: as text, and what that was
	// made of.
	sentCopies = 3
	// streamed is how much of an event stream there is for each byte of what is kept of
	// it. Models send a few letters in some 300 bytes.
	streamed = 16
)

// Do is client.Do for a step that waits. It does so until the body of the answer has
// come or was closed. The time for that may be limited, and no part of it is lost
// waiting for a place, unless there is no memory left for what comes.
func Do(client *http.Client, request *http.Request) (*http.Response, error) {
	run := of(request.Context())
	sent := request.ContentLength
	if request.Body == nil || request.Body == http.NoBody {
		sent = 0
	} else if sent <= 0 {
		sent = mostSent + 1 // Nobody knows how much it is.
	}
	if run == nil {
		return client.Do(request)
	}
	done := func() {}
	if sent <= mostSent {
		done = run.Waits(sentCopies * sent)
	}
	response, err := client.Do(request)
	if err != nil || response.StatusCode == http.StatusSwitchingProtocols {
		done()
		return response, err
	}
	share := 1
	if strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		share = streamed
	}
	response.Body = &body{ReadCloser: response.Body, run: run, done: done, share: share}
	return response, nil
}

// For is call, which does nothing but send so many bytes to a service and wait for it to
// take them.
func For(ctx context.Context, sends int64, call func() error) error {
	if run := of(ctx); run != nil && sends <= mostSent {
		defer run.Waits(sentCopies * sends)()
	}
	return call()
}

type body struct {
	io.ReadCloser
	run  Run
	done func()
	// read is what came and was not told yet, of which one in share is kept.
	read, share int
}

// tellEvery is how much comes before the run hears of it.
const tellEvery = 32 << 10

func (body *body) Read(into []byte) (int, error) {
	n, err := body.ReadCloser.Read(into)
	if body.read += n; err != nil || body.read >= tellEvery {
		body.run.Got(int64(body.read / body.share))
		body.read = 0
	}
	if err != nil {
		body.end()
	}
	return n, err
}

func (body *body) Close() error {
	err := body.ReadCloser.Close()
	body.end()
	return err
}

func (body *body) end() {
	if body.done != nil {
		done := body.done
		body.done = nil
		done()
	}
}
