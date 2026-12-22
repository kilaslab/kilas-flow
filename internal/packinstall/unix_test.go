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
