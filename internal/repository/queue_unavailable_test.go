package repository_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// lostAt is a connection that is lost at one point of every transaction. A commit is
// done all the same.
type lostAt struct {
	gorm.ConnPool
	at string
}

func (pool lostAt) BeginTx(ctx context.Context, options *sql.TxOptions) (gorm.ConnPool, error) {
	if pool.at == "begin" {
		return nil, io.ErrUnexpectedEOF
	}
	tx, err := pool.ConnPool.(gorm.TxBeginner).BeginTx(ctx, options)
	return &lostTx{ConnPool: tx, tx: tx, at: pool.at}, err
}

type lostTx struct {
	gorm.ConnPool
	tx gorm.TxCommitter
	at string
}

func (tx *lostTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if tx.at == "statement" {
		return nil, io.ErrUnexpectedEOF
	}
	return tx.ConnPool.QueryContext(ctx, query, args...)
}

func (tx *lostTx) Rollback() error { return tx.tx.Rollback() }

func (tx *lostTx) Commit() error {
	if tx.at == "before the commit" {
		_ = tx.tx.Rollback()
		return notSent{}
	}
	if err := tx.tx.Commit(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

// notSent is how the driver says that the connection was closed already.
type notSent struct{}

func (notSent) Error() string     { return "conn closed" }
func (notSent) SafeToRetry() bool { return true }

// Whoever queues a run is told that nothing was queued only where that is certain: not
// when the answer to the commit was lost.
func TestAConnectionLostWhileARunIsQueued(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		tenant := repository.TenantScope{ID: "drv-lost"}
		workflows := repository.NewWorkflowStore(db.DB)
		saved, err := workflows.SaveDraft(t.Context(), tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "drv_wf_lost", Name: "Lost",
			Nodes:       []workflow.Node{{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
			Connections: []workflow.Connection{}, Settings: map[string]any{},
		})
		if err != nil {
			t.Fatal(err)
		}
		active, err := workflows.Activate(t.Context(), tenant, saved.ID, driverCatalog())
		if err != nil {
			t.Fatal(err)
		}
		for at, want := range map[string]struct{ unavailable, queued bool }{
			"begin": {unavailable: true}, "statement": {unavailable: true}, "before the commit": {unavailable: true}, "commit": {queued: true},
		} {
			cut := db.DB.Session(&gorm.Session{NewDB: true, Context: t.Context()})
			cut.Statement.ConnPool = lostAt{ConnPool: db.DB.Statement.ConnPool, at: at}
			id := "exec_lost_" + strings.ReplaceAll(at, " ", "_")
			_, err := repository.NewExecutionStore(cut).QueueTriggeredAs(t.Context(), tenant, id, saved.ID, active.ActiveVersion.ID, execution.TriggerWebhook, "manual", nil)
			if err == nil || errors.Is(err, repository.ErrUnavailable) != want.unavailable {
				t.Errorf("lost at the %s: %v, want ErrUnavailable %v", at, err, want.unavailable)
			}
			if _, err := repository.NewExecutionStore(db.DB).Get(t.Context(), tenant, id); (err == nil) != want.queued {
				t.Errorf("lost at the %s: the run is there: %v, want %v", at, err, want.queued)
			}
		}
	})
}
