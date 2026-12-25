package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

// A run asks for the memory of what it starts with before it reads it, unless
// that is little, or in the memory of its caller.
func TestAnInputIsCountedBeforeItIsRead(t *testing.T) {
	objects := func(count int) json.RawMessage {
		return json.RawMessage(`{"rows":[` + strings.TrimSuffix(strings.Repeat(`{"a":1},`, count), ",") + `]}`)
	}
	pool := runmemory.New(32<<20, false)
	account := pool.Account()
	ctx := runmemory.With(t.Context(), account)
	for _, small := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(`{"a":1}`), objects(600)} {
		if _, counted, err := readInput(ctx, small); err != nil || counted || account.Data() != 0 {
			t.Errorf("%.20s is counted: %v, %v", small, counted, err)
		}
	}
	item, counted, err := readInput(ctx, objects(20_000))
	if rows, _ := item.JSON["rows"].([]any); err != nil || !counted || len(rows) != 20_000 {
		t.Fatalf("a large input has %d rows, counted %v, %v", len(rows), counted, err)
	}
	if held, takes := account.Data(), runmemory.Size(item.JSON); held < takes*3/4 || held > takes*3/2 {
		t.Errorf("%d KB are counted for an input that takes %d", held>>10, takes>>10)
	}
	account.Close()

	var tooMuch *runmemory.TooMuch
	refused := pool.Account()
	if _, _, err := readInput(runmemory.With(t.Context(), refused), objects(150_000)); !errors.As(err, &tooMuch) {
		t.Errorf("an input there is no memory for got %v", err)
	}
	refused.Close()

	caller := pool.Account()
	inStep, step := runmemory.Begin(runmemory.With(context.Background(), caller), caller)
	if _, counted, err := readInput(inStep, objects(20_000)); err != nil || counted || caller.Data() != 0 {
		t.Errorf("the input of a sub-workflow: counted %v, %v", counted, err)
	}
	step.End()
	caller.Close()
	if pool.Taken() != 0 {
		t.Errorf("%d bytes are left", pool.Taken())
	}
}
