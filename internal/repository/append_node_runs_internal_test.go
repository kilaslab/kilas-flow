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
	clear := func() { db.Exec("DELETE FROM execution_node_runs WHERE tenant_id = ?", tenant) }
	clear()
	seedClaimRows(t, db, "append-", []claimRow{{id: id, tenant: tenant, status: string(execution.StatusRunning)}})
	t.Cleanup(clear)
	if err := db.Model(&executionModel{}).Where("id = ?", id).Update("lease_owner", "worker").Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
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
