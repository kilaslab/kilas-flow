package inbound

import "syscall"

// bufferLock is SO_BUF_LOCK (Linux 5.14 and later): which buffers keep the size that they
// were given. The system sizes the others by how fast they are read.
const bufferLock = 72

// tuned gives the size of the connection's buffers back to the system, and reports whether
// it took it.
func tuned(connection any) bool {
	socket, ok := connection.(syscall.Conn)
	if !ok {
		return false
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return false
	}
	failed := raw.Control(func(fd uintptr) {
		err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, bufferLock, 0)
	})
	return failed == nil && err == nil
}
