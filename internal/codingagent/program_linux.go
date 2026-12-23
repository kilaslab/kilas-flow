package codingagent

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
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
// how many they and their threads are. The first of them is the program, once its
// launcher became it. Pages of a file, which the kernel can drop, are not counted.
func treeUse(supervisor int) (memory int64, processes, threads int, known bool) {
	for _, pid := range descendants(supervisor) {
		status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
		if err != nil {
			continue
		}
		number := func(name string) int64 {
			if _, rest, found := bytes.Cut(status, []byte(name)); found {
				if value := bytes.Fields(rest); len(value) > 0 {
					size, _ := strconv.ParseInt(string(value[0]), 10, 64)
					return size
				}
			}
			return 0
		}
		processes++
		threads += int(number("\nThreads:"))
		for _, name := range []string{"\nRssAnon:", "\nRssShmem:", "\nVmSwap:", "\nVmPTE:"} {
			memory += number(name) << 10
		}
	}
	return memory, processes, threads, true
}

// endFirst has the kernel, short of memory, end this process and what it starts
// before the server.
func endFirst() { _ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0) }
