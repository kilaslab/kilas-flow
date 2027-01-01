//go:build linux || darwin

package database

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// RoomAt is the room this process has on the disk that path is on.
func RoomAt(path string) (room Room, known bool) {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(path, &disk); err != nil || disk.Blocks == 0 {
		return Room{}, false
	}
	size := int64(disk.Bsize) //nolint:unconvert // Its type differs by system.
	return Room{Free: int64(disk.Bavail) * size, Total: int64(disk.Blocks) * size}, true
}

// SameDisk says whether two paths share their room. A path that is not there yet is on
// the disk of the folder it will be made in.
func SameDisk(one, other string) bool {
	disk := func(path string) (uint64, bool) {
		info, err := os.Stat(path)
		for errors.Is(err, fs.ErrNotExist) && filepath.Dir(path) != path {
			path = filepath.Dir(path)
			info, err = os.Stat(path)
		}
		if err != nil {
			return 0, false
		}
		stat, is := info.Sys().(*syscall.Stat_t)
		if !is {
			return 0, false
		}
		return uint64(stat.Dev), true //nolint:unconvert // Its type differs by system.
	}
	first, known := disk(one)
	second, also := disk(other)
	return known && also && first == second
}
