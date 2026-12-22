//go:build unix && !linux

package codingagent

import "errors"

func rawConnect(string, string) error { return errors.New("tested on Linux only") }
