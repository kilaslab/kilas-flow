//go:build !linux || race || !(arm64 || (amd64 && !amd64.v2))

package pyrun

import (
	"errors"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
)

// Unsupported says why this build has no Python, or "" when it has. Other systems
// cannot confine it; the race detector would take many minutes to compile it; and the
// assembly an amd64 build for newer processors alone would use has not been read.
const Unsupported = "this build of KilasFlow has no Python: it needs Linux on amd64 (GOAMD64=v1) or arm64"

// Runner runs nothing here.
type Runner struct{}

// New fails.
func New(uint64) (*Runner, error) { return nil, errors.New(Unsupported) }

// Execute is never reached.
func (*Runner) Execute(jsrun.Job) (jsrun.Executed, error) {
	return jsrun.Executed{}, errors.New(Unsupported)
}

// Stuck is never reached.
func (*Runner) Stuck() bool { return false }
