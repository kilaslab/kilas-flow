//go:build unix && !linux

package codingagent

import (
	"os"
	"syscall"
)

func selfExecutable() string {
	path, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return path
}

func adoptOrphans() {}

func keepStandardStreams() {}

// endDescendants kills the agent's process group. Outside Linux a process that
// left the group is out of reach; the documentation says so.
func endDescendants(group int) { _ = syscall.Kill(-group, syscall.SIGKILL) }

func killDescendants(group int) { endDescendants(group) }
