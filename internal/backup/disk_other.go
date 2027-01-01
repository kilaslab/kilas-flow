//go:build !linux && !darwin

package backup

func freeSpace(string) (int64, bool) { return 0, false }

func volume(string) bool { return false }
