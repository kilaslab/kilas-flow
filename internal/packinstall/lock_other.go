//go:build !unix

package packinstall

import "os"

// openNonBlocking keeps opening a named pipe from waiting for a writer.
const openNonBlocking = 0

// openNoFollow refuses a lock file that is a symbolic link where there is a flag
// for it.
const openNoFollow = 0

// tryLock has no flock to take here, so two installs at once are not kept
// apart on this platform. Each still activates by rename.
func tryLock(*os.File) (bool, error) { return true, nil }
