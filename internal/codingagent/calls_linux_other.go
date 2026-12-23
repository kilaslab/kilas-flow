//go:build linux && !amd64

package codingagent

import "golang.org/x/sys/unix"

// askedCalls change a file by its path or a descriptor, or watch one, without
// opening it, so landlock does not see them. The supervisor makes them for the
// run, inside its folders alone.
var askedCalls = []uint32{
	unix.SYS_FCHMOD, unix.SYS_FCHMODAT, unix.SYS_FCHMODAT2, unix.SYS_FCHOWN, unix.SYS_FCHOWNAT, unix.SYS_UTIMENSAT,
	unix.SYS_INOTIFY_ADD_WATCH,
}

var oldTimeCalls []uint32

func oldFileCall(int32, [6]uint64) (fileCall, bool) { return fileCall{}, false }
