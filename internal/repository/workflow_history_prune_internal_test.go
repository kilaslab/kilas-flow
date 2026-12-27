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
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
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
