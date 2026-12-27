package repository

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// SQLite plans without statistics here, as on most installations, so what it
// picks for an empty table is what it picks for a large one. A sweep whose
// statement reads every finished run gets slower with the history it is there
// to bound.
func TestSweepsReadOnlyWhatTheyDeleteOnSQLite(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	db, err := database.Open(context.Background(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "plan.db")}, log)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, log); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	ids := make([]string, DefaultExecutionPruneBatch)
	for index := range ids {
		ids[index] = fmt.Sprintf("exec_%d", index)
	}
	due := dueUnsaved(time.Now().UTC())
	type statement struct {
		name  string
		index string
		build func(tx *gorm.DB) *gorm.DB
	}
	statements := []statement{
		{"the runs that are due", "idx_executions_discard_due", func(tx *gorm.DB) *gorm.DB {
			return sweptExecutions(tx, due, unsavedOrder, 200).Find(&[]sweptExecution{})
		}},
		{"what is left of a small batch", "", func(tx *gorm.DB) *gorm.DB {
			return due(tx.Model(&executionModel{}).Where("id IN ?", ids[:5])).Pluck("id", &[]string{})
		}},
		{"what is left of a full batch", "", func(tx *gorm.DB) *gorm.DB {
			return due(tx.Model(&executionModel{}).Where("id IN ?", ids)).Pluck("id", &[]string{})
		}},
		{"the waits that point at a run", "idx_execution_waits_execution_id", func(tx *gorm.DB) *gorm.DB {
			return tx.Model(&executionWaitModel{}).Where("execution_id = ?", ids[0]).Pluck("execution_id", &[]string{})
		}},
		{"the waits that are over", "idx_execution_waits_expiry", func(tx *gorm.DB) *gorm.DB {
			return expiredWaits(tx, time.Now().UTC(), Wait{}, 100).Find(&[]executionWaitModel{})
		}},
		{"the next page of them", "idx_execution_waits_expiry", func(tx *gorm.DB) *gorm.DB {
			return expiredWaits(tx, time.Now().UTC(), Wait{ID: 7, ExpiresAt: time.Now().UTC()}, 100).Find(&[]executionWaitModel{})
		}},
		{"the node runs of a run", "uidx_node_runs_", func(tx *gorm.DB) *gorm.DB {
			return tx.Model(&executionNodeRunModel{}).Where("tenant_id = ? AND execution_id = ?", "tenant", ids[0]).Pluck("id", &[]string{})
		}},
		{"the node runs of a tenant", "uidx_node_runs_", func(tx *gorm.DB) *gorm.DB {
			return nodeRunsOf(tx, "tenant").Delete(&executionNodeRunModel{})
		}},
		{"the old requests of the endpoint log", "idx_endpoint_requests_time", func(tx *gorm.DB) *gorm.DB {
			return oldEndpointRequests(tx, time.Now(), 1000).Pluck("id", &[]int64{})
		}},
		{"the versions nothing holds", "idx_executions_workflow_version_id", func(tx *gorm.DB) *gorm.DB {
			return unheldVersions(tx.Model(&workflowVersionModel{}), TenantScope{ID: "tenant"}, "workflow", ids[:5]).Pluck("id", &[]string{})
		}},
		{"deleting them", "idx_executions_workflow_version_id", func(tx *gorm.DB) *gorm.DB {
			return unheldVersions(tx, TenantScope{ID: "tenant"}, "workflow", ids[:5]).Delete(&workflowVersionModel{})
		}},
		{"the runs that are old", "idx_executions_finished_at", func(tx *gorm.DB) *gorm.DB {
			return sweptExecutions(tx, expiredBefore(time.Now()), expiredOrder, 200).Find(&[]sweptExecution{})
		}},
	}
	for _, data := range executionData {
		statements = append(statements,
			statement{fmt.Sprintf("the size of a run in %T", data.model), "", func(tx *gorm.DB) *gorm.DB {
				return data.sizes(tx, ids).Find(&[]map[string]any{})
			}},
			statement{fmt.Sprintf("a run's rows in %T", data.model), "", func(tx *gorm.DB) *gorm.DB {
				return data.of(tx, ids).Find(&[]map[string]any{})
			}})
	}
	for _, statement := range statements {
		t.Run(statement.name, func(t *testing.T) {
			sql := db.DB.ToSQL(statement.build)
			var steps []struct{ Detail string }
			if err := db.DB.Raw("EXPLAIN QUERY PLAN " + sql).Scan(&steps).Error; err != nil {
				t.Fatalf("EXPLAIN %.200s: %v", sql, err)
			}
			for _, step := range steps {
				t.Log(step.Detail)
				if strings.Contains(step.Detail, "SCAN endpoint_requests") || strings.Contains(step.Detail, "SCAN executions") || strings.Contains(step.Detail, "SCAN execution_waits") || strings.Contains(step.Detail, "SCAN execution_node_runs") || strings.Contains(step.Detail, "SCAN execution_plans") || strings.Contains(step.Detail, "idx_executions_status_started") {
					t.Errorf("the plan reads the whole history: %s", step.Detail)
				}
			}
			if statement.index != "" && !strings.Contains(fmt.Sprint(steps), statement.index) {
				t.Errorf("the plan does not use %s: %v", statement.index, steps)
			}
		})
	}
}
