//go:build linux

package runcode

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"
)

// maxBuildMemory is how much data the go command and each program that it starts may
// hold. Compiling a Code node takes the compiler about 300 MB, and a constant of a few
// lines of source can be a gigabyte.
const maxBuildMemory = 1 << 30

// startBuild starts the go command in a process group of its own, and limits what it and
// its children may take before it starts any.
func startBuild(command *exec.Cmd) error {
	groupBuild(command)
	if err := command.Start(); err != nil {
		return err
	}
	pid := command.Process.Pid
	limit := syscall.Rlimit{Cur: maxBuildMemory, Max: maxBuildMemory}
	_, _, _ = syscall.RawSyscall6(syscall.SYS_PRLIMIT64, uintptr(pid), syscall.RLIMIT_DATA, uintptr(unsafe.Pointer(&limit)), 0, 0, 0)
	// Where the machine has less than that, the kernel ends the build and not the server.
	_ = os.WriteFile("/proc/"+strconv.Itoa(pid)+"/oom_score_adj", []byte("1000"), 0)
	return nil
}
