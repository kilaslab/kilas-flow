package repository

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// DefaultTenantID isolates standalone installations until an authenticated
// caller supplies a real tenant scope.
const DefaultTenantID = "default"

// TenantScope scopes the repository operations that act for a tenant, not
// every operation. Claiming (ClaimNext, ClaimDue), routing (Resolve),
// history-wide pruning (PruneAllVersions) and the lookups that run before any
// tenant is known (EnsureTenant, GetTenant, FindUserForLogin,
// AuthenticateAPIKey, CountUsers) take none. A query that forgets the tenant is
// a bug, but it still compiles.
//
// ClaimDelivery and RecordDeliveryExecution are the exception among the routing
// operations: an inbound request has no session, but the delivery it records
// belongs to the tenant that owns the route, so both take that tenant as an
// explicit argument.
type TenantScope struct {
	ID string
}

// ErrNotFound is returned without exposing an ORM or cross-tenant distinction.
var ErrNotFound = errors.New("repository record not found")

// ErrUnavailable is a lookup the database did not answer: it is away, or the
// query failed. So is a run that was not queued because the connection was lost
// before its commit. It says nothing about whether the record exists, so a caller
// that turns a missing record into a refusal (404 at the webhook boundary, 401
// at the API gate) must not turn this into one: a sender told 404 stops
// sending, and a host told 401 believes its key was revoked.
var ErrUnavailable = errors.New("the database did not answer")

// ErrTenantRequired reports an operation that names no tenant. The schema
// keeps a DEFAULT on the tenant columns so a legacy install can migrate, which
// means an insert that forgets the tenant would succeed and leave a row no
// tenant purge could ever reach; refusing the empty tenant in Go is what keeps
// that from happening.
var ErrTenantRequired = errors.New("repository: tenant id is required")

// ErrInvalidCursor reports a pagination cursor the caller did not receive from
// a previous listing. Callers translate it into a 400, never a 500.
var ErrInvalidCursor = errors.New("repository cursor is invalid")

// ErrRevisionChanged reports a workflow that was saved again after the caller
// read the revision it asked to activate.
var ErrRevisionChanged = errors.New("the workflow has a newer revision")

// WorkflowRepository is the persistence seam used by lifecycle services and
// later API handlers. The execution engine never imports GORM.
type WorkflowRepository interface {
	SaveDraft(context.Context, TenantScope, workflow.Document) (workflow.StoredWorkflow, error)
	// ListSummaries is the dashboard's listing. It returns page summaries
	// rather than StoredWorkflow values because materialising each workflow's
	// latest document to render four fields is what made one list request load
	// every graph in the tenant (BUG-fv5fer).
	ListSummaries(context.Context, TenantScope, WorkflowFilter) (WorkflowSummaryPage, error)
	Get(context.Context, TenantScope, string) (workflow.StoredWorkflow, error)
	GetVersion(context.Context, TenantScope, string, int) (workflow.Version, error)
	GetVersionByID(context.Context, TenantScope, string, string) (workflow.Version, error)
	ListVersions(context.Context, TenantScope, string, VersionFilter) (VersionPage, error)
	Activate(context.Context, TenantScope, string, workflow.Catalog) (workflow.StoredWorkflow, error)
	// ActivateRevision is Activate for a caller that has read the latest
	// revision and approved that one: a newer one is ErrRevisionChanged.
	ActivateRevision(context.Context, TenantScope, string, string, workflow.Catalog) (workflow.StoredWorkflow, error)
	// PublishVersion pins any snapshot, not only the newest. Activate is the
	// special case of it that means "publish the latest revision".
	PublishVersion(context.Context, TenantScope, string, string, workflow.Catalog, string) (workflow.StoredWorkflow, error)
	RestoreVersion(context.Context, TenantScope, string, string, string) (workflow.StoredWorkflow, error)
	ListPublishEvents(context.Context, TenantScope, string) ([]workflow.PublishEvent, error)
	Deactivate(context.Context, TenantScope, string) (workflow.StoredWorkflow, error)
	Delete(context.Context, TenantScope, string) error
}

// GORMWorkflowStore is the GORM implementation of WorkflowRepository.
type GORMWorkflowStore struct {
	db *gorm.DB
	// webhooks extracts routable triggers from a document. It is injected so
	// binding sync can happen inside the activation transaction without the
	// repository knowing any node type.
	webhooks WebhookExtractor
	// schedules extracts schedule triggers from a document, and next computes
	// a cron's first run. Together they are why activating a workflow with a
	// Schedule Trigger makes it fire: before them a schedule row existed only
	// if somebody called the schedules API by hand, so an imported
	// schedule-driven workflow activated cleanly and then never ran.
	schedules ScheduleExtractor
	next      func(string, time.Time) (time.Time, error)
	// polls extracts leased poll triggers from a document so activating a
	// Gmail or Drive trigger starts ticking it.
	polls PollExtractor
	// hostEvents extracts host-event subscriptions from a document, so
	// activating a workflow whose triggers listen for published events makes
	// them reachable through the events API.
	hostEvents HostEventExtractor
	// tools extracts the tools a document publishes, so activating a workflow
	// with a Tool Trigger makes it callable through the tools API.
	tools ToolTriggerExtractor
	// subworkflows extracts the workflows a document calls, so activation can
	// refuse a caller whose target is not live. Nil leaves the check off.
	subworkflows SubworkflowExtractor
	// retention bounds how much history survives. The zero value keeps
	// everything, which is what an installation that never configured this gets.
	retention RetentionPolicy
	// lifecycleCipher seals what a trigger's registration captured. Nil keeps
	// nothing, since a captured value may be a secret.
	lifecycleCipher *credentials.Cipher
	// outbox routes the workflow.activated and workflow.deactivated events a
	// publish or unpublish writes in its own transaction. Nil writes none.
	outbox OutboxRouter
}

// WithOutbox registers the router that decides which publishes and
// unpublishes write an outbound event, and where it goes. Set during wiring,
// before the store serves a request.
func (store *GORMWorkflowStore) WithOutbox(router OutboxRouter) *GORMWorkflowStore {
	store.outbox = router
	return store
}

var _ WorkflowRepository = (*GORMWorkflowStore)(nil)

// NewWorkflowStore constructs the GORM-backed workflow persistence boundary.
func NewWorkflowStore(db *gorm.DB) *GORMWorkflowStore {
	return &GORMWorkflowStore{db: db}
}

// SubworkflowCall names one workflow a document calls, for activation checks.
//
// It carries the node it came from as well as the target, because the refusal
// has to say which node to fix: a workflow with a dozen Execute Workflow nodes
// and one inactive target is a puzzle without the node's name on it.
type SubworkflowCall struct {
	NodeID     string
	NodeName   string
	WorkflowID string
}

// SubworkflowExtractor reads the workflows one document calls.
//
// A function rather than node knowledge: persistence stays free of node types,
// exactly as it is for webhooks and schedules, and the caller that owns the
// node definitions supplies the reading.
type SubworkflowExtractor func(workflow.Document) []SubworkflowCall

// WithSubworkflows returns a store that refuses to activate a workflow whose
// saved document calls a workflow that is not active.
//
// The check exists because the failure it prevents is silent. A sub-workflow
// call resolves its target at run time, so activating the caller while the
// target is a draft — or deleted, or renamed away — publishes a workflow that
// looks healthy on the canvas and fails the moment it runs, halfway through a
// graph whose earlier nodes have already done their work. n8n refuses the
// activation instead, and so does this: activate the target, or point the node
// at one that is live.
//
// Nil leaves the check off, which is what an installation that never wires the
// extractor gets: activation behaves exactly as it did before.
func (store *GORMWorkflowStore) WithSubworkflows(extract SubworkflowExtractor) *GORMWorkflowStore {
	store.subworkflows = extract
	return store
}

// WithWebhooks returns a store that keeps webhook bindings in step with
// activation. Without an extractor the store still works; nothing becomes
// routable, which is the correct behaviour for a build with no webhook nodes.
func (store *GORMWorkflowStore) WithWebhooks(extract WebhookExtractor) *GORMWorkflowStore {
	store.webhooks = extract
	return store
}

// WithSchedules returns a store that keeps schedule rows in step with
// activation. Both arguments are required together: an extractor with no way to
// compute a first run could only write rows that never become due.
func (store *GORMWorkflowStore) WithSchedules(extract ScheduleExtractor, next func(string, time.Time) (time.Time, error)) *GORMWorkflowStore {
	if extract == nil || next == nil {
		return store
	}
	store.schedules = extract
	store.next = next
	return store
}

// WithPolls returns a store that keeps leased poll cursor rows in step with
// activation. Nil leaves Gmail/Drive triggers activating without ever ticking.
func (store *GORMWorkflowStore) WithPolls(extract PollExtractor) *GORMWorkflowStore {
	store.polls = extract
	return store
}

// WithRetention bounds how much version history the store keeps.
//
// The count bound is enforced inside SaveDraft's own transaction because that
// is the exact moment a new row appears; leaving it to a periodic sweep would
// let a burst of saves outrun the bound and sit over it until the sweep came
// round. The age bound cannot work that way — it has to fire for workflows
// nobody is saving — so it is PruneAllVersions' job.
func (store *GORMWorkflowStore) WithRetention(policy RetentionPolicy) *GORMWorkflowStore {
	store.retention = policy
	return store
}

// SaveDraft appends an immutable revision. A newly created document receives a
// server-generated workflow ID before document validation and persistence.
func (store *GORMWorkflowStore) SaveDraft(ctx context.Context, tenant TenantScope, document workflow.Document) (workflow.StoredWorkflow, error) {
	return store.saveDraft(ctx, tenant, document, draftExtras{})
}

// nodeIDProblems refuses a node whose run this database could not store. Only
// PostgreSQL holds ids to their length, so on SQLite nothing changes for a
// workflow that works.
func nodeIDProblems(tx *gorm.DB, document workflow.Document, before *workflow.Document) error {
	if tx.Dialector.Name() == "sqlite" {
		return nil
	}
	return workflow.NodeIDProblems(document, before)
}

// WorkflowDraftGuard is a store that saves a draft only over the revision its
// author had open.
type WorkflowDraftGuard interface {
	// SaveDraftFrom is SaveDraft for a document edited from one revision. When
	// that is no longer the workflow's latest, it saves nothing and answers
	// ErrRevisionChanged.
	SaveDraftFrom(ctx context.Context, tenant TenantScope, baseVersionID string, document workflow.Document) (workflow.StoredWorkflow, error)
}

var _ WorkflowDraftGuard = (*GORMWorkflowStore)(nil)

// SaveDraftFrom appends a revision, but only on top of baseVersionID. The
// check holds the row lock the append takes, so of several saves at once from
// one revision a single one is kept.
func (store *GORMWorkflowStore) SaveDraftFrom(ctx context.Context, tenant TenantScope, baseVersionID string, document workflow.Document) (workflow.StoredWorkflow, error) {
	return store.saveDraft(ctx, tenant, document, draftExtras{baseVersionID: baseVersionID})
}

// draftExtras is what one append path writes beside the revision, in the same
// transaction: the import report an import keeps with it, and the host
// metadata a create or a duplicate starts the workflow with.
type draftExtras struct {
	diagnostics json.RawMessage
	// metadata replaces the workflow's host metadata when setMetadata is true.
	// An ordinary save leaves it alone: metadata is not part of a revision.
	metadata    map[string]string
	setMetadata bool
	// baseVersionID, when set, is the revision the latest one has to be.
	baseVersionID string
}

// saveDraft is the one append path for an ordinary save and an imported one.
// SaveDraftWithDiagnostics passes the import report it must keep with the
// revision; everything else — the ID minting, the validation, the row lock, the
// retention bound — is shared, so the two cannot drift into disagreeing about
// what a saved revision is.
func (store *GORMWorkflowStore) saveDraft(ctx context.Context, tenant TenantScope, document workflow.Document, extras draftExtras) (workflow.StoredWorkflow, error) {
	if err := tenant.validate(); err != nil {
		return workflow.StoredWorkflow{}, err
	}
	if document.ID == "" {
		id, err := workflow.NewID("wf")
		if err != nil {
			return workflow.StoredWorkflow{}, err
		}
		document.ID = id
	}
	if err := workflow.ValidateDraft(document); err != nil {
		return workflow.StoredWorkflow{}, err
	}
	// Only Stage writes what staging runs.
	if _, staging := workflow.ProductionID(document.ID); staging || document.Staging != nil {
		return workflow.StoredWorkflow{}, fmt.Errorf("a draft cannot be saved over a staging revision")
	}
	if extras.setMetadata {
		if err := workflow.ValidateMetadata(extras.metadata); err != nil {
			return workflow.StoredWorkflow{}, err
		}
	}

	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model workflowModel
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", tenant.ID, document.ID).
			First(&model).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound) && extras.baseVersionID != "":
			// Deleted since its author opened it: not to be made anew.
			return mapNotFound(err, "workflow")
		case errors.Is(err, gorm.ErrRecordNotFound):
			model = workflowModel{
				ID:             document.ID,
				TenantID:       tenant.ID,
				Name:           document.Name,
				LatestRevision: 0,
			}
			if err := tx.Create(&model).Error; err != nil {
				return fmt.Errorf("create workflow: %w", err)
			}
		case err != nil:
			return fmt.Errorf("find workflow: %w", err)
		}

		if extras.baseVersionID != "" {
			var latest int64
			if err := tx.Model(&workflowVersionModel{}).
				Where("tenant_id = ? AND workflow_id = ? AND revision = ? AND id = ?", tenant.ID, model.ID, model.LatestRevision, extras.baseVersionID).
				Count(&latest).Error; err != nil {
				return fmt.Errorf("read the latest revision: %w", err)
			}
			if latest == 0 {
				return ErrRevisionChanged
			}
		}

		var previous *workflow.Document
		if model.LatestRevision > 0 {
			before, err := latestDocument(tx, tenant, model)
			if err != nil {
				return err
			}
			workflow.CarryOldResults(&document, before)
			previous = &before
		}
		if err := nodeIDProblems(tx, document, previous); err != nil {
			return err
		}
		definition, err := json.Marshal(document)
		if err != nil {
			return fmt.Errorf("marshal workflow document: %w", err)
		}
		version, err := appendVersion(tx, tenant, model, definition, currentDefaults, document, extras.diagnostics, nil, ActorFrom(ctx))
		if err != nil {
			return err
		}

		if err := tx.Model(&workflowModel{}).
			Where("tenant_id = ? AND id = ?", tenant.ID, model.ID).
			Updates(map[string]any{"name": document.Name, "latest_revision": version.Revision}).Error; err != nil {
			return fmt.Errorf("update workflow: %w", err)
		}
		// The tag index follows the revision it was just appended with, in this
		// transaction, so the list can never show tags the latest revision lacks.
		if err := replaceWorkflowTags(tx, tenant.ID, model.ID, document.Tags); err != nil {
			return err
		}
		if extras.setMetadata {
			if err := replaceWorkflowMetadata(tx, tenant.ID, model.ID, extras.metadata); err != nil {
				return err
			}
		}

		// Enforcing the count bound here, in the transaction that created the
		// row that broke it, is what keeps history from exceeding the operator's
		// limit even briefly.
		_, err = prunePolicy(tx, tenant, model.ID, RetentionPolicy{MaxVersions: store.retention.MaxVersions})
		return err
	})
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	return store.Get(ctx, tenant, document.ID)
}

// DefaultWorkflowPageSize and MaxWorkflowPageSize bound the dashboard's
// workflow listing so a tenant with a thousand workflows cannot make one
// request load all of them, and all of their documents, into memory.
const (
	DefaultWorkflowPageSize = 100
	MaxWorkflowPageSize     = 500
)

// WorkflowFilter narrows a workflow listing. The zero value returns the first
// page of the whole tenant.
type WorkflowFilter struct {
	Limit int
	// Cursor continues a previous listing. It is opaque to callers; only
	// ListSummaries may construct one.
	Cursor string
	// Tag keeps only the workflows whose latest revision carries this tag.
	// Matching ignores case and surrounding whitespace; empty means no filter.
	Tag string
	// Tags keeps only the workflows whose latest revision carries every one
	// of these tags (AND), each matched as Tag is. Empty means no filter. It
	// is what the KilasFlow node's tag filter reads, n8n's "workflows with
	// all of these tags".
	Tags []string
	// Active keeps only the active workflows when it points at true, and
	// only the inactive ones when it points at false. Nil means both.
	Active *bool
	// Name keeps only the workflows whose name contains this text, ignoring
	// case (of ASCII letters on SQLite, whose LOWER folds no others).
	// Surrounding whitespace is ignored; empty means no filter.
	Name string
	// Metadata keeps only the workflows whose host metadata satisfies every
	// match (AND). Empty means no filter.
	Metadata []MetadataMatch
}

// WorkflowSummary is one row of the dashboard's workflow list: the identity and
// the lifecycle state the list renders, and nothing that costs a read of its
// own.
//
// It exists because the list used to load every workflow's latest document —
// one version row per workflow, each carrying the whole canonical graph — to
// read four fields out of it. A tenant with many workflows paid for every
// document on every page view (BUG-fv5fer).
type WorkflowSummary struct {
	ID             string
	Name           string
	Active         bool
	LatestRevision int
	UpdatedAt      time.Time
	// Tags are the latest revision's tags in authored order, read from the tag
	// index rather than the document. Nil when the workflow has none.
	Tags []string
	// Metadata is the workflow's host metadata. Nil when it has none.
	Metadata map[string]string
}

// WorkflowSummaryPage is one page of workflow summaries.
type WorkflowSummaryPage struct {
	Workflows  []WorkflowSummary
	NextCursor string
}

// ListSummaries returns one page of workflow summaries, newest first.
//
// Pagination is keyset rather than offset based, on the sort key the list has
// always used: the cursor pins the last (updated_at, id) pair seen, so a
// workflow saved while a user pages through the list cannot shift a row onto a
// page they already read. The tiebreaker is ascending where updated_at is
// descending, matching the ORDER BY the dashboard already relied on: two
// workflows saved in the same millisecond appear in a stable, total order, and
// the cursor predicate can express exactly that order in SQL.
func (store *GORMWorkflowStore) ListSummaries(ctx context.Context, tenant TenantScope, filter WorkflowFilter) (WorkflowSummaryPage, error) {
	if err := tenant.validate(); err != nil {
		return WorkflowSummaryPage{}, err
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultWorkflowPageSize
	}
	if limit > MaxWorkflowPageSize {
		limit = MaxWorkflowPageSize
	}

	query := ofProduction(store.db.WithContext(ctx).Model(&workflowModel{})).Where("tenant_id = ?", tenant.ID)
	for _, tag := range append([]string{filter.Tag}, filter.Tags...) {
		key := workflow.TagKey(strings.TrimSpace(tag))
		if key == "" {
			continue
		}
		// A subquery over the tag index, built from the model so the table
		// prefix applies. It narrows the set before the cursor and the limit,
		// and one per tag makes several tags an AND.
		tagged := store.db.WithContext(ctx).Model(&workflowTagModel{}).
			Select("workflow_id").Where("tenant_id = ? AND tag_key = ?", tenant.ID, key)
		query = query.Where("id IN (?)", tagged)
	}
	if filter.Active != nil {
		query = query.Where("active = ?", *filter.Active)
	}
	if name := strings.TrimSpace(filter.Name); name != "" {
		// LIKE with the pattern's own wildcards escaped, so a name holding %
		// or _ matches only itself. Both drivers read the ESCAPE clause.
		query = query.Where(`LOWER(name) LIKE ? ESCAPE '\'`, "%"+escapeLike(strings.ToLower(name))+"%")
	}
	query, err := whereMetadataMatches(store.db.WithContext(ctx), query, tenant.ID, filter.Metadata)
	if err != nil {
		return WorkflowSummaryPage{}, err
	}
	if filter.Cursor != "" {
		updatedAt, id, err := decodeWorkflowCursor(filter.Cursor)
		if err != nil {
			return WorkflowSummaryPage{}, err
		}
		query = query.Where("(updated_at < ?) OR (updated_at = ? AND id > ?)", updatedAt, updatedAt, id)
	}

	// Read one extra row to learn whether another page exists without a second
	// COUNT over the same predicate.
	var models []workflowModel
	if err := query.Order("updated_at DESC, id ASC").Limit(limit + 1).Find(&models).Error; err != nil {
		return WorkflowSummaryPage{}, fmt.Errorf("list workflows: %w", err)
	}

	page := WorkflowSummaryPage{Workflows: make([]WorkflowSummary, 0, limit)}
	if len(models) > limit {
		last := models[limit-1]
		page.NextCursor = encodeWorkflowCursor(last.UpdatedAt, last.ID)
		models = models[:limit]
	}
	ids := make([]string, 0, len(models))
	for _, model := range models {
		ids = append(ids, model.ID)
	}
	// One query for the whole page, not one per row.
	tags, err := loadWorkflowTags(store.db.WithContext(ctx), tenant.ID, ids)
	if err != nil {
		return WorkflowSummaryPage{}, err
	}
	metadata, err := loadWorkflowMetadata(store.db.WithContext(ctx), tenant.ID, ids)
	if err != nil {
		return WorkflowSummaryPage{}, err
	}
	for _, model := range models {
		page.Workflows = append(page.Workflows, WorkflowSummary{
			ID: model.ID, Name: model.Name, Active: model.Active,
			LatestRevision: model.LatestRevision, UpdatedAt: model.UpdatedAt,
			Tags: tags[model.ID], Metadata: metadata[model.ID],
		})
	}
	return page, nil
}

// escapeLike makes text match itself inside a LIKE pattern whose escape
// character is a backslash.
func escapeLike(text string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(text)
}

// encodeWorkflowCursor pins the last (updated_at, id) pair seen.
//
// The timestamp keeps the zone it was read in — deliberately, and this is the
// one subtle part of the listing. GORM stamps updated_at with time.Now(), which
// is local, and the SQLite driver renders a bound time.Time with that value's
// own offset. Round-tripping through UTC would therefore bind
// "2026-09-20 00:38:17Z" against a stored "2026-09-20 07:38:17+07:00" and match
// nothing: the second page came back empty (BUG-fv5fer). Carrying the offset
// the row was read with makes the bound value the same text the column holds,
// which is also exactly what ORDER BY compares — so the cursor's total order is
// the query's own, whatever zone the rows were written in.
func encodeWorkflowCursor(updatedAt time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(updatedAt.Format(time.RFC3339Nano) + "\x00" + id))
}

// decodeWorkflowCursor inverts encodeWorkflowCursor. A cursor this store did
// not issue is an error rather than a position, so a client cannot invent one
// to skip a page it is not entitled to see — the tenant predicate still applies
// either way, and ErrInvalidCursor is the 400 the API answers with.
func decodeWorkflowCursor(cursor string) (time.Time, string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("%w: workflow cursor is malformed", ErrInvalidCursor)
	}
	timestamp, id, found := strings.Cut(string(decoded), "\x00")
	if !found || id == "" {
		return time.Time{}, "", fmt.Errorf("%w: workflow cursor is malformed", ErrInvalidCursor)
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("%w: workflow cursor is malformed", ErrInvalidCursor)
	}
	return updatedAt, id, nil
}

// Get returns a workflow and its latest snapshot, scoped to one tenant.
func (store *GORMWorkflowStore) Get(ctx context.Context, tenant TenantScope, workflowID string) (workflow.StoredWorkflow, error) {
	if err := tenant.validate(); err != nil {
		return workflow.StoredWorkflow{}, err
	}
	model, err := store.findWorkflow(ctx, tenant, workflowID)
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	return store.storedWorkflow(ctx, tenant, model)
}

// MakerKeyID is the API key that saved a workflow's first revision. It is empty
// for one a person made in the editor, and for a workflow that is not there.
func (store *GORMWorkflowStore) MakerKeyID(ctx context.Context, tenant TenantScope, workflowID string) (string, error) {
	if err := tenant.validate(); err != nil {
		return "", err
	}
	var makers []sql.NullString
	if err := store.db.WithContext(ctx).Model(&workflowVersionModel{}).
		Where("tenant_id = ? AND workflow_id = ? AND revision = ?", tenant.ID, workflowID, 1).
		Limit(1).Pluck("actor_key_id", &makers).Error; err != nil {
		return "", fmt.Errorf("read who made a workflow: %w", err)
	}
	if len(makers) == 0 {
		return "", nil
	}

	// A revision saved in the editor names no key.
	return makers[0].String, nil
}

// GetVersion returns one immutable revision owned by the requested workflow.
func (store *GORMWorkflowStore) GetVersion(ctx context.Context, tenant TenantScope, workflowID string, revision int) (workflow.Version, error) {
	if err := tenant.validate(); err != nil {
		return workflow.Version{}, err
	}
	var model workflowVersionModel
	err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND workflow_id = ? AND revision = ?", tenant.ID, workflowID, revision).
		First(&model).Error
	if err != nil {
		return workflow.Version{}, mapNotFound(err, "workflow version")
	}
	return versionFromModel(model)
}

// GetVersionByID reads one immutable revision by its own identifier.
//
// Execution records pin a version ID rather than a revision number, and an
// inspector must replay the graph that actually ran even after later saves
// have superseded it. The workflow ID stays in the signature so a version can
// never be read through a workflow that does not own it.
func (store *GORMWorkflowStore) GetVersionByID(ctx context.Context, tenant TenantScope, workflowID, versionID string) (workflow.Version, error) {
	if err := tenant.validate(); err != nil {
		return workflow.Version{}, err
	}
	if workflowID == "" || versionID == "" {
		return workflow.Version{}, fmt.Errorf("workflow ID and version ID are required")
	}
	var model workflowVersionModel
	err := store.db.WithContext(ctx).
		Where("tenant_id = ? AND workflow_id = ? AND id = ?", tenant.ID, workflowID, versionID).
		First(&model).Error
	if err != nil {
		return workflow.Version{}, mapNotFound(err, "workflow version")
	}
	return versionFromModel(model)
}

// Activate compiles the latest saved revision and pins it only if the graph is
// executable.
//
// It is PublishVersion with the version left for the store to choose, so the
// two cannot drift into disagreeing about what publishing means.
func (store *GORMWorkflowStore) Activate(ctx context.Context, tenant TenantScope, workflowID string, catalog workflow.Catalog) (workflow.StoredWorkflow, error) {
	return store.publish(ctx, tenant, workflowID, publishChoice{}, catalog, "")
}

// ActivateRevision is Activate for a caller that was checked against one
// revision. It pins that one or nothing: versionID is compared with the latest
// under the row lock, so a save landing after the check is refused with
// ErrRevisionChanged rather than put live unchecked.
func (store *GORMWorkflowStore) ActivateRevision(ctx context.Context, tenant TenantScope, workflowID, versionID string, catalog workflow.Catalog) (workflow.StoredWorkflow, error) {
	if versionID == "" {
		return workflow.StoredWorkflow{}, fmt.Errorf("workflow version ID is required")
	}
	return store.publish(ctx, tenant, workflowID, publishChoice{expectedLatest: versionID}, catalog, "")
}

// PublishVersion pins one named snapshot, which is how a bad save is rolled
// back without rebuilding the canvas by hand.
func (store *GORMWorkflowStore) PublishVersion(ctx context.Context, tenant TenantScope, workflowID, versionID string, catalog workflow.Catalog, reason string) (workflow.StoredWorkflow, error) {
	if versionID == "" {
		return workflow.StoredWorkflow{}, fmt.Errorf("workflow version ID is required")
	}
	return store.publish(ctx, tenant, workflowID, publishChoice{versionID: versionID}, catalog, reason)
}

// publishChoice says which revision a publish pins.
type publishChoice struct {
	// versionID names it. Empty is the latest one.
	versionID string
	// expectedLatest, when set, is the revision the latest one has to be.
	expectedLatest string
}

// publish compiles one snapshot and pins it, resyncing everything that routes
// to it in the same commit.
//
// An empty choice means the latest revision, resolved under the row lock
// rather than by the caller, so a save landing between the lookup and the pin
// cannot publish a revision nobody chose.
func (store *GORMWorkflowStore) publish(ctx context.Context, tenant TenantScope, workflowID string, choice publishChoice, catalog workflow.Catalog, reason string) (workflow.StoredWorkflow, error) {
	if err := tenant.validate(); err != nil {
		return workflow.StoredWorkflow{}, err
	}
	if catalog == nil {
		return workflow.StoredWorkflow{}, fmt.Errorf("workflow catalog is required for activation")
	}
	err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Before the row lock, so the quota lock is waited for holding nothing.
		quota, err := activeWorkflowQuota(tx, tenant.ID)
		if err != nil {
			return err
		}
		var model workflowModel
		if err := ofProduction(tx).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).
			First(&model).Error; err != nil {
			return mapNotFound(err, "workflow")
		}
		if !model.Active {
			if err := refuseOverActiveWorkflowQuota(tx, tenant.ID, quota); err != nil {
				return err
			}
		}
		version, err := lockedVersion(tx, tenant, model, choice.versionID)
		if err != nil {
			return err
		}
		if choice.expectedLatest != "" && version.ID != choice.expectedLatest {
			return ErrRevisionChanged
		}
		storedVersion, err := versionFromModel(version)
		if err != nil {
			return err
		}
		// Production runs ignore pinned data, so a pinned node is held to the
		// checks of a node that runs: its pin will not stand in for it there.
		if _, err := workflow.CompileUnpinned(storedVersion.Document, catalog); err != nil {
			return err
		}
		if err := refuseUnknownCredentials(tx, tenant, storedVersion.Document); err != nil {
			return err
		}
		if err := refuseInactiveSubworkflows(tx, tenant, model.ID, storedVersion.Document, store.subworkflows); err != nil {
			return err
		}
		var before workflow.Document
		if store.schedules != nil {
			if before, err = store.activeDocument(tx, tenant, model.ID); err != nil {
				return err
			}
		}
		if err := tx.Model(&workflowModel{}).
			Where("tenant_id = ? AND id = ?", tenant.ID, model.ID).
			Updates(map[string]any{"active": true, "active_version_id": version.ID}).Error; err != nil {
			return fmt.Errorf("activate workflow: %w", err)
		}
		if store.webhooks != nil {
			// Same transaction as the activation itself: there is never a window
			// where a workflow is active but unroutable, or the reverse — and
			// publishing an earlier version never leaves the workflow serving a
			// path that belongs to the version it just stopped running.
			if err := syncWebhookBindings(tx, tenant.ID, model.ID, version.ID, store.webhooks(storedVersion.Document)); err != nil {
				return err
			}
		}
		if store.schedules != nil {
			if err := scheduleLimitProblem(storedVersion.Document, store.schedules(storedVersion.Document), store.schedules(before)); err != nil {
				return err
			}
			if err := syncSchedules(tx, tenant.ID, model.ID, storedVersion.Document,
				store.schedules(storedVersion.Document), append(store.schedules(before), store.schedules(switchedOn(storedVersion.Document))...), store.next); err != nil {
				return err
			}
		}
		if store.polls != nil {
			if err := syncPolls(tx, tenant.ID, model.ID, store.polls(storedVersion.Document)); err != nil {
				return err
			}
		}
		if store.hostEvents != nil {
			if err := syncHostEventSubscriptions(tx, tenant.ID, model.ID, version.ID, store.hostEvents(storedVersion.Document)); err != nil {
				return err
			}
		}
		if store.tools != nil {
			if err := syncToolBindings(tx, tenant.ID, model.ID, version.ID, store.tools(storedVersion.Document)); err != nil {
				return err
			}
		}
		if err := enqueueOutbound(tx, store.outbox, tenant.ID, OutboundWorkflowActivated, model.ID,
			workflowEventData{WorkflowID: model.ID, VersionID: version.ID, Name: model.Name}, time.Now()); err != nil {
			return err
		}
		return appendPublishEvent(tx, tenant, model.ID, version.ID, workflow.PublishActionPublished, ActorFrom(ctx), reason)
	})
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	return store.Get(ctx, tenant, workflowID)
}

// refuseInactiveSubworkflows fails an activation whose document calls a
// workflow that cannot run.
//
// Read inside the publishing transaction, so the answer is the state the
// activation is committing against rather than the one a moment before it. The
// caller's own row is exempt: a workflow that calls itself is refused by the
// compiler's cycle check, which is the right error for it, and a self-reference
// is not a target that has to be active.
//
// Every calling node is checked and every one that cannot run is in the
// refusal, so a workflow with three bad calls is fixed in one round trip and not
// three. The two failures name the node and are kept apart: a target that does
// not exist in this tenant (deleted, or never imported) and one that exists but
// is not active (still a draft, or deactivated). "Not active" is deliberately
// not reported as "not found": they need different fixes.
func refuseInactiveSubworkflows(tx *gorm.DB, tenant TenantScope, workflowID string, document workflow.Document, extract SubworkflowExtractor) error {
	if extract == nil {
		return nil
	}
	var refused []SubworkflowRefusal
	for _, call := range extract(document) {
		target := strings.TrimSpace(call.WorkflowID)
		if target == "" || target == workflowID {
			continue
		}
		refusal := SubworkflowRefusal{
			NodeID: call.NodeID, NodeName: call.NodeName, Path: subworkflowCallPath(document, call.NodeID), WorkflowID: target,
		}
		var model workflowModel
		if err := ofProduction(tx).Where("tenant_id = ? AND id = ?", tenant.ID, target).First(&model).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("look up the workflow node %q calls: %w", call.NodeName, err)
			}
			refusal.Missing = true
			refused = append(refused, refusal)
			continue
		}
		if !model.Active {
			circle, err := callsBack(tx, tenant, model, workflowID, extract)
			if err != nil {
				return err
			}
			if circle {
				continue
			}
			refusal.WorkflowName = model.Name
			refused = append(refused, refusal)
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return &SubworkflowRefusalError{Refusals: refused}
}

// callsBack reports whether a workflow that is not active calls the one with this
// ID, itself or through others that are not active either. Of such a circle none
// can be activated last, so the first that is asked for starts it. Until the
// others follow, a call to one of them fails and says why.
func callsBack(tx *gorm.DB, tenant TenantScope, from workflowModel, workflowID string, extract SubworkflowExtractor) (bool, error) {
	seen, open := map[string]bool{from.ID: true}, []workflowModel{from}
	for len(open) > 0 {
		model := open[0]
		open = open[1:]
		var version workflowVersionModel
		err := tx.Where("tenant_id = ? AND workflow_id = ? AND revision = ?", tenant.ID, model.ID, model.LatestRevision).First(&version).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("read the workflow %q that is called: %w", model.Name, err)
		}
		stored, err := versionFromModel(version)
		if err != nil {
			return false, err
		}
		for _, call := range extract(stored.Document) {
			target := strings.TrimSpace(call.WorkflowID)
			if target == workflowID {
				return true, nil
			}
			if target == "" || seen[target] {
				continue
			}
			seen[target] = true
			var next workflowModel
			err := tx.Where("tenant_id = ? AND id = ? AND active = ?", tenant.ID, target, false).First(&next).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			if err != nil {
				return false, fmt.Errorf("look up a workflow that is called: %w", err)
			}
			open = append(open, next)
		}
	}
	return false, nil
}

// SubworkflowRefusalError is the refusal of an activation whose document calls
// workflows that cannot run, one SubworkflowRefusal per calling node.
//
// It is a typed error, not a formatted string, because the caller has to turn
// it into an answer: a bare string reached the API as an unknown failure and
// became a 500 "workflow operation failed", with the node and the child named
// only in the server log. The API maps this to a 422 with one errors[] entry per
// node, and the editor uses each node to point at the call that has to change.
type SubworkflowRefusalError struct {
	// Refusals is never empty, in the document's node order.
	Refusals []SubworkflowRefusal
}

// SubworkflowRefusal is one node whose called workflow cannot run.
type SubworkflowRefusal struct {
	// NodeID and NodeName are the calling node.
	NodeID   string
	NodeName string
	// Path is the JSON pointer of the node's workflowId parameter inside the
	// document, or "" when the node is not in it.
	Path string
	// WorkflowID is the child the node calls and WorkflowName its name, which
	// is empty when no such workflow exists in this workspace.
	WorkflowID   string
	WorkflowName string
	// Missing separates "this workflow does not exist" from "it exists but is
	// not active": they need different fixes, so they are never one sentence.
	Missing bool
}

// Error is the sentence for this node.
func (r SubworkflowRefusal) Error() string {
	if r.Missing {
		return fmt.Sprintf("node %q (%s) calls workflow %q, which does not exist in this workspace: point it at a workflow that is active, or remove the node",
			r.NodeName, r.NodeID, r.WorkflowID)
	}
	child := fmt.Sprintf("%q", r.WorkflowID)
	if r.WorkflowName != "" {
		child = fmt.Sprintf("%q (%s)", r.WorkflowName, r.WorkflowID)
	}
	return fmt.Sprintf("node %q (%s) calls workflow %s, which is not active: activate that workflow first, then activate this one",
		r.NodeName, r.NodeID, child)
}

// Error joins the sentences, so a caller that prints only the message still
// learns every node.
func (e *SubworkflowRefusalError) Error() string {
	sentences := make([]string, 0, len(e.Refusals))
	for _, refusal := range e.Refusals {
		sentences = append(sentences, refusal.Error())
	}
	return strings.Join(sentences, "; ")
}

// subworkflowCallPath is where the calling node keeps the workflow it calls, as
// a JSON pointer into the document, so a client can point at the field to fix.
func subworkflowCallPath(document workflow.Document, nodeID string) string {
	for index, node := range document.Nodes {
		if node.ID == nodeID {
			return fmt.Sprintf("/nodes/%d/parameters/workflowId", index)
		}
	}
	return ""
}

// lockedVersion resolves the snapshot a publish is about, inside the caller's
// transaction. An empty versionID means the workflow's latest revision.
func lockedVersion(tx *gorm.DB, tenant TenantScope, model workflowModel, versionID string) (workflowVersionModel, error) {
	var version workflowVersionModel
	query := tx.Where("tenant_id = ? AND workflow_id = ?", tenant.ID, model.ID)
	if versionID == "" {
		query = query.Where("revision = ?", model.LatestRevision)
	} else {
		// Scoped by workflow as well as ID so a version can never be published
		// through a workflow that does not own it.
		query = query.Where("id = ?", versionID)
	}
	if err := query.First(&version).Error; err != nil {
		return workflowVersionModel{}, mapNotFound(err, "workflow version")
	}
	return version, nil
}

// Deactivate is idempotent and retains the last active version for history.
//
// active_version_id stays populated, as it always has: the audit row is now
// what says whether the workflow is live, and the retained pointer is what
// keeps the last-published document findable.
func (store *GORMWorkflowStore) Deactivate(ctx context.Context, tenant TenantScope, workflowID string) (workflow.StoredWorkflow, error) {
	if err := tenant.validate(); err != nil {
		return workflow.StoredWorkflow{}, err
	}
	model, err := store.findWorkflow(ctx, tenant, workflowID)
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	if model.Active {
		if err := store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// Re-read under the row lock and switch off only a row that is
			// still active: the read above is outside this transaction, and
			// two deactivations racing (a double click, a rollback beside the
			// user's own deactivate) must write one workflow.deactivated, naming
			// the version that was actually live, not two.
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).
				First(&model).Error; err != nil {
				return mapNotFound(err, "workflow")
			}
			if !model.Active {
				return nil
			}
			switched := tx.Model(&workflowModel{}).
				Where("tenant_id = ? AND id = ? AND active = ?", tenant.ID, workflowID, true).
				Update("active", false)
			if switched.Error != nil {
				return fmt.Errorf("deactivate workflow: %w", switched.Error)
			}
			if switched.RowsAffected == 0 {
				return nil
			}
			// Dropping the bindings with the same commit is what makes the
			// endpoint stop answering the instant the workflow is inactive.
			if err := removeWebhookBindings(tx, tenant.ID, workflowID); err != nil {
				return err
			}
			// Subscriptions too: an inactive workflow must stop hearing events
			// the moment it goes offline, not on the next publish that misses it.
			if err := removeHostEventSubscriptions(tx, tenant.ID, workflowID); err != nil {
				return err
			}
			if err := removeToolBindings(tx, tenant.ID, workflowID); err != nil {
				return err
			}
			if store.schedules != nil {
				// The document, not an empty list: deactivation removes the
				// rows this workflow's own triggers own and leaves any created
				// through the schedules API, which activation never claimed
				// either.
				active, err := store.activeDocument(tx, tenant, workflowID)
				if err != nil {
					return err
				}
				if err := pauseSchedules(tx, tenant.ID, workflowID, store.schedules(active)); err != nil {
					return err
				}
			}
			if store.polls != nil {
				if err := removePolls(tx, tenant.ID, workflowID); err != nil {
					return err
				}
			}
			// The version that stopped serving, not the latest: the audit row
			// has to name what was actually live for a publish period to be
			// reconstructible from these rows alone.
			pinned := ""
			if model.ActiveVersionID != nil {
				pinned = *model.ActiveVersionID
			}
			if err := enqueueOutbound(tx, store.outbox, tenant.ID, OutboundWorkflowDeactivated, workflowID,
				workflowEventData{WorkflowID: workflowID, VersionID: pinned, Name: model.Name}, time.Now()); err != nil {
				return err
			}
			return appendPublishEvent(tx, tenant, workflowID, pinned, workflow.PublishActionUnpublished, ActorFrom(ctx), "")
		}); err != nil {
			return workflow.StoredWorkflow{}, err
		}
	}
	return store.Get(ctx, tenant, workflowID)
}

// Delete soft-deletes a workflow identity while preserving version and
// execution evidence for audit and foreign-key integrity.
func (store *GORMWorkflowStore) Delete(ctx context.Context, tenant TenantScope, workflowID string) error {
	if err := tenant.validate(); err != nil {
		return err
	}
	model, err := store.findWorkflow(ctx, tenant, workflowID)
	if err != nil {
		return err
	}
	return store.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&model).Error; err != nil {
			return fmt.Errorf("delete workflow: %w", err)
		}
		// Deleting a live workflow takes it offline as surely as deactivating
		// it does, so a tenant listening for workflow.deactivated hears it.
		if model.Active {
			pinned := ""
			if model.ActiveVersionID != nil {
				pinned = *model.ActiveVersionID
			}
			if err := enqueueOutbound(tx, store.outbox, tenant.ID, OutboundWorkflowDeactivated, workflowID,
				workflowEventData{WorkflowID: workflowID, VersionID: pinned, Name: model.Name}, time.Now()); err != nil {
				return err
			}
		}
		// A soft-deleted workflow keeps its version and execution history,
		// but its static data is scratch space for runs it will never have.
		if err := deleteStaticData(tx, tenant.ID, workflowID); err != nil {
			return err
		}
		// Its deduplication history, likewise.
		if err := deleteDedupeHistory(tx, tenant.ID, workflowID); err != nil {
			return err
		}
		// Its tags would otherwise keep a deleted workflow in the tag filter,
		// and its host metadata in the metadata filter.
		if err := deleteWorkflowTags(tx, tenant.ID, workflowID); err != nil {
			return err
		}
		if err := deleteWorkflowMetadata(tx, tenant.ID, workflowID); err != nil {
			return err
		}
		// Its agents' conversations, which only it could ever read again.
		if err := deleteChatMemory(tx, tenant.ID, workflowID); err != nil {
			return err
		}
		// Its staging side goes with it, by the same rules.
		if err := deleteStaging(tx, tenant, workflowID); err != nil {
			return err
		}
		// It must stop answering immediately, and stop hearing events just
		// as immediately.
		if err := removeWebhookBindings(tx, tenant.ID, workflowID); err != nil {
			return err
		}
		if err := removeHostEventSubscriptions(tx, tenant.ID, workflowID); err != nil {
			return err
		}
		if err := removePolls(tx, tenant.ID, workflowID); err != nil {
			return err
		}
		return removeToolBindings(tx, tenant.ID, workflowID)
	})
}

func (store *GORMWorkflowStore) findWorkflow(ctx context.Context, tenant TenantScope, workflowID string) (workflowModel, error) {
	var model workflowModel
	if err := ofProduction(store.db.WithContext(ctx)).Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).First(&model).Error; err != nil {
		return workflowModel{}, mapNotFound(err, "workflow")
	}
	return model, nil
}

func (store *GORMWorkflowStore) storedWorkflow(ctx context.Context, tenant TenantScope, model workflowModel) (workflow.StoredWorkflow, error) {
	latest, err := store.GetVersion(ctx, tenant, model.ID, model.LatestRevision)
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	stored := workflow.StoredWorkflow{
		ID:            model.ID,
		TenantID:      model.TenantID,
		Name:          model.Name,
		Active:        model.Active,
		LatestVersion: latest,
		CreatedAt:     model.CreatedAt,
		UpdatedAt:     model.UpdatedAt,
	}
	metadata, err := loadWorkflowMetadata(store.db.WithContext(ctx), tenant.ID, []string{model.ID})
	if err != nil {
		return workflow.StoredWorkflow{}, err
	}
	stored.Metadata = metadata[model.ID]
	if model.ActiveVersionID != nil {
		var active workflowVersionModel
		if err := store.db.WithContext(ctx).
			Where("tenant_id = ? AND workflow_id = ? AND id = ?", tenant.ID, model.ID, *model.ActiveVersionID).
			First(&active).Error; err != nil {
			return workflow.StoredWorkflow{}, mapNotFound(err, "active workflow version")
		}
		version, err := versionFromModel(active)
		if err != nil {
			return workflow.StoredWorkflow{}, err
		}
		stored.ActiveVersion = &version
	}
	return stored, nil
}

func (tenant TenantScope) validate() error {
	if tenant.ID == "" {
		return fmt.Errorf("tenant scope is required")
	}
	return nil
}

// activeDocument loads the document a workflow is currently active on.
//
// Deactivation needs it to know which schedule rows this workflow's own
// triggers own, as against rows somebody created through the schedules API for
// a node the document does not declare. A workflow with no active version
// returns an empty document, which owns nothing — and so removes nothing.
func (store *GORMWorkflowStore) activeDocument(tx *gorm.DB, tenant TenantScope, workflowID string) (workflow.Document, error) {
	var model workflowModel
	if err := tx.Where("tenant_id = ? AND id = ?", tenant.ID, workflowID).First(&model).Error; err != nil {
		return workflow.Document{}, mapNotFound(err, "workflow")
	}
	if model.ActiveVersionID == nil {
		return workflow.Document{}, nil
	}
	var versionModel workflowVersionModel
	if err := tx.Where("tenant_id = ? AND workflow_id = ? AND id = ?", tenant.ID, workflowID, *model.ActiveVersionID).
		First(&versionModel).Error; err != nil {
		return workflow.Document{}, mapNotFound(err, "workflow version")
	}
	version, err := versionFromModel(versionModel)
	if err != nil {
		return workflow.Document{}, err
	}
	return version.Document, nil
}

// latestDocument is the newest revision of a workflow as it reads today.
func latestDocument(tx *gorm.DB, tenant TenantScope, model workflowModel) (workflow.Document, error) {
	var latest workflowVersionModel
	if err := tx.Where("tenant_id = ? AND workflow_id = ? AND revision = ?", tenant.ID, model.ID, model.LatestRevision).
		First(&latest).Error; err != nil {
		return workflow.Document{}, mapNotFound(err, "workflow version")
	}
	version, err := versionFromModel(latest)
	if err != nil {
		return workflow.Document{}, err
	}
	return version.Document, nil
}

func versionFromModel(model workflowVersionModel) (workflow.Version, error) {
	var document workflow.Document
	if err := json.Unmarshal(model.Definition, &document); err != nil {
		return workflow.Version{}, fmt.Errorf("decode persisted workflow version %q: %w", model.ID, err)
	}
	if model.DefaultsVersion < defaults020 {
		workflow.KeepOldResults(&document)
	}
	return workflow.Version{
		ID:            model.ID,
		WorkflowID:    model.WorkflowID,
		TenantID:      model.TenantID,
		Revision:      model.Revision,
		SchemaVersion: model.SchemaVersion,
		Document:      document,
		CreatedAt:     model.CreatedAt,
	}, nil
}

func mapNotFound(err error, resource string) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("%w: %s", ErrNotFound, resource)
	}
	return fmt.Errorf("query %s: %w", resource, err)
}
