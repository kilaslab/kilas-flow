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
// No connection stays open meanwhile. Each question is one short request, and
// the answer names the time of the next.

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

	// formAskLongest is the longest time between two questions, for a pause
	// that somebody else may end early.
	formAskLongest = 10 * time.Second

	// formRunPrefix starts the address of a run rather than of a page. No
	// wait's token has a dot in it.
	formRunPrefix = "run."

	// formRunMessageMax bounds the author's words an address carries.
	formRunMessageMax = 500
)

// RanDocument reads the workflow an execution runs.
type RanDocument func(ctx context.Context, tenant repository.TenantScope, executionID string) (workflow.Document, error)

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
	document RanDocument
	catalog  Catalog
	logger   *slog.Logger
	// now is the clock; nil is the wall clock.
	now func() time.Time
}

// NewFormFollow derives its key from secret, which has to be the same on every
// server that shares a database.
func NewFormFollow(secret []byte, catalog Catalog, document RanDocument) (*FormFollow, error) {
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
	return &FormFollow{seal: seal, document: document, catalog: catalog, logger: slog.Default()}, nil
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
	// Since is when the page was submitted, in Unix milliseconds.
	Since int64 `json:"s"`
	// Message is what the author has the form say once it is through, for a
	// run that ends without a page of its own.
	Message     string `json:"m,omitempty"`
	Attribution bool   `json:"a,omitempty"`
}

func (run followedRun) since() time.Time { return time.UnixMilli(run.Since) }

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

// keeps reports whether somebody who submitted a page at since is kept through
// this wait. A wait that serves a page, whoever it is for, is not one: the
// caller has looked at that already.
func (follow *FormFollow) keeps(ctx context.Context, wait repository.Wait, since time.Time) bool {
	if follow == nil || (wait.Mode != engine.WaitModeInterval && wait.Mode != engine.WaitModeUntil) {
		return false
	}
	now := follow.clock()
	if wait.ExpiresAt.Sub(now) > formPauseLongest || wait.ExpiresAt.After(since.Add(formFollowLongest)) {
		return false
	}
	document, err := follow.document(ctx, repository.TenantScope{ID: wait.TenantID}, wait.ExecutionID)
	if err != nil {
		if ctx.Err() == nil {
			follow.logger.Error("the workflow behind a hosted form could not be read", "execution", wait.ExecutionID, "error", err)
		}
		return false
	}
	return follow.leadsToPage(document, wait)
}

// leadsToPage reports whether a page of the form can come after a wait: one
// behind the node that waits, or behind a branch the run has put off.
func (follow *FormFollow) leadsToPage(document workflow.Document, wait repository.Wait) bool {
	var held struct {
		Pending []struct {
			NodeID string `json:"nodeId"`
		} `json:"pending"`
	}
	_ = json.Unmarshal(wait.Checkpoint, &held)
	pages := map[string]bool{}
	for _, node := range document.Nodes {
		pages[node.ID] = servesFormPage(follow.catalog, node)
	}
	next := map[string][]string{}
	for _, connection := range document.Connections {
		next[connection.Source.NodeID] = append(next[connection.Source.NodeID], connection.Target.NodeID)
	}
	ahead := append([]string(nil), next[wait.NodeID]...)
	for _, pending := range held.Pending {
		ahead = append(ahead, pending.NodeID)
	}
	seen := map[string]bool{}
	for len(ahead) > 0 {
		id := ahead[len(ahead)-1]
		ahead = ahead[:len(ahead)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		if pages[id] {
			return true
		}
		ahead = append(ahead, next[id]...)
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
		Tenant: record.TenantID, Execution: record.ID, Since: since.UnixMilli(), Message: message, Attribution: attribution,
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
	message := run.Message
	if message == "" {
		message = "Your response has been recorded."
	}
	if !handler.clock().Before(run.since().Add(formFollowLongest)) {
		// The answers did arrive. Where the run is now is no longer told: an
		// address left in a browser's history is no way into its later pages.
		writeMessage(w, r, http.StatusOK, "Form submitted", message, run.Attribution)
		return
	}
	step := awaitFormStep(r.Context(), handler.waits, handler.formFollow, repository.TenantScope{ID: run.Tenant}, run.Execution, run.since(), formAskBound)
	handler.answerStep(w, r, step, token, message, run.Attribution)
}
