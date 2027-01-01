package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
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
	t.Run("sqlite", func(t *testing.T) { appendsInOneStatement(t, openAppendSQLite(t)) })
	t.Run("postgres", func(t *testing.T) { appendsInOneStatement(t, openClaimPostgres(t).DB) })
}

func openAppendSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatal(err)
	}
	return db.DB
}

// On SQLite the rows go in parts, and are still stored all or not at all.
func TestNodeRunsInPartsAreStoredWholeOrNotAtAll(t *testing.T) {
	db := openAppendSQLite(t)
	const tenant, id, count = "append-tenant", "append-execution", 3*sqliteInsertRows + 1
	seedAppend(t, db, tenant, id)
	rows := make([]executionNodeRunModel, count)
	for index := range rows {
		rows[index] = executionNodeRunModel{
			ID: fmt.Sprintf("append-%d", index), TenantID: tenant, ExecutionID: id, NodeID: "n", RunIndex: index, Attempt: 1, Sequence: index + 1,
			Status: "succeeded", Input: []byte("null"), Output: []byte("null"), Error: []byte("null"), StartedAt: time.Now().UTC(),
		}
	}
	stored := func() (found int64) {
		if err := db.Model(&executionNodeRunModel{}).Where("tenant_id = ?", tenant).Count(&found).Error; err != nil {
			t.Fatal(err)
		}
		return found
	}
	if held, err := storeNodeRuns(db, tenant, id, "someone-else", rows); err != nil || held || stored() != 0 {
		t.Errorf("under a lost lease = %v, %v with %d rows stored, want nothing written", held, err, stored())
	}
	taken := slices.Clone(rows)
	taken[count-1].RunIndex = 0
	if held, err := storeNodeRuns(db, tenant, id, "worker", taken); !errors.Is(err, gorm.ErrDuplicatedKey) || held || stored() != 0 {
		t.Errorf("with a taken key in the last part = %v, %v with %d rows stored, want ErrDuplicatedKey and none", held, err, stored())
	}
	if held, err := storeNodeRuns(db, tenant, id, "worker", rows); err != nil || !held || stored() != count {
		t.Errorf("storing = %v, %v with %d rows, want all %d", held, err, stored(), count)
	}
}

// SQLite's driver takes the square of a statement's parameters to bind them.
func TestSQLiteGetsShortStatements(t *testing.T) {
	db := openAppendSQLite(t)
	const tenant = "append-tenant"
	seedAppend(t, db, tenant, "append-execution")
	most := 0
	if err := db.Callback().Create().After("gorm:create").Register("test:parameters", func(tx *gorm.DB) { most = max(most, len(tx.Statement.Vars)) }); err != nil {
		t.Fatal(err)
	}
	var parent executionModel
	if err := db.Where("tenant_id = ?", tenant).First(&parent).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	runs := make([]FinishedRun, 200)
	for index := range runs {
		runs[index] = FinishedRun{Keep: true, Nodes: 3, Record: execution.Record{
			ID: fmt.Sprintf("finished-%d", index), TenantID: tenant, WorkflowID: parent.WorkflowID, WorkflowVersionID: parent.WorkflowVersionID,
			Status: execution.StatusSucceeded, Trigger: "webhook", StartedAt: now, FinishedAt: &now,
			Input: []byte("null"), Output: []byte("null"), Error: []byte("null"),
		}}
		for node := range 3 {
			runs[index].NodeRuns = append(runs[index].NodeRuns, execution.NodeRun{
				ID: fmt.Sprintf("finished-%d-%d", index, node), ExecutionID: runs[index].Record.ID, NodeID: fmt.Sprint(node), Attempt: 1, Sequence: node + 1,
				Status: execution.StatusSucceeded, StartedAt: now, FinishedAt: &now,
			})
		}
	}
	if err := (&GORMExecutionStore{db: db}).RecordFinished(t.Context(), runs); err != nil {
		t.Fatal(err)
	}
	var stored int64
	if err := db.Model(&executionNodeRunModel{}).Where("tenant_id = ?", tenant).Count(&stored).Error; err != nil || stored != 600 {
		t.Errorf("%d node runs stored, %v, want 600", stored, err)
	}
	if most == 0 || most > 500 {
		t.Errorf("a statement has %d parameters, want a few hundred at the most", most)
	}
}

// A large row's output follows its input. Whoever reads meanwhile sees neither,
// and a server that dies in between leaves neither.
func TestALargeNodeRunIsStoredWholeOrNotAtAll(t *testing.T) {
	db := openClaimPostgres(t).DB
	const tenant, id = "append-tenant", "append-execution"
	seedAppend(t, db, tenant, id)
	now := time.Now().UTC()
	row := func(sequence, input, output int) executionNodeRunModel {
		text := func(size int) []byte { return []byte(`"` + strings.Repeat("x", size) + `"`) }
		return executionNodeRunModel{
			ID: fmt.Sprintf("append-%d", sequence), TenantID: tenant, ExecutionID: id, NodeID: "n", RunIndex: sequence, Attempt: 1, Sequence: sequence,
			Status: "succeeded", Input: text(input), Output: text(output), Error: []byte("null"), StartedAt: now,
		}
	}
	rows := []executionNodeRunModel{row(1, 5, 6), row(2, 5<<20, 6<<20), row(3, 7, 8)}
	stored := func() (found []executionNodeRunModel) {
		if err := db.Where("tenant_id = ?", tenant).Order("sequence").Find(&found).Error; err != nil {
			t.Fatal(err)
		}
		return found
	}
	died := db.Session(&gorm.Session{NewDB: true})
	between := 0
	if err := db.Callback().Update().Before("gorm:update").Register("test:dies", func(tx *gorm.DB) {
		if between++; between == 1 {
			if len(stored()) != 0 {
				t.Error("a reader sees the row before its output is there")
			}
			_ = tx.AddError(errors.New("connection reset by peer"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Update().Remove("test:dies") })
	if held, err := storeNodeRuns(died, tenant, id, "worker", rows); err == nil || held || between != 1 {
		t.Fatalf("a write that died in between = %v, %v after %d updates", held, err, between)
	}
	if left := stored(); len(left) != 0 {
		t.Fatalf("%d rows are left of a write that died", len(left))
	}
	if held, err := storeNodeRuns(db, tenant, id, "someone-else", rows); err != nil || held || between != 1 {
		t.Fatalf("under a lost lease = %v, %v after %d updates, want nothing written", held, err, between)
	}
	if held, err := storeNodeRuns(db, tenant, id, "worker", rows); err != nil || !held {
		t.Fatalf("storing = %v, %v", held, err)
	}
	for index, found := range stored() {
		if !bytes.Equal(found.Input, rows[index].Input) || !bytes.Equal(found.Output, rows[index].Output) {
			t.Errorf("row %d came back with %d and %d bytes", index, len(found.Input), len(found.Output))
		}
	}
}

func appendsInOneStatement(t *testing.T, db *gorm.DB) {
	t.Helper()
	const tenant, id = "append-tenant", "append-execution"
	seedAppend(t, db, tenant, id)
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

// seedAppend is a running execution that "worker" holds.
func seedAppend(t *testing.T, db *gorm.DB, tenant, id string) {
	t.Helper()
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
}
