package handlers

import (
	"os"

	"golang.org/x/sys/unix"
)

// filesAreMemory says whether files in a folder are kept in memory, as in a
// container whose /tmp is a tmpfs: there they count as the server's own.
func filesAreMemory(folder string) bool {
	const tmpfs, ramfs = 0x01021994, 0x858458f6
	var system unix.Statfs_t
	if err := unix.Statfs(folder, &system); err != nil {
		return false
	}
	// The type is signed, and 32 bits on some machines.
	kind := uint32(system.Type)
	return kind == tmpfs || kind == ramfs
}

// writeOut waits until what was written to a file is on the disk, so that its
// memory can be had for something else at once. sync_file_range would wait for
// less, and does nothing where the folder is a container's own (overlayfs). An
// error is left for whoever reads the file.
func writeOut(file *os.File) { _ = unix.Fdatasync(int(file.Fd())) }
