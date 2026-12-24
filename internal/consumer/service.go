package consumer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

const (
	// DefaultInterval is how often a process renews its leases, looks for
	// triggers nobody consumes for, and notices what changed about its own.
	DefaultInterval = 5 * time.Second
	// DefaultLease is how long a trigger stays with a process that died. Six
	// renewals fit in it, so a database that is busy for some seconds moves
	// nothing.
	DefaultLease = 30 * time.Second
	// leaveShare is the part of a lease kept for leaving the broker: a consumer
	// whose lease was not renewed stops when this much of it is left, before
	// another process may take the trigger.
	leaveShare = 3
	// claimBatch bounds how many triggers one look takes, so that a process
	// that starts does not open every connection at once, and processes that
	// start together share them.
	claimBatch = 100
	// DefaultPerTenant and DefaultPerProcess are the limits when none is
	// configured.
	DefaultPerTenant  = 50
	DefaultPerProcess = 1000
	// DefaultMaxMessageBytes is what webhook.max_body_bytes is unless set.
	DefaultMaxMessageBytes = 1 << 20
	// databaseTimeout bounds one question to the database.
	databaseTimeout = 5 * time.Second
)

// VersionLoader loads the published document a trigger consumes for.
type VersionLoader interface {
	GetVersionByID(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (workflow.Version, error)
}

// Options configures the service.
type Options struct {
	Store    repository.ConsumerStore
	Versions VersionLoader
	// Handlers holds the handler of each consuming node type. A trigger of
	// another type is left for a process that knows it.
	Handlers map[string]Handler
	// Available says whether a workspace may use a node type. No trigger of
	// one it may not use is consumed for, also when its workflow is active
	// already. Nil is yes.
	Available func(nodeType, tenantID string) bool
	Queue     Queue
	Request   func(tenantID string) engine.Request
	WorkerID  string
	Logger    *slog.Logger
	// PerTenant bounds a workspace's consumers in the whole deployment, and
	// PerProcess those of this process.
	PerTenant, PerProcess int
	// StopWithin bounds Close: how long consumers may take to store what they
	// hold and leave their brokers. Zero is a third of the lease.
	StopWithin time.Duration
	// MaxMessageBytes is the largest message a run may start with. Zero is
	// DefaultMaxMessageBytes.
	MaxMessageBytes int64
	// Budget is shared by every consumer of the process. Nil is one of
	// DefaultBudget.
	Budget *Budget
	// Interval and Lease are DefaultInterval and DefaultLease unless a test
	// cannot wait that long. The queue's times follow from Interval's.
	Interval, Lease time.Duration
	// AskQueueEvery and QueuePatience are how often a full queue is asked
	// again, and how long a message waits for it on an open connection.
	AskQueueEvery, QueuePatience time.Duration
	// Retry is the wait after a failure, and LastingRetry after one that is
	// marked with Lasting. A test can have them shorter.
	Retry, LastingRetry Backoff
}

// Service runs one consumer for each trigger this process has the lease of.
type Service struct {
	options Options
	owner   string
	log     *slog.Logger
	queue   *queueGate
	// storing bounds the messages being encoded and stored.
	storing *Budget

	// held is touched by the loop's goroutine only.
	held map[string]*consumer
	// crowded holds the workspaces already reported to be over their limit,
	// and full whether this process was.
	crowded map[string]bool
	full    bool
	failing failureLog

	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

// New constructs the service.
func New(options Options) (*Service, error) {
	if options.Store == nil || options.Versions == nil || options.Queue == nil {
		return nil, errors.New("consumers need lease storage, a version loader and a queue")
	}
	if options.Interval <= 0 {
		options.Interval = DefaultInterval
	}
	if options.Lease <= 0 {
		options.Lease = DefaultLease
	}
	if options.Lease < 3*options.Interval {
		return nil, fmt.Errorf("a consumer lease of %s is too short to be renewed every %s", options.Lease, options.Interval)
	}
	if options.PerTenant <= 0 {
		options.PerTenant = DefaultPerTenant
	}
	if options.PerProcess <= 0 {
		options.PerProcess = DefaultPerProcess
	}
	if options.StopWithin <= 0 {
		options.StopWithin = options.Lease / leaveShare
	}
	if options.AskQueueEvery <= 0 {
		options.AskQueueEvery = time.Second
	}
	if options.QueuePatience <= 0 {
		options.QueuePatience = time.Minute
	}
	if options.MaxMessageBytes <= 0 {
		options.MaxMessageBytes = DefaultMaxMessageBytes
	}
	if options.Budget == nil {
		options.Budget = NewBudget(DefaultBudget)
	}
	if options.Retry.First <= 0 {
		options.Retry = defaultRetry
	}
	if options.LastingRetry.First <= 0 {
		options.LastingRetry = defaultLastingRetry
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if options.Available == nil {
		options.Available = func(string, string) bool { return true }
	}
	if options.Request == nil {
		options.Request = func(string) engine.Request { return engine.Request{} }
	}
	// The worker's ID can be configured, and then outlives the process: a
	// restarted one would take the leases of the one that died for its own.
	var random [6]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, fmt.Errorf("name the consumer leases: %w", err)
	}
	worker := options.WorkerID
	if len(worker) > 100 {
		worker = worker[:100]
	}
	return &Service{
		options: options, owner: worker + "/" + hex.EncodeToString(random[:]), log: options.Logger,
		queue:   newQueueGate(options.Queue.AdmitWebhook, options.AskQueueEvery),
		storing: NewBudget(storingBudget),
		held:    map[string]*consumer{}, crowded: map[string]bool{},
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}, nil
}

// Start consumes until ctx ends or Close is called.
func (service *Service) Start(ctx context.Context) {
	ctx, service.cancel = context.WithCancel(ctx)
	go service.run(ctx)
}

// Close stops every consumer, waits for the messages being stored and gives
// the leases back, so that another process takes over at once. It has begun
// already if Start's context ended.
func (service *Service) Close() {
	if service.cancel == nil {
		return
	}
	service.cancel()
	<-service.done
}

func (service *Service) run(ctx context.Context) {
	defer close(service.done)
	ticker := time.NewTicker(service.options.Interval)
	defer ticker.Stop()
	for {
		err := panics.Catch(service.log, "the consumer service", func() error { return service.look(ctx) })
		switch {
		case ctx.Err() != nil:
			service.stop()
			return
		case err != nil:
			if service.failing.due(err, time.Now()) {
				service.log.Error("consumer leases could not be read or renewed; consumers stop before theirs run out", "error", err)
			}
		default:
			service.failing = failureLog{}
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-service.wake:
		}
	}
}

// poke has the service look now instead of at the next tick.
func (service *Service) poke() {
	select {
	case service.wake <- struct{}{}:
	default:
	}
}

// look makes what runs here match what the database says.
func (service *Service) look(ctx context.Context) error {
	service.queue.forget(service.held)
	for id, held := range service.held {
		if held.ended() {
			delete(service.held, id)
		}
	}
	if err := service.renew(ctx); err != nil {
		return err
	}
	if err := service.followCredentials(ctx); err != nil {
		return err
	}
	return service.claim(ctx)
}

func (service *Service) renew(ctx context.Context) error {
	asked := time.Now()
	question, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	rows, err := service.options.Store.RenewConsumers(question, service.owner, service.options.Lease)
	if err != nil {
		return err
	}
	ours := make(map[string]struct{}, len(rows))
	var unwanted []string
	for _, row := range rows {
		ours[row.ID] = struct{}{}
		held := service.held[row.ID]
		may := service.may(row.TenantID, row.NodeType)
		wanted := row.Place <= service.options.PerTenant && may
		switch {
		case held == nil && (!wanted || len(service.held) >= service.options.PerProcess):
			unwanted = append(unwanted, row.ID)
		case held == nil:
			// Its consumer ended to make place for another version, or the
			// answer to the claim was lost on its way here.
			if row.Renewed {
				service.start(row, asked)
			}
		default:
			if row.Renewed {
				held.extend(asked, service.options.Lease)
			}
			if !may && held.ending.Err() == nil {
				held.log.Warn("a trigger stops: its node type is not available to its workspace")
			}
			if !wanted || row.VersionID != held.row.VersionID || row.NodeType != held.row.NodeType {
				held.stop()
			}
		}
	}
	for id, held := range service.held {
		if _, found := ours[id]; !found {
			held.stop()
		}
	}
	return service.options.Store.ReleaseConsumers(question, service.owner, unwanted)
}

// may reports whether this process can consume for a trigger, and its workspace
// may use it.
func (service *Service) may(tenantID, nodeType string) bool {
	return service.options.Handlers[nodeType] != nil && service.options.Available(nodeType, tenantID)
}

// followCredentials reconnects the consumers whose credential was edited or
// deleted since they connected.
func (service *Service) followCredentials(ctx context.Context) error {
	ids := map[string]struct{}{}
	for _, held := range service.held {
		for id := range held.credentialsUsed() {
			ids[id] = struct{}{}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	question, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	changed, err := service.options.Store.CredentialsChangedAt(question, slices.Collect(maps.Keys(ids)))
	if err != nil {
		return err
	}
	for _, held := range service.held {
		for id, at := range held.credentialsUsed() {
			if !changed[id].Equal(at) {
				held.reconnect(changed)
				break
			}
		}
	}
	return nil
}

func (service *Service) claim(ctx context.Context) error {
	question, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	room := max(0, service.options.PerProcess-len(service.held))
	asked := time.Now()
	rows, more, err := service.options.Store.ClaimConsumers(question, service.owner, service.options.Lease,
		service.may, service.options.PerTenant, min(room, claimBatch))
	if err != nil {
		return err
	}
	for _, row := range rows {
		if service.held[row.ID] != nil {
			// The one before it is still leaving, as when a node was replaced
			// and put back between two looks. Its lease runs out or is renewed.
			continue
		}
		service.start(row, asked)
	}
	full := more && len(rows) == room
	if full && !service.full {
		service.log.Warn("this process consumes for as many triggers as it may; further ones wait for another process or for a place",
			"consumers", len(service.held), "setting", "execution.max_consumers")
	}
	service.full = full

	waiting, err := service.options.Store.WaitingConsumers(question, service.options.PerTenant)
	if err != nil {
		return err
	}
	for tenant, count := range waiting {
		if !service.crowded[tenant] {
			service.log.Warn("a workspace has more consuming triggers than it may; the newest ones wait",
				"tenant", tenant, "waiting", count, "limit", service.options.PerTenant, "setting", "execution.max_consumers_per_tenant")
		}
	}
	service.crowded = make(map[string]bool, len(waiting))
	for tenant := range waiting {
		service.crowded[tenant] = true
	}
	return nil
}

// start runs a consumer for a trigger whose lease was taken at the earliest
// at asked.
func (service *Service) start(row repository.ConsumerRow, asked time.Time) {
	held := newConsumer(service, row)
	service.held[row.ID] = held
	held.extend(asked, service.options.Lease)
	go held.run()
}

// stop ends every consumer and releases the leases of those that left.
func (service *Service) stop() {
	for _, held := range service.held {
		held.stop()
	}
	deadline := time.NewTimer(service.options.StopWithin)
	defer deadline.Stop()
	left := make([]string, 0, len(service.held))
	inTime := true
	for id, held := range service.held {
		if inTime {
			select {
			case <-held.done:
			case <-deadline.C:
				inTime = false
			}
		}
		if held.ended() {
			left = append(left, id)
		}
	}
	if still := len(service.held) - len(left); still > 0 {
		service.log.Warn("some consumers did not leave their broker in time; another process takes over once their leases run out", "consumers", still)
	}
	ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
	defer cancel()
	if err := service.options.Store.ReleaseConsumers(ctx, service.owner, left); err != nil {
		service.log.Warn("consumer leases could not be given back; another process takes over once they run out", "error", err)
	}
}
