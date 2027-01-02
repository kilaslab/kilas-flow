package jsworker

import (
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/pyrun"
)

// Workers that run Python (see doc.go) are the kilasflow binary like those of goja, with
// internal/pyrun in goja's place, and are confined as those of Node.js are: wholly, or
// they do not start.

// pythonReady bounds how long such a worker may take to start: it boots an interpreter
// first, which takes a sixth of a second of a processor of its own.
const pythonReady = time.Minute

// pythonAllowance is what a Python worker may hold beside its interpreter's memory: its
// input and its results on their way, and the interpreter's own code and image.
const pythonAllowance = 256 << 20

// pythonWords puts what a run is told of a failure in the words of the Python keys.
var pythonWords = strings.NewReplacer(
	"the JavaScript engine failed", "Python failed",
	"code.javascript_heap_ceiling_mb", "code.python_memory_mb",
	"code.javascript_max_concurrent", "code.python_max_concurrent",
)

// inWords is err as the pool's language says it.
func (pool *Pool) inWords(err error) error {
	var limit *jsrun.LimitError
	if !pool.python || !errors.As(err, &limit) {
		return err
	}
	return &jsrun.LimitError{Detail: pythonWords.Replace(err.Error()), Cause: limit.Cause}
}

// language is what the pool's workers run, for the log.
func (pool *Pool) language() string {
	if pool.python {
		return "Python"
	}
	return "JavaScript"
}

// bootPython starts the interpreter of a worker that has read its hello, before the
// worker gives up what it will not need: no job's code has run yet.
func bootPython(hello message) (*pyrun.Runner, error) {
	runner, err := pyrun.New(hello.HeapCeiling)
	// Booting leaves several times what the image holds.
	debug.FreeOSMemory()
	return runner, err
}

// wholly refuses to go on in a worker that is not in a landlock domain. The namespaces
// are the server's doing, and it starts no Python worker without them.
func wholly(confined confinement) error {
	if slices.ContainsFunc(confined.Active, func(layer string) bool { return strings.HasPrefix(layer, layerLandlock) }) {
		return nil
	}
	for _, missing := range confined.Missing {
		if strings.HasPrefix(missing, layerLandlock) {
			return fmt.Errorf("%s, and Python runs only with it", missing)
		}
	}
	return fmt.Errorf("no %s, and Python runs only with it", layerLandlock)
}
