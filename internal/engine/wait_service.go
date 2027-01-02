// Durable wait integration: the service side of suspend, resume and sweep.
//
// The mechanism (token shape, checkpoint codec, refusal vocabulary) lives in
// approval.go, checkpoint.go and internal/repository/waits.go. This file is
// the wiring between them: catching SuspendError at the runOnce boundary,
// persisting the trace produced so far, parking the execution as waiting,
// continuing a re-queued run from its checkpoint, settling expired waits on a
// period, and waking workers when PostgreSQL announces queued work.
//
// A wait row is the only durable state. Nothing here keeps a suspended run in
// memory, so a suspended execution survives a process restart by construction:
// the next process finds a waiting row with a checkpoint and no lease, and a
// resume (HTTP or sweep) re-queues it like any other queued execution.
package engine

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/eventstream"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/panics"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// ResumePrefix is the HTTP prefix the per-execution resume URLs live under.
// It is served beside /webhook, and never modelled as a webhook binding: the
// bindings route index is unique on (method, path), so every suspended
// execution contending for one route would collide there.
const ResumePrefix = "/resume"

// ApprovalPrefix is the dashboard page that records an approval decision and
// then calls the resume URL on the decider's behalf. A workflow that wants to
// send a human a link sends this one; the resume URL itself is the machine
// surface the page calls.
const ApprovalPrefix = "/approve"

// FormWaitingPrefix is where a waiting execution's hosted form page is served:
// the next page of a multi-page form, or the form a Wait set to resume on a
// form declares. The segment after it is the wait's own resume token, so a
// page is as unguessable, as single-use and as execution-scoped as the resume
// URL beside it. n8n serves the same pages under the same prefix, keyed by
// execution id; a token is used here because an execution id is not a secret.
const FormWaitingPrefix = "/form-waiting"

// NewResumeToken mints one opaque single-use resume token: 16 bytes of
// entropy, base64url-encoded, like the webhook route segments elsewhere in
// this codebase. Unguessable in practice, short enough for a URL tapped on a
// phone. The token travels in the URL; only its SHA-256 travels in indexes.
func NewResumeToken() (string, error) {
	entropy := make([]byte, 16)
	if _, err := rand.Read(entropy); err != nil {
		return "", fmt.Errorf("mint resume token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(entropy), nil
}

// ResumePath renders the machine resume URL path for one token.
func ResumePath(token string) string {
	return ResumePrefix + "/" + token
}

// ApprovalPath renders the human approval page path for one token.
func ApprovalPath(token string) string {
	return ApprovalPrefix + "/" + token
}

// FormWaitingPath renders the hosted form page path for one token.
func FormWaitingPath(token string) string {
	return FormWaitingPrefix + "/" + token
}

// ResumeURL prefixes the resume path with the instance's public base URL.
// Empty base renders a path-only link, which is all a same-origin dashboard
// and approval page need.
func (service *Service) ResumeURL(token string) string {
	return service.publicBaseURL + ResumePath(token)
}

// QuestionURL is a resume URL of its own for one question, beside the one this
// leg of the run was handed. A node that sends the URL out needs it: the leg's
// is shared by every node that runs before the next wait, so an answer to a
// question that went out and then failed would otherwise be taken as the answer
// to the next one. The token goes into the suspension's Ticket.
//
// step names the question. Asking the same one again in the same leg gives the
// same URL, so a node retried after a lost response repeats its request rather
// than sending a second one that differs from it.
func (execution ExecutionContext) QuestionURL(step string) (address, token string, err error) {
	base, _, found := strings.Cut(execution.ResumeURL, ResumePrefix+"/")
	if !found {
		return "", "", fmt.Errorf("this run has no resume URL, which only a stored execution has")
	}
	if execution.questionSecret == "" || step == "" {
		token, err = NewResumeToken()
		if err != nil {
			return "", "", err
		}
		return base + ResumePath(token), token, nil
	}
	// Derived from a secret nobody is ever sent: the leg's own token would do
	// as a key, but a workflow may have shown that one to anyone.
	derived := hmac.New(sha256.New, []byte(execution.questionSecret))
	derived.Write([]byte(step))
	token = base64.RawURLEncoding.EncodeToString(derived.Sum(nil)[:16])
	return base + ResumePath(token), token, nil
}

// QuestionFormURL is QuestionURL for a question answered on the hosted page its
// suspension carries.
func (execution ExecutionContext) QuestionFormURL(step string) (address, token string, err error) {
	address, token, err = execution.QuestionURL(step)
	if err != nil {
		return "", "", err
	}
	base, _, _ := strings.Cut(address, ResumePrefix+"/")
	return base + FormWaitingPath(token), token, nil
}

// ApprovalURL prefixes the approval page path the same way.
func (service *Service) ApprovalURL(token string) string {
	return service.publicBaseURL + ApprovalPath(token)
}

// FormWaitingURL prefixes the hosted form page path the same way.
func (service *Service) FormWaitingURL(token string) string {
	return service.publicBaseURL + FormWaitingPath(token)
}

// resumeURLs are the links one runOnce claim hands to its run. The token is
// minted before the graph runs so a workflow can compose its own resume link
// — $execution.resumeUrl — and send it before suspending. A run that never
// suspends discards its token: the URL was never backed by a wait row, so it
// answers 404 rather than resuming anything.
type resumeURLs struct {
	token       string
	resumeURL   string
	approvalURL string
	formURL     string
	// secret is what this leg's question URLs are derived from (QuestionURL).
	// It is never sent anywhere.
	secret string
}

// mintResumeURLs mints the token one claim will suspend with, if it suspends.
func (service *Service) mintResumeURLs() (resumeURLs, error) {
	token, err := NewResumeToken()
	if err != nil {
		return resumeURLs{}, err
	}
	secret, err := NewResumeToken()
	if err != nil {
		return resumeURLs{}, err
	}
	return resumeURLs{
		secret: secret,
		token:  token, resumeURL: service.ResumeURL(token), approvalURL: service.ApprovalURL(token),
		formURL: service.FormWaitingURL(token),
	}, nil
}

// WatchQueue LISTENs for queued executions and wakes an idle worker for each one
// another process queued; for its own, this process woke one already. The poll stays the fallback: a dropped notification
// costs latency, never a stuck execution. SQLite has no LISTEN/NOTIFY — call
// this on PostgreSQL only; elsewhere it would only report dial errors while
// the tick does the work.
func (service *Service) WatchQueue(ctx context.Context, dsn, tablePrefix string, onError func(error)) error {
	return repository.WatchExecutions(ctx, dsn, tablePrefix, func(queued repository.ExecutionWake) {
		if !service.own.forget(queued.ExecutionID) {
			service.Wake()
		}
	}, onError)
}

// sweepLoop settles expired waits on the service's sweep interval until ctx
// is done, and owns the exact timers the suspensions arm. There is no knob to
// disable it: without the sweep a forgotten approval would stay suspended
// forever, and a wait suspended by a process that then exited would have
// nobody left to notice its deadline.
func (service *Service) sweepLoop(ctx context.Context) {
	service.waitTimers.attach(ctx)
	defer service.waitTimers.detach()
	interval := service.sweepInterval
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	// What ended while no server ran goes on at once.
	service.sweepWaits(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			service.sweepWaits(ctx)
		}
	}
}

// waitTimers holds the exact wake-ups one process armed for the waits it
// suspended.
//
// A suspended wait used to resume only when the periodic sweep noticed its
// deadline, so a two-second pause took up to a minute — the whole point of
// suspending (releasing the worker) was paid for in latency, and a webhook
// whose workflow waited always answered 504 before the wait ever finished.
// Each suspension therefore arms a timer for its own deadline, and the sweep
// stays as the floor: a process that exits with waits outstanding costs the
// next process's sweep interval, never a stuck execution.
type waitTimers struct {
	mu      sync.Mutex
	ctx     context.Context
	stopped bool
	armed   map[*time.Timer]struct{}
	// afterFunc schedules one wake-up; nil means time.AfterFunc. Tests set it
	// through the unexported seam in export_test.go so they own when a wait's
	// deadline fires instead of waiting on the wall clock.
	afterFunc func(time.Duration, func()) *time.Timer
}

// attach binds the timer set to the sweep loop's lifetime. Called once per
// process by Start; a Service used without Start (a single RunOnce, a test)
// leaves the set unattached and each timer carries its own bounded context.
func (timers *waitTimers) attach(ctx context.Context) {
	timers.mu.Lock()
	defer timers.mu.Unlock()
	timers.ctx = ctx
	timers.stopped = false
	if timers.armed == nil {
		timers.armed = make(map[*time.Timer]struct{})
	}
}

// detach stops every armed timer and refuses new ones. Races with the
// shutdown that ends the sweep loop, which is when it runs.
func (timers *waitTimers) detach() {
	timers.mu.Lock()
	defer timers.mu.Unlock()
	timers.stopped = true
	timers.ctx = nil
	for timer := range timers.armed {
		timer.Stop()
	}
	timers.armed = nil
}

// context returns the lifetime an armed timer settles inside, or nil when this
// process never started a sweep loop.
func (timers *waitTimers) context() context.Context {
	timers.mu.Lock()
	defer timers.mu.Unlock()
	return timers.ctx
}

// arm schedules one wake-up after the given delay.
func (timers *waitTimers) arm(after time.Duration, fire func()) {
	timers.mu.Lock()
	defer timers.mu.Unlock()
	if timers.stopped {
		return
	}
	if timers.armed == nil {
		// A Service used without Start: the timers still have to fire.
		timers.armed = make(map[*time.Timer]struct{})
	}

	// The handle reaches its own callback through a channel rather than being
	// captured directly. The scheduler may run the callback before it
	// returns — and the delay here is zero whenever a wait has already
	// expired — so a closure that reads the variable this function is still
	// assigning is a data race, which is exactly what the detector reports
	// when an expired wait and a running sweep loop overlap. The callback's
	// receive cannot happen before the send below, and the send happens after
	// the assignment, which is what orders the two.
	handle := make(chan *time.Timer, 1)
	schedule := timers.afterFunc
	if schedule == nil {
		schedule = time.AfterFunc
	}
	timer := schedule(after, func() {
		timers.forget(<-handle)
		fire()
	})
	handle <- timer
	timers.armed[timer] = struct{}{}
}

func (timers *waitTimers) forget(timer *time.Timer) {
	timers.mu.Lock()
	defer timers.mu.Unlock()
	delete(timers.armed, timer)
}

// clock reads the service's time source. Every wait deadline is validated,
// swept and armed against this one call, so production reads the wall clock
// and a test can freeze or move it through the unexported seam in
// export_test.go. Reading time.Now directly at each site is what let a
// loaded machine slip a 50 ms deadline into the past between the point a
// test minted it and the point suspend validated it.
func (service *Service) clock() time.Time {
	if service.now != nil {
		return service.now()
	}
	return time.Now()
}

// settledAtOnce is how many timers may settle their waits side by side. Many waits
// can end in the same second, and the runs that go on need the database too.
const settledAtOnce = 4

// armWaitTimer arms the exact wake-up for one suspension. The delay is taken
// from the deadline the wait row was written with, so the wake-up and the row
// can never disagree about when the wait ends.
func (service *Service) armWaitTimer(wait repository.Wait) {
	// Kept until the wait ends, so without what the run holds.
	wait.Checkpoint, wait.ResumeOutput = nil, nil
	delay := max(wait.ExpiresAt.Sub(service.clock()), 0)
	service.waitTimers.arm(delay, func() { service.settleDueWait(wait) })
}

// settleDueWait settles the wait of one timer, and no other: with a sweep for each,
// a thousand waits that end together would be gone through a thousand times. It uses
// the sweep loop's lifetime when there is one, so the work a process still owes is
// cancelled by the shutdown that stops the loop; without a loop the timer carries its
// own bounded context, which is what a single RunOnce in a test needs.
func (service *Service) settleDueWait(wait repository.Wait) {
	ctx := service.waitTimers.context()
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
	}
	select {
	case service.settling <- struct{}{}:
		defer func() { <-service.settling }()
	case <-ctx.Done():
		return
	}
	err := panics.Catch(service.log, "settling a due wait", func() error {
		now := service.clock().UTC()
		if now.Before(wait.ExpiresAt) {
			// The clock was set back meanwhile.
			service.armWaitTimer(wait)
			return nil
		}
		_, goesOn, err := service.settleOne(ctx, wait, now)
		if goesOn {
			service.Wake()
		}
		return err
	})
	if err != nil && ctx.Err() == nil {
		// The sweep tries it again.
		service.log.Error("settling a due wait", "execution", wait.ExecutionID, "error", err)
	}
}

// settleOne settles a wait past its deadline, unless it was settled meanwhile or is
// so large that it takes its turn.
func (service *Service) settleOne(ctx context.Context, wait repository.Wait, now time.Time) (settled, goesOn bool, err error) {
	goesOn, err = service.settleExpired(ctx, wait, now, (*runmemory.Account).TryTake)
	switch {
	case errors.Is(err, repository.ErrWaitConsumed) || errors.Is(err, repository.ErrWaitNotFound):
		return false, false, nil
	case errors.Is(err, runmemory.ErrBusy):
		service.settleInTurn(wait)
		return false, false, nil
	}
	return err == nil, goesOn, err
}

// sweepWaits is SweepWaits on a goroutine of the service's own, where nobody
// hears of its error or recovers its panic.
func (service *Service) sweepWaits(ctx context.Context) {
	if err := panics.Catch(service.log, "settling due waits", func() error {
		_, err := service.SweepWaits(ctx)
		return err
	}); err != nil {
		service.log.Error("settling due waits", "error", err)
	}
}

// SweepWaits settles every unconsumed wait past its deadline: timer waits
// (interval, until), and a chat wait with a limit of its own, re-queue and
// continue past the suspending node, and a node that is to run again
// (SuspendError.Reenter) re-queues to be told nobody answered; other approval, webhook and other chat waits
// fail by name so no execution stays suspended forever. A
// wait another call already consumed reports settled, not failed: the sweeper
// moves on rather than failing an execution twice.
func (service *Service) SweepWaits(ctx context.Context) (int, error) {
	now := service.clock().UTC()
	settled := 0
	requeued := false
	// One wait the database cannot read must not keep the others, of other
	// tenants too, from going on. A database that answers nothing ends it.
	var failed error
	unsettled := 0
	var last repository.Wait
sweep:
	for {
		waits, err := service.executions.ListExpiredWaits(ctx, now, last, sweptAtOnce)
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("list expired waits: %w", err))
			break
		}
		for _, wait := range waits {
			last = wait
			ended, goesOn, err := service.settleOne(ctx, wait, now)
			if err != nil {
				if unsettled++; unsettled <= sweptErrors {
					failed = errors.Join(failed, err)
				}
				if _, down := service.executions.ListExpiredWaits(ctx, now, repository.Wait{}, 1); down != nil {
					break sweep
				}
			}
			if ended {
				settled++
			}
			requeued = requeued || goesOn
		}
		if len(waits) < sweptAtOnce {
			break
		}
		if requeued {
			// They need not wait for the rest.
			service.Wake()
		}
	}
	if requeued {
		service.Wake()
	}
	if unsettled > sweptErrors {
		failed = errors.Join(failed, fmt.Errorf("and %d more waits", unsettled-sweptErrors))
	}
	return settled, failed
}

const (
	// sweptAtOnce is how many waits a sweep lists at a time.
	sweptAtOnce = 100
	// sweptErrors is for how many of those it cannot settle it says why.
	sweptErrors = 3
)

// settleInTurn settles a wait so large that its checkpoint cannot be read beside the
// large runs of now: it takes its turn with them. The other waits do not wait for it,
// and those that are as large come after it.
func (service *Service) settleInTurn(wait repository.Wait) {
	ctx := service.waitTimers.context()
	if ctx == nil || !service.largeWait.CompareAndSwap(false, true) {
		return
	}
	go func() {
		err := panics.Catch(service.log, "settling a large wait", func() error {
			defer service.largeWait.Store(false)
			_, err := service.settleExpired(ctx, wait, service.clock().UTC(), func(account *runmemory.Account, ask runmemory.Ask) error { return account.Take(ctx, ask) })
			return err
		})
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, runmemory.ErrBusy) && !errors.Is(err, repository.ErrWaitConsumed) && !errors.Is(err, repository.ErrWaitNotFound) {
				service.log.Error("settling a large wait", "execution", wait.ExecutionID, "error", err)
			}
			return
		}
		service.Wake()
		service.sweepWaits(ctx)
	}()
}

// settleExpired settles one wait past its deadline, and reports whether its run goes
// on. take gets the memory for its checkpoint.
func (service *Service) settleExpired(ctx context.Context, wait repository.Wait, now time.Time, take func(*runmemory.Account, runmemory.Ask) error) (goesOn bool, err error) {
	resolution, err := service.expiredResolution(ctx, wait, take)
	if err != nil {
		return false, fmt.Errorf("read expired wait %d: %w", wait.ID, err)
	}
	_, record, err := service.executions.SettleExpiredWait(ctx, wait.ID, repository.ExpiredResolution{
		Requeue:      resolution.Requeue,
		ResumeOutput: resolution.ResumeOutput,
		FailCode:     resolution.FailCode,
		FailMessage:  resolution.FailMessage,
		Left:         resolution.Left,
	}, now)
	if err != nil {
		return false, fmt.Errorf("settle expired wait %d: %w", wait.ID, err)
	}
	if resolution.Requeue {
		return true, nil
	}
	// The record the store returns carries no trace, and the node this
	// execution failed on is the one its wait was holding.
	record.NodeRuns = append(record.NodeRuns, execution.NodeRun{NodeID: wait.NodeID, Status: execution.StatusFailed})
	service.settled(ctx, record, "", record.Error)
	service.applySaving(ctx, record, nil)
	return false, nil
}

// expiredResolution is what becomes of a wait whose deadline passed. Only here
// is its checkpoint in memory, one wait's at a time.
func (service *Service) expiredResolution(ctx context.Context, wait repository.Wait, take func(*runmemory.Account, runmemory.Ask) error) (ExpiredResolution, error) {
	size, err := service.executions.WaitCheckpointBytes(ctx, wait.ID)
	if err != nil {
		return ExpiredResolution{}, err
	}
	account := service.memory.Account()
	defer account.Close()
	if account.Would(readCopies * size) {
		var tooMuch *runmemory.TooMuch
		if err := take(account, runmemory.Ask{Data: readCopies * size}); errors.As(err, &tooMuch) {
			// Nor could the run go on.
			return ExpiredResolution{FailCode: "execution.failed", FailMessage: fmt.Sprintf("node %q cannot go on: %s", wait.NodeID, tooMuch)}, nil
		} else if err != nil {
			return ExpiredResolution{}, err
		}
	}
	checkpoint, err := service.executions.WaitCheckpoint(ctx, wait.ID)
	if err != nil {
		return ExpiredResolution{}, err
	}
	if len(checkpoint) == 0 {
		// It was settled since it was listed, and its run waits again.
		return ExpiredResolution{}, repository.ErrWaitConsumed
	}
	wait.Checkpoint = checkpoint
	if reenters(wait) {
		// The node decides what no answer means; an agent tells its model.
		return ExpiredResolution{Requeue: true, ResumeOutput: json.RawMessage(`[[{"json":{"` + expiredAnswerKey + `":true}}]]`)}, nil
	}
	if wait.Mode == WaitModeInterval || wait.Mode == WaitModeUntil || continuesAtLimit(wait) {
		output, err := timerResumeOutput(wait.Checkpoint)
		if err == nil {
			return ExpiredResolution{Requeue: true, ResumeOutput: output}, nil
		}
		if errors.Is(err, errInputLeftOut) {
			return ExpiredResolution{}, repository.ErrWaitConsumed
		}
		// A checkpoint that cannot be read cannot be continued: fail
		// the wait rather than re-queueing a run that would crash.
		service.log.Error("expired wait has an unreadable checkpoint; failing it",
			"execution", wait.ExecutionID, "node", wait.NodeID, "error", err)
	}
	left, err := endedCheckpoint(wait)
	if err != nil {
		left = nil
	}
	return ExpiredResolution{FailCode: repository.WaitExpiredCode, Left: left}, nil
}

// reenters reports whether a wait's node runs again when the wait ends.
func reenters(wait repository.Wait) bool {
	var header struct {
		Reenter present `json:"reenter"`
	}
	return json.Unmarshal(wait.Checkpoint, &header) == nil && bool(header.Reenter)
}

// ExpiredResolution is the service's reading of one expired wait. It mirrors
// repository.ExpiredResolution so the sweeper reasons in engine vocabulary
// and converts at the boundary.
type ExpiredResolution struct {
	Requeue      bool
	ResumeOutput json.RawMessage
	FailCode     string
	FailMessage  string
	// Left is what stays of the checkpoint of a run that fails, and nil to leave it.
	Left []byte
}

// timerResumeOutput synthesizes the suspending node's output for an expired
// timer wait: its input items pass through unchanged, like the in-process
// wait node does. The checkpoint input is keyed by port; the resume carries
// the main port's items on the node's single output.
//
// Beside a large checkpoint they are not written once more, only that they are
// these: whoever goes on with the run has them there. Servers from before that
// cannot read such a checkpoint either.
func timerResumeOutput(checkpointRaw []byte) (json.RawMessage, error) {
	if bytes.HasPrefix(checkpointRaw, []byte(sharedPrefix)) {
		return json.RawMessage(passedThrough), nil
	}
	head, err := readCheckpointHead(checkpointRaw)
	if err != nil {
		return nil, err
	}
	if head.InputLeftOut {
		return nil, errInputLeftOut
	}
	items := head.Input["main"]
	if items == nil {
		items = []workflow.Item{}
	}
	return json.Marshal(workflow.NodeOutput{items})
}

// errInputLeftOut is said of the short form of a checkpoint. In the database only a wait
// whose run waits again has that.
var errInputLeftOut = errors.New("the wait's items were not read")

// passedThrough is the stored output of a wait whose node hands on what it was
// given. An output with items is a list.
const passedThrough = `{"passthrough":true}`

func isPassedThrough(stored json.RawMessage) bool {
	var output struct {
		Passthrough bool `json:"passthrough"`
	}
	return len(stored) < 100 && json.Unmarshal(stored, &output) == nil && output.Passthrough
}

// approvalResumeOutput renders a human decision as the suspending node's
// output: one item carrying {approved, respondedAt, decidedBy, note}, matching
// the shape n8n's approval nodes emit so an imported workflow branches the
// same way here. Single-port: adapted to the node's port count at resume time.
func approvalResumeOutput(decision ApprovalDecision) (json.RawMessage, error) {
	return json.Marshal(workflow.NodeOutput{{workflow.Item{JSON: decision.Output()}}})
}

// loadResumeState returns the checkpoint a re-queued run resumes from, or nil
// for a fresh execution. Anything but not-found is a real error: claiming an
// execution whose wait row cannot be read must fail loudly rather than run
// the graph from the start and fire every non-idempotent node twice.
func (service *Service) loadResumeState(ctx context.Context, tenant repository.TenantScope, executionID string) (*repository.Wait, error) {
	wait, err := service.executions.LoadResumeState(ctx, tenant, executionID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("load resume state: %w", err)
	}
	return &wait, nil
}

// readCopies is how often a checkpoint's data is in memory while it is read: as
// it comes from the database, as text, and as the run's.
const readCopies = 3

// resumeRun continues a re-queued execution from its checkpoint: the
// suspending node completes with the stored resume output, then the same pass
// Run would have taken. Nodes completed before suspension never execute
// again — their outputs arrive in the checkpoint, not from a second run.
//
// Every refusal here fails the run on the wait it was to continue, as
// Runner.Resume's own refusals do, so the replay marks where it stopped.
func (service *Service) resumeRun(ctx context.Context, record execution.Record, document workflow.Document, stack []string, wait *repository.Wait, admitted admission, resume resumeURLs, trace *traceWriter) (Result, error) {
	checkpoint, err := Checkpoint{}, admitted.refused
	if err == nil {
		checkpoint, err = unmarshalCheckpoint(admitted.checkpoint)
		checkpoint.taken = admitted.taken
	}
	if err != nil {
		// Nothing in the checkpoint can be trusted, but the wait row still
		// names its node. The run index it would have completed is unknown;
		// the trace write moves a run that collides to the next free index.
		return failedResume(Checkpoint{SuspendNode: wait.NodeID}, err)
	}
	if trace.overTo, err = leftWhenOver(*wait, checkpoint); err == nil {
		trace.over = wait.ID
	}
	ir, err := service.compile(record, document)
	if err != nil {
		return failedResume(checkpoint, err)
	}
	output, err := adaptStoredResumeOutput(ir, checkpoint, wait.ResumeOutput)
	if err != nil {
		return failedResume(checkpoint, err)
	}
	request := service.newRequest(record, document, stack, resume, trace)
	request.Credentials = patientCredentials{service, request.Credentials}
	if err := service.readFor(ctx, record, document, &request); err != nil {
		return failedResume(checkpoint, err)
	}
	// The resumed run starts from the same trigger with the same input: the
	// checkpoint carries the graph state, the record carries the entry.
	item, err := inputItem(record.Input)
	if err != nil {
		return failedResume(checkpoint, err)
	}
	request.Input, request.inputCounted = item, admitted.input > 0
	request.TriggerNodeID = record.TriggerNodeID
	return service.runner.Resume(ctx, ir, request, checkpoint, output)
}

// leftWhenOver is what stays of the checkpoint of an answered wait once its run waits
// again: nothing of a pause that serves no page, and what it says about the wait of any
// other. A form shows its next page, and a question that it was answered, at the link of
// the wait before. Its mode does not tell, as a form with a time limit is held as a timer
// too.
func leftWhenOver(wait repository.Wait, checkpoint Checkpoint) ([]byte, error) {
	if (wait.Mode == WaitModeInterval || wait.Mode == WaitModeUntil) && len(checkpoint.Page) == 0 {
		return nil, nil
	}
	return overCheckpoint(checkpoint)
}

// adaptStoredResumeOutput fits one stored resume output to its node's port
// count. Stored single-port (the shape both the approval surface and the
// timer sweeper write); padded with empty ports when the node returns more.
// Truncation never happens silently: extra ports are refused rather than
// dropped.
//
// The count is the one the node's executor returns, not every port it
// declares: an error output is the runner's to add, which Resume does as it
// completes the node. Padded to the declared count, a Wait set to continue
// using its error output stored two streams where Resume takes one, and could
// never resume.
func adaptStoredResumeOutput(ir workflow.IR, checkpoint Checkpoint, raw json.RawMessage) (workflow.NodeOutput, error) {
	nodeID := checkpoint.SuspendNode
	var output workflow.NodeOutput
	if isPassedThrough(raw) {
		output = workflow.NodeOutput{shareItems(checkpoint.Input[mainPortName])}
	} else if err := decodeItems(raw, &output); err != nil {
		return nil, fmt.Errorf("decode resume output: %w", err)
	}
	want := 1
	for _, node := range ir.Nodes {
		if node.ID == nodeID {
			want = expectedPorts(node)
			break
		}
	}
	if want < 1 {
		want = 1
	}
	if len(output) == want {
		return output, nil
	}
	if len(output) > want {
		return nil, fmt.Errorf("resume output has %d streams, node %q returns %d", len(output), nodeID, want)
	}
	for len(output) < want {
		output = append(output, []workflow.Item{})
	}
	return output, nil
}

// newRequest builds the runner request that every way into a run shares: the
// first pass, the one that goes on after a wait, and the fast paths, which wrap
// parts of it. What a node may need belongs here, so that no path can miss it.
func (service *Service) newRequest(record execution.Record, document workflow.Document, stack []string, resume resumeURLs, trace *traceWriter) Request {
	staging := document.Staging
	fromStaging := staging != nil || record.FromStaging
	if staging != nil {
		// A workflow that calls itself is the same one on both sides.
		stack = append([]string(nil), stack...)
		for index, id := range stack {
			stack[index], _ = workflow.ProductionID(id)
		}
	}
	request := Request{
		Execution: ExecutionContext{
			ID: record.ID, Mode: string(record.Trigger), Test: record.Test || staging != nil,
			Staging: staging, FromStaging: fromStaging,
			TenantID: record.TenantID, WorkflowID: record.WorkflowID,
			ParentID: record.ParentExecutionID, RetryOf: record.RetryOf, Stack: stack,
			ActorKind: record.ActorKind, ActorID: record.ActorID,
			ResumeURL: resume.resumeURL, ApprovalURL: resume.approvalURL,
			ResumeFormURL: resume.formURL, questionSecret: resume.secret,
			claims: service.claimsOf(record),
		},
		Workflow:    service.workflowContext(document),
		Trigger:     triggerOf(document, record.TriggerNodeID),
		Workflows:   service,
		StaticData:  service.staticDataFor(record),
		Dedupe:      service.dedupe,
		CustomData:  service.customData,
		SendEvents:  service.sendEventsFor(record.TenantID, fromStaging),
		Workspace:   service.workspaceFor(record),
		Env:         service.environment,
		Credentials: &tenantCredentials{store: service.credentials, tenant: repository.TenantScope{ID: record.TenantID}, staging: staging},
		// Node runs are timed on the service's clock, the one a test moves.
		Now: service.clock,
		Log: service.log,
		Events: func(event NodeEvent) {
			trace.emit(service, events.Event{
				TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID,
				NodeID: event.NodeID, Type: events.Type(event.Name), Data: event.Detail,
				Unasked: record.Trigger == execution.TriggerManual,
			})
		},
	}
	if !staging.Allows(workflow.StagingSharesWorkspace) {
		request.Workspace = nil
	}
	// Left nil when this server has no binary storage, so a node can ask
	// whether storing a payload is even possible. Boxing a nil store in the
	// interface would make that question unanswerable, and a node that has to
	// attempt a write to find out is a node that fails where it could have
	// degraded.
	if service.binaries != nil {
		request.Binaries = binary.For(service.binaries, record.TenantID, record.ID)
	}
	// Live progress for a top-level run. A nil writer (a sub-workflow call)
	// leaves the sink off, because a child's trace is written by persistChild
	// once the call returns.
	if trace != nil {
		request.NodeRunSink = trace.sink
		request.NodeStartSink = trace.start
		if trace.acted != nil {
			request.noting(trace.acted)
		}
	}
	return request
}

// sendEventsFor binds the Send Event node to one tenant's streams, so that no
// channel a workflow names is another tenant's, and none that staging names is
// production's. Nil without streams.
func (service *Service) sendEventsFor(tenantID string, staging bool) func([]eventstream.Event) error {
	if service.eventStreams == nil {
		return nil
	}
	if staging {
		return func(events []eventstream.Event) error {
			sent := make([]eventstream.Event, len(events))
			for index, event := range events {
				event.Channel = eventstream.StagingChannel(event.Channel)
				sent[index] = event
			}
			return service.eventStreams.Publish(tenantID, sent)
		}
	}
	return func(events []eventstream.Event) error { return service.eventStreams.Publish(tenantID, events) }
}

// triggerOf is the node a run started from, as a node that answers its
// trigger reads it: its type and parameters, shared rather than copied, and
// read only.
func triggerOf(document workflow.Document, triggerNodeID string) TriggerNode {
	for _, node := range document.Nodes {
		if node.ID == triggerNodeID {
			return TriggerNode{Type: node.Type, Parameters: node.Parameters}
		}
	}
	return TriggerNode{}
}

// workflowTimezoneSetting names the document setting holding a workflow's own
// IANA zone. The scheduler package owns the same name for the schedule half of
// it (scheduler.WorkflowTimezoneSetting); the two read one setting, and a
// rename has to move both.
const workflowTimezoneSetting = "timezone"

// workflowContext backs `$workflow` and the clock expressions read.
//
// `$workflow.id`, `.name` and `.active` were empty and false on every run
// because nothing ever filled this field, which 27 parameters across the
// imported corpus read. Active is true for the run in flight: an execution was
// queued from a version of this workflow and is running it now, so a run that
// exists is a run of a workflow in use. The durable flag on the workflow row
// answers a different question — whether something will start the workflow
// next — and reading it here would need a lookup per run.
//
// The zone is left empty when the document names a real one, because the
// runner fills it from the compiled settings and two places writing it would
// eventually disagree. Only the instance default is supplied from here, which
// is the half the document cannot know: n8n's own resolution of an absent zone
// and of the DEFAULT sentinel is the instance's GENERIC_TIMEZONE.
func (service *Service) workflowContext(document workflow.Document) expression.WorkflowContext {
	context := expression.WorkflowContext{ID: document.ID, Name: document.Name, Active: true}
	declared, _ := document.Settings[workflowTimezoneSetting].(string)
	if trimmed := strings.TrimSpace(declared); trimmed != "" && !strings.EqualFold(trimmed, "DEFAULT") {
		return context
	}
	context.Timezone = service.defaultTimezone
	return context
}

// validateSuspend refuses a suspension the service cannot honour. A missing
// mode or a wait past the maximum never parks an execution: the run fails
// loudly instead, so a misconfigured wait is an error an author can see rather
// than a suspension nobody can resume.
//
// A deadline that has passed is honoured: the node set it in the future, and
// what came in between is a database that was slow or away for longer than the
// wait. The wait is stored and is due at once, so a pause goes on and a wait
// for somebody ends the way it does when nobody comes.
func validateSuspend(suspended *SuspendError, now time.Time) (time.Time, error) {
	if suspended == nil {
		return time.Time{}, fmt.Errorf("no suspension to honour")
	}
	mode := suspended.Mode
	if mode == "" && suspended.Ticket != nil {
		mode = suspended.Ticket.Mode
	}
	switch mode {
	case WaitModeApproval, WaitModeInterval, WaitModeUntil, WaitModeWebhook, WaitModeCallback, WaitModeForm, WaitModeChat:
	default:
		return time.Time{}, fmt.Errorf("node %q asked to wait without a wait mode", suspended.NodeID)
	}
	expiresAt := suspended.ExpiresAt
	if expiresAt.IsZero() {
		expiresAt = now.Add(DefaultApprovalTTL)
	}
	if expiresAt.Sub(now) > MaxWaitTTL {
		return time.Time{}, fmt.Errorf("wait of %s exceeds the maximum of %s",
			expiresAt.Sub(now).Truncate(time.Second), MaxWaitTTL)
	}
	if len(suspended.Checkpoint) == 0 {
		return time.Time{}, fmt.Errorf("node %q suspension carries no checkpoint", suspended.NodeID)
	}
	return expiresAt.UTC(), nil
}

// suspend parks a running execution as waiting: the trace produced so far is
// persisted first (a workflow that waits four hours must show four hours of
// evidence, not an empty inspector), then the wait row is written and the
// lease released in one transaction, so a crash between the two cannot leave
// a wait nobody owns or an execution that looks crashed while its checkpoint
// sits elsewhere.
//
// Webhook-trigger interplay, decided: a run that suspends answers its trigger
// per the binding's response mode, and the approval outcome is always
// delivered by whatever the workflow does after it resumes, never by the
// trigger response. The default immediate mode already answered at queue
// time, so suspension changes nothing there. lastNode/responseNode hold the
// trigger request until a terminal state; waiting is not terminal
// (webhook.terminal), so those answer 504 at ResponseTimeout while the
// execution waits durably.
func (service *Service) suspend(ctx context.Context, tenant repository.TenantScope, record execution.Record, document workflow.Document, result Result, suspended *SuspendError, seqBase int, resume resumeURLs, trace *traceWriter) (bool, error) {
	now := service.clock().UTC()
	expiresAt, err := validateSuspend(suspended, now)
	if err != nil {
		return false, err
	}
	token := resume.token
	if suspended.Ticket != nil && strings.TrimSpace(suspended.Ticket.Token) != "" {
		token = suspended.Ticket.Token
	}
	if strings.TrimSpace(token) == "" {
		return false, fmt.Errorf("node %q suspension carries no resume token", suspended.NodeID)
	}
	nodeTypes := make(map[string]string, len(document.Nodes))
	for _, node := range document.Nodes {
		nodeTypes[node.ID] = node.Type
	}
	for index, run := range result.NodeRuns {
		// Already handed over by the runner and written by the live writer: the
		// row is in the table and its event has been published, so writing it
		// here would publish it a second time.
		if trace.wrote(seqBase + index + 1) {
			continue
		}
		if err := service.persistTraceRow(ctx, tenant, record, nodeTypes, run, seqBase+index+1); err != nil {
			return true, err
		}
		// A workflow that does not save progress published the row live and
		// writes it only now; its event is not sent twice.
		if !trace.announced(seqBase + index + 1) {
			service.publishTraceEvent(record, run, seqBase+index+1)
		}
	}
	mode := suspended.Mode
	if mode == "" && suspended.Ticket != nil {
		mode = suspended.Ticket.Mode
	}
	// The chat finds this run by its session's claim, which its last message
	// renewed for the default wait. A longer one keeps it here, where the run
	// suspends, because the visitor's stream may be long gone.
	var keepDeliveriesUntil time.Time
	if mode == WaitModeChat {
		keepDeliveriesUntil = expiresAt.Add(ChatSessionMargin)
	}
	saved := saveCheckpoint(ctx, int64(len(suspended.Checkpoint)))
	var wait repository.Wait
	err = service.untilStored(ctx, record, func() (err error) {
		wait, _, err = service.executions.SuspendExecution(ctx, tenant, repository.SuspendWaitParams{
			ExecutionID: record.ID, LeaseOwner: record.LeaseOwner,
			WorkflowID: record.WorkflowID, NodeID: suspended.NodeID, Mode: mode,
			TokenHash: repository.HashWaitToken(token), ResumeToken: token,
			Checkpoint: suspended.Checkpoint,
			RunCount:   seqBase + len(result.NodeRuns),
			ExpiresAt:  expiresAt, KeepDeliveriesUntil: keepDeliveriesUntil,
			EmptyWait: trace.over, EmptyTo: trace.overTo, StaticData: service.changedStaticData(record, result.StaticData),
		})
		return err
	})
	saved()
	if err != nil {
		return true, fmt.Errorf("park execution as waiting: %w", err)
	}
	// The row carries the deadline, and this process arms the exact wake-up
	// for it: waiting for the periodic sweep instead made a two-second pause
	// cost up to a minute and made every webhook whose workflow waits answer
	// 504 before the wait ever ended.
	service.armWaitTimer(wait)
	waiting := map[string]any{
		"nodeId":    wait.NodeID,
		"mode":      wait.Mode,
		"expiresAt": wait.ExpiresAt.UTC().Format(time.RFC3339),
	}
	if suspended.ContinueAtLimit {
		waiting["continuesAtLimit"] = true
	}
	data, _ := json.Marshal(waiting)
	// The waiting event carries the node and the deadline — never the token
	// and never the payload, both of which would put run data on a live feed.
	service.publish(events.Event{
		TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID,
		NodeID: wait.NodeID, Type: EventExecutionWaiting, Status: execution.StatusWaiting, Data: data,
	})
	return true, nil
}

// cancelledBeforeItWaits ends a run that was cancelled at the moment it was to wait: too
// late for its context to stop a step, and nobody else would end it before its lease ran
// out. The step that was to wait is where it stopped, as for one cancelled while it waits.
func (service *Service) cancelledBeforeItWaits(ctx context.Context, tenant repository.TenantScope, record execution.Record, document *workflow.Document, suspended *SuspendError, sequence int) error {
	checkpoint, err := unmarshalCheckpoint(suspended.Checkpoint)
	if err != nil {
		checkpoint = Checkpoint{SuspendNode: suspended.NodeID}
	}
	stopped, _ := failedResume(checkpoint, context.Canceled)
	nodeTypes := make(map[string]string, len(document.Nodes))
	for _, node := range document.Nodes {
		nodeTypes[node.ID] = node.Type
	}
	for _, run := range stopped.NodeRuns {
		if err := service.persistTraceRow(ctx, tenant, record, nodeTypes, run, sequence); err != nil {
			return err
		}
		service.publishTraceEvent(record, run, sequence)
	}
	now := time.Now().UTC()
	record.Status, record.FinishedAt = execution.StatusCancelled, &now
	record.Error = structuredError("execution.cancelled", context.Canceled)
	updated, err := service.storeEnd(ctx, tenant, record)
	if err != nil {
		return err
	}
	service.settled(ctx, updated, document.Name, updated.Error)
	service.applySaving(ctx, updated, document)
	return nil
}

// persistTraceRow writes one node-run row of a suspended segment. It mirrors
// the runOnce trace loop without rewriting it: the hot path keeps its shape,
// and the suspend path stays readable beside it.
func (service *Service) persistTraceRow(ctx context.Context, tenant repository.TenantScope, record execution.Record, nodeTypes map[string]string, run NodeRun, sequence int) error {
	texts := textsOf(run)
	defer saveLarge(ctx, texts.into, texts.out)()
	input, err := json.Marshal(run.Input)
	if err != nil {
		return fmt.Errorf("marshal node %q input: %w", run.NodeID, err)
	}
	output, err := json.Marshal(run.Output)
	if err != nil {
		return fmt.Errorf("marshal node %q output: %w", run.NodeID, err)
	}
	output = projectTrace(nodeTypes[run.NodeID], output)
	status := execution.StatusSucceeded
	if run.Skipped {
		status = execution.StatusSkipped
	}
	if run.Pinned {
		status = execution.StatusPinned
	}
	if run.Reused {
		// Not run either: an earlier run's output was fed as this node's.
		status = execution.StatusReused
	}
	var errorPayload json.RawMessage
	if run.Error != nil {
		status = execution.StatusFailed
		if errors.Is(run.Error, context.Canceled) {
			status = execution.StatusCancelled
			if run.ErrorCode == "" || run.ErrorCode == "node.failed" {
				run.ErrorCode = "execution.cancelled"
			}
		}
		errorPayload = structuredError(run.ErrorCode, run.Error)
	}
	startedAt, finishedAt := service.runTimes(run)
	row := execution.NodeRun{
		TenantID: record.TenantID, ExecutionID: record.ID, NodeID: run.NodeID, Attempt: attemptOf(run), RunIndex: run.RunIndex, Sequence: sequence,
		Status: status, Input: input, Output: output, Error: errorPayload, Response: run.Response, Console: run.Console, AILog: run.AILog, StartedAt: startedAt, FinishedAt: finishedAt, LeaseOwner: record.LeaseOwner,
	}
	if err := service.untilStored(ctx, record, func() error {
		_, err := service.executions.CreateNodeRun(ctx, tenant, row)
		return err
	}); err != nil {
		return fmt.Errorf("persist node %q run: %w", run.NodeID, err)
	}
	return nil
}

// publishTraceEvent emits the node event for one persisted suspend-segment
// row, after it is durable — like the runOnce loop, never before.
func (service *Service) publishTraceEvent(record execution.Record, run NodeRun, sequence int) {
	status := execution.StatusSucceeded
	if run.Skipped {
		status = execution.StatusSkipped
	}
	if run.Pinned {
		status = execution.StatusPinned
	}
	if run.Reused {
		// Not run either: an earlier run's output was fed as this node's.
		status = execution.StatusReused
	}
	if run.Error != nil {
		status = execution.StatusFailed
	}
	eventType := events.NodeCompleted
	if status != execution.StatusSucceeded && status != execution.StatusSkipped && status != execution.StatusPinned && status != execution.StatusReused {
		eventType = events.NodeFailed
	}
	output, _ := json.Marshal(run.Output)
	service.publish(events.Event{
		TenantID: record.TenantID, ExecutionID: record.ID, WorkflowID: record.WorkflowID,
		NodeID: run.NodeID, Type: eventType, Status: status, Sequence: sequence, RunIndex: run.RunIndex,
		Data: output,
	})
}

// WaitInfo answers the approval page: who waits, on what, until when. The
// checkpoint never leaves on this surface — it is run data, and this call is
// answered to whoever holds the token link. A caller tenant that does not own
// the wait answers exactly like an unknown token.
func (service *Service) WaitInfo(ctx context.Context, callerTenant, token string) (repository.Wait, error) {
	if strings.TrimSpace(token) == "" {
		return repository.Wait{}, repository.ErrWaitNotFound
	}
	wait, err := service.executions.FindWaitByToken(ctx, repository.HashWaitToken(token))
	if err != nil {
		return repository.Wait{}, err
	}
	if callerTenant != "" && wait.TenantID != callerTenant {
		return repository.Wait{}, repository.ErrWaitNotFound
	}
	return service.withHead(ctx, wait)
}

// ResumeApproval records a human decision and re-queues its execution.
// Refused to embedded sessions before consuming, so a denied call stays
// resumable; every other refusal mirrors the repository vocabulary.
func (service *Service) ResumeApproval(ctx context.Context, callerTenant, token string, decision ApprovalDecision, viaEmbed bool) (repository.Wait, execution.Record, error) {
	if viaEmbed {
		return repository.Wait{}, execution.Record{}, ErrWaitEmbedDenied
	}
	output, err := approvalResumeOutput(decision)
	if err != nil {
		return repository.Wait{}, execution.Record{}, err
	}
	return service.resumeWithOutput(ctx, callerTenant, token, output)
}

// WebhookCall is what one call to a wait's resume URL carried: the request's
// headers (lower-cased), its query and its decoded body. A resume URL is a
// webhook, so the call reaches the run the way a Webhook trigger's request
// does — as the body the caller sent, never as items the caller claims to be.
type WebhookCall struct {
	Headers map[string]any
	Query   map[string]any
	// Body is the decoded body: whatever JSON value was posted (object, array
	// or scalar), a form's fields, or text. Nil is a call with no body, which
	// the item carries as an empty object, as n8n's Wait does.
	Body any
}

// Item is the one item a webhook-resumed wait passes on: `headers`, `params`,
// `query` and `body`, the four keys n8n's Wait node emits after a webhook
// call, so an imported workflow's `$json.body.ok` reads the same here. The
// maps are present and empty rather than null, so an expression reading
// `$json.query.id` gets nothing instead of failing on a missing root.
func (call WebhookCall) Item() map[string]any {
	headers, query, body := call.Headers, call.Query, call.Body
	if headers == nil {
		headers = map[string]any{}
	}
	if query == nil {
		query = map[string]any{}
	}
	if body == nil {
		body = map[string]any{}
	}
	return map[string]any{"headers": headers, "params": map[string]any{}, "query": query, "body": body}
}

// ResumeCall resumes a wait from a call to its resume URL: the suspending
// node's output is one item built from the call (see WebhookCall.Item).
// Nothing in the body is read as items — a body that happens to look like
// `[[{"json":…}]]` is still just the body — because the caller of a resume
// URL is whoever holds the link, and the run's own items are not theirs to
// write. Embed denial applies here too: resuming someone else's wait from
// inside a host page is the confused-deputy shape the embed restriction
// exists to stop.
func (service *Service) ResumeCall(ctx context.Context, callerTenant, token string, call WebhookCall, viaEmbed bool) (repository.Wait, execution.Record, error) {
	return service.ResumeItems(ctx, callerTenant, token, workflow.NodeOutput{{workflow.Item{JSON: call.Item()}}}, viaEmbed)
}

// ResumeCallback resumes a wait held for a called service's answer
// (WaitModeCallback): the answer's own object is the node's one item. Like
// ResumeCall it reads nothing in the body as items.
func (service *Service) ResumeCallback(ctx context.Context, callerTenant, token string, answer map[string]any, viaEmbed bool) (repository.Wait, execution.Record, error) {
	if answer == nil {
		answer = map[string]any{}
	}
	return service.ResumeItems(ctx, callerTenant, token, workflow.NodeOutput{{workflow.Item{JSON: answer}}}, viaEmbed)
}

// ResumeItems resumes a wait with output as the suspending node's output,
// verbatim. It is the server's own path — a hosted form page passes the
// fields it checked — and is never fed from a request body: a resume URL
// goes through ResumeCall or ResumeCallback. An empty output is one empty item.
func (service *Service) ResumeItems(ctx context.Context, callerTenant, token string, output workflow.NodeOutput, viaEmbed bool) (repository.Wait, execution.Record, error) {
	if viaEmbed {
		return repository.Wait{}, execution.Record{}, ErrWaitEmbedDenied
	}
	if len(output) == 0 {
		output = workflow.NodeOutput{{workflow.Item{JSON: map[string]any{}}}}
	}
	encoded, err := json.Marshal(output)
	if err != nil {
		return repository.Wait{}, execution.Record{}, fmt.Errorf("%w: %v", ErrWaitBadOutput, err)
	}
	return service.resumeWithOutput(ctx, callerTenant, token, encoded)
}

func (service *Service) resumeWithOutput(ctx context.Context, callerTenant, token string, output json.RawMessage) (repository.Wait, execution.Record, error) {
	if strings.TrimSpace(token) == "" {
		return repository.Wait{}, execution.Record{}, repository.ErrWaitNotFound
	}
	wait, record, err := service.executions.ResumeWait(ctx, callerTenant, repository.HashWaitToken(token), output, service.clock().UTC())
	if err != nil {
		return repository.Wait{}, execution.Record{}, err
	}
	service.Wake()
	return wait, record, nil
}

// ActiveWait returns the unconsumed wait holding one execution, or
// repository.ErrNotFound when nothing holds it. The hosted form surface uses
// it to follow a submitted form to the page the run stopped at next: the
// token a person submitted is spent, and the next page has a token of its own
// that nobody has been told yet.
func (service *Service) ActiveWait(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.Wait, error) {
	wait, err := service.executions.FindActiveWait(ctx, tenant, executionID)
	if err != nil {
		return repository.Wait{}, err
	}
	return service.withHead(ctx, wait)
}

// ResumePassthrough resumes a wait with the items its node was given, as an
// expired timer does. A Form node's ending page uses it: the page is shown
// and the run goes on with what reached the node, which is what n8n's form
// ending hands downstream.
func (service *Service) ResumePassthrough(ctx context.Context, callerTenant, token string, viaEmbed bool) (repository.Wait, execution.Record, error) {
	if viaEmbed {
		return repository.Wait{}, execution.Record{}, ErrWaitEmbedDenied
	}
	wait, err := service.WaitInfo(ctx, callerTenant, token)
	if err != nil {
		return repository.Wait{}, execution.Record{}, err
	}
	wait, done, err := service.WholeWait(ctx, wait)
	if err != nil {
		return repository.Wait{}, execution.Record{}, err
	}
	defer done()
	output, err := timerResumeOutput(wait.Checkpoint)
	if err != nil {
		return repository.Wait{}, execution.Record{}, err
	}
	return service.resumeWithOutput(ctx, callerTenant, token, output)
}

// FormPageOf returns the hosted form page a wait serves, if it serves one.
// The page lives in the checkpoint (see Checkpoint.Page); nothing else of the
// checkpoint leaves this function, because the rest of it is run data and the
// page is answered to whoever holds the link.
func FormPageOf(wait repository.Wait) (json.RawMessage, bool) {
	if len(wait.Checkpoint) == 0 {
		return nil, false
	}
	head, err := readCheckpointHead(wait.Checkpoint)
	if err != nil || len(head.Page) == 0 {
		return nil, false
	}
	return head.Page, true
}

// ResumeAnyMethod is the ResumeMethod of a wait that takes each of ResumeMethods.
const ResumeAnyMethod = "ANY"

// ResumeMethods are the methods that a wait for a call may ask for. HEAD and OPTIONS are
// none of them: programs send those to look at a link.
var ResumeMethods = []string{http.MethodPost, http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete}

// ResumeMethodOf is the method a wait for a call asks for, and empty for any other wait
// and for one that was stored before a wait could ask.
func ResumeMethodOf(wait repository.Wait) string {
	if len(wait.Checkpoint) == 0 {
		return ""
	}
	head, err := readCheckpointHead(wait.Checkpoint)
	if err != nil {
		return ""
	}
	return head.ResumeMethod
}

// ChatPause is what a chat wait holds for the chat that resumes it: the
// message its node sent before waiting, and the items the node was given,
// which the reply is merged onto.
type ChatPause struct {
	Message string
	Items   []workflow.Item
	// ItemsLeftOut is set when there are more items than are read for those
	// who only show the question. ReadChatPause reads them.
	ItemsLeftOut bool
}

// ChatPauseOf reads a chat wait's pause from its checkpoint. It reports false
// for any other wait, and for a checkpoint that cannot be read. Nothing else
// of the checkpoint leaves this function.
func ChatPauseOf(wait repository.Wait) (ChatPause, bool) {
	if wait.Mode != WaitModeChat || len(wait.Checkpoint) == 0 {
		return ChatPause{}, false
	}
	head, err := readCheckpointHead(wait.Checkpoint)
	if err != nil {
		return ChatPause{}, false
	}
	return ChatPause{Message: head.ChatMessage, Items: head.Input["main"], ItemsLeftOut: head.InputLeftOut}, true
}

// ChatQuestionOf reads only the question from a chat wait's checkpoint: the
// read surface polls it while the run waits, and has no use for the items that
// ChatPauseOf reads too.
func ChatQuestionOf(wait repository.Wait) (string, bool) {
	header, ok := chatWaitHeaderOf(wait)
	return header.ChatMessage, ok
}

// chatWaitHeader is what a chat wait's checkpoint says about the wait itself.
type chatWaitHeader struct {
	ChatMessage     string `json:"chatMessage"`
	ContinueAtLimit bool   `json:"continueAtLimit"`
}

func chatWaitHeaderOf(wait repository.Wait) (chatWaitHeader, bool) {
	if wait.Mode != WaitModeChat || len(wait.Checkpoint) == 0 {
		return chatWaitHeader{}, false
	}
	var header chatWaitHeader
	if err := json.Unmarshal(wait.Checkpoint, &header); err != nil {
		return chatWaitHeader{}, false
	}
	return header, true
}

// continuesAtLimit reports whether a wait for a person, in the chat or on the
// approval page, has a deadline its author set as a limit, which continues the
// run when it passes.
func continuesAtLimit(wait repository.Wait) bool {
	if wait.Mode != WaitModeChat && wait.Mode != WaitModeApproval {
		return false
	}
	var header chatWaitHeader
	return json.Unmarshal(wait.Checkpoint, &header) == nil && header.ContinueAtLimit
}

// ChatWaitTimedOut reports whether the last question an execution asked the
// chat went unanswered until its limit, after which the run goes on by
// itself: no message of the visitor's is being answered by it, so the chat's
// next message need not wait for it.
func (service *Service) ChatWaitTimedOut(ctx context.Context, tenant repository.TenantScope, executionID string) (bool, error) {
	wait, err := service.executions.FindLastWaitOfMode(ctx, tenant, executionID, WaitModeChat)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("look up the last chat wait: %w", err)
	}
	return wait.TimedOut(), nil
}

// refuseSuspendInChild turns a wait inside a called sub-workflow into a clear
// failure. The child runs inline in its parent's worker: suspending it would
// snapshot the parent at the calling node and re-execute the child's
// completed nodes on resume — exactly the double-execute the checkpoint
// exists to prevent. A wait belongs in the top-level workflow, not in a
// workflow another workflow calls.
func refuseSuspendInChild(target string, suspended *SuspendError) error {
	node := ""
	if suspended != nil {
		node = suspended.NodeID
	}
	return SuspendInCalledWorkflowError(target, node)
}

// SuspendInCalledWorkflowError is refuseSuspendInChild's error, for a node
// that knows before it suspends that it would be refused: one that tells a
// person how to answer first, like a mail with links to the run's page, asks
// with CalledWorkflow and refuses before saying anything nobody could answer.
func SuspendInCalledWorkflowError(target, node string) error {
	return fmt.Errorf("sub-workflow %q cannot wait: node %q asked to suspend inside a called workflow; move the wait into the calling workflow", target, node)
}

// CalledWorkflow reports whether this run is a sub-workflow (or error
// workflow) another execution called inline: the run refuseSuspendInChild
// fails when it suspends. A called run has its caller's ID, and its stack
// holds the caller's workflows beneath its own.
func (execution ExecutionContext) CalledWorkflow() bool {
	return execution.ParentID != "" || len(execution.Stack) > 1
}

// ResumeLinks is what the read surface shows about how a waiting execution
// continues.
type ResumeLinks struct {
	// ResumeURL is the machine resume link. Every mode has one: a
	// call-resumed wait with a limit is held as a timer, and a call to this
	// link is what ends it early. A wait that serves a hosted form page has
	// that page's address here instead, because only the page resumes it.
	ResumeURL string
	// ResumeMethod is the HTTP method ResumeURL takes, or ResumeAnyMethod. Empty
	// where ResumeURL is a page.
	ResumeMethod string
	// ApprovalURL is the human approval page, for an approval wait only. A
	// timer or webhook wait has no decision to record, and its page offered
	// Approve and Reject buttons that meant nothing.
	ApprovalURL string
	// ResumeAt is when a timer wait (interval, until), or a chat wait with a
	// limit of its own, continues on its own. Nil for the others, whose
	// deadline fails the run rather than resuming it.
	ResumeAt *time.Time
	// ChatMessage is the question a chat wait (a Respond to Chat node) asked,
	// which only the chat's next message answers; ChatWait says whether the
	// wait is one, since a question may be empty.
	ChatMessage string
	ChatWait    bool
	// Question is what a person is asked on the page ResumeURL opens, when the
	// wait is for a decision or a reply rather than for a form's next page.
	Question string
}

// pageQuestion is the question a hosted page puts to whoever opens it, empty
// for a page that is a form's (webhook.FormPage, whose package this one cannot
// import).
func pageQuestion(raw json.RawMessage) string {
	var page struct {
		SendAndWait struct {
			Title   string `json:"title"`
			Message string `json:"message"`
		} `json:"sendAndWait"`
	}
	if json.Unmarshal(raw, &page) != nil {
		return ""
	}
	if page.SendAndWait.Message != "" {
		return page.SendAndWait.Message
	}
	return page.SendAndWait.Title
}

// WaitingLinks returns how a waiting execution continues: its machine resume
// URL, the approval page when it waits on a decision, and the resume time
// when it waits on a timer. It reports false when no unconsumed wait holds
// the execution. The read surface uses it to enrich a waiting execution; the
// checkpoint travels only on the resume path, never here.
func (service *Service) WaitingLinks(ctx context.Context, tenant repository.TenantScope, executionID string) (ResumeLinks, bool) {
	wait, err := service.ActiveWait(ctx, tenant, executionID)
	if err != nil {
		return ResumeLinks{}, false
	}
	if strings.TrimSpace(wait.ResumeToken) == "" {
		return ResumeLinks{}, false
	}
	if wait.Mode == WaitModeChat {
		// Only the chat's next message resumes it: there is no link to give,
		// only the question, read here so a poll looks the wait up once, and
		// when the run goes on without an answer, if it does.
		header, readable := chatWaitHeaderOf(wait)
		links := ResumeLinks{ChatMessage: header.ChatMessage, ChatWait: readable && wait.ConsumedAt == nil}
		if header.ContinueAtLimit {
			resumeAt := wait.ExpiresAt.UTC()
			links.ResumeAt = &resumeAt
		}
		return links, true
	}
	links := ResumeLinks{ResumeURL: service.ResumeURL(wait.ResumeToken), ResumeMethod: cmp.Or(ResumeMethodOf(wait), http.MethodPost)}
	if page, servesPage := FormPageOf(wait); servesPage {
		// A form page is answered only at its own address — the resume URL
		// refuses it — so that is the link that continues this run.
		links.ResumeURL, links.ResumeMethod = service.FormWaitingURL(wait.ResumeToken), ""
		links.Question = pageQuestion(page)
	}
	switch wait.Mode {
	// An unnamed mode is an approval, as the resume handler reads it.
	case WaitModeApproval, "":
		links.ApprovalURL = service.ApprovalURL(wait.ResumeToken)
		if continuesAtLimit(wait) {
			resumeAt := wait.ExpiresAt.UTC()
			links.ResumeAt = &resumeAt
		}
	case WaitModeInterval, WaitModeUntil:
		resumeAt := wait.ExpiresAt.UTC()
		links.ResumeAt = &resumeAt
	}
	return links, true
}
