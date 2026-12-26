package repository_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// lostCommits is a connection whose commits are done, and whose caller stops before
// it hears of that.
type lostCommits struct {
	gorm.ConnPool
	stop func()
}

func (pool lostCommits) BeginTx(ctx context.Context, options *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := pool.ConnPool.(gorm.TxBeginner).BeginTx(ctx, options)
	return &lostCommit{ConnPool: tx, tx: tx, stop: pool.stop}, err
}

type lostCommit struct {
	gorm.ConnPool
	tx   gorm.TxCommitter
	stop func()
}

func (tx *lostCommit) Rollback() error { return tx.tx.Rollback() }

func (tx *lostCommit) Commit() error {
	if err := tx.tx.Commit(); err != nil {
		return err
	}
	tx.stop()
	return context.Canceled
}

// A server that stops while it claims a run cannot tell whether it has it. It gives
// it back, so that the next one need not wait for the lease to run out.
func TestAClaimThatEndsWithTheServerIsGivenBack(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		tenant := repository.TenantScope{ID: "drv-undecided"}
		saved, err := repository.NewWorkflowStore(db.DB).SaveDraft(t.Context(), tenant, workflow.Document{
			SchemaVersion: workflow.CurrentSchemaVersion, ID: "drv_wf_undecided", Name: "Undecided",
			Nodes:       []workflow.Node{{ID: "manual", Name: "Manual Trigger", Type: "kilasflow.manual", TypeVersion: workflow.V(1)}},
			Connections: []workflow.Connection{}, Settings: map[string]any{},
		})
		if err != nil {
			t.Fatal(err)
		}
		store := repository.NewExecutionStore(db.DB)
		queued, err := store.QueueManualLatest(t.Context(), tenant, saved.ID, driverCatalog(), "", nil)
		if err != nil {
			t.Fatal(err)
		}

		serving, stop := context.WithCancel(t.Context())
		defer stop()
		undecided := db.DB.Session(&gorm.Session{NewDB: true, Context: serving})
		undecided.Statement.ConnPool = lostCommits{ConnPool: db.DB.Statement.ConnPool, stop: stop}
		if _, _, found, err := repository.NewExecutionStore(undecided).ClaimNext(serving, "stopping", time.Now().Add(time.Minute)); err == nil || found {
			t.Fatalf("ClaimNext() = %v, %v, want the server stopped", found, err)
		}
		next, _, found, err := store.ClaimNext(t.Context(), "next", time.Now().Add(time.Minute))
		if err != nil || !found || next.ID != queued.ID || next.Recovered {
			t.Errorf("the next claim is %q, %v, %v, recovered %v; want the run, as if it had never been claimed", next.ID, found, err, next.Recovered)
		}
	})
}
