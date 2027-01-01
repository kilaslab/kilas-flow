// Package signin answers one question: does this server ask for a sign-in
// right now?
//
// auth.enabled decides it where the operator set it. Where they left it on
// auto, the server's own state does, which it keeps in its database: a new
// server requires a sign-in from its first moment and waits for its owner, one
// that was in use without a sign-in goes on without until somebody creates its
// owner. That can happen while the server runs, in this process, in another
// replica or from the command line, so the answer is asked for each time and
// never kept by the caller.
package signin

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

const (
	// recheck is how long an answer that can still change is used for. It is
	// how long another replica may stay open after the owner was created.
	recheck = time.Second
	// readTimeout bounds one read of the state.
	readTimeout = 5 * time.Second
)

// Store reads the server's state. repository.GORMAuthStore is the store.
type Store interface {
	ReadInstallation(ctx context.Context) (repository.Installation, error)
}

// Gate knows whether this server asks for a sign-in. A nil Gate asks for one.
type Gate struct {
	mode  config.AuthMode
	store Store
	now   func() time.Time

	// known is the last read of the state, or of the failure to read it.
	known atomic.Pointer[reading]
	// reading serialises reads, so a crowd that finds the answer old waits for
	// one read of it.
	reading sync.Mutex
}

type reading struct {
	state repository.Installation
	err   error
	at    time.Time
}

// New builds the gate of a server.
func New(mode config.AuthMode, store Store) *Gate {
	return &Gate{mode: mode, store: store, now: time.Now}
}

// Fixed is a gate that keeps no state, for a server put together without a
// database: it asks for a sign-in unless the mode is an outright false.
func Fixed(mode config.AuthMode) *Gate {
	if mode != config.AuthOff {
		mode = config.AuthOn
	}
	return New(mode, nil)
}

// On says whether this server asks for a sign-in now. It answers true when the
// state cannot be read.
//
// That is the right answer for closing something, and only for that. Never use
// it on its own to grant something: true does not say that anybody signed in,
// that this server has an owner, or that the state was read at all. Ask it as
// one more condition beside a check of who is asking.
func (gate *Gate) On(ctx context.Context) bool {
	on, err := gate.Check(ctx)
	return on || err != nil
}

// Check is On for a caller that can tell "yes" from "could not find out". The
// error wraps repository.ErrUnavailable when the database did not answer.
func (gate *Gate) Check(ctx context.Context) (bool, error) {
	if gate == nil {
		return true, nil
	}
	switch gate.mode {
	case config.AuthOn:
		return true, nil
	case config.AuthOff:
		return false, nil
	}
	// Both of the other states require a sign-in, and neither leads back to
	// this one, so an answer other than "open" never has to be asked twice.
	if last := gate.known.Load(); last != nil && last.err == nil && last.state.SignIn != repository.SignInOpen {
		return true, nil
	}
	state, err := gate.State(ctx)
	if err != nil {
		return true, err
	}
	return state.SignIn != repository.SignInOpen, nil
}

// State is what the database says, at most a second old. An owner's server
// never changes again and is not read again.
func (gate *Gate) State(ctx context.Context) (repository.Installation, error) {
	if gate == nil || gate.store == nil {
		return repository.Installation{SignIn: repository.SignInRequired}, nil
	}
	if last := gate.fresh(); last != nil {
		return last.state, last.err
	}
	gate.reading.Lock()
	defer gate.reading.Unlock()
	if last := gate.fresh(); last != nil {
		return last.state, last.err
	}
	// The answer is everybody's, so the request that happens to ask must not be
	// able to end the read by going away.
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
	defer cancel()
	state, err := gate.store.ReadInstallation(readCtx)
	if err != nil {
		err = fmt.Errorf("find out whether this server asks for a sign-in: %w", err)
	}
	// A failure is kept for as long as an answer is: a database that hangs
	// must not hold every request for a timeout of its own, one after another.
	gate.known.Store(&reading{state: state, err: err, at: gate.now()})
	return state, err
}

func (gate *Gate) fresh() *reading {
	last := gate.known.Load()
	switch {
	case last == nil:
		return nil
	case last.err == nil && last.state.SignIn == repository.SignInRequired:
		return last
	case gate.now().Sub(last.at) < recheck:
		return last
	default:
		return nil
	}
}

// NewDefaults says whether this server was made with the defaults of today. One
// that was in use before they changed, or cannot be asked, was not.
func (gate *Gate) NewDefaults(ctx context.Context) bool {
	state, err := gate.State(ctx)
	return err == nil && state.DefaultsVersion > 0
}

// Claimable returns the server's state and whether somebody may still create
// its owner. A server whose operator switched sign-in off outright has no
// owner to create.
func (gate *Gate) Claimable(ctx context.Context) (repository.Installation, bool, error) {
	if gate == nil || gate.store == nil || gate.mode == config.AuthOff {
		return repository.Installation{}, false, nil
	}
	state, err := gate.State(ctx)
	if err != nil {
		return repository.Installation{}, false, err
	}
	return state, state.SignIn != repository.SignInRequired, nil
}

// Forget drops the last answer. The process that creates the owner calls it,
// so the next request is asked to sign in without waiting out the second.
func (gate *Gate) Forget() {
	if gate == nil {
		return
	}
	// Under the lock a read holds: one that began before the change must not
	// put the old answer back afterwards.
	gate.reading.Lock()
	defer gate.reading.Unlock()
	gate.known.Store(nil)
}
