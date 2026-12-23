package codingagent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A server that finds no place for a thread ends, and a program can take a great
// many places in the time between two looks at it. So the kernel holds each program
// to a limit, and the looks end one that has more than its part.
//
// The kernel counts processes and threads alike, and counts them for a user: with a
// user namespace of its own a program and its supervisor alone, and otherwise
// everything of that user, the server and all other programs included. A container
// or a service has a number of its own besides, for all in it.

const (
	// otherThreads is for what the server itself starts while a program runs.
	otherThreads = 256
	// noRoom is where a program is better not started.
	noRoom = 32
)

// places is what this process and all beside it may still take, under the least of
// the limits around them.
type places struct {
	bounded    bool
	most, free uint64
}

// reserve is what is kept for the server.
func (around places) reserve() uint64 { return min(max(around.most/8, 64), 512) }

func (around *places) limit(most, now uint64) {
	free := most - min(now, most)
	if !around.bounded || most < around.most {
		around.most = most
	}
	if !around.bounded || free < around.free {
		around.free = free
	}
	around.bounded = true
}

// share is how many threads each of the customers' programs may have, of which
// places run at once. Half of what a container has is theirs, so that they never
// take the owner's. It is an error where that is too few to run one.
func share(processes, places int, around places) (int, error) {
	threads := uint64(max(threadsEach*processes, fewestThreads))
	if around.bounded {
		threads = min(threads, (around.most-min(around.reserve(), around.most))/2/uint64(max(places, 1)))
		if threads < noRoom {
			return 0, fmt.Errorf("the container or service KilasFlow runs in may have %d processes and threads, too few for %d commands of other workspaces at once; raise that limit (pids_limit, TasksMax), or lower commands.max_concurrent", around.most, places)
		}
	}
	return int(threads), nil
}

// programShare is share on this machine.
func programShare(processes, places int) (int, error) {
	around := placesAround(os.DirFS("/"))
	var own unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &own); err == nil && own.Cur != unix.RLIM_INFINITY && os.Geteuid() != 0 {
		around.limit(own.Cur, 0)
	}
	return share(processes, places, around)
}

var errNoPlaces = errors.New("too many processes run beside KilasFlow for one more command; try again when some have ended, or raise the limit of its container or service (pids_limit, TasksMax)")

// limitProcesses holds the calling process, which is about to become a program, to
// threads of its own, where the kernel counts it alone. Where it counts all of the
// user's, the limit is the same for whoever comes: what all programs together may
// take beside what there is now, short of the server's reserve. A customer's is
// lower, so that the owner's still start something when customers took all of theirs.
func limitProcesses(threads, together int, alone, customer bool) error {
	if threads <= 0 {
		return nil
	}
	var own unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &own); err != nil {
		return err
	}
	limit := uint64(threads)
	if !alone {
		counted, err := countedProcesses()
		if err != nil {
			return fmt.Errorf("the processes of KilasFlow's user could not be counted (%w)", err)
		}
		around := placesAround(os.DirFS("/"))
		if own.Cur != unix.RLIM_INFINITY {
			around.limit(own.Cur, counted)
		}
		kept := around.reserve()
		if customer {
			together /= 2
			kept += (around.most - min(around.most, kept)) / 4
		}
		limit = counted + uint64(together) + otherThreads
		if around.bounded {
			if around.free < kept+noRoom {
				return errNoPlaces
			}
			limit = min(limit, counted+around.free-kept)
		}
	}
	limit = min(limit, own.Max)
	if err := unix.Setrlimit(unix.RLIMIT_NPROC, &unix.Rlimit{Cur: limit, Max: limit}); err != nil {
		return fmt.Errorf("its number of processes could not be limited (%w)", err)
	}
	return nil
}

// placesAround reads the control groups around this process.
func placesAround(root fs.FS) places {
	var around places
	groups, err := fs.ReadFile(root, "proc/self/cgroup")
	if err != nil {
		return around
	}
	number := func(folder, name string) (uint64, bool) {
		text, err := fs.ReadFile(root, path.Join(folder, name))
		if err != nil {
			return 0, false
		}
		value, err := strconv.ParseUint(strings.TrimSpace(string(text)), 10, 64)
		return value, err == nil
	}
	for line := range strings.Lines(string(groups)) {
		_, line, _ = strings.Cut(strings.TrimSpace(line), ":")
		controllers, group, _ := strings.Cut(line, ":")
		mounts := []string{"sys/fs/cgroup"}
		if slices.Contains(strings.Split(controllers, ","), "pids") {
			mounts = []string{"sys/fs/cgroup/pids", "sys/fs/cgroup/" + controllers}
		} else if controllers != "" {
			continue
		}
		// A container sees its own group as the root one, and may be told the path
		// it has outside, which is not there, or one that leads out of the root.
		if strings.Contains(group, "..") {
			group = ""
		}
		for _, mounted := range mounts {
			for folder := path.Join(mounted, group); ; folder = path.Dir(folder) {
				if most, limited := number(folder, "pids.max"); limited {
					now, _ := number(folder, "pids.current")
					around.limit(most, now)
				}
				if len(folder) <= len(mounted) {
					break
				}
			}
		}
	}
	return around
}

// countedProcesses is how many processes the kernel counts for this one's user.
// Nothing tells: /proc shows a container its own only. So it asks for a process
// under one limit after another, in a way that never makes any: the kernel looks at
// the limit first, and then at the address for the new one's handle, which is none.
//
// Under a low limit this program could not start a thread either, so nothing here
// lets the runtime want one: the calls are raw and a few microseconds each.
func countedProcesses() (uint64, error) {
	var before unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &before); err != nil {
		return 0, err
	}
	low, high := uint64(0), min(before.Max, 1<<22)
	tried := unix.Rlimit{Max: before.Max}
	var failed unix.Errno
	for low < high {
		tried.Cur = low + (high-low)/2
		if _, _, failed = unix.RawSyscall6(unix.SYS_PRLIMIT64, 0, unix.RLIMIT_NPROC, uintptr(unsafe.Pointer(&tried)), 0, 0, 0); failed != 0 {
			break
		}
		made, _, answer := unix.RawSyscall6(unix.SYS_CLONE, unix.CLONE_PIDFD|uintptr(unix.SIGCHLD), 0, 1, 0, 0, 0)
		if answer == 0 {
			// A kernel before 5.2 does not know the handle and made a process.
			if made == 0 {
				unix.RawSyscall(unix.SYS_EXIT_GROUP, 0, 0, 0)
			}
			unix.RawSyscall6(unix.SYS_WAIT4, made, 0, 0, 0, 0, 0)
			answer = unix.EFAULT
		}
		if answer == unix.EAGAIN {
			low = tried.Cur + 1
		} else if answer == unix.EFAULT {
			high = tried.Cur
		} else {
			failed = answer
			break
		}
	}
	_, _, restored := unix.RawSyscall6(unix.SYS_PRLIMIT64, 0, unix.RLIMIT_NPROC, uintptr(unsafe.Pointer(&before)), 0, 0, 0)
	if failed != 0 {
		return 0, failed
	}
	if restored != 0 {
		return 0, restored
	}
	return low, nil
}
