package poller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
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

// DefaultPlaces is how many polls run beside each other at most.
const DefaultPlaces = 8

// pollPatience is how long a poll keeps the next one waiting. Polls run one after
// the other, so that a server holds one mailbox page or feed at a time. One that
// takes longer than this mostly waits for its service, and goes on beside the
// others, as far as there are places.
const pollPatience = 2 * time.Second

// stopWithin is how long Close waits for the polls that store what they read.
const stopWithin = 10 * time.Second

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
	// lookDelay is how often a trigger that may start no runs is looked after. One
	// that keeps failing waits longer, as above.
	lookDelay = time.Hour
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

// QueueFunc starts one polled execution, under the given ID. One that was started with
// it before is not started again, and that is no error.
type QueueFunc func(ctx context.Context, executionID, tenantID, workflowID, versionID, triggerNodeID string, payload json.RawMessage) error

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
	// places is taken by every poll that runs.
	places chan struct{}
	// tenants holds how many polls of a workspace run.
	mu      sync.Mutex
	tenants map[string]int
	// running counts the polls Start began, and stop ends it.
	running sync.WaitGroup
	stop    context.CancelFunc
	stopped chan struct{}
	// warned holds the version each poll's unusable poll times were last
	// reported for, so a trigger polling every minute says it once.
	warned sync.Map
	// failed holds each poll's failures in a row, as a failedPolls. It is this
	// process's own count: a restart starts again from retryDelay, and replicas
	// that share a failing poll each count what they saw.
	failed sync.Map
	// looked holds when each poll of a workspace without runs left was last
	// looked after, as a pollLook.
	looked sync.Map
}

// pollLook is the last look after a trigger that may start no runs. next is the
// time the poll was put off to: one that is due before it was moved by somebody,
// who repaired a credential.
type pollLook struct {
	versionID   string
	again, next time.Time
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
	// Places is how many polls run beside each other at most, and so how many
	// answers this process holds at once. 0 is DefaultPlaces.
	Places int
	Clock  func() time.Time
	Logger *slog.Logger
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
	if options.Places <= 0 {
		options.Places = DefaultPlaces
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
		places: make(chan struct{}, options.Places), tenants: map[string]int{},
	}, nil
}

// Tick claims due polls one at a time, fetches new items, queues one
// execution per item, and advances each cursor. Claiming one row per
// transaction lets SKIP LOCKED fan replicas out instead of locking the
// whole due set. It returns when every poll it started is done.
func (service *Service) Tick(ctx context.Context) (int, error) {
	var running sync.WaitGroup
	var queued atomic.Int64
	err := service.startDue(ctx, &running, &queued)
	running.Wait()
	return int(queued.Load()), err
}

// startDue runs every due poll and returns when none is due. The slow ones may
// still be running then, and running counts them.
func (service *Service) startDue(ctx context.Context, running *sync.WaitGroup, queued *atomic.Int64) error {
	began := service.clock()
	for ctx.Err() == nil {
		// The place comes before the claim, so that no lease runs while its poll
		// waits for one.
		select {
		case service.places <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		now, due, err := service.claim(ctx)
		if err != nil || due == nil {
			<-service.places
			return err
		}
		finished := make(chan struct{})
		service.count(due.Cursor.TenantID, 1)
		running.Go(func() {
			defer func() {
				service.count(due.Cursor.TenantID, -1)
				<-service.places
				close(finished)
			}()
			var count int
			err := panics.Catch(service.logger, "the poller", func() (err error) {
				count, err = service.runOne(ctx, began, now, *due)
				return err
			})
			if err != nil && ctx.Err() == nil {
				service.logger.Error("poll tick", "poll", due.Cursor.ID, "node", due.Cursor.NodeID, "error", err)
			}
			queued.Add(int64(count))
		})
		patience := time.NewTimer(pollPatience)
		select {
		case <-finished:
		case <-patience.C:
		}
		patience.Stop()
	}
	return ctx.Err()
}

// maximumOwner is the width of lease_owner in the database.
const maximumOwner = 128

// ownerOf names a claim. The id alone tells it from others; the worker is for
// whoever reads the table, and gives way when both do not fit.
func ownerOf(id, worker string) string {
	owner := []rune(id + "/" + worker)
	return string(owner[:min(len(owner), maximumOwner)])
}

// claim takes the poll that has been due for longest, or nil when none is due. A
// workspace that has half of the places comes after all others.
func (service *Service) claim(ctx context.Context) (time.Time, *claimed, error) {
	id, err := workflow.NewID("poll")
	if err != nil {
		return time.Time{}, nil, err
	}
	crowding := service.crowding()
	for {
		// Read again for each poll: a lease counted from the start of a long
		// tick is over before its poll is, and another replica would poll too.
		now := service.clock()
		claim := &claimed{owner: ownerOf(id, service.workerID)}
		due, err := service.cursors.ClaimDue(ctx, now, claim.owner, service.lease, crowding...)
		if err != nil {
			return now, nil, err
		}
		if len(due) > 0 {
			claim.DuePoll = due[0]
			return now, claim, nil
		}
		if len(crowding) == 0 {
			return now, nil, nil
		}
		crowding = nil
	}
}

func (service *Service) count(tenantID string, by int) {
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.tenants[tenantID] += by; service.tenants[tenantID] == 0 {
		delete(service.tenants, tenantID)
	}
}

// crowding is the workspaces with half of the places.
func (service *Service) crowding() (tenants []string) {
	service.mu.Lock()
	defer service.mu.Unlock()
	for tenantID, polls := range service.tenants {
		if polls >= max(1, cap(service.places)/2) {
			tenants = append(tenants, tenantID)
		}
	}
	return tenants
}

// claimed is a poll this process has, under a name no other claim has.
type claimed struct {
	repository.DuePoll
	owner string
}

// runOne ends its fetch when ctx does, and gives the poll back then. What was
// fetched is still stored: a batch cut off in its middle would start its first runs
// again. began is when the look that found it did, and now when it was claimed.
func (service *Service) runOne(ctx context.Context, began, now time.Time, due claimed) (int, error) {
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
	times, planned := service.pollTimes(due.DuePoll, version.Document, node), dueAt(due.DuePoll, now)
	from := service.paceFrom(times.Interval(), planned, began, now)
	next = times.NextFrom(from, planned, now)
	// Asked before the poll and not for each of its items. Refused in the middle,
	// the poll would be repeated, and those it queued already would run twice.
	// What there is stays with the service until the next poll that may start
	// runs. The first poll starts none: it notes where to begin, which has to be
	// when the workflow was activated.
	backlog := false
	claim := Claim{
		Cursor: due.Cursor, Node: node, Document: version.Document,
		VersionID: due.WorkflowVersionID, Now: now,
		Request: service.request(due.Cursor.TenantID),
		backlog: &backlog,
	}
	if due.Cursor.Cursor != "" && service.admit(ctx, due.Cursor.TenantID) != nil {
		return 0, service.look(ctx, handler, claim, due, next)
	}
	service.looked.Delete(due.Cursor.ID)
	items, cursor, err := service.ask(ctx, handler, claim)
	if err != nil {
		return 0, service.postpone(ctx, due, service.retryAt(due.DuePoll, now, next), err)
	}
	if cursor == "" {
		cursor = due.Cursor.Cursor
	}
	ctx = context.WithoutCancel(ctx)
	queued, name := 0, runNames(due.Cursor)
	// The fetch may have taken long: the workflow can be deactivated by now, or the
	// claim be another's. Starting a long batch takes long too.
	var extend time.Time
	for _, payloadItem := range items {
		if at := service.clock(); !at.Before(extend) {
			if held, err := service.cursors.Extend(ctx, due.DuePoll, at.Add(service.lease), due.owner); err != nil {
				return queued, service.postpone(ctx, due, service.retryAt(due.DuePoll, now, next), err)
			} else if !held {
				return queued, nil
			}
			extend = at.Add(service.lease / 3)
		}
		body, marshalErr := json.Marshal(payloadItem.JSON)
		if marshalErr != nil {
			return queued, service.postpone(ctx, due, service.retryAt(due.DuePoll, now, next), fmt.Errorf("encode poll item: %w", marshalErr))
		}
		executionID, err := name(body)
		if err != nil {
			return queued, service.postpone(ctx, due, service.retryAt(due.DuePoll, now, next), err)
		}
		if err := service.queue(ctx, executionID, due.Cursor.TenantID, due.Cursor.WorkflowID, due.WorkflowVersionID, due.Cursor.NodeID, body); err != nil {
			// Keep the old cursor so these items are fetched again. Advancing
			// after a queue failure would drop mail that never ran.
			return queued, service.postpone(ctx, due, service.retryAt(due.DuePoll, now, next), queueProblem(err))
		}
		queued++
	}
	service.failed.Delete(due.Cursor.ID)
	if backlog {
		next = sooner(next, from.Add(backlogDelay))
	}
	return queued, unlessGone(service.cursors.Complete(ctx, due.DuePoll, cursor, next, due.owner))
}

// runNames gives the items of a poll the IDs of their runs. An item that is fetched
// again because its batch was not finished, as when the server was killed, gets the ID
// it had, so its run is not started twice. The time of the last finished poll tells it
// from an equal one that comes later. A trigger that never polled has no such time.
func runNames(cursor repository.PollCursor) func(body []byte) (string, error) {
	if cursor.LastPollAt == nil {
		return func([]byte) (string, error) { return workflow.NewID("exec") }
	}
	poll := cursor.ID + "\x00" + cursor.Cursor + "\x00" + strconv.FormatInt(cursor.LastPollAt.UnixMicro(), 10) + "\x00"
	equal := map[[sha256.Size]byte]int{}
	return func(body []byte) (string, error) {
		item := sha256.Sum256(body)
		equal[item]++
		id := sha256.Sum256(append([]byte(poll+strconv.Itoa(equal[item])+"\x00"), item[:]...))
		return "exec_" + hex.EncodeToString(id[:16]), nil
	}
}

// ask has the handler fetch what is new, within the budget of one poll.
func (service *Service) ask(ctx context.Context, handler Handler, claim Claim) (items []workflow.Item, cursor string, err error) {
	budget, cancel := context.WithTimeout(ctx, service.budget)
	defer cancel()
	err = panics.Catch(service.logger, "polling "+claim.Cursor.NodeType, func() (err error) {
		items, cursor, err = handler.Poll(budget, claim)
		return err
	}, "poll", claim.Cursor.ID, "workflow", claim.Cursor.WorkflowID, "node", claim.Cursor.NodeID)
	return items, cursor, err
}

// look puts off a poll whose workspace may start no runs, and sees now and then
// whether the trigger would work: a login that is refused should not come out
// only when the runs are back. It asks as a first poll does, without a cursor.
// Such a poll reads where to begin and nothing more: it fetches no items and marks
// none as read. The answer is thrown away, so the trigger keeps its place.
func (service *Service) look(ctx context.Context, handler Handler, claim Claim, due claimed, next time.Time) error {
	last, _ := service.looked.Load(due.Cursor.ID)
	seen, _ := last.(pollLook)
	// The database keeps less of a time than the clock gives.
	moved := dueAt(due.DuePoll, claim.Now).Before(seen.next.Add(-time.Second))
	if seen.versionID == due.WorkflowVersionID && claim.Now.Before(seen.again) && !moved {
		seen.next = next
		service.looked.Store(due.Cursor.ID, seen)
		return unlessGone(service.cursors.Defer(ctx, due.DuePoll, next, due.owner))
	}
	claim.Cursor.Cursor, claim.Cursor.LastPollAt = "", nil
	again := claim.Now.Add(lookDelay)
	_, _, err := service.ask(ctx, handler, claim)
	if err != nil {
		again = later(again, claim.Now.Add(service.failedAgain(due.DuePoll)))
	} else {
		service.failed.Delete(due.Cursor.ID)
	}
	service.looked.Store(due.Cursor.ID, pollLook{versionID: due.WorkflowVersionID, again: again, next: next})
	if err != nil {
		return service.postpone(ctx, due, next, err)
	}
	return unlessGone(service.cursors.Postpone(ctx, due.DuePoll, next, due.owner, triggerproblem.None))
}

// unlessGone passes over what the store says of a claim that is no longer held:
// the workflow was deactivated while it was polled, and nothing was written.
func unlessGone(err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return nil
	}
	return err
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
	return sooner(next, now.Add(service.failedAgain(due)))
}

// failedAgain counts one more failure of a poll and answers how long to leave its
// service alone.
func (service *Service) failedAgain(due repository.DuePoll) time.Duration {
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
	return delay
}

// paceFrom is the moment that a poll every so often counts its next one from.
//
// Counted from the poll itself, the next one is due a little after the look that
// is to find it as often as a little before, and comes a whole look late then. So
// it counts from shortly before the look began, and polls behind others in one
// look keep their pace too. Two limits hold it back. Counting from no earlier than
// the plan keeps the average right when several servers look, each at its own
// moments. And however late in its look a poll came, most of the interval passes
// before the next.
func (service *Service) paceFrom(every time.Duration, planned, began, now time.Time) time.Time {
	most := min(service.interval, every/4)
	from := planned
	for _, other := range []time.Time{began.Add(-min(service.interval/5, most)), now.Add(-most)} {
		if other.After(from) {
			from = other
		}
	}
	return from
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

func later(left, right time.Time) time.Time {
	if right.After(left) {
		return right
	}
	return left
}

// postpone ends a poll that failed with failure, and returns it: its cursor and
// its last poll stay as they are, and the next one tries again from there. What
// kind of failure it was is kept for the editor; the log has the rest. A poll that
// was cut off by the end of the server has not failed, and stays due.
func (service *Service) postpone(ctx context.Context, due claimed, next time.Time, failure error) error {
	if ctx.Err() != nil {
		_ = service.cursors.Release(context.WithoutCancel(ctx), due.DuePoll, due.owner)
		return failure
	}
	_ = service.cursors.Postpone(ctx, due.DuePoll, next, due.owner, triggerproblem.Of(failure))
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

// Start looks for due polls on an interval until the context is cancelled or Close
// is called.
func (service *Service) Start(ctx context.Context) {
	ctx, service.stop = context.WithCancel(ctx)
	service.stopped = make(chan struct{})
	ticker := time.NewTicker(service.interval)
	var queued atomic.Int64
	go func() {
		defer close(service.stopped)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := panics.Catch(service.logger, "the poller", func() error { return service.startDue(ctx, &service.running, &queued) }); err != nil && ctx.Err() == nil {
					service.logger.Error("poller tick", "error", err)
				}
			}
		}
	}()
}

// Close ends every fetch and waits for the polls that store what they read. It has
// begun already if Start's context ended.
func (service *Service) Close() {
	if service.stop == nil {
		return
	}
	service.stop()
	ended := make(chan struct{})
	go func() {
		<-service.stopped
		service.running.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(stopWithin):
		service.logger.Warn("polls were still storing what they read when the server stopped")
	}
}

func findNode(document workflow.Document, nodeID string) (workflow.Node, bool) {
	for _, node := range document.Nodes {
		if node.ID == nodeID {
			return node, true
		}
	}
	return workflow.Node{}, false
}
