package binary

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// partialDir keeps the files that are still being written, each called after its
// tenant and itself. One goes to its place once it is whole, so what a process that
// died leaves behind is here alone, and no payload is ever half a file. No tenant can
// be named it: safeSegment refuses a leading dot.
const partialDir = ".partial"

// partialSeparator is in no tenant's name.
const partialSeparator = "~"

// PartialGrace is after how long without a byte a file that is being written has no
// writer any more. A request or a run ends long before.
const PartialGrace = 24 * time.Hour

// put writes body to path, whole or not at all, and answers its size. More than
// limit bytes are refused.
func (store *FileStore) put(tenantID, path string, body io.Reader, limit int64) (written int64, err error) {
	directory := filepath.Join(store.root, partialDir)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return 0, err
	}
	partial := filepath.Join(directory, tenantID+partialSeparator+filepath.Base(path))
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(partial)
		}
	}()
	written, err = store.write(file, io.LimitReader(body, limit+1))
	if err = errors.Join(err, file.Close()); err != nil {
		return 0, err
	}
	if written > limit {
		// Removed rather than truncated: half a media file that reports success
		// is worse than a refusal.
		return 0, fmt.Errorf("%w of %d bytes", ErrTooLarge, limit)
	}
	if err = os.Rename(partial, path); errors.Is(err, syscall.EXDEV) {
		err = moveAcross(partial, path)
	}
	return written, err
}

// moveAcross moves a file to another file system, where somebody keeps one tenant's
// directory.
func moveAcross(partial, path string) (err error) {
	from, err := os.Open(partial)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, from)
	if err = errors.Join(err, to.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	return os.Remove(partial)
}

// DropPartial deletes the files whose writing stopped before a moment, and answers
// how many there were. Another process may be writing into the same root: its files
// are newer than PartialGrace.
func (store *FileStore) DropPartial(before time.Time) (int, error) {
	return store.dropPartial(func(entry os.DirEntry) bool {
		info, err := entry.Info()
		return err == nil && info.Mode().IsRegular() && info.ModTime().Before(before)
	})
}

// dropPartialOf deletes what of a tenant is being written. Its writer finds its file
// gone, and fails.
func (store *FileStore) dropPartialOf(tenantID string) error {
	_, err := store.dropPartial(func(entry os.DirEntry) bool {
		return strings.HasPrefix(entry.Name(), tenantID+partialSeparator)
	})
	return err
}

func (store *FileStore) dropPartial(which func(os.DirEntry) bool) (dropped int, err error) {
	directory := filepath.Join(store.root, partialDir)
	entries, err := os.ReadDir(directory)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read the directory of unfinished files: %w", err)
	}
	var stuck error
	for _, entry := range entries {
		if !which(entry) {
			continue
		}
		if err := os.Remove(filepath.Join(directory, entry.Name())); err == nil {
			dropped++
		} else if !os.IsNotExist(err) {
			stuck = errors.Join(stuck, fmt.Errorf("remove an unfinished file: %w", err))
		}
	}
	return dropped, stuck
}
