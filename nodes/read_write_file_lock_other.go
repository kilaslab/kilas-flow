//go:build !unix

package nodes

import "os"

// lockFile is a no-op where there is no flock: appends are serialised within
// this process only.
func lockFile(*os.File) error { return nil }

const openNonBlocking = 0
