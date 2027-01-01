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

	small := ClaimOf{NotOf: []string{"t1-l"}, QueuedBy: time.Now()}
	for number, query := range []func(*gorm.DB) *gorm.DB{
		func(tx *gorm.DB) *gorm.DB {
			return small.scope(claimQueuedQuery(tx.Model(&executionModel{}), "t1", nil))
		},
		func(tx *gorm.DB) *gorm.DB { return fairClaimTenantQuery(tx, nil, true) },
		func(tx *gorm.DB) *gorm.DB { return fairClaimTenantQuery(tx, []string{"t1"}, true) },
		func(tx *gorm.DB) *gorm.DB {
			return olderElsewhereQuery(tx, []string{"t1"}, time.Now(), ClaimOf{}, true)
		},
	} {
		var plan []struct{ Detail string }
		statement := db.ToSQL(func(tx *gorm.DB) *gorm.DB { return query(tx).Scan(&[]string{}) })
		if err := db.Raw("EXPLAIN QUERY PLAN " + statement).Scan(&plan).Error; err != nil {
			t.Fatal(err)
		}
		queued := 0
		for _, step := range plan {
			switch {
			case strings.HasPrefix(step.Detail, "SEARCH") && strings.Contains(step.Detail, "idx_executions_queued_tenant"):
				queued++
			case strings.Contains(step.Detail, "SCAN "+prefix+"executions"), strings.Contains(step.Detail, "SCAN peer"), strings.Contains(step.Detail, "SCAN oldest"), strings.Contains(step.Detail, "SCAN older"):
				t.Errorf("the whole index or table is read: %s", step.Detail)
			}
		}
		if want := min(3, 1+2*number); queued != want {
			t.Errorf("%d of %d looks at the queue use its index: %v", queued, want, plan)
		}
	}

	seedFairTenants(t, db.DB, prefix, 5)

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
			insertFairRun(t, db.DB, prefix, runs[index].id, runs[index].tenant, runs[index].status, runs[index].parent, runs[index].started)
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
		then, older := began.Add(5*time.Second), false
		tenants, of := append([]string{"t2"}, excluded...), ClaimOf{}
		if round%2 == 0 {
			of = ClaimOf{Except: []string{"run0", "run1"}, NotOf: []string{"t0-w"}}
		}
		for _, run := range runs {
			older = older || run.status == "queued" && !slices.Contains(tenants, run.tenant) && !run.started.After(then) &&
				!slices.Contains(of.Except, run.id) && !slices.Contains(of.NotOf, run.tenant+"-w")
		}
		if got, err := oneTenant(func(named bool) *gorm.DB {
			return olderElsewhereQuery(db.DB, tenants, then, of, named)
		}); err != nil || (got != "") != older || slices.Contains(tenants, got) {
			t.Fatalf("olderElsewhereQuery finds %q, %v, want one: %v, of %+v without %v and %+v", got, err, older, runs, tenants, of)
		}
		if got, ok, err := fairClaimTenant(db.DB, excluded); err != nil || ok != (want != "") || got != want {
			t.Fatalf("fairClaimTenant = (%q, %v, %v), want %q of %+v without %v", got, ok, err, want, runs, excluded)
		}
		// And that is what a worker gets.
		if excluded == nil && want != "" {
			claimed, _, found, err := NewExecutionStore(db.DB).ClaimNext(t.Context(), "worker", time.Now().Add(time.Minute))
			if err != nil || !found || claimed.TenantID != want {
				t.Fatalf("ClaimNext() = %v of %q, %v, want one of %q", found, claimed.TenantID, err, want)
			}
		}
	}
}

// Which runs of a tenant go sooner changes nothing for the other tenants: each claim
// takes a run of the same tenant as it would without them.
func TestRunsThatGoSoonerLeaveTheOtherTenantsTheirTurns(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	db, err := database.Open(t.Context(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "sooner.db")}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatal(err)
	}
	seedFairTenants(t, db.DB, "", 3)
	store := NewExecutionStore(db.DB)
	random := rand.New(rand.NewPCG(3, 11))
	moved := 0
	for round := range 150 {
		began, count := time.Now().UTC().Add(-time.Minute).Truncate(time.Second), 4+random.IntN(12)
		type run struct {
			id, tenant string
			started    time.Time
			// large is one of the workflow whose runs others go before, and over is
			// after how many claims it ends if it is the claim with that number.
			large bool
			over  int
			// cutOff is one that another worker began and did not end.
			cutOff bool
		}
		runs := make([]run, count)
		for index := range runs {
			runs[index] = run{fmt.Sprint("run", index), fmt.Sprint("t", random.IntN(3)), began.Add(time.Duration(random.IntN(30)) * time.Second), random.IntN(2) == 0, random.IntN(4), random.IntN(8) == 0}
		}
		var leftOut []string
		if round%3 == 0 {
			leftOut = []string{runs[random.IntN(count)].id}
		}
		claims := func(of ClaimOf) (tenants, order string) {
			if err := db.Exec("DELETE FROM executions").Error; err != nil {
				t.Fatal(err)
			}
			for _, run := range runs {
				insertFairRun(t, db.DB, "", run.id, run.tenant, "queued", "", run.started)
				if run.large {
					if err := db.Exec("UPDATE executions SET workflow_id = tenant_id || '-l' WHERE id = ?", run.id).Error; err != nil {
						t.Fatal(err)
					}
				}
				if run.cutOff {
					if err := db.Exec("UPDATE executions SET status = 'running', lease_owner = 'gone', lease_expires_at = ? WHERE id = ?", time.Now().UTC().Add(-time.Hour), run.id).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			of.Except = leftOut
			var taken []string
			for {
				record, _, claimed, err := store.ClaimNextOf(t.Context(), "worker", time.Now().Add(time.Hour), of)
				if err != nil || claimed && slices.Contains(leftOut, record.ID) {
					t.Fatalf("ClaimNextOf() = %v, %v without %v", record.ID, err, leftOut)
				}
				if !claimed {
					break
				}
				tenants, order, taken = tenants+" "+record.TenantID, order+" "+record.ID, append(taken, record.ID)
				for index, id := range taken {
					if index+runs[index].over == len(taken)-1 {
						if err := db.Exec("UPDATE executions SET status = 'succeeded' WHERE id = ?", id).Error; err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			return tenants, order
		}
		tenants, order := claims(ClaimOf{})
		by := began.Add(time.Duration(random.IntN(40)) * time.Second)
		withSooner, soonerOrder := claims(ClaimOf{Sooner: func(oldest QueuedRun) (ClaimOf, bool) {
			return ClaimOf{NotOf: []string{"t0-l", "t1-l", "t2-l"}, QueuedBy: by}, strings.HasSuffix(oldest.WorkflowID, "-l")
		}})
		// A tenant goes by the age of a run that is left out too, but such a run keeps no
		// other tenant's from going sooner, so this holds without them.
		if tenants != withSooner && leftOut == nil {
			t.Fatalf("round %d: the claims are for%s, and for%s without runs that go sooner, of %+v", round, withSooner, tenants, runs)
		}
		// What goes sooner is the oldest small run, so small ones keep their order, and
		// so do large ones.
		for _, large := range []bool{true, false} {
			only := func(order string) (kept []string) {
				for _, id := range strings.Fields(order) {
					if index := slices.IndexFunc(runs, func(run run) bool { return run.id == id }); runs[index].large == large && !runs[index].cutOff {
						kept = append(kept, runs[index].tenant+id)
					}
				}
				slices.SortStableFunc(kept, func(a, b string) int { return cmp.Compare(a[:2], b[:2]) })
				return kept
			}
			if got, want := only(soonerOrder), only(order); !slices.Equal(got, want) {
				t.Fatalf("round %d: those with large = %v go %v, want %v, of %+v", round, large, got, want, runs)
			}
		}
		if order != soonerOrder {
			moved++
		}
	}
	if moved < 15 {
		t.Errorf("runs went sooner in %d of 150 rounds, so this test says little", moved)
	}
}

// A tenant whose callers wait takes no more turns than it would without them, and its
// older runs keep half of its own.
func TestAwaitedRunsLeaveOtherTenantsTheirTurns(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	db, err := database.Open(t.Context(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "awaited.db")}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatal(err)
	}
	seedFairTenants(t, db.DB, "", 2)
	store := NewExecutionStore(db.DB)
	var awaited []string
	for index := range 20 {
		awaited = append(awaited, fmt.Sprint("waits", index))
	}
	claims := func(of ClaimOf) (tenants string, taken []string) {
		if err := db.Exec("DELETE FROM executions").Error; err != nil {
			t.Fatal(err)
		}
		began := time.Now().UTC().Add(-time.Hour)
		for index := range 20 {
			after := time.Duration(index) * time.Second
			insertFairRun(t, db.DB, "", fmt.Sprint("a", index), "t0", "queued", "", began.Add(after))
			insertFairRun(t, db.DB, "", fmt.Sprint("b", index), "t1", "queued", "", began.Add(time.Minute+after))
			insertFairRun(t, db.DB, "", awaited[index], "t0", "queued", "", began.Add(time.Hour/2+after))
		}
		for range 32 {
			record, _, claimed, err := store.ClaimNextOf(t.Context(), "worker", time.Now().Add(time.Hour), of)
			if err != nil || !claimed {
				t.Fatalf("ClaimNextOf() = %v, %v", claimed, err)
			}
			tenants, taken = tenants+record.TenantID+" ", append(taken, record.ID)
			// Four are at work at a time.
			if len(taken) > 4 {
				if err := db.Exec("UPDATE executions SET status = 'succeeded' WHERE id = ?", taken[len(taken)-5]).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
		return tenants, taken
	}
	without, _ := claims(ClaimOf{})
	turn := false
	with, taken := claims(ClaimOf{Sooner: func(oldest QueuedRun) (ClaimOf, bool) {
		if oldest.TenantID != "t0" || slices.Contains(awaited, oldest.ID) {
			return ClaimOf{}, false
		}
		turn = !turn
		return ClaimOf{OneOf: awaited}, turn
	}})
	if with != without {
		t.Errorf("the claims are for %s, and without callers for %s", with, without)
	}
	older, served := 0, 0
	for _, id := range taken {
		switch {
		case strings.HasPrefix(id, "a"):
			older++
		case strings.HasPrefix(id, "waits"):
			if id != awaited[served] {
				t.Errorf("caller %d is served with %s", served, id)
			}
			served++
		}
	}
	if served < 7 || served-older > 1 || older > served {
		t.Errorf("of the tenant's claims %d are for callers and %d for older runs", served, older)
	}
}

// seedFairTenants saves two workflows, -w and -l, for each of the tenants t0, t1 and so
// on.
func seedFairTenants(t *testing.T, db *gorm.DB, prefix string, count int) {
	t.Helper()
	for _, statement := range []string{
		`INSERT INTO ` + prefix + `workflows (id, tenant_id, name, active, latest_revision, active_version_id, created_at, updated_at) VALUES (?1 || '-w', ?1, 'Fair', false, 1, '', ?2, ?2), (?1 || '-l', ?1, 'Fair too', false, 1, '', ?2, ?2)`,
		`INSERT INTO ` + prefix + `workflow_versions (id, tenant_id, workflow_id, revision, schema_version, definition, created_at) VALUES (?1 || '-v', ?1, ?1 || '-w', 1, 1, '{"schemaVersion":1,"name":"Fair","nodes":[],"connections":[],"settings":{}}', ?2)`,
	} {
		for index := range count {
			if err := db.Exec(statement, fmt.Sprint("t", index), time.Now().UTC()).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
}

func insertFairRun(t *testing.T, db *gorm.DB, prefix, id, tenant, status, parent string, started time.Time) {
	t.Helper()
	if err := db.Exec(`INSERT INTO `+prefix+`executions (id, tenant_id, workflow_id, workflow_version_id, status, trigger, trigger_node_id, parent_execution_id, input, output, error, started_at, lease_owner)
		VALUES (?, ?, ?, ?, ?, 'manual', 'manual', ?, '{}', '{}', '{}', ?, '')`, id, tenant, tenant+"-w", tenant+"-v", status, parent, started).Error; err != nil {
		t.Fatal(err)
	}
}
