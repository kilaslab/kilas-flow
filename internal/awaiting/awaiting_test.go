package awaiting_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/awaiting"
)

// counting is a context that counts who waits now and how many ever did.
func counting(t *testing.T) (ctx context.Context, now, all *int) {
	now, all = new(int), new(int)
	return awaiting.With(t.Context(), func() func() {
		*now++
		*all++
		return func() { *now-- }
	}), now, all
}

func TestAStepThatWaitsSaysSo(t *testing.T) {
	ctx, now, all := counting(t)
	done := awaiting.Begin(ctx)
	if *now != 1 {
		t.Error("nobody heard that it waits")
	}
	if done(); *now != 0 {
		t.Error("nobody heard that it goes on")
	}
	awaiting.Begin(t.Context())()
	if awaiting.Begin(awaiting.Stay(ctx))(); *all != 1 {
		t.Error("a step that others wait for said that it waits")
	}
	if awaiting.Stay(t.Context()) != t.Context() {
		t.Error("a context that nobody listens to was changed")
	}
}

// A body counts as waited for while little of it has come. The rest is data to be read.
func TestTheBeginningOfABodyIsWaitedFor(t *testing.T) {
	ctx, now, all := counting(t)
	body := awaiting.Body(ctx, io.NopCloser(strings.NewReader(strings.Repeat("x", 200<<10))))
	into, waited := make([]byte, 16<<10), 0
	for read := 0; ; {
		n, err := body.Read(into)
		if read += n; err == io.EOF {
			if read != 200<<10 {
				t.Errorf("%d bytes came", read)
			}
			break
		}
		if waited = *all; read >= 80<<10 && waited != 4 || *now != 0 {
			t.Fatalf("after %d bytes %d reads waited, %d still do", read, waited, *now)
		}
	}
	plain := io.NopCloser(strings.NewReader("x"))
	if awaiting.Body(t.Context(), plain) != plain {
		t.Error("a body that nobody asks about was changed")
	}
}
