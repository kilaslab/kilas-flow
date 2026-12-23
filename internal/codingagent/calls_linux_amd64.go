package codingagent

import "golang.org/x/sys/unix"

// askedCalls change a file by its path or a descriptor, or watch one, without
// opening it, so landlock does not see them. The supervisor makes them for the
// run, inside its folders alone.
var askedCalls = []uint32{
	unix.SYS_FCHMOD, unix.SYS_FCHMODAT, unix.SYS_FCHMODAT2, unix.SYS_FCHOWN, unix.SYS_FCHOWNAT, unix.SYS_UTIMENSAT,
	unix.SYS_INOTIFY_ADD_WATCH, unix.SYS_CHMOD, unix.SYS_CHOWN, unix.SYS_LCHOWN,
}

// oldTimeCalls are what utimensat replaced.
var oldTimeCalls = []uint32{unix.SYS_UTIME, unix.SYS_UTIMES, unix.SYS_FUTIMESAT}

// oldFileCall reads a call that only this architecture has.
func oldFileCall(number int32, arguments [6]uint64) (fileCall, bool) {
	call := fileCall{directory: unix.AT_FDCWD, path: arguments[0]}
	switch number {
	case unix.SYS_CHMOD:
		call.act = changeMode(arguments[1])
	case unix.SYS_LCHOWN:
		call.act, call.noFollow = changeOwner(arguments[1], arguments[2]), true
	case unix.SYS_CHOWN:
		call.act = changeOwner(arguments[1], arguments[2])
	default:
		return fileCall{}, false
	}
	return call, true
}
