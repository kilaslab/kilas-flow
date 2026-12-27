package datastore

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// Import jobs (FEAT-6r663e) are the record of an import that runs after its
// request has been answered. The engine keeps the record, not the rows: the
// file stays in the memory of the process that accepted it, and the import
// itself is the same one-transaction batch write a synchronous import makes.
// Two consequences follow, and the rest of this file is built on them:
//
//   - A job whose process stops mid-way wrote nothing, because its
//     transaction never committed. A reader tells such a job from a live one
//     by its heartbeat, which the runner refreshes while it works; a job
//     whose heartbeat has gone quiet reads as failed (interrupted), with
//     nothing written.
//   - Success is written inside the import's own transaction, so a job that
//     reads "succeeded" is one whose rows committed, and the rows of a job
//     that reads anything else did not.

// The states a job moves through, in order. A job ends succeeded or failed.
const (
	ImportJobQueued    = "queued"
	ImportJobRunning   = "running"
	ImportJobSucceeded = "succeeded"
	ImportJobFailed    = "failed"
)

const (
	// ImportJobHeartbeat is how often a runner refreshes a job's heartbeat.
	ImportJobHeartbeat = 30 * time.Second
	// importJobStaleAfter is how long a queued or running job may go without
	// a heartbeat before a reader reports it interrupted: several missed
	// beats, so a slow statement never reads as a dead process.
	importJobStaleAfter = 3 * time.Minute
	// ImportJobRetention is how long a finished job stays readable. Older
	// finished jobs are deleted when the tenant starts its next import.
	ImportJobRetention = 7 * 24 * time.Hour
	// MaxActiveImportJobs bounds the imports one tenant may have queued or
	// running at once. Each holds its file in the server's memory until it
	// finishes, so one tenant cannot fill that memory with uploads.
	MaxActiveImportJobs = 3
)

// importJobInterrupted is the failure a reader reports for a job whose
// heartbeat stopped. It says what is known: the process went away, and the
// import was one transaction, so none of it landed.
const importJobInterrupted = "the import was interrupted before it finished (the server handling it stopped); no rows were written. Start it again"

// ErrImportJobNotFound reports a job id the tenant's data table does not hold.
var ErrImportJobNotFound = errors.New("datastore: import job not found")

// ImportJobsBusyError refuses a new job while the tenant already has the most
// it may run at once.
type ImportJobsBusyError struct {
	Active int
	Limit  int
}

func (err *ImportJobsBusyError) Error() string {
	return fmt.Sprintf("datastore: %d imports are already queued or running, at the maximum %d; wait for one to finish", err.Active, err.Limit)
}

// importJobModel is one row of datastore_import_jobs (migration 000049).
type importJobModel struct {
	ID          string `gorm:"primaryKey;size:64"`
	TenantID    string `gorm:"not null;size:64"`
	DatastoreID string `gorm:"not null;size:64"`
	State       string `gorm:"not null;size:16"`
	Format      string `gorm:"not null;size:16"`
	UpsertOn    string `gorm:"not null;size:255;default:''"`
	Records     int    `gorm:"not null;default:0"`
	Inserted    int    `gorm:"not null;default:0"`
	Updated     int    `gorm:"not null;default:0"`
	Skipped     int    `gorm:"not null;default:0"`
	Issues      *string
	Error       string    `gorm:"not null;default:''"`
	CreatedAt   time.Time `gorm:"not null"`
	StartedAt   *time.Time
	HeartbeatAt *time.Time
	FinishedAt  *time.Time
}

func (importJobModel) TableName(namer schema.Namer) string {
	return namer.TableName("datastore_import_jobs")
}

// ImportJob is one import's record as a reader sees it. Issues is the per-row
// report as JSON text, which the engine stores without reading: its shape is
// the API's.
type ImportJob struct {
	ID          string
	DatastoreID string
	State       string
	Format      string
	UpsertOn    string
	Records     int
	Inserted    int
	Updated     int
	Skipped     int
	Issues      []byte
	Error       string
	CreatedAt   time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

// ImportJobSpec is what a job records about its file when it is created.
type ImportJobSpec struct {
	Format   string
	UpsertOn string
	// Records is how many records the file holds, counted before any is
	// written, so a reader sees the size of what is pending.
	Records int
}

// ImportJobOutcome is a failed job's ending: its counts, its per-row report,
// and the reason it wrote nothing.
type ImportJobOutcome struct {
	Skipped int
	Issues  []byte
	Error   string
}

func newImportJobID() (string, error) {
	value, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("datastore: generate import job id: %w", err)
	}
	return "import_" + value.String(), nil
}

// CreateImportJob records a queued import of the tenant's data table. It is
// refused for a table the tenant does not hold, and with *ImportJobsBusyError
// while the tenant already has MaxActiveImportJobs live; finished jobs past
// ImportJobRetention are deleted on the way, so the table holds what a reader
// may still ask about and nothing older.
func (e *Engine) CreateImportJob(ctx context.Context, tenantID, dsID string, spec ImportJobSpec) (*ImportJob, error) {
	id, err := newImportJobID()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	job := importJobModel{
		ID: id, TenantID: tenantID, DatastoreID: dsID, State: ImportJobQueued,
		Format: spec.Format, UpsertOn: spec.UpsertOn, Records: spec.Records,
		CreatedAt: now, HeartbeatAt: &now,
	}
	err = e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var owner int64
		if err := tx.Model(&datastoreModel{}).Where("tenant_id = ? AND id = ?", tenantID, dsID).Count(&owner).Error; err != nil {
			return fmt.Errorf("datastore: look up %s: %w", dsID, err)
		}
		if owner == 0 {
			return fmt.Errorf("datastore: unknown datastore %q", dsID)
		}
		if err := tx.Where("tenant_id = ? AND state IN ? AND finished_at < ?",
			tenantID, []string{ImportJobSucceeded, ImportJobFailed}, now.Add(-ImportJobRetention),
		).Delete(&importJobModel{}).Error; err != nil {
			return fmt.Errorf("datastore: prune import jobs: %w", err)
		}
		var active int64
		if err := tx.Model(&importJobModel{}).Where("tenant_id = ? AND state IN ? AND heartbeat_at >= ?",
			tenantID, []string{ImportJobQueued, ImportJobRunning}, now.Add(-importJobStaleAfter),
		).Count(&active).Error; err != nil {
			return fmt.Errorf("datastore: count import jobs: %w", err)
		}
		if active >= MaxActiveImportJobs {
			return &ImportJobsBusyError{Active: int(active), Limit: MaxActiveImportJobs}
		}
		return tx.Create(&job).Error
	})
	if err != nil {
		return nil, err
	}
	return importJobOf(job, now), nil
}

// StartImportJob moves a queued job to running.
func (e *Engine) StartImportJob(ctx context.Context, tenantID, jobID string) error {
	now := time.Now().UTC()
	return e.db.WithContext(ctx).Model(&importJobModel{}).
		Where("tenant_id = ? AND id = ? AND state = ?", tenantID, jobID, ImportJobQueued).
		Updates(map[string]any{"state": ImportJobRunning, "started_at": now, "heartbeat_at": now}).Error
}

// HeartbeatImportJob tells readers the job's process is still alive. A job
// that has already ended is left as it is.
func (e *Engine) HeartbeatImportJob(ctx context.Context, tenantID, jobID string) error {
	return e.db.WithContext(ctx).Model(&importJobModel{}).
		Where("tenant_id = ? AND id = ? AND state IN ?", tenantID, jobID, []string{ImportJobQueued, ImportJobRunning}).
		Update("heartbeat_at", time.Now().UTC()).Error
}

// FailImportJob ends a job that wrote nothing: refused rows, a refused
// write, or a failure of the runner itself. A job that already ended keeps
// its ending, so a late failure cannot overwrite a committed success.
func (e *Engine) FailImportJob(ctx context.Context, tenantID, jobID string, outcome ImportJobOutcome) error {
	updates := map[string]any{
		"state": ImportJobFailed, "skipped": outcome.Skipped, "error": outcome.Error,
		"inserted": 0, "updated": 0, "finished_at": time.Now().UTC(),
	}
	if outcome.Issues != nil {
		updates["issues"] = string(outcome.Issues)
	}
	return e.db.WithContext(ctx).Model(&importJobModel{}).
		Where("tenant_id = ? AND id = ? AND state IN ?", tenantID, jobID, []string{ImportJobQueued, ImportJobRunning}).
		Updates(updates).Error
}

// RunImportJob writes a job's rows the way a synchronous import does — one
// transaction, the row ceiling checked for the whole batch, a refused row
// rolling the rest back as a *BatchRowError — and marks the job succeeded,
// with its counts, as the last statement of that same transaction. keyName
// names the unique column each row upserts on, or is empty for plain inserts. It goes
// through the rows more than once (see InsertEach).
func (e *Engine) RunImportJob(ctx context.Context, tenantID, dsID, jobID, keyName string, rows iter.Seq[map[string]any], skipped int) (KeyedUpsertCount, error) {
	succeed := func(tx *gorm.DB, count KeyedUpsertCount) error {
		result := tx.Model(&importJobModel{}).
			Where("tenant_id = ? AND id = ? AND state IN ?", tenantID, jobID, []string{ImportJobQueued, ImportJobRunning}).
			Updates(map[string]any{
				"state": ImportJobSucceeded, "inserted": count.Inserted, "updated": count.Updated,
				"skipped": skipped, "issues": "[]", "finished_at": time.Now().UTC(),
			})
		if result.Error != nil {
			return fmt.Errorf("datastore: record import job outcome: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			// The job ended without this runner (its tenant or table was
			// deleted meanwhile), so its rows must not land either.
			return fmt.Errorf("datastore: import job %s is no longer pending", jobID)
		}
		return nil
	}
	if none(rows) {
		// Nothing to write still has to end the job, and the batch writers
		// return before their transaction for an empty batch.
		if _, _, _, err := e.gatedLookup(ctx, tenantID, dsID); err != nil {
			return KeyedUpsertCount{}, err
		}
		return KeyedUpsertCount{}, e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return succeed(tx, KeyedUpsertCount{})
		})
	}
	if keyName != "" {
		return e.upsertEachOnUnique(ctx, tenantID, dsID, keyName, rows, succeed)
	}
	inserted, err := e.insertEach(ctx, tenantID, dsID, rows, succeed)
	return KeyedUpsertCount{Inserted: inserted}, err
}

func none(rows iter.Seq[map[string]any]) bool {
	for range rows {
		return false
	}
	return true
}

// GetImportJob reads one job of the tenant's data table. A queued or running
// job whose heartbeat has gone quiet is reported failed and interrupted: its
// process is gone, and its one transaction with it. The stored row is not
// changed by a read, so a runner that was only slow still records its own
// ending.
func (e *Engine) GetImportJob(ctx context.Context, tenantID, dsID, jobID string) (*ImportJob, error) {
	var row importJobModel
	err := e.db.WithContext(ctx).Where("tenant_id = ? AND datastore_id = ? AND id = ?", tenantID, dsID, jobID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrImportJobNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("datastore: read import job: %w", err)
	}
	return importJobOf(row, time.Now().UTC()), nil
}

func importJobOf(row importJobModel, now time.Time) *ImportJob {
	job := &ImportJob{
		ID: row.ID, DatastoreID: row.DatastoreID, State: row.State, Format: row.Format, UpsertOn: row.UpsertOn,
		Records: row.Records, Inserted: row.Inserted, Updated: row.Updated, Skipped: row.Skipped,
		Error: row.Error, CreatedAt: row.CreatedAt.UTC(), StartedAt: utcPointer(row.StartedAt), FinishedAt: utcPointer(row.FinishedAt),
	}
	if row.Issues != nil {
		job.Issues = []byte(*row.Issues)
	}
	pending := row.State == ImportJobQueued || row.State == ImportJobRunning
	if pending && (row.HeartbeatAt == nil || now.Sub(*row.HeartbeatAt) > importJobStaleAfter) {
		job.State = ImportJobFailed
		job.Error = importJobInterrupted
		job.Inserted, job.Updated = 0, 0
	}
	return job
}

func utcPointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	utc := value.UTC()
	return &utc
}

// deleteImportJobs removes a data table's jobs inside the caller's
// transaction; a dropped table's reports go with it.
func deleteImportJobs(tx *gorm.DB, tenantID string, dsIDs []string) (int64, error) {
	if len(dsIDs) == 0 {
		return 0, nil
	}
	result := tx.Where("tenant_id = ? AND datastore_id IN ?", tenantID, dsIDs).Delete(&importJobModel{})
	if result.Error != nil {
		return 0, fmt.Errorf("datastore: delete import jobs: %w", result.Error)
	}
	return result.RowsAffected, nil
}
