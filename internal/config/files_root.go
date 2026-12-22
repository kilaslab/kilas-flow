package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"strings"
	"syscall"
)

// validateFilesRoot refuses a files.root that would hand a tenant another
// part of the server's own data.
//
// Every tenant works in <files.root>/<tenant id>, and a tenant id is a plain
// name, so a files.root that is or contains a data folder lets a tenant named
// after a folder in it read and write that folder: with files.root ./data, a
// tenant called binary works in every tenant's payloads, and one called
// sqlite in every SQLite credential's database; with files.root ".", a tenant
// called data reaches KilasFlow's own database. A files.root inside a data
// folder mixes tenant files into a tree another part of the server owns and
// may remove or trust. Paths are compared absolute and cleaned, with symbolic
// links resolved as far as the folders exist, so a link or a second spelling
// cannot hide an overlap.
func (c Config) validateFilesRoot() error {
	root := strings.TrimSpace(c.Files.Root)
	if root == "" {
		return nil
	}
	resolvedRoot, err := resolveDataPath(root)
	if err != nil {
		return fmt.Errorf("files.root %q: %w", root, err)
	}

	// Folders another part of the server owns outright: files.root may not
	// be one, contain one, or sit inside one.
	for _, folder := range c.dataFolders() {
		if strings.TrimSpace(folder.value) == "" {
			continue
		}
		resolved, err := resolveDataPath(folder.value)
		if err != nil {
			return fmt.Errorf("%s %q: %w", folder.key, folder.value, err)
		}
		switch {
		case resolved == resolvedRoot:
			return fmt.Errorf("files.root %q is the same folder as %s; give the Read/Write Files from Disk node a folder of its own", root, folder.key)
		case pathWithin(resolved, resolvedRoot):
			return fmt.Errorf("files.root %q contains %s %q, so a tenant named after a folder in it could read and write it; give the Read/Write Files from Disk node a folder of its own", root, folder.key, folder.value)
		case pathWithin(resolvedRoot, resolved):
			return fmt.Errorf("files.root %q is inside %s %q; give the Read/Write Files from Disk node a folder of its own", root, folder.key, folder.value)
		}
	}

	// The database file, with the journal files SQLite keeps beside it:
	// files.root may not be or contain the folder that holds them. A folder
	// of its own inside that one (./data/files beside ./data/kilasflow.db)
	// reaches none of them.
	if c.Database.Driver == "sqlite" {
		if database := sqliteFile(c.Database.DSN); database != "" {
			folder, err := resolveDataPath(filepath.Dir(database))
			if err != nil {
				return fmt.Errorf("database.dsn: %w", err)
			}
			if folder == resolvedRoot || pathWithin(folder, resolvedRoot) {
				return fmt.Errorf("files.root %q is or contains the folder of the database (database.dsn), so a tenant could reach KilasFlow's own database; give the Read/Write Files from Disk node a folder of its own", root)
			}
		}
	}

	// Programs the server runs: a tenant must not be able to replace one.
	programs := []struct{ key, value string }{
		{"sidecar.node_path", c.Sidecar.NodePath},
		{"code.go_binary", c.Code.GoBinary},
	}
	for _, program := range programs {
		value := strings.TrimSpace(program.value)
		// A bare name is looked up on PATH at run time, not a path here.
		if value == "" || !strings.ContainsRune(filepath.ToSlash(value), '/') {
			continue
		}
		resolved, err := resolveDataPath(value)
		if err != nil {
			return fmt.Errorf("%s %q: %w", program.key, program.value, err)
		}
		if pathWithin(resolved, resolvedRoot) {
			return fmt.Errorf("files.root %q contains %s %q, which a tenant could replace; give the Read/Write Files from Disk node a folder of its own", root, program.key, program.value)
		}
	}
	return nil
}

// configuredPath is a path and the key it came from.
type configuredPath struct{ key, value string }

// dataFolders are the folders a part of the server owns outright.
func (c Config) dataFolders() []configuredPath {
	folders := []configuredPath{
		{"binary.root", c.Binary.Root},
		{"sql.sqlite_root", c.SQL.SQLiteRoot},
		{"code.cache_dir", c.Code.CacheDir},
		{"sidecar.runtime_dir", c.Sidecar.RuntimeDir},
		{"sidecar.packages_dir", c.Sidecar.PackagesDir},
		{"packs.dir", c.Packs.Dir},
	}
	// Their defaults name folders nothing uses while the node is off.
	if c.CodingAgent.Mode != CodingAgentOff {
		folders = append(folders, c.CodingAgent.folders()...)
	}
	return folders
}

// sqliteFile is the file a SQLite DSN names, made absolute, or empty for an
// in-memory database. It follows database.SQLitePath, which this package
// cannot import.
func sqliteFile(dsn string) string {
	raw, uri := strings.CutPrefix(strings.TrimSpace(dsn), "file:")
	if cut := strings.IndexByte(raw, '?'); cut >= 0 {
		raw = raw[:cut]
	}
	if uri {
		raw, _, _ = strings.Cut(raw, "#")
		if name, err := url.PathUnescape(raw); err == nil {
			raw = name
		}
	}
	if raw == "" || strings.HasPrefix(raw, ":") {
		return ""
	}
	return raw
}

// resolveDataPath makes a configured path absolute and clean, and resolves
// symbolic links in the longest part of it that exists, so two spellings of
// one folder compare equal whether or not it has been created yet.
func resolveDataPath(raw string) (string, error) {
	absolute, err := filepath.Abs(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	existing, rest := absolute, ""
	for {
		resolved, err := filepath.EvalSymlinks(existing)
		if err == nil {
			return filepath.Join(resolved, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return "", err
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return absolute, nil
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
}

// pathWithin reports whether inner is strictly below outer.
func pathWithin(inner, outer string) bool {
	relative, err := filepath.Rel(outer, inner)
	if err != nil || relative == "." {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
