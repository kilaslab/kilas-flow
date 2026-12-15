package nodepack_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/nodepack"
	"github.com/kilaslab/kilas-flow/internal/wasmpack"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The SDK's fetch example ships its manifest as a template: the .wasm is built,
// not committed, so module.sha256 holds this placeholder until it is sealed.
// The "Build a WASM module pack" guide walks the same steps as these tests.
const (
	fetchExampleDir         = "../../pkg/sdk/example/fetch"
	fetchExamplePlaceholder = "0000000000000000000000000000000000000000000000000000000000000000"
)

// The template is a valid module pack manifest as it stands: the tool accepts
// it, which is what an author runs first.
func TestTheFetchExampleManifestValidates(t *testing.T) {
	if issues := nodepack.ValidateFile(filepath.Join(fetchExampleDir, nodepack.ManifestName)); len(issues) != 0 {
		t.Fatalf("ValidateFile(example/fetch/pack.json) = %v, want no issues", issues)
	}
	manifest, err := os.ReadFile(filepath.Join(fetchExampleDir, nodepack.ManifestName))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(manifest), fetchExamplePlaceholder) {
		t.Errorf("example/fetch/pack.json no longer carries the placeholder digest the guide's seal step replaces")
	}
}

// Built and sealed the way the guide says, the template loads into the real
// pack runtime: the module compiles, its imports are audited against the
// manifest's capabilities, and the node registers. Unsealed, the same
// directory is refused on the digest — the template cannot be installed by
// accident.
func TestTheFetchExampleLoadsOnceBuiltAndSealed(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a wasip1 module")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no Go toolchain reachable; the example cannot be built here")
	}
	packs := t.TempDir()
	packDir := filepath.Join(packs, "fetch")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}

	// 1. Build, exactly as the guide's command does.
	build := exec.Command("go", "build", "-o", filepath.Join(packDir, "fetch.wasm"), ".")
	build.Dir = fetchExampleDir
	build.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building example/fetch failed: %v\n%s", err, output)
	}
	module, err := os.ReadFile(filepath.Join(packDir, "fetch.wasm"))
	if err != nil {
		t.Fatalf("ReadFile(fetch.wasm) error = %v", err)
	}
	template, err := os.ReadFile(filepath.Join(fetchExampleDir, nodepack.ManifestName))
	if err != nil {
		t.Fatalf("ReadFile(pack.json) error = %v", err)
	}

	load := func(manifest []byte) error {
		t.Helper()
		if err := os.WriteFile(filepath.Join(packDir, nodepack.ManifestName), manifest, 0o644); err != nil {
			t.Fatalf("WriteFile(pack.json) error = %v", err)
		}
		if err := nodepack.WriteChecksum(packDir); err != nil {
			t.Fatalf("WriteChecksum() error = %v", err)
		}
		if issues := nodepack.ValidateDir(packs, "fetch"); len(issues) != 0 {
			t.Fatalf("ValidateDir() = %v, want no issues", issues)
		}
		modules := wasmpack.NewRegistry(nil)
		definitions := node.NewRegistry()
		executors := engine.NewRegistry()
		if err := executors.Register(wasmpack.ExecutorID, wasmpack.NewExecutor(modules, definitions, wasmpack.HostDeps{})); err != nil {
			t.Fatalf("Register() error = %v", err)
		}
		err := nodepack.LoadDir(nodepack.DirDeps{Definitions: definitions, Executors: executors, Modules: modules}, packs)
		if err == nil {
			if _, found := definitions.Get("example.fetch", workflow.V(1)); !found {
				t.Error("the sealed example loaded but registered no example.fetch node")
			}
		}
		return err
	}

	// 2. The template as committed: refused on the digest.
	if err := load(template); err == nil || !strings.Contains(err.Error(), "does not match the sha256") {
		t.Errorf("LoadDir(unsealed template) error = %v, want the digest refusal", err)
	}

	// 3. Sealed: the placeholder replaced by the module's digest, then the
	// sidecar regenerated. Loads.
	sum := sha256.Sum256(module)
	sealed := strings.Replace(string(template), fetchExamplePlaceholder, hex.EncodeToString(sum[:]), 1)
	if err := load([]byte(sealed)); err != nil {
		t.Fatalf("LoadDir(sealed example) error = %v", err)
	}
}
