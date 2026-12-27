package binary

import (
	"os"

	"golang.org/x/sys/unix"
)

// A file system that can't do this writes in its own time, as it does without it,
// so neither has an error to tell.

// startWriting has the kernel begin to write a part of the file to the disk.
func startWriting(file *os.File, from, bytes int64) {
	_ = unix.SyncFileRange(int(file.Fd()), from, bytes, unix.SYNC_FILE_RANGE_WRITE)
}

// awaitDisk returns once a part of the file is written, or all from there on where
// bytes is 0.
func awaitDisk(file *os.File, from, bytes int64) {
	_ = unix.SyncFileRange(int(file.Fd()), from, bytes,
		unix.SYNC_FILE_RANGE_WAIT_BEFORE|unix.SYNC_FILE_RANGE_WRITE|unix.SYNC_FILE_RANGE_WAIT_AFTER)
}
