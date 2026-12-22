//go:build unix

package packinstall

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/wasmtest"
)

func makePipe(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The server often runs as another user than the operator, so what is installed
// is readable whatever the operator's umask says, and writable by nobody else.
func TestInstalledFilesAreReadableWhateverTheUmask(t *testing.T) {
	f := newFixture(t)
	source := f.modulePack("code", wasmtest.MinimalModule(`[]`), nil)
	if err := os.Chmod(filepath.Join(source, "module.wasm"), 0o777); err != nil {
		t.Fatal(err)
	}
	for _, umask := range []int{0o077, 0} {
		old := syscall.Umask(umask)
		_, err := f.install(InstallOptions{Source: source, Replace: true})
		syscall.Umask(old)
		if err != nil {
			t.Fatal(err)
		}
		for path, want := range map[string]os.FileMode{"code": 0o755, "code/pack.json": 0o644, "code/pack.sha256": 0o644, "code/module.wasm": 0o644} {
			info, err := os.Stat(filepath.Join(f.packs, path))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != want {
				t.Errorf("umask %o: %s has mode %o, want %o", umask, path, info.Mode().Perm(), want)
			}
		}
	}
}

// So is a packs directory the install had to create, with its parents: a server
// that cannot list it does not start.
func TestACreatedPacksDirectoryIsReadableWhateverTheUmask(t *testing.T) {
	f := newFixture(t)
	parent := filepath.Join(filepath.Dir(f.packs), "srv")
	f.packs = filepath.Join(parent, "packs")
	source := f.source("acme", requestPack(t, "pack.acme", nil))
	old := syscall.Umask(0o077)
	_, err := f.install(InstallOptions{Source: source})
	syscall.Umask(old)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{parent, f.packs} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Errorf("%s has mode %o, want 755", path, info.Mode().Perm())
		}
	}

	// One that is there keeps the mode its operator gave it.
	if err := os.Chmod(f.packs, 0o750); err != nil {
		t.Fatal(err)
	}
	f.mustInstall(InstallOptions{Source: source, Replace: true})
	if info, err := os.Stat(f.packs); err != nil || info.Mode().Perm() != 0o750 {
		t.Errorf("an existing packs directory: %v, %v; want its mode unchanged", info.Mode(), err)
	}
}

// Run as root in a directory another user can write, the lock must not become a
// way to create a file somewhere else.
func TestTheLockDoesNotFollowALink(t *testing.T) {
	f := newFixture(t)
	source := f.source("acme", requestPack(t, "pack.acme", nil))
	outside := filepath.Join(filepath.Dir(f.packs), "outside")
	if err := os.Mkdir(f.packs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.packs, lockName)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.install(InstallOptions{Source: source}); err == nil {
		t.Error("an install took a symbolic link for its lock")
	}
	if _, err := os.Lstat(outside); !os.IsNotExist(err) {
		t.Errorf("the lock created %s: %v", outside, err)
	}
}
