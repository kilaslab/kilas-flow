//go:build !linux

package jsworker

import "os/exec"

func refusedByTheKernel(*exec.Cmd) {}
