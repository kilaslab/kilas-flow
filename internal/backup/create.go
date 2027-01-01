package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// Options are the parts of a server that a backup is made of, or goes back into.
type Options struct {
	Database config.Database
	Folders  []Folder
	// Cipher opens the server's credentials. Nil where it has no key.
	Cipher  *credentials.Cipher
	Version string
	// Replace allows a restore where there is a database already.
	Replace bool
	// LostKey allows a backup or a restore without the key, after which every credential
	// has to be made again.
	LostKey bool
	Now     func() time.Time
}

func (options Options) now() time.Time {
	if options.Now != nil {
		return options.Now().UTC()
	}
	return time.Now().UTC()
}

// ErrNoDatabase is a server that never ran.
var ErrNoDatabase = errors.New("there is no database to back up")

// Create writes a backup to out. The server may run meanwhile: the database is
// read as it is at one moment, and the files after it, so that none is missing that
// the database knows.
func Create(ctx context.Context, options Options, out io.Writer) (Manifest, Contents, error) {
	manifest := Manifest{Format: format, Server: options.Version, Created: options.now(), Driver: options.Database.Driver, Prefix: options.Database.TablePrefix}
	contents := Contents{Folders: map[string]Counts{}}
	var err error
	archive := newWriter(out, manifest.Created)
	if options.Database.Driver == "postgres" {
		err = dumpPostgres(ctx, options, archive, &manifest, &contents)
	} else {
		err = dumpSQLite(ctx, options, archive, &manifest, &contents)
	}
	if err != nil {
		return manifest, contents, err
	}
	for _, folder := range options.Folders {
		if folder.Path == "" {
			continue
		}
		if err := archive.folder(ctx, folder, &contents); err != nil {
			return manifest, contents, fmt.Errorf("back up %s (%s): %w", folder.Path, folder.Key, err)
		}
	}
	if err := archive.json(endName, contents); err != nil {
		return manifest, contents, err
	}
	return manifest, contents, archive.close()
}

func dumpSQLite(ctx context.Context, options Options, archive *writer, manifest *Manifest, contents *Contents) error {
	path, err := database.SQLitePath(options.Database.DSN)
	if err != nil {
		return err
	}
	if path == "" {
		return errors.New("a database in memory cannot be backed up")
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s does not exist", ErrNoDatabase, path)
	}
	folder, done, err := scratch(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("make room for a copy of the database: %w", err)
	}
	defer done()
	copied := filepath.Join(folder, sqliteName)
	if err := copySQLite(ctx, path, copied); err != nil {
		return fmt.Errorf("copy the database: %w", err)
	}
	if manifest.Schema, err = checkSQLite(ctx, copied); err != nil {
		return err
	}
	sealed, err := credentialsSQLite(ctx, copied, options.Database.TablePrefix)
	if err != nil {
		return fmt.Errorf("read which key the credentials need: %w", err)
	}
	if err := manifest.takeKey(options, sealed); err != nil {
		return err
	}
	if err := archive.json(manifestName, manifest); err != nil {
		return err
	}
	contents.Database, _, err = archive.file(ctx, sqliteName, copied, 0o600)
	return err
}

// scratchName begins the name of every folder this package makes and removes.
const scratchName = ".kilasflow-backup-"

// scratch makes a folder in parent, and clears away what a backup left there that
// was killed: a living one holds the lock in its folder.
func scratch(parent string) (folder string, done func(), err error) {
	if old, err := filepath.Glob(filepath.Join(parent, scratchName+"*")); err == nil {
		for _, left := range old {
			info, err := os.Lstat(left)
			if err != nil || !info.IsDir() || time.Since(info.ModTime()) < time.Minute {
				continue
			}
			release, abandoned := tryLock(filepath.Join(left, lockName))
			if abandoned || time.Since(info.ModTime()) > 24*time.Hour {
				_ = os.RemoveAll(left)
			}
			release()
		}
	}
	folder, err = os.MkdirTemp(parent, scratchName+"*")
	if err != nil {
		return "", nil, err
	}
	release, _ := tryLock(filepath.Join(folder, lockName))
	return folder, func() {
		_ = os.RemoveAll(folder)
		release()
	}, nil
}

const lockName = "lock"

// folder writes the files below a folder. The ones that come or go meanwhile are
// those of runs that are newer than the copy of the database.
func (out *writer) folder(ctx context.Context, folder Folder, contents *Contents) error {
	root, err := filepath.Abs(folder.Path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	contents.Folders[folder.Name] = Counts{}
	prefix := filesFolder + folder.Name + "/"
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path != root {
			return nil
		}
		if errors.Is(err, fs.ErrPermission) && path != root {
			// A program of a workflow can close a folder to the server itself.
			contents.Skipped = append(contents.Skipped, filesFolder+folder.Name+"/"+below(root, path))
			return fs.SkipDir
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == root {
			return nil
		}
		name := prefix + below(root, path)
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			if strings.HasPrefix(entry.Name(), scratchName) {
				return fs.SkipDir
			}
			return out.tar.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: int64(info.Mode().Perm()), ModTime: info.ModTime(), Format: tar.FormatPAX})
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			return out.tar.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: target, Mode: 0o777, ModTime: info.ModTime(), Format: tar.FormatPAX})
		case !info.Mode().IsRegular():
			contents.Skipped = append(contents.Skipped, name)
			return nil
		}
		written, changed, err := out.workflowFile(ctx, name, path, info)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case errors.Is(err, fs.ErrPermission):
			contents.Skipped = append(contents.Skipped, name)
			return nil
		case err != nil:
			return err
		case changed:
			contents.Changed = append(contents.Changed, name)
		}
		contents.count(folder.Name, written)
		return nil
	})
}

// below is path as seen from root, with slashes.
func below(root, path string) string {
	return filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(path, root), string(filepath.Separator)))
}

// workflowFile writes a file, and a SQLite database of a workflow as it is at one
// moment.
func (out *writer) workflowFile(ctx context.Context, name, path string, info fs.FileInfo) (written int64, changed bool, err error) {
	mode := int64(info.Mode().Perm())
	for _, log := range sqliteLogs {
		// Of a database that is copied as a whole. Without it they belong to nothing.
		if of, is := strings.CutSuffix(path, log); is && isSQLite(of) {
			return 0, false, fs.ErrNotExist
		}
	}
	if !isSQLite(path) {
		return out.file(ctx, name, path, mode)
	}
	folder, done, err := scratch(filepath.Dir(path))
	if err != nil {
		return out.file(ctx, name, path, mode)
	}
	defer done()
	copied := filepath.Join(folder, "copy")
	if err := copySQLite(ctx, path, copied); err != nil {
		if ctx.Err() != nil {
			return 0, false, ctx.Err()
		}
		// It only begins like one, or is broken already.
		return out.file(ctx, name, path, mode)
	}
	return out.file(ctx, name, copied, mode)
}

func isSQLite(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	start := make([]byte, len(sqliteMagic))
	_, err = io.ReadFull(file, start)
	return err == nil && string(start) == sqliteMagic
}

// file writes one file. changed is set when it became shorter meanwhile: what it
// lacks is filled with zeros, since its size is written first.
func (out *writer) file(ctx context.Context, name, path string, mode int64) (size int64, changed bool, err error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return 0, false, err
	}
	size = info.Size()
	header := &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: mode, ModTime: info.ModTime(), Format: tar.FormatPAX}
	if size <= chunk {
		content, err := io.ReadAll(io.LimitReader(file, chunk+1))
		if err != nil {
			return 0, false, err
		}
		size = int64(len(content))
		header.Size, changed = size, size != info.Size()
		if err := out.tar.WriteHeader(header); err != nil {
			return 0, false, err
		}
		_, err = io.Copy(out.tar, bytes.NewReader(content))
		return size, changed, err
	}
	if err := out.tar.WriteHeader(header); err != nil {
		return 0, false, err
	}
	copied, err := io.Copy(out.tar, io.LimitReader(&cancelled{ctx, file}, size))
	if err != nil {
		return 0, false, err
	}
	if missing := size - copied; missing > 0 {
		_, err = io.CopyN(out.tar, zeros{}, missing)
		return size, true, err
	}
	return size, false, nil
}

// zeros is a reader of nothing but zeros.
type zeros struct{}

func (zeros) Read(into []byte) (int, error) {
	clear(into)
	return len(into), nil
}

// cancelled is a reader that ends with its context.
type cancelled struct {
	ctx  context.Context
	from io.Reader
}

func (reader *cancelled) Read(into []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.from.Read(into)
}

// folderNamed finds the folder of this server that a backup's folder goes to.
func folderNamed(folders []Folder, name string) (Folder, bool) {
	at := slices.IndexFunc(folders, func(folder Folder) bool { return folder.Name == name })
	if at < 0 {
		return Folder{}, false
	}
	return folders[at], true
}
