package repository

import (
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
)

// The runs of a month are counted every few seconds while they come in, so the
// count reads the runs that have not ended and none of the tenant's history. On
// SQLite that takes some persuasion.
func TestCountingAMonthReadsNoHistory(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	db, err := database.Open(t.Context(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "month.db")}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatal(err)
	}
	statement := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return runsInMonthQuery(tx, "acme", time.Now()).Scan(new(int64))
	})
	var plan []struct{ Detail string }
	if err := db.Raw("EXPLAIN QUERY PLAN " + statement).Scan(&plan).Error; err != nil {
		t.Fatal(err)
	}
	uses := map[string]int{}
	for _, step := range plan {
		if strings.HasPrefix(step.Detail, "SCAN executions") || strings.HasPrefix(step.Detail, "SCAN usage") {
			t.Errorf("a whole table is read: %s", step.Detail)
		}
		for _, index := range []string{"idx_executions_status_started", "idx_executions_queued_tenant", "idx_executions_tenant_started"} {
			if strings.Contains(step.Detail, index) {
				uses[index]++
			}
		}
	}
	if uses["idx_executions_queued_tenant"] != 1 || uses["idx_executions_status_started"] != 3 || uses["idx_executions_tenant_started"] != 0 {
		t.Errorf("the indexes used are %v, want the queue's once and the status's three times:\n%v", uses, plan)
	}
}
