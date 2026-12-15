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
