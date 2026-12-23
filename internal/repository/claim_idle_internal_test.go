package repository

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// An instance with nothing to do asks its database one thing at a time: a claim
// that finds no work is one read, with no transaction and no lock. Every queued
// run sets off a few such claims besides the one that takes it, and the poll
// forty a second.
func TestAClaimWithNothingToTakeIsOneStatement(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "idle.db")}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	var statements atomic.Int64
	count := func(*gorm.DB) { statements.Add(1) }
	callbacks := db.DB.Callback()
	for name, err := range map[string]error{
		"query": callbacks.Query().Before("*").Register("test:count", count),
		"row":   callbacks.Row().Before("*").Register("test:count", count),
		"raw":   callbacks.Raw().Before("*").Register("test:count", count),
	} {
		if err != nil {
			t.Fatalf("register the %s counter: %v", name, err)
		}
	}
	store := NewExecutionStore(db.DB)
	claim := func(want bool) {
		t.Helper()
		if _, _, found, err := store.ClaimNext(context.Background(), "worker", time.Now().Add(time.Minute)); err != nil || found != want {
			t.Fatalf("ClaimNext() = (%v, %v), want %v", found, err, want)
		}
	}

	claim(false)
	if asked := statements.Load(); asked != 1 {
		t.Errorf("a claim with nothing to take ran %d statements, want 1", asked)
	}

	// A run whose worker holds it is nothing to take; one whose worker died is,
	// and so is a queued one.
	now := time.Now().UTC()
	run := func(id, status string, lease any) {
		t.Helper()
		if err := db.DB.Exec(`INSERT INTO executions (id, tenant_id, workflow_id, workflow_version_id, status, trigger,
			trigger_node_id, parent_execution_id, input, output, error, started_at, lease_owner, lease_expires_at)
			VALUES (?, 'idle', 'idle_wf', 'idle_ver', ?, 'manual', 'manual', '', X'7b7d', X'7b7d', X'7b7d', ?, '', ?)`,
			id, status, now, lease).Error; err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	for _, statement := range []string{
		`INSERT INTO workflows (id, tenant_id, name, active, latest_revision, active_version_id, created_at, updated_at)
		 VALUES ('idle_wf', 'idle', 'Idle', false, 1, '', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		`INSERT INTO workflow_versions (id, tenant_id, workflow_id, revision, schema_version, definition, created_at)
		 VALUES ('idle_ver', 'idle', 'idle_wf', 1, 1, X'7b7d', CURRENT_TIMESTAMP)`,
	} {
		if err := db.DB.Exec(statement).Error; err != nil {
			t.Fatalf("seed the workflow: %v", err)
		}
	}
	run("held", "running", now.Add(time.Minute))
	claim(false)
	run("dead", "running", now.Add(-time.Minute))
	run("queued", "queued", nil)
	claim(true)
	claim(true)
	claim(false)
}
