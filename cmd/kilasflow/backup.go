package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kilaslab/kilas-flow/internal/backup"
	"github.com/kilaslab/kilas-flow/internal/cli"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// backupCommands are the flags that work on the data of a server and start none.
type backupCommands struct {
	create, restore, check *string
	replace, lostKey       *bool
}

func backupFlags(flags *flag.FlagSet) backupCommands {
	return backupCommands{
		create: flags.String("backup", "",
			"write everything the server keeps into this file, or a new one in this folder, or - for standard output, then exit; the server may run meanwhile"),
		restore: flags.String("restore", "",
			"put back a backup, a file or - for standard input, then exit; stop the server first. Needs -replace where the server holds data"),
		check: flags.String("check-backup", "",
			"read a backup, a file or - for standard input, and say whether it is whole and this server's key opens it, then exit"),
		replace: flags.Bool("replace", false,
			"with -restore: put the backup in the place of data the server holds already, which is kept beside it"),
		lostKey: flags.Bool("lost-key", false,
			"with -restore: go on without the encryption key of the backup; every credential has to be made again"),
	}
}

func (commands backupCommands) all() map[string]*string {
	return map[string]*string{"backup": commands.create, "restore": commands.restore, "check-backup": commands.check}
}

// isEmpty reports a flag whose value came out empty, from a variable nobody set.
func (commands backupCommands) isEmpty(visited *flag.Flag) bool {
	_, ours := commands.all()[visited.Name]
	return ours && strings.TrimSpace(visited.Value.String()) == ""
}

func (commands backupCommands) asked() bool {
	for _, value := range commands.all() {
		if *value != "" {
			return true
		}
	}
	return *commands.replace || *commands.lostKey
}

func (commands backupCommands) run(load func(string) (config.Config, error), configPath string) error {
	// Standard output is the backup's, and whoever runs this reads the rest.
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	slog.SetDefault(log)
	asked := 0
	for _, value := range commands.all() {
		if *value != "" {
			asked++
		}
	}
	if (*commands.replace || *commands.lostKey) && *commands.restore == "" {
		return errors.New("-replace and -lost-key belong to -restore")
	}
	if asked > 1 {
		return errors.New("use one of -backup, -restore and -check-backup at a time")
	}
	cfg, err := load(configPath)
	if err != nil {
		return err
	}
	limitMemory(os.DirFS("/sys/fs/cgroup"))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	options := backup.Options{Database: cfg.Database, Folders: backupFolders(cfg), Version: version, Replace: *commands.replace, LostKey: *commands.lostKey}
	switch keys, err := loadCredentialKeys(ctx, cfg, log); {
	case err == nil:
		options.Cipher = keys.cipher
	case !errors.Is(err, credentials.ErrNoKey):
		return err
	}
	switch {
	case *commands.create != "":
		return createBackup(ctx, cfg, options, *commands.create, os.Stdout, cli.IsTTY(os.Stdout), os.Stderr)
	case *commands.restore != "":
		return restoreBackup(ctx, cfg, options, *commands.restore, os.Stdin, os.Stderr)
	}
	return checkBackup(ctx, cfg, options, *commands.check, os.Stdin, os.Stderr)
}

// backupFolders are the folders whose content a server cannot make again. The caches
// are not among them, nor the sign-ins of coding agents, which belong to a person.
func backupFolders(cfg config.Config) []backup.Folder {
	folders := []backup.Folder{
		{Name: "binary", Key: "binary.root", Path: cfg.Binary.Root},
		{Name: "sqlite", Key: "sql.sqlite_root", Path: cfg.SQL.SQLiteRoot},
		{Name: "files", Key: "files.root", Path: cfg.Files.Root},
		{Name: "commands", Key: "commands.root", Path: cfg.Commands.Root},
		{Name: "agent-workspaces", Key: "codingagent.workspace_root"},
		{Name: "agent-state", Key: "codingagent.state_root"},
	}
	if cfg.CodingAgent.Mode != config.CodingAgentOff {
		folders[4].Path, folders[5].Path = cfg.CodingAgent.WorkspaceRoot, cfg.CodingAgent.StateRoot
	}
	for index := range folders {
		folders[index].Path = strings.TrimSpace(folders[index].Path)
	}
	return folders
}

func createBackup(ctx context.Context, cfg config.Config, options backup.Options, to string, stdout io.Writer, terminal bool, say io.Writer) error {
	var manifest backup.Manifest
	var contents backup.Contents
	var err error
	if to == "-" {
		if terminal {
			return errors.New("-backup - writes the backup to standard output: send it to a file, with > kilasflow.tar.gz")
		}
		manifest, contents, err = backup.Create(ctx, options, stdout)
	} else {
		if info, statErr := os.Stat(to); statErr == nil && info.IsDir() {
			to = filepath.Join(to, "kilasflow-"+time.Now().Format("2006-01-02-150405")+".tar.gz")
		}
		manifest, contents, err = backupFile(ctx, options, to)
	}
	if err != nil {
		return fmt.Errorf("no backup was made: %w", err)
	}
	where := to
	if to == "-" {
		where = "standard output"
	}
	_, _ = fmt.Fprintf(say, "The backup is written to %s: %s.\n", where, described(manifest, contents))
	for _, name := range contents.Changed {
		_, _ = fmt.Fprintf(say, "This file was written to meanwhile and may be incomplete: %s\n", name)
	}
	for _, name := range contents.Skipped {
		_, _ = fmt.Fprintf(say, "Not in the backup, because it cannot be read or is no file: %s\n", name)
	}
	if options.Cipher == nil {
		_, _ = fmt.Fprintf(say, "This server has no encryption key (%s), so the backup holds no credentials.\n", cfg.Security.EncryptionKeyEnv)
	} else {
		_, _ = fmt.Fprintf(say, "The encryption key is NOT in it. Without %s nobody can read its credentials, and a restore has to do without them: keep that key somewhere else.\n", cfg.Security.EncryptionKeyEnv)
	}
	return nil
}

// backupFile writes a file under another name until it is whole.
func backupFile(ctx context.Context, options backup.Options, to string) (manifest backup.Manifest, contents backup.Contents, err error) {
	if _, err := os.Lstat(to); err == nil {
		return manifest, contents, fmt.Errorf("%s exists already", to)
	}
	partial := to + ".partial"
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return manifest, contents, err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(partial)
		}
	}()
	manifest, contents, err = backup.Create(ctx, options, file)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return manifest, contents, err
	}
	return manifest, contents, os.Rename(partial, to)
}

// described says what is in a backup, in a few words.
func described(manifest backup.Manifest, contents backup.Contents) string {
	var parts []string
	if contents.Database > 0 {
		parts = append(parts, "a database of "+size(contents.Database))
	}
	if len(contents.Rows) > 0 {
		rows := int64(0)
		for _, count := range contents.Rows {
			rows += count
		}
		parts = append(parts, fmt.Sprintf("%d rows in %d tables", rows, len(contents.Rows)))
	}
	files, bytes := int64(0), int64(0)
	for _, counts := range contents.Folders {
		files, bytes = files+counts.Files, bytes+counts.Bytes
	}
	if files > 0 {
		parts = append(parts, fmt.Sprintf("%d files of %s", files, size(bytes)))
	}
	text := strings.Join(parts, " and ")
	if !manifest.Created.IsZero() {
		text += fmt.Sprintf(", from %s, version %s", manifest.Created.Local().Format("2006-01-02 15:04 MST"), manifest.Server)
	}
	return text
}

func size(bytes int64) string {
	switch {
	case bytes >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30))
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
	}
	return fmt.Sprintf("%d KB", (bytes+1023)>>10)
}

func openBackup(from string, stdin io.Reader) (io.Reader, func(), error) {
	if from == "-" {
		return stdin, func() {}, nil
	}
	file, err := os.Open(from)
	if err != nil {
		return nil, nil, err
	}
	return file, func() { _ = file.Close() }, nil
}

func restoreBackup(ctx context.Context, cfg config.Config, options backup.Options, from string, stdin io.Reader, say io.Writer) error {
	in, done, err := openBackup(from, stdin)
	if err != nil {
		return err
	}
	defer done()
	restored, err := backup.Restore(ctx, options, in)
	if err != nil {
		return fmt.Errorf("nothing was changed: %w", explained(err, cfg))
	}
	_, _ = fmt.Fprintf(say, "Restored: %s.\n", described(restored.Manifest, restored.Contents))
	if restored.Bare {
		_, _ = fmt.Fprintln(say, "The file held the database alone, so the files of runs and workflows stayed as they were.")
	}
	if len(restored.Before) > 0 {
		_, _ = fmt.Fprintf(say, "What was there before is kept. Delete it when you don't need it any more:\n  %s\n", strings.Join(restored.Before, "\n  "))
	}
	_, _ = fmt.Fprintln(say, "Start the server now.")
	return nil
}

func checkBackup(ctx context.Context, cfg config.Config, options backup.Options, from string, stdin io.Reader, say io.Writer) error {
	in, done, err := openBackup(from, stdin)
	if err != nil {
		return err
	}
	defer done()
	manifest, contents, err := backup.Check(ctx, options, in)
	if err != nil {
		return explained(err, cfg)
	}
	_, _ = fmt.Fprintf(say, "The backup is whole: %s.\n", described(manifest, contents))
	if len(manifest.KeyCheck) > 0 {
		_, _ = fmt.Fprintln(say, "This server's encryption key opens its credentials.")
	}
	return nil
}

// explained names the variable that holds the key, or the flag that is missing.
func explained(err error, cfg config.Config) error {
	if errors.Is(err, backup.ErrHoldsData) {
		return fmt.Errorf("%w: to put the backup in its place, add -replace. What is there now is kept beside it", err)
	}
	if errors.Is(err, backup.ErrKey) {
		return fmt.Errorf("%w: set %s to the one from that server. If it is lost, -restore with -lost-key brings back everything but the credentials, which you then make again", err, cfg.Security.EncryptionKeyEnv)
	}
	return err
}

// copyBeforeUpgrade keeps the way back open on SQLite. Without a copy the server
// starts all the same, as it did before it made any.
func copyBeforeUpgrade(ctx context.Context, cfg config.Database, db *database.DB, log *slog.Logger) {
	if cfg.Driver != "sqlite" {
		return
	}
	copied, err := backup.CopyBeforeUpgrade(ctx, db, cfg.DSN)
	switch {
	case err != nil:
		log.Warn("the database is upgraded without a copy of it as it was", "error", err)
	case copied != "":
		log.Info("kept a copy of the database as it was before this upgrade: to go back, restore it with -restore and start the old version", "copy", copied)
	}
}
