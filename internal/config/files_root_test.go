package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// filesRootConfig is the default configuration with every data folder under
// one temporary data directory, as a deployment lays it out.
func filesRootConfig(t *testing.T) (Config, string) {
	t.Helper()
	data := filepath.Join(t.TempDir(), "data")
	cfg := Default()
	cfg.Database.Driver = "sqlite"
	cfg.Database.DSN = filepath.Join(data, "kilasflow.db")
	cfg.Binary.Root = filepath.Join(data, "binary")
	cfg.SQL.SQLiteRoot = filepath.Join(data, "sqlite")
	cfg.Code.CacheDir = filepath.Join(data, "codecache")
	cfg.Sidecar.RuntimeDir = filepath.Join(data, "sidecar")
	return cfg, data
}

func TestFilesRootMustBeAFolderOfItsOwn(t *testing.T) {
	t.Parallel()

	cfg, data := filesRootConfig(t)
	packages := filepath.Join(filepath.Dir(data), "packages")
	packs := filepath.Join(filepath.Dir(data), "packs")
	cfg.Sidecar.PackagesDir = packages
	cfg.Packs.Dir = packs
	cfg.Sidecar.NodePath = filepath.Join(filepath.Dir(data), "bin", "node")

	refused := []struct {
		name, root string
		needles    []string
	}{
		{"the data folder, which holds every other", data, []string{"contains binary.root"}},
		{"the folder above it", filepath.Dir(data), []string{"contains binary.root"}},
		{"binary.root itself", filepath.Join(data, "binary"), []string{"same folder as binary.root"}},
		{"inside binary.root", filepath.Join(data, "binary", "files"), []string{"inside binary.root"}},
		{"inside sql.sqlite_root", filepath.Join(data, "sqlite", "files"), []string{"inside sql.sqlite_root"}},
		{"code.cache_dir", filepath.Join(data, "codecache"), []string{"code.cache_dir"}},
		{"inside the sidecar's folder", filepath.Join(data, "sidecar", "x"), []string{"sidecar.runtime_dir"}},
		{"sidecar.packages_dir", packages, []string{"sidecar.packages_dir"}},
		{"inside packs.dir", filepath.Join(packs, "files"), []string{"packs.dir"}},
		{"the node binary's folder", filepath.Join(filepath.Dir(data), "bin"), []string{"sidecar.node_path"}},
		{"a second spelling of binary.root", filepath.Join(data, "x", "..", "binary") + string(filepath.Separator), []string{"binary.root"}},
	}
	for _, test := range refused {
		t.Run(test.name, func(t *testing.T) {
			candidate := cfg
			candidate.Files.Root = test.root
			err := candidate.Validate()
			if err == nil {
				t.Fatalf("files.root %q was accepted", test.root)
			}
			for _, needle := range append([]string{"files.root"}, test.needles...) {
				if !strings.Contains(err.Error(), needle) {
					t.Fatalf("error %q lacks %q", err, needle)
				}
			}
		})
	}

	// A folder of its own beside the others is fine, inside the data folder
	// or outside it, as is no files.root at all.
	for _, root := range []string{"", filepath.Join(data, "files"), filepath.Join(t.TempDir(), "files")} {
		candidate := cfg
		candidate.Files.Root = root
		if err := candidate.Validate(); err != nil {
			t.Fatalf("files.root %q: %v", root, err)
		}
	}
}

func TestFilesRootMayNotHoldTheDatabase(t *testing.T) {
	t.Parallel()

	cfg, data := filesRootConfig(t)
	// The other folders elsewhere, so only the database is in the way.
	elsewhere := t.TempDir()
	cfg.Binary.Root = filepath.Join(elsewhere, "binary")
	cfg.SQL.SQLiteRoot = filepath.Join(elsewhere, "sqlite")
	cfg.Code.CacheDir = filepath.Join(elsewhere, "codecache")
	cfg.Sidecar.RuntimeDir = filepath.Join(elsewhere, "sidecar")
	for _, root := range []string{data, filepath.Dir(data)} {
		candidate := cfg
		candidate.Files.Root = root
		if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), "database") {
			t.Fatalf("files.root %q holding the database: %v", root, err)
		}
	}
	// The same folder is fine for a PostgreSQL install, and for SQLite in
	// memory.
	for _, change := range []func(*Config){
		func(c *Config) { c.Database.Driver = "postgres"; c.Database.DSN = "postgres://localhost/kilasflow" },
		func(c *Config) { c.Database.DSN = "file::memory:?cache=shared" },
	} {
		candidate := cfg
		change(&candidate)
		candidate.Files.Root = data
		if err := candidate.Validate(); err != nil {
			t.Fatalf("files.root beside a database that is not a file here: %v", err)
		}
	}
}

func TestFilesRootComparesThroughSymbolicLinks(t *testing.T) {
	t.Parallel()

	cfg, data := filesRootConfig(t)
	if err := os.MkdirAll(cfg.Binary.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	// A link elsewhere that names binary.root, and a folder below a link.
	link := filepath.Join(t.TempDir(), "payloads")
	if err := os.Symlink(cfg.Binary.Root, link); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{link, filepath.Join(link, "files")} {
		candidate := cfg
		candidate.Files.Root = root
		if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), "binary.root") {
			t.Fatalf("files.root %q through a link into binary.root: %v", root, err)
		}
	}
	// binary.root given through a link, files.root as the real folder.
	candidate := cfg
	candidate.Binary.Root = link
	candidate.Files.Root = filepath.Join(data, "binary")
	if err := candidate.Validate(); err == nil || !strings.Contains(err.Error(), "binary.root") {
		t.Fatalf("binary.root through a link: %v", err)
	}
}

func TestFilesRootRelativeToTheWorkingDirectory(t *testing.T) {
	t.Parallel()

	// The defaults are relative: ./data/binary and the rest. files.root "."
	// and "./data" contain them; "./data/files" does not.
	cfg := Default()
	for _, root := range []string{".", "./data", "data/binary/../binary"} {
		candidate := cfg
		candidate.Files.Root = root
		if err := candidate.Validate(); err == nil {
			t.Fatalf("files.root %q accepted beside the default data folders", root)
		}
	}
	candidate := cfg
	candidate.Files.Root = "./data/files"
	if err := candidate.Validate(); err != nil {
		t.Fatalf("files.root ./data/files: %v", err)
	}
}
