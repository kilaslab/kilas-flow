// Package awaiting tells the engine when a step of a run does nothing but wait for
// another service to answer. Such a run needs none of the few places for runs that
// work at once, so others get on meanwhile.
package awaiting

import (
	"context"
	"io"
)

type beginKey struct{}

// With is ctx for the steps of a run. begin is called when one of them begins to
// wait, and what it returns when that one has something to do again, which may take
// until there is a place for it. Steps that work beside each other wait each for
// itself.
func With(ctx context.Context, begin func() (done func())) context.Context {
	return context.WithValue(ctx, beginKey{}, begin)
}

// Stay is ctx for a step that others wait for while it waits, because it holds something
// that they need as well: a lock, or one of a few processes. A run that left its place
// then could have to wait for one of those to have it again.
func Stay(ctx context.Context) context.Context {
	if ctx.Value(beginKey{}) == nil {
		return ctx
	}
	return With(ctx, nil)
}

// Begin is called by a step that waits from now on. It calls done, once, before it
// goes on.
func Begin(ctx context.Context) (done func()) {
	if begin, _ := ctx.Value(beginKey{}).(func() func()); begin != nil {
		return begin()
	}
	return func() {}
}

// bodyWhile is how much of an answer may have come while its reader still counts as
// one that waits. Most answers of models that come word by word are shorter. More is
// data that the run holds, and nothing bounds how many runs wait but what they hold.
const bodyWhile = 64 << 10

// Body is an answer's body whose reader waits for what is still to come.
func Body(ctx context.Context, body io.ReadCloser) io.ReadCloser {
	if begin, _ := ctx.Value(beginKey{}).(func() func()); begin != nil {
		return &reader{ReadCloser: body, begin: begin}
	}
	return body
}

type reader struct {
	io.ReadCloser
	begin func() func()
	read  int
}

func (reader *reader) Read(into []byte) (int, error) {
	if reader.read < bodyWhile {
		defer reader.begin()()
	}
	n, err := reader.ReadCloser.Read(into)
	reader.read += n
	return n, err
}
