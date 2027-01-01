package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/backup"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// serverIn is a server with a database in a folder of its own.
func serverIn(t *testing.T, key byte) (config.Config, backup.Options) {
	t.Helper()
	root := t.TempDir()
	cfg := rotationConfig(t)
	cfg.Database.DSN = filepath.Join(root, "kilasflow.db")
	cfg.Binary.Root, cfg.SQL.SQLiteRoot, cfg.Commands.Root = filepath.Join(root, "binary"), filepath.Join(root, "sqlite"), filepath.Join(root, "commands")
	t.Setenv("KILASFLOW_TEST_RESEAL_KEY", encodedKey(key))
	keys, err := loadCredentialKeys(t.Context(), cfg, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	return cfg, backup.Options{Database: cfg.Database, Folders: backupFolders(cfg), Version: "v1", Cipher: keys.cipher}
}

func migrated(t *testing.T, cfg config.Config) {
	t.Helper()
	db, err := database.Open(t.Context(), cfg.Database, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := database.Migrate(db, quietLogger()); err != nil {
		t.Fatal(err)
	}
}

// The commands work with files and with streams, and say what comes next.
func TestBackupCommands(t *testing.T) {
	ctx := context.Background()
	cfg, options := serverIn(t, 1)
	folder := t.TempDir()
	var said, stream bytes.Buffer
	if err := createBackup(ctx, cfg, options, "-", &stream, false, &said); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("a server that never ran: %v", err)
	}
	migrated(t, cfg)
	if err := createBackup(ctx, cfg, options, "-", &stream, true, &said); err == nil {
		t.Error("a backup went to a terminal")
	}
	stream.Reset()
	if err := createBackup(ctx, cfg, options, "-", &stream, false, &said); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said.String(), "KILASFLOW_TEST_RESEAL_KEY") {
		t.Errorf("it does not name the key that is not in the backup: %s", said.String())
	}
	for range 2 {
		if err := createBackup(ctx, cfg, options, folder, nil, false, &said); err != nil && !strings.Contains(err.Error(), "exists already") {
			t.Fatal(err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(folder, "kilasflow-*.tar.gz"))
	if len(files) == 0 {
		t.Fatal("no file in the folder")
	}
	info, err := os.Stat(files[0])
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the backup can be read by others: %v, %v", info.Mode(), err)
	}
	if err := createBackup(ctx, cfg, options, files[0], nil, false, &said); err == nil {
		t.Error("it wrote over a backup")
	}

	said.Reset()
	if err := checkBackup(ctx, cfg, options, files[0], nil, &said); err != nil || !strings.Contains(said.String(), "is whole") {
		t.Errorf("checkBackup() = %v: %s", err, said.String())
	}
	other, strange := serverIn(t, 2)
	if err := checkBackup(ctx, other, strange, "-", bytes.NewReader(stream.Bytes()), &said); err == nil || !strings.Contains(err.Error(), "set KILASFLOW_TEST_RESEAL_KEY") {
		t.Errorf("checkBackup() with another key = %v", err)
	}
	if err := restoreBackup(ctx, other, strange, "-", bytes.NewReader(stream.Bytes()), &said); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("restoreBackup() with another key = %v", err)
	}
	same, fits := serverIn(t, 1)
	migrated(t, same)
	if err := restoreBackup(ctx, same, fits, "-", bytes.NewReader(stream.Bytes()), &said); err == nil || !strings.Contains(err.Error(), "add -replace") {
		t.Errorf("restoreBackup() over data = %v", err)
	}
	fits.Replace = true
	said.Reset()
	if err := restoreBackup(ctx, same, fits, "-", bytes.NewReader(stream.Bytes()), &said); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said.String(), ".before-restore-") || !strings.Contains(said.String(), "Start the server now") {
		t.Errorf("it said %s", said.String())
	}
}

// Every folder a server keeps data in is in its backup, or is one of those that are
// left out on purpose. A new setting that names a folder has to be put in one of the
// two.
func TestABackupHasEveryFolder(t *testing.T) {
	cfg := config.Default()
	cfg.Files.Root, cfg.CodingAgent.Mode = "./data/files", config.CodingAgentHost
	var keys []string
	for _, folder := range backupFolders(cfg) {
		keys = append(keys, folder.Key)
		if folder.Path == "" {
			t.Errorf("%s has no path", folder.Key)
		}
	}
	keys = append(keys,
		"code.cache_dir", "sidecar.runtime_dir", // made again by the server
		"codingagent.login_root",            // a person's own sign-ins
		"packs.dir", "sidecar.packages_dir", // installed by the operator, like config.yaml
	)
	example, err := os.ReadFile("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	section := ""
	for _, line := range strings.Split(string(example), "\n") {
		if name, is := strings.CutSuffix(line, ":"); is && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "#") {
			section = name
		}
		name, value, is := strings.Cut(strings.TrimSpace(line), ":")
		if !is || strings.HasPrefix(name, "#") || !strings.HasPrefix(line, "  ") {
			continue
		}
		folder := strings.HasSuffix(name, "_dir") || name == "dir" || strings.HasSuffix(name, "root") || strings.Contains(value, "'./data/")
		if key := section + "." + name; folder && key != "database.dsn" && !slices.Contains(keys, key) {
			t.Errorf("%s (%s) is neither in a backup nor left out on purpose", key, strings.TrimSpace(value))
		}
	}
}

func TestBackupFlagsNeedAValue(t *testing.T) {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	commands := backupFlags(flags)
	if commands.asked() {
		t.Error("nothing was asked")
	}
	if err := flags.Parse([]string{"-backup", "", "-restore", "x"}); err != nil {
		t.Fatal(err)
	}
	empty := 0
	flags.Visit(func(visited *flag.Flag) {
		if commands.isEmpty(visited) {
			empty++
		}
	})
	if empty != 1 || !commands.asked() {
		t.Errorf("%d empty values, asked %t", empty, commands.asked())
	}
	*commands.create, *commands.restore, *commands.replace = "y", "", true
	if err := commands.run(config.Load, ""); err == nil || !strings.Contains(err.Error(), "-replace belongs") {
		t.Errorf("-replace without -restore = %v", err)
	}
	*commands.restore = "x"
	if err := commands.run(config.Load, ""); err == nil || !strings.Contains(err.Error(), "at a time") {
		t.Errorf("two at once = %v", err)
	}
}

// A PostgreSQL address is no file, and its password belongs in no log line.
func TestOnlyASQLiteDatabaseIsCopiedBeforeAnUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kilasflow.db")
	db, err := database.Open(t.Context(), config.Database{Driver: "sqlite", DSN: path}, database.Quiet())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := database.Migrate(db, database.Quiet()); err != nil {
		t.Fatal(err)
	}
	if err := database.Rollback(db, database.Quiet()); err != nil {
		t.Fatal(err)
	}
	for driver, dsn := range map[string]string{"sqlite": path, "postgres": "postgres://kilas:not-in-the-log@db/kilas"} {
		var said strings.Builder
		copyBeforeUpgrade(t.Context(), config.Database{Driver: driver, DSN: dsn}, db, slog.New(slog.NewTextHandler(&said, nil)))
		if copied := strings.Contains(said.String(), "kept a copy"); copied != (driver == "sqlite") || strings.Contains(said.String(), "not-in-the-log") {
			t.Errorf("%s: %s", driver, said.String())
		}
	}
}

// A server that waited for the lock of a restore goes on with the restored database,
// and not with the one that was there when it began to wait.
func TestAServerThatWaitedForARestoreHasItsData(t *testing.T) {
	from, options := serverIn(t, 1)
	migrated(t, from)
	mark := func(cfg config.Config, name string) {
		db, err := database.Open(t.Context(), cfg.Database, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if err := db.Exec("CREATE TABLE " + name + " (id)").Error; err != nil {
			t.Fatal(err)
		}
	}
	mark(from, "restored")
	var archive bytes.Buffer
	if _, _, err := backup.Create(t.Context(), options, &archive); err != nil {
		t.Fatal(err)
	}
	to, into := serverIn(t, 1)
	migrated(t, to)
	mark(to, "replaced")
	into.Replace = true
	type opened struct {
		db  *database.DB
		err error
	}
	server := make(chan opened, 1)
	half := archive.Len() / 2
	whole := archive.Bytes()
	in := io.MultiReader(bytes.NewReader(whole[:half]), readerFunc(func() {
		go func() {
			db, err := openDatabase(context.Background(), to, quietLogger())
			server <- opened{db, err}
		}()
		time.Sleep(300 * time.Millisecond)
	}), bytes.NewReader(whole[half:]))
	if _, err := backup.Restore(t.Context(), into, in); err != nil {
		t.Fatal(err)
	}
	got := <-server
	if got.err != nil {
		t.Fatal(got.err)
	}
	defer func() { _ = got.db.Close() }()
	if !got.db.Migrator().HasTable("restored") || got.db.Migrator().HasTable("replaced") {
		t.Error("the server has the database from before the restore")
	}
	marker := to.Database.DSN + ".restore-unfinished"
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openDatabase(t.Context(), to, quietLogger()); err == nil || !strings.Contains(err.Error(), marker) {
		t.Errorf("a server started on half a restore: %v", err)
	}
}

// readerFunc does something where a reader would read, and holds nothing.
type readerFunc func()

func (read readerFunc) Read([]byte) (int, error) {
	read()
	return 0, io.EOF
}
