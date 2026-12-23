package webhook

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A workflow may pause between two pages of a hosted form, or before its
// ending: a Wait node set to a few seconds. The pause is a wait like any
// other, held by a timer that knows when it ends, so the person who sent the
// last page is kept: they see that something is going on, and the browser
// asks again when the timer is about to run out.
//
// Three things decide whether somebody is kept. The pause ends soon
// (formPauseLongest), they have not been kept for long already
// (formFollowLongest), and a page of the form can still come after it. A
// pause with nothing but a mail behind it is not worth waiting for, and that
// person is thanked at once.
//
// A Wait that serves a form of its own is a page of this form only while the
// run comes straight to it. After a pause it is taken for somebody else's, a
// manager's say, and the person is thanked instead of being shown it.
//
// No connection stays open meanwhile. Each question is one short request, and
// the answer names the time of the next, which is later the longer the run
// takes.

const (
	// formPauseLongest is the longest pause somebody is kept through.
	formPauseLongest = 2 * time.Minute

	// formFollowLongest is how long after a submission somebody is still
	// kept, however many pauses there are. A workflow may wait ten seconds,
	// look, and wait again for as long as it likes.
	formFollowLongest = 10 * time.Minute

	// formPauseHeld is the rest of a pause that a request sits out rather
	// than answering with a page that is gone a moment later.
	formPauseHeld = 2 * time.Second

	// formAskBound is how long one question for the next page is held open.
	formAskBound = 2 * time.Second

	// formAskShortest and formAskLongest bound the time between two questions
	// about a run that works; the longest is also for a pause that somebody
	// else may end early.
	formAskShortest = 2 * time.Second
	formAskLongest  = 10 * time.Second

	// formLookShortest and formLookLongest bound the time between two looks
	// at a run within one question.
	formLookShortest = 25 * time.Millisecond
	formLookLongest  = 250 * time.Millisecond

	// formAsksPerMinute is how often one run is asked about, by however many
	// open tabs, before they are told to ask later.
	formAsksPerMinute = 30

	// formRunPrefix starts the address of a run rather than of a page. No
	// wait's token has a dot in it.
	formRunPrefix = "run."

	// formRunMessageMax bounds the author's words an address carries. Longer
	// ones are read from the workflow when they are shown.
	formRunMessageMax = 500

	// formPausesRemembered bounds the pauses whose answer is remembered.
	formPausesRemembered = 1000
)

// FollowedRuns reads what following a form needs to know of a run: which
// workflow it ran, and whether it paused. The execution store implements it.
type FollowedRuns interface {
	Get(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
	RanDocument(ctx context.Context, tenant repository.TenantScope, record execution.Record) (workflow.Document, error)
	FindLastWaitOfMode(ctx context.Context, tenant repository.TenantScope, executionID, mode string) (repository.Wait, error)
}

// FormFollow keeps somebody who submitted a page of a hosted form while their
// run pauses. A nil one keeps nobody, and a pause is then answered with the
// thank-you page.
//
// A page after the first is asked again at its own address, whose token the
// submission spent. A form trigger's first page has no such token, so the
// person is given an address made for them: the run and the time, sealed with
// a key every server of the installation has. It opens nothing but this
// question, and it is worth nothing once the time is over. The pause's own
// token would do to find the run, but whoever holds that one can end the
// pause and hand the run items of their own (see /resume).
type FormFollow struct {
	seal     cipher.AEAD
	runs     FollowedRuns
	catalog  Catalog
	triggers *Registry
	logger   *slog.Logger
	// now is the clock; nil is the wall clock.
	now func() time.Time

	// leads remembers, by a wait's ID, whether a page of the form can come
	// after it. A browser asks several times about one pause, and neither the
	// pause nor the workflow its run is pinned to changes in between.
	mu    sync.Mutex
	leads map[uint]bool
}

// NewFormFollow derives its key from secret, which has to be the same on every
// server that shares a database.
func NewFormFollow(secret []byte, catalog Catalog, triggers *Registry, runs FollowedRuns) (*FormFollow, error) {
	if len(secret) < sha256.Size {
		return nil, errors.New("following a form needs a secret of at least 32 bytes")
	}
	key, err := hkdf.Key(sha256.New, secret, nil, "kilasflow/form-follow/v1", 32)
	if err != nil {
		return nil, fmt.Errorf("derive the form follow key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("form follow key: %w", err)
	}
	seal, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("form follow key: %w", err)
	}
	return &FormFollow{seal: seal, runs: runs, catalog: catalog, triggers: triggers, logger: slog.Default(), leads: map[uint]bool{}}, nil
}

// WithLogger sets where faults are reported.
func (follow *FormFollow) WithLogger(logger *slog.Logger) *FormFollow {
	if logger != nil {
		follow.logger = logger
	}
	return follow
}

func (follow *FormFollow) clock() time.Time {
	if follow.now != nil {
		return follow.now()
	}
	return time.Now()
}

// followedRun is what the address made for a first page says.
type followedRun struct {
	Tenant    string `json:"t"`
	Execution string `json:"e"`
	// Workflow, Version and Trigger name what the run runs and the form it
	// began with, so that nobody has to load the run to find out, and so that
	// they are still known when the run is not kept.
	Workflow string `json:"w,omitempty"`
	Version  string `json:"v,omitempty"`
	Trigger  string `json:"n,omitempty"`
	// Since is when the page was submitted, in Unix milliseconds.
	Since int64 `json:"s"`
	// Message is what the author has the form say once it is through, for a
	// run that ends without a page of its own. It is empty when it is too
	// long for an address; see FormFollow.message.
	Message     string `json:"m,omitempty"`
	Attribution bool   `json:"a,omitempty"`
}

func (run followedRun) since() time.Time { return time.UnixMilli(run.Since) }

func (run followedRun) record() execution.Record {
	return execution.Record{ID: run.Execution, TenantID: run.Tenant, WorkflowID: run.Workflow, WorkflowVersionID: run.Version, TriggerNodeID: run.Trigger}
}

// formVisit is somebody who submitted a page and waits to see the next one.
type formVisit struct {
	// run is the execution they wait for. Its workflow version may be empty,
	// when only its ID is known.
	run execution.Record
	// since is when they submitted the page.
	since time.Time
	// page is the wait that served the page, zero for a form trigger's own.
	page repository.Wait
}

func (visit formVisit) tenant() repository.TenantScope {
	return repository.TenantScope{ID: visit.run.TenantID}
}

// token seals a run into an address, or answers "" when it cannot.
func (follow *FormFollow) token(run followedRun) string {
	if follow == nil {
		return ""
	}
	if len(run.Message) > formRunMessageMax {
		run.Message = ""
	}
	plain, err := json.Marshal(run)
	if err != nil {
		return ""
	}
	nonce := make([]byte, follow.seal.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return ""
	}
	return formRunPrefix + base64.RawURLEncoding.EncodeToString(follow.seal.Seal(nonce, nonce, plain, []byte(formRunPrefix)))
}

// open reads an address back. Anything this installation did not seal is
// refused before the database is asked about it.
func (follow *FormFollow) open(token string) (followedRun, bool) {
	if follow == nil {
		return followedRun{}, false
	}
	sealed, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, formRunPrefix))
	if err != nil || len(sealed) < follow.seal.NonceSize() {
		return followedRun{}, false
	}
	nonce, sealed := sealed[:follow.seal.NonceSize()], sealed[follow.seal.NonceSize():]
	plain, err := follow.seal.Open(nil, nonce, sealed, []byte(formRunPrefix))
	if err != nil {
		return followedRun{}, false
	}
	var run followedRun
	if json.Unmarshal(plain, &run) != nil || run.Tenant == "" || run.Execution == "" {
		return followedRun{}, false
	}
	return run, true
}

// document reads the workflow a run runs. The run itself is loaded, with
// everything its nodes put out, only when nobody said which version that is.
func (follow *FormFollow) document(ctx context.Context, run execution.Record) (workflow.Document, error) {
	tenant := repository.TenantScope{ID: run.TenantID}
	if run.WorkflowVersionID == "" {
		stored, err := follow.runs.Get(ctx, tenant, run.ID)
		if err != nil {
			return workflow.Document{}, err
		}
		run = stored
	}
	return follow.runs.RanDocument(ctx, tenant, run)
}

func (follow *FormFollow) unreadable(ctx context.Context, run execution.Record, err error) {
	if ctx.Err() == nil {
		follow.logger.Error("the workflow behind a hosted form could not be read", "execution", run.ID, "error", err)
	}
}

// message is what the author has the form say once it is through.
func (follow *FormFollow) message(ctx context.Context, run followedRun) string {
	if run.Message != "" {
		return run.Message
	}
	document, err := follow.document(ctx, run.record())
	if err != nil {
		follow.unreadable(ctx, run.record(), err)
		return formRecorded
	}
	for _, node := range document.Nodes {
		if node.ID != run.Trigger {
			continue
		}
		if page := follow.triggers.Lookup(node.Type).Page; page != nil && page.Message != nil {
			_, message := page.Message(Delivery{Binding: repository.WebhookBinding{
				TenantID: run.Tenant, WorkflowID: run.Workflow, WorkflowVersionID: run.Version,
				NodeID: node.ID, NodeType: node.Type, Parameters: node.Parameters,
			}})
			return message
		}
	}
	return formRecorded
}

// shows reports whether the page a run waits at is the visitor's to see next.
//
// A send-and-wait page is its message recipient's to answer, so nobody is sent
// on to it. A page of a Form node always is the form's next one. The form of a
// Wait is one too when the run came straight to it, which is how such a form
// has always been followed; behind a pause it is not.
func (follow *FormFollow) shows(ctx context.Context, visit formVisit, wait repository.Wait, raw json.RawMessage) bool {
	if !FollowedByForms(raw) {
		return false
	}
	var page FormPage
	if follow == nil || (json.Unmarshal(raw, &page) == nil && page.Ending != nil) {
		return true
	}
	paused, certain := follow.pausedSince(ctx, visit, wait)
	if !paused && certain {
		return true
	}
	document, err := follow.document(ctx, visit.run)
	if err != nil {
		follow.unreadable(ctx, visit.run, err)
		return false
	}
	for _, node := range document.Nodes {
		if node.ID == wait.NodeID && follow.isFormNode(node) {
			return true
		}
	}
	return !paused && !follow.passedPause(document, visit, wait)
}

// pausedSince reports whether the run was held by a timer between the page
// somebody submitted and this wait. Waits are numbered in the order they
// begin, so no two servers' clocks are compared.
//
// It is not certain when the wait is itself held by a timer, as a form with a
// time limit is: the store then has that one to show and none before it.
func (follow *FormFollow) pausedSince(ctx context.Context, visit formVisit, wait repository.Wait) (paused, certain bool) {
	certain = true
	for _, mode := range []string{engine.WaitModeInterval, engine.WaitModeUntil} {
		last, err := follow.runs.FindLastWaitOfMode(ctx, visit.tenant(), visit.run.ID, mode)
		switch {
		case errors.Is(err, repository.ErrNotFound):
		case err != nil:
			follow.unreadable(ctx, visit.run, err)
			return true, true
		case last.ID == wait.ID:
			certain = false
		case last.ID > visit.page.ID:
			return true, true
		}
	}
	return false, certain
}

// passedPause answers for pausedSince from what the run has completed: a Wait
// that serves no page, behind the page that was submitted.
func (follow *FormFollow) passedPause(document workflow.Document, visit formVisit, wait repository.Wait) bool {
	var held struct {
		Completed map[string]json.RawMessage `json:"completed"`
	}
	if json.Unmarshal(wait.Checkpoint, &held) != nil {
		return true
	}
	from := []string{visit.page.NodeID}
	if visit.page.NodeID == "" {
		from = from[:0]
		for id := range held.Completed {
			from = append(from, id)
		}
	}
	return reaches(document, from, func(node workflow.Node) (found, stop bool) {
		definition, known := follow.catalog.Resolve(node.Type, node.TypeVersion)
		_, completed := held.Completed[node.ID]
		return completed && !node.Disabled && known && definition.FormPageWhen != nil && !definition.FormPageWhen(node.Parameters), false
	})
}

// isFormNode reports whether a node is a page of the multi-page form, or its
// ending, and nothing else.
func (follow *FormFollow) isFormNode(node workflow.Node) bool {
	definition, found := follow.catalog.Resolve(node.Type, node.TypeVersion)
	return found && !node.Disabled && definition.FormPage
}

// keeps reports whether a visitor is kept through this wait. The caller has
// found that it serves no page of theirs.
func (follow *FormFollow) keeps(ctx context.Context, visit formVisit, wait repository.Wait) bool {
	if follow == nil || (wait.Mode != engine.WaitModeInterval && wait.Mode != engine.WaitModeUntil) {
		return false
	}
	if wait.ExpiresAt.Sub(follow.clock()) > formPauseLongest || wait.ExpiresAt.After(visit.since.Add(formFollowLongest)) {
		return false
	}
	follow.mu.Lock()
	leads, known := follow.leads[wait.ID]
	follow.mu.Unlock()
	if known {
		return leads
	}
	document, err := follow.document(ctx, visit.run)
	if err != nil {
		follow.unreadable(ctx, visit.run, err)
		return false
	}
	leads = follow.leadsToPage(document, wait)
	follow.mu.Lock()
	defer follow.mu.Unlock()
	if len(follow.leads) >= formPausesRemembered {
		clear(follow.leads)
	}
	follow.leads[wait.ID] = leads
	return leads
}

// leadsToPage reports whether a page of the form can come after a wait: one
// behind the node that waits, or behind a branch the run has put off. What
// lies behind the form of a Wait does not count, since the visitor is thanked
// there (see shows).
func (follow *FormFollow) leadsToPage(document workflow.Document, wait repository.Wait) bool {
	var held struct {
		Pending []struct {
			NodeID string `json:"nodeId"`
		} `json:"pending"`
	}
	_ = json.Unmarshal(wait.Checkpoint, &held)
	var ahead []string
	for _, connection := range document.Connections {
		if connection.Source.NodeID == wait.NodeID {
			ahead = append(ahead, connection.Target.NodeID)
		}
	}
	for _, pending := range held.Pending {
		ahead = append(ahead, pending.NodeID)
	}
	return reaches(document, ahead, func(node workflow.Node) (found, stop bool) {
		return follow.isFormNode(node), servesFormPage(follow.catalog, node)
	})
}

// reaches walks a workflow from the given nodes on, themselves included, until
// visit finds what it looks for. A node it stops at is not walked past.
func reaches(document workflow.Document, ahead []string, visit func(workflow.Node) (found, stop bool)) bool {
	nodes := map[string]workflow.Node{}
	for _, node := range document.Nodes {
		nodes[node.ID] = node
	}
	next := map[string][]string{}
	for _, connection := range document.Connections {
		next[connection.Source.NodeID] = append(next[connection.Source.NodeID], connection.Target.NodeID)
	}
	seen := map[string]bool{}
	for len(ahead) > 0 {
		id := ahead[len(ahead)-1]
		ahead = ahead[:len(ahead)-1]
		node, known := nodes[id]
		if seen[id] || !known {
			continue
		}
		seen[id] = true
		found, stop := visit(node)
		if found {
			return true
		}
		if !stop {
			ahead = append(ahead, next[id]...)
		}
	}
	return false
}

// askAgainIn is when a browser asks again about a pause that ends at until: a
// moment before, so that its request sits out the rest and the next page
// follows without another one in between.
func (follow *FormFollow) askAgainIn(until time.Time) time.Duration {
	return max(time.Second, min(until.Sub(follow.clock()).Truncate(time.Second)-time.Second, formAskLongest))
}

// WithFormFollow keeps the person who submitted a form trigger's page while
// the run pauses before its next one.
func (handler *Handler) WithFormFollow(follow *FormFollow) *Handler {
	handler.formFollow = follow
	return handler
}

// WithFormFollow keeps the person who submitted one of these pages while the
// run pauses before the next one, and answers the addresses it makes.
func (handler *FormWaiting) WithFormFollow(follow *FormFollow) *FormWaiting {
	handler.formFollow = follow
	return handler
}

// submittedAt is when the page that started a run was submitted. Sending the
// page a second time finds the run of the first, and starts no new clock.
func (follow *FormFollow) submittedAt(record execution.Record) time.Time {
	switch {
	case follow == nil:
		return time.Time{}
	case record.StartedAt.IsZero():
		return follow.clock()
	default:
		return record.StartedAt
	}
}

// followFormRun sends somebody whose run has not reached its next page yet to
// an address they can ask from, and reports whether it did. A redirect, so
// that a reload asks again and does not send the page again.
func (handler *Handler) followFormRun(w http.ResponseWriter, r *http.Request, step formStep, record execution.Record, since time.Time, message string, attribution bool) bool {
	if step.kind != formStepPaused && step.kind != formStepWorking {
		return false
	}
	token := handler.formFollow.token(followedRun{
		Tenant: record.TenantID, Execution: record.ID, Workflow: record.WorkflowID, Version: record.WorkflowVersionID, Trigger: record.TriggerNodeID,
		Since: since.UnixMilli(), Message: message, Attribution: attribution,
	})
	if token == "" {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, engine.FormWaitingPath(token), http.StatusSeeOther)
	return true
}

// serveRun answers an address made by followFormRun: the run's next page once
// it is there, and a page that asks again until then.
func (handler *FormWaiting) serveRun(w http.ResponseWriter, r *http.Request, token string) {
	run, ok := handler.formFollow.open(token)
	if !ok {
		writeFormGone(w, r, http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeMessage(w, r, http.StatusMethodNotAllowed, "Form unavailable", "This form is not available. The link may be wrong, or the form was already answered.", false)
		return
	}
	if !handler.clock().Before(run.since().Add(formFollowLongest)) {
		// The answers did arrive. Where the run is now is no longer told: an
		// address left in a browser's history is no way into its later pages.
		writeMessage(w, r, http.StatusOK, "Form submitted", handler.formFollow.message(r.Context(), run), run.Attribution)
		return
	}
	if !handler.admitAsk(w, r, run.record(), token) {
		return
	}
	visit := formVisit{run: run.record(), since: run.since()}
	step := awaitFormStep(r.Context(), handler.waits, handler.formFollow, visit, formAskBound)
	message := ""
	if step.kind == formStepFinished || step.kind == formStepElsewhere {
		message = handler.formFollow.message(r.Context(), run)
	}
	handler.answerStep(w, r, step, visit, token, message, run.Attribution)
}
