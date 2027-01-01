package nodes

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFile takes an exclusive lock on a file opened for appending, released when
// the file is closed, so appends from two processes sharing files.root are
// serialised as well. Windows keeps others away from the bytes a lock covers, so
// it covers one far behind any file's end, which only this lock asks for.
func lockFile(file *os.File) error {
	place := &windows.Overlapped{OffsetHigh: 1 << 30}
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, place)
}
