//go:build !linux && !darwin

package backup

func freeSpace(string) (int64, bool) { return 0, false }

func tryLock(string) (func(), bool) { return func() {}, false }

func volume(string) bool { return false }
