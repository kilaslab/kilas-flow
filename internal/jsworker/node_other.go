//go:build !linux

package jsworker

import "io"

// The Node.js engine needs the kernel layers that only Linux has.
const nodeSupported = false

func becomeNode(io.Writer, message) int { return 3 }

func residentMemory(int) uint64 { return 0 }
