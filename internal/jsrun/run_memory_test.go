package jsrun_test

import (
	"errors"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// Items that code returns are counted before they are read into the server:
// twenty thousand of them are 400 kB of text and 14 MB of maps.
func TestWhatCodeReturnsIsCountedBeforeItIsRead(t *testing.T) {
	run := func(limit int64) error {
		account := runmemory.New(limit, false).Account()
		defer account.Close()
		ctx, step := runmemory.Begin(t.Context(), account)
		defer step.End()
		_, err := newRunner().Run(ctx, jsrun.Task{
			Source: `return Array.from({length: 20000}, () => ({json: {a: 1}}))`, Mode: jsrun.ModeAllItems,
		})
		return err
	}
	var tooMuch *runmemory.TooMuch
	if err := run(8 << 20); !errors.As(err, &tooMuch) {
		t.Errorf("with 8 MB for it, it ended with %v", err)
	}
	if err := run(64 << 20); err != nil {
		t.Errorf("with 64 MB for it, it ended with %v", err)
	}
}
