//go:build unix

package nodes

import (
	"errors"
	"os"
	"syscall"
)

// lockFile takes an exclusive advisory lock on a file opened for appending,
// released when the file is closed, so appends from two processes sharing
// files.root are serialised as well.
func lockFile(file *os.File) error {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

// openNonBlocking has the open of a named pipe nobody is at the other end of return. It
// would wait for that without an end, and neither the run's time limit nor a cancel
// reaches it there.
const openNonBlocking = syscall.O_NONBLOCK
