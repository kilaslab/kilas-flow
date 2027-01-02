package nodes

import (
	"context"
	"fmt"

	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// stagedDatastoreStore is the row store for a run on staging: each table the
// workflow names is the one that stands in for it, and a table without a
// stand-in is refused. Every node and tool that reads or writes a data table gets
// its store from here, so that none can reach production's.
//
// A table is still found by name in the workspace's whole list, which has names
// and columns and no rows: the name the workflow gives is production's.
func stagedDatastoreStore(store DatastoreStore, scope *workflow.StagingScope) DatastoreStore {
	if store == nil || scope == nil {
		return store
	}
	return &stagedDatastores{next: store, scope: scope}
}

type stagedDatastores struct {
	next  DatastoreStore
	scope *workflow.StagingScope
}

var (
	_ DatastoreStore       = (*stagedDatastores)(nil)
	_ DatastoreIncrementer = (*stagedDatastores)(nil)
)

func (staged *stagedDatastores) ListDatastores(ctx context.Context, tenantID string) ([]datastore.Datastore, error) {
	return staged.next.ListDatastores(ctx, tenantID)
}

func (staged *stagedDatastores) GetDatastore(ctx context.Context, tenantID, id string) (*datastore.Datastore, error) {
	id, err := staged.scope.DataTable(id)
	if err != nil {
		return nil, err
	}
	return staged.next.GetDatastore(ctx, tenantID, id)
}

// Create is refused: the table would be the workspace's, and nothing would say
// that staging made it.
func (staged *stagedDatastores) Create(context.Context, string, string, []datastore.ColumnInput) (*datastore.Datastore, error) {
	return nil, &workflow.StagingRefusal{Kind: workflow.StagingShared, ID: "new data tables of the workspace"}
}

func (staged *stagedDatastores) RenameDatastore(ctx context.Context, tenantID, id, name string) error {
	id, err := staged.scope.DataTable(id)
	if err != nil {
		return err
	}
	return staged.next.RenameDatastore(ctx, tenantID, id, name)
}

func (staged *stagedDatastores) Drop(ctx context.Context, tenantID, id string) error {
	id, err := staged.scope.DataTable(id)
	if err != nil {
		return err
	}
	return staged.next.Drop(ctx, tenantID, id)
}

func (staged *stagedDatastores) Clear(ctx context.Context, tenantID, dsID string) (int64, error) {
	dsID, err := staged.scope.DataTable(dsID)
	if err != nil {
		return 0, err
	}
	return staged.next.Clear(ctx, tenantID, dsID)
}

func (staged *stagedDatastores) Insert(ctx context.Context, tenantID, dsID string, values map[string]any) (datastore.Row, error) {
	dsID, err := staged.scope.DataTable(dsID)
	if err != nil {
		return datastore.Row{}, err
	}
	return staged.next.Insert(ctx, tenantID, dsID, values)
}

func (staged *stagedDatastores) Get(ctx context.Context, tenantID, dsID string, id int64) (datastore.Row, error) {
	dsID, err := staged.scope.DataTable(dsID)
	if err != nil {
		return datastore.Row{}, err
	}
	return staged.next.Get(ctx, tenantID, dsID, id)
}

func (staged *stagedDatastores) List(ctx context.Context, tenantID, dsID string, q datastore.RowQuery) (datastore.RowPage, error) {
	dsID, err := staged.scope.DataTable(dsID)
	if err != nil {
		return datastore.RowPage{}, err
	}
	return staged.next.List(ctx, tenantID, dsID, q)
}

func (staged *stagedDatastores) Update(ctx context.Context, tenantID, dsID string, filter *datastore.Filter, values map[string]any, dryRun bool) (*datastore.UpdateResult, error) {
	dsID, err := staged.scope.DataTable(dsID)
	if err != nil {
		return nil, err
	}
	return staged.next.Update(ctx, tenantID, dsID, filter, values, dryRun)
}

func (staged *stagedDatastores) Delete(ctx context.Context, tenantID, dsID string, filter *datastore.Filter, dryRun bool) (*datastore.DeleteResult, error) {
	dsID, err := staged.scope.DataTable(dsID)
	if err != nil {
		return nil, err
	}
	return staged.next.Delete(ctx, tenantID, dsID, filter, dryRun)
}

func (staged *stagedDatastores) Upsert(ctx context.Context, tenantID, dsID string, filter *datastore.Filter, values map[string]any, dryRun bool) (*datastore.UpsertResult, error) {
	dsID, err := staged.scope.DataTable(dsID)
	if err != nil {
		return nil, err
	}
	return staged.next.Upsert(ctx, tenantID, dsID, filter, values, dryRun)
}

func (staged *stagedDatastores) Increment(ctx context.Context, tenantID, dsID string, filter *datastore.Filter, column string, delta float64) (*datastore.UpdateResult, error) {
	dsID, err := staged.scope.DataTable(dsID)
	if err != nil {
		return nil, err
	}
	incrementer, able := staged.next.(DatastoreIncrementer)
	if !able {
		return nil, fmt.Errorf("this row store cannot increment")
	}
	return incrementer.Increment(ctx, tenantID, dsID, filter, column, delta)
}
