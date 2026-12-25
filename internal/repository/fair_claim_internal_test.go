package repository

import (
	"cmp"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// A claim on SQLite reads as little of a long queue as one on PostgreSQL does, whose plan
// TestThePostgresClaimStatementsReadIndexesNotTheTable checks, and picks the tenant that
// fairClaimTenant promises.
func TestTheFairTenantOnSQLiteIsFoundWithoutReadingTheQueue(t *testing.T) {
	for _, prefix := range []string{"", "kf_"} {
		t.Run("tables called "+prefix+"executions", func(t *testing.T) { theFairTenantOnSQLite(t, prefix) })
	}
}

func theFairTenantOnSQLite(t *testing.T, prefix string) {
	quiet := slog.New(slog.DiscardHandler)
	settings := config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "fair.db"), TablePrefix: prefix}
	open := func() *database.DB {
		db, err := database.Open(t.Context(), settings, quiet)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := database.Migrate(db, quiet); err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()

	for _, excluded := range [][]string{nil, {"t1"}} {
		var plan []struct{ Detail string }
		statement := db.ToSQL(func(tx *gorm.DB) *gorm.DB { return fairClaimTenantQuery(tx, excluded, true).Scan(&[]string{}) })
		if err := db.Raw("EXPLAIN QUERY PLAN " + statement).Scan(&plan).Error; err != nil {
			t.Fatal(err)
		}
		queued := 0
		for _, step := range plan {
			switch {
			case strings.HasPrefix(step.Detail, "SEARCH") && strings.Contains(step.Detail, "idx_executions_queued_tenant"):
				queued++
			case strings.Contains(step.Detail, "SCAN "+prefix+"executions"), strings.Contains(step.Detail, "SCAN peer"), strings.Contains(step.Detail, "SCAN oldest"):
				t.Errorf("the whole index or table is read: %s", step.Detail)
			}
		}
		if queued != 3 {
			t.Errorf("%d of 3 looks at the queue use its index: %v", queued, plan)
		}
	}

	for _, statement := range []string{
		`INSERT INTO ` + prefix + `workflows (id, tenant_id, name, active, latest_revision, active_version_id, created_at, updated_at) VALUES (?1 || '-w', ?1, 'Fair', false, 1, '', ?2, ?2)`,
		`INSERT INTO ` + prefix + `workflow_versions (id, tenant_id, workflow_id, revision, schema_version, definition, created_at) VALUES (?1 || '-v', ?1, ?1 || '-w', 1, 1, '{"schemaVersion":1,"name":"Fair","nodes":[],"connections":[],"settings":{}}', ?2)`,
	} {
		for index := range 5 {
			if err := db.Exec(statement, fmt.Sprint("t", index), time.Now().UTC()).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	if _, _, claimed, err := NewExecutionStore(db.DB).ClaimNext(t.Context(), "worker", time.Now().Add(time.Minute)); err != nil || claimed {
		t.Errorf("ClaimNext() = %v, %v from an empty queue", claimed, err)
	}

	type run struct {
		id, tenant, status, parent string
		started                    time.Time
	}
	random := rand.New(rand.NewPCG(1, 2))
	began := time.Now().UTC().Truncate(time.Second)
	for round := range 60 {
		if round == 30 { // The server starts again.
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db = open()
		}
		if round == 50 {
			if err := db.Exec("DROP INDEX " + prefix + "idx_executions_queued_tenant").Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Exec("DELETE FROM " + prefix + "executions").Error; err != nil {
			t.Fatal(err)
		}
		runs := make([]run, min(round, random.IntN(30)))
		for index := range runs {
			runs[index] = run{
				id: fmt.Sprint("run", index), tenant: fmt.Sprint("t", random.IntN(5)),
				status:  []string{"queued", "queued", "running", "cancelling", "waiting", "succeeded"}[random.IntN(6)],
				parent:  []string{"", "", "", "another"}[random.IntN(4)],
				started: began.Add(time.Duration(random.IntN(10)) * time.Second),
			}
			if err := db.Exec(`INSERT INTO `+prefix+`executions (id, tenant_id, workflow_id, workflow_version_id, status, trigger, trigger_node_id, parent_execution_id, input, output, error, started_at, lease_owner)
				VALUES (?, ?, ?, ?, ?, 'manual', 'manual', ?, '{}', '{}', '{}', ?, '')`, runs[index].id, runs[index].tenant, runs[index].tenant+"-w", runs[index].tenant+"-v", runs[index].status, runs[index].parent, runs[index].started).Error; err != nil {
				t.Fatal(err)
			}
		}
		var excluded []string
		if round%3 == 0 {
			excluded = []string{"t1", "t3"}
		}
		busy, oldest := map[string]int{}, map[string]time.Time{}
		for _, run := range runs {
			switch run.status {
			case "running", "cancelling":
				if run.parent == "" {
					busy[run.tenant]++
				}
			case "queued":
				if first, found := oldest[run.tenant]; !slices.Contains(excluded, run.tenant) && (!found || run.started.Before(first)) {
					oldest[run.tenant] = run.started
				}
			}
		}
		want := ""
		for tenant := range oldest {
			if want == "" || cmp.Or(cmp.Compare(busy[tenant], busy[want]), oldest[tenant].Compare(oldest[want]), cmp.Compare(tenant, want)) < 0 {
				want = tenant
			}
		}
		if got, ok, err := fairClaimTenant(db.DB, excluded); err != nil || ok != (want != "") || got != want {
			t.Fatalf("fairClaimTenant = (%q, %v, %v), want %q of %+v without %v", got, ok, err, want, runs, excluded)
		} // And that is what a worker gets.
		if excluded == nil && want != "" {
			claimed, _, found, err := NewExecutionStore(db.DB).ClaimNext(t.Context(), "worker", time.Now().Add(time.Minute))
			if err != nil || !found || claimed.TenantID != want {
				t.Fatalf("ClaimNext() = %v of %q, %v, want one of %q", found, claimed.TenantID, err, want)
			}
		}

	}
}
