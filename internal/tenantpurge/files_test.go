package tenantpurge_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kilaslab/kilas-flow/nodes"
)

// A deleted tenant's folder under files.root goes with it: a tenant created
// later with the same id must not find the files the deleted one wrote.
func TestPurgeRemovesTheTenantsFolderUnderFilesRoot(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{filepath.Join("acme", "data", "report.csv"), filepath.Join("globex", "data", "report.csv")} {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("numbers"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	calls := &recorder{}
	wiring := fakes(calls, stubRows{})
	wiring.files = recordedFiles{nodes.NewReadWriteFileExecutor(root, 1<<20), calls}
	if _, err := wiring.service(t).Purge(context.Background(), "acme"); err != nil {
		t.Fatalf("Purge() error = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "acme")); !os.IsNotExist(err) {
		t.Fatalf("acme's folder under files.root survived the deletion: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "globex", "data", "report.csv")); err != nil {
		t.Fatalf("another tenant's file went with it: %v", err)
	}
	// A retry, and a server without files.root, converge.
	if _, err := wiring.service(t).Purge(context.Background(), "acme"); err != nil {
		t.Fatalf("retried Purge() error = %v", err)
	}
	wiring.files = nil
	if _, err := wiring.service(t).Purge(context.Background(), "acme"); err != nil {
		t.Fatalf("Purge() without files.root error = %v", err)
	}
}

type agentPurger struct {
	purged []string
	fail   error
}

func (a *agentPurger) PurgeTenant(_ context.Context, tenantID string) error {
	a.purged = append(a.purged, tenantID)
	return a.fail
}

// What a tenant's coding agents worked in goes with it, and a runner that cannot
// be reached stops the purge where a retry takes it up again.
func TestPurgeRemovesTheFoldersOfTheTenantsAgents(t *testing.T) {
	agents := &agentPurger{fail: errors.New("the runner is away")}
	wiring := fakes(&recorder{}, stubRows{})
	wiring.agents = agents
	if _, err := wiring.service(t).Purge(context.Background(), "acme"); !errors.Is(err, agents.fail) {
		t.Fatalf("Purge() error = %v, want the runner's", err)
	}
	agents.fail = nil
	if _, err := wiring.service(t).Purge(context.Background(), "acme"); err != nil {
		t.Fatalf("retried Purge() error = %v", err)
	}
	if len(agents.purged) != 2 || agents.purged[1] != "acme" {
		t.Errorf("purged = %q", agents.purged)
	}
}
