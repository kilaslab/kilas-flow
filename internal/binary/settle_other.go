//go:build !linux

package binary

import "os"

func startWriting(*os.File, int64, int64) {}

func awaitDisk(*os.File, int64, int64) {}
