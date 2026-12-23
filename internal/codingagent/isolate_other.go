//go:build !linux

package codingagent

import (
	"errors"
	"net"
	"os"
	"syscall"
)

var errNoIsolation = errors.New("a run has a network of its own on Linux only")

func isolates() bool { return false }

func isolateProcess(*syscall.SysProcAttr)                {}
func keepIdentity(int, int) error                        { return nil }
func endWithParent(*syscall.SysProcAttr)                 {}
func socketPair() (*os.File, *os.File, error)            { return nil, nil, errNoIsolation }
func openPorts([]int, int) error                         { return errNoIsolation }
func receivePorts(*os.File, int) ([]net.Listener, error) { return nil, errNoIsolation }
