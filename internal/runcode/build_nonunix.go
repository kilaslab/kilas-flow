//go:build !unix

package runcode

import "os/exec"

func groupBuild(*exec.Cmd) {}
