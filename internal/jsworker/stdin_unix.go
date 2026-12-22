//go:build unix

package jsworker

import (
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// polled reads the pipe in through the runtime's poller, instead of in a system
// call that blocks until the server writes.
//
// A worker's reader waits for the next frame while its code runs. Since Go 1.26
// a garbage collection that starts just as a goroutine enters such a call can
// miss it, and then waits for the call to return: the code stands still, the
// server waits for its result, and the job ends at its deadline. It is rare, and
// load makes it likelier (https://go.dev/issue/81759). A goroutine that waits in
// the poller is in no call the collector could miss.
//
// The descriptor it answers with is one of its own, so that each of the two
// files closes what it owns.
func polled(in io.Reader) io.Reader {
	file, ok := in.(*os.File)
	if !ok {
		return in
	}
	fd, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return in
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return in
	}
	waited := os.NewFile(uintptr(fd), file.Name())
	// Only a file the poller has taken knows deadlines. Without the poller a
	// read of an empty pipe would fail, so the two go back to blocking.
	if err := waited.SetReadDeadline(time.Time{}); err != nil {
		_ = unix.SetNonblock(fd, false)
		_ = waited.Close()
		return in
	}
	return waited
}
