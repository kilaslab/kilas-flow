//go:build !linux

package runcode

import "os/exec"

func startBuild(command *exec.Cmd) error {
	groupBuild(command)
	return command.Start()
}
