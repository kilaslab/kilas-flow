//go:build !linux

package handlers

func filesAreMemory(string) bool { return false }
