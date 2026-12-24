//go:build !linux

package handlers

import "os"

func filesAreMemory(string) bool { return false }

func writeOut(*os.File) {}
