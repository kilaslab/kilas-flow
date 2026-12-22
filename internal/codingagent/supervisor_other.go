//go:build !unix

package codingagent

import (
	"context"
	"errors"
	"io"
	"net"
)

type command struct {
	Path   string
	Args   []string
	Env    []string
	Dir    string
	Stdin  string
	Domain *domain

	Isolate bool
	Listen  []int
	Serve   func([]net.Listener)
}

type exit struct {
	Code    int
	Signal  string
	Failure string
}

var errNoSupervisor = errors.New("coding agents run on Linux and macOS only")

// ServeRole does nothing here: this platform starts no supervisor.
func ServeRole() (int, bool) { return 0, false }

type supervised struct{ Stdout, Stderr io.ReadCloser }

func start(command) (*supervised, error) { return nil, errNoSupervisor }
func (*supervised) Stop()                {}
func (*supervised) Wait() (exit, error)  { return exit{}, errNoSupervisor }

func output(context.Context, command, int64) (string, exit, error) {
	return "", exit{}, errNoSupervisor
}
