package repository

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// DefaultVersionPageSize and MaxVersionPageSize bound a history listing so a
// client cannot ask for an unbounded scan of a workflow somebody has been
// saving for a year.
const (
	DefaultVersionPageSize = 25
	MaxVersionPageSize     = 100
)

// VersionFilter narrows a workflow history listing. The zero value returns the
// newest page.
type VersionFilter struct {
	Limit int
	// Cursor continues a previous listing. It is opaque to callers; only
	// ListVersions may construct one.
	Cursor string
}

// VersionPage is one page of history summaries, newest first.
type VersionPage struct {
	Versions   []workflow.VersionSummary
	NextCursor string
}

// actorContextKey carries the identity a write should be attributed to.
type actorContextKey struct{}

// The kinds an audit row records. They name the authentication path rather
// than a role, because that is the fact the row can be trusted to carry: a
// person signed in, an API key presented itself, or an embed session minted by
// a host acted. An embed actor's label and ID are what the host asserted when
// it minted the session; KilasFlow signed them but never verified them.
const (
	ActorKindUser  = "user"
	ActorKindKey   = "key"
	ActorKindEmbed = "embed"
	// ActorKindWorkflow is a run of a workflow that changed another workflow,
	// or itself, through the KilasFlow node. Its label names the workflow and
	// the execution; no person or key stands behind it but the tenant's own.
	ActorKindWorkflow = "workflow"
)

// Actor is the identity a workflow write is attributed to.
//
// Every field is optional on purpose. An installation with authentication
// disabled resolves no principal at all, and a write with no actor is recorded
// as having none: an audit trail that names whoever was convenient is worth
// less than one that says nothing rather than a name nobody chose.
type Actor struct {
	// Kind is ActorKindUser for a signed-in person and ActorKindKey for an API
	// key. Empty means the caller was not identified.
	Kind string
	// Label is the person's email or the key's name.
	Label string
	// KeyID is the key's identifier. It is empty for a session, which has no
	// key, and it is what still names the actor when two keys share a label.
	KeyID string
	// ID is the host's own identifier for the user an embed session acts for.
	// It is empty for every other kind, and never doubles as KeyID.
	ID string
	// Meta is what the caller reported using to make the write, today the
	// skills an agent listed in X-KilasFlow-Skills-Used. It is stored as JSON
	// on the revision the write creates, on the publish event it appends, and
	// on the credential audit row it leaves.
	Meta []string
}

// empty reports whether anything at all is known about the caller.
func (actor Actor) empty() bool {
	return actor.Kind == "" && actor.Label == "" && actor.KeyID == "" && actor.ID == "" && len(actor.Meta) == 0
}

// WithActor tags a context with the identity responsible for a write.
//
// It is a context value rather than a parameter on every method because the
// actor is a property of the request, not of the operation: the API sets it
// once at the boundary, and the append paths read it, instead of every
// signature between them carrying a parameter that most callers would pass
// empty.
func WithActor(ctx context.Context, actor Actor) context.Context {
	if actor.empty() {
		return ctx
	}
	return context.WithValue(ctx, actorContextKey{}, actor)
}

// ActorFrom returns the identity a write is attributed to, or the zero Actor
// when the caller is genuinely unknown.
func ActorFrom(ctx context.Context) Actor {
	actor, _ := ctx.Value(actorContextKey{}).(Actor)
	return actor
}

// RetentionPolicy bounds how much version history survives.
//
// Both zero values mean keep everything, which is deliberately what an
// installation that has never configured retention gets: an upgrade must never
// silently delete a customer's history.
type RetentionPolicy struct {
	// MaxAge drops versions older than this. Zero keeps every age.
	MaxAge time.Duration
	// MaxVersions keeps only the newest N revisions. Zero keeps every count.
	MaxVersions int
}

func (policy RetentionPolicy) prunes() bool {
	return policy.MaxAge > 0 || policy.MaxVersions > 0
}

// ListVersions returns one page of a workflow's history, newest first.
//
// Pagination is keyset rather than offset based, on revision alone: revision is
// unique within a workflow and strictly increasing, so it orders the history
// exactly and a save landing mid-page cannot shift a row onto a page the caller
// already read.
func (store *GORMWorkflowStore) ListVersions(ctx context.Context, tenant TenantScope, workflowID string, filter VersionFilter) (VersionPage, error) {
	if err := tenant.validate(); err != nil {
		return VersionPage{}, err
	}
	// The workflow is read first so an unknown ID is a 404 rather than an empty
	// page, which would look to a caller like a workflow with no history.
	model, err := store.findWorkflow(ctx, tenant, workflowID)
	if err != nil {
		return VersionPage{}, err
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultVersionPageSize
	}
	if limit > MaxVersionPageSize {
		limit = MaxVersionPageSize
	}

	query := store.db.WithContext(ctx).Model(&workflowVersionModel{}).
		Where("tenant_id = ? AND workflow_id = ?", tenant.ID, workflowID)
	if filter.Cursor != "" {
		revision, err := decodeVersionCursor(filter.Cursor)
		if err != nil {
			return VersionPage{}, err
		}
		query = query.Where("revision < ?", revision)
	}

	// Read one extra row to learn whether another page exists without a second
	// COUNT over the same predicate.
	var models []workflowVersionModel
	if err := query.Order("revision DESC").Limit(limit + 1).Find(&models).Error; err != nil {
		return VersionPage{}, fmt.Errorf("list workflow versions: %w", err)
	}

	page := VersionPage{Versions: make([]workflow.VersionSummary, 0, limit)}
	if len(models) > limit {
		page.NextCursor = encodeVersionCursor(models[limit-1].Revision)
		models = models[:limit]
	}
	published := ""
	if model.ActiveVersionID != nil {
		published = *model.ActiveVersionID
	}
	for _, version := range models {
		page.Versions = append(page.Versions, versionSummary(version, model.LatestRevision, published))
	}
	return page, nil
}

func versionSummary(model workflowVersionModel, latestRevision int, publishedID string) workflow.VersionSummary {
	summary := workflow.VersionSummary{
		ID: model.ID, WorkflowID: model.WorkflowID, Revision: model.Revision,
		SchemaVersion: model.SchemaVersion, CreatedAt: model.CreatedAt,
		Draft:     model.Revision == latestRevision,
		Published: publishedID != "" && model.ID == publishedID,
	}
	if model.Label != nil {
		summary.Label = *model.Label
	}
	if model.CreatedBy != nil {
		summary.CreatedBy = *model.CreatedBy
	}
	if model.ActorKind != nil {
		summary.ActorKind = *model.ActorKind
	}
	if model.ActorLabel != nil {
		summary.ActorLabel = *model.ActorLabel
	}
	if model.ActorKeyID != nil {
		summary.ActorKeyID = *model.ActorKeyID
	}
	if model.ActorID != nil {
		summary.ActorID = *model.ActorID
	}
	summary.ActorMeta = decodeActorMeta(model.ActorMeta)
	return summary
}

func encodeVersionCursor(revision int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(revision)))
}

func decodeVersionCursor(cursor string) (int, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, fmt.Errorf("%w: workflow version cursor is malformed", ErrInvalidCursor)
	}
	revision, err := strconv.Atoi(string(decoded))
	if err != nil {
		return 0, fmt.Errorf("%w: workflow version cursor is malformed", ErrInvalidCursor)
	}
	return revision, nil
}

// RestoreVersion appends a new revision carrying an older snapshot's document.
//
// History is append-only: the snapshot restored from stays in the list exactly
// as it was, and nothing rewrites a row. The read and the append share one
// transaction so a concurrent save cannot interleave and leave a revision whose
// document nobody asked for.
func (store *GORMWorkflowStore) RestoreVersion(ctx context.Context, tenant TenantScope, workflowID, versionID, reason string) (workflow.StoredWorkflow, error) {
	if err := tenant.validate(); err != nil {
		return workflow.StoredWorkflow{}, err
	}
	if workflowID == "" || versionID == "" {
		return workflow.StoredWorkflow{}, fmt.Errorf("workflow ID and version ID are required")
	}

	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model workflowModel
		if err := ofProduction(tx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).
			First(&model).Error; err != nil {
			return mapNotFound(err, "workflow")
		}
		source, err := lockedVersion(tx, tenant, model, versionID)
		if err != nil {
			return err
		}
		// The stored bytes are reused verbatim rather than re-marshalled from a
		// decoded document, so a restore is byte-identical to what was saved
		// even if the document struct has since gained a field.
		restored, err := versionFromModel(source)
		if err != nil {
			return err
		}
		label := fmt.Sprintf("Restored from revision %d", source.Revision)
		version, err := appendVersion(tx, tenant, model, source.Definition, source.DefaultsVersion, restored.Document, nil, &label, ActorFrom(ctx))
		if err != nil {
			return err
		}
		if err := tx.Model(&workflowModel{}).
			Where("tenant_id = ? AND id = ?", tenant.ID, model.ID).
			Updates(map[string]any{"name": restored.Document.Name, "latest_revision": version.Revision}).Error; err != nil {
			return fmt.Errorf("update workflow: %w", err)
		}
		// The restored revision brings its tags back, as it brings back its name.
		if err := replaceWorkflowTags(tx, tenant.ID, model.ID, restored.Document.Tags); err != nil {
			return err
		}
		if _, err := prunePolicy(tx, tenant, model.ID, RetentionPolicy{MaxVersions: store.retention.MaxVersions}); err != nil {
			return err
		}
		return appendPublishEvent(tx, tenant, model.ID, source.ID, workflow.PublishActionRestored, ActorFrom(ctx), reason)
	})
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	return store.Get(ctx, tenant, workflowID)
}

// appendVersion writes the next revision of a workflow inside the caller's
// transaction. It is the single append path, so a restore and a save cannot
// disagree about what a new revision looks like.
//
// diagnostics is the import report the revision was created with, and is nil
// for every writer that is not an import.
func appendVersion(tx *gorm.DB, tenant TenantScope, model workflowModel, definition []byte, defaults int, document workflow.Document, diagnostics []byte, label *string, actor Actor) (workflowVersionModel, error) {
	versionID, err := workflow.NewID("wfv")
	if err != nil {
		return workflowVersionModel{}, err
	}
	meta, err := encodeActorMeta(actor.Meta)
	if err != nil {
		return workflowVersionModel{}, err
	}
	version := workflowVersionModel{
		ID:            versionID,
		TenantID:      tenant.ID,
		WorkflowID:    model.ID,
		Revision:      model.LatestRevision + 1,
		SchemaVersion: document.SchemaVersion,
		Definition:    definition,
		// The bytes of a restore are the older revision's, and so is what they mean.
		DefaultsVersion: defaults,
		// A restore copies an older revision's document, deliberately not its
		// report: the new revision is a restore, not an import, and carrying the
		// old report forward would claim this revision's nodes were translated
		// by an importer when they were restored by hand.
		Diagnostics: diagnostics,
		Label:       label,
		ActorMeta:   meta,
	}
	if actor.Kind != "" {
		version.ActorKind = &actor.Kind
	}
	if actor.Label != "" {
		version.ActorLabel = &actor.Label
		// CreatedBy is the label a client already reads under its own name. It
		// is written beside ActorLabel rather than instead of it so an existing
		// consumer of the history listing keeps working unchanged.
		version.CreatedBy = &actor.Label
	}
	if actor.KeyID != "" {
		version.ActorKeyID = &actor.KeyID
	}
	if actor.ID != "" {
		version.ActorID = &actor.ID
	}
	if err := tx.Create(&version).Error; err != nil {
		return workflowVersionModel{}, fmt.Errorf("create workflow version: %w", err)
	}
	return version, nil
}

// maxActorMetaEntries and maxActorMetaEntryBytes bound what one write may
// leave in an actor_meta column. The report comes from a request header any
// caller who may write can fill, and the server accepts headers up to a
// megabyte, so without a bound every activation, credential test or save could
// append a megabyte of caller-chosen text to an append-only audit table whose
// other columns are cut to a few hundred bytes. A skill name is a few dozen
// characters and an agent reads a handful of them; the bounds are far above
// that and far below a megabyte.
const (
	maxActorMetaEntries    = 32
	maxActorMetaEntryBytes = 128
)

// encodeActorMeta renders what a caller reported about a write as the JSON the
// column stores, and nil when it reported nothing at all. It keeps the first
// maxActorMetaEntries names, each cut to maxActorMetaEntryBytes, the way the
// credential trail cuts its other caller-supplied text.
func encodeActorMeta(meta []string) ([]byte, error) {
	if len(meta) == 0 {
		return nil, nil
	}
	if len(meta) > maxActorMetaEntries {
		meta = meta[:maxActorMetaEntries]
	}
	bounded := make([]string, len(meta))
	for index, name := range meta {
		bounded[index] = truncateEventText(name, maxActorMetaEntryBytes)
	}
	encoded, err := json.Marshal(bounded)
	if err != nil {
		return nil, fmt.Errorf("encode actor meta: %w", err)
	}
	return encoded, nil
}

// decodeActorMeta reads that JSON back, and answers nothing for a column that
// holds nothing or holds something this build cannot read: a listing is not the
// place to fail because one row's meta was written by a different version.
func decodeActorMeta(encoded []byte) []string {
	if len(encoded) == 0 {
		return nil
	}
	var meta []string
	if err := json.Unmarshal(encoded, &meta); err != nil {
		return nil
	}
	return meta
}

// ListPublishEvents returns a workflow's publish audit trail, newest first.
func (store *GORMWorkflowStore) ListPublishEvents(ctx context.Context, tenant TenantScope, workflowID string) ([]workflow.PublishEvent, error) {
	if err := tenant.validate(); err != nil {
		return nil, err
	}
	if _, err := store.findWorkflow(ctx, tenant, workflowID); err != nil {
		return nil, err
	}
	var models []workflowPublishEventModel
	if err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND workflow_id = ?", tenant.ID, workflowID).
		Order("created_at DESC, id DESC").
		Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list workflow publish events: %w", err)
	}
	events := make([]workflow.PublishEvent, 0, len(models))
	for _, model := range models {
		events = append(events, workflow.PublishEvent{
			WorkflowID: model.WorkflowID, VersionID: model.VersionID,
			Action: workflow.PublishAction(model.Action), Actor: model.Actor,
			ActorKind: model.ActorKind, ActorLabel: model.ActorLabel, ActorKeyID: model.ActorKeyID,
			ActorID: model.ActorID, ActorMeta: decodeActorMeta(model.ActorMeta),
			Reason: model.Reason, CreatedAt: model.CreatedAt,
		})
	}
	return events, nil
}

func appendPublishEvent(tx *gorm.DB, tenant TenantScope, workflowID, versionID string, action workflow.PublishAction, actor Actor, reason string) error {
	meta, err := encodeActorMeta(actor.Meta)
	if err != nil {
		return err
	}
	event := workflowPublishEventModel{
		TenantID: tenant.ID, WorkflowID: workflowID, VersionID: versionID,
		Action: string(action), Actor: actor.Label, Reason: reason,
		ActorKind: actor.Kind, ActorLabel: actor.Label, ActorKeyID: actor.KeyID,
		ActorID: actor.ID, ActorMeta: meta, CreatedAt: time.Now().UTC(),
	}
	if err := tx.Create(&event).Error; err != nil {
		return fmt.Errorf("record workflow publish event: %w", err)
	}
	return nil
}

// PruneAllVersions applies the age bound across every workflow in the store.
//
// The age bound cannot ride on a write the way the count bound does, because it
// has to fire for a workflow nobody is saving — which is exactly the workflow
// whose history has gone stale.
func (store *GORMWorkflowStore) PruneAllVersions(ctx context.Context) (int, error) {
	if !store.retention.prunes() {
		return 0, nil
	}
	type owner struct {
		TenantID string
		ID       string
	}
	var owners []owner
	if err := store.db.WithContext(ctx).Model(&workflowModel{}).
		Select("tenant_id", "id").Find(&owners).Error; err != nil {
		return 0, fmt.Errorf("list workflows to prune: %w", err)
	}
	total := 0
	for _, each := range owners {
		pruned, err := store.pruneVersions(ctx, TenantScope{ID: each.TenantID}, each.ID)
		total += pruned
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// versionPruneBatch is how many versions one statement of a sweep deletes at most.
const versionPruneBatch = 200

// pruneVersions drops the history one workflow's retention policy no longer
// covers, and reports how many rows went.
//
// It looks for them outside a transaction. On SQLite that is on the connections
// that only read, so nobody waits for a sweep that finds nothing. What changed in
// between is no danger, because the delete asks again.
func (store *GORMWorkflowStore) pruneVersions(ctx context.Context, tenant TenantScope, workflowID string) (int, error) {
	doomed, err := doomedVersionIDs(store.db.WithContext(ctx), tenant, workflowID, store.retention)
	// A pace of its own for every workflow: how long a version takes is a matter of
	// how large the documents are.
	pace, total := newDataPace(store.db, versionPruneBatch), 0
	for len(doomed) > 0 && err == nil {
		batch := doomed[:min(pace.batch, len(doomed))]
		began, taken := time.Now(), 0
		if taken, err = readAhead(store.db.WithContext(ctx), versionData, batch); err != nil {
			break
		}
		reading := time.Since(began)
		batch, doomed = batch[:taken], doomed[taken:]
		var held time.Duration
		held, err = timed(store.db.WithContext(ctx), func(tx *gorm.DB) error {
			pruned, err := deleteVersionsAlone(tx, tenant, workflowID, batch)
			total += pruned
			return err
		})
		if err == nil {
			err = rest(ctx, pace.after(taken, held, reading))
		}
	}
	if errors.Is(err, ErrNotFound) {
		// The workflow was deleted since the sweep listed it.
		return total, nil
	}
	return total, err
}

// prunePolicy deletes the versions a policy no longer covers, inside the
// caller's transaction.
func prunePolicy(tx *gorm.DB, tenant TenantScope, workflowID string, policy RetentionPolicy) (int, error) {
	doomed, err := doomedVersionIDs(tx, tenant, workflowID, policy)
	if err != nil || len(doomed) == 0 {
		return 0, err
	}
	return deleteVersions(tx, tenant, workflowID, doomed)
}

// doomedVersionIDs names the versions a policy no longer covers and nothing
// holds, newest first.
//
// The age and the count are judged in Go because a reader has to be able to see
// each of them. The scan is bounded by one workflow's history.
func doomedVersionIDs(tx *gorm.DB, tenant TenantScope, workflowID string, policy RetentionPolicy) ([]string, error) {
	if !policy.prunes() {
		return nil, nil
	}

	var model workflowModel
	if err := tx.Select("id", "latest_revision", "active_version_id").
		Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).First(&model).Error; err != nil {
		return nil, mapNotFound(err, "workflow")
	}

	type candidate struct {
		ID        string
		Revision  int
		CreatedAt time.Time
	}
	// The time is stored behind the document, so SQLite reads the whole document
	// to get to it: only a policy that asks for the age pays that.
	columns := []string{"id", "revision"}
	if policy.MaxAge > 0 {
		columns = append(columns, "created_at")
	}
	var versions []candidate
	if err := tx.Model(&workflowVersionModel{}).
		Select(columns).
		Where("tenant_id = ? AND workflow_id = ?", tenant.ID, workflowID).
		Order("revision DESC").
		Find(&versions).Error; err != nil {
		return nil, fmt.Errorf("read workflow versions to prune: %w", err)
	}

	cutoff := time.Now().UTC().Add(-policy.MaxAge)
	var candidates []string
	for index, version := range versions {
		if version.Revision == model.LatestRevision || model.ActiveVersionID != nil && version.ID == *model.ActiveVersionID {
			continue
		}
		// versions is newest-first, so index is how many newer revisions exist.
		overCount := policy.MaxVersions > 0 && index >= policy.MaxVersions
		tooOld := policy.MaxAge > 0 && version.CreatedAt.Before(cutoff)
		if overCount || tooOld {
			candidates = append(candidates, version.ID)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	var doomed []string
	for named := range slices.Chunk(candidates, versionsPerStatement) {
		var unheld []string
		if err := unheldVersions(tx.Model(&workflowVersionModel{}), tenant, workflowID, named).
			Order("revision DESC").Pluck("id", &unheld).Error; err != nil {
			return nil, fmt.Errorf("read the versions nothing holds: %w", err)
		}
		doomed = append(doomed, unheld...)
	}
	return doomed, nil
}

// versionsPerStatement is how many versions one statement names. SQLite takes 32,766
// values in one and PostgreSQL 65,535, and a workflow that a program saves over and over
// can have more versions than that.
const versionsPerStatement = 1000

// deleteVersionsAlone is deleteVersions for a caller that doesn't hold the workflow's row.
//
// It takes that row first, as a publish, a save and a restore do, so it sees what they
// pinned. Without it PostgreSQL judged by what was committed when the delete began, and a
// version published in that moment was gone. A run that starts only refers to the row and
// goes on beside this lock.
//
// Versions that someone else has are left to the next sweep: a run is being stored that
// points at them, or their tenant is being deleted. Waiting for the latter would be a
// deadlock, since it goes on to the workflow's row.
func deleteVersionsAlone(db *gorm.DB, tenant TenantScope, workflowID string, ids []string) (pruned int, err error) {
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Select("id").
			Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).First(&workflowModel{}).Error; err != nil {
			return mapNotFound(err, "workflow")
		}
		var free []string
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: clause.LockingOptionsSkipLocked}).Model(&workflowVersionModel{}).
			Where("id IN ?", ids).Pluck("id", &free).Error; err != nil {
			return fmt.Errorf("lock the versions to prune: %w", err)
		}
		pruned, err = deleteVersions(tx, tenant, workflowID, free)
		return err
	})
	return pruned, err
}

// deleteVersions deletes those of the versions that nothing holds. The caller has the
// workflow's row.
func deleteVersions(tx *gorm.DB, tenant TenantScope, workflowID string, ids []string) (int, error) {
	total := 0
	for named := range slices.Chunk(ids, versionsPerStatement) {
		result := unheldVersions(tx, tenant, workflowID, named).Delete(&workflowVersionModel{})
		if result.Error != nil {
			return total, fmt.Errorf("prune workflow versions: %w", result.Error)
		}
		total += int(result.RowsAffected)
	}
	return total, nil
}

// unheldVersions narrows a query to those of the versions a prune may touch: not
// the latest, not the published one nor one that was a moment ago, not the one on staging,
// and none that a run or a webhook points at.
//
// The runs are not merely a courtesy: executions.workflow_version_id is
// declared ON DELETE RESTRICT, so a delete that touched one would fail the whole
// statement — and working around the constraint would be worse, because the
// execution detail view fetches the pinned version by ID to draw the graph that
// actually ran, and a missing row turns a finished execution into an error page.
// webhook_bindings.workflow_version_id has no foreign key at all, so nothing but
// this function protects it.
//
// It asks for one run of each version, by the index on that column. Asking for the
// versions of all the workflow's runs reads every one of them, a page from the disk
// for each on SQLite.
func unheldVersions(tx *gorm.DB, tenant TenantScope, workflowID string, ids []string) *gorm.DB {
	table := func(name string) string { return tx.Statement.Quote(tx.NamingStrategy.TableName(name)) }
	versions := table("workflow_versions")
	if _, staging := workflow.ProductionID(workflowID); staging {
		// Each of its versions was live until the next one came, with no event of its own.
		tx = tx.Where(fmt.Sprintf(`EXISTS (SELECT 1 FROM %[1]s AS newer WHERE newer.workflow_id = %[1]s.workflow_id
AND newer.revision > %[1]s.revision AND newer.created_at < ?)`, versions), time.Now().UTC().Add(-runsInMemory))
	}
	return tx.Where("tenant_id = ? AND workflow_id = ? AND id IN ?", tenant.ID, workflowID, ids).
		Where(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %[1]s AS workflow WHERE workflow.id = %[2]s.workflow_id
AND (workflow.latest_revision = %[2]s.revision OR workflow.active_version_id = %[2]s.id))`, table("workflows"), versions)).
		Where(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %[1]s AS staged WHERE staged.staging_of = %[2]s.workflow_id
AND staged.staging_version_id = %[2]s.id AND staged.deleted_at IS NULL)`, table("workflows"), versions)).
		Where(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %[1]s AS run WHERE run.workflow_version_id = %[2]s.id)`, table("executions"), versions)).
		Where(fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM %[1]s AS binding WHERE binding.tenant_id = %[2]s.tenant_id
AND binding.workflow_id = %[2]s.workflow_id AND binding.workflow_version_id = %[2]s.id)`, table("webhook_bindings"), versions)).
		Where(fmt.Sprintf(`id NOT IN (SELECT version_id FROM %[1]s WHERE tenant_id = ? AND workflow_id = ? AND action = ?
AND id >= (SELECT COALESCE(MAX(id), 0) FROM %[1]s WHERE tenant_id = ? AND workflow_id = ? AND action IN ? AND created_at < ?))`, table("workflow_publish_events")),
			tenant.ID, workflowID, workflow.PublishActionPublished,
			tenant.ID, workflowID, []workflow.PublishAction{workflow.PublishActionPublished, workflow.PublishActionUnpublished}, time.Now().UTC().Add(-runsInMemory))
}

// runsInMemory is how long a version stays after another one was published in its
// place, or none. A run that began in memory may not be stored yet, and could not be
// without its version.
const runsInMemory = time.Hour
