package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Multi-page hosted forms: the pages a waiting execution serves after its form
// trigger, n8n's "Next Form Page" and "Form Ending", and the form a Wait set to
// resume on a form declares.
//
// The flow is n8n's, done with this server's durable waits. A Form node
// suspends its execution with the page it rendered (engine.SuspendError.Page),
// and the page is served at /form-waiting/<token>, where the token is that
// wait's own resume token: unguessable, scoped to the one execution and spent
// by the submission. A submission resumes the wait with the submitted fields
// as the node's output, then the same request follows the run until it stops
// again — at the next page, which the browser is redirected to, at an ending,
// or at the end of the run — so one browser session walks the whole form
// without ever being told an execution id.
//
// Every page is KilasFlow's own markup under the hosted-page policy, with the
// author's text escaped, exactly as the trigger's own page is.

// FormFollower is the slice of the engine that finds where a run stopped
// after a form was submitted. The engine's Service implements it; the trigger
// boundary uses it only when its runner does.
type FormFollower interface {
	ExecutionState(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Status, bool, error)
	ActiveWait(ctx context.Context, tenant repository.TenantScope, executionID string) (repository.Wait, error)
}

// FormWaits is everything the hosted form pages need from the engine: finding
// a wait by its token, resuming it, and following the run afterwards.
type FormWaits interface {
	FormFollower
	WaitInfo(ctx context.Context, callerTenant, token string) (repository.Wait, error)
	ResumeItems(ctx context.Context, callerTenant, token string, output workflow.NodeOutput, viaEmbed bool) (repository.Wait, execution.Record, error)
	ResumePassthrough(ctx context.Context, callerTenant, token string, viaEmbed bool) (repository.Wait, execution.Record, error)
}

// FormWaiting serves the hosted pages of waiting executions under
// engine.FormWaitingPrefix.
type FormWaiting struct {
	waits  FormWaits
	limits Limits
	logger *slog.Logger
	// embedded reports whether a request arrived on an embed session. A page
	// is refused to one, as the resume URL is: resuming someone else's wait
	// from inside a host page is the confused-deputy shape the embed
	// restriction exists to stop. Nil reads every request as not embedded.
	embedded func(context.Context) bool
	// now is the clock expiry is read against; nil is the wall clock.
	now func() time.Time
	// formFollow keeps somebody whose run pauses between two pages. Nil
	// thanks them instead.
	formFollow *FormFollow
	// files reads the files of a page (see WithUploads). Nil takes none.
	files *Handler
	// asks counts how often the browsers that wait for a run ask about it.
	asks tenantLimitStores
}

// formRecorded is what a form says when its author wrote nothing else.
const formRecorded = "Your response has been recorded."

// NewFormWaiting builds the hosted form page handler. A nil waits answers
// every page as unavailable rather than half-working.
func NewFormWaiting(waits FormWaits, limits Limits) *FormWaiting {
	if limits.MaxBodyBytes <= 0 {
		limits.MaxBodyBytes = DefaultLimits().MaxBodyBytes
	}
	if limits.ResponseTimeout <= 0 {
		limits.ResponseTimeout = DefaultLimits().ResponseTimeout
	}
	return &FormWaiting{waits: waits, limits: limits, logger: slog.Default()}
}

// WithEmbedCheck names how to recognise a request made on an embed session.
func (handler *FormWaiting) WithEmbedCheck(embedded func(context.Context) bool) *FormWaiting {
	handler.embedded = embedded
	return handler
}

// WithLogger sets where faults are reported.
func (handler *FormWaiting) WithLogger(logger *slog.Logger) *FormWaiting {
	if logger != nil {
		handler.logger = logger
	}
	return handler
}

func (handler *FormWaiting) clock() time.Time {
	if handler.now != nil {
		return handler.now()
	}
	return time.Now()
}

// ServeHTTP answers GET (the page) and POST (its submission) for one token.
func (handler *FormWaiting) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w = &sandboxedWriter{ResponseWriter: w}
	// The token in this address is a live capability: a spent page follows
	// to the run's next one. Nothing reached from a page — a redirect
	// ending's destination above all — is told the address it came from.
	w.Header().Set("Referrer-Policy", "no-referrer")
	if handler.waits == nil {
		writeMessage(w, r, http.StatusServiceUnavailable, "Form unavailable", "Hosted forms are not available on this instance.", false)
		return
	}
	token := strings.Trim(strings.TrimPrefix(r.URL.Path, engine.FormWaitingPrefix), "/")
	if token == "" || strings.Contains(token, "/") {
		writeFormGone(w, r, http.StatusNotFound)
		return
	}
	if handler.embedded != nil && handler.embedded(r.Context()) {
		writeMessage(w, r, http.StatusForbidden, "Form unavailable", "This form cannot be answered from an embedded session.", false)
		return
	}
	if strings.HasPrefix(token, formRunPrefix) {
		handler.serveRun(w, r, token)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		handler.servePage(w, r, token)
	case http.MethodPost:
		handler.submit(w, r, token)
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		writeMessage(w, r, http.StatusMethodNotAllowed, "Form unavailable", "A form page answers GET and POST.", false)
	}
}

// lookup reads the wait a token names and the page it serves. A token that
// names no wait, or a wait that serves no page — an approval, a webhook or a
// plain timer — is answered as not found: this surface only ever shows forms,
// and confirming that some other kind of wait exists would be an oracle.
//
// When there is no page to show, lookup has answered the request.
func (handler *FormWaiting) lookup(w http.ResponseWriter, r *http.Request, token string) (repository.Wait, FormPage, bool) {
	wait, err := handler.waits.WaitInfo(r.Context(), "", token)
	if err != nil && !errors.Is(err, repository.ErrWaitNotFound) && !errors.Is(err, repository.ErrNotFound) {
		// The form may well be there: telling the person who holds the link
		// that it is gone would have them give up on it.
		handler.logger.Error("a hosted form page could not be read", "error", err)
		w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		writeMessage(w, r, http.StatusServiceUnavailable, "Form unavailable", "This form could not be opened just now. Please try again in a moment.", false)
		return repository.Wait{}, FormPage{}, false
	}
	if err != nil {
		writeFormGone(w, r, http.StatusNotFound)
		return repository.Wait{}, FormPage{}, false
	}
	raw, ok := engine.FormPageOf(wait)
	if !ok {
		writeFormGone(w, r, http.StatusNotFound)
		return repository.Wait{}, FormPage{}, false
	}
	var page FormPage
	if err := json.Unmarshal(raw, &page); err != nil {
		handler.logger.Error("a hosted form page could not be decoded", "execution", wait.ExecutionID, "node", wait.NodeID, "error", err)
		writeFormGone(w, r, http.StatusNotFound)
		return repository.Wait{}, FormPage{}, false
	}
	return wait, page, true
}

func (handler *FormWaiting) servePage(w http.ResponseWriter, r *http.Request, token string) {
	wait, page, found := handler.lookup(w, r, token)
	if !found {
		return
	}
	if page.SendAndWait != nil {
		handler.serveSendAndWait(w, r, wait, page)
		return
	}
	if wait.ConsumedAt != nil {
		// A spent page is how the browser that submitted it finds the next
		// one: the submission's own answer may have timed out before the run
		// stopped, and the page it showed reloads from here. Only a spent
		// *form* page follows — lookup refused every other wait — and only
		// within its own execution, and only for as long as the page itself
		// would have been answerable: a link copied from a browser history
		// does not lead into the run's later pages for good.
		if !handler.clock().Before(wait.ExpiresAt) {
			status := http.StatusNotFound
			if wait.TimedOut() {
				status = http.StatusGone
			}
			writeFormGone(w, r, status)
			return
		}
		if page.Ending != nil {
			// Shown before and opened again, by a reload or a tab restored:
			// the author's own last screen, not a thank-you of the server's.
			writeWaitEnding(w, r, wait, *page.Ending)
			return
		}
		if wait.Outcome == repository.WaitOutcomeCancelled {
			// Nobody answered it, so there is no run to follow.
			writeMessage(w, r, http.StatusGone, "Form unavailable", "This form was cancelled and can no longer be submitted.", false)
			return
		}
		visit := formVisit{
			run:   execution.Record{ID: wait.ExecutionID, TenantID: wait.TenantID, WorkflowID: wait.WorkflowID},
			since: *wait.ConsumedAt, page: wait,
		}
		if !handler.admitAsk(w, r, visit.run, token) {
			return
		}
		bound := formAskBound
		if handler.clock().Sub(visit.since) >= formFollowLongest {
			// Still a way to a page that is there, but no longer waited for.
			bound = 0
		}
		handler.follow(w, r, visit, token, bound, page.Form.Attribution)
		return
	}
	if !handler.clock().Before(wait.ExpiresAt) {
		writeFormGone(w, r, http.StatusGone)
		return
	}
	if page.Ending != nil {
		if r.Method == http.MethodHead {
			// A HEAD is a probe, not a visit: it must not end the wait.
			writePage(w, http.StatusOK, nil)
			return
		}
		// Shown once, and then the run goes on with what reached the ending,
		// which is what n8n's form ending does. A resume that loses a race
		// with another visit, or with the ending's own hold running out, has
		// still been shown: the page is answered either way. One that loses
		// it to somebody stopping the run has not.
		_, _, err := handler.waits.ResumePassthrough(r.Context(), "", token, false)
		switch {
		case err == nil, errors.Is(err, repository.ErrWaitExpired):
		case errors.Is(err, repository.ErrWaitConsumed):
			if settled, err := handler.waits.WaitInfo(r.Context(), "", token); err == nil {
				wait = settled
			}
		default:
			handler.logger.Error("a form ending could not resume its run", "execution", wait.ExecutionID, "node", wait.NodeID, "error", err)
		}
		writeWaitEnding(w, r, wait, *page.Ending)
		return
	}
	// Posts back to its own address: the page needs nothing but its token.
	writePage(w, http.StatusOK, renderForm(pageLanguage(r), handler.withFileLimit(page.Form), "", nil, nil))
}

func (handler *FormWaiting) submit(w http.ResponseWriter, r *http.Request, token string) {
	wait, page, found := handler.lookup(w, r, token)
	if !found {
		return
	}
	if page.SendAndWait != nil {
		handler.submitSendAndWait(w, r, token, wait, page)
		return
	}
	if wait.ConsumedAt != nil || page.Ending != nil {
		// Submitted already (a double click, a back button) or an ending
		// with nothing to submit: show whatever the page now is.
		http.Redirect(w, r, engine.FormWaitingPath(token), http.StatusSeeOther)
		return
	}
	if !handler.clock().Before(wait.ExpiresAt) {
		writeFormGone(w, r, http.StatusGone)
		return
	}
	// As at the trigger: a stop does not end the reading of what was sent, and
	// once it is all here neither does somebody who leaves.
	released := r
	r, release := unstopped(r)
	defer release()
	defer func() { BodyOf(r).Done() }()
	body, upload, err := handler.readAnswers(w, r, released, wait, page.Form, func(field FormField) string { return field.Label })
	if err != nil {
		status, title, message := unreadForm(err)
		retryAfter(w, status)
		writeMessage(w, r, status, title, message, page.Form.Attribution)
		return
	}
	defer handler.discardAnswers(wait, upload)
	fields := SubmissionFields(body, handler.clock())
	pinHiddenFields(page.Form, fields)
	if missing := MissingRequiredFields(page.Form, fields); len(missing) > 0 {
		writePage(w, http.StatusBadRequest, renderForm(pageLanguage(r), handler.withFileLimit(page.Form), "", fields, missing))
		return
	}
	TypedAnswers(page.Form, fields)
	// The checked fields go to the run as items, on the server's own path:
	// the resume URL would read a body as a webhook call, not as items.
	run, err := handler.resumeAnswered(r, token, wait, fields, upload)
	if err != nil {
		switch {
		case errors.Is(err, repository.ErrWaitConsumed), errors.Is(err, engine.ErrWaitConsumed):
			http.Redirect(w, r, engine.FormWaitingPath(token), http.StatusSeeOther)
		case errors.Is(err, repository.ErrWaitExpired), errors.Is(err, engine.ErrWaitExpired):
			writeFormGone(w, r, http.StatusGone)
		case errors.Is(err, repository.ErrWaitNotFound), errors.Is(err, engine.ErrWaitNotFound):
			writeFormGone(w, r, http.StatusNotFound)
		case errors.Is(err, engine.ErrWaitBadOutput):
			writeMessage(w, r, http.StatusBadRequest, "Submission rejected", "The submission could not be read.", page.Form.Attribution)
		default:
			handler.logger.Error("a hosted form submission could not resume its run", "execution", wait.ExecutionID, "node", wait.NodeID, "error", err)
			writeMessage(w, r, http.StatusInternalServerError, "Submission failed", "Your answers could not be recorded. Please try again.", page.Form.Attribution)
		}
		return
	}
	handler.follow(w, released, formVisit{run: run, since: handler.clock(), page: wait}, token, handler.limits.ResponseTimeout, page.Form.Attribution)
}

// resumeAnswered resumes a run with what somebody answered on its page, as one
// item with the files that came with it.
func (handler *FormWaiting) resumeAnswered(r *http.Request, token string, wait repository.Wait, answer map[string]any, upload *chatfiles.Upload) (run execution.Record, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancel()
	defer BodyOf(r).Done()
	err = upload.HandOver(wait.ExecutionID, waitRefused, func(files map[string]workflow.BinaryRef) (err error) {
		_, run, err = handler.waits.ResumeItems(ctx, "", token, workflow.NodeOutput{{workflow.Item{JSON: answer, Binary: files}}}, false)
		return err
	})
	return run, err
}

// waitRefused reports an answer that a wait did not take.
func waitRefused(err error) bool {
	for _, refusal := range []error{
		repository.ErrWaitConsumed, engine.ErrWaitConsumed, repository.ErrWaitExpired, engine.ErrWaitExpired,
		repository.ErrWaitNotFound, engine.ErrWaitNotFound, engine.ErrWaitBadOutput, engine.ErrWaitEmbedDenied,
	} {
		if errors.Is(err, refusal) {
			return true
		}
	}
	return false
}

// pinHiddenFields puts each hidden field's own value into a submission,
// whatever the browser sent under its name.
//
// A waiting page is rendered by the run and stored with the wait, so the
// value a hidden field carries is already known here; the copy in the page's
// markup is only what n8n's browser round trip needs. Reading it back from
// the post would let the person filling the form in rewrite a value the
// workflow put there — a price, an id carried from an earlier page — which is
// exactly what a hidden field promises they cannot do.
func pinHiddenFields(form Form, fields map[string]any) {
	for _, field := range form.Fields {
		if field.Kind == formFieldHidden {
			fields[field.Label] = field.Value
		}
	}
}

// follow answers a browser whose submission resumed a run, once the run stops
// again or the bound runs out.
func (handler *FormWaiting) follow(w http.ResponseWriter, r *http.Request, visit formVisit, token string, bound time.Duration, attribution bool) {
	step := awaitFormStep(r.Context(), handler.waits, handler.formFollow, visit, bound)
	handler.answerStep(w, r, step, visit, token, formRecorded, attribution)
}

// answerStep answers for where a run stood. While there is no page to show
// yet, that is a page which asks again at the token's own address: seldom of a
// run that has worked for long, and no more once formFollowLongest is over.
func (handler *FormWaiting) answerStep(w http.ResponseWriter, r *http.Request, step formStep, visit formVisit, token, message string, attribution bool) {
	waited := handler.clock().Sub(visit.since)
	switch {
	case step.kind == formStepPaused:
		writeFormWorking(w, r, http.StatusAccepted, token, handler.formFollow.askAgainIn(step.until))
	case step.kind == formStepWorking && waited < formFollowLongest:
		writeFormWorking(w, r, http.StatusAccepted, token, min(max(waited/10, formAskShortest), formAskLongest))
	default:
		if message == "" {
			message = formRecorded
		}
		answerFormStep(w, r, step, "Form submitted", message, attribution)
	}
}

// writeFormWorking answers with the page that has the browser ask again.
func writeFormWorking(w http.ResponseWriter, r *http.Request, status int, token string, again time.Duration) {
	address := engine.FormWaitingPath(token)
	// The header and not a meta element: browsers ignore that one on a page
	// whose sandbox allows no script, which is every page here.
	w.Header().Set("Refresh", strconv.Itoa(int(again/time.Second))+"; url="+address)
	writePage(w, status, renderFormWorking(pageLanguage(r), address))
}

// admitAsk spends one of the questions a run's visitors have. Past them the
// answer is the same page, asked for later, and nobody loses their place. The
// count is the run's and not the caller's network's: behind a proxy, or in one
// office, all visitors of a form can share an address.
func (handler *FormWaiting) admitAsk(w http.ResponseWriter, r *http.Request, run execution.Record, token string) bool {
	allowed, retryAfter, err := handler.asks.store("form", run.TenantID, callerBucketsPerTenant, true).
		Spend(r.Context(), run.TenantID, run.ID, formAsksPerMinute, formAsksPerMinute/time.Minute.Seconds(), time.Now())
	if err != nil || allowed {
		return true
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(max(retryAfter, time.Second)/time.Second)))
	writeFormWorking(w, r, http.StatusTooManyRequests, token, formAskLongest)
	return false
}

// formStepKind is where a run stood when the boundary stopped watching it.
type formStepKind int

const (
	// formStepPage: the run waits on a hosted form page (or an ending).
	formStepPage formStepKind = iota
	// formStepElsewhere: the run waits, but not on a form — a timer, an
	// approval, a webhook — so there is no next page to show.
	formStepElsewhere
	// formStepPaused: the run waits on a timer that ends soon, with a page of
	// the form behind it (see FormFollow).
	formStepPaused
	// formStepFinished: the run ended.
	formStepFinished
	// formStepWorking: the bound ran out with the run still going, or the
	// browser went away.
	formStepWorking
)

type formStep struct {
	kind   formStepKind
	token  string
	status execution.Status
	// until is when a pause ends.
	until time.Time
}

// awaitFormStep watches one execution until it stops at a form page, stops
// elsewhere, ends, or the bound runs out.
//
// The status read is the cheap one (no node runs, no payloads), and the wait
// row is read only once the status says the run is waiting, which is set in
// the same transaction that writes the row. A run that was just resumed reads
// queued in that same transaction, so the spent wait it was holding is never
// mistaken for the next one.
//
// It looks often at first, so that a quick run is answered as soon as it is
// there, and less often the longer the run takes: a tenth of the time since
// the submission, between formLookShortest and formLookLongest.
//
// keep, which may be nil, decides whether a page or a pause that came after
// the submission is the visitor's to see or to stay for. The end of a pause is
// sat out here, a little past the bound if it takes that.
func awaitFormStep(ctx context.Context, follower FormFollower, keep *FormFollow, visit formVisit, bound time.Duration) formStep {
	tenant, executionID := visit.tenant(), visit.run.ID
	deadline := time.Now().Add(bound)
	latest := deadline.Add(formPauseHeld)
	working := visit.since
	if working.IsZero() {
		working = time.Now()
	}
	var kept uint
	for {
		status, _, err := follower.ExecutionState(ctx, tenant, executionID)
		if errors.Is(err, repository.ErrNotFound) {
			// A run that its workflow's settings do not keep is deleted a few
			// minutes after it ended. Every run was stored before anybody was
			// told of it, so this one is over.
			return formStep{kind: formStepFinished, status: execution.StatusSucceeded}
		}
		if err == nil {
			switch status {
			case execution.StatusWaiting:
				wait, err := follower.ActiveWait(ctx, tenant, executionID)
				if err == nil && strings.TrimSpace(wait.ResumeToken) != "" {
					if kept != wait.ID {
						if raw, ok := engine.FormPageOf(wait); ok && keep.shows(ctx, visit, wait, raw) {
							return formStep{kind: formStepPage, token: wait.ResumeToken}
						}
						if !keep.keeps(ctx, visit, wait) {
							return formStep{kind: formStepElsewhere, status: status}
						}
						kept = wait.ID
					}
					rest := wait.ExpiresAt.Sub(keep.clock())
					if rest > formPauseHeld {
						return formStep{kind: formStepPaused, until: wait.ExpiresAt}
					}
					// What the run does next needs a moment after the timer.
					if end := time.Now().Add(rest + time.Second); end.After(deadline) {
						deadline = end
						if deadline.After(latest) {
							deadline = latest
						}
					}
					if rest > 0 {
						if !sleepUntil(ctx, rest) {
							return formStep{kind: formStepWorking}
						}
						working = time.Now()
					}
				}
			case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
				return formStep{kind: formStepFinished, status: status}
			}
		}
		if !time.Now().Before(deadline) {
			return formStep{kind: formStepWorking}
		}
		if !sleepUntil(ctx, min(max(time.Since(working)/10, formLookShortest), formLookLongest)) {
			return formStep{kind: formStepWorking}
		}
	}
}

// sleepUntil waits for rest to pass, and reports false when ctx ended first.
func sleepUntil(ctx context.Context, rest time.Duration) bool {
	if rest <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(rest)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// awaitFormAnswer is awaitFormStep for a form that a Respond to Webhook node
// may answer, which it does the moment it runs, whatever the run does after.
//
// The answer is read off the node's run too, once the watching ends: an event
// from another process carries no body (see respondFromExecution).
func (handler *Handler) awaitFormAnswer(ctx context.Context, follower FormFollower, binding repository.WebhookBinding, executionID string) (formStep, nodeResponse, bool) {
	tenant := repository.TenantScope{ID: binding.TenantID}
	watching, stop := context.WithCancel(ctx)
	defer stop()
	published := make(chan nodeResponse, 1)
	if handler.events != nil {
		// Subscribing replays the events already retained for this run, so an
		// answer published before this line is not missed.
		subscription := handler.events.Subscribe(binding.TenantID, executionID, 0)
		defer subscription.Close()
		go func() {
			for {
				select {
				case event, open := <-subscription.Events():
					if !open {
						return
					}
					if response, found := responseFromEvent(event); found {
						published <- response
						stop()
						return
					}
				case <-watching.Done():
					return
				}
			}
		}()
	}
	step := awaitFormStep(watching, follower, nil, formVisit{run: execution.Record{ID: executionID, TenantID: tenant.ID}}, handler.limits.ResponseTimeout)
	select {
	case response := <-published:
		return step, handler.withFile(response, binding.TenantID, executionID), true
	default:
	}
	if record, held, err := handler.finishedRun(ctx, tenant, executionID, answerFrom{responses: true, first: true}); err == nil {
		defer held.Close()
		if response, found := findResponse(record.NodeRuns); found {
			return step, handler.withFile(response, binding.TenantID, executionID), true
		}
	}
	return step, nodeResponse{}, false
}

// answerFormStep writes the answer for where the run stood. A next page is a
// 303 to its own address, so a reload never re-posts the page just submitted.
// A run with no page yet is answered with the acknowledgement; whoever has an
// address to ask again from sends the person there first (see answerStep and
// followFormRun).
func answerFormStep(w http.ResponseWriter, r *http.Request, step formStep, title, message string, attribution bool) {
	switch step.kind {
	case formStepPage:
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, engine.FormWaitingPath(step.token), http.StatusSeeOther)
	case formStepFinished:
		if step.status != execution.StatusSucceeded {
			writeMessage(w, r, http.StatusInternalServerError, "Problem submitting response",
				"Your answers were received, but the workflow behind this form did not finish.", attribution)
			return
		}
		writeMessage(w, r, http.StatusOK, title, message, attribution)
	default:
		writeMessage(w, r, http.StatusOK, title, message, attribution)
	}
}

// writeWaitEnding answers with the ending a wait holds, unless the run was
// stopped while nobody had opened it yet. What the author has it say (a table
// is booked, a payment went through) is then not so, and the visitor reads
// what they read of any other run that was stopped. A run stopped after its
// ending was shown changes nothing: that screen was theirs already.
func writeWaitEnding(w http.ResponseWriter, r *http.Request, wait repository.Wait, ending FormEnding) {
	if wait.Outcome == repository.WaitOutcomeCancelled {
		answerFormStep(w, r, formStep{kind: formStepFinished, status: execution.StatusCancelled}, "", "", ending.Attribution)
		return
	}
	writeEnding(w, r, ending)
}

// writeEnding answers with a form's ending: a redirect to the author's address
// when it is one a page may send a person to, the ending page otherwise.
func writeEnding(w http.ResponseWriter, r *http.Request, ending FormEnding) {
	if ending.RespondWith == FormEndingRedirect {
		if target := ending.RedirectTarget(); target != "" {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Location", target)
			w.WriteHeader(http.StatusSeeOther)
			return
		}
	}
	writePage(w, http.StatusOK, renderFormEnding(pageLanguage(r), ending))
}

// writeFormGone answers a page that cannot be shown. Unknown, not-a-form and
// spent-beyond-following all read the same, so a link reveals nothing about
// the execution it once belonged to.
func writeFormGone(w http.ResponseWriter, r *http.Request, status int) {
	message := "This form is not available. The link may be wrong, or the form was already answered."
	if status == http.StatusGone {
		message = "This form has expired and can no longer be submitted."
	}
	writeMessage(w, r, status, "Form unavailable", message, false)
}
