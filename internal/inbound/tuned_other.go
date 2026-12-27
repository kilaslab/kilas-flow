//go:build !linux

package inbound

// tuned is for Linux.
func tuned(any) bool { return false }
