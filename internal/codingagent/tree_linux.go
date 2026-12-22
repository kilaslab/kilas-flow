//go:build linux

package codingagent

import (
	"bytes"
	"os"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// selfExecutable is the running binary, even after an upgrade replaced the file
// it was started from.
func selfExecutable() string { return "/proc/self/exe" }

// adoptOrphans makes this process the parent of any descendant whose own parent
// ends, so a process cannot leave by detaching itself.
func adoptOrphans() { _ = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) }

// keepStandardStreams closes every descriptor but the first three when the
// program starts, whatever this process was handed.
func keepStandardStreams() { _ = unix.CloseRange(3, ^uint(0)>>33, unix.CLOSE_RANGE_CLOEXEC) }

// endDescendants kills every descendant of this process and returns when there
// is none. It looks again after each round, since a process may start another
// between being listed and being killed.
func endDescendants(group int) {
	for {
		killDescendants(group)
		for {
			pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
			if err == syscall.EINTR {
				continue
			}
			if err != nil {
				return // ECHILD: nothing is left.
			}
			if pid == 0 {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// killDescendants kills every process below this one, once.
func killDescendants(int) {
	for _, pid := range descendants(os.Getpid()) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

// descendants lists the processes below root.
func descendants(root int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	children := map[int][]int{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil {
			continue
		}
		// The command's name is in brackets and may hold anything, a bracket
		// included, so the fields are read from the last one.
		fields := bytes.Fields(stat[bytes.LastIndexByte(stat, ')')+1:])
		if len(fields) < 2 {
			continue
		}
		parent, _ := strconv.Atoi(string(fields[1]))
		children[parent] = append(children[parent], pid)
	}
	var found []int
	for queue := []int{root}; len(queue) > 0; queue = queue[1:] {
		found = append(found, children[queue[0]]...)
		queue = append(queue, children[queue[0]]...)
	}
	return found
}
