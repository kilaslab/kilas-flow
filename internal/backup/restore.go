package backup

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
)

// Restored says what a restore did.
type Restored struct {
	Manifest Manifest
	Contents Contents
	// Before is where the data that was there is now: paths, or a schema of the
	// database. Nothing of it is deleted.
	Before []string
	// Bare is set when the file was a SQLite database alone, and the files of runs
	// and workflows stayed as they are.
	Bare bool
}

// Check reads a whole backup and reports what is wrong with it. It changes nothing,
// and keeps a copy of a SQLite database for as long as it takes.
func Check(ctx context.Context, options Options, in io.Reader) (Manifest, Contents, error) {
	from, manifest, bare, err := open(in)
	if err != nil {
		return manifest, Contents{}, err
	}
	folder := ""
	if bare != nil || manifest.Driver != "postgres" {
		var done func()
		if folder, done, err = scratchFor(options); err != nil {
			return manifest, Contents{}, fmt.Errorf("make room for a copy of the database: %w", err)
		}
		defer done()
	}
	if bare != nil {
		manifest, size, err := takeDatabase(ctx, bare, filepath.Join(folder, sqliteName))
		return manifest, Contents{Database: size}, err
	}
	found := Contents{Folders: map[string]Counts{}}
	if manifest.Driver == "postgres" {
		err = skimPostgres(from)
	} else {
		found.Database, err = from.database(ctx, filepath.Join(folder, sqliteName))
	}
	if err != nil {
		return manifest, found, err
	}
	for from.next != nil && strings.HasPrefix(from.next.Name, filesFolder) {
		name, _, _ := strings.Cut(strings.TrimPrefix(from.next.Name, filesFolder), "/")
		size, err := io.Copy(io.Discard, &cancelled{ctx, from.tar})
		if err != nil {
			return manifest, found, cut(err)
		}
		if from.next.Typeflag == tar.TypeReg {
			found.count(name, size)
		}
		if err := from.advance(); err != nil {
			return manifest, found, err
		}
	}
	said, err := from.end()
	if err != nil {
		return manifest, found, err
	}
	if err := said.same(found); err != nil {
		return manifest, said, err
	}
	if !manifest.opens(options.Cipher) {
		return manifest, said, ErrKey
	}
	return manifest, said, nil
}

// scratchFor makes a folder beside the server's own database, where there is room for
// one more, or else in the system's folder for temporary files.
func scratchFor(options Options) (string, func(), error) {
	if path, err := database.SQLitePath(options.Database.DSN); options.Database.Driver == "sqlite" && err == nil && path != "" {
		if folder, done, err := scratch(filepath.Dir(path)); err == nil {
			return folder, done, nil
		}
	}
	return scratch(os.TempDir())
}

// same compares what the end of a backup says with what was read.
func (contents Contents) same(found Contents) error {
	if contents.Database != found.Database {
		return fmt.Errorf("the backup is not complete: its database has %d bytes of %d", found.Database, contents.Database)
	}
	for name, counts := range contents.Folders {
		if found.Folders[name] != counts {
			return fmt.Errorf("the backup is not complete: of the folder %q it has %d files of %d", name, found.Folders[name].Files, counts.Files)
		}
	}
	return nil
}

// database takes the SQLite database out of the backup.
func (from *reader) database(ctx context.Context, to string) (int64, error) {
	if from.next == nil || from.next.Name != sqliteName {
		return 0, errCut
	}
	size, err := save(ctx, from.tar, to, 0o600)
	if err != nil {
		return size, cut(err)
	}
	if _, err := checkSQLite(ctx, to); err != nil {
		return size, from.blame(ctx, err)
	}
	return size, from.advance()
}

// takeDatabase takes a file that is nothing but a database.
func takeDatabase(ctx context.Context, in io.Reader, to string) (Manifest, int64, error) {
	size, err := save(ctx, in, to, 0o600)
	if err != nil {
		return Manifest{}, size, err
	}
	version, err := checkSQLite(ctx, to)
	return Manifest{Driver: "sqlite", Schema: version}, size, err
}

func save(ctx context.Context, in io.Reader, to string, mode fs.FileMode) (int64, error) {
	file, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return 0, err
	}
	size, err := io.Copy(file, &cancelled{ctx, in})
	return size, errors.Join(err, file.Sync(), file.Close())
}

// ErrHoldsData is a server with data that nobody said may be replaced.
var ErrHoldsData = errors.New("this server holds data already")

// Restore puts a backup in the place of what the server has. Where that is a database,
// it does so only with options.Replace. Until the whole backup was read and found good
// nothing is replaced, and what is replaced is kept beside it.
func Restore(ctx context.Context, options Options, in io.Reader) (restored Restored, err error) {
	from, manifest, bare, err := open(in)
	if err != nil {
		return restored, err
	}
	restored.Manifest = manifest
	stamp := options.now().Format("20060102-150405")
	if bare != nil {
		return restoreBare(ctx, options, bare, stamp)
	}
	if err := fits(options, manifest); err != nil {
		return restored, err
	}
	swaps := newSwaps(options, stamp)
	defer swaps.clean()

	found := Contents{Folders: map[string]Counts{}}
	commit := func() error { return nil }
	if manifest.Driver == "postgres" {
		target, err := openPostgres(ctx, options.Database)
		if err != nil {
			return restored, err
		}
		defer target.close(ctx)
		if len(target.tables) > 0 && !options.Replace {
			return restored, ErrHoldsData
		}
		aside := options.Database.TablePrefix + "before_restore_" + strings.ReplaceAll(stamp, "-", "_")
		if err := target.setAside(ctx, aside); err != nil {
			return restored, err
		}
		if len(target.tables) > 0 {
			restored.Before = append(restored.Before, "the schema "+aside+" of the database")
		}
		if found.Rows, err = target.load(ctx, from); err != nil {
			return restored, from.blame(ctx, err)
		}
		commit = func() error { return target.tx.Commit(ctx) }
	} else {
		staged, err := swaps.database(ctx, options)
		if err != nil {
			return restored, err
		}
		if found.Database, err = from.database(ctx, staged); err != nil {
			return restored, err
		}
	}
	if err := from.folders(ctx, options, swaps, &found); err != nil {
		return restored, err
	}
	said, err := from.end()
	if err != nil {
		return restored, err
	}
	restored.Contents = said
	if err := said.same(found); err != nil {
		return restored, err
	}
	if manifest.Driver == "postgres" && !maps.Equal(said.Rows, found.Rows) {
		return restored, errors.New("the backup is not complete: a table has fewer rows than it should")
	}
	// One that was empty replaces what is there as well: those files belong to the
	// database that goes.
	for name := range said.Folders {
		if to, is := folderNamed(options.Folders, name); is && to.Path != "" && !swaps.has(to) {
			if _, err := swaps.folder(to); err != nil {
				return restored, err
			}
		}
	}
	if err := swaps.run(commit); err != nil {
		return restored, err
	}
	restored.Before = append(restored.Before, swaps.kept...)
	return restored, nil
}

// fits refuses a backup that this server could not use, before anything is touched.
func fits(options Options, manifest Manifest) error {
	if manifest.Driver != options.Database.Driver {
		return fmt.Errorf("the backup is of a server on %s, and this one is set to %s: set database.driver and database.dsn for a server like that one. Data does not move between the two",
			driverName(manifest.Driver), driverName(options.Database.Driver))
	}
	newest, err := database.NewestVersion(manifest.Driver)
	if err != nil {
		return err
	}
	if manifest.Schema > newest {
		return fmt.Errorf("the backup was made by a newer kilasflow (%s): restore it with that version or a later one", manifest.Server)
	}
	if manifest.Prefix != options.Database.TablePrefix {
		return fmt.Errorf("the tables of the backup begin with %q: set database.table_prefix to that", manifest.Prefix)
	}
	if !options.LostKey && !manifest.opens(options.Cipher) {
		return ErrKey
	}
	return nil
}

func driverName(driver string) string {
	if driver == "postgres" {
		return "PostgreSQL"
	}
	return "SQLite"
}

func restoreBare(ctx context.Context, options Options, in io.Reader, stamp string) (Restored, error) {
	restored := Restored{Bare: true}
	if options.Database.Driver != "sqlite" {
		return restored, errors.New("this file is a SQLite database, and the server is set to PostgreSQL")
	}
	swaps := newSwaps(options, stamp)
	defer swaps.clean()
	staged, err := swaps.database(ctx, options)
	if err != nil {
		return restored, err
	}
	if restored.Manifest, restored.Contents.Database, err = takeDatabase(ctx, in, staged); err != nil {
		return restored, err
	}
	if newest, err := database.NewestVersion("sqlite"); err != nil {
		return restored, err
	} else if restored.Manifest.Schema > newest {
		return restored, errors.New("the database is of a newer kilasflow: restore it with that version")
	}
	err = swaps.run(func() error { return nil })
	restored.Before = swaps.kept
	return restored, err
}

// folders puts the files beside the folders they belong in.
func (from *reader) folders(ctx context.Context, options Options, swaps *swaps, found *Contents) error {
	var root *os.Root
	var current string
	defer func() {
		if root != nil {
			_ = root.Close()
		}
	}()
	// A folder gets its mode when it is full, since it may be one nobody writes to.
	modes := map[string]fs.FileMode{}
	finish := func() error {
		if root == nil {
			return nil
		}
		// The ones inside first.
		for _, name := range slices.Backward(slices.Sorted(maps.Keys(modes))) {
			if err := root.Chmod(name, modes[name]); err != nil {
				return err
			}
		}
		clear(modes)
		err := root.Close()
		root = nil
		return err
	}
	for from.next != nil && strings.HasPrefix(from.next.Name, filesFolder) {
		header := from.next
		folder, name, _ := strings.Cut(strings.TrimPrefix(header.Name, filesFolder), "/")
		name, err := inside(name)
		if err != nil {
			return err
		}
		if folder != current || root == nil {
			if err := finish(); err != nil {
				return err
			}
			to, is := folderNamed(options.Folders, folder)
			if !is {
				return fmt.Errorf("the backup holds a folder %q that this version does not know", folder)
			}
			if to.Path == "" {
				return fmt.Errorf("the backup holds files for %s, which is not set on this server: set it, then restore", to.Key)
			}
			staged, err := swaps.folder(to)
			if err != nil {
				return err
			}
			if root, err = os.OpenRoot(staged); err != nil {
				return err
			}
			current = folder
		}
		if err := from.place(ctx, root, name, modes, current, found); err != nil {
			return fmt.Errorf("restore %s: %w", header.Name, err)
		}
		if err := from.advance(); err != nil {
			return err
		}
	}
	return finish()
}

// place makes one file, folder or link. Nothing it does leaves root.
func (from *reader) place(ctx context.Context, root *os.Root, name string, modes map[string]fs.FileMode, folder string, found *Contents) error {
	header := from.next
	if parent := filepath.Dir(name); parent != "." {
		if err := root.MkdirAll(parent, 0o700); err != nil {
			return err
		}
	}
	mode := fs.FileMode(header.Mode).Perm()
	switch header.Typeflag {
	case tar.TypeDir:
		if err := root.MkdirAll(name, 0o700); err != nil {
			return err
		}
		modes[name] = mode
		return nil
	case tar.TypeSymlink:
		return root.Symlink(header.Linkname, name)
	case tar.TypeReg:
		file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		size, err := io.Copy(file, &cancelled{ctx, from.tar})
		if err != nil {
			_ = file.Close()
			return cut(err)
		}
		if err := errors.Join(file.Chmod(mode), file.Close()); err != nil {
			return err
		}
		found.count(folder, size)
		// The clean-up of files goes by their age.
		return root.Chtimes(name, header.ModTime, header.ModTime)
	}
	return fmt.Errorf("it is of a kind (%q) that no backup holds", header.Typeflag)
}

// swaps puts what was restored beside what is there, and exchanges the two at the end.
type swaps struct {
	stamp string
	// marker is there while the exchange is under way. See Unfinished.
	marker string
	all    []swap
	kept   []string
	// release lets go of the SQLite database that was there. Nil for a damaged one.
	release func()
	// made is a database that was made only to hold it, and logs are those of one that
	// was gone: where they were, and where they are now. Both are taken back when
	// nothing comes of the restore.
	made string
	logs map[string]string
}

// swap is a path and the new content for it.
type swap struct {
	staged, path string
	// database is set for the SQLite file, which may not be opened: see holdSQLite.
	database bool
	// within is set for a folder that is a volume of its own, which cannot be renamed:
	// the entries of staged, which is inside it, move up into it.
	within bool
}

func newSwaps(options Options, stamp string) *swaps {
	return &swaps{stamp: stamp, marker: markerOf(options), logs: map[string]string{}}
}

// markerOf is the file that stands beside the data of a server while a restore
// exchanges it.
func markerOf(options Options) string {
	const name = ".restore-unfinished"
	if options.Database.Driver == "sqlite" {
		if path, err := database.SQLitePath(options.Database.DSN); err == nil && path != "" {
			return path + name
		}
		return ""
	}
	for _, folder := range options.Folders {
		if path, err := filepath.Abs(folder.Path); err == nil && folder.Path != "" {
			return path + name
		}
	}
	return ""
}

// Unfinished reports a restore that exchanges the data just now, or was ended in the
// middle of it. A server that started on that would have a part of each.
func Unfinished(options Options) error {
	marker := markerOf(options)
	if marker == "" {
		return nil
	}
	if _, err := os.Lstat(marker); err != nil {
		return nil //nolint:nilerr // Without a marker there is nothing to report.
	}
	return fmt.Errorf("a restore was ended before it was done: run it again. To start with what is there instead, delete %s", marker)
}

func (swaps *swaps) database(ctx context.Context, options Options) (staged string, err error) {
	path, err := database.SQLitePath(options.Database.DSN)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", errors.New("a database in memory cannot be restored")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	switch {
	case err == nil && info.Size() > 0:
		if !options.Replace {
			return "", ErrHoldsData
		}
	case err == nil || errors.Is(err, fs.ErrNotExist):
		if err := swaps.hold(path, err != nil); err != nil {
			return "", err
		}
	default:
		return "", err
	}
	// A damaged one is what a backup is for: it goes aside as it is. SQLite would clear
	// away the log of one that it does not know.
	if info == nil || info.Size() == 0 || isSQLite(path) {
		release, err := holdSQLite(ctx, path)
		if err == nil {
			swaps.release = release
		} else if !database.Damaged(err) {
			return "", err
		}
	}
	sweep(path + staging + "*")
	staged = path + staging + swaps.stamp
	swaps.all = append(swaps.all, swap{staged: staged, path: path, database: true})
	return staged, nil
}

// hold prepares the place of a database that is not there, or empty, so that it can be
// locked like any other. Its logs would be read into the new one.
func (swaps *swaps) hold(path string, missing bool) error {
	aside := swaps.aside(path)
	for _, log := range sqliteLogs {
		err := os.Rename(path+log, aside+log)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		swaps.logs[path+log] = aside + log
	}
	if !missing {
		return nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return errInUse
	}
	if err != nil {
		return err
	}
	swaps.made = path
	return file.Close()
}

// aside is a free name for what is at path.
func (swaps *swaps) aside(path string) string {
	name := path + ".before-restore-" + swaps.stamp
	for again := 2; ; again++ {
		taken := slices.ContainsFunc(append([]string{""}, sqliteLogs...), func(log string) bool {
			_, err := os.Lstat(name + log)
			return !errors.Is(err, fs.ErrNotExist)
		})
		if !taken {
			return name
		}
		name = fmt.Sprintf("%s.before-restore-%s-%d", path, swaps.stamp, again)
	}
}

// staging is in the name of everything that waits for its place.
const staging = ".restoring-"

// sweep removes what a restore left that was killed. No other one is under way, since
// the database is ours by now.
func sweep(pattern string) {
	left, _ := filepath.Glob(pattern)
	for _, name := range left {
		_ = os.RemoveAll(name)
	}
}

func (swaps *swaps) folder(folder Folder) (string, error) {
	path, err := filepath.Abs(folder.Path)
	if err != nil {
		return "", err
	}
	one := swap{path: path, staged: path + staging + swaps.stamp}
	if slices.ContainsFunc(swaps.all, func(other swap) bool { return other.path == path }) {
		return "", fmt.Errorf("two folders of the backup go to %s", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	sweep(path + staging + "*")
	if volume(path) {
		sweep(filepath.Join(path, staging+"*"))
		entries, err := os.ReadDir(path)
		if err != nil {
			return "", err
		}
		// The file system's own.
		entries = slices.DeleteFunc(entries, func(entry fs.DirEntry) bool { return entry.Name() == "lost+found" })
		if len(entries) > 0 {
			return "", fmt.Errorf("%s (%s) is a volume of its own and not empty: move what is in it somewhere else, then restore", path, folder.Key)
		}
		one.staged, one.within = filepath.Join(path, staging+swaps.stamp), true
	}
	swaps.all = append(swaps.all, one)
	return one.staged, os.Mkdir(one.staged, 0o750)
}

func (swaps *swaps) has(folder Folder) bool {
	path, _ := filepath.Abs(folder.Path)
	return slices.ContainsFunc(swaps.all, func(one swap) bool { return one.path == path })
}

// run exchanges everything, then commits, and puts all back when one of them fails.
func (swaps *swaps) run(commit func() error) (err error) {
	if swaps.marker != "" {
		// Where the folder above the files cannot be written to, it goes without.
		if err := os.WriteFile(swaps.marker, nil, 0o600); err != nil && slices.ContainsFunc(swaps.all, func(one swap) bool { return one.database }) {
			return err
		}
	}
	var undo []func() error
	defer func() {
		if err == nil {
			swaps.made, swaps.logs = "", nil
			_ = os.Remove(swaps.marker)
			return
		}
		var failed error
		for _, back := range slices.Backward(undo) {
			failed = errors.Join(failed, back())
		}
		if failed == nil {
			_ = os.Remove(swaps.marker)
		}
		err = errors.Join(err, failed)
		swaps.kept = nil
	}()
	move := func(from, to string) error {
		if err := os.Rename(from, to); err != nil {
			return err
		}
		undo = append(undo, func() error { return os.Rename(to, from) })
		return nil
	}
	swaps.kept = append(swaps.kept, slices.Sorted(maps.Values(swaps.logs))...)
	for _, one := range swaps.all {
		switch {
		case one.database:
			err = swaps.exchange(one, move)
		case one.within:
			err = fill(one, move)
		default:
			err = swaps.replace(one, move, func(back func() error) { undo = append(undo, back) })
		}
		if err != nil {
			return err
		}
	}
	return commit()
}

// exchange puts the SQLite database in place, and the one that was there aside with
// the logs it still has when it could not be read.
func (swaps *swaps) exchange(one swap, move func(from, to string) error) error {
	info, err := os.Lstat(one.path)
	if err != nil {
		return err
	}
	if info.Size() > 0 {
		aside := swaps.aside(one.path)
		if err := move(one.path, aside); err != nil {
			return err
		}
		swaps.kept = append(swaps.kept, aside)
		for _, log := range sqliteLogs {
			if swaps.release != nil {
				// What is left of it is empty: see holdSQLite.
				_ = os.Remove(one.path + log)
				continue
			}
			if err := move(one.path+log, aside+log); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return move(one.staged, one.path)
}

// fill moves what was restored up into the folder it is in.
func fill(one swap, move func(from, to string) error) error {
	entries, err := os.ReadDir(one.staged)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := move(filepath.Join(one.staged, entry.Name()), filepath.Join(one.path, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// replace puts a folder in the place of another.
func (swaps *swaps) replace(one swap, move func(from, to string) error, undo func(func() error)) error {
	if entries, err := os.ReadDir(one.path); err == nil && len(entries) == 0 {
		// An empty folder is nothing to keep.
		if err := os.Remove(one.path); err != nil {
			return err
		}
		undo(func() error { return os.Mkdir(one.path, 0o750) })
		return move(one.staged, one.path)
	}
	if _, err := os.Lstat(one.path); err == nil {
		aside := swaps.aside(one.path)
		if err := move(one.path, aside); err != nil {
			return err
		}
		swaps.kept = append(swaps.kept, aside)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return move(one.staged, one.path)
}

// clean removes what was not put in place, and then lets go of the database.
func (swaps *swaps) clean() {
	for _, one := range swaps.all {
		_ = os.RemoveAll(one.staged)
	}
	if swaps.made != "" {
		_ = os.Remove(swaps.made)
	}
	for was, is := range swaps.logs {
		_ = os.Rename(is, was)
	}
	if swaps.release != nil {
		swaps.release()
	}
}

// beforeUpgrade is the name that the copy of a SQLite database gets.
const beforeUpgrade = ".before-upgrade-"

// CopyBeforeUpgrade keeps a SQLite database as it is before the migrations of a new
// version change it, since nothing takes those back. It keeps the newest copy, and
// makes none where the disk would be short of room afterwards.
func CopyBeforeUpgrade(ctx context.Context, db *database.DB, dsn string) (copied string, err error) {
	now, newest, err := database.Versions(db)
	if err != nil || now == 0 || now >= newest {
		return "", err
	}
	path, err := database.SQLitePath(dsn)
	if err != nil || path == "" {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	size := info.Size()
	if log, err := os.Stat(path + "-wal"); err == nil {
		size += log.Size()
	}
	// The copy, and as much again for the migrations and the log they fill.
	if free, known := freeSpace(filepath.Dir(path)); known && free < 2*size+256<<20 {
		return "", fmt.Errorf("%w: %d MB are free and it would take %d MB", ErrNoRoom, free>>20, (2*size+256<<20)>>20)
	}
	target := path + beforeUpgrade + fmt.Sprint(now)
	old, _ := filepath.Glob(path + beforeUpgrade + "*")
	staged := target + ".partial"
	_ = os.Remove(staged)
	if err := copySQLite(ctx, path, staged); err != nil {
		return "", err
	}
	if err := os.Rename(staged, target); err != nil {
		return "", err
	}
	for _, name := range old {
		if name != target {
			_ = os.Remove(name)
		}
	}
	return target, nil
}

// ErrNoRoom is a disk too full for a copy.
var ErrNoRoom = errors.New("the disk has too little room for a copy of the database")

// Age is how long ago a backup was made.
func (manifest Manifest) Age(now time.Time) time.Duration {
	return now.Sub(manifest.Created).Round(time.Minute)
}
