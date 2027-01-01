//go:build linux || darwin

package backup

import (
	"os"
	"path/filepath"
	"syscall"
)

// freeSpace is how much the server may still write where path is.
func freeSpace(path string) (bytes int64, known bool) {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(path, &disk); err != nil {
		return 0, false
	}
	return int64(disk.Bavail) * int64(disk.Bsize), true //nolint:unconvert // Their types differ by system.
}

// tryLock makes the file and locks it, until release or the end of this process. It
// waits for nobody.
func tryLock(path string) (release func(), got bool) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}, false
	}
	return func() { _ = file.Close() }, syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

// volume reports whether another file system begins at path, or the same one a second
// time.
func volume(path string) bool {
	here, err := os.Stat(path)
	if err != nil {
		return false
	}
	above, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return false
	}
	mine, is := here.Sys().(*syscall.Stat_t)
	parent, also := above.Sys().(*syscall.Stat_t)
	return is && also && mine.Dev != parent.Dev
}
