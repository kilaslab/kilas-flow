package repository_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

func openPrefixedSQLite(t *testing.T, prefix string) *database.DB {
	t.Helper()
	db, err := database.Open(context.Background(), config.Database{
		Driver:      "sqlite",
		DSN:         filepath.Join(t.TempDir(), "kilasflow.db"),
		TablePrefix: prefix,
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	return db
}

// Every query the repository layer issues resolves to the prefixed tables: a
// draft saved and read back through the store touches kflow_workflows and
// kflow_workflow_versions, never the bare names. A Tabler model or a hardcoded
// table reference would fail here with no such table.
func TestPrefixedStoreReadsAndWritesPrefixedTables(t *testing.T) {
	t.Parallel()

	db := openPrefixedSQLite(t, "kflow_")

	for _, table := range []string{"workflows", "workflow_versions", "executions"} {
		if db.Migrator().HasTable(table) {
			t.Errorf("unprefixed table %q exists after a prefixed migration", table)
		}
		if !db.Migrator().HasTable("kflow_" + table) {
			t.Errorf("prefixed table %q is missing after migration", "kflow_"+table)
		}
	}

	tenant := repository.TenantScope{ID: "tenant-prefix"}
	store := repository.NewWorkflowStore(db.DB)
	stored, err := store.SaveDraft(context.Background(), tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_prefix_01",
		Name:          "Prefixed workflow",
		Nodes:         []workflow.Node{},
		Connections:   []workflow.Connection{},
		Settings:      map[string]any{},
	})
	if err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}

	got, err := store.Get(context.Background(), tenant, stored.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Name != "Prefixed workflow" {
		t.Errorf("Get() name = %q, want %q", got.Name, "Prefixed workflow")
	}

	page, err := store.ListSummaries(context.Background(), tenant, repository.WorkflowFilter{})
	if err != nil {
		t.Fatalf("ListSummaries() error = %v", err)
	}
	if len(page.Workflows) != 1 {
		t.Errorf("ListSummaries() returned %d workflows, want 1", len(page.Workflows))
	}
}

// Tags live in a table of their own, so a prefixed install must write, filter
// and read them through the prefixed name: a hardcoded workflow_tags would fail
// here with no such table.
func TestPrefixedStoreKeepsWorkflowTagsInThePrefixedTable(t *testing.T) {
	t.Parallel()

	db := openPrefixedSQLite(t, "kflow_")
	if db.Migrator().HasTable("workflow_tags") || !db.Migrator().HasTable("kflow_workflow_tags") {
		t.Fatalf("workflow_tags: unprefixed exists = %v, prefixed exists = %v", db.Migrator().HasTable("workflow_tags"), db.Migrator().HasTable("kflow_workflow_tags"))
	}

	tenant := repository.TenantScope{ID: "tenant-prefix-tags"}
	store := repository.NewWorkflowStore(db.DB)
	if _, err := store.SaveDraft(context.Background(), tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_prefix_tags",
		Name:          "Prefixed tags",
		Nodes:         []workflow.Node{},
		Connections:   []workflow.Connection{},
		Settings:      map[string]any{},
		Tags:          []string{"Prod"},
	}); err != nil {
		t.Fatalf("SaveDraft() error = %v", err)
	}
	page, err := store.ListSummaries(context.Background(), tenant, repository.WorkflowFilter{Tag: "prod"})
	if err != nil {
		t.Fatalf("ListSummaries() error = %v", err)
	}
	if len(page.Workflows) != 1 || len(page.Workflows[0].Tags) != 1 || page.Workflows[0].Tags[0] != "Prod" {
		t.Errorf("ListSummaries(tag) = %+v, want the one tagged workflow with its tag", page.Workflows)
	}
	if err := store.Delete(context.Background(), tenant, "wf_prefix_tags"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	var rows int64
	if err := db.Raw("SELECT COUNT(*) FROM kflow_workflow_tags").Scan(&rows).Error; err != nil || rows != 0 {
		t.Errorf("kflow_workflow_tags rows after the delete = %d, %v; want 0", rows, err)
	}
}

// Host metadata lives in a table of its own too, and its filter is a subquery
// built from the model: a prefixed install must write, filter and delete it
// through the prefixed name.
func TestPrefixedStoreKeepsWorkflowMetadataInThePrefixedTable(t *testing.T) {
	t.Parallel()

	db := openPrefixedSQLite(t, "kflow_")
	if db.Migrator().HasTable("workflow_metadata") || !db.Migrator().HasTable("kflow_workflow_metadata") {
		t.Fatalf("workflow_metadata: unprefixed exists = %v, prefixed exists = %v", db.Migrator().HasTable("workflow_metadata"), db.Migrator().HasTable("kflow_workflow_metadata"))
	}

	ctx := context.Background()
	tenant := repository.TenantScope{ID: "tenant-prefix-metadata"}
	store := repository.NewWorkflowStore(db.DB)
	if _, err := store.SaveDraftWithMetadata(ctx, tenant, workflow.Document{
		SchemaVersion: workflow.CurrentSchemaVersion,
		ID:            "wf_prefix_metadata",
		Name:          "Prefixed metadata",
		Nodes:         []workflow.Node{},
		Connections:   []workflow.Connection{},
		Settings:      map[string]any{},
	}, map[string]string{"folder": "sales"}); err != nil {
		t.Fatalf("SaveDraftWithMetadata() error = %v", err)
	}
	page, err := store.ListSummaries(ctx, tenant, repository.WorkflowFilter{
		Metadata: []repository.MetadataMatch{{Key: "folder", Value: "sales"}},
	})
	if err != nil {
		t.Fatalf("ListSummaries() error = %v", err)
	}
	if len(page.Workflows) != 1 || page.Workflows[0].Metadata["folder"] != "sales" {
		t.Errorf("ListSummaries(metadata) = %+v, want the one labelled workflow with its metadata", page.Workflows)
	}
	if err := store.Delete(ctx, tenant, "wf_prefix_metadata"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	var rows int64
	if err := db.Raw("SELECT COUNT(*) FROM kflow_workflow_metadata").Scan(&rows).Error; err != nil || rows != 0 {
		t.Errorf("kflow_workflow_metadata rows after the delete = %d, %v; want 0", rows, err)
	}
}
