// Resume HTTP surface: one unguessable single-use URL per suspended execution.
//
// Served from its own /resume prefix, beside /webhook, and never modelled as
// a webhook binding: the bindings route index is unique on (method, path), so
// every suspended execution contending for one route would collide there.
//
// The token is a bearer capability. A request carrying no identity resumes
// whoever the token names; a request carrying a tenant must own the wait or
// it answers exactly like an unknown token, so tokens cannot oracle other
// tenants' executions. Refusals are distinct and stable: unknown (404),
// already-answered (409) and expired (410) each keep their answer on repeat,
// and an embed-denied call (403) never consumes, so it stays resumable.
//
// Nothing here serves the checkpoint: it is run data, and these calls are
// answered to whoever holds the token link.
package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/api/middleware"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/webhook"
)

// ResumePrefix is the HTTP prefix the per-execution resume URLs live under.
const ResumePrefix = engine.ResumePrefix

// ResumeService is the narrow durable-wait surface the resume handler needs.
// The concrete worker remains independent from routing and its storage layer.
type ResumeService interface {
	WaitInfo(ctx context.Context, callerTenant, token string) (repository.Wait, error)
	ResumeApproval(ctx context.Context, callerTenant, token string, decision engine.ApprovalDecision, viaEmbed bool) (repository.Wait, execution.Record, error)
	ResumeCall(ctx context.Context, callerTenant, token string, call engine.WebhookCall, viaEmbed bool) (repository.Wait, execution.Record, error)
	ResumeCallback(ctx context.Context, callerTenant, token string, answer map[string]any, viaEmbed bool) (repository.Wait, execution.Record, error)
}

// Resume answers the per-execution resume URLs.
type Resume struct {
	service ResumeService
	tenants TenantResolver
	// maxBodyBytes bounds what one call may post. A call to the resume URL is
	// a webhook call, so it takes the Webhook trigger's own limit.
	maxBodyBytes int64
}

// NewResume constructs the resume handler. A nil service leaves the prefix
// answering "unavailable" rather than half-working.
func NewResume(service ResumeService, tenants TenantResolver) *Resume {
	if tenants == nil {
		tenants = defaultTenantResolver{}
	}
	return &Resume{service: service, tenants: tenants, maxBodyBytes: webhook.DefaultLimits().MaxBodyBytes}
}

// WithMaxBodyBytes sets the largest body a resume call may post; a value
// below one keeps the Webhook trigger's default.
func (handler *Resume) WithMaxBodyBytes(limit int64) *Resume {
	if limit > 0 {
		handler.maxBodyBytes = limit
	}
	return handler
}

// resumeInfoSuffix after a resume URL asks what waits there, and never resumes it. No
// token has a slash in it.
const resumeInfoSuffix = "/info"

// Handler answers /resume/{token} and /resume/{token}/info. A wait for a call goes on
// with the method its step asks for; any other goes on with POST, and a GET shows its
// info, which approval pages of before /info ask for. Any other shape under the prefix is
// not a resume URL.
func (handler *Resume) Handler() http.Handler {
	return http.HandlerFunc(handler.serve)
}

func (handler *Resume) serve(writer http.ResponseWriter, request *http.Request) {
	if handler.service == nil {
		writeResumeProblem(writer, request, http.StatusServiceUnavailable, "wait.unavailable", "approval resume is not configured on this instance")
		return
	}
	token := strings.TrimPrefix(request.URL.Path, ResumePrefix)
	token, looks := strings.CutSuffix(strings.Trim(token, "/"), resumeInfoSuffix)
	if token == "" || strings.Contains(token, "/") {
		writeResumeProblem(writer, request, http.StatusNotFound, "wait.not_found", engine.ErrWaitNotFound.Error())
		return
	}
	// Unknown answers before anything else of the call is considered, so a denied
	// call and a wrong link stay distinguishable without consuming.
	wait, err := handler.service.WaitInfo(request.Context(), handler.tenants.Resolve(request.Context()).ID, token)
	if err != nil {
		writeResumeRefusal(writer, request, err)
		return
	}
	if refuseWaitAnsweredElsewhere(writer, request, wait) {
		return
	}
	asked := engine.ResumeMethodOf(wait)
	if looks {
		if request.Method != http.MethodGet {
			writer.Header().Set("Allow", http.MethodGet)
			writeResumeProblem(writer, request, http.StatusMethodNotAllowed, "wait.method_not_allowed", "this address only shows what waits, to a GET request")
			return
		}
		handler.info(writer, request, wait, asked)
		return
	}
	allowed, detail := []string{asked}, fmt.Sprintf("this wait goes on with a %s request, and this was a %s request", asked, request.Method)
	switch asked {
	case "":
		allowed, detail = []string{http.MethodGet, http.MethodPost}, "this wait goes on with a POST request; a GET request shows what it waits for"
	case engine.ResumeAnyMethod:
		allowed, detail = engine.ResumeMethods, fmt.Sprintf("this wait does not go on with a %s request", request.Method)
	}
	switch {
	case !slices.Contains(allowed, request.Method):
		writer.Header().Set("Allow", strings.Join(allowed, ", "))
		writeResumeProblem(writer, request, http.StatusMethodNotAllowed, "wait.method_not_allowed", detail)
	case asked == "" && request.Method == http.MethodGet:
		handler.info(writer, request, wait, asked)
	default:
		handler.resume(writer, request, token, wait)
	}
}

// resumeInfoResource is what the approval page renders: who waits, on what,
// until when — never the checkpoint and never the token.
type resumeInfoResource struct {
	ExecutionID string `json:"executionId"`
	WorkflowID  string `json:"workflowId"`
	NodeID      string `json:"nodeId"`
	Mode        string `json:"mode"`
	// ResumeMethod is set where a call ends the wait, and not a person's decision.
	ResumeMethod string    `json:"resumeMethod,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

func (handler *Resume) info(writer http.ResponseWriter, request *http.Request, wait repository.Wait, asked string) {
	// Refused without consuming: the info call never marks anything, so each
	// refusal is stable and asking again gets the same answer.
	now := time.Now().UTC()
	if wait.Outcome == repository.WaitOutcomeCancelled {
		writeResumeRefusal(writer, request, repository.ErrWaitCancelled)
		return
	}
	if wait.ConsumedAt != nil && !wait.TimedOut() {
		writeResumeProblem(writer, request, http.StatusConflict, "wait.answered", engine.ErrWaitConsumed.Error())
		return
	}
	if !now.Before(wait.ExpiresAt) {
		writeResumeProblem(writer, request, http.StatusGone, "wait.expired", engine.ErrWaitExpired.Error())
		return
	}
	workflowID, _ := sideOf(wait.WorkflowID)
	writeResumeJSON(writer, http.StatusOK, resumeInfoResource{
		ExecutionID: wait.ExecutionID, WorkflowID: workflowID,
		NodeID: wait.NodeID, Mode: wait.Mode, ResumeMethod: asked, ExpiresAt: wait.ExpiresAt,
	})
}

// resumeDecision is the human outcome the approval page posts.
type resumeDecision struct {
	Approved  bool   `json:"approved"`
	DecidedBy string `json:"decidedBy,omitempty"`
	Note      string `json:"note,omitempty"`
}

// resumeAcceptedResource is the machine answer to a consumed token.
type resumeAcceptedResource struct {
	ExecutionID string `json:"executionId"`
	Status      string `json:"status"`
}

func (handler *Resume) resume(writer http.ResponseWriter, request *http.Request, token string, wait repository.Wait) {
	ctx := request.Context()
	_, viaEmbed := middleware.EmbedSessionFrom(ctx)
	if viaEmbed {
		writeResumeProblem(writer, request, http.StatusForbidden, "wait.embed_denied", engine.ErrWaitEmbedDenied.Error())
		return
	}
	tenant := handler.tenants.Resolve(ctx).ID
	webhook.ExpectBody(writer, request, handler.service, tenant, handler.maxBodyBytes)
	defer func() { webhook.BodyOf(request).Done() }()
	raw, more, err := webhook.ReadBody(request, handler.service, tenant, request.Header.Get("Content-Type"), handler.maxBodyBytes)
	if status, detail, refused := webhook.RefusedBody(err); refused {
		if status == http.StatusServiceUnavailable {
			writer.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		}
		writeResumeProblem(writer, request, status, "wait.body_refused", detail)
		return
	}
	if err != nil {
		writeResumeProblem(writer, request, http.StatusBadRequest, "wait.bad_request", "the request body could not be read")
		return
	}
	if more {
		writeResumeProblem(writer, request, http.StatusRequestEntityTooLarge, "wait.too_large",
			fmt.Sprintf("the request body exceeds the %d byte limit", handler.maxBodyBytes))
		return
	}
	if wait.Mode == "" || wait.Mode == engine.WaitModeApproval {
		var decision resumeDecision
		if len(bytes.TrimSpace(raw)) != 0 {
			if err := json.Unmarshal(raw, &decision); err != nil {
				writeResumeProblem(writer, request, http.StatusBadRequest, "wait.bad_request", "approval resume wants {approved, decidedBy?, note?}")
				return
			}
		}
		_, record, err := handler.service.ResumeApproval(ctx, tenant, token, engine.ApprovalDecision{
			Approved:    decision.Approved,
			DecidedBy:   decision.DecidedBy,
			RespondedAt: time.Now().UTC(),
			Note:        decision.Note,
		}, viaEmbed)
		if err != nil {
			writeResumeRefusal(writer, request, err)
			return
		}
		writeResumed(writer, request, record)
		return
	}
	if wait.Mode == engine.WaitModeCallback {
		// Refused before the token is spent: a service that sent the wrong
		// thing can send the right one, and a run that went on with something
		// that is no answer could not be sent back.
		//
		// Decoded as a webhook body is, so nesting past what the run could
		// store is refused here too.
		answer, isObject := webhook.DecodeBody(raw, "application/json").(map[string]any)
		if !isObject {
			writeResumeProblem(writer, request, http.StatusBadRequest, "wait.bad_request", "this wait takes its answer as a JSON object")
			return
		}
		_, record, err := handler.service.ResumeCallback(ctx, tenant, token, answer, viaEmbed)
		if err != nil {
			writeResumeRefusal(writer, request, err)
			return
		}
		writeResumed(writer, request, record)
		return
	}
	// Any other wait is resumed by a webhook call, and the call — whatever it
	// posted — is what the run continues with: one item of headers, params,
	// query and body, as n8n's Wait emits. The body is decoded as a Webhook
	// trigger decodes it and never read as items, so `{"ok":1}`, `[1,2]`, `7`,
	// a form and an empty body all resume.
	_, record, err := handler.service.ResumeCall(ctx, tenant, token, engine.WebhookCall{
		Headers: resumeCallHeaders(request),
		Query:   webhook.RequestQuery(request),
		Body:    webhook.DecodeBody(raw, request.Header.Get("Content-Type")),
	}, viaEmbed)
	if err != nil {
		writeResumeRefusal(writer, request, err)
		return
	}
	writeResumed(writer, request, record)
}

// resumeCallHeaders is a resume call's headers as its item carries them,
// with the ones that authenticate to this server withheld. On this surface
// Authorization and Cookie are a KilasFlow API key or a dashboard session,
// not something the caller meant for the workflow, and the item is run data
// any later node can read. Their presence is kept, as the Webhook trigger
// keeps a verified secret's.
func resumeCallHeaders(request *http.Request) map[string]any {
	headers := webhook.RequestHeaders(request)
	for _, name := range []string{"authorization", "proxy-authorization", "cookie"} {
		if _, present := headers[name]; present {
			headers[name] = execution.RedactedValue
		}
	}
	return headers
}

// refuseWaitAnsweredElsewhere answers a wait the resume URL must not touch,
// and reports whether it answered: one that serves a hosted form page, and
// one held for a chat's next message.
//
// A form page is resumed only by submitting it at /form-waiting/{token}. The
// page's token is handed to whoever fills the form in — on a public form
// trigger, anyone — so the resume URL must not take it. Here a POST would
// resume the run with any items the caller wrote, skipping the page's required
// fields and pinned hidden values, and replacing what a form ending passes on
// downstream with items of the caller's choosing; and the info call would tell
// a form filler the execution, workflow and node ids the form page keeps from
// them. n8n's own resume URL does not resume a form wait either.
//
// A chat wait is answered by the chat's next message in the same session,
// never by whoever holds a link: the reply is the person's own words, and the
// resume URL would let a caller write them. Its token is the run's own
// $execution.resumeUrl, which a workflow may have shown anyone, so the answer
// is exactly the one for a token that names nothing (GET and POST alike), and
// says nothing about the wait.
func refuseWaitAnsweredElsewhere(writer http.ResponseWriter, request *http.Request, wait repository.Wait) bool {
	if wait.Mode == engine.WaitModeChat {
		writeResumeRefusal(writer, request, engine.ErrWaitNotFound)
		return true
	}
	if _, servesPage := engine.FormPageOf(wait); !servesPage {
		return false
	}
	writeResumeProblem(writer, request, http.StatusNotFound, "wait.form_page",
		"this wait is answered on its hosted form page, not at the resume URL")
	return true
}

// writeResumeRefusal maps the durable-wait refusal vocabulary onto distinct
// HTTP statuses: unknown (404), already-answered or cancelled (409), expired (410),
// embed-denied (403) and an output that cannot become items (400). Anything
// else is a server fault, never a refusal.
func writeResumeRefusal(writer http.ResponseWriter, request *http.Request, err error) {
	switch {
	case errors.Is(err, repository.ErrWaitNotFound) || errors.Is(err, engine.ErrWaitNotFound):
		writeResumeProblem(writer, request, http.StatusNotFound, "wait.not_found", engine.ErrWaitNotFound.Error())
	case errors.Is(err, repository.ErrWaitCancelled):
		writeResumeProblem(writer, request, http.StatusConflict, "wait.cancelled", repository.ErrWaitCancelled.Error())
	case errors.Is(err, repository.ErrWaitConsumed) || errors.Is(err, engine.ErrWaitConsumed):
		writeResumeProblem(writer, request, http.StatusConflict, "wait.answered", engine.ErrWaitConsumed.Error())
	case errors.Is(err, repository.ErrWaitExpired) || errors.Is(err, engine.ErrWaitExpired):
		writeResumeProblem(writer, request, http.StatusGone, "wait.expired", engine.ErrWaitExpired.Error())
	case errors.Is(err, engine.ErrWaitEmbedDenied):
		writeResumeProblem(writer, request, http.StatusForbidden, "wait.embed_denied", engine.ErrWaitEmbedDenied.Error())
	case errors.Is(err, engine.ErrWaitBadOutput):
		writeResumeProblem(writer, request, http.StatusBadRequest, "wait.bad_request", engine.ErrWaitBadOutput.Error())
	default:
		writeResumeProblem(writer, request, http.StatusInternalServerError, "wait.failed", "the wait could not be resumed")
	}
}

type resumeProblem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// resumePages is what somebody reads who opened a link that did not end a wait.
var resumePages = map[string]webhook.PageNotice{
	"wait.not_found":          webhook.NoticeLinkUnknown,
	"wait.form_page":          webhook.NoticeLinkUnknown,
	"wait.answered":           webhook.NoticeLinkUsed,
	"wait.cancelled":          webhook.NoticeLinkOver,
	"wait.expired":            webhook.NoticeLinkOver,
	"wait.method_not_allowed": webhook.NoticeLinkForPrograms,
	"wait.unavailable":        webhook.NoticeTryAgain,
	"wait.failed":             webhook.NoticeTryAgain,
}

// writeResumed answers a call that ended its wait: a page that says so to a browser, in
// which somebody clicked a link, and the run to a program.
func writeResumed(writer http.ResponseWriter, request *http.Request, record execution.Record) {
	if !webhook.WriteNotice(writer, request, http.StatusOK, webhook.NoticeReceived) {
		writeResumeJSON(writer, http.StatusOK, resumeAcceptedResource{ExecutionID: record.ID, Status: string(record.Status)})
	}
}

func writeResumeProblem(writer http.ResponseWriter, request *http.Request, status int, code, message string) {
	if notice, found := resumePages[code]; found && webhook.WriteNotice(writer, request, status, notice) {
		return
	}
	writeResumeJSON(writer, status, resumeProblem{Code: code, Message: message})
}

func writeResumeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	// The answer to a GET is for this once.
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}
