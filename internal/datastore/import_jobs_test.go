package datastore

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// An import job's success commits with its rows: the job reads succeeded
// with its counts exactly when the rows are in the table, and a refused batch
// leaves no rows and a job that is still the runner's to fail.
func TestImportJobSucceedsWithItsRowsOrNotAtAll(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "people", []ColumnInput{
				{Name: "email", Type: "string", Unique: true},
				{Name: "score", Type: "number"},
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			job, err := eng.CreateImportJob(ctx, "tenant-1", ds.ID, ImportJobSpec{Format: "ndjson", Records: 2})
			if err != nil {
				t.Fatalf("CreateImportJob: %v", err)
			}
			if job.State != ImportJobQueued || job.Records != 2 || job.Format != "ndjson" {
				t.Fatalf("new job = %+v, want queued ndjson of 2 records", job)
			}
			if err := eng.StartImportJob(ctx, "tenant-1", job.ID); err != nil {
				t.Fatalf("StartImportJob: %v", err)
			}
			count, err := eng.RunImportJob(ctx, "tenant-1", ds.ID, job.ID, "", slices.Values([]map[string]any{
				{"email": "a@example.com", "score": 1.0}, {"email": "b@example.com", "score": 2.0},
			}), 1)
			if err != nil || count.Inserted != 2 {
				t.Fatalf("RunImportJob = %+v, %v; want 2 inserted", count, err)
			}
			done, err := eng.GetImportJob(ctx, "tenant-1", ds.ID, job.ID)
			if err != nil {
				t.Fatalf("GetImportJob: %v", err)
			}
			if done.State != ImportJobSucceeded || done.Inserted != 2 || done.Skipped != 1 || done.FinishedAt == nil || string(done.Issues) != "[]" {
				t.Fatalf("finished job = %+v, want succeeded with 2 inserted and 1 skipped", done)
			}

			// A keyed re-run updates one and inserts one, and says so.
			keyed, err := eng.CreateImportJob(ctx, "tenant-1", ds.ID, ImportJobSpec{Format: "json", UpsertOn: "email", Records: 2})
			if err != nil {
				t.Fatalf("CreateImportJob(keyed): %v", err)
			}
			if _, err := eng.RunImportJob(ctx, "tenant-1", ds.ID, keyed.ID, "email", slices.Values([]map[string]any{
				{"email": "a@example.com", "score": 5.0}, {"email": "c@example.com", "score": 3.0},
			}), 0); err != nil {
				t.Fatalf("RunImportJob(keyed): %v", err)
			}
			if got, _ := eng.GetImportJob(ctx, "tenant-1", ds.ID, keyed.ID); got.State != ImportJobSucceeded || got.Inserted != 1 || got.Updated != 1 {
				t.Fatalf("keyed job = %+v, want 1 inserted and 1 updated", got)
			}

			// A clash on the second row rolls the first back, and the job is
			// not marked succeeded.
			refused, err := eng.CreateImportJob(ctx, "tenant-1", ds.ID, ImportJobSpec{Format: "json", Records: 2})
			if err != nil {
				t.Fatalf("CreateImportJob(refused): %v", err)
			}
			_, err = eng.RunImportJob(ctx, "tenant-1", ds.ID, refused.ID, "", slices.Values([]map[string]any{
				{"email": "d@example.com"}, {"email": "a@example.com"},
			}), 0)
			var rowErr *BatchRowError
			if !errors.As(err, &rowErr) || rowErr.Index != 1 {
				t.Fatalf("RunImportJob(clash) = %v, want a BatchRowError at index 1", err)
			}
			if got, _ := eng.GetImportJob(ctx, "tenant-1", ds.ID, refused.ID); got.State != ImportJobQueued {
				t.Fatalf("refused job = %+v, want it still pending for the runner to fail", got)
			}
			if err := eng.FailImportJob(ctx, "tenant-1", refused.ID, ImportJobOutcome{Error: "refused", Issues: []byte(`[{"line":3}]`)}); err != nil {
				t.Fatalf("FailImportJob: %v", err)
			}
			if got, _ := eng.GetImportJob(ctx, "tenant-1", ds.ID, refused.ID); got.State != ImportJobFailed || got.Error != "refused" || string(got.Issues) != `[{"line":3}]` {
				t.Fatalf("failed job = %+v, want failed with its reason and report", got)
			}
			// A late failure cannot overwrite a committed success.
			if err := eng.FailImportJob(ctx, "tenant-1", job.ID, ImportJobOutcome{Error: "late"}); err != nil {
				t.Fatalf("FailImportJob(late): %v", err)
			}
			if got, _ := eng.GetImportJob(ctx, "tenant-1", ds.ID, job.ID); got.State != ImportJobSucceeded {
				t.Fatalf("succeeded job after a late failure = %+v, want it still succeeded", got)
			}
			page, err := eng.List(ctx, "tenant-1", ds.ID, RowQuery{ReturnAll: true})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(page.Rows) != 3 {
				t.Fatalf("rows = %d, want the 3 the two successful jobs left", len(page.Rows))
			}

			// An empty file still ends its job.
			empty, err := eng.CreateImportJob(ctx, "tenant-1", ds.ID, ImportJobSpec{Format: "csv"})
			if err != nil {
				t.Fatalf("CreateImportJob(empty): %v", err)
			}
			if _, err := eng.RunImportJob(ctx, "tenant-1", ds.ID, empty.ID, "", slices.Values([]map[string]any(nil)), 2); err != nil {
				t.Fatalf("RunImportJob(empty): %v", err)
			}
			if got, _ := eng.GetImportJob(ctx, "tenant-1", ds.ID, empty.ID); got.State != ImportJobSucceeded || got.Skipped != 2 {
				t.Fatalf("empty job = %+v, want succeeded with 2 skipped", got)
			}
		})
	}
}

// A job belongs to its tenant and its table: any other pair reads it as not
// found, and an unknown table cannot start one.
func TestImportJobsAreConfinedToTheirTable(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			first, err := eng.Create(ctx, "tenant-1", "first", []ColumnInput{{Name: "title", Type: "string"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			second, err := eng.Create(ctx, "tenant-1", "second", []ColumnInput{{Name: "title", Type: "string"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			job, err := eng.CreateImportJob(ctx, "tenant-1", first.ID, ImportJobSpec{Format: "csv"})
			if err != nil {
				t.Fatalf("CreateImportJob: %v", err)
			}
			for _, probe := range []struct{ tenant, table string }{{"tenant-2", first.ID}, {"tenant-1", second.ID}} {
				if _, err := eng.GetImportJob(ctx, probe.tenant, probe.table, job.ID); !errors.Is(err, ErrImportJobNotFound) {
					t.Errorf("GetImportJob(%s, %s) = %v, want ErrImportJobNotFound", probe.tenant, probe.table, err)
				}
			}
			if _, err := eng.CreateImportJob(ctx, "tenant-2", first.ID, ImportJobSpec{Format: "csv"}); !IsUnknown(err) {
				t.Errorf("CreateImportJob(another tenant's table) = %v, want unknown datastore", err)
			}
			// Dropping the table takes its jobs with it.
			if err := eng.Drop(ctx, "tenant-1", first.ID); err != nil {
				t.Fatalf("Drop: %v", err)
			}
			var left int64
			if err := eng.db.Model(&importJobModel{}).Where("id = ?", job.ID).Count(&left).Error; err != nil {
				t.Fatalf("count jobs: %v", err)
			}
			if left != 0 {
				t.Errorf("jobs left after Drop = %d, want 0", left)
			}
		})
	}
}

// A tenant may have only so many imports live at once, a job whose
// heartbeat stopped reads as interrupted and stops counting, and finished
// jobs past their retention are pruned when the next one starts.
func TestImportJobsAreBoundedAndExpire(t *testing.T) {
	for _, drv := range testDrivers() {
		t.Run(drv.name, func(t *testing.T) {
			_, eng := drv.open(t, "")
			ctx := context.Background()
			ds, err := eng.Create(ctx, "tenant-1", "busy", []ColumnInput{{Name: "title", Type: "string"}})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			var live []*ImportJob
			for range MaxActiveImportJobs {
				job, err := eng.CreateImportJob(ctx, "tenant-1", ds.ID, ImportJobSpec{Format: "csv"})
				if err != nil {
					t.Fatalf("CreateImportJob: %v", err)
				}
				live = append(live, job)
			}
			var busy *ImportJobsBusyError
			if _, err := eng.CreateImportJob(ctx, "tenant-1", ds.ID, ImportJobSpec{Format: "csv"}); !errors.As(err, &busy) {
				t.Fatalf("CreateImportJob past the limit = %v, want *ImportJobsBusyError", err)
			}
			// Another tenant is not held up by this one.
			other, err := eng.Create(ctx, "tenant-2", "busy", []ColumnInput{{Name: "title", Type: "string"}})
			if err != nil {
				t.Fatalf("Create(tenant-2): %v", err)
			}
			if _, err := eng.CreateImportJob(ctx, "tenant-2", other.ID, ImportJobSpec{Format: "csv"}); err != nil {
				t.Fatalf("CreateImportJob(tenant-2) = %v, want it accepted", err)
			}

			// The first job's process went away: its heartbeat is old.
			stale := time.Now().UTC().Add(-2 * importJobStaleAfter)
			if err := eng.db.Model(&importJobModel{}).Where("id = ?", live[0].ID).
				Updates(map[string]any{"state": ImportJobRunning, "heartbeat_at": stale}).Error; err != nil {
				t.Fatalf("age heartbeat: %v", err)
			}
			got, err := eng.GetImportJob(ctx, "tenant-1", ds.ID, live[0].ID)
			if err != nil {
				t.Fatalf("GetImportJob: %v", err)
			}
			if got.State != ImportJobFailed || got.Error != importJobInterrupted {
				t.Fatalf("stale job = %+v, want failed as interrupted", got)
			}
			replacement, err := eng.CreateImportJob(ctx, "tenant-1", ds.ID, ImportJobSpec{Format: "csv"})
			if err != nil {
				t.Fatalf("CreateImportJob after a stale job = %v, want it accepted", err)
			}
			// A heartbeat keeps a job counted.
			if err := eng.HeartbeatImportJob(ctx, "tenant-1", replacement.ID); err != nil {
				t.Fatalf("HeartbeatImportJob: %v", err)
			}

			// A job finished past the retention is pruned by the next start.
			old := time.Now().UTC().Add(-ImportJobRetention - time.Hour)
			if err := eng.db.Model(&importJobModel{}).Where("id = ?", live[1].ID).
				Updates(map[string]any{"state": ImportJobSucceeded, "finished_at": old}).Error; err != nil {
				t.Fatalf("age job: %v", err)
			}
			if _, err := eng.CreateImportJob(ctx, "tenant-1", ds.ID, ImportJobSpec{Format: "csv"}); err != nil {
				t.Fatalf("CreateImportJob: %v", err)
			}
			if _, err := eng.GetImportJob(ctx, "tenant-1", ds.ID, live[1].ID); !errors.Is(err, ErrImportJobNotFound) {
				t.Errorf("GetImportJob(expired) = %v, want ErrImportJobNotFound", err)
			}
		})
	}
}
