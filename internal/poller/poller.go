package poller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/scheduler"
	"github.com/kilaslab/kilas-flow/internal/triggerproblem"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// TickResolution is how often due polls are looked for by default.
const TickResolution = 15 * time.Second

// DefaultLease is how long one worker owns a poll tick. It is longer than
// DefaultBudget so a tick still running cannot be claimed by a replica.
const DefaultLease = 3 * time.Minute

// DefaultBudget is how long one poll may spend fetching remote items.
const DefaultBudget = 2 * time.Minute

// How soon a poll runs again when it is not finished, whatever its poll times
// say. A trigger that polls once a day must not lose a day to one failed
// request, nor take a batch a day out of a full mailbox.
const (
	// retryDelay follows a poll that failed. It doubles with every further
	// failure in a row, up to maximumRetryDelay: an account that keeps refusing
	// a password may be locked for being asked too often.
	retryDelay        = 5 * time.Minute
	maximumRetryDelay = 4 * time.Hour
	// These two take their place until the first poll has succeeded, because
	// what arrives before that is not recorded as new.
	baselineRetryDelay        = time.Minute
	maximumBaselineRetryDelay = 15 * time.Minute
	// backlogDelay follows a poll that stopped at its handler's batch limit.
	backlogDelay = time.Minute
)

// Handler fetches new items for one poll trigger.
type Handler interface {
	Poll(ctx context.Context, claim Claim) ([]workflow.Item, string, error)
}

// Claim is one leased poll tick.
type Claim struct {
	Cursor    repository.PollCursor
	Node      workflow.Node
	Document  workflow.Document
	VersionID string
	Now       time.Time
	Request   engine.Request

	backlog *bool
}

// LeaveBacklog says this poll stopped at the handler's batch limit with items
// still to fetch from the cursor it returns, so the next one follows shortly
// instead of at the trigger's next poll time.
func (claim Claim) LeaveBacklog() {
	if claim.backlog != nil {
		*claim.backlog = true
	}
}

// QueueFunc starts one polled execution.
type QueueFunc func(ctx context.Context, tenantID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) error

// VersionLoader loads the published document a poll is pinned to.
type VersionLoader interface {
	GetVersionByID(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (workflow.Version, error)
}

// Service ticks leased poll triggers.
type Service struct {
	cursors  repository.PollCursorStore
	versions VersionLoader
	handlers map[string]Handler
	queue    QueueFunc
	admit    func(ctx context.Context, tenantID string) error
	request  func(tenantID string) engine.Request
	workerID string
	lease    time.Duration
	budget   time.Duration
	interval time.Duration
	clock    func() time.Time
	logger   *slog.Logger
	zone     string
	// warned holds the version each poll's unusable poll times were last
	// reported for, so a trigger polling every minute says it once.
	warned sync.Map
	// failed holds each poll's failures in a row, as a failedPolls. It is this
	// process's own count: a restart starts again from retryDelay, and replicas
	// that share a failing poll each count what they saw.
	failed sync.Map
}

// failedPolls counts per version, so that publishing a repaired workflow starts
// over.
type failedPolls struct {
	versionID string
	count     int
}

// Options configures the poller.
type Options struct {
	Cursors  repository.PollCursorStore
	Versions VersionLoader
	Handlers map[string]Handler
	Queue    QueueFunc
	// Admit answers with an error while a workspace may start no runs, as when it
	// has used those it has for the month. Its triggers do not poll then. Nil
	// admits every workspace.
	Admit    func(ctx context.Context, tenantID string) error
	Request  func(tenantID string) engine.Request
	WorkerID string
	Lease    time.Duration
	Budget   time.Duration
	Interval time.Duration
	Clock    func() time.Time
	Logger   *slog.Logger
	// DefaultTimezone is the zone poll times are read in when a workflow
	// names none. Empty is UTC.
	DefaultTimezone string
}

// New constructs the poller.
func New(options Options) (*Service, error) {
	if options.Cursors == nil || options.Queue == nil || options.Versions == nil {
		return nil, fmt.Errorf("poller requires cursor storage, a version loader and a queue function")
	}
	if options.Clock == nil {
		options.Clock = func() time.Time { return time.Now().UTC() }
	}
	if options.Lease <= 0 {
		options.Lease = DefaultLease
	}
	if options.Budget <= 0 {
		options.Budget = DefaultBudget
	}
	if options.Interval <= 0 {
		options.Interval = TickResolution
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if options.Handlers == nil {
		options.Handlers = map[string]Handler{}
	}
	if options.Admit == nil {
		options.Admit = func(context.Context, string) error { return nil }
	}
	if options.Request == nil {
		options.Request = func(string) engine.Request { return engine.Request{} }
	}
	return &Service{
		cursors: options.Cursors, versions: options.Versions, handlers: options.Handlers,
		queue: options.Queue, admit: options.Admit, request: options.Request, workerID: options.WorkerID,
		lease: options.Lease, budget: options.Budget, interval: options.Interval,
		clock: options.Clock, logger: options.Logger, zone: options.DefaultTimezone,
	}, nil
}

// Tick claims due polls one at a time, fetches new items, queues one
// execution per item, and advances each cursor. Claiming one row per
// transaction lets SKIP LOCKED fan replicas out instead of locking the
// whole due set.
func (service *Service) Tick(ctx context.Context) (int, error) {
	now := service.clock()
	queued := 0
	for ctx.Err() == nil {
		due, err := service.cursors.ClaimDue(ctx, now, service.workerID, service.lease)
		if err != nil {
			return queued, err
		}
		if len(due) == 0 {
			return queued, nil
		}
		for _, item := range due {
			count, err := service.runOne(ctx, now, item)
			if err != nil && ctx.Err() == nil {
				service.logger.Error("poll tick", "poll", item.Cursor.ID, "node", item.Cursor.NodeID, "error", err)
			}
			queued += count
		}
	}
	return queued, ctx.Err()
}

func (service *Service) runOne(ctx context.Context, now time.Time, due repository.DuePoll) (int, error) {
	handler, found := service.handlers[due.Cursor.NodeType]
	interval := due.Cursor.Interval
	if interval <= 0 {
		interval = time.Minute
	}
	next := now.Add(interval)
	if !found {
		return 0, service.postpone(ctx, due, next, fmt.Errorf("no poll handler for %s", due.Cursor.NodeType))
	}
	if due.WorkflowVersionID == "" {
		return 0, service.postpone(ctx, due, next, fmt.Errorf("workflow has no active revision"))
	}
	version, err := service.versions.GetVersionByID(ctx, repository.TenantScope{ID: due.Cursor.TenantID}, due.Cursor.WorkflowID, due.WorkflowVersionID)
	if err != nil {
		return 0, service.postpone(ctx, due, next, err)
	}
	node, ok := findNode(version.Document, due.Cursor.NodeID)
	if !ok {
		return 0, service.postpone(ctx, due, next, fmt.Errorf("poll node %s is no longer in the document", due.Cursor.NodeID))
	}
	// The rules are read from the version that polls, not from the cursor row,
	// so the next time always belongs to what is published. Only that time is
	// stored: a restart finds it as it was.
	next = service.pollTimes(due, version.Document, node).Next(dueAt(due, now), now)
	// Asked before the poll and not for each of its items. Refused in the middle,
	// the poll would be repeated, and those it queued already would run twice.
	// What there is stays with the service until the next poll that may start
	// runs. The first poll starts none: it notes where to begin, which has to be
	// when the workflow was activated.
	if due.Cursor.Cursor != "" && service.admit(ctx, due.Cursor.TenantID) != nil {
		return 0, service.cursors.Postpone(ctx, due, next, service.workerID, triggerproblem.None)
	}
	budget, cancel := context.WithTimeout(ctx, service.budget)
	defer cancel()
	backlog := false
	var items []workflow.Item
	var cursor string
	err = panics.Catch(service.logger, "polling "+due.Cursor.NodeType, func() (err error) {
		items, cursor, err = handler.Poll(budget, Claim{
			Cursor: due.Cursor, Node: node, Document: version.Document,
			VersionID: due.WorkflowVersionID, Now: now,
			Request: service.request(due.Cursor.TenantID),
			backlog: &backlog,
		})
		return err
	}, "poll", due.Cursor.ID, "workflow", due.Cursor.WorkflowID, "node", due.Cursor.NodeID)
	if err != nil {
		return 0, service.postpone(ctx, due, service.retryAt(due, now, next), err)
	}
	if cursor == "" {
		cursor = due.Cursor.Cursor
	}
	queued := 0
	for _, payloadItem := range items {
		body, marshalErr := json.Marshal(payloadItem.JSON)
		if marshalErr != nil {
			return queued, service.postpone(ctx, due, service.retryAt(due, now, next), fmt.Errorf("encode poll item: %w", marshalErr))
		}
		if err := service.queue(ctx, due.Cursor.TenantID, due.Cursor.WorkflowID, due.WorkflowVersionID, due.Cursor.NodeID, body); err != nil {
			// Keep the old cursor so these items are fetched again. Advancing
			// after a queue failure would drop mail that never ran.
			return queued, service.postpone(ctx, due, service.retryAt(due, now, next), queueProblem(err))
		}
		queued++
	}
	service.failed.Delete(due.Cursor.ID)
	if backlog {
		next = sooner(next, now.Add(backlogDelay))
	}
	if err := service.complete(ctx, due, cursor, next); err != nil {
		return queued, err
	}
	return queued, nil
}

// pollTimes reads when a claimed trigger polls. Rules that cannot run are
// refused at activation now, but a workflow activated before that may still
// hold some. It goes on polling with the rules that are valid, or as often as it
// did when none is, and the log names it.
func (service *Service) pollTimes(due repository.DuePoll, document workflow.Document, node workflow.Node) scheduler.PollTimes {
	times, err := scheduler.ReadPollTimes(node.Parameters, scheduler.WorkflowZone(document, service.zone))
	if err != nil {
		if previous, _ := service.warned.Swap(due.Cursor.ID, due.WorkflowVersionID); previous != due.WorkflowVersionID {
			service.logger.Warn("an active workflow has poll times that cannot run; it keeps polling with its valid ones, or without any as often as before, "+
				"and its next activation is refused until they are fixed",
				"tenant", due.Cursor.TenantID, "workflow", due.Cursor.WorkflowID, "node", due.Cursor.NodeID, "error", err)
		}
	}
	return times
}

// retryAt counts one more failure of a poll and answers when it is tried
// again: never later than its poll times ask for.
func (service *Service) retryAt(due repository.DuePoll, now, next time.Time) time.Time {
	failed := failedPolls{versionID: due.WorkflowVersionID}
	if previous, found := service.failed.Load(due.Cursor.ID); found && previous.(failedPolls).versionID == failed.versionID {
		failed = previous.(failedPolls)
	}
	delay, maximum := retryDelay, maximumRetryDelay
	if due.Cursor.Cursor == "" {
		delay, maximum = baselineRetryDelay, maximumBaselineRetryDelay
	}
	for range failed.count {
		if delay *= 2; delay >= maximum {
			delay = maximum
			break
		}
	}
	failed.count++
	service.failed.Store(due.Cursor.ID, failed)
	return sooner(next, now.Add(delay))
}

func dueAt(due repository.DuePoll, now time.Time) time.Time {
	if due.Cursor.NextPollAt == nil {
		return now
	}
	return *due.Cursor.NextPollAt
}

func sooner(left, right time.Time) time.Time {
	if right.Before(left) {
		return right
	}
	return left
}

func (service *Service) complete(ctx context.Context, due repository.DuePoll, cursor string, next time.Time) error {
	return service.cursors.Complete(ctx, due, cursor, next, service.workerID)
}

// postpone ends a poll that failed with failure, and returns it: its cursor and
// its last poll stay as they are, and the next one tries again from there. What
// kind of failure it was is kept for the editor; the log has the rest.
func (service *Service) postpone(ctx context.Context, due repository.DuePoll, next time.Time, failure error) error {
	_ = service.cursors.Postpone(ctx, due, next, service.workerID, triggerproblem.Of(failure))
	return failure
}

// queueProblem names a run that could not be queued. Whatever else went wrong is
// this server's own trouble, and not of the service the trigger asks.
func queueProblem(err error) error {
	problem := triggerproblem.Other
	if errors.Is(err, execution.ErrTenantQueueFull) {
		problem = triggerproblem.QueueFull
	}
	return triggerproblem.As(problem, fmt.Errorf("queue polled execution: %w", err))
}

// Start runs Tick on an interval until the context is cancelled.
func (service *Service) Start(ctx context.Context) {
	ticker := time.NewTicker(service.interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := panics.Catch(service.logger, "the poller", func() error { _, err := service.Tick(ctx); return err }); err != nil && ctx.Err() == nil {
					service.logger.Error("poller tick", "error", err)
				}
			}
		}
	}()
}

func findNode(document workflow.Document, nodeID string) (workflow.Node, bool) {
	for _, node := range document.Nodes {
		if node.ID == nodeID {
			return node, true
		}
	}
	return workflow.Node{}, false
}
