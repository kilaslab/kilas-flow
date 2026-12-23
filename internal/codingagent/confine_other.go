//go:build !linux

package codingagent

import (
	"errors"
	"os"
)

var errNoConfinement = errors.New("confining an agent needs Linux 6.2 or newer")

func confinementStatus() (string, error) { return "", errNoConfinement }

func confineThread(domain, bool, int) error { return errNoConfinement }

func keepWatch(domain, *os.File) {}

func limitProcess() {}

// Undumpable does nothing outside Linux.
func Undumpable() {}
