package engine_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// Data that is read back is counted with that of the runs: on its own for the
// editor and the API, and as the run's where a run reads it.
func TestDataReadBackIsCountedWithTheRuns(t *testing.T) {
	setup := newLimited(t, 64*megabyte)
	taken := func(want int64, when string) {
		t.Helper()
		if got := setup.pool.Taken(); got != want*megabyte {
			t.Errorf("%s, %d MB are taken, want %d", when, got>>20, want)
		}
	}
	read := func(ctx context.Context, bytes int64) func() {
		t.Helper()
		done, err := setup.service.ReadMemory(ctx, bytes)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}

	done := read(t.Context(), 20*megabyte)
	taken(20, "while it is read")
	done()
	done()
	taken(0, "after it was read")
	read(t.Context(), megabyte)()
	taken(0, "for a small run")

	reads, held, err := setup.service.HoldAnswer(t.Context(), 10*megabyte, 5*megabyte)
	if err != nil {
		t.Fatal(err)
	}
	taken(25, "for an answer that is kept, and reading for it")
	read(reads, 15*megabyte)()
	taken(25, "whatever it reads")
	held.Keep(10 * megabyte)
	taken(10, "while the answer is sent")
	held.Close()
	held.Keep(10 * megabyte)
	taken(0, "after it was sent")

	account := setup.pool.Account()
	account.Hold(10 * megabyte)
	run := runmemory.With(t.Context(), account)
	done = read(run, 20*megabyte)
	if account.Data() != 30*megabyte {
		t.Errorf("the run has %d MB, want what it reads among it", account.Data()>>20)
	}
	done()
	taken(10, "after the run read it")
	within, step := runmemory.Begin(run, account)
	read(within, 20*megabyte)()
	taken(30, "until the step ends")
	step.End()
	taken(10, "after the step")

	if _, err := setup.service.ReadMemory(t.Context(), 70*megabyte); !errors.Is(err, engine.ErrRunTooLarge) {
		t.Errorf("more than there is = %v", err)
	}
	account.Hold(40 * megabyte)
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		_, err := setup.service.ReadMemory(t.Context(), 20*megabyte)
		if waited := time.Since(began); !errors.Is(err, engine.ErrRunReadBusy) || waited != 30*time.Second {
			t.Errorf("with no room for it = %v after %s", err, waited)
		}
	})
	account.Close()
	setup.idle(t)
}
