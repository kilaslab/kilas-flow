package codingagent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"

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

// limitProcesses bounds how many processes the calling one may come to. It is for
// a program with a user namespace of its own, in which the kernel counts it and
// its supervisor alone. The kernel counts threads as well, so there are several
// for each.
func limitProcesses(processes int) error {
	if processes <= 0 {
		return nil
	}
	const threadsEach = 8
	limit := threadsEach * uint64(processes)
	if err := unix.Setrlimit(unix.RLIMIT_NPROC, &unix.Rlimit{Cur: limit, Max: limit}); err != nil {
		return fmt.Errorf("its number of processes could not be limited (%w)", err)
	}
	return nil
}

// endFirst has the kernel, short of memory, end this process and what it starts
// before the server.
func endFirst() { _ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0) }
