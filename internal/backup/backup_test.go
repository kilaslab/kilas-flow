package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

func cipherOf(t *testing.T, fill byte) *credentials.Cipher {
	t.Helper()
	cipher, err := credentials.NewCipher(bytes.Repeat([]byte{fill}, credentials.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

// server is a data directory with a database that holds a little of everything.
type server struct {
	Options
	root string
}

func (one *server) open(t *testing.T) *database.DB {
	t.Helper()
	db, err := database.Open(t.Context(), one.Database, database.Quiet())
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// newServer is a server without data. prefix is that of its tables.
func newServer(t *testing.T, cfg config.Database) *server {
	t.Helper()
	root := t.TempDir()
	if cfg.Driver == "sqlite" {
		cfg.DSN = filepath.Join(root, "kilasflow.db")
	}
	one := &server{root: root, Options: Options{Database: cfg, Cipher: cipherOf(t, 1), Version: "v9.9.9", Replace: true}}
	for _, name := range []string{"binary", "sqlite", "files"} {
		one.Folders = append(one.Folders, Folder{Name: name, Key: name + ".root", Path: filepath.Join(root, name)})
	}
	return one
}

// fill gives it a credential, a data table with rows, and files.
func (one *server) fill(t *testing.T, name string) {
	t.Helper()
	db := one.open(t)
	defer func() { _ = db.Close() }()
	if err := database.Migrate(db, database.Quiet()); err != nil {
		t.Fatal(err)
	}
	tenant := repository.TenantScope{ID: repository.DefaultTenantID}
	if _, err := repository.NewAuthStore(db.DB).EnsureTenant(t.Context(), tenant.ID, "Default"); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.NewCredentialStore(db.DB, one.Cipher).Create(t.Context(), tenant,
		credentials.Record{Name: name, Type: "httpBearerAuth", Fields: map[string]string{"token": "secret of " + name}}); err != nil {
		t.Fatal(err)
	}
	engine, err := datastore.NewEngine(db, one.Database.TablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	table, err := engine.Create(t.Context(), tenant.ID, name, []datastore.ColumnInput{{Name: "text", Type: "string", Unique: true}, {Name: "count", Type: "number"}})
	if err != nil {
		t.Fatal(err)
	}
	for number := range 3 {
		text := fmt.Sprintf("%s\t%d \\ \"é\"\nline", name, number)
		if _, err := engine.Insert(t.Context(), tenant.ID, table.ID, map[string]any{"text": text, "count": float64(number)}); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		"binary/default/ab/" + name: strings.Repeat("payload ", 300_000), "files/default/notes.txt": name, "files/default/empty": "",
	} {
		one.write(t, path, content)
	}
	if err := os.Chmod(filepath.Join(one.root, "files/default/notes.txt"), 0o640); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(one.root, "files/default/link"))
	if err := os.Symlink("notes.txt", filepath.Join(one.root, "files/default/link")); err != nil {
		t.Fatal(err)
	}
}

func (one *server) write(t *testing.T, path, content string) {
	t.Helper()
	path = filepath.Join(one.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// holds lists its credentials with their secrets, its data tables with their rows,
// and its files.
func (one *server) holds(t *testing.T) string {
	t.Helper()
	db := one.open(t)
	defer func() { _ = db.Close() }()
	var found []string
	tenant := repository.TenantScope{ID: repository.DefaultTenantID}
	store := repository.NewCredentialStore(db.DB, one.Cipher)
	list, err := store.List(t.Context(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	for _, credential := range list {
		_, opened, err := store.Resolve(t.Context(), tenant, credential.ID)
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, fmt.Sprint(credential.Name, opened))
	}
	engine, err := datastore.NewEngine(db, one.Database.TablePrefix)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := engine.ListDatastores(t.Context(), tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		page, err := engine.List(t.Context(), tenant.ID, table.ID, datastore.RowQuery{})
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, fmt.Sprint(table.Name, page.Rows))
	}
	slices.Sort(found)
	return strings.Join(append(found, one.files(t)...), "\n")
}

func (one *server) files(t *testing.T) (found []string) {
	t.Helper()
	for _, folder := range one.Folders {
		err := filepath.WalkDir(folder.Path, func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			line := strings.TrimPrefix(path, one.root)
			switch {
			case info.Mode().IsRegular():
				content, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				line += fmt.Sprintf(" %s %d %.20q %s", info.Mode(), len(content), content, info.ModTime().UTC().Truncate(time.Second))
			case info.Mode()&fs.ModeSymlink != 0:
				target, _ := os.Readlink(path)
				line += " -> " + target
			}
			found = append(found, line)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

func (one *server) backup(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if _, contents, err := Create(t.Context(), one.Options, &out); err != nil {
		t.Fatal(err)
	} else if len(contents.Changed)+len(contents.Skipped) > 0 {
		t.Fatalf("changed %v, skipped %v", contents.Changed, contents.Skipped)
	}
	return out.Bytes()
}

// onEach runs a test on SQLite, and on PostgreSQL where one is given.
func onEach(t *testing.T, test func(t *testing.T, fresh func() *server)) {
	t.Run("SQLite", func(t *testing.T) {
		test(t, func() *server { return newServer(t, config.Database{Driver: "sqlite"}) })
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		for _, prefix := range []string{"", "kflow_"} {
			t.Run("prefix "+prefix, func(t *testing.T) {
				test(t, func() *server {
					return newServer(t, config.Database{Driver: "postgres", DSN: emptyPostgres(t), TablePrefix: prefix})
				})
			})
		}
	})
}

// emptyPostgres makes a database for the test alone.
func emptyPostgres(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run this on PostgreSQL")
	}
	admin, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(context.Background()) }()
	name := fmt.Sprintf("backup_%d", time.Now().UnixNano())
	if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+name); err != nil {
		t.Skipf("the role cannot make a database: %v", err)
	}
	t.Cleanup(func() {
		admin, err := pgx.Connect(context.Background(), dsn)
		if err != nil {
			return
		}
		defer func() { _ = admin.Close(context.Background()) }()
		_, _ = admin.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
	})
	parsed, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("host=%s port=%d user=%s password='%s' dbname=%s sslmode=disable", parsed.Host, parsed.Port, parsed.User, parsed.Password, name)
}

// A backup of one server makes another with the same credentials, tables and files,
// and keeps what that one had.
func TestABackupGoesIntoAnotherServer(t *testing.T) {
	onEach(t, func(t *testing.T, fresh func() *server) {
		from := fresh()
		from.fill(t, "first")
		archive := from.backup(t)
		if _, _, err := Check(t.Context(), from.Options, bytes.NewReader(archive)); err != nil {
			t.Fatalf("Check() = %v", err)
		}
		want := from.holds(t)

		empty := fresh()
		// A server makes its folders when it starts.
		if err := os.Mkdir(filepath.Join(empty.root, "binary"), 0o750); err != nil {
			t.Fatal(err)
		}
		restored, err := Restore(t.Context(), empty.Options, bytes.NewReader(archive))
		if err != nil {
			t.Fatal(err)
		}
		if len(restored.Before) != 0 || restored.Manifest.Server != "v9.9.9" {
			t.Errorf("restored %+v", restored)
		}
		if got := empty.holds(t); got != want {
			t.Errorf("the new server holds\n%s\nwant\n%s", got, want)
		}

		used := fresh()
		used.fill(t, "second")
		had := used.files(t)
		careful, before := used.Options, used.holds(t)
		careful.Replace = false
		if _, err := Restore(t.Context(), careful, bytes.NewReader(archive)); !errors.Is(err, ErrHoldsData) {
			t.Errorf("without being told to, it replaced data: %v", err)
		}
		if got := used.holds(t); got != before {
			t.Errorf("the used server holds\n%s\nwant\n%s", got, before)
		}
		restored, err = Restore(t.Context(), used.Options, bytes.NewReader(archive))
		if err != nil {
			t.Fatal(err)
		}
		if got := used.holds(t); got != want {
			t.Errorf("the used server holds\n%s\nwant\n%s", got, want)
		}
		if len(restored.Before) != 3 || len(had) == 0 {
			t.Errorf("kept %q, want the database and two folders", restored.Before)
		}
		for _, path := range restored.Before {
			if _, err := os.Stat(path); err != nil && !strings.HasPrefix(path, "the schema ") {
				t.Errorf("%s is not there: %v", path, err)
			}
		}
		// The server goes on from there: it can write, and make a second backup.
		used.fill(t, "third")
		used.backup(t)
		left, err := filepath.Glob(filepath.Join(used.root, "*restoring*"))
		if err != nil || len(left) > 0 {
			t.Errorf("left %v, %v", left, err)
		}
	})
}

// A backup that is refused leaves everything as it was.
func TestABadBackupChangesNothing(t *testing.T) {
	onEach(t, func(t *testing.T, fresh func() *server) {
		from, to := fresh(), fresh()
		from.fill(t, "first")
		to.fill(t, "second")
		archive, want := from.backup(t), to.holds(t)
		other := to.Options
		other.Cipher = cipherOf(t, 2)
		keyless := to.Options
		keyless.Cipher = nil
		prefixed := to.Options
		prefixed.Database.TablePrefix += "other_"
		unset := to.Options
		unset.Folders = slices.Clone(unset.Folders)
		unset.Folders[0].Path = ""
		damaged := slices.Clone(archive)
		// A byte of the checksum. One in the middle can be changed into another way to
		// write the same content, which is then no damage.
		damaged[len(damaged)-8] ^= 0xff
		// What is inside can fail before the checksum is read.
		inside := edited(t, archive, func(header *tar.Header, content []byte) ([]byte, bool) {
			if header.Name == sqliteName || header.Name == schemaName {
				content = bytes.Replace(bytes.Replace(content, []byte("CREATE UNIQUE"), []byte("CREATE UNIQUF"), 1), []byte("SQLite format"), []byte("SQLate format"), 1)
			}
			return content, true
		})
		inside[len(inside)-8] ^= 0xff
		for name, bad := range map[string]struct {
			archive []byte
			options Options
			want    string
		}{
			"cut short":     {archive[:len(archive)*2/3], to.Options, "not complete"},
			"cut at an end": {without(t, archive, endName), to.Options, "not complete"},
			"a file lost":   {without(t, archive, "files/files/default/notes.txt"), to.Options, "not complete"},
			"damaged":       {damaged, to.Options, "backup"},
			"hurt inside":   {inside, to.Options, "the backup is damaged"},
			"another key":   {archive, other, "encryption key"},
			"no key":        {archive, keyless, "encryption key"},
			"other prefix":  {archive, prefixed, "database.table_prefix"},
			"folder unset":  {archive, unset, "binary.root"},
			"newer":         {altered(t, archive, `"schemaVersion": `, `"schemaVersion": 9`), to.Options, "newer"},
			"newer format":  {altered(t, archive, `"format": 1`, `"format": 2`), to.Options, "newer"},
			"no backup":     {[]byte("hello"), to.Options, "no backup"},
			"nothing":       {nil, to.Options, "no backup"},
		} {
			if _, err := Restore(t.Context(), bad.options, bytes.NewReader(bad.archive)); err == nil || !strings.Contains(err.Error(), bad.want) {
				t.Errorf("%s: Restore() = %v, want %q", name, err, bad.want)
			}
			if _, _, err := Check(t.Context(), bad.options, bytes.NewReader(bad.archive)); err == nil && !slices.Contains([]string{"other prefix", "folder unset", "newer"}, name) {
				t.Errorf("%s: Check() finds nothing wrong", name)
			}
		}
		if got := to.holds(t); got != want {
			t.Errorf("the server holds\n%s\nwant\n%s", got, want)
		}
		if left, _ := filepath.Glob(filepath.Join(to.root, "*restor*")); len(left) > 0 {
			t.Errorf("left %v", left)
		}
		// Whoever lost the key gets everything else back.
		other.LostKey = true
		if _, err := Restore(t.Context(), other, bytes.NewReader(archive)); err != nil {
			t.Errorf("without the key: %v", err)
		}
		if got := to.holds(t); !strings.Contains(got, "first[") {
			t.Errorf("without the key the server holds\n%s", got)
		}
	})
}

// edited passes each entry of a backup through edit, which may drop it.
func edited(t *testing.T, archive []byte, edit func(*tar.Header, []byte) ([]byte, bool)) []byte {
	t.Helper()
	zip, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	writer := tar.NewWriter(zipped)
	for entries := tar.NewReader(zip); ; {
		header, err := entries.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(entries)
		if err != nil {
			t.Fatal(err)
		}
		content, keep := edit(header, content)
		if !keep {
			continue
		}
		header.Size = int64(len(content))
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(writer.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func without(t *testing.T, archive []byte, name string) []byte {
	found := false
	result := edited(t, archive, func(header *tar.Header, content []byte) ([]byte, bool) {
		found = found || header.Name == name
		return content, header.Name != name
	})
	if !found {
		t.Fatalf("the backup has no %s", name)
	}
	return result
}

func altered(t *testing.T, archive []byte, from, to string) []byte {
	return edited(t, archive, func(header *tar.Header, content []byte) ([]byte, bool) {
		if header.Name == manifestName {
			content = bytes.Replace(content, []byte(from), []byte(to), 1)
		}
		return content, true
	})
}

// A backup that somebody else made writes nowhere but into the folders of the server.
func TestABackupStaysInItsFolders(t *testing.T) {
	from := newServer(t, config.Database{Driver: "sqlite"})
	from.fill(t, "first")
	archive := from.backup(t)
	for name, change := range map[string]func(*tar.Header){
		"up":             func(header *tar.Header) { header.Name = "files/files/../../../out" },
		"absolute":       func(header *tar.Header) { header.Name = "files/files//etc/out" },
		"another":        func(header *tar.Header) { header.Name = "files/etc/out" },
		"a device":       func(header *tar.Header) { header.Typeflag = tar.TypeFifo },
		"through a link": func(header *tar.Header) { header.Name = "files/files/default/up/out" },
	} {
		to := newServer(t, config.Database{Driver: "sqlite"})
		bad := edited(t, archive, func(header *tar.Header, content []byte) ([]byte, bool) {
			switch header.Name {
			case "files/files/default/link":
				header.Name, header.Linkname = "files/files/default/up", "../../../.."
			case "files/files/default/notes.txt":
				change(header)
				if header.Typeflag == tar.TypeFifo {
					return nil, true
				}
			}
			return content, true
		})
		if _, err := Restore(t.Context(), to.Options, bytes.NewReader(bad)); err == nil {
			t.Errorf("%s: it was restored", name)
		}
		if entries, _ := os.ReadDir(to.root); len(entries) > 0 {
			t.Errorf("%s: it left %v", name, entries)
		}
	}
}

// While a server runs, a backup of it is whole, and nothing can be restored over it.
func TestABackupOfARunningServer(t *testing.T) {
	onEach(t, func(t *testing.T, fresh func() *server) {
		one := fresh()
		one.fill(t, "first")
		db := one.open(t)
		tenant := repository.TenantScope{ID: repository.DefaultTenantID}
		store := repository.NewCredentialStore(db.DB, one.Cipher)
		stop, stopped := make(chan struct{}), make(chan error, 1)
		go func() {
			for number := 0; ; number++ {
				select {
				case <-stop:
					stopped <- nil
					return
				default:
				}
				if _, err := store.Create(context.Background(), tenant, credentials.Record{Name: fmt.Sprint("more ", number), Type: "httpBearerAuth", Fields: map[string]string{"token": "t"}}); err != nil {
					stopped <- err
					return
				}
			}
		}()
		archive := one.backup(t)
		close(stop)
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
		if _, err := Restore(t.Context(), one.Options, bytes.NewReader(archive)); err == nil || !strings.Contains(err.Error(), "stop every kilasflow process") {
			t.Errorf("Restore() under a running server = %v", err)
		}
		if _, err := store.Create(t.Context(), tenant, credentials.Record{Name: "after", Type: "httpBearerAuth", Fields: map[string]string{"token": "t"}}); err != nil {
			t.Errorf("the server cannot write any more: %v", err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := Restore(t.Context(), one.Options, bytes.NewReader(archive)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(one.holds(t), "secret of first") {
			t.Error("the restored server lacks its credential")
		}
	})
}

// A SQLite database of a workflow is copied as one, with what is still in its log.
func TestADatabaseOfAWorkflowIsCopiedWhole(t *testing.T) {
	one := newServer(t, config.Database{Driver: "sqlite"})
	one.fill(t, "first")
	one.write(t, "sqlite/default/broken.db", sqliteMagic+"and nothing more")
	db, err := openSQLite(filepath.Join(one.root, "sqlite/default/orders.db"), "journal_mode(WAL)", "wal_autocheckpoint(0)")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{"CREATE TABLE orders (id)", "INSERT INTO orders VALUES (41), (42)"} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	archive := one.backup(t)
	to := newServer(t, config.Database{Driver: "sqlite"})
	if _, err := Restore(t.Context(), to.Options, bytes.NewReader(archive)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	entries, err := os.ReadDir(filepath.Join(to.root, "sqlite/default"))
	if err != nil || len(entries) != 2 {
		t.Errorf("restored %v, %v, want the two databases alone", entries, err)
	}
	copied, err := openSQLite(filepath.Join(to.root, "sqlite/default/orders.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = copied.Close() }()
	var sum int
	if err := copied.QueryRowContext(t.Context(), "SELECT sum(id) FROM orders").Scan(&sum); err != nil || sum != 83 {
		t.Errorf("the orders add up to %d, %v", sum, err)
	}
}

// What a restored PostgreSQL looks like is what it looked like, in the words of
// PostgreSQL's own pg_dump. A migration that brings something new, such as a view or
// a trigger, fails here until a backup knows it.
func TestThePostgresSchemaComesBackTheSame(t *testing.T) {
	from := newServer(t, config.Database{Driver: "postgres", DSN: emptyPostgres(t)})
	// Where the server has pgvector, the tables for vectors are there as well.
	if connection, err := connect(t.Context(), from.Database); err != nil {
		t.Fatal(err)
	} else {
		_, err := connection.Exec(t.Context(), "CREATE EXTENSION IF NOT EXISTS vector")
		t.Logf("pgvector: %v", err == nil)
		_ = connection.Close(t.Context())
	}
	from.fill(t, "first")
	to := newServer(t, config.Database{Driver: "postgres", DSN: emptyPostgres(t)})
	if _, err := Restore(t.Context(), to.Options, bytes.NewReader(from.backup(t))); err != nil {
		t.Fatal(err)
	}
	connection, err := connect(t.Context(), from.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.Close(context.Background()) }()
	var others int
	if err := connection.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM pg_class c WHERE relnamespace = 'public'::regnamespace AND relkind NOT IN ('r', 'i', 'S') AND NOT EXISTS (SELECT FROM pg_depend d WHERE d.objid = c.oid AND d.deptype = 'e'))
		+ (SELECT count(*) FROM pg_proc p WHERE pronamespace = 'public'::regnamespace AND NOT EXISTS (SELECT FROM pg_depend d WHERE d.objid = p.oid AND d.deptype = 'e'))
		+ (SELECT count(*) FROM pg_trigger WHERE NOT tgisinternal) + (SELECT count(*) FROM pg_policy)`).Scan(&others); err != nil {
		t.Fatal(err)
	}
	if others > 0 {
		t.Errorf("the schema has %d views, functions, triggers or the like, which a backup does not hold", others)
	}
	program, err := exec.LookPath("pg_dump")
	if err != nil {
		t.Skip("pg_dump is not installed")
	}
	dump := func(one *server, what ...string) string {
		out, err := exec.Command(program, append(what, "--no-owner", "--no-privileges", "--restrict-key=test", one.Database.DSN)...).CombinedOutput()
		if err != nil {
			out, err = exec.Command(program, append(what, "--no-owner", "--no-privileges", one.Database.DSN)...).CombinedOutput()
		}
		if err != nil {
			t.Skipf("pg_dump = %v: %s", err, out)
		}
		lines := strings.Split(string(out), "\n")
		return strings.Join(slices.DeleteFunc(lines, func(line string) bool { return strings.HasPrefix(line, `\`) && strings.Contains(line, "restrict") }), "\n")
	}
	for _, what := range []string{"--schema-only", "--data-only"} {
		if before, after := dump(from, what), dump(to, what); before != after {
			was, is := strings.Split(before, "\n"), strings.Split(after, "\n")
			for index := range min(len(was), len(is)) {
				if was[index] != is[index] {
					t.Errorf("%s: line %d was\n%s\nand is\n%s", what, index, was[index], is[index])
					break
				}
			}
		} else if len(before) < 1000 {
			t.Errorf("%s: pg_dump wrote only %q", what, before)
		}
	}
}

// Before a new version changes a SQLite database it is copied, and that copy can be
// restored.
func TestTheDatabaseIsCopiedBeforeAnUpgrade(t *testing.T) {
	one := newServer(t, config.Database{Driver: "sqlite"})
	copied := func() string {
		db := one.open(t)
		defer func() { _ = db.Close() }()
		path, err := CopyBeforeUpgrade(t.Context(), db, one.Database.DSN)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	if path := copied(); path != "" {
		t.Errorf("a new database was copied to %s", path)
	}
	one.fill(t, "first")
	if path := copied(); path != "" {
		t.Errorf("a database that needs no upgrade was copied to %s", path)
	}
	one.write(t, "kilasflow.db.before-upgrade-3", "an older copy")
	db := one.open(t)
	if err := database.Rollback(db, database.Quiet()); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	path := copied()
	if path == "" {
		t.Fatal("no copy was made")
	}
	if all, _ := filepath.Glob(one.Database.DSN + beforeUpgrade + "*"); !slices.Equal(all, []string{path}) {
		t.Errorf("there are %v, want the newest copy alone", all)
	}
	db = one.open(t)
	if err := database.Migrate(db, database.Quiet()); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	want := one.holds(t)
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	restored, err := Restore(t.Context(), one.Options, file)
	if err != nil || !restored.Bare || len(restored.Before) != 1 {
		t.Fatalf("Restore() = %+v, %v", restored, err)
	}
	db = one.open(t)
	now, newest, err := database.Versions(db)
	_ = db.Close()
	if err != nil || now >= newest {
		t.Errorf("the schema version is %d of %d, %v, want the one before the upgrade", now, newest, err)
	}
	if got := one.holds(t); got != want {
		t.Errorf("the server holds\n%s\nwant\n%s", got, want)
	}
}

func TestAServerWithoutADatabaseHasNoBackup(t *testing.T) {
	onEach(t, func(t *testing.T, fresh func() *server) {
		one := fresh()
		if _, _, err := Create(t.Context(), one.Options, io.Discard); !errors.Is(err, ErrNoDatabase) {
			t.Errorf("Create() = %v", err)
		}
		if entries, _ := os.ReadDir(one.root); len(entries) > 0 {
			t.Errorf("it made %v", entries)
		}
	})
}

// The commit is the last step: when it fails, every file is where it was.
func TestAFailedExchangeIsTakenBack(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{"a": "old a", "b": "old b", "a.new": "new a", "b.new": "new b"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := func(name string) string { return filepath.Join(root, name) }
	swapsOf := func(all ...swap) *swaps {
		made := newSwaps(Options{Folders: []Folder{{Path: at("a")}}}, "x")
		made.all = all
		return made
	}
	both := swapsOf(swap{staged: at("a.new"), path: at("a")}, swap{staged: at("b.new"), path: at("b")})
	if err := both.run(func() error {
		// A server that starts now would have a part of each.
		if Unfinished(Options{Folders: []Folder{{Path: at("a")}}}) == nil {
			t.Error("nothing says that an exchange is under way")
		}
		return errors.New("no commit")
	}); err == nil || err.Error() != "no commit" {
		t.Errorf("run() = %v", err)
	}
	for name, want := range map[string]string{"a": "old a", "b": "old b"} {
		if got, err := os.ReadFile(at(name)); err != nil || string(got) != want {
			t.Errorf("%s holds %q, %v", name, got, err)
		}
	}
	// What an earlier restore kept is not overwritten.
	if err := os.WriteFile(at("a.before-restore-x"), []byte("older"), 0o600); err != nil {
		t.Fatal(err)
	}
	again := swapsOf(swap{staged: at("a.new"), path: at("a")})
	if err := again.run(func() error { return nil }); err != nil || !slices.Equal(again.kept, []string{at("a.before-restore-x-2")}) {
		t.Errorf("run() = %v, kept %v", err, again.kept)
	}
	if got, _ := os.ReadFile(at("a.before-restore-x")); string(got) != "older" {
		t.Errorf("the older one holds %q", got)
	}
	both.clean()
	if entries, _ := os.ReadDir(root); len(entries) != 4 {
		t.Errorf("there are %v", entries)
	}
}

// halfway is a backup that is read up to its middle, and goes on after during.
type halfway struct {
	io.Reader
	during func()
}

func halfOf(archive []byte, during func()) io.Reader {
	half := len(archive) / 2
	return io.MultiReader(bytes.NewReader(archive[:half]), &halfway{during: during}, bytes.NewReader(archive[half:]))
}

func (reader *halfway) Read([]byte) (int, error) {
	reader.during()
	return 0, io.EOF
}

// A server that starts while a restore reads finds the database locked, whether there
// was one before or not.
func TestNoServerStartsUnderARestore(t *testing.T) {
	from := newServer(t, config.Database{Driver: "sqlite"})
	from.fill(t, "first")
	archive, want := from.backup(t), from.holds(t)
	for name, filled := range map[string]bool{"over data": true, "into nothing": false} {
		t.Run(name, func(t *testing.T) {
			to := newServer(t, config.Database{Driver: "sqlite"})
			if filled {
				to.fill(t, "second")
			}
			if _, err := Restore(t.Context(), to.Options, halfOf(archive, func() {
				db, err := openSQLite(filepath.Join(to.root, "kilasflow.db"), "busy_timeout(0)")
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = db.Close() }()
				if _, err := db.ExecContext(t.Context(), "CREATE TABLE meanwhile (id)"); !database.Locked(err) {
					t.Errorf("a server got at the database: %v", err)
				}
			})); err != nil {
				t.Fatal(err)
			}
			if left, _ := filepath.Glob(filepath.Join(to.root, "*-journal")); len(left) > 0 {
				t.Errorf("left %v", left)
			}
			if got := to.holds(t); got != want {
				t.Errorf("the server holds\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// The log of a database that is gone would be read into the new one.
func TestTheLogOfALostDatabaseGoesAside(t *testing.T) {
	from := newServer(t, config.Database{Driver: "sqlite"})
	from.fill(t, "first")
	archive, want := from.backup(t), from.holds(t)
	lost := newServer(t, config.Database{Driver: "sqlite"})
	path := filepath.Join(lost.root, "kilasflow.db")
	db, err := openSQLite(path, "journal_mode(WAL)", "wal_autocheckpoint(0)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "CREATE TABLE old (id)"); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(path + "-wal")
	if err != nil || len(log) == 0 {
		t.Fatalf("no log: %v", err)
	}
	_ = db.Close()
	_ = os.Remove(path)
	lost.write(t, "kilasflow.db-wal", string(log))

	if _, err := Restore(t.Context(), lost.Options, bytes.NewReader(archive[:len(archive)/2])); err == nil {
		t.Error("half a backup was restored")
	}
	if entries, _ := os.ReadDir(lost.root); len(entries) != 1 || entries[0].Name() != "kilasflow.db-wal" {
		t.Errorf("a restore that failed left %v", entries)
	}
	restored, err := Restore(t.Context(), lost.Options, bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	if got := lost.holds(t); got != want {
		t.Errorf("the server holds\n%s\nwant\n%s", got, want)
	}
	if len(restored.Before) != 1 || !strings.HasSuffix(restored.Before[0], "-wal") {
		t.Fatalf("kept %v", restored.Before)
	}
	if kept, err := os.ReadFile(restored.Before[0]); err != nil || !bytes.Equal(kept, log) {
		t.Errorf("the log that was kept is another: %v", err)
	}
}

// A database that nothing can read any more is what a backup is for.
func TestADamagedDatabaseIsReplaced(t *testing.T) {
	from := newServer(t, config.Database{Driver: "sqlite"})
	from.fill(t, "first")
	to := newServer(t, config.Database{Driver: "sqlite"})
	to.write(t, "kilasflow.db", strings.Repeat("damaged ", 2000))
	to.write(t, "kilasflow.db-wal", "its log")
	to.write(t, "kilasflow.db.restoring-20260101-000000", "left by a restore that was killed")
	restored, err := Restore(t.Context(), to.Options, bytes.NewReader(from.backup(t)))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := to.holds(t), from.holds(t); got != want {
		t.Errorf("the server holds\n%s\nwant\n%s", got, want)
	}
	if len(restored.Before) == 0 {
		t.Fatal("the damaged one is not kept")
	}
	for suffix, want := range map[string]string{"": "damaged ", "-wal": "its log"} {
		if got, err := os.ReadFile(restored.Before[0] + suffix); err != nil || !strings.HasPrefix(string(got), want) {
			t.Errorf("kept %q%s: %.20q, %v", restored.Before[0], suffix, got, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(to.root, "*restoring*")); len(left) > 0 {
		t.Errorf("left %v", left)
	}
}

// Data tables are made, changed and dropped while a server runs.
func TestABackupWhileDataTablesChange(t *testing.T) {
	one := newServer(t, config.Database{Driver: "postgres", DSN: emptyPostgres(t)})
	one.fill(t, "first")
	db := one.open(t)
	defer func() { _ = db.Close() }()
	engine, err := datastore.NewEngine(db, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	changed := make(chan error, 2)
	for worker := range 2 {
		go func() {
			for number := 0; ctx.Err() == nil; number++ {
				table, err := engine.Create(context.Background(), repository.DefaultTenantID, fmt.Sprint("passing ", worker, number), []datastore.ColumnInput{{Name: "text", Type: "string"}})
				if err == nil {
					err = engine.Drop(context.Background(), repository.DefaultTenantID, table.ID)
				}
				if err != nil {
					changed <- err
					return
				}
			}
			changed <- nil
		}()
	}
	var archive []byte
	for range 10 {
		archive = one.backup(t)
	}
	stop()
	if err := errors.Join(<-changed, <-changed); err != nil {
		t.Fatal(err)
	}
	to := newServer(t, config.Database{Driver: "postgres", DSN: emptyPostgres(t)})
	if _, err := Restore(t.Context(), to.Options, bytes.NewReader(archive)); err != nil {
		t.Fatal(err)
	}
	if got := to.holds(t); !strings.Contains(got, "first[") {
		t.Errorf("the server holds\n%s", got)
	}
}

// A backup made without the server's key would be restored under any, and one made
// with another is refused later by whoever has the right one.
func TestABackupNeedsTheKeyOfTheServer(t *testing.T) {
	onEach(t, func(t *testing.T, fresh func() *server) {
		one := fresh()
		one.fill(t, "first")
		for name, test := range map[string]struct {
			cipher *credentials.Cipher
			want   error
		}{"no key": {nil, ErrNoKey}, "another key": {cipherOf(t, 2), ErrOtherKey}} {
			options := one.Options
			options.Cipher = test.cipher
			if _, _, err := Create(t.Context(), options, io.Discard); !errors.Is(err, test.want) {
				t.Errorf("%s: %v, want %v", name, err, test.want)
			}
			options.LostKey = true
			var archive bytes.Buffer
			if _, _, err := Create(t.Context(), options, &archive); err != nil {
				t.Errorf("%s, which is lost: %v", name, err)
			}
			if manifest, _, err := Check(t.Context(), options, &archive); err != nil || !manifest.KeyUnknown() {
				t.Errorf("%s, which is lost: the backup is %+v, %v", name, manifest, err)
			}
		}
	})
}

// What a killed backup left goes with the next one, and a living one is left alone.
func TestFoldersOfKilledBackupsAreCleared(t *testing.T) {
	root := t.TempDir()
	dead, _, err := scratch(root)
	if err != nil {
		t.Fatal(err)
	}
	alive, done, err := scratch(root)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	// The lock of a program goes with it.
	_ = os.Remove(filepath.Join(dead, lockName))
	for _, folder := range []string{dead, alive} {
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(folder, old, old); err != nil {
			t.Fatal(err)
		}
	}
	_, last, err := scratch(root)
	if err != nil {
		t.Fatal(err)
	}
	last()
	if _, err := os.Stat(dead); err == nil {
		t.Error("the folder of the killed one is still there")
	}
	if _, err := os.Stat(alive); err != nil {
		t.Errorf("the folder of the living one is gone: %v", err)
	}
}
