//go:build linux

package jsworker

import (
	"os/exec"
	"syscall"
)

// refusedByTheKernel asks for a process the kernel does not start: a new thread group
// must share its parent's signal handlers.
func refusedByTheKernel(cmd *exec.Cmd) { cmd.SysProcAttr.Cloneflags |= syscall.CLONE_THREAD }
