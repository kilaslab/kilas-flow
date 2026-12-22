package repository

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
)

// The one statement does the work itself: CreateNodeRuns would hide a broken
// one behind its fallback.
func TestAppendNodeRunsInOneStatement(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
		db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}, quiet)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := database.Migrate(db, quiet); err != nil {
			t.Fatal(err)
		}
		appendsInOneStatement(t, db.DB)
	})
	t.Run("postgres", func(t *testing.T) { appendsInOneStatement(t, openClaimPostgres(t).DB) })
}

func appendsInOneStatement(t *testing.T, db *gorm.DB) {
	t.Helper()
	const tenant, id = "append-tenant", "append-execution"
	clear := func() {
		for _, table := range []string{"execution_node_runs", "executions", "workflow_versions", "workflows"} {
			db.Exec("DELETE FROM "+table+" WHERE tenant_id = ?", tenant)
		}
	}
	clear()
	t.Cleanup(clear)
	now, empty := time.Now().UTC(), []byte("{}")
	seed := func(statement string, arguments ...any) {
		if err := db.Exec(statement, arguments...).Error; err != nil {
			t.Fatal(err)
		}
	}
	seed(`INSERT INTO workflows (id, tenant_id, name, active, latest_revision, active_version_id, created_at, updated_at)
		VALUES (?, ?, 'Append', false, 1, '', ?, ?)`, "append-wf", tenant, now, now)
	seed(`INSERT INTO workflow_versions (id, tenant_id, workflow_id, revision, schema_version, definition, created_at)
		VALUES (?, ?, ?, 1, 1, ?, ?)`, "append-ver", tenant, "append-wf", empty, now)
	seed(`INSERT INTO executions (id, tenant_id, workflow_id, workflow_version_id, status, trigger, trigger_node_id,
		parent_execution_id, input, output, error, started_at, lease_owner)
		VALUES (?, ?, ?, ?, ?, 'manual', '', '', ?, ?, ?, ?, 'worker')`,
		id, tenant, "append-wf", "append-ver", string(execution.StatusRunning), empty, empty, empty, now)
	rows := make([]executionNodeRunModel, nodeRunInsertRows)
	for index := range rows {
		rows[index] = executionNodeRunModel{
			ID: fmt.Sprintf("append-%d", index), TenantID: tenant, ExecutionID: id, NodeID: "n", RunIndex: index, Attempt: 1, Sequence: index + 1,
			Status: "succeeded", Input: []byte("null"), Output: []byte("null"), Error: []byte("null"), StartedAt: now,
		}
	}
	if held, err := appendNodeRuns(db, tenant, id, "someone-else", rows); err != nil || held {
		t.Fatalf("append under a lost lease = %v, %v, want false and no error", held, err)
	}
	if held, err := appendNodeRuns(db, tenant, id, "worker", rows); err != nil || !held {
		t.Fatalf("append of %d rows = %v, %v", len(rows), held, err)
	}
	if _, err := appendNodeRuns(db, tenant, id, "worker", rows[:1]); !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("append of a stored row error = %v, want ErrDuplicatedKey", err)
	}
	var stored int64
	if err := db.Model(&executionNodeRunModel{}).Where("tenant_id = ?", tenant).Count(&stored).Error; err != nil || stored != nodeRunInsertRows {
		t.Fatalf("%d rows stored, %v, want %d", stored, err, nodeRunInsertRows)
	}
}
