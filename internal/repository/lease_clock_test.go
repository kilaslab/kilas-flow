package repository

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func TestLeasesAreJudgedByTheOldClockForOneLeaseAfterAJump(t *testing.T) {
	t.Parallel()

	const lease = 4 * time.Minute
	noon := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	type reading struct {
		name    string
		wall    time.Duration // since noon
		elapsed time.Duration
		behind  time.Duration // how far the verdict is behind the wall clock
	}
	for name, readings := range map[string][]reading{
		"a clock that keeps time": {
			{"start", 0, 0, 0}, {"later", time.Second, time.Second, 0}, {"after hours of no claim", 5 * time.Hour, 5 * time.Hour, 0},
		},
		"a machine that slept an hour": {
			{"start", 0, 0, 0},
			{"on waking", time.Hour + time.Second, time.Second, time.Hour},
			{"while live workers renew", time.Hour + 3*time.Minute, 3 * time.Minute, time.Hour},
			{"one lease later", time.Hour + 4*time.Minute + time.Second, 4*time.Minute + time.Second, 0},
		},
		"two jumps in a row": {
			{"start", 0, 0, 0},
			{"first", 10*time.Minute + time.Second, time.Second, 10 * time.Minute},
			{"second", 30*time.Minute + time.Minute, time.Minute, 30 * time.Minute},
			{"one lease after the second", 30*time.Minute + 5*time.Minute, 5 * time.Minute, 0},
		},
		"a second jump after the first was over": {
			{"start", 0, 0, 0},
			{"first", 10*time.Minute + time.Second, time.Second, 10 * time.Minute},
			{"second, hours later", 5*time.Hour + 30*time.Minute, 5 * time.Hour, 20 * time.Minute},
		},
		"readings that arrive out of order": {
			{"start", 0, 0, 0},
			{"on waking", time.Hour + 2*time.Second, 2 * time.Second, time.Hour},
			{"read before the machine slept", time.Second, time.Second, time.Hour},
			{"the next one", time.Hour + 3*time.Second, 3 * time.Second, time.Hour},
		},
		"a correction too small to end a renewed lease": {
			{"start", 0, 0, 0}, {"corrected", 31 * time.Second, time.Second, 0},
		},
		"a clock stepped back": {
			{"start", 0, 0, 0}, {"stepped", -10 * time.Minute, time.Second, 0}, {"later", -9 * time.Minute, time.Minute + time.Second, 0},
		},
	} {
		var clock leaseClock
		for _, at := range readings {
			wall := noon.Add(at.wall)
			if got := wall.Sub(clock.expiry(wall, at.elapsed, lease)); got != at.behind {
				t.Errorf("%s, %s: leases are judged %s behind the clock, want %s", name, at.name, got, at.behind)
			}
		}
	}
}

// The clock steps an hour ahead while one worker holds a run. Another worker
// of the same process claims next, and must not take the run over.
func TestAClaimDoesNotTakeARunFromALivingWorkerWhenTheClockJumps(t *testing.T) {
	t.Parallel()

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "leases.db")}, quiet)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	ctx, tenant := context.Background(), TenantScope{ID: "acme"}
	saved, err := NewWorkflowStore(db.DB).SaveDraft(ctx, tenant, leaseDocument())
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	store := NewExecutionStore(db.DB)
	if _, err := store.Create(ctx, tenant, execution.Record{
		WorkflowID: saved.ID, WorkflowVersionID: saved.LatestVersion.ID, Status: execution.StatusQueued, Trigger: execution.TriggerManual,
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	held, _, claimed, err := store.ClaimNext(ctx, "worker-1", time.Now().Add(time.Minute))
	if err != nil || !claimed {
		t.Fatalf("ClaimNext() = %v, %v", claimed, err)
	}

	// An hour passes on the wall clock and none on the monotonic one: move
	// the lease and the last reading back instead of the clock ahead.
	past := time.Now().UTC().Add(-time.Hour + time.Minute)
	if err := db.Exec("UPDATE executions SET lease_expires_at = ? WHERE id = ?", past, held.ID).Error; err != nil {
		t.Fatalf("move the lease: %v", err)
	}
	store.leases.wall = store.leases.wall.Add(-time.Hour)
	if record, _, claimed, err := store.ClaimNext(ctx, "worker-2", time.Now().Add(time.Minute)); err != nil || claimed {
		t.Fatalf("after the jump a second worker claimed %s (%v)", record.ID, err)
	}

	// The worker died after all: nothing renewed the lease, and one lease
	// after the jump the run is taken over.
	store.leases.elapsed -= time.Minute
	store.leases.wall = store.leases.wall.Add(-time.Minute)
	store.leases.until -= time.Minute
	record, _, claimed, err := store.ClaimNext(ctx, "worker-2", time.Now().Add(time.Minute))
	if err != nil || !claimed || record.ID != held.ID {
		t.Fatalf("one lease later the run of a dead worker was not taken over: %v, %v", claimed, err)
	}
}

func leaseDocument() workflow.Document {
	return workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion, Name: "Leases", Settings: map[string]any{}, Connections: []workflow.Connection{},
		Nodes: []workflow.Node{{ID: "manual", Name: "Manual", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
	}
}
