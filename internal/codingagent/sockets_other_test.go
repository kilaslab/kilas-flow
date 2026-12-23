//go:build unix && !linux

package codingagent

import "errors"

func peek(int) error { return errors.New("tested on Linux only") }

func rawConnect(string, string) error { return errors.New("tested on Linux only") }

func probe(string, string) []string { return []string{"tested on Linux only"} }
