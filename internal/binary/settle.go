package binary

import (
	"io"
	"os"
)

// settleEvery is how much of a file may be on its way to the disk.
const settleEvery = 1 << 20

// Settle has the store wait for the disk while it writes files of more than a
// megabyte. What was written and is not on the disk yet takes memory of the
// container, and none of it can be let go: with many files on a slow disk that is
// all of a small container's memory.
func (store *FileStore) Settle() *FileStore {
	store.settles = true
	return store
}

// write copies body into the file.
func (store *FileStore) write(file *os.File, body io.Reader) (written int64, err error) {
	if !store.settles {
		return io.Copy(file, body)
	}
	for {
		count, err := io.CopyN(file, body, settleEvery)
		if count > 0 && written > 0 {
			// The part before this one, which is on its way since the last turn.
			awaitDisk(file, written-settleEvery, settleEvery)
		}
		written += count
		if err != nil {
			if err == io.EOF {
				err = nil
			}
			if written > settleEvery {
				awaitDisk(file, 0, 0)
			}
			return written, err
		}
		startWriting(file, written-count, count)
	}
}
