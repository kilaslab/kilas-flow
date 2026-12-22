//go:build unix

package idleconn

import (
	"net"
	"syscall"
)

// Quiet reports whether an idle connection is still open and has nothing to
// say. It costs one system call and no round trip.
//
// A server that restarts, or an administrator who ends a session, says so on
// the socket and closes it. Without this look the next statement would be sent
// into the closed connection and fail a run that had nothing to do with it.
func Quiet(connection net.Conn) bool {
	if secured, ok := connection.(interface{ NetConn() net.Conn }); ok {
		connection = secured.NetConn()
	}
	socket, ok := connection.(syscall.Conn)
	if !ok {
		return true
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return false
	}
	open := false
	// Control and not Read: Read waits for whoever is reading, and a driver may
	// have left a reader behind on a connection it is done with.
	err = raw.Control(func(descriptor uintptr) {
		_, _, readErr := syscall.Recvfrom(int(descriptor), make([]byte, 1), syscall.MSG_PEEK|syscall.MSG_DONTWAIT)
		// Nothing to read is the only good answer: a byte is a message nobody
		// asked for, and zero bytes without an error is the end of the stream.
		open = readErr == syscall.EAGAIN || readErr == syscall.EWOULDBLOCK
	})
	return err == nil && open
}
