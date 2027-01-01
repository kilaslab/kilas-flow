// Durable execution waits: one row per suspension, holding the checkpoint a
// resumed run continues from.
//
// A wait row exists so an execution can stop, give up its worker and its
// lease, survive a process restart, and continue without re-running nodes
// that already completed. The checkpoint column carries the exact upstream
// data the run held at suspension, and it is written verbatim: it must never
// travel through payload(), which would hand the resumed run "[redacted]"
// where its data was. The executions write path redacts by construction and
// stays that way; this table is the one deliberate exception, and the reason
// is this comment.
//
// Lookup is by SHA-256 of the resume token, never the token itself, so a
// database dump, a replica, or a support export discloses no resume
// capability. Refusals mirror engine's in-memory registry exactly — unknown
// (or wrong-tenant, which answers identically so tokens cannot oracle other
// tenants), already-answered, and expired each have their own stable error —
// and the messages are spelled the same on purpose, so the HTTP surface
// reports one vocabulary whichever backing answers.
package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
)

var (
	// ErrWaitNotFound reports an unknown token, or a token looked up under
	// the wrong tenant. Deliberately the same error for both: distinguishing
	// them would let a caller probe which executions exist in other tenants.
	// Spelled like engine.ErrWaitNotFound so the refusal reads the same
	// whichever layer answers.
	ErrWaitNotFound = errors.New("approval request was not found")
	// ErrWaitConsumed reports a second call on a single-use token. Spelled
	// like engine.ErrWaitConsumed.
	ErrWaitConsumed = errors.New("approval request was already answered")
	// ErrWaitCancelled is ErrWaitConsumed for a wait that nobody answered: its run was
	// cancelled.
	ErrWaitCancelled error = cancelledWait{}
	// ErrRunCancelled reports that a run was cancelled before it could wait.
	ErrRunCancelled = errors.New("the execution was cancelled")
	// ErrWaitExpired reports a resume past the ticket's deadline. Spelled
	// like engine.ErrWaitExpired.
	ErrWaitExpired = errors.New("approval request has expired")
)

type cancelledWait struct{}

func (cancelledWait) Error() string        { return "the run was cancelled, so nothing waits for an answer" }
func (cancelledWait) Is(target error) bool { return target == ErrWaitConsumed }

// Wait outcomes recorded when a wait is consumed.
const (
	// WaitOutcomeResumed marks a wait that continued its execution, by HTTP
	// resume or by the sweeper re-queuing an expired timer.
	WaitOutcomeResumed = "resumed"
	// WaitOutcomeExpired marks a wait the sweeper failed because its deadline
	// passed on a mode with nobody left to answer it.
	WaitOutcomeExpired = "expired"
	// WaitOutcomeCancelled marks a wait whose execution was cancelled while
	// it waited. Settled with the run so the sweeper stops listing it and the
	// token is refused (ErrWaitCancelled) rather than resuming a cancelled run.
	WaitOutcomeCancelled = "cancelled"
)

// WaitExpiredCode names the failure a wait past its deadline becomes. A code
// rather than a message so the next node — or the reader of the trace — can
// branch on it instead of parsing prose.
const WaitExpiredCode = "wait.expired"

// executionWaitModel is one suspended execution awaiting resume. The integer
// key is a deliberate break from the text IDs everywhere else: the resume
// path needs the latest consumed wait for an execution, and an
// auto-increment key orders that query deterministically where ordered
// timestamps can tie.
type executionWaitModel struct {
	ID          uint   `gorm:"primaryKey;autoIncrement"`
	TenantID    string `gorm:"not null;size:64;index:idx_execution_waits_execution,priority:1"`
	ExecutionID string `gorm:"not null;size:64;index:idx_execution_waits_execution,priority:2;index:idx_execution_waits_execution_id"`
	WorkflowID  string `gorm:"not null;size:64"`
	NodeID      string `gorm:"not null;size:64"`
	Mode        string `gorm:"not null;size:32"`
	// TokenHash is SHA-256 of the resume token, hex-encoded: the indexed
	// lookup key, so a caller holding only the token finds its row.
	TokenHash string `gorm:"not null;size:64;uniqueIndex:uidx_execution_waits_token"`
	// ResumeToken is the bearer token itself, so the approval URL stays
	// retrievable after the suspending worker is long gone: only the hash
	// would make the link unrecoverable. Single-use and expiring, and
	// cleared the moment the wait is consumed, but treat a dump accordingly
	// — whoever holds a live row's token may answer the wait.
	ResumeToken string `gorm:"not null;size:64"`
	// Checkpoint is the runner's exact suspension state as raw JSON, stored
	// verbatim. Never redacted on the way in — redaction would corrupt the
	// resumed run — and never served: the info surface strips it.
	Checkpoint []byte `gorm:"not null"`
	// ResumeOutput is set when the wait is consumed: the suspending node's
	// output (an approval decision, a timer passthrough) that the resumed
	// run starts from. Null until then.
	ResumeOutput []byte
	// RunCount is how many node runs were persisted through this suspension.
	// The resumed segment offsets its sequences past them: without it a
	// second suspension would re-record sequence 1 and collide.
	RunCount  int       `gorm:"not null"`
	ExpiresAt time.Time `gorm:"not null;index:idx_execution_waits_expiry"`
	// No index tag: idx_execution_waits_open (000070) covers the sweeper and
	// the execution index the resume lookups, and an index declared only in a
	// tag would exist on a developer's machine and on nobody's server.
	ConsumedAt *time.Time
	Outcome    string         `gorm:"not null;size:32"`
	CreatedAt  time.Time      `gorm:"not null"`
	UpdatedAt  time.Time      `gorm:"not null"`
	Execution  executionModel `gorm:"foreignKey:ExecutionID;references:ID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT"`
}

func (executionWaitModel) TableName(namer schema.Namer) string {
	return namer.TableName("execution_waits")
}

// Wait is one durable suspension as the engine sees it.
type Wait struct {
	ID           uint
	TenantID     string
	ExecutionID  string
	WorkflowID   string
	NodeID       string
	Mode         string
	TokenHash    string
	ResumeToken  string
	Checkpoint   json.RawMessage
	ResumeOutput json.RawMessage
	// CheckpointBytes is how long the checkpoint is, where it was left out.
	CheckpointBytes int64
	RunCount        int
	ExpiresAt       time.Time
	ConsumedAt      *time.Time
	Outcome         string
	CreatedAt       time.Time
}

// TimedOut reports whether the wait was over at its limit and nobody answered it. An
// answer is refused from the limit on, and the sweep settles only from it on, so when
// the wait was consumed says which of the two consumed it.
func (wait Wait) TimedOut() bool {
	return wait.ConsumedAt != nil && !wait.ConsumedAt.Before(wait.ExpiresAt)
}

func waitFromModel(model executionWaitModel) Wait {
	return Wait{
		ID: model.ID, TenantID: model.TenantID, ExecutionID: model.ExecutionID,
		WorkflowID: model.WorkflowID, NodeID: model.NodeID, Mode: model.Mode,
		TokenHash: model.TokenHash, ResumeToken: model.ResumeToken,
		Checkpoint:   ownBytes(model.Checkpoint),
		ResumeOutput: ownBytes(model.ResumeOutput),
		RunCount:     model.RunCount,
		ExpiresAt:    model.ExpiresAt, ConsumedAt: model.ConsumedAt,
		Outcome: model.Outcome, CreatedAt: model.CreatedAt,
	}
}

// HashWaitToken renders a resume token as its lookup key. SHA-256, hex, like
// the API-key verifier: the row proves the caller held the token without
// holding anything that resumes on its own.
func HashWaitToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// SuspendWaitParams are the fields of one suspension.
type SuspendWaitParams struct {
	ExecutionID string
	// LeaseOwner must match the claim that ran the graph: only the worker
	// holding the lease may suspend it.
	LeaseOwner string
	WorkflowID string
	NodeID     string
	Mode       string
	// TokenHash is HashWaitToken of the bearer token the caller minted. The
	// token itself travels beside it in ResumeToken: the hash is the indexed
	// lookup, the token keeps the approval URL retrievable after suspend.
	TokenHash string
	// ResumeToken is that bearer token. Cleared when the wait is consumed.
	ResumeToken string
	// Checkpoint is the runner's suspension state. Stored verbatim, never
	// through payload().
	Checkpoint []byte
	// RunCount is how many node runs are already persisted for this
	// execution, so the resumed segment offsets its sequences past them.
	RunCount  int
	ExpiresAt time.Time
	// KeepDeliveriesUntil, when set, keeps every delivery claim that names
	// this execution until at least then. A chat finds the run that waits for
	// its next message through such a claim, so the claim has to outlast the
	// wait whether or not anybody was connected when the run paused.
	KeepDeliveriesUntil time.Time
	// EmptyWait is the answered wait this part of the run went on from, or zero for
	// none. Nobody goes on from its checkpoint any more once the new wait is stored.
	EmptyWait uint
	// EmptyTo is what is left in the place of that checkpoint for who opens the link of
	// the wait again, and nil where nobody can.
	EmptyTo []byte
	// StaticData is the workflow's static data as the run leaves it, nil when it
	// changed nothing. It is stored with the wait: the wait can be answered at
	// once, and the run then goes on elsewhere and reads it.
	StaticData json.RawMessage
}

// SuspendExecution parks a running execution as waiting: the wait row is
// inserted and the execution releases its lease in one transaction, so a
// crash between the two cannot leave a wait nobody owns or an execution that
// looks crashed while its checkpoint sits elsewhere.
func (store *GORMExecutionStore) SuspendExecution(ctx context.Context, tenant TenantScope, params SuspendWaitParams) (Wait, execution.Record, error) {
	if err := tenant.validate(); err != nil {
		return Wait{}, execution.Record{}, err
	}
	if params.ExecutionID == "" || params.LeaseOwner == "" {
		return Wait{}, execution.Record{}, fmt.Errorf("execution ID and lease owner are required")
	}
	if params.NodeID == "" || params.Mode == "" {
		return Wait{}, execution.Record{}, fmt.Errorf("suspending node and wait mode are required")
	}
	if params.TokenHash == "" || params.ResumeToken == "" {
		return Wait{}, execution.Record{}, fmt.Errorf("resume token and its hash are required")
	}
	if len(params.Checkpoint) == 0 {
		return Wait{}, execution.Record{}, fmt.Errorf("wait checkpoint is required")
	}
	if params.ExpiresAt.IsZero() {
		return Wait{}, execution.Record{}, fmt.Errorf("wait deadline is required")
	}
	store.readWaitAhead(ctx, params.EmptyWait)
	var wait executionWaitModel
	var suspended executionModel
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model executionModel
		if err := tx.Where("tenant_id = ? AND id = ?", tenant.ID, params.ExecutionID).First(&model).Error; err != nil {
			return mapNotFound(err, "execution")
		}
		held := model.LeaseOwner != "" && model.LeaseOwner == params.LeaseOwner
		if held && execution.Status(model.Status) == execution.StatusCancelling {
			return ErrRunCancelled
		}
		if execution.Status(model.Status) != execution.StatusRunning {
			return fmt.Errorf("cannot suspend execution %q in status %q", params.ExecutionID, model.Status)
		}
		if !held {
			return fmt.Errorf("cannot suspend execution %q without its lease", params.ExecutionID)
		}
		now := time.Now().UTC()
		wait = executionWaitModel{
			TenantID: tenant.ID, ExecutionID: params.ExecutionID, WorkflowID: model.WorkflowID,
			NodeID: params.NodeID, Mode: params.Mode, TokenHash: params.TokenHash,
			ResumeToken: params.ResumeToken,
			Checkpoint:  params.Checkpoint,
			RunCount:    params.RunCount,
			ExpiresAt:   params.ExpiresAt.UTC(),
			CreatedAt:   now, UpdatedAt: now,
		}
		if err := tx.Create(&wait).Error; err != nil {
			return fmt.Errorf("persist suspended wait: %w", err)
		}
		park := tx.Model(&executionModel{}).
			Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status = ?",
				tenant.ID, params.ExecutionID, params.LeaseOwner, string(execution.StatusRunning)).
			Updates(map[string]any{
				"status":           string(execution.StatusWaiting),
				"lease_owner":      "",
				"lease_expires_at": nil,
				// What came before is stored now and is not done again, so the
				// crashes it went through say nothing about what follows.
				"reclaim_count": 0,
			})
		if park.Error != nil {
			return fmt.Errorf("park execution as waiting: %w", park.Error)
		}
		if park.RowsAffected != 1 {
			// On PostgreSQL another worker can take the run over between the read
			// above and this write. The run is that worker's now, with the wait it
			// goes on from. Or it was cancelled in between.
			var cancelled int64
			if err := tx.Model(&executionModel{}).Where("tenant_id = ? AND id = ? AND lease_owner = ? AND status = ?",
				tenant.ID, params.ExecutionID, params.LeaseOwner, string(execution.StatusCancelling)).Count(&cancelled).Error; err != nil {
				return fmt.Errorf("read an execution that does not wait: %w", err)
			}
			if cancelled == 1 {
				return ErrRunCancelled
			}
			return fmt.Errorf("cannot suspend execution %q without its lease", params.ExecutionID)
		}
		if err := emptyWait(tx, tenant.ID, params.ExecutionID, params.EmptyWait, params.EmptyTo); err != nil {
			return err
		}
		if err := keepDeliveries(tx, tenant.ID, params.ExecutionID, params.KeepDeliveriesUntil); err != nil {
			return err
		}
		if params.StaticData != nil {
			if err := saveStaticData(tx, tenant.ID, model.WorkflowID, params.StaticData); err != nil {
				return err
			}
		}
		model.Status = string(execution.StatusWaiting)
		model.LeaseOwner = ""
		model.LeaseExpiresAt = nil
		suspended = model
		return nil
	})
	if err != nil {
		return Wait{}, execution.Record{}, err
	}
	return waitFromModel(wait), executionFromModel(suspended), nil
}

// emptyWait takes the run's data out of an answered wait whose run waits again. Every
// checkpoint holds all of its run, so a loop that waits once a round would leave as
// many copies of it as it has rounds. Until the next wait is stored the run goes on
// from this one, so it belongs in that transaction, after the lease was found to hold.
// left is what stays in the checkpoint's place. The answer stays with it.
func emptyWait(tx *gorm.DB, tenantID, executionID string, waitID uint, left []byte) error {
	if waitID == 0 {
		return nil
	}
	columns := map[string]any{"checkpoint": []byte{}, "resume_output": nil}
	if len(left) > 0 {
		columns = map[string]any{"checkpoint": left}
	}
	if err := tx.Model(&executionWaitModel{}).
		Where("id = ? AND tenant_id = ? AND execution_id = ? AND consumed_at IS NOT NULL", waitID, tenantID, executionID).
		UpdateColumns(columns).Error; err != nil {
		return fmt.Errorf("empty the wait before: %w", err)
	}
	return nil
}

// endWait takes the run's data, and the answer, out of the last wait of a run that is over.
func endWait(tx *gorm.DB, tenantID, executionID string, wait execution.EndedWait) error {
	if wait.ID == 0 {
		return nil
	}
	left := wait.Left
	if left == nil {
		left = []byte{}
	}
	if err := tx.Model(&executionWaitModel{}).
		Where("id = ? AND tenant_id = ? AND execution_id = ? AND consumed_at IS NOT NULL", wait.ID, tenantID, executionID).
		UpdateColumns(map[string]any{"checkpoint": left, "resume_output": nil}).Error; err != nil {
		return fmt.Errorf("empty the last wait: %w", err)
	}
	return nil
}

// FindEndedWait returns the last wait of a run that is over, without its checkpoint,
// which it says the length of. ErrNotFound says that the run goes on, or never waited.
func (store *GORMExecutionStore) FindEndedWait(ctx context.Context, tenant TenantScope, executionID string) (Wait, error) {
	if err := tenant.validate(); err != nil {
		return Wait{}, err
	}
	var model executionWaitModel
	db := store.db.WithContext(ctx)
	if err := db.Omit("checkpoint", "resume_output").
		Where("tenant_id = ? AND execution_id = ? AND consumed_at IS NOT NULL", tenant.ID, executionID).
		Where("EXISTS (?)", db.Model(&executionModel{}).Select("1").Where("tenant_id = ? AND id = ? AND finished_at IS NOT NULL", tenant.ID, executionID)).
		Order("id DESC").First(&model).Error; err != nil {
		return Wait{}, mapNotFound(err, "suspended wait")
	}
	wait := waitFromModel(model)
	var err error
	wait.CheckpointBytes, err = store.WaitCheckpointBytes(ctx, wait.ID)
	return wait, err
}

// EndWait takes the run's data out of the wait that FindEndedWait found. A run that ends
// with its last wait at hand does so itself (see execution.Record.LastWait).
func (store *GORMExecutionStore) EndWait(ctx context.Context, tenant TenantScope, executionID string, wait execution.EndedWait) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	store.readWaitAhead(ctx, wait.ID)
	return endWait(store.db.WithContext(ctx), tenant.ID, executionID, wait)
}

// readWaitAhead reads what emptyWait and endWait will read, before SQLite's one writer is held.
// It only saves time, and a run has most of it in the cache from going on just before, so
// it does not wait for the clean-ups that read.
func (store *GORMExecutionStore) readWaitAhead(ctx context.Context, waitID uint) {
	if waitID == 0 || store.db.Name() != "sqlite" {
		return
	}
	select {
	case readingAhead <- struct{}{}:
		defer func() { <-readingAhead }()
	default:
		return
	}
	_ = readPages(store.db.WithContext(ctx).Model(&executionWaitModel{}).
		Where("id = ? AND LENGTH(checkpoint) > ?", waitID, sqlitePage), "created_at")
}

// keepDeliveries lengthens the delivery claims naming an execution to until,
// never shortens one, and does nothing for a zero until. In the suspension's
// own transaction, on whichever worker suspends: the claims are rows of the
// same database, so the process that took them need not take part.
func keepDeliveries(tx *gorm.DB, tenantID, executionID string, until time.Time) error {
	if until.IsZero() {
		return nil
	}
	if err := tx.Model(&webhookDeliveryModel{}).
		Where("tenant_id = ? AND execution_id = ? AND expires_at < ?", tenantID, executionID, until.UTC()).
		Update("expires_at", until.UTC()).Error; err != nil {
		return fmt.Errorf("keep the delivery claims of a suspended execution: %w", err)
	}
	return nil
}

// FindWaitByToken loads a wait by its token hash for the info surface. The
// caller strips the checkpoint before responding: it is run data, and the
// info call is answered to whoever holds the token link. The answer it was given
// stays in the database, since it can be large and nobody here looks at it.
func (store *GORMExecutionStore) FindWaitByToken(ctx context.Context, tokenHash string) (Wait, error) {
	if tokenHash == "" {
		return Wait{}, ErrWaitNotFound
	}
	var model executionWaitModel
	if err := store.db.WithContext(ctx).Omit("checkpoint", "resume_output").Where("token_hash = ?", tokenHash).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Wait{}, ErrWaitNotFound
		}
		return Wait{}, fmt.Errorf("lookup suspended wait: %w", err)
	}
	return store.withSmallCheckpoint(ctx, waitFromModel(model))
}

// FindActiveWait returns the unconsumed wait holding an execution, if any.
// The read surface uses it to enrich a waiting execution with its resume
// link; the checkpoint travels only on the resume path, never here.
func (store *GORMExecutionStore) FindActiveWait(ctx context.Context, tenant TenantScope, executionID string) (Wait, error) {
	if err := tenant.validate(); err != nil {
		return Wait{}, err
	}
	if executionID == "" {
		return Wait{}, fmt.Errorf("execution ID is required")
	}
	var model executionWaitModel
	if err := store.db.WithContext(ctx).Omit("checkpoint").
		Where("tenant_id = ? AND execution_id = ? AND consumed_at IS NULL", tenant.ID, executionID).
		Order("id DESC").First(&model).Error; err != nil {
		return Wait{}, mapNotFound(err, "suspended wait")
	}
	return store.withSmallCheckpoint(ctx, waitFromModel(model))
}

// smallCheckpoint is up to where a checkpoint comes with its wait.
const smallCheckpoint = 1 << 20

// withSmallCheckpoint reads the checkpoint of a wait, unless it is large. Those
// who look at a wait do so every second, and the data of a large run is not
// read that often: CheckpointBytes says that it was left out (see
// WaitCheckpoint).
func (store *GORMExecutionStore) withSmallCheckpoint(ctx context.Context, wait Wait) (Wait, error) {
	var read struct {
		Size       int64
		Checkpoint []byte
	}
	found := store.db.WithContext(ctx).Model(&executionWaitModel{}).
		Select("LENGTH(checkpoint) AS size, CASE WHEN LENGTH(checkpoint) <= ? THEN checkpoint END AS checkpoint", smallCheckpoint).
		Where("id = ?", wait.ID).Limit(1).Scan(&read)
	if found.Error != nil {
		return Wait{}, fmt.Errorf("read wait checkpoint: %w", found.Error)
	}
	if found.RowsAffected == 0 {
		return Wait{}, ErrWaitNotFound
	}
	if wait.Checkpoint = ownBytes(read.Checkpoint); len(wait.Checkpoint) == 0 {
		wait.CheckpointBytes = read.Size
	}
	return wait, nil
}

// FindLastWaitOfMode returns the latest wait of one mode an execution made,
// consumed or not, without its checkpoint and resume output: it answers how
// the wait ended, not what the run held.
func (store *GORMExecutionStore) FindLastWaitOfMode(ctx context.Context, tenant TenantScope, executionID, mode string) (Wait, error) {
	if err := tenant.validate(); err != nil {
		return Wait{}, err
	}
	if executionID == "" || mode == "" {
		return Wait{}, fmt.Errorf("execution ID and wait mode are required")
	}
	var model executionWaitModel
	if err := store.db.WithContext(ctx).Omit("checkpoint", "resume_output").
		Where("tenant_id = ? AND execution_id = ? AND mode = ?", tenant.ID, executionID, mode).
		Order("id DESC").First(&model).Error; err != nil {
		return Wait{}, mapNotFound(err, "suspended wait")
	}
	return waitFromModel(model), nil
}

// ResumeWait consumes one token and re-queues its execution in a single
// transaction. The checks refuse without consuming — an embed-denied,
// already-answered, or expired call never marks anything — so each refusal
// is stable: asking again gets the same answer, not the next error in the
// list. CallerTenant is the caller's tenant when one is known; empty is the
// public bearer link, which carries no identity beyond the token itself.
func (store *GORMExecutionStore) ResumeWait(ctx context.Context, callerTenant, tokenHash string, resumeOutput json.RawMessage, now time.Time) (Wait, execution.Record, error) {
	if tokenHash == "" {
		return Wait{}, execution.Record{}, ErrWaitNotFound
	}
	var wait executionWaitModel
	var queued executionModel
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit("checkpoint", "resume_output").Where("token_hash = ?", tokenHash).First(&wait).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWaitNotFound
			}
			return fmt.Errorf("lookup suspended wait: %w", err)
		}
		if callerTenant != "" && wait.TenantID != callerTenant {
			return ErrWaitNotFound
		}
		if !now.Before(wait.ExpiresAt) && wait.ConsumedAt == nil || waitFromModel(wait).TimedOut() {
			return ErrWaitExpired
		}
		if wait.ConsumedAt != nil {
			if wait.Outcome == WaitOutcomeCancelled {
				return ErrWaitCancelled
			}
			return ErrWaitConsumed
		}
		var model executionModel
		if err := tx.Where("tenant_id = ? AND id = ?", wait.TenantID, wait.ExecutionID).First(&model).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWaitConsumed
			}
			return fmt.Errorf("lookup waiting execution: %w", err)
		}
		if execution.Status(model.Status) != execution.StatusWaiting {
			return ErrWaitConsumed
		}
		consumed := now.UTC()
		output := append([]byte(nil), resumeOutput...)
		rewritten, err := rewriting(tx, wait.ID)
		if err != nil {
			return err
		}
		defer rewritten()
		// The run before its wait, as cancelWaiting takes them: the other way round PostgreSQL
		// ends one of an answer and a cancel that come together as a deadlock.
		requeue := tx.Model(&executionModel{}).
			Where("tenant_id = ? AND id = ? AND status = ?", wait.TenantID, wait.ExecutionID, string(execution.StatusWaiting)).
			Updates(map[string]any{
				"status":           string(execution.StatusQueued),
				"lease_owner":      "",
				"lease_expires_at": nil,
			})
		if requeue.Error != nil {
			return fmt.Errorf("re-queue waiting execution: %w", requeue.Error)
		}
		if requeue.RowsAffected != 1 {
			// The execution left waiting (cancelled, or settled by the
			// sweeper) after it was read: nothing is left to resume.
			return settledAs(tx, wait.ID)
		}
		// The reads above saw the wait unconsumed, but on PostgreSQL another
		// answer can commit between them and this write; the condition then
		// matches nothing. Only the call whose write took the wait resumes
		// it, and every other call is told it was already answered, rather
		// than both recording an answer and only one being used.
		consume := tx.Model(&executionWaitModel{}).Where("id = ? AND consumed_at IS NULL", wait.ID).
			Updates(map[string]any{
				"consumed_at": &consumed, "outcome": WaitOutcomeResumed,
				"resume_output": output, "resume_token": "", "updated_at": consumed,
			})
		if consume.Error != nil {
			return fmt.Errorf("consume suspended wait: %w", consume.Error)
		}
		if consume.RowsAffected != 1 {
			return ErrWaitConsumed
		}
		wait.ConsumedAt = &consumed
		wait.Outcome = WaitOutcomeResumed
		wait.ResumeOutput = output
		wait.ResumeToken = ""
		model.Status = string(execution.StatusQueued)
		model.LeaseOwner = ""
		model.LeaseExpiresAt = nil
		queued = model
		return nil
	})
	if err != nil {
		return Wait{}, execution.Record{}, err
	}
	store.wakes.executionQueued(store.db, queued.TenantID, queued.ID)
	return waitFromModel(wait), executionFromModel(queued), nil
}

// settledAs is the refusal of an answer that came second.
func settledAs(tx *gorm.DB, waitID uint) error {
	var outcome string
	if err := tx.Model(&executionWaitModel{}).Select("COALESCE(outcome, '')").Where("id = ?", waitID).Scan(&outcome).Error; err != nil {
		return fmt.Errorf("read a settled wait: %w", err)
	}
	if outcome == WaitOutcomeCancelled {
		return ErrWaitCancelled
	}
	return ErrWaitConsumed
}

// ExpiredResolution tells the sweeper what a wait past its deadline becomes:
// a wait whose deadline is its resume continues, everything else fails by
// name.
type ExpiredResolution struct {
	// Requeue continues the execution instead of failing it. Timer modes, and
	// a chat wait with a limit of its own, use this: their deadline is the
	// resume, not the end.
	Requeue bool
	// ResumeOutput continues a re-queued wait. The service synthesizes it
	// (a timer passthrough); ignored unless Requeue is set.
	ResumeOutput json.RawMessage
	// FailCode names the failure when the wait does not re-queue. Empty
	// keeps WaitExpiredCode.
	FailCode string
	// FailMessage says why, and that the deadline passed when it is empty.
	FailMessage string
	// Left is what stays of the checkpoint when the run fails, and nil to leave it.
	Left []byte
}

// SettleExpiredWait consumes one expired wait the sweeper reaped, either
// re-queuing its execution or failing it by name, in one transaction. A wait
// another call already consumed reports ErrWaitConsumed so the sweeper moves
// on rather than failing an execution twice.
func (store *GORMExecutionStore) SettleExpiredWait(ctx context.Context, waitID uint, resolution ExpiredResolution, now time.Time) (Wait, execution.Record, error) {
	if waitID == 0 {
		return Wait{}, execution.Record{}, fmt.Errorf("wait ID is required")
	}
	var wait executionWaitModel
	var settled executionModel
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit("checkpoint").Where("id = ?", waitID).First(&wait).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWaitNotFound
			}
			return fmt.Errorf("lookup suspended wait: %w", err)
		}
		if wait.ConsumedAt != nil {
			return ErrWaitConsumed
		}
		if now.Before(wait.ExpiresAt) {
			return fmt.Errorf("wait %d has not expired", waitID)
		}
		var model executionModel
		if err := tx.Where("tenant_id = ? AND id = ?", wait.TenantID, wait.ExecutionID).First(&model).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrWaitConsumed
			}
			return fmt.Errorf("lookup waiting execution: %w", err)
		}
		if execution.Status(model.Status) != execution.StatusWaiting {
			return ErrWaitConsumed
		}
		rewritten, err := rewriting(tx, wait.ID)
		if err != nil {
			return err
		}
		defer rewritten()
		consumed := now.UTC()
		if resolution.Requeue {
			output := append([]byte(nil), resolution.ResumeOutput...)
			requeue := tx.Model(&executionModel{}).
				Where("tenant_id = ? AND id = ? AND status = ?", wait.TenantID, wait.ExecutionID, string(execution.StatusWaiting)).
				Updates(map[string]any{
					"status":           string(execution.StatusQueued),
					"lease_owner":      "",
					"lease_expires_at": nil,
				})
			if requeue.Error != nil {
				return fmt.Errorf("re-queue expired timer wait: %w", requeue.Error)
			}
			if requeue.RowsAffected != 1 {
				return ErrWaitConsumed
			}
			consume := tx.Model(&executionWaitModel{}).Where("id = ? AND consumed_at IS NULL", wait.ID).
				Updates(map[string]any{
					"consumed_at": &consumed, "outcome": WaitOutcomeResumed,
					"resume_output": output, "resume_token": "", "updated_at": consumed,
				})
			if consume.Error != nil {
				return fmt.Errorf("consume expired timer wait: %w", consume.Error)
			}
			if consume.RowsAffected != 1 {
				// An answer took the wait after it was read.
				return ErrWaitConsumed
			}
			wait.ConsumedAt = &consumed
			wait.Outcome = WaitOutcomeResumed
			wait.ResumeOutput = output
			wait.ResumeToken = ""
			model.Status = string(execution.StatusQueued)
			model.LeaseOwner = ""
			model.LeaseExpiresAt = nil
			settled = model
			return nil
		}
		code := resolution.FailCode
		if code == "" {
			code = WaitExpiredCode
		}
		message := resolution.FailMessage
		if message == "" {
			message = fmt.Sprintf("node %q was still waiting when its deadline passed", wait.NodeID)
		}
		said, err := json.Marshal(map[string]string{"code": code, "message": message})
		if err != nil {
			return fmt.Errorf("wait expiry error: %w", err)
		}
		failure, err := payload(said)
		if err != nil {
			return fmt.Errorf("wait expiry error: %w", err)
		}
		finished := now.UTC()
		failed := tx.Model(&executionModel{}).
			Where("tenant_id = ? AND id = ? AND status = ?", wait.TenantID, wait.ExecutionID, string(execution.StatusWaiting)).
			Updates(map[string]any{
				"status": string(execution.StatusFailed), "error": failure,
				"finished_at": &finished, "lease_owner": "", "lease_expires_at": nil,
			})
		if failed.Error != nil {
			return fmt.Errorf("fail expired wait: %w", failed.Error)
		}
		if failed.RowsAffected != 1 {
			return ErrWaitConsumed
		}
		spent := map[string]any{
			"consumed_at": &consumed, "outcome": WaitOutcomeExpired,
			"resume_token": "", "updated_at": consumed,
		}
		if resolution.Left != nil {
			spent["checkpoint"] = resolution.Left
		}
		expire := tx.Model(&executionWaitModel{}).Where("id = ? AND consumed_at IS NULL", wait.ID).Updates(spent)
		if expire.Error != nil {
			return fmt.Errorf("consume expired wait: %w", expire.Error)
		}
		if expire.RowsAffected != 1 {
			// An answer took the wait after it was read: it is not failed.
			return ErrWaitConsumed
		}
		if failed.RowsAffected > 0 {
			if err := enqueueExecutionOutcome(tx, store.outboxRouter(), wait.TenantID, wait.ExecutionID, finished); err != nil {
				return err
			}
			if err := recordUsage(tx, wait.TenantID, wait.ExecutionID); err != nil {
				return err
			}
		}
		wait.ConsumedAt = &consumed
		wait.Outcome = WaitOutcomeExpired
		wait.ResumeToken = ""
		wait.UpdatedAt = consumed
		model.Status = string(execution.StatusFailed)
		model.Error = failure
		model.FinishedAt = &finished
		model.LeaseOwner = ""
		model.LeaseExpiresAt = nil
		settled = model
		return nil
	})
	if err != nil {
		return Wait{}, execution.Record{}, err
	}
	if execution.Status(settled.Status) == execution.StatusQueued {
		store.wakes.executionQueued(store.db, settled.TenantID, settled.ID)
	}
	return waitFromModel(wait), executionFromModel(settled), nil
}

// LoadResumeState returns the latest consumed wait that continued an
// execution, which is the checkpoint a claimed re-queued run resumes from.
// A fresh execution has no wait rows and reports ErrNotFound: the claim path
// runs this once per claim, and not-found simply means a fresh run.
//
// The checkpoint itself, which may be a good part of what the server has, is
// left to WaitCheckpoint; the wait says how long it is.
func (store *GORMExecutionStore) LoadResumeState(ctx context.Context, tenant TenantScope, executionID string) (Wait, error) {
	if err := tenant.validate(); err != nil {
		return Wait{}, err
	}
	if executionID == "" {
		return Wait{}, fmt.Errorf("execution ID is required")
	}
	var model executionWaitModel
	if err := resumedWait(store.db.WithContext(ctx), tenant.ID, executionID).Omit("checkpoint").First(&model).Error; err != nil {
		return Wait{}, mapNotFound(err, "suspended wait")
	}
	wait := waitFromModel(model)
	var err error
	wait.CheckpointBytes, err = store.WaitCheckpointBytes(ctx, wait.ID)
	return wait, err
}

// resumedWait selects the waits that continued an execution, the latest first.
func resumedWait(db *gorm.DB, tenantID, executionID string) *gorm.DB {
	return db.Model(&executionWaitModel{}).
		Where("tenant_id = ? AND execution_id = ? AND consumed_at IS NOT NULL AND outcome = ?", tenantID, executionID, WaitOutcomeResumed).
		Order("id DESC")
}

// defaultExpiredWaitPage is how many waits are listed at once.
const defaultExpiredWaitPage = 100

// ListExpiredWaits returns unconsumed waits past their deadline, oldest
// deadline first, for the sweeper to settle. after is the last of the ones it had
// before, or nothing. Internal: no tenant scope, the sweeper settles every tenant's
// expired waits on its period.
//
// They come with what is needed to settle them. The checkpoint is not in that: it
// holds all the data of a run, and the sweeper reads one at a time (see
// WaitCheckpoint). Nor is what the row has behind it, since SQLite reads through the
// whole checkpoint to get there. The deadline is, but comes from the index.
func (store *GORMExecutionStore) ListExpiredWaits(ctx context.Context, now time.Time, after Wait, limit int) ([]Wait, error) {
	if limit <= 0 {
		limit = defaultExpiredWaitPage
	}
	var models []executionWaitModel
	if err := expiredWaits(store.db.WithContext(ctx), now, after, limit).Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list expired waits: %w", err)
	}
	waits := make([]Wait, 0, len(models))
	for _, model := range models {
		waits = append(waits, waitFromModel(model))
	}
	return waits, nil
}

func expiredWaits(db *gorm.DB, now time.Time, after Wait, limit int) *gorm.DB {
	query := db.Model(&executionWaitModel{}).
		Select("id", "tenant_id", "execution_id", "workflow_id", "node_id", "mode", "expires_at").
		Where("consumed_at IS NULL AND expires_at <= ?", now.UTC())
	if after.ID != 0 {
		query = query.Where("(expires_at > ? OR (expires_at = ? AND id > ?))", after.ExpiresAt.UTC(), after.ExpiresAt.UTC(), after.ID)
	}
	return query.Order("expires_at ASC, id ASC").Limit(limit)
}

// rewriting makes room for an update of a wait. SQLite writes a row whole
// whatever changes in it, a checkpoint of many megabytes included, which it
// holds twice meanwhile.
func rewriting(tx *gorm.DB, waitID uint) (done func(), err error) {
	if tx.Name() != "sqlite" {
		return func() {}, nil
	}
	size, err := checkpointBytes(tx, waitID)
	if err != nil {
		return nil, err
	}
	return runmemory.Elsewhere(2 * size), nil
}

// WaitCheckpointBytes is how long the checkpoint of one wait is.
func (store *GORMExecutionStore) WaitCheckpointBytes(ctx context.Context, waitID uint) (int64, error) {
	return checkpointBytes(store.db.WithContext(ctx), waitID)
}

func checkpointBytes(db *gorm.DB, waitID uint) (int64, error) {
	var size int64
	if err := db.Model(&executionWaitModel{}).Select("LENGTH(checkpoint)").Where("id = ?", waitID).Row().Scan(&size); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrWaitNotFound
		}
		return 0, fmt.Errorf("measure wait checkpoint: %w", err)
	}
	return size, nil
}

// WaitCheckpoint reads the checkpoint of one wait. Internal, as
// ListExpiredWaits is.
func (store *GORMExecutionStore) WaitCheckpoint(ctx context.Context, waitID uint) (json.RawMessage, error) {
	var model executionWaitModel
	if err := store.db.WithContext(ctx).Select("id", "checkpoint").Where("id = ?", waitID).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrWaitNotFound
		}
		return nil, fmt.Errorf("read wait checkpoint: %w", err)
	}
	return ownBytes(model.Checkpoint), nil
}
