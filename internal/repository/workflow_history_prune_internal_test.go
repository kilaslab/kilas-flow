package repository

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// onHistoryDatabases runs a test on SQLite, on SQLite with a table prefix and, where the
// suite has one, on PostgreSQL.
func onHistoryDatabases(t *testing.T, test func(t *testing.T, db *database.DB)) {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	for name, settings := range map[string]config.Database{
		"sqlite":   {Driver: "sqlite"},
		"prefixed": {Driver: "sqlite", TablePrefix: "kf_"},
		"postgres": {Driver: "postgres", DSN: os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")},
	} {
		t.Run(name, func(t *testing.T) {
			if settings.Driver == "sqlite" {
				settings.DSN = filepath.Join(t.TempDir(), "history.db")
			} else if settings.DSN == "" {
				t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run against PostgreSQL")
			}
			db, err := database.Open(context.Background(), settings, quiet)
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			t.Cleanup(func() { _ = db.Close() })
			if err := database.Migrate(db, quiet); err != nil {
				t.Fatalf("Migrate() error = %v", err)
			}
			test(t, db)
		})
	}
}

// historySeed is a workflow's history as the database holds it. The slices name revisions.
type historySeed struct {
	tenant   TenantScope
	workflow string
	ages     []time.Duration
	active   int
	run      []int
	bound    []int
}

func (seed historySeed) id(revision int) string {
	return fmt.Sprintf("%s_v%d", seed.workflow, revision)
}

func (seed historySeed) save(t *testing.T, db *database.DB) {
	t.Helper()
	t.Cleanup(func() {
		for _, model := range []any{&webhookBindingModel{}, &executionModel{}, &workflowVersionModel{}} {
			if err := db.Where("tenant_id = ?", seed.tenant.ID).Delete(model).Error; err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
		if err := db.Unscoped().Where("tenant_id = ?", seed.tenant.ID).Delete(&workflowModel{}).Error; err != nil {
			t.Errorf("clean up: %v", err)
		}
	})
	now := time.Now().UTC()
	create := func(row any) {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	flow := workflowModel{ID: seed.workflow, TenantID: seed.tenant.ID, Name: "History", LatestRevision: len(seed.ages), CreatedAt: now, UpdatedAt: now}
	if seed.active > 0 {
		id := seed.id(seed.active)
		flow.ActiveVersionID = &id
	}
	create(&flow)
	for index, age := range seed.ages {
		create(&workflowVersionModel{
			ID: seed.id(index + 1), TenantID: seed.tenant.ID, WorkflowID: seed.workflow, Revision: index + 1,
			SchemaVersion: 1, Definition: []byte(`{}`), CreatedAt: now.Add(-age),
		})
	}
	for index, revision := range seed.run {
		create(&executionModel{
			ID: fmt.Sprintf("%s_run%d", seed.workflow, index), TenantID: seed.tenant.ID, WorkflowID: seed.workflow, WorkflowVersionID: seed.id(revision),
			Status: "succeeded", Trigger: "manual", Input: []byte(`{}`), Output: []byte(`{}`), Error: []byte(`{}`), StartedAt: now, FinishedAt: &now,
		})
	}
	for index, revision := range seed.bound {
		create(&webhookBindingModel{
			TenantID: seed.tenant.ID, WorkflowID: seed.workflow, WorkflowVersionID: seed.id(revision), NodeID: "hook", Method: "POST", Parameters: []byte(`{}`),
			Route: fmt.Sprintf("%s-%d", seed.workflow, index), Path: "hook", CreatedAt: now,
		})
	}
}

// kept are the revisions a policy leaves, by its description.
func (seed historySeed) kept(policy RetentionPolicy) []int {
	var kept []int
	for revision := 1; revision <= len(seed.ages); revision++ {
		newer := len(seed.ages) - revision
		covered := (policy.MaxVersions == 0 || newer < policy.MaxVersions) && (policy.MaxAge == 0 || seed.ages[revision-1] < policy.MaxAge)
		if covered || newer == 0 || revision == seed.active || slices.Contains(seed.run, revision) || slices.Contains(seed.bound, revision) {
			kept = append(kept, revision)
		}
	}
	return kept
}

func (seed historySeed) stored(t *testing.T, db *database.DB) []int {
	t.Helper()
	var revisions []int
	if err := db.Model(&workflowVersionModel{}).Where("tenant_id = ? AND workflow_id = ?", seed.tenant.ID, seed.workflow).
		Order("revision").Pluck("revision", &revisions).Error; err != nil {
		t.Fatalf("read the versions: %v", err)
	}
	return revisions
}

// Whatever is published, has run or is bound to a webhook, a prune leaves exactly what
// the policy covers and what something still points at, in the sweep and in a save.
func TestAPruneLeavesWhatThePolicyCoversAndWhatIsHeld(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		random := rand.New(rand.NewPCG(7, 9))
		removed := 0
		for round := range 40 {
			seed := historySeed{tenant: TenantScope{ID: fmt.Sprintf("prune-%d", round)}, workflow: fmt.Sprintf("wf_prune_%d", round), ages: make([]time.Duration, 1+random.IntN(70))}
			some := func() (revisions []int) {
				for range random.IntN(4) {
					revisions = append(revisions, 1+random.IntN(len(seed.ages)))
				}
				return revisions
			}
			for index := range seed.ages {
				seed.ages[index] = time.Duration(random.IntN(100))*time.Hour + 30*time.Minute
			}
			seed.active, seed.run, seed.bound = random.IntN(len(seed.ages)+1), some(), some()
			seed.save(t, db)
			policy := RetentionPolicy{MaxAge: time.Duration(random.IntN(3)) * 24 * time.Hour, MaxVersions: random.IntN(3) * 10}

			var pruned int
			var err error
			if round%2 == 0 {
				pruned, err = NewWorkflowStore(db.DB).WithRetention(policy).pruneVersions(context.Background(), seed.tenant, seed.workflow)
			} else {
				pruned, err = prunePolicy(db.DB, seed.tenant, seed.workflow, policy)
			}
			if err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
			kept := seed.kept(policy)
			if stored := seed.stored(t, db); !slices.Equal(stored, kept) || pruned != len(seed.ages)-len(kept) {
				t.Fatalf("round %d, %+v, %+v: %d pruned, left %v, want %v", round, policy, seed, pruned, stored, kept)
			}
			removed += pruned
		}
		if removed < 100 {
			t.Errorf("only %d versions were pruned in all, the rounds show too little", removed)
		}
	})
}

// A sweep finds the versions first and deletes them afterwards. What was published, run,
// bound or saved in between stays.
func TestAVersionTakenUpWhileASweepLooksStays(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		old := 72 * time.Hour
		seed := historySeed{tenant: TenantScope{ID: "prune-late"}, workflow: "wf_prune_late", ages: []time.Duration{old, old, old, old, old}, active: 2, run: []int{3}, bound: []int{4}}
		seed.save(t, db)
		all := []string{seed.id(1), seed.id(2), seed.id(3), seed.id(4), seed.id(5)}
		if pruned, err := deleteVersions(db.DB, seed.tenant, seed.workflow, all); err != nil || pruned != 1 {
			t.Fatalf("deleteVersions() = (%d, %v), want only the version that nothing holds", pruned, err)
		}
		if stored := seed.stored(t, db); !slices.Equal(stored, []int{2, 3, 4, 5}) {
			t.Errorf("left %v", stored)
		}
	})
}

// A publish pins its version in a transaction that nobody else sees yet. A sweep that
// comes to the same version just then has to wait for it: the row of the workflow would
// name a version that is gone.
func TestAVersionThatIsBeingPublishedStays(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		old := 72 * time.Hour
		seed := historySeed{tenant: TenantScope{ID: "prune-publish"}, workflow: "wf_prune_publish", ages: []time.Duration{old, old, old, 0}, active: 4}
		seed.save(t, db)
		if err := db.Model(&workflowVersionModel{}).Where("id = ?", seed.id(2)).Update("definition", []byte(`{
			"schemaVersion": 1, "id": "wf_prune_publish", "name": "History",
			"nodes": [{"id": "start", "name": "Start", "type": "test.start", "typeVersion": 1, "position": {"x": 0, "y": 0}}],
			"connections": [], "settings": {}}`)).Error; err != nil {
			t.Fatalf("write the document: %v", err)
		}
		policy := RetentionPolicy{MaxAge: time.Hour}
		var once sync.Once
		var sweepErr error
		swept := make(chan struct{})
		// It is asked for the webhooks once the version is pinned, before the commit.
		store := NewWorkflowStore(db.DB).WithRetention(policy).WithWebhooks(func(workflow.Document) []WebhookTrigger {
			once.Do(func() {
				go func() {
					defer close(swept)
					_, sweepErr = NewWorkflowStore(db.DB).WithRetention(policy).PruneAllVersions(context.Background())
				}()
				select {
				case <-swept:
				case <-time.After(time.Second):
				}
			})
			return nil
		})
		if _, err := store.PublishVersion(context.Background(), seed.tenant, seed.workflow, seed.id(2), startCatalog{}, ""); err != nil {
			t.Fatalf("PublishVersion() error = %v", err)
		}
		if <-swept; sweepErr != nil {
			t.Errorf("PruneAllVersions() error = %v", sweepErr)
		}
		if stored := seed.stored(t, db); !slices.Equal(stored, []int{2, 4}) {
			t.Errorf("left %v, want the published version and the latest", stored)
		}
	})
}

// Deleting a tenant takes its versions first and its workflows last. A sweep that waited for
// a version while it held the workflow made that a deadlock, and PostgreSQL ends one of the
// two.
func TestASweepIsNoDeadlockForATenantBeingDeleted(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		if db.Dialector.Name() == "sqlite" {
			t.Skip("SQLite has one writer")
		}
		seed := historySeed{tenant: TenantScope{ID: "prune-purge"}, workflow: "wf_prune_purge", ages: []time.Duration{72 * time.Hour, 72 * time.Hour}}
		seed.save(t, db)
		deleting := db.Begin()
		defer deleting.Rollback()
		if err := deleting.Where("tenant_id = ?", seed.tenant.ID).Delete(&workflowVersionModel{}).Error; err != nil {
			t.Fatalf("delete the versions: %v", err)
		}
		swept := make(chan error, 1)
		go func() {
			_, err := NewWorkflowStore(db.DB).WithRetention(RetentionPolicy{MaxAge: time.Hour}).pruneVersions(context.Background(), seed.tenant, seed.workflow)
			swept <- err
		}()
		time.Sleep(300 * time.Millisecond)
		if err := deleting.Unscoped().Where("tenant_id = ?", seed.tenant.ID).Delete(&workflowModel{}).Error; err != nil {
			t.Errorf("delete the workflows: %v", err)
		}
		if err := deleting.Commit().Error; err != nil {
			t.Errorf("commit: %v", err)
		}
		if err := <-swept; err != nil {
			t.Errorf("pruneVersions() error = %v", err)
		}
	})
}

// A run starts while a sweep deletes other versions of its workflow: it doesn't wait. Nor
// does the sweep wait for a run that is being stored, and it leaves that run's version.
func TestARunStartsBesideASweep(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		if db.Dialector.Name() == "sqlite" {
			t.Skip("SQLite has one writer")
		}
		old, now := 72*time.Hour, time.Now().UTC()
		seed := historySeed{tenant: TenantScope{ID: "prune-beside"}, workflow: "wf_prune_beside", ages: []time.Duration{old, old, old, old}, active: 3}
		seed.save(t, db)
		run := func(tx *gorm.DB, id string, revision int) error {
			return tx.Create(&executionModel{ID: "prune-beside-" + id, TenantID: seed.tenant.ID, WorkflowID: seed.workflow, WorkflowVersionID: seed.id(revision),
				Status: "queued", Trigger: "manual", Input: []byte(`{}`), Output: []byte(`{}`), Error: []byte(`{}`), StartedAt: now}).Error
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		storing := db.Begin()
		defer storing.Rollback()
		if err := run(storing, "stored", 1); err != nil {
			t.Fatalf("store a run: %v", err)
		}
		sweeping := db.WithContext(ctx).Begin()
		defer sweeping.Rollback()
		if pruned, err := deleteVersionsAlone(sweeping, seed.tenant, seed.workflow, []string{seed.id(1), seed.id(2)}); pruned != 1 || err != nil {
			t.Fatalf("deleteVersionsAlone() = (%d, %v), want the one version that no run is being stored for", pruned, err)
		}
		if err := run(db.WithContext(ctx), "started", 3); err != nil {
			t.Errorf("start a run while a sweep deletes: %v", err)
		}
		if err := sweeping.Commit().Error; err != nil {
			t.Fatal(err)
		}
		if err := storing.Commit().Error; err != nil {
			t.Fatal(err)
		}
		if stored := seed.stored(t, db); !slices.Equal(stored, []int{1, 3, 4}) {
			t.Errorf("left %v", stored)
		}
	})
}

// One statement takes 32,766 values on SQLite and 65,535 on PostgreSQL.
func TestAPruneOfMoreVersionsThanAStatementTakes(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		seed := historySeed{tenant: TenantScope{ID: "prune-many"}, workflow: "wf_prune_many", ages: []time.Duration{0}}
		seed.save(t, db)
		count, table := 33_000, db.NamingStrategy.TableName
		if db.Dialector.Name() == "postgres" {
			count = 66_000
		}
		for _, statement := range []string{
			"INSERT INTO " + table("workflow_versions") + " (id, tenant_id, workflow_id, revision, schema_version, definition, created_at) " +
				"WITH RECURSIVE number(revision) AS (SELECT 2 UNION ALL SELECT revision + 1 FROM number WHERE revision < " + fmt.Sprint(count) + ") " +
				"SELECT first.id || '_' || number.revision, first.tenant_id, first.workflow_id, number.revision, 1, first.definition, first.created_at " +
				"FROM number, " + table("workflow_versions") + " AS first WHERE first.workflow_id = 'wf_prune_many'",
			"UPDATE " + table("workflows") + " SET latest_revision = " + fmt.Sprint(count) + " WHERE id = 'wf_prune_many'",
		} {
			if err := db.Exec(statement).Error; err != nil {
				t.Fatalf("seed the versions: %v", err)
			}
		}
		if db.Dialector.Name() == "postgres" {
			// As autovacuum does: until then PostgreSQL takes the table for the small one it was.
			if err := db.Exec("ANALYZE " + table("workflow_versions")).Error; err != nil {
				t.Fatal(err)
			}
		}
		if pruned, err := prunePolicy(db.DB, seed.tenant, seed.workflow, RetentionPolicy{MaxVersions: 5}); err != nil || pruned != count-5 {
			t.Errorf("prunePolicy() = (%d, %v), want %d", pruned, err, count-5)
		}
	})
}

// startCatalog knows one node type, a trigger.
type startCatalog struct{}

func (startCatalog) Lookup(string, workflow.TypeVersion) (workflow.NodeDefinition, bool) {
	return workflow.NodeDefinition{Type: "test.start", Version: workflow.V(1), Outputs: []workflow.Port{{Name: "main", Kind: workflow.ConnectionMain}}}, true
}

// On SQLite one connection writes. A sweep that has nothing to delete doesn't ask for it,
// so it holds up no one, however long it reads.
func TestASweepWithNothingToDeleteLeavesTheWriterAlone(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		if db.Dialector.Name() != "sqlite" {
			t.Skip("SQLite's one writing connection")
		}
		seed := historySeed{tenant: TenantScope{ID: "prune-none"}, workflow: "wf_prune_none", ages: []time.Duration{72 * time.Hour, 72 * time.Hour, 0}, active: 1, run: []int{2, 2}}
		seed.save(t, db)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		writing := db.Begin()
		defer writing.Rollback()
		if err := writing.Exec("UPDATE " + db.NamingStrategy.TableName("workflows") + " SET name = 'held'").Error; err != nil {
			t.Fatalf("hold the writer: %v", err)
		}
		if pruned, err := NewWorkflowStore(db.DB).WithRetention(RetentionPolicy{MaxAge: time.Hour}).PruneAllVersions(ctx); pruned != 0 || err != nil {
			t.Errorf("PruneAllVersions() = (%d, %v) while someone else writes", pruned, err)
		}
	})
}

// A run that began in memory is stored after its version was replaced, which can be
// while a sweep goes by: the versions that were the active one within the last hour stay.
func TestAVersionThatWasActiveAMomentAgoStays(t *testing.T) {
	old := 48 * time.Hour
	for name, test := range map[string]struct {
		events string
		kept   []int
	}{
		"replaced":               {"1 published 47h, 3 published 1m", []int{1, 3, 5}},
		"replaced twice":         {"1 published 47h, 2 published 30m, 3 published 1m", []int{1, 2, 3, 5}},
		"replaced an hour ago":   {"1 published 47h, 2 published 46h, 3 published 61m", []int{3, 5}},
		"one before is over":     {"1 published 47h, 2 published 46h, 3 published 1m", []int{2, 3, 5}},
		"switched off":           {"1 published 47h, 2 published 46h, 2 unpublished 1m", []int{2, 3, 5}},
		"switched off long ago":  {"2 published 46h, 2 unpublished 2h, 3 published 1m", []int{3, 5}},
		"another was brought up": {"1 published 47h, 2 restored 2h, 3 published 1m", []int{1, 3, 5}},
	} {
		t.Run(name, func(t *testing.T) {
			onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
				seed := historySeed{tenant: TenantScope{ID: "was-active"}, workflow: "wf_was_active", active: 3, ages: []time.Duration{old, old, old, old, old}}
				seed.save(t, db)
				defer db.Where("tenant_id = ?", seed.tenant.ID).Delete(&workflowPublishEventModel{})
				for event := range strings.SplitSeq(test.events, ", ") {
					var revision int
					var action, ago string
					if _, err := fmt.Sscan(event, &revision, &action, &ago); err != nil {
						t.Fatal(err)
					}
					age, err := time.ParseDuration(ago)
					if err != nil {
						t.Fatal(err)
					}
					if err := db.Create(&workflowPublishEventModel{TenantID: seed.tenant.ID, WorkflowID: seed.workflow,
						VersionID: seed.id(revision), Action: action, CreatedAt: time.Now().UTC().Add(-age)}).Error; err != nil {
						t.Fatal(err)
					}
				}
				store := NewWorkflowStore(db.DB).WithRetention(RetentionPolicy{MaxAge: time.Hour})
				if _, err := store.PruneAllVersions(context.Background()); err != nil {
					t.Fatal(err)
				}
				if kept := seed.stored(t, db); !slices.Equal(kept, test.kept) {
					t.Errorf("kept %v, want %v", kept, test.kept)
				}
			})
		})
	}
}

// On staging a version is live from when it is made until the next one is.
func TestAVersionThatWasOnStagingAMomentAgoStays(t *testing.T) {
	onHistoryDatabases(t, func(t *testing.T, db *database.DB) {
		seed := historySeed{tenant: TenantScope{ID: "was-staged"}, workflow: workflow.StagingID("wf_was_staged"), active: 5,
			ages: []time.Duration{48 * time.Hour, 47 * time.Hour, 46 * time.Hour, 30 * time.Minute, time.Minute}}
		seed.save(t, db)
		store := NewWorkflowStore(db.DB).WithRetention(RetentionPolicy{MaxVersions: 1})
		if _, err := store.PruneAllVersions(context.Background()); err != nil {
			t.Fatal(err)
		}
		if kept := seed.stored(t, db); !slices.Equal(kept, []int{3, 4, 5}) {
			t.Errorf("kept %v, want the one there and those that were within the hour: 3, 4 and 5", kept)
		}
	})
}
