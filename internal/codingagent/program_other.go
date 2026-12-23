//go:build !linux

package codingagent

import "errors"

func programConfinement() error {
	return errors.New("confining a command needs Linux 6.12 or newer")
}

// treeUse is unknown outside Linux: there a command's memory and processes are
// not limited.
func treeUse(int) (int64, int, int, bool) { return 0, 0, 0, false }

func programShare(int, int) (int, int, error) { return 0, 0, errNoConfinement }

func placesShort() bool { return false }

func roomFor(int, int) bool { return true }

type follower struct{ held int }

func (*follower) customers(int, int) {}

func limitProcesses(int, int, bool, bool, bool, int) error { return errNoConfinement }

func endFirst() {}
