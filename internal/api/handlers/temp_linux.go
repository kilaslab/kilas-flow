package handlers

import "syscall"

// filesAreMemory says whether files in a folder are kept in memory, as in a
// container whose /tmp is a tmpfs: there they count as the server's own.
func filesAreMemory(folder string) bool {
	const tmpfs, ramfs = 0x01021994, 0x858458f6
	var system syscall.Statfs_t
	if err := syscall.Statfs(folder, &system); err != nil {
		return false
	}
	// The type is signed, and 32 bits on some machines.
	kind := uint32(system.Type)
	return kind == tmpfs || kind == ramfs
}
