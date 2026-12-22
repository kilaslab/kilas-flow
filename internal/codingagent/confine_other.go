//go:build !linux

package codingagent

import "errors"

var errNoConfinement = errors.New("confining an agent needs Linux 6.2 or newer")

func confinementStatus() (string, error) { return "", errNoConfinement }

func confineThread(domain) error { return errNoConfinement }

func limitProcess() {}

// Undumpable does nothing outside Linux.
func Undumpable() {}
