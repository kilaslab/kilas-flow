//go:build !linux

package codingagent

import "errors"

func programConfinement() error {
	return errors.New("confining a command needs Linux 6.12 or newer")
}

// treeUse is unknown outside Linux: there a command's memory and processes are
// not limited.
func treeUse(int) (int64, int, bool) { return 0, 0, false }

func limitProcesses(int, bool) error { return errNoConfinement }

func endFirst() {}
