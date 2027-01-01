//go:build unix

package runcode

import (
	"os/exec"
	"syscall"
)

// groupBuild has the end of a build end the compiler too. The go command starts that as a
// process of its own, which otherwise goes on after a timeout or a cancel.
func groupBuild(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
}
