//go:build unix

package jsworker

import (
	"io"
	"os"
	"syscall"
)

// polled reads the pipe in through the runtime's poller, instead of in a system
// call that blocks until the server writes.
//
// A worker's reader waits for the next frame while its code runs. Since Go 1.26
// a garbage collection that starts just as a goroutine enters such a call can
// miss it, and then waits for the call to return: the code stands still, the
// server waits for its result, and the job ends at its deadline. That was one
// run in several hundred thousand (https://go.dev/issue/81759). A goroutine
// that waits in the poller is in no call the collector could miss.
func polled(in io.Reader) io.Reader {
	file, ok := in.(*os.File)
	if !ok {
		return in
	}
	fd := file.Fd()
	if err := syscall.SetNonblock(int(fd), true); err != nil {
		return in
	}
	return os.NewFile(fd, file.Name())
}
