package codingagent

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

func programConfinement() error {
	if os.Geteuid() == 0 {
		// Root may change any file's mode and owner, through one it only reads
		// too, and the kernel counts root's processes for nobody.
		return errors.New("KilasFlow runs as root here, and a command of any workspace but the server's own does not run as root; give KilasFlow a user of its own")
	}
	if _, err := confinementStatus(); err != nil {
		return errors.New(aboutProgram(err.Error()))
	}
	// An agent runs on older kernels, over TCP and with signals its supervisor
	// answers. A customer's command has no network, and the kernel itself keeps its
	// signals from this process, whose user it shares.
	if abi := landlockABI(); abi < signalLandlock {
		return fmt.Errorf("this kernel's landlock is version %d, and confining a command needs version %d (Linux 6.12)", abi, signalLandlock)
	}
	return nil
}

// treeUse is the memory that the processes below a supervisor hold together and
// how many they are. The first of them is the program, once its launcher became
// it. Pages of a file, which the kernel can drop, are not counted.
func treeUse(supervisor int) (memory int64, processes int, known bool) {
	for _, pid := range descendants(supervisor) {
		status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
		if err != nil {
			continue
		}
		processes++
		for _, field := range [][]byte{[]byte("\nRssAnon:"), []byte("\nRssShmem:"), []byte("\nVmSwap:"), []byte("\nVmPTE:")} {
			if _, rest, found := bytes.Cut(status, field); found {
				if value := bytes.Fields(rest); len(value) > 0 {
					size, _ := strconv.ParseInt(string(value[0]), 10, 64)
					memory += size << 10
				}
			}
		}
	}
	return memory, processes, true
}

// limitProcesses bounds how many processes the calling one may come to, which is a
// thread about to become a program. The kernel counts a user's processes, and
// their threads: with a user namespace of its own the program and its supervisor
// alone, and otherwise all of that user's, the server among them, so the limit
// starts from what there is now.
//
// A container or a service has a number of its own for all in it. A server that
// finds no place there for a thread ends, so a command gets a part of what is free.
func limitProcesses(processes int, alone bool) error {
	if processes <= 0 {
		return nil
	}
	const threadsEach, others, least = 8, 256, 32
	limit := threadsEach * uint64(processes)
	if !alone {
		limit += others // For what the server itself starts meanwhile.
	}
	if room, bounded := freeProcesses(os.DirFS("/")); bounded {
		// Commands that count alone each get their own part.
		part := uint64(2)
		if alone {
			part = 8
		}
		limit = min(limit, max(room/part, least))
	}
	if !alone {
		counted, err := countedProcesses()
		if err != nil {
			return fmt.Errorf("the processes of KilasFlow's user could not be counted (%w)", err)
		}
		limit += counted
	}
	var before unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &before); err == nil {
		limit = min(limit, before.Max)
	}
	if err := unix.Setrlimit(unix.RLIMIT_NPROC, &unix.Rlimit{Cur: limit, Max: limit}); err != nil {
		return fmt.Errorf("its number of processes could not be limited (%w)", err)
	}
	return nil
}

// freeProcesses is how many more processes and threads the control groups around
// this one have room for, if any of them has a limit.
func freeProcesses(root fs.FS) (room uint64, bounded bool) {
	groups, err := fs.ReadFile(root, "proc/self/cgroup")
	if err != nil {
		return 0, false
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
		mounted := "sys/fs/cgroup"
		if controllers == "pids" {
			mounted += "/pids"
		} else if controllers != "" {
			continue
		}
		// A container sees its own group as the root one, and may be told the path
		// it has outside, which is not there.
		for folder := path.Join(mounted, group); ; folder = path.Dir(folder) {
			if most, limited := number(folder, "pids.max"); limited {
				now, _ := number(folder, "pids.current")
				if free := most - min(now, most); !bounded || free < room {
					room, bounded = free, true
				}
			}
			if len(folder) <= len(mounted) {
				break
			}
		}
	}
	return room, bounded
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
		_, _, answer := unix.RawSyscall6(unix.SYS_CLONE, unix.CLONE_PIDFD|uintptr(unix.SIGCHLD), 0, 1, 0, 0, 0)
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

// endFirst has the kernel, short of memory, end this process and what it starts
// before the server.
func endFirst() { _ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0) }
