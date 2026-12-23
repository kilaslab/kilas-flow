package signin

import (
	"os"
	"path/filepath"
	"testing"
)

// SetRoutes gives this computer another list of routes for one test.
func SetRoutes(t *testing.T, contents string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "route")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	previous := routes
	t.Cleanup(func() { routes = previous })
	routes = path
}
