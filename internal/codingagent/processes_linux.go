package codingagent

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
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
	// set is what the limits that somebody set leave, without the estimate of what
	// the machine can take. None is math.MaxUint64.
	set uint64
}

// reserve is what is kept for the server, and for the supervisors of beside
// programs of each kind, which come before a program's own limit.
func (around places) reserve(beside int) uint64 {
	return min(max(around.most/8, 64+40*uint64(max(beside, 1))), 512, around.most/2)
}

// third is a third of what programs may take.
func (around places) third(beside int) uint64 {
	return (around.most - around.reserve(beside)) / 3
}

// estimate takes in what the machine can take.
func (around *places) estimate(most, now uint64) {
	free := most - min(now, most)
	if !around.bounded {
		*around = places{bounded: true, most: most, free: free, set: math.MaxUint64}
		return
	}
	around.most, around.free = min(around.most, most), min(around.free, free)
}

// limit takes in a limit that somebody set.
func (around *places) limit(most, now uint64) {
	around.estimate(most, now)
	around.set = min(around.set, most-min(now, most))
}

// share is how many threads each of the customers' programs may have, of which
// beside run at once, and most how many one may have while there is plenty. A
// third of what a container has for programs is theirs and a third the owner's,
// whatever the others do. It is an error where that is too few to run one.
func share(processes, beside int, around places) (each, most int, err error) {
	threads := uint64(max(threadsEach*processes, fewestThreads))
	if !around.bounded {
		return int(threads), int(threads), nil
	}
	theirs := around.third(beside)
	part := min(threads, theirs/uint64(max(beside, 1)))
	if part < noRoom {
		return 0, 0, fmt.Errorf("KilasFlow may have %d processes and threads here, too few for %d commands of other workspaces at once; raise the limit of its container or service (pids_limit, TasksMax) or the memory of the machine, or lower commands.max_concurrent", around.most, beside)
	}
	return int(part), int(min(threads, 2*theirs)), nil
}

// programShare is share on this machine.
func programShare(processes, beside int) (each, most int, err error) {
	around := placesAround(os.DirFS("/"))
	each, most, err = share(processes, beside, around)
	var own unix.Rlimit
	if unix.Getrlimit(unix.RLIMIT_NPROC, &own) != nil || own.Cur == unix.RLIM_INFINITY || os.Geteuid() == 0 || err != nil {
		return each, most, err
	}
	around.limit(own.Cur, 0)
	limited, _, err := share(processes, beside, around)
	if limited < each {
		// Nothing tells how much of this one is free, so a part is all there is.
		return limited, limited, err
	}
	return each, most, err
}

// short says whether another customer's program would hardly find a place to start.
// One that has more than its part is ended then, and not only where none is left: the
// next one needs its supervisor too before it is let in.
func (around places) short(beside int) bool {
	const supervisors = 64
	return around.bounded && around.free < around.reserve(beside)+around.third(beside)+noRoom+supervisors
}

func placesShort(beside int) bool { return placesAround(os.DirFS("/")).short(beside) }

var errNeighbours = errors.New("too many processes of KilasFlow's user run outside the container KilasFlow is in; run it as a user that nothing else on the machine has")

// limitProcesses holds the calling process, which is about to become a program, to
// threads of its own, where the kernel counts it alone. Where it counts all of the
// user's, the limit is what ceiling says.
func limitProcesses(threads, beside int, alone, customer, apart bool) error {
	if threads <= 0 {
		return nil
	}
	var own unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &own); err != nil {
		return err
	}
	limit := uint64(threads)
	if !alone {
		counted, around, err := countedAndFree()
		if err != nil {
			return err
		}
		if own.Cur != unix.RLIM_INFINITY {
			around.limit(own.Cur, counted)
		}
		if limit, err = around.ceiling(counted, threads, beside, customer, apart); err != nil {
			return err
		}
	}
	limit = min(limit, own.Max)
	if err := unix.Setrlimit(unix.RLIMIT_NPROC, &unix.Rlimit{Cur: limit, Max: limit}); err != nil {
		return fmt.Errorf("its number of processes could not be limited (%w)", err)
	}
	return nil
}

// ceiling is the limit on all processes of the user while counted run, the same for
// whoever comes: what all programs together may take beside what there is now, short
// of the server's reserve and a third of the rest. The third is the owner's where a
// customer's program asks, so that the owner's still start something when customers
// took all they could. It is the customers' where the owner's asks and they are apart,
// each counted alone: they may take it at any time, and no limit holds them back then.
// It is kept whole, whatever customers have of it now, for they can let go of theirs
// and take them again faster than any limit could follow.
//
// The kernel counts a user's processes outside the container too. A customer's limit
// never goes above what the container has, so it is no higher when those end.
func (around places) ceiling(counted uint64, threads, beside int, customer, apart bool) (uint64, error) {
	together := uint64(threads) * uint64(max(beside, 1))
	if !customer {
		together *= 2
	}
	limit := counted + together + otherThreads
	if !around.bounded {
		return limit, nil
	}
	kept, third := around.reserve(beside), around.third(beside)
	// An owner's need keep none where there are too few for a customer's to start.
	if customer || apart && third >= noRoom*uint64(max(beside, 1)) {
		kept += third
	}
	if around.free < kept+noRoom {
		if !customer && around.set >= kept+noRoom {
			// What a machine can take is an estimate, and it is the owner's: a
			// command may still start a few beside all that runs there.
			return counted + min(uint64(threads), fewestThreads, around.set-kept), nil
		}
		return 0, errNoPlaces
	}
	limit = min(limit, counted+around.free-kept)
	if customer {
		limit = min(limit, around.most-kept)
		if limit < counted+noRoom {
			if counted <= around.most-around.free+third {
				return 0, errNoPlaces // Some have just ended here.
			}
			return 0, errNeighbours
		}
	}
	return limit, nil
}

// countedAndFree is the count of the user's processes and the places around them at
// one moment. The limit is their sum, less the reserve, so a count from before other
// programs ended with the places from after it would be a limit too high by all of
// those. Where they never hold still, there is no room for another one.
func countedAndFree() (uint64, places, error) {
	for range 100 {
		before := placesAround(os.DirFS("/"))
		counted, err := countedProcesses()
		if err != nil {
			return 0, places{}, fmt.Errorf("the processes of KilasFlow's user could not be counted (%w)", err)
		}
		after := placesAround(os.DirFS("/"))
		if near := after.reserve(1) / 8; !after.bounded || max(before.free, after.free)-min(before.free, after.free) <= near {
			after.free = min(before.free, after.free)
			return counted, after, nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return 0, places{}, errNoPlaces
}

// placesAround reads the control groups around this process, and what the machine has.
//
// Processes take the machine's memory: a small one 0.7 MB on Linux 7.0 with four
// processors, which no limit of a program sees. The kernel's own number (threads-max)
// follows the memory, about seven for each MB. So programs start where all on the
// machine stay below a sixteenth of that and a thousand, a third of the memory of a larger
// one, and below half of the numbers there are for them.
func placesAround(root fs.FS) places {
	var around places
	number := func(folder, name string) (uint64, bool) {
		text, err := fs.ReadFile(root, path.Join(folder, name))
		if err != nil {
			return 0, false
		}
		value, err := strconv.ParseUint(strings.TrimSpace(string(text)), 10, 64)
		return value, err == nil
	}
	machine := uint64(math.MaxUint64)
	if most, limited := number("proc/sys/kernel", "threads-max"); limited {
		machine = most/16 + 1024
	}
	if most, limited := number("proc/sys/kernel", "pid_max"); limited {
		machine = min(machine, most/2)
	}
	// The fourth is what is ready to run, and how many there are.
	if load, err := fs.ReadFile(root, "proc/loadavg"); err == nil && machine != math.MaxUint64 {
		if fields := strings.Fields(string(load)); len(fields) > 3 {
			_, all, _ := strings.Cut(fields[3], "/")
			if now, err := strconv.ParseUint(all, 10, 64); err == nil {
				around.estimate(machine, now)
			}
		}
	}
	groups, err := fs.ReadFile(root, "proc/self/cgroup")
	if err != nil {
		return around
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
				_, _, _ = unix.RawSyscall(unix.SYS_EXIT_GROUP, 0, 0, 0)
			}
			_, _, _ = unix.RawSyscall6(unix.SYS_WAIT4, made, 0, 0, 0, 0, 0)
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
