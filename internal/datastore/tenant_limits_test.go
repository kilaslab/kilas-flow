package datastore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/database"
)

// seedTenantPlan writes one tenants row whose settings carry a limits
// section, the way PATCH /tenants/{id} stores it.
func seedTenantPlan(t *testing.T, db *database.DB, tenantID, limits string) {
	t.Helper()
	now := time.Now().UTC()
	settings := []byte(`{"limits":` + limits + `}`)
	if err := db.Exec(`DELETE FROM tenants WHERE id = ?`, tenantID).Error; err != nil {
		t.Fatalf("clear tenant %s: %v", tenantID, err)
	}
	if err := db.Exec(`INSERT INTO tenants (id, name, created_at, updated_at, settings) VALUES (?, ?, ?, ?, ?)`,
		tenantID, tenantID, now, now, settings).Error; err != nil {
		t.Fatalf("seed tenant %s: %v", tenantID, err)
	}
	t.Cleanup(func() { _ = db.Exec(`DELETE FROM tenants WHERE id = ?`, tenantID).Error })
}

// A tenant's plan replaces the deployment's datastore bound for that tenant
// alone, up and down; a tenant without a plan keeps the deployment's.
func TestTenantPlanReplacesTheDatastoreBound(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			db, eng := drv.open(t, "")
			ctx := context.Background()
			if err := eng.SetLimits(Limits{
				MaxDatastoresPerTenant: 2,
				MaxColumnsPerDatastore: 10,
				MaxRowsPerDatastore:    100,
				MaxValueBytes:          1 << 20,
			}); err != nil {
				t.Fatalf("SetLimits: %v", err)
			}
			seedTenantPlan(t, db, "plan-small", `{"maxDatastores":1}`)
			seedTenantPlan(t, db, "plan-large", `{"maxDatastores":3}`)
			seedTenantPlan(t, db, "plan-default", `{"maxDatastores":0}`)
			def := []ColumnInput{{Name: "title", Type: "string"}}
			create := func(tenant string, n int) error {
				for i := 0; i < n; i++ {
					ds, err := eng.Create(ctx, tenant, tenant+"-"+string(rune('a'+i)), def)
					if err != nil {
						return err
					}
					trackPhysical(t, db, ds.Table)
				}
				return nil
			}
			if err := create("plan-small", 1); err != nil {
				t.Fatalf("Create under the small plan: %v", err)
			}
			if err := create("plan-small", 1); err == nil || !strings.Contains(err.Error(), "maximum 1") {
				t.Errorf("Create past the small plan = %v, want the refusal naming 1", err)
			}
			if err := create("plan-large", 3); err != nil {
				t.Fatalf("Create under the large plan (above the deployment's 2): %v", err)
			}
			if err := create("plan-large", 1); err == nil || !strings.Contains(err.Error(), "maximum 3") {
				t.Errorf("Create past the large plan = %v, want the refusal naming 3", err)
			}
			for _, tenant := range []string{"plan-default", "no-tenant-row"} {
				if err := create(tenant, 2); err != nil {
					t.Fatalf("Create %s under the deployment bound: %v", tenant, err)
				}
				if err := create(tenant, 1); err == nil || !strings.Contains(err.Error(), "maximum 2") {
					t.Errorf("Create past the deployment bound for %s = %v, want the refusal naming 2", tenant, err)
				}
			}
		})
	}
}

// The row bound follows the tenant's plan for inserts and id-addressed
// upserts alike, and an operator's change holds on the very next write.
func TestTenantPlanReplacesTheRowBound(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			db, eng := drv.open(t, "")
			ctx := context.Background()
			if err := eng.SetLimits(Limits{
				MaxDatastoresPerTenant: 10,
				MaxColumnsPerDatastore: 10,
				MaxRowsPerDatastore:    2,
				MaxValueBytes:          1 << 20,
			}); err != nil {
				t.Fatalf("SetLimits: %v", err)
			}
			seedTenantPlan(t, db, "rows-plan", `{"maxRowsPerDatastore":3}`)
			ds, err := eng.Create(ctx, "rows-plan", "capped", []ColumnInput{{Name: "n", Type: "number"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			trackPhysical(t, db, ds.Table)
			for i := 1; i <= 2; i++ {
				if _, err := eng.Insert(ctx, "rows-plan", ds.ID, map[string]any{"n": float64(i)}); err != nil {
					t.Fatalf("Insert %d: %v", i, err)
				}
			}
			// The third row is past the deployment's 2 but inside the plan's 3.
			if _, err := eng.UpsertByID(ctx, "rows-plan", ds.ID, 50, map[string]any{"n": 3.0}, false); err != nil {
				t.Fatalf("UpsertByID inside the plan: %v", err)
			}
			if _, err := eng.Insert(ctx, "rows-plan", ds.ID, map[string]any{"n": 4.0}); err == nil ||
				!strings.Contains(err.Error(), "maximum 3") {
				t.Errorf("Insert past the plan = %v, want the refusal naming 3", err)
			}
			if _, err := eng.UpsertByID(ctx, "rows-plan", ds.ID, 51, map[string]any{"n": 4.0}, false); err == nil ||
				!strings.Contains(err.Error(), "maximum 3") {
				t.Errorf("UpsertByID past the plan = %v, want the refusal naming 3", err)
			}
			// The operator raises the plan; the next insert lands.
			seedTenantPlan(t, db, "rows-plan", `{"maxRowsPerDatastore":4}`)
			if _, err := eng.Insert(ctx, "rows-plan", ds.ID, map[string]any{"n": 4.0}); err != nil {
				t.Errorf("Insert after the plan was raised: %v", err)
			}
		})
	}
}
