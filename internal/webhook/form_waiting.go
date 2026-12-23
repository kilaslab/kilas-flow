package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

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
}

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
			writeFormGone(w, r, http.StatusNotFound)
			return
		}
		if page.Ending != nil {
			// Shown before and opened again, by a reload or a tab restored:
			// the author's own last screen, not a thank-you of the server's.
			writeEnding(w, r, *page.Ending)
			return
		}
		handler.follow(w, r, wait, *wait.ConsumedAt, token, formAskBound, page.Form.Attribution)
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
		// still been shown: the page is answered either way.
		if _, _, err := handler.waits.ResumePassthrough(r.Context(), "", token, false); err != nil &&
			!errors.Is(err, repository.ErrWaitConsumed) && !errors.Is(err, repository.ErrWaitExpired) {
			handler.logger.Error("a form ending could not resume its run", "execution", wait.ExecutionID, "node", wait.NodeID, "error", err)
		}
		writeEnding(w, r, *page.Ending)
		return
	}
	// Posts back to its own address: the page needs nothing but its token.
	writePage(w, http.StatusOK, renderForm(pageLanguage(r), page.Form, "", nil, nil))
}

func (handler *FormWaiting) submit(w http.ResponseWriter, r *http.Request, token string) {
	ctx := r.Context()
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
	raw, err := io.ReadAll(io.LimitReader(r.Body, handler.limits.MaxBodyBytes+1))
	if err != nil || int64(len(raw)) > handler.limits.MaxBodyBytes {
		writeMessage(w, r, http.StatusRequestEntityTooLarge, "Submission rejected", "The submission is larger than this form accepts.", page.Form.Attribution)
		return
	}
	fields := SubmissionFields(decodeBody(raw, r.Header.Get("Content-Type")), handler.clock())
	pinHiddenFields(page.Form, fields)
	if missing := MissingRequiredFields(page.Form, fields); len(missing) > 0 {
		writePage(w, http.StatusBadRequest, renderForm(pageLanguage(r), page.Form, "", fields, missing))
		return
	}
	// The checked fields go to the run as items, on the server's own path:
	// the resume URL would read a body as a webhook call, not as items.
	output := workflow.NodeOutput{{workflow.Item{JSON: fields}}}
	if _, _, err := handler.waits.ResumeItems(ctx, "", token, output, false); err != nil {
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
	handler.follow(w, r, wait, handler.clock(), token, handler.limits.ResponseTimeout, page.Form.Attribution)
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

// follow answers a browser whose submission, at since, resumed a run, once
// the run stops again or the bound runs out.
func (handler *FormWaiting) follow(w http.ResponseWriter, r *http.Request, wait repository.Wait, since time.Time, token string, bound time.Duration, attribution bool) {
	step := awaitFormStep(r.Context(), handler.waits, handler.formFollow, repository.TenantScope{ID: wait.TenantID}, wait.ExecutionID, since, bound)
	handler.answerStep(w, r, step, token, "Your response has been recorded.", attribution)
}

// answerStep answers for where a run stood. While there is no page to show
// yet, that is a page which asks again at the token's own address.
func (handler *FormWaiting) answerStep(w http.ResponseWriter, r *http.Request, step formStep, token, message string, attribution bool) {
	again := 2 * time.Second
	switch step.kind {
	case formStepPaused:
		again = handler.formFollow.askAgainIn(step.until)
	case formStepWorking:
	default:
		answerFormStep(w, r, step, "Form submitted", message, attribution)
		return
	}
	address := engine.FormWaitingPath(token)
	// The header and not a meta element: browsers ignore that one on a page
	// whose sandbox allows no script, which is every page here.
	w.Header().Set("Refresh", strconv.Itoa(int(again/time.Second))+"; url="+address)
	writePage(w, http.StatusAccepted, renderFormWorking(pageLanguage(r), address))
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
// keep, which may be nil, decides whether a pause that began after the
// submission at since is worth staying for. The end of one is sat out here, a
// little past the bound if it takes that.
func awaitFormStep(ctx context.Context, follower FormFollower, keep *FormFollow, tenant repository.TenantScope, executionID string, since time.Time, bound time.Duration) formStep {
	deadline := time.Now().Add(bound)
	latest := deadline.Add(formPauseHeld)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	var kept uint
	for {
		status, _, err := follower.ExecutionState(ctx, tenant, executionID)
		if err == nil {
			switch status {
			case execution.StatusWaiting:
				wait, err := follower.ActiveWait(ctx, tenant, executionID)
				if err == nil && strings.TrimSpace(wait.ResumeToken) != "" {
					// A send-and-wait page is its message recipient's to
					// answer, so the submitter is not sent on to it.
					if raw, ok := engine.FormPageOf(wait); ok && FollowedByForms(raw) {
						return formStep{kind: formStepPage, token: wait.ResumeToken}
					}
					if kept != wait.ID {
						if !keep.keeps(ctx, wait, since) {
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
					if !sleepUntil(ctx, rest) {
						return formStep{kind: formStepWorking}
					}
				}
			case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
				return formStep{kind: formStepFinished, status: status}
			}
		}
		if !time.Now().Before(deadline) {
			return formStep{kind: formStepWorking}
		}
		select {
		case <-ctx.Done():
			return formStep{kind: formStepWorking}
		case <-ticker.C:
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
	step := awaitFormStep(watching, follower, nil, tenant, executionID, time.Time{}, handler.limits.ResponseTimeout)
	select {
	case response := <-published:
		return step, handler.withFile(response, binding.TenantID, executionID), true
	default:
	}
	if record, err := handler.runner.Get(ctx, tenant, executionID); err == nil {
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
