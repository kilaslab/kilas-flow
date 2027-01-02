//go:build linux && !race && (arm64 || (amd64 && !amd64.v2))

package pyrun

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"io"
	iofs "io/fs"
	"os"
	"sync"
	"syscall"

	pyfs "github.com/goccy/go-python/fs"
)

// packed is go-python's own library tree, compiled: every module as the .pyc of its
// CPython, without the source, and the time zone database (see library_test.go).
//
//go:embed library.zip
var packed []byte

// library is a read-only filesystem over the zip. A file is inflated when it is
// first opened and kept for the process, so instances share it.
type library struct {
	zip   *zip.Reader
	mu    sync.Mutex
	files map[string]*pyfs.MemFS
}

var openLibrary = sync.OnceValues(func() (*library, error) {
	reader, err := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	return &library{zip: reader, files: map[string]*pyfs.MemFS{}}, err
})

var errReadOnly = &os.PathError{Op: "write", Path: "", Err: syscall.EROFS}

func (l *library) OpenFile(name string, flag int, _ os.FileMode) (pyfs.File, error) {
	if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
		return nil, errReadOnly
	}
	info, err := l.Stat(name)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		entries, err := iofs.ReadDir(l.zip, clean(name))
		if err != nil {
			return nil, err
		}
		return &directory{info: info, entries: entries}, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.files[name]
	if kept == nil {
		data, err := iofs.ReadFile(l.zip, clean(name))
		if err != nil {
			return nil, err
		}
		kept = pyfs.NewMemFS()
		if err := kept.WriteFile("f", data, 0o444); err != nil {
			return nil, err
		}
		l.files[name] = kept
	}
	file, err := kept.OpenFile("f", os.O_RDONLY, 0)
	return readOnly{file}, err
}

func clean(name string) string {
	if name == "" || name == "/" {
		return "."
	}
	return name
}

func (l *library) Stat(name string) (os.FileInfo, error) {
	file, err := l.zip.Open(clean(name))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}
func (l *library) Lstat(name string) (os.FileInfo, error) { return l.Stat(name) }
func (l *library) Mkdir(string, os.FileMode) error        { return errReadOnly }
func (l *library) Remove(string) error                    { return errReadOnly }
func (l *library) Rename(string, string) error            { return errReadOnly }
func (l *library) Symlink(string, string) error           { return errReadOnly }
func (l *library) Link(string, string) error              { return errReadOnly }
func (l *library) Readlink(string) (string, error)        { return "", syscall.EINVAL }

type readOnly struct{ pyfs.File }

func (readOnly) Write([]byte) (int, error)          { return 0, errReadOnly }
func (readOnly) WriteAt([]byte, int64) (int, error) { return 0, errReadOnly }
func (readOnly) Truncate(int64) error               { return errReadOnly }

// directory is an open directory.
type directory struct {
	info    os.FileInfo
	entries []os.DirEntry
}

func (d *directory) Read([]byte) (int, error)           { return 0, syscall.EISDIR }
func (d *directory) ReadAt([]byte, int64) (int, error)  { return 0, syscall.EISDIR }
func (d *directory) Write([]byte) (int, error)          { return 0, errReadOnly }
func (d *directory) WriteAt([]byte, int64) (int, error) { return 0, errReadOnly }
func (d *directory) Seek(int64, int) (int64, error)     { return 0, nil }
func (d *directory) Close() error                       { return nil }
func (d *directory) Stat() (os.FileInfo, error)         { return d.info, nil }
func (d *directory) Sync() error                        { return nil }
func (d *directory) Truncate(int64) error               { return errReadOnly }
func (d *directory) Name() string                       { return d.info.Name() }
func (d *directory) ReadDir(n int) ([]os.DirEntry, error) {
	if n <= 0 {
		rest := d.entries
		d.entries = nil
		return rest, nil
	}
	if len(d.entries) == 0 {
		return nil, io.EOF
	}
	n = min(n, len(d.entries))
	rest := d.entries[:n]
	d.entries = d.entries[n:]
	return rest, nil
}
