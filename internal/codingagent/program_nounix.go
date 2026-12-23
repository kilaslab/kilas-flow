//go:build !unix

package codingagent

import (
	"context"
	"errors"
)

// RunProgram runs nothing here: this platform has no supervisor.
func RunProgram(context.Context, Program) (ProgramEnd, error) {
	return ProgramEnd{}, errors.New("commands run on Linux and macOS only")
}
