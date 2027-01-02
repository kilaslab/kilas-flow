//go:build !linux && !darwin

package database

// RoomAt is the room this process has on the disk that path is on.
func RoomAt(string) (Room, bool) { return Room{}, false }

// SameDisk says whether two paths share their room.
func SameDisk(string, string) bool { return false }
