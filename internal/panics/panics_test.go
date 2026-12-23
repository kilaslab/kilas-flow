package panics_test

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/panics"
)

// The Go runtime's own panics are written out, since they name types and sizes
// only. What any other says may quote an item or a credential, so the log has
// its type, and always the place.
func TestOnlyTheRuntimesOwnWordsAreLogged(t *testing.T) {
	for name, test := range map[string]struct {
		work func() error
		want string
	}{
		"runtime":   {func() error { var none map[string]int; none["a"] = 1; return nil }, "assignment to entry in nil map"},
		"assertion": {func() error { var value any = "s3cret"; _ = value.(float64); return nil }, "interface {} is string, not float64"},
		"text":      {func() error { panic("s3cret") }, "a value of type string"},
		"error":     {func() error { panic(errors.New("s3cret")) }, "a value of type *errors.errorString"},
		"carried":   {func() error { panic(carried()) }, "a value of type string"},
	} {
		var logged bytes.Buffer
		err := panics.Catch(slog.New(slog.NewTextHandler(&logged, nil)), "a test", test.work, "run", "r-1")
		if !errors.Is(err, panics.ErrStopped) {
			t.Errorf("%s: error = %v", name, err)
		}
		for _, want := range []string{test.want, `msg="a test panicked"`, "run=r-1", "panics_test.go"} {
			if !strings.Contains(logged.String(), want) {
				t.Errorf("%s: the log lacks %q: %s", name, want, logged.String())
			}
		}
		if strings.Contains(logged.String()+err.Error(), "s3cret") {
			t.Errorf("%s: the panic's text got out: %s", name, logged.String())
		}
		if name == "carried" && !strings.Contains(logged.String(), "panics_test.elsewhere") {
			t.Errorf("the log lacks the stack the panic was raised on: %s", logged.String())
		}
	}
	away := errors.New("away")
	if err := panics.Catch(nil, "a test", func() error { return away }); err != away {
		t.Errorf("error = %v, want the work's own", err)
	}
}

func carried() (taken *panics.Carried) {
	done := make(chan struct{})
	go elsewhere(done, &taken)
	<-done
	return taken
}

func elsewhere(done chan struct{}, taken **panics.Carried) {
	defer close(done)
	defer func() { *taken = panics.Carry(recover()) }()
	panic("s3cret")
}
