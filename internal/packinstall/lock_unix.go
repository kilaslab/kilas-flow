//go:build unix

package packinstall

import (
	"errors"
	"os"
	"syscall"
)

// openNonBlocking keeps opening a named pipe from waiting for a writer.
const openNonBlocking = syscall.O_NONBLOCK

// openNoFollow refuses a lock file that is a symbolic link, so a command run as
// root does not create a file wherever the link points.
const openNoFollow = syscall.O_NOFOLLOW

// tryLock takes an exclusive advisory lock without waiting. The operating
// system drops it when the file is closed or the process dies, so a killed
// install never leaves the directory locked.
func tryLock(file *os.File) (bool, error) {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, syscall.EWOULDBLOCK):
			return false, nil
		case !errors.Is(err, syscall.EINTR):
			return false, err
		}
	}
}
