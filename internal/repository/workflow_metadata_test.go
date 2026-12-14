package repository_test

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// listedIDs is the set of workflow ids one filtered listing returns, sorted so
// a comparison does not depend on the list's updated_at order.
func listedIDs(t *testing.T, store *repository.GORMWorkflowStore, tenant repository.TenantScope, matches ...repository.MetadataMatch) []string {
	t.Helper()
	page, err := store.ListSummaries(context.Background(), tenant, repository.WorkflowFilter{Metadata: matches})
	if err != nil {
		t.Fatalf("ListSummaries(%+v) error = %v", matches, err)
	}
	ids := make([]string, 0, len(page.Workflows))
	for _, summary := range page.Workflows {
		ids = append(ids, summary.ID)
	}
	sort.Strings(ids)
	return ids
}

func countMetadataRows(t *testing.T, db *database.DB, tenantID string) int64 {
	t.Helper()
	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM workflow_metadata WHERE tenant_id = ?", tenantID).Scan(&count).Error; err != nil {
		t.Fatalf("count workflow_metadata error = %v", err)
	}
	return count
}

// Metadata set on create is read back with the workflow and survives what a
// revision does — a save, a restore — because it is not part of one.
func TestWorkflowMetadataIsNotPartOfARevision(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-metadata-revision"}
		store := repository.NewWorkflowStore(db.DB)

		created, err := store.SaveDraftWithMetadata(ctx, tenant, listDocument("drv_meta_rev", "Labelled"),
			map[string]string{"externalRef": "rule-42", "folder": "sales", "acme:takesOverReply": ""})
		if err != nil {
			t.Fatalf("SaveDraftWithMetadata() error = %v", err)
		}
		if created.Metadata["externalRef"] != "rule-42" || created.Metadata["folder"] != "sales" || len(created.Metadata) != 3 {
			t.Fatalf("created metadata = %v, want the three keys it was created with", created.Metadata)
		}
		if value, present := created.Metadata["acme:takesOverReply"]; !present || value != "" {
			t.Errorf("an empty value = %q (present %v), want it kept as a present, empty flag", value, present)
		}

		// An ordinary save leaves the metadata alone.
		edited := listDocument("drv_meta_rev", "Renamed")
		if _, err := store.SaveDraft(ctx, tenant, edited); err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		// A restore of revision 1 does not bring an older map back either.
		if _, err := store.SetMetadata(ctx, tenant, "drv_meta_rev", map[string]string{"folder": "support"}); err != nil {
			t.Fatalf("SetMetadata() error = %v", err)
		}
		first, err := store.GetVersion(ctx, tenant, "drv_meta_rev", 1)
		if err != nil {
			t.Fatalf("GetVersion(1) error = %v", err)
		}
		restored, err := store.RestoreVersion(ctx, tenant, "drv_meta_rev", first.ID, "")
		if err != nil {
			t.Fatalf("RestoreVersion() error = %v", err)
		}
		if len(restored.Metadata) != 1 || restored.Metadata["folder"] != "support" {
			t.Errorf("metadata after a save and a restore = %v, want only folder=support", restored.Metadata)
		}

		// A plain create carries none, and reads as nil rather than empty.
		plain, err := store.SaveDraft(ctx, tenant, listDocument("drv_meta_plain", "Plain"))
		if err != nil {
			t.Fatalf("SaveDraft(plain) error = %v", err)
		}
		if plain.Metadata != nil {
			t.Errorf("a workflow created without metadata reads %v, want nil", plain.Metadata)
		}
	})
}

// Setting metadata replaces the whole map, appends no revision and leaves
// updated_at alone, so filing workflows does not reorder the list.
func TestSetMetadataReplacesTheMapWithoutARevision(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-metadata-set"}
		store := repository.NewWorkflowStore(db.DB)

		created, err := store.SaveDraftWithMetadata(ctx, tenant, listDocument("drv_meta_set", "Set"),
			map[string]string{"folder": "sales", "externalRef": "rule-1"})
		if err != nil {
			t.Fatalf("SaveDraftWithMetadata() error = %v", err)
		}

		replaced, err := store.SetMetadata(ctx, tenant, created.ID, map[string]string{"folder": "support", "tier": "gold"})
		if err != nil {
			t.Fatalf("SetMetadata() error = %v", err)
		}
		if len(replaced.Metadata) != 2 || replaced.Metadata["folder"] != "support" || replaced.Metadata["tier"] != "gold" {
			t.Errorf("metadata after a replace = %v, want folder=support and tier=gold only", replaced.Metadata)
		}
		if replaced.LatestVersion.Revision != created.LatestVersion.Revision {
			t.Errorf("revision after SetMetadata = %d, want %d: metadata appends none", replaced.LatestVersion.Revision, created.LatestVersion.Revision)
		}
		if !replaced.UpdatedAt.Equal(created.UpdatedAt) {
			t.Errorf("updatedAt moved from %v to %v on a metadata write", created.UpdatedAt, replaced.UpdatedAt)
		}

		cleared, err := store.SetMetadata(ctx, tenant, created.ID, map[string]string{})
		if err != nil {
			t.Fatalf("SetMetadata(empty) error = %v", err)
		}
		if cleared.Metadata != nil {
			t.Errorf("metadata after clearing = %v, want none", cleared.Metadata)
		}
		if rows := countMetadataRows(t, db, tenant.ID); rows != 0 {
			t.Errorf("workflow_metadata rows after clearing = %d, want 0", rows)
		}

		if _, err := store.SetMetadata(ctx, tenant, "drv_meta_missing", map[string]string{"folder": "x"}); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("SetMetadata(missing workflow) error = %v, want ErrNotFound", err)
		}
	})
}

// The store refuses a map outside the bounds itself, whoever called it, and
// writes nothing.
func TestTheStoreRefusesInvalidMetadata(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-metadata-invalid"}
		store := repository.NewWorkflowStore(db.DB)

		created, err := store.SaveDraftWithMetadata(ctx, tenant, listDocument("drv_meta_bad", "Bad"), map[string]string{"folder": "sales"})
		if err != nil {
			t.Fatalf("SaveDraftWithMetadata() error = %v", err)
		}
		var refused *workflow.MetadataError
		if _, err := store.SetMetadata(ctx, tenant, created.ID, map[string]string{"bad key": "x"}); !errors.As(err, &refused) {
			t.Fatalf("SetMetadata(bad key) error = %v, want a MetadataError", err)
		}
		if _, err := store.SaveDraftWithMetadata(ctx, tenant, listDocument("drv_meta_bad_2", "Bad 2"),
			map[string]string{"folder": strings.Repeat("x", workflow.MaxMetadataValueBytes+1)}); !errors.As(err, &refused) {
			t.Fatalf("SaveDraftWithMetadata(long value) error = %v, want a MetadataError", err)
		}
		if _, err := store.Get(ctx, tenant, "drv_meta_bad_2"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("a create refused for its metadata stored the workflow anyway: Get error = %v", err)
		}
		stored, err := store.Get(ctx, tenant, created.ID)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if len(stored.Metadata) != 1 || stored.Metadata["folder"] != "sales" {
			t.Errorf("metadata after a refused write = %v, want it unchanged", stored.Metadata)
		}
	})
}

// Every condition must hold (AND); key=value is exact, case included, and a
// bare key matches any value. The filter narrows before paging.
func TestTheWorkflowListFiltersByMetadataWithAndSemantics(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-metadata-filter"}
		store := repository.NewWorkflowStore(db.DB)
		for _, labelled := range []struct {
			id       string
			metadata map[string]string
		}{
			{"drv_meta_f1", map[string]string{"folder": "sales", "flag": "on"}},
			{"drv_meta_f2", map[string]string{"folder": "sales"}},
			{"drv_meta_f3", map[string]string{"folder": "Sales", "flag": "off"}},
			{"drv_meta_f4", map[string]string{"folder": "support", "flag": "on"}},
			{"drv_meta_f5", nil},
		} {
			if _, err := store.SaveDraftWithMetadata(ctx, tenant, listDocument(labelled.id, labelled.id), labelled.metadata); err != nil {
				t.Fatalf("SaveDraftWithMetadata(%s) error = %v", labelled.id, err)
			}
		}

		for _, test := range []struct {
			name    string
			matches []repository.MetadataMatch
			want    string
		}{
			{"one exact value", []repository.MetadataMatch{{Key: "folder", Value: "sales"}}, "drv_meta_f1,drv_meta_f2"},
			{"case is part of the value", []repository.MetadataMatch{{Key: "folder", Value: "Sales"}}, "drv_meta_f3"},
			{"case is part of the key", []repository.MetadataMatch{{Key: "Folder", Value: "sales"}}, ""},
			{"a bare key matches any value", []repository.MetadataMatch{{Key: "flag", AnyValue: true}}, "drv_meta_f1,drv_meta_f3,drv_meta_f4"},
			{"every condition must hold", []repository.MetadataMatch{{Key: "folder", Value: "sales"}, {Key: "flag", Value: "on"}}, "drv_meta_f1"},
			{"an exact value and a bare key", []repository.MetadataMatch{{Key: "folder", Value: "sales"}, {Key: "flag", AnyValue: true}}, "drv_meta_f1"},
			{"conditions that no one workflow meets", []repository.MetadataMatch{{Key: "folder", Value: "sales"}, {Key: "folder", Value: "support"}}, ""},
			{"no condition lists everything", nil, "drv_meta_f1,drv_meta_f2,drv_meta_f3,drv_meta_f4,drv_meta_f5"},
		} {
			if got := strings.Join(listedIDs(t, store, tenant, test.matches...), ","); got != test.want {
				t.Errorf("%s: listed %q, want %q", test.name, got, test.want)
			}
		}

		// Each row of a filtered page still shows its whole map.
		page, err := store.ListSummaries(ctx, tenant, repository.WorkflowFilter{
			Metadata: []repository.MetadataMatch{{Key: "flag", Value: "off"}},
		})
		if err != nil {
			t.Fatalf("ListSummaries() error = %v", err)
		}
		if len(page.Workflows) != 1 || page.Workflows[0].Metadata["folder"] != "Sales" {
			t.Errorf("filtered page = %+v, want drv_meta_f3 with all its metadata", page.Workflows)
		}

		// Paging walks the filtered set one row at a time without repeats.
		seen := map[string]bool{}
		cursor := ""
		for pages := 0; pages < 5; pages++ {
			page, err := store.ListSummaries(ctx, tenant, repository.WorkflowFilter{
				Limit: 1, Cursor: cursor, Metadata: []repository.MetadataMatch{{Key: "flag", AnyValue: true}},
			})
			if err != nil {
				t.Fatalf("ListSummaries(page %d) error = %v", pages, err)
			}
			for _, summary := range page.Workflows {
				if seen[summary.ID] {
					t.Errorf("%s listed twice while paging", summary.ID)
				}
				seen[summary.ID] = true
			}
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
		}
		if len(seen) != 3 {
			t.Errorf("paging the flag filter saw %d workflows, want 3", len(seen))
		}

		// A key the store could never hold is an error, not an empty page.
		if _, err := store.ListSummaries(ctx, tenant, repository.WorkflowFilter{
			Metadata: []repository.MetadataMatch{{Key: "bad key", Value: "x"}},
		}); err == nil {
			t.Error("ListSummaries(invalid key) error = nil, want a refusal")
		}
	})
}

// One tenant's metadata is invisible to another's list, and another tenant
// cannot write to a workflow it does not own.
func TestWorkflowMetadataIsTenantScoped(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		acme := repository.TenantScope{ID: "drv-metadata-acme"}
		globex := repository.TenantScope{ID: "drv-metadata-globex"}
		store := repository.NewWorkflowStore(db.DB)

		if _, err := store.SaveDraftWithMetadata(ctx, acme, listDocument("drv_meta_acme", "Acme"), map[string]string{"folder": "shared-name"}); err != nil {
			t.Fatalf("SaveDraftWithMetadata(acme) error = %v", err)
		}
		if _, err := store.SaveDraftWithMetadata(ctx, globex, listDocument("drv_meta_globex", "Globex"), map[string]string{"folder": "shared-name"}); err != nil {
			t.Fatalf("SaveDraftWithMetadata(globex) error = %v", err)
		}

		match := repository.MetadataMatch{Key: "folder", Value: "shared-name"}
		if got := strings.Join(listedIDs(t, store, acme, match), ","); got != "drv_meta_acme" {
			t.Errorf("acme's filtered list = %q, want only its own workflow", got)
		}
		if got := strings.Join(listedIDs(t, store, globex, match), ","); got != "drv_meta_globex" {
			t.Errorf("globex's filtered list = %q, want only its own workflow", got)
		}

		if _, err := store.SetMetadata(ctx, globex, "drv_meta_acme", map[string]string{"folder": "stolen"}); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("SetMetadata(another tenant's workflow) error = %v, want ErrNotFound", err)
		}
		stored, err := store.Get(ctx, acme, "drv_meta_acme")
		if err != nil {
			t.Fatalf("Get(acme) error = %v", err)
		}
		if stored.Metadata["folder"] != "shared-name" {
			t.Errorf("acme's metadata after globex's write = %v, want it unchanged", stored.Metadata)
		}
	})
}

// A deleted workflow's metadata goes with it, so the filter cannot list it
// and nothing is left for a tenant purge to find.
func TestDeletingAWorkflowRemovesItsMetadata(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-metadata-delete"}
		store := repository.NewWorkflowStore(db.DB)

		if _, err := store.SaveDraftWithMetadata(ctx, tenant, listDocument("drv_meta_del", "Doomed"), map[string]string{"folder": "sales", "externalRef": "r"}); err != nil {
			t.Fatalf("SaveDraftWithMetadata() error = %v", err)
		}
		if err := store.Delete(ctx, tenant, "drv_meta_del"); err != nil {
			t.Fatalf("Delete() error = %v", err)
		}
		if rows := countMetadataRows(t, db, tenant.ID); rows != 0 {
			t.Errorf("workflow_metadata rows after the delete = %d, want 0", rows)
		}
		if got := listedIDs(t, store, tenant, repository.MetadataMatch{Key: "folder", Value: "sales"}); len(got) != 0 {
			t.Errorf("filter after the delete listed %v", got)
		}
	})
}

// The fan-out's subscription listing carries each workflow's metadata, so
// POST /events can hand it back without a read per workflow.
func TestHostEventSubscriptionsCarryWorkflowMetadata(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-metadata-events"}
		catalog := hostEventCatalog()
		workflows := repository.NewWorkflowStore(db.DB).WithHostEvents(parameterHostEvents)

		labelled, err := workflows.SaveDraftWithMetadata(ctx, tenant, hostEventDocument("drv_meta_ev_1", "message.received"),
			map[string]string{"externalRef": "rule-7"})
		if err != nil {
			t.Fatalf("SaveDraftWithMetadata() error = %v", err)
		}
		plain, err := workflows.SaveDraft(ctx, tenant, hostEventDocument("drv_meta_ev_2", "message.received"))
		if err != nil {
			t.Fatalf("SaveDraft() error = %v", err)
		}
		for _, id := range []string{labelled.ID, plain.ID} {
			if _, err := workflows.Activate(ctx, tenant, id, catalog); err != nil {
				t.Fatalf("Activate(%s) error = %v", id, err)
			}
		}
		targets, err := workflows.HostEventSubscriptions(ctx, tenant, "message.received")
		if err != nil {
			t.Fatalf("HostEventSubscriptions() error = %v", err)
		}
		byWorkflow := map[string]map[string]string{}
		for _, target := range targets {
			byWorkflow[target.WorkflowID] = target.Metadata
		}
		if len(byWorkflow) != 2 {
			t.Fatalf("HostEventSubscriptions() = %+v, want both workflows", targets)
		}
		if byWorkflow[labelled.ID]["externalRef"] != "rule-7" {
			t.Errorf("the labelled workflow's subscription carries %v, want externalRef=rule-7", byWorkflow[labelled.ID])
		}
		if byWorkflow[plain.ID] != nil {
			t.Errorf("the plain workflow's subscription carries %v, want none", byWorkflow[plain.ID])
		}
	})
}
