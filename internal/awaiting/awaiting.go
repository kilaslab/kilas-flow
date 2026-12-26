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
	"time"
)

// Run is a run whose steps wait.
type Run interface {
	// Waits is called by a step that waits from now on and holds so many bytes for
	// that. It calls done, once, before it goes on, which may take until there is a
	// place for the run.
	Waits(holds int64) (done func())
	// Got is called with what a step has received.
	Got(bytes int64)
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
	// bodyWhile is how much of an answer comes before its reader is no longer one that
	// waits. Most answers of models are shorter. More is data that the run holds.
	bodyWhile = 64 << 10
	// mostSent is how much a request may bring along for its sender to wait without a
	// place.
	mostSent = 1 << 20
	// sentCopies is how often a step holds what it sends: as text, and what that was
	// made of.
	sentCopies = 3
)

// Do is client.Do for a step that waits. It does so until the body of the answer has
// come or was closed: what comes in time is not lost while the run waits for a place.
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
	response.Body = &body{ReadCloser: response.Body, run: run, done: done}
	return response, nil
}

type body struct {
	io.ReadCloser
	run  Run
	done func()
	read int
}

func (body *body) Read(into []byte) (int, error) {
	n, err := body.ReadCloser.Read(into)
	body.read += n
	body.run.Got(int64(n))
	if err != nil || body.read >= bodyWhile {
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
		body.done()
		body.done = nil
	}
}
