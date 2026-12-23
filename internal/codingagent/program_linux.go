package codingagent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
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
func limitProcesses(processes int, alone bool) error {
	if processes <= 0 {
		return nil
	}
	const threadsEach, others = 8, 256
	limit := threadsEach * uint64(processes)
	if !alone {
		counted, err := countedProcesses()
		if err != nil {
			return fmt.Errorf("the processes of KilasFlow's user could not be counted (%w)", err)
		}
		// others is for what the server itself starts meanwhile.
		limit += counted + others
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
