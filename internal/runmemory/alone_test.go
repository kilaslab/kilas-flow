package runmemory

import (
	"errors"
	"testing"
)

// A run that starts again alone is alone, also one that starts with no data of its own.
func TestARunThatStartsWithNothingIsAlone(t *testing.T) {
	pool := New(160*mb, true)
	first, second := pool.Account(), pool.Account()
	if err := first.GoOn(Ask{}, 160*mb); err != nil {
		t.Fatal(err)
	}
	if err := second.GoOn(Ask{}, 160*mb); !errors.Is(err, ErrBusy) {
		t.Errorf("a second one begins beside it: %v", err)
	}
	first.Close()
	if err := second.GoOn(Ask{}, 160*mb); err != nil {
		t.Errorf("the second one, once the first is over: %v", err)
	}
	second.Close()
	if len(pool.large) != 0 {
		t.Errorf("%d are counted after the end", len(pool.large))
	}
}
