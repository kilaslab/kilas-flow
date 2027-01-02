package webhook

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/binary"
	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/datastore"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/events"
	"github.com/kilaslab/kilas-flow/internal/eventstream"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/freshcache"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/plainjson"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
	"github.com/kilaslab/kilas-flow/internal/triggerfilter"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// Limits bound one inbound webhook request.
type Limits struct {
	// MaxBodyBytes caps the request body read into memory.
	MaxBodyBytes int64
	// MaxUploadBytes caps a request that brings files to a trigger that takes
	// them. They are stored while they arrive, so this is not held in memory;
	// what is, the text fields beside them, stays within MaxBodyBytes. Zero
	// means DefaultMaxUploadBytes, and it is never below MaxBodyBytes.
	MaxUploadBytes int64
	// ResponseTimeout bounds how long a request waits for a workflow that
	// answers from its own graph.
	ResponseTimeout time.Duration
	// DeliveryWindow is how long a delivery identifier is remembered, so a
	// sender's retry sequence resolves to one execution.
	DeliveryWindow time.Duration
	// StreamTimeout bounds how long a streaming API endpoint keeps its
	// response open. A stream answers while the run goes on, so it is not
	// held to ResponseTimeout; it ends when the run does, and this is the
	// ceiling for a run that never does.
	StreamTimeout time.Duration
	// ChatTimeout bounds how long a chat message waits for the run that
	// answers it, held or streamed. An agent that calls tools takes far
	// longer than a webhook's sender waits, and a person typing into a chat
	// waits longer too, so zero means ResponseTimeout or ten minutes,
	// whichever is longer.
	ChatTimeout time.Duration
	// ChatCallerPerMinute is how many messages (sendMessage and
	// loadPreviousSession alike) one caller network may send one public chat
	// a minute, with a burst of as many. Zero means DefaultChatCallerPerMinute;
	// a negative value turns the per-caller limit off.
	ChatCallerPerMinute int
}

// DefaultChatCallerPerMinute is the per-caller allowance of a public chat
// when none is configured: a person typing does not send a message every two
// seconds for a minute, and a widget that reloads its history now and then
// stays well inside it.
const DefaultChatCallerPerMinute = 30

// DefaultLimits are used when nothing is configured.
func DefaultLimits() Limits {
	return Limits{MaxBodyBytes: 1 << 20, ResponseTimeout: 30 * time.Second, DeliveryWindow: repository.DefaultDeliveryWindow, StreamTimeout: time.Hour}
}

// Runner queues an execution for a resolved binding.
type Runner interface {
	QueueWebhook(ctx context.Context, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error)
	Get(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Record, error)
}

// Handler serves the inbound webhook surface.
type Handler struct {
	bindings repository.WebhookRepository
	// changes is told of a route that another process has replaced. Nil means
	// that no route is remembered.
	changes *freshcache.Changes
	// triggers says how each trigger node type shapes and verifies a delivery.
	// Nil means every trigger gets the envelope shape, which is what they all
	// got before this existed.
	triggers    *Registry
	runner      Runner
	credentials repository.CredentialRepository
	events      *events.Broker
	// full says that the disk has no room for another run. Nil never does.
	full func() bool
	// streams holds the connections a Respond to Webhook node answered with
	// an event stream. Nil answers such a response with a 503.
	streams     *eventstream.Hub
	streamTimes eventStreamTimes
	limits      Limits
	logger      *slog.Logger
	// now is the clock a trigger's filter reads. Nil means time.Now; a test
	// pins it.
	now func() time.Time
	// requireAuth is the deployment switch that refuses a delivery to any
	// trigger that does not authenticate its callers. Off by default, because
	// an imported workflow arrives with a trigger that has never authenticated
	// anything.
	requireAuth bool
	// metrics counts each request's outcome: accepted, filtered, refused.
	// Nil is the documented off state — no series, no behaviour change.
	metrics metrics.Observer
	// rateLimiter bounds how many deliveries one tenant may drive per minute.
	// Nil is unlimited, which is what this surface has always been.
	rateLimiter RateLimiter
	// endpointKeys verifies the keys an API endpoint set to apiKey accepts.
	// Nil refuses such an endpoint's every caller.
	endpointKeys EndpointKeys
	// sharedKeyLimits holds per-key buckets when the deployment shares them
	// across processes; callerLimits holds each tenant's in-process stores.
	sharedKeyLimits ratelimit.Store
	callerLimits    tenantLimitStores
	// endpointRequests receives one row per request an API endpoint
	// answered. Nil keeps no log.
	endpointRequests EndpointRequestRecorder
	// endpointAnswers keeps what API endpoints answered requests with an
	// Idempotency-Key, for endpointAnswerWindow. Nil refuses such a request.
	endpointAnswers      EndpointAnswers
	endpointAnswerWindow time.Duration
	// binaries is where a Respond to Webhook node's file response is read
	// from. Nil answers such a response with a generic 503 and logs the
	// setting that is missing. A chat that takes uploads also checks for it,
	// because the runner stores the files there before it queues their run. The
	// files of a request to an endpoint are stored there as they arrive.
	binaries binary.Store
	// chatIdentity decides who may use a chat that requires a KilasFlow
	// sign-in. Nil refuses every such chat's callers.
	chatIdentity ChatIdentity
	// chatHistory reads a chat's earlier messages from the memory its
	// trigger takes. Nil answers such a request with a generic failure.
	chatHistory ChatHistory
	// chatReads bounds the conversations each workspace's chats load from
	// memory at once, and chatReadWait how long a load waits for a slot
	// (zero: chatHistoryReadWait).
	chatReads    chatReadSlots
	chatReadWait time.Duration
	// uploads counts the uploads that are arriving, and uploadGrace is how long
	// one may send nothing (zero: the constant of that name).
	uploads     uploadPlaces
	uploadGrace time.Duration
	// publicURL is server.public_url: where browsers reach this instance.
	// A hosted chat page names its own address and its script through it,
	// and falls back to addresses relative to the page's origin without it.
	publicURL string
	// formFollow keeps somebody whose run pauses before a form's next page.
	// Nil thanks them instead.
	formFollow *FormFollow
}

// TriggerContextReader answers what a workflow version's runs know of their workflow.
// The engine's Service implements it.
type TriggerContextReader interface {
	TriggerContext(ctx context.Context, tenant repository.TenantScope, workflowID, versionID string) (expression.WorkflowContext, error)
}

var _ TriggerContextReader = (*engine.Service)(nil)

// filterClock is the clock of a trigger's own filter: the one the run would
// read. A runner that cannot tell the zone leaves it UTC.
func (handler *Handler) filterClock(ctx context.Context, binding repository.WebhookBinding) triggerfilter.Clock {
	clock := triggerfilter.Clock{Context: ctx}
	if handler.now != nil {
		clock.Now = handler.now()
	}
	if reader, ok := handler.runner.(TriggerContextReader); ok {
		clock.Workflow = func() (expression.WorkflowContext, error) {
			return reader.TriggerContext(ctx, repository.TenantScope{ID: binding.TenantID}, binding.WorkflowID, binding.WorkflowVersionID)
		}
	}
	return clock
}

// uploadedFiles are the files of a request, as the run's trigger item will
// have them.
func uploadedFiles(upload *chatfiles.Upload) map[string]workflow.BinaryRef {
	files := map[string]workflow.BinaryRef{}
	for _, received := range upload.Files() {
		files[received.Property] = received.Stored
	}
	return files
}

// RateLimiter decides whether one more request from a tenant may proceed,
// and when it may not, how long the caller should wait. The per-tenant
// implementation lives in internal/ratelimit; this is the slice of it the
// inbound boundary holds, so a handler can be built and tested with a stub.
type RateLimiter interface {
	Allow(ctx context.Context, tenantID, bucket string) (bool, time.Duration, error)
}

// WithRateLimiter bounds the surface per tenant. A nil limiter is ignored.
func (handler *Handler) WithRateLimiter(limiter RateLimiter) *Handler {
	if limiter != nil {
		handler.rateLimiter = limiter
	}
	return handler
}

// allow spends one delivery from the tenant's allowance and, when there is
// none left, answers the 429 itself: Retry-After, the named problem code,
// and nothing else — the refusal happens before any verification, filter or
// delivery claim, so a throttled sender costs the queue nothing.
func (handler *Handler) allow(w http.ResponseWriter, r *http.Request, tenantID string) bool {
	if handler.rateLimiter == nil {
		return true
	}
	allowed, retryAfter, err := handler.rateLimiter.Allow(r.Context(), tenantID, ratelimit.BucketWebhook)
	if err != nil {
		// A limiter that cannot be read fails closed: answering normally
		// would be the limit silently off for exactly the traffic it exists
		// for.
		handler.logger.Error("the webhook rate limiter could not be read", "tenant", tenantID, "error", err)
		problem(w, http.StatusInternalServerError, "The delivery could not be admitted.")
		return false
	}
	if allowed {
		return true
	}
	handler.count(tenantID, metrics.WebhookRefused)
	seconds := int(retryAfter / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"title":  http.StatusText(http.StatusTooManyRequests),
		"status": http.StatusTooManyRequests,
		"detail": "This tenant has reached its webhook rate limit; retry after the named delay.",
		"code":   "rate_limited",
	})
	return false
}

// WithMetrics counts each request's outcome on the observer, when one was
// wired at composition. A nil observer changes nothing.
func (handler *Handler) WithMetrics(observer metrics.Observer) *Handler {
	if observer != nil {
		handler.metrics = observer
	}
	return handler
}

// count records one request's outcome. Tenant is the binding's when the
// request got that far, and empty when it never did — an unroutable request
// belongs to no tenant, and the series says so rather than guessing.
func (handler *Handler) count(tenant, outcome string) {
	if handler.metrics != nil {
		handler.metrics.WebhookRequest(tenant, outcome)
	}
}

// WithRoom has new deliveries turned away while full says that the disk is. What is
// running needs the last of it to end, and a run that could not be stored would be
// lost after the sender was told that it was taken.
func (handler *Handler) WithRoom(full func() bool) *Handler {
	handler.full = full
	return handler
}

// refuseFull answers a delivery there is no room for.
func (handler *Handler) refuseFull(w http.ResponseWriter, binding repository.WebhookBinding) bool {
	if handler.full == nil || !handler.full() {
		return false
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	w.Header().Set("Retry-After", strconv.Itoa(fullRetryAfter))
	problem(w, http.StatusServiceUnavailable, "This server's disk is almost full. Nothing was run. Try again later.")
	return true
}

// fullRetryAfter is how many seconds a sender waits before it asks a full server again.
const fullRetryAfter = 10

// WithLogger replaces the handler's logger. A filtered delivery is the only
// thing this writes: it is the difference between "the workflow ignored my
// message" and "the endpoint is broken", and a user has no other way to tell.
func (handler *Handler) WithLogger(logger *slog.Logger) *Handler {
	if logger != nil {
		handler.logger = logger
	}
	return handler
}

// WithBinaries lets a Respond to Webhook node answer with a stored file: the
// node publishes the file's reference, and the boundary streams the contents
// from the same store the run wrote them to. Nil is the default and leaves
// such a response unanswerable.
func (handler *Handler) WithBinaries(store binary.Store) *Handler {
	handler.binaries = store
	return handler
}

// NewHandler constructs the inbound webhook boundary.
// WithTriggers registers how each trigger node type shapes and verifies its
// deliveries. Without it every trigger keeps the envelope shape.
func (handler *Handler) WithTriggers(triggers *Registry) *Handler {
	handler.triggers = triggers
	return handler
}

func NewHandler(bindings repository.WebhookRepository, runner Runner, creds repository.CredentialRepository, broker *events.Broker, limits Limits) *Handler {
	if limits.MaxBodyBytes <= 0 {
		limits.MaxBodyBytes = DefaultLimits().MaxBodyBytes
	}
	if limits.MaxUploadBytes <= 0 {
		limits.MaxUploadBytes = DefaultMaxUploadBytes
	}
	limits.MaxUploadBytes = max(limits.MaxUploadBytes, limits.MaxBodyBytes)
	if limits.ResponseTimeout <= 0 {
		limits.ResponseTimeout = DefaultLimits().ResponseTimeout
	}
	if limits.StreamTimeout <= 0 {
		limits.StreamTimeout = DefaultLimits().StreamTimeout
	}
	if limits.ChatCallerPerMinute == 0 {
		limits.ChatCallerPerMinute = DefaultChatCallerPerMinute
	}
	if limits.ChatTimeout <= 0 {
		limits.ChatTimeout = max(limits.ResponseTimeout, defaultChatTimeout)
	}
	return &Handler{
		bindings: bindings, runner: runner, credentials: creds,
		events: broker, limits: limits, logger: slog.Default(),
		streamTimes: defaultEventStreamTimes,
	}
}

// ServeHTTP routes one inbound request to its workflow.
func (handler *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Every answer below goes out sandboxed; see sandboxedWriter for why this
	// wraps the writer instead of setting a header on the paths that serve
	// HTML.
	w = &sandboxedWriter{ResponseWriter: w}
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/webhook"), "/")
	if path == "" {
		handler.count("", metrics.WebhookRefused)
		problem(w, http.StatusNotFound, "No webhook path was given.")
		return
	}
	if handler.bindings == nil || handler.runner == nil {
		handler.count("", metrics.WebhookRefused)
		problem(w, http.StatusServiceUnavailable, "Webhook routing is not available.")
		return
	}
	// A request that reached a stopping server — on a keep-alive connection
	// opened before the signal — is turned away before it is routed. Routed on
	// its ended context, it used to answer 404 "no active workflow", which can
	// make a sender disable the webhook.
	if handler.refuseEnded(w, r, "") {
		return
	}
	// Routing only reads, so it runs on a context the signal does not end: a
	// lookup cut short by the signal would be answered as a missing route.
	// serveBinding decides whether a stopping server still accepts the
	// request, from the request's own context.
	released := r
	r, release := unstopped(r)
	defer release()

	// A browser's preflight names the route but not the method it will use, so
	// it is answered from the methods bound on that route rather than by
	// matching one. Routing by method alone answered 404, which is why no
	// browser page could post to a KilasFlow webhook at all.
	if r.Method == http.MethodOptions {
		handler.servePreflight(w, r, path)
		return
	}

	// A hosted page is answered from the route rather than from a
	// method-specific binding: the page is a GET, and a form trigger whose
	// submission method is the only one declared still has a page to serve.
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		binding, page, found, err := handler.hostedPage(r, path)
		if err != nil {
			handler.unroutable(w, r, path, err)
			return
		}
		if found {
			if !handler.allow(w, r, binding.TenantID) {
				return
			}
			applyCORS(w, r, binding)
			// The page faces the same gate as the submission. It used to be
			// written before either check, so a form restricted by IP
			// allow-list or by basic auth served its title, labels and options
			// to any caller who found the URL — while the submission the page
			// exists for was refused.
			if !handler.admit(w, r, binding) {
				handler.count(binding.TenantID, metrics.WebhookRefused)
				return
			}
			if handler.formClosed(w, r, binding) {
				return
			}
			handler.count(binding.TenantID, metrics.WebhookAccepted)
			writePage(w, http.StatusOK, page)
			return
		}
	}

	binding, params, err := handler.resolveBinding(r.Context(), strings.ToUpper(r.Method), path)
	if errors.Is(err, repository.ErrNotFound) && r.Method == http.MethodHead {
		// A chat's page answers HEAD as it answers GET, as a page does. Only
		// a chat: any other trigger bound on GET runs its workflow, and a
		// HEAD a monitor sends must not start a run nobody asked for.
		if page, pageParams, pageErr := handler.resolveBinding(r.Context(), http.MethodGet, path); pageErr == nil &&
			handler.triggers.Lookup(page.NodeType).Chat {
			binding, params, err = page, pageParams, nil
		} else if errors.Is(pageErr, repository.ErrUnavailable) {
			err = pageErr
		}
	}
	if err == nil && binding.Endpoint != nil {
		// An API endpoint has one address, under its tenant's handle. Its
		// minted route is an internal identity, and answering on it as well
		// would bypass the endpoint router's matching and give the same
		// endpoint a second, unlisted URL.
		err = errNoBinding
	}
	if errors.Is(err, repository.ErrNotFound) {
		// Nothing active answers here. Somebody who builds the workflow may
		// wait for a request all the same.
		binding, params, err = handler.resolveListen(r.Context(), strings.ToUpper(r.Method), path)
	}
	if err != nil {
		handler.unroutable(w, r, path, err)
		return
	}
	handler.serveBinding(w, released, binding, params)
}

// ServeEndpoint serves one request an API endpoint router has already matched
// to a binding, with the path parameters it read.
//
// It is the rest of ServeHTTP's pipeline — rate limit, CORS, address and
// credential checks, shaping, queueing and the response — so an endpoint
// behaves exactly as a webhook does once it is found. The router owns only
// what differs: how the URL is matched.
func (handler *Handler) ServeEndpoint(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, params map[string]any) {
	if handler.endpointRequests != nil {
		started := time.Now()
		status := &statusWriter{ResponseWriter: w}
		trace := &endpointTrace{}
		*r = *r.WithContext(context.WithValue(r.Context(), endpointTraceContext{}, trace))
		w = status
		recorded, panicked := false, false
		trace.record = func() {
			if !recorded {
				recorded = true
				handler.recordEndpointRequest(r, binding, status, trace, started, panicked)
			}
		}
		defer func() {
			recovered := recover()
			panicked = recovered != nil
			trace.record()
			if panicked {
				panic(recovered)
			}
		}()
	}
	w = &sandboxedWriter{ResponseWriter: w}
	if handler.bindings == nil || handler.runner == nil {
		handler.count("", metrics.WebhookRefused)
		problem(w, http.StatusServiceUnavailable, "Endpoint routing is not available.")
		return
	}
	handler.serveBinding(w, r, binding, params)
}

// ApplyCORS sets the CORS answer a binding gives a cross-origin caller. The
// endpoint router uses it on a preflight, which it answers itself because a
// preflight names a path, not a method.
func ApplyCORS(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) {
	applyCORS(w, r, binding)
}

// answerBinding is the pipeline every request to a found binding goes through.
//
// r is the request as the server handed it over: its context ends when the
// client leaves or the server starts to stop. Everything before the delivery
// is claimed and queued only reads, and runs on a copy whose context the stop
// does not end, so the stop cannot turn a good request into a refusal. Whether
// the server still accepts the delivery is decided once, at accept, from r's
// own context; past that point the claim and the queue run together to the end,
// and the wait for the answer is awaitResponse's, which holds through the stop.
func (handler *Handler) answerBinding(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, params map[string]any) {
	if handler.refuseEnded(w, r, binding.TenantID) {
		return
	}
	released := r
	r, release := unstopped(r)
	defer release()

	// A chat message is held to its network's share before the tenant's
	// allowance is touched: a message the per-caller limit refuses spends no
	// tenant token, so one network sending past its share cannot drain the
	// workspace's allowance and lock every other visitor out. The refusal
	// carries the CORS answer, so a widget on another origin can read it.
	//
	// Before either, a message from a site the chat's allowed origins do not
	// name is refused (see refuseChatOrigin), so it spends neither allowance
	// and queues nothing.
	chatMessage := handler.isChatMessage(r, binding)
	if chatMessage {
		applyCORS(w, r, binding)
		if handler.refuseChatOrigin(w, r, binding) {
			return
		}
		if !handler.allowChatCaller(w, r, binding) {
			return
		}
	}
	// An open endpoint's callers are held the same way, and for the same
	// reason: a caller past the endpoint's limit spends no tenant token. A
	// caller the allow-list turns away is left to admit and spends no share.
	countedFirst := openEndpoint(binding) && addressAllowed(r, binding)
	if countedFirst {
		applyCORS(w, r, binding)
		if !handler.allowEndpointCaller(w, r, binding, handler.strangerLimitStore(binding.TenantID), networkCaller(r)) {
			return
		}
	}
	if !handler.allow(w, r, binding.TenantID) {
		return
	}
	if handler.refuseChatWithoutPage(w, r, binding) {
		return
	}
	if !chatMessage && !countedFirst {
		applyCORS(w, r, binding)
	}

	uploading, arrived := handler.expectUpload(w, r, released, binding)
	defer arrived()
	if !uploading {
		ExpectBody(w, r, handler.runner, binding.TenantID, handler.limits.MaxBodyBytes)
	}
	defer func() { BodyOf(r).Done() }()
	if !handler.admit(w, r, binding) {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		return
	}
	if handler.refuseFull(w, binding) {
		return
	}
	if !handler.allowCaller(w, r, binding, countedFirst) {
		return
	}
	// An upload that would be turned away is turned away before it is read. The
	// month is asked about here only where it is sure to start a run: a form's
	// second send and an endpoint's repeated key are known by what is read below.
	if uploading && !handler.admitQueue(w, r, binding) {
		return
	}
	if uploading && handler.triggers.Lookup(binding.NodeType).Page == nil && r.Header.Get(idempotencyKeyHeader) == "" && !handler.admitMonth(w, r, binding) {
		return
	}

	delivery, err := handler.readDelivery(r, binding, params)
	arrived()
	if err != nil {
		handler.refuseUnread(w, released, binding, err)
		return
	}
	// Every answer below that does not start a run leaves no file behind.
	defer handler.discardUpload(binding, delivery.Upload)
	idempotent, allowed := handler.idempotentRequest(w, r, binding, delivery)
	if !allowed || !handler.checkEndpointRequest(w, binding, &delivery) {
		return
	}

	// The trigger's own type decides both the shape and whether the delivery is
	// acceptable at all. A signature check belongs here rather than inside the
	// workflow: a request that fails it should never become an execution.
	kind := handler.triggers.Lookup(binding.NodeType)

	// An MCP endpoint has passed every gate a delivery passes; what is left
	// is a protocol of its own rather than a delivery.
	if kind.MCP {
		handler.serveMCP(w, r, binding, delivery)
		return
	}
	// A public chat has passed the same gates; its page, its history and its
	// messages are a protocol of their own too.
	if kind.Chat {
		handler.serveChat(w, r, released, binding, delivery)
		return
	}

	// A trigger that owns a page answers GET with it and reads POST as the
	// submission that page sent back. Neither is a workflow run of its own: the
	// page is rendered from the workflow's own declaration, and the submission
	// is the trigger item.
	if kind.Page != nil {
		page := kind.Page.Form(delivery)
		page.FileLimit = handler.fileLimit()
		if fields, ok := delivery.Body.(map[string]any); ok {
			// The answers are the item itself, where only the server names files.
			delete(fields, chatfiles.RequestKey)
		}
		settleFileFields(page, delivery.Body, delivery.Upload)
		// Taken off before anything reads the answers: it is the page's own
		// and no field of the form.
		repeat := takeSendKey(&delivery)
		page.SendKey = newSendKey()
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			handler.count(binding.TenantID, metrics.WebhookAccepted)
			writePage(w, http.StatusOK, renderForm(pageLanguage(r), page, requestURL(r), nil, nil))
			return
		default:
			submission, err := kind.Page.Submission(delivery)
			if err != nil {
				handler.count(binding.TenantID, metrics.WebhookRefused)
				submitted, _ := delivery.Body.(map[string]any)
				if missing := MissingRequiredFields(page, delivery.Body); len(missing) > 0 {
					if submitted == nil {
						submitted = map[string]any{}
					}
					writePage(w, http.StatusBadRequest, renderForm(pageLanguage(r), page, requestURL(r), submitted, missing))
					return
				}
				writeMessage(w, r, http.StatusBadRequest, "Submission rejected", err.Error(), page.Attribution)
				return
			}
			delivery.Body = submission
			if repeat != "" {
				withFormSend(r, repeat)
			}
		}
	}
	if kind.Verify != nil {
		if err := kind.Verify(delivery); err != nil {
			handler.count(binding.TenantID, metrics.WebhookRefused)
			problem(w, http.StatusUnauthorized, err.Error())
			return
		}
	}
	// A sender's own endpoint check is answered by the trigger and is never a
	// run. It comes after verification on purpose: the answer proves this
	// endpoint to the sender, and it is given only to a request that has
	// already proved the sender to this endpoint.
	if kind.Answer != nil {
		if reply, answered := kind.Answer(delivery); answered {
			handler.count(binding.TenantID, metrics.WebhookAccepted)
			writeReply(w, reply)
			return
		}
	}
	// Filtering is not verification, and the answer is different on purpose:
	// an update the trigger was restricted away from was received correctly and
	// deliberately not acted on, so the sender is told 200 and stops retrying.
	if kind.Accept != nil {
		if accepted, reason := kind.Accept(delivery); !accepted {
			handler.logger.Info("a delivery was filtered out by its trigger",
				"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "reason", reason)
			handler.count(binding.TenantID, metrics.WebhookFiltered)
			writeJSON(w, http.StatusOK, map[string]any{"filtered": true, "reason": reason})
			return
		}
	}
	item := kind.Shape.Apply(delivery)
	// The author's own filter runs on the item the workflow would see, after
	// the trigger kind's: the same 200 "filtered" answer, so a sender treats an
	// event the workflow did not want exactly like one the node was restricted
	// away from, and no execution is created for either.
	filtered, err := triggerfilter.Check(binding.Parameters, workflow.Item{JSON: item, Binary: uploadedFiles(delivery.Upload)}, handler.filterClock(r.Context(), binding))
	if err != nil {
		handler.logger.Error("a trigger filter could not read its workflow's time zone",
			"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "error", err)
		handler.count(binding.TenantID, metrics.WebhookRefused)
		answerNotStarted(w, err)
		return
	}
	if !filtered.Matched {
		handler.logger.Info("a delivery was filtered out by its trigger filter",
			"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "reason", filtered.Reason)
		handler.count(binding.TenantID, metrics.WebhookFiltered)
		writeJSON(w, http.StatusOK, map[string]any{"filtered": true, "reason": filtered.Reason})
		return
	}
	text, err := json.Marshal(item)
	if err != nil {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusBadRequest, "The request could not be encoded.")
		return
	}
	payload := engine.Payload{Text: text}
	if readsBackAsItIs(item) {
		payload.Item = item
	}
	// From here on only the payload is needed, and the request may wait for long.
	delivery.RawBody, delivery.Body = nil, nil
	payload.Body = BodyOf(r).keep(text)

	// A crawler that found the URL is acknowledged and not run, which is what
	// n8n's "Ignore Bots" option means: a preview fetch from a chat client must
	// not trigger the workflow's side effects.
	if ignoreBots(r, binding) {
		handler.logger.Info("a delivery was ignored as a bot",
			"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID)
		handler.count(binding.TenantID, metrics.WebhookFiltered)
		writeJSON(w, http.StatusOK, map[string]any{"filtered": true, "reason": "the request looks like a bot"})
		return
	}

	// The workflow is not active, and somebody waits for one request to build it
	// with. This is the one: it is kept, and no run starts.
	if binding.ListenID != 0 {
		handler.keepListened(w, r, binding, text, len(delivery.Upload.Files()))
		return
	}

	if idempotent != nil {
		handler.serveIdempotent(w, r, released, binding, kind, payload.Text, delivery.Upload, *idempotent)
		return
	}
	// A run in this process has no record until it has an effect, and files
	// belong to a record. So a request with files is queued, however the
	// endpoint runs its others.
	withFiles := len(delivery.Upload.Files()) > 0
	if runner, fast := handler.fastRunner(binding); fast && !withFiles {
		handler.serveFast(w, r, released, binding, payload, runner)
		return
	}
	if runner, inline := handler.inlineRunner(r, binding, kind); inline && !withFiles && handler.serveInline(w, r, released, binding, kind, payload, runner) {
		return
	}
	var record execution.Record
	var queued bool
	if withFiles {
		record, queued = handler.queueUpload(w, r, released, binding, payload.Text, delivery.Upload)
	} else {
		record, queued = handler.queueDelivery(w, r, released, binding, payload.Text, nil)
	}
	if !queued {
		return
	}

	// A form whose workflow goes on to further pages is answered with the
	// next page rather than an acknowledgement: the person stays in one
	// browser session from the first page to the ending, as on n8n. This
	// takes precedence over the response mode, because a run that stops at a
	// page never reaches a terminal state a held response could answer from.
	//
	// So is a form that answers "when the last node finishes": the person who
	// submitted it waits for the run and reads that it went through, or that it
	// did not, rather than the last node's data as JSON. A program that posts
	// the form still gets that data. What a Respond to Webhook node answers, a
	// page of its own or an address to go on to, is the author's word to either.
	if kind.Page != nil && (continuesIntoFormPages(binding) || (wantsPage(r) && responseMode(binding) == modeLastNode)) {
		if follower, ok := handler.runner.(FormFollower); ok {
			title, message := "Form submitted", "Your response has been recorded."
			if kind.Page.Message != nil {
				title, message = kind.Page.Message(deliveryOf(r, binding, kind))
			}
			attribution := kind.Page.Form(deliveryOf(r, binding, kind)).Attribution
			defer Awaits(handler.runner, repository.TenantScope{ID: binding.TenantID}, record.WorkflowID, record.ID, record.Status)()
			var step formStep
			if continuesIntoFormPages(binding) {
				since := handler.formFollow.submittedAt(record)
				step = awaitFormStep(r.Context(), follower, handler.formFollow, formVisit{run: record, since: since}, handler.limits.ResponseTimeout)
				if handler.followFormRun(w, r, step, record, since, message, attribution) {
					return
				}
			} else {
				var answer nodeResponse
				var answered bool
				if step, answer, answered = handler.awaitFormAnswer(r.Context(), follower, binding, record.ID); answered {
					writeResponse(w, answer)
					return
				}
			}
			answerFormStep(w, r, step, title, message, attribution)
			return
		}
	}

	switch responseMode(binding) {
	case modeImmediate:
		handler.respondImmediate(w, r, binding, kind)
		return
	case modeStreaming:
		handler.streamResponse(w, r, binding, record, nil)
		return
	}
	// The request's own context: the wait tells a stop from a hang-up by it.
	handler.awaitResponse(w, released, binding, record)
}

// queueDelivery is the accept decision and the queue: the one way a request
// that passed every gate becomes an execution. It reports false when it
// answered the caller itself — a stopping server, a full queue, a duplicate
// delivery or a store that would not queue — and the record of the queued run
// otherwise, with nothing written yet.
//
// r is the request on its unstopped context and released the request as the
// server handed it over; see serveBinding for why both are needed.
func (handler *Handler) queueDelivery(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, payload json.RawMessage, files []chatfiles.File) (execution.Record, bool) {
	if !handler.admitDelivery(w, r, released, binding) || !handler.admitMonth(w, r, binding) {
		return execution.Record{}, false
	}
	return handler.queueAdmitted(w, r, binding, payload, files)
}

// admitDelivery is the accept decision: it reports false when it answered
// the caller itself, a stopping server or a full queue. Nothing has been
// written anywhere yet, so a refused request leaves nothing behind. A request
// that starts a run, and not one that goes on with a waiting one, needs
// admitMonth too.
func (handler *Handler) admitDelivery(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding) bool {
	// A server that started to stop while the request was read turns it away
	// with a retry hint, and a client that left is answered nothing.
	if handler.refuseEnded(w, released, binding.TenantID) {
		return false
	}
	// A tenant at its queue bound is refused before anything is claimed, so
	// the sender's retry is a first attempt once the backlog drains.
	return handler.admitQueue(w, r, binding)
}

// queueAdmitted is queueDelivery after admitDelivery let the request in: the
// claim and the queue.
func (handler *Handler) queueAdmitted(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, payload json.RawMessage, files []chatfiles.File) (execution.Record, bool) {
	var resume resumeFunc
	if runner := handler.claimedRunner(files); runner != nil {
		resume = func(ctx context.Context, executionID string, claim repository.QueuedClaim) (record execution.Record, err error) {
			err = handler.queuePublished(ctx, binding, func(binding repository.WebhookBinding) error {
				record, err = runner.QueueWebhookClaimed(ctx, executionID, claim, binding, payload)
				return err
			})
			return record, err
		}
	}
	return handler.acceptRun(w, r, binding, acceptance{resume: resume, start: func(ctx context.Context) (execution.Record, error) {
		return handler.queueRun(ctx, binding, payload, files)
	}})
}

// resumeFunc queues a delivery's run under the ID its claim names, which a
// retry can do as well as the request that took the claim.
type resumeFunc func(ctx context.Context, executionID string, claim repository.QueuedClaim) (execution.Record, error)

// acceptance is how an accepted delivery's run is started: by queueing it or,
// for a fast endpoint, in this process.
type acceptance struct {
	// start starts a run that no claim names.
	start func(context.Context) (execution.Record, error)
	// resume queues it under the ID its claim names; without it the claim names
	// nothing until start has run.
	resume resumeFunc
	// executionID is the only ID the run can have, because its files are stored
	// under it. Empty mints one, and lets a retry have the first try's.
	executionID string
	fast        bool
}

// namedDelivery is what tells a delivery from another one and from its repeat.
type namedDelivery struct {
	// id is empty for one that nothing names, and that is never a repeat.
	id     string
	window time.Duration
	// replayGuarded is a signed one, which may not run twice, and fromPage one
	// that a form's page sent.
	replayGuarded, fromPage bool
}

func (handler *Handler) nameDelivery(r *http.Request, binding repository.WebhookBinding) namedDelivery {
	named := namedDelivery{id: deliveryIdentifier(r, binding), window: handler.limits.DeliveryWindow}
	signed, replayGuarded := signedDeliveryFrom(r)
	formSend, fromPage := formSendFrom(r)
	switch {
	case replayGuarded:
		named.id, named.window = signed.id, max(named.window, signed.window)
	case fromPage:
		named.id, named.window = formSend, max(named.window, formSendWindow)
	}
	named.replayGuarded, named.fromPage = replayGuarded, fromPage
	return named
}

// acceptRun claims a delivery and starts its run.
func (handler *Handler) acceptRun(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, run acceptance) (execution.Record, bool) {
	// The run is stored then, or has it.
	defer BodyOf(r).Done()
	resume, start, fast := run.resume, run.start, run.fast
	// The claim and the queue are one step: a claim with no execution behind
	// it swallows every retry of the delivery as a duplicate for the whole
	// delivery window, so the delivery is lost. They used to run on the
	// request's context, and a signal or a hang-up between them left exactly
	// that. They run on a context neither ends, bounded by acceptTimeout so a
	// store that hangs cannot hold the request past the shutdown window.
	accept, cancelAccept := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancelAccept()

	// A retried delivery must not run the workflow twice. WAHA retries fifteen
	// times at two-second intervals, so a slow workflow that eventually
	// succeeds could otherwise send fifteen WhatsApp replies.
	// A verified timestamped signature identifies its request better than any
	// header the sender sets, and is the one identifier a replay cannot
	// change without the secret.
	named := handler.nameDelivery(r, binding)
	deliveryID, window, replayGuarded, fromPage := named.id, named.window, named.replayGuarded, named.fromPage
	// The claim names the execution before it exists, so a server that dies
	// between the two leaves a claim the retry can finish: it queues under the
	// same ID, and only one of any number of requests can. The files of a chat
	// message are stored while it is queued, so it keeps the plain claim, and so
	// does a fast run, which is stored only after it answered.
	executionID, pending := "", ""
	if resume != nil && deliveryID != "" {
		minted := run.executionID
		if minted == "" {
			var err error
			if minted, err = workflow.NewID("exec"); err != nil {
				handler.count(binding.TenantID, metrics.WebhookRefused)
				problem(w, http.StatusInternalServerError, "The workflow could not be queued.")
				return execution.Record{}, false
			}
		}
		executionID, pending = minted, repository.PendingDelivery(minted)
	}
	// settled is whether the claim, if any, was written with the run.
	var record execution.Record
	var err error
	var settled bool
	retries := 0
	for attempt := 1; ; attempt++ {
		var claim repository.QueuedClaim
		if deliveryID != "" {
			owner, claimed, claimErr := handler.bindings.ClaimDelivery(accept, binding.TenantID, binding.Route, deliveryID, pending, window)
			if claimErr != nil && replayGuarded {
				// A retry dedupe may fail open; the replay guard may not, or a
				// database hiccup would let a captured request run twice. The
				// sender is told to try again, which a genuine sender can.
				handler.replayUnchecked(w, binding, claimErr)
				return execution.Record{}, false
			}
			ownerID, unfinished := repository.DeliveryExecution(owner)
			if claimErr == nil && !claimed && unfinished && resume != nil {
				// The request that claimed this delivery never queued its run,
				// or is about to: whoever stores the execution first has it.
				claimed = true
				if run.executionID == "" {
					executionID = ownerID
				} else if ownerID != run.executionID {
					// This one's files are under another ID.
					claimed = handler.takeOver(accept, r, binding, deliveryID, ownerID, run.executionID)
					if !claimed {
						if attempt < claimAttempts && accept.Err() == nil {
							continue
						}
						// Neither queued nor this one's to queue. It must not
						// be answered as received: nothing may ever run.
						handler.stillPending(w, r, binding)
						return execution.Record{}, false
					}
				}
			}
			if claimErr == nil && !claimed && fromPage && !replayGuarded && retries < formSendRetries && handler.sendsAgain(r, binding, ownerID) {
				// Claimed by the run that failed as well, so of two that
				// send it again at once one is the repeat of the other.
				again := formSendID(deliveryID, ownerID)
				if refused := handler.monthUsed(r, binding); refused != nil && !handler.claimed(r, binding, again) {
					// It arrived before, and would start a run all the same.
					handler.refuseMonth(w, r, binding, refused)
					return execution.Record{}, false
				}
				retries++
				attempt = 0
				deliveryID = again
				executionID, _ = repository.DeliveryExecution(pending)
				continue
			}
			if claimErr == nil && !claimed {
				// Consumed without a second run, which is what the sender wanted:
				// counted as accepted rather than filtered, because a filter is a
				// choice the trigger made and this is the dedupe doing its job.
				handler.count(binding.TenantID, metrics.WebhookAccepted)
				if fromPage && !replayGuarded {
					return handler.sentBefore(w, r, binding, ownerID)
				}
				handler.answerDuplicate(w, r, binding, ownerID)
				return execution.Record{}, false
			}
			if claimErr == nil {
				claim = repository.QueuedClaim{Route: binding.Route, DeliveryID: deliveryID, Window: window}
			}
			// Otherwise the retry dedupe fails open: the delivery runs whether
			// or not its claim was written, under the ID that claim would name.
		}
		if executionID == "" {
			record, err = start(accept)
		} else {
			record, err = resume(accept, executionID, claim)
		}
		if errors.Is(err, repository.ErrClaimLost) && attempt < claimAttempts {
			// Another request had the claim meanwhile. What it says now decides,
			// and an ID it no longer names is not used again.
			executionID, _ = repository.DeliveryExecution(pending)
			continue
		}
		if err != nil && executionID != "" {
			// It may be there all the same: another request for this delivery
			// queued it, or the answer to the write was lost on its way.
			if stored, getErr := handler.storedRun(r, binding, executionID); getErr == nil {
				record, err = stored, nil
			}
		}
		settled = claim != (repository.QueuedClaim{}) && executionID != ""
		break
	}
	if err == nil {
		noteEndpointExecution(r, record.ID)
	}
	if err == nil && deliveryID != "" && !settled {
		// The claim was taken before the execution existed, so that two
		// concurrent retries could not both pass it. Now that there is an
		// execution to point at, record it — a later duplicate can then be
		// answered with the original's outcome rather than a bare accept.
		_ = handler.bindings.RecordDeliveryExecution(accept, binding.TenantID, binding.Route, deliveryID, record.ID)
	}
	if err != nil {
		if deliveryID != "" && executionID == "" && (r.Context().Err() == nil || fast) {
			// Nothing ran, so the claim must not stand: the sender's retry of
			// the same delivery would be answered as a duplicate of nothing.
			// Kept when the caller went away mid-queue, because then the
			// execution may have been stored after all, and a retry running a
			// second time is worse than one answered as a duplicate. A fast run
			// that did not start is stored nowhere, whoever is still there.
			//
			// A claim that names its execution as pending is left alone: the
			// retry takes it over, and may be doing so right now.
			if releaseErr := handler.bindings.ReleaseDelivery(context.WithoutCancel(r.Context()), binding.TenantID, binding.Route, deliveryID); releaseErr != nil {
				handler.logger.Warn("a delivery claim could not be released after queueing failed",
					"route", binding.Route, "error", releaseErr)
			}
		}
		handler.refuseUnqueued(w, binding, err)
		return execution.Record{}, false
	}
	handler.count(binding.TenantID, metrics.WebhookAccepted)
	return record, true
}

// claimTaker is a store in which a claim can change the run it waits for.
type claimTaker interface {
	TakeOverDelivery(ctx context.Context, tenantID, route, deliveryID, fromExecutionID, executionID string) (bool, error)
}

var _ claimTaker = (*repository.GORMWorkflowStore)(nil)

const (
	// claimPatience is how long the request that holds a claim is given to queue
	// its run, before another one with files of its own takes the claim: it
	// takes milliseconds, unless its server is gone.
	claimPatience = 1500 * time.Millisecond
	claimLook     = 50 * time.Millisecond
)

// takeOver has a claim wait for the run named executionID instead of the one it
// was taken for, ownerID, and reports whether it does. It does not once that one
// is queued, which is what the claim says when it is read again.
func (handler *Handler) takeOver(ctx context.Context, r *http.Request, binding repository.WebhookBinding, deliveryID, ownerID, executionID string) bool {
	taker, ok := handler.bindings.(claimTaker)
	if !ok {
		return false
	}
	look := time.NewTicker(claimLook)
	defer look.Stop()
	for patience := time.Now().Add(claimPatience); time.Now().Before(patience); {
		if _, err := handler.storedRun(r, binding, ownerID); err == nil {
			return false
		}
		select {
		case <-look.C:
		case <-ctx.Done():
			return false
		}
	}
	taken, err := taker.TakeOverDelivery(ctx, binding.TenantID, binding.Route, deliveryID, ownerID, executionID)
	if err != nil {
		handler.logger.Warn("a delivery's claim could not be taken over", "route", binding.Route, "error", err)
	}
	return taken
}

// stillPending has whoever sent a delivery send it again in a moment.
func (handler *Handler) stillPending(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) {
	handler.logger.Warn("a delivery with files was turned away: its claim waits for a run that is not there",
		"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID)
	handler.refuseUnread(w, r, binding, &bodyRefusal{status: http.StatusServiceUnavailable, detail: "The request could not be accepted just now. Try again shortly."})
}

// refuseUnqueued answers a request whose run could not be queued.
func (handler *Handler) refuseUnqueued(w http.ResponseWriter, binding repository.WebhookBinding, err error) {
	if errors.Is(err, repository.ErrNotFound) {
		// The workflow was switched off or replaced since its route was found.
		err = fmt.Errorf("%w: %w", errRouteChanged, err)
	}
	// Logged rather than only answered: the caller gets a generic 500 on
	// purpose, and without this the cause — a workflow that fails to compile, a
	// version that was archived — is invisible to the operator.
	if unexpected(err) {
		handler.logger.Error("a webhook delivery could not be queued",
			"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "error", err)
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	switch {
	case notStarted(err):
		answerNotStarted(w, err)
	case errors.Is(err, binary.ErrTooLarge):
		problem(w, http.StatusRequestEntityTooLarge, "A file in this message is larger than this server keeps.")
	default:
		problem(w, http.StatusInternalServerError, "The workflow could not be queued.")
	}
}

// replayUnchecked refuses a signed request that could not be checked for
// replay.
func (handler *Handler) replayUnchecked(w http.ResponseWriter, binding repository.WebhookBinding, err error) {
	handler.logger.Warn("a signed delivery could not be checked for replay",
		"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "error", err)
	handler.count(binding.TenantID, metrics.WebhookRefused)
	problem(w, http.StatusServiceUnavailable, "The request could not be checked for replay. Try again.")
}

// claimAttempts is how often a delivery reads its claim again after another
// request had it meanwhile. Each time takes a run that was stored and deleted,
// or a claim that expired, while this request stood still.
const claimAttempts = 3

// storedRun reads a run that queueing answered with an error, without its data
// and on time of its own: the error may be that the time to accept the delivery
// is over.
func (handler *Handler) storedRun(r *http.Request, binding repository.WebhookBinding, executionID string) (execution.Record, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	return handler.runHead(ctx, repository.TenantScope{ID: binding.TenantID}, executionID)
}

// ChatFileRunner queues the run of a chat message that brought files. The
// engine's Service implements it.
type ChatFileRunner interface {
	QueueWebhookFiles(ctx context.Context, binding repository.WebhookBinding, payload json.RawMessage, files []chatfiles.File) (execution.Record, error)
}

var _ ChatFileRunner = (*engine.Service)(nil)

// claimedRunner queues a run under an ID the boundary minted. The engine's
// Service implements it; for a runner that does not, a claim whose run was
// never queued stands until it expires.
type claimedRunner interface {
	QueueWebhookClaimed(ctx context.Context, executionID string, claim repository.QueuedClaim, binding repository.WebhookBinding, payload json.RawMessage) (execution.Record, error)
}

var _ claimedRunner = (*engine.Service)(nil)

// claimedRunner is the runner for a delivery without files, or nil.
func (handler *Handler) claimedRunner(files []chatfiles.File) claimedRunner {
	runner, ok := handler.runner.(claimedRunner)
	if !ok || len(files) > 0 {
		return nil
	}
	return runner
}

// queueRun queues a delivery's run, with the files a chat message brought.
func (handler *Handler) queueRun(ctx context.Context, binding repository.WebhookBinding, payload json.RawMessage, files []chatfiles.File) (record execution.Record, err error) {
	if len(files) == 0 {
		err = handler.queuePublished(ctx, binding, func(binding repository.WebhookBinding) error {
			record, err = handler.runner.QueueWebhook(ctx, binding, payload)
			return err
		})
		return record, err
	}
	runner, ok := handler.runner.(ChatFileRunner)
	if !ok {
		return execution.Record{}, errors.New("this runner cannot queue a message with files")
	}
	return runner.QueueWebhookFiles(ctx, binding, payload, files)
}

// acceptTimeout bounds the claim and the queue once a delivery is accepted.
// Both are single writes that take milliseconds on a healthy store; the bound
// only keeps a hung one from holding the request past the default shutdown
// window.
const acceptTimeout = 5 * time.Second

// unstopped is r on a context the shutdown signal does not end; see
// shutdown.Unstopped.
func unstopped(r *http.Request) (*http.Request, context.CancelFunc) {
	ctx, release := shutdown.Unstopped(r.Context())
	return r.WithContext(ctx), release
}

// refuseEnded answers a request whose context has ended before anything was
// accepted for it, and reports whether it did.
//
// A server that is stopping answers 503 with Retry-After. Nothing was claimed or
// queued, so the retry runs the delivery exactly once — the opposite of the 503
// a held caller gets, which has no Retry-After because its run may still finish.
// It is not logged: it is the stop doing its job, and a rolling deploy would
// otherwise log one error per delivery in flight. A client that went away is
// answered nothing, because nobody would read it.
func (handler *Handler) refuseEnded(w http.ResponseWriter, r *http.Request, tenantID string) bool {
	if r.Context().Err() == nil {
		return false
	}
	handler.count(tenantID, metrics.WebhookRefused)
	if shutdown.Stopping(r.Context()) {
		w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		problem(w, http.StatusServiceUnavailable, shutdown.NotAcceptedDetail)
	}
	return true
}

type mode int

const (
	modeImmediate mode = iota
	modeLastNode
	modeResponseNode
	modeStreaming
)

// hostedPage renders the page a trigger serves on this route, if it serves one.
//
// The lookup ignores the method on purpose. A form's page and its submission are
// two methods of one endpoint, and a document that named only the submission —
// an import, or an API client that did not write the default — would otherwise
// answer 404 to the browser asking for the page it was told about.
//
// An error means a route could not be looked up, so whether there is a page is
// not known.
func (handler *Handler) hostedPage(r *http.Request, path string) (repository.WebhookBinding, []byte, bool, error) {
	if handler.bindings == nil {
		return repository.WebhookBinding{}, nil, false, nil
	}
	candidates := []string{path}
	if route, _, found := strings.Cut(path, "/"); found {
		candidates = append(candidates, route)
	}
	for _, candidate := range candidates {
		bindings, err := handler.bindings.ResolveRoute(r.Context(), candidate)
		if errors.Is(err, repository.ErrUnavailable) {
			return repository.WebhookBinding{}, nil, false, err
		}
		if err != nil {
			continue
		}
		for _, binding := range bindings {
			if binding.Endpoint != nil {
				continue
			}
			kind := handler.triggers.Lookup(binding.NodeType)
			if kind.Page == nil || kind.Page.Form == nil {
				continue
			}
			form := kind.Page.Form(Delivery{Request: r, Binding: binding})
			form.SendKey, form.FileLimit = newSendKey(), handler.fileLimit()
			return binding, renderForm(pageLanguage(r), form, requestURL(r), nil, nil), true, nil
		}
	}
	return repository.WebhookBinding{}, nil, false, nil
}

// admit runs the checks every request to a bound route faces before anything is
// served: the address allow-list, then the credential.
//
// The allow-list is checked before the credential so a refused caller cannot use
// the endpoint to probe for valid secrets. It is one function because the
// hosted page and the delivery must face the same gate — the page used to be
// written before either check, so a form restricted by IP allow-list or by
// basic auth served its title, labels and options to any caller who found the
// URL.
func (handler *Handler) admit(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) bool {
	// Activation refuses such a setting. A workflow that was active before it
	// did is closed here: read as no setting at all, it would be open.
	if !readableAccess(binding) {
		problem(w, http.StatusInternalServerError, "This webhook's access settings cannot be read, so it takes no requests.")
		return false
	}
	if !addressAllowed(r, binding) {
		problem(w, http.StatusForbidden, "This webhook does not accept requests from your address.")
		return false
	}
	// The deployment switch is checked before the trigger's own credential so
	// a refusal names the fix, and the workflow where the address is not
	// public. It sits after the allow-list on
	// purpose: a caller the address check already refused is not the one to
	// hand a workflow id to.
	if handler.requireAuth && !handler.authenticates(r, binding) {
		handler.refuseUnauthenticated(w, binding)
		return false
	}
	authentication, _ := binding.Parameters["authentication"].(string)
	if status, err := handler.authenticate(r, binding); err != nil {
		// The challenge belongs to basic auth alone: a header-auth or JWT
		// caller that was refused has no browser credential prompt to answer,
		// and advertising one would invite a retry with a scheme this endpoint
		// does not accept.
		chat := handler.triggers.Lookup(binding.NodeType).Chat
		if status == http.StatusUnauthorized && authentication == "basicAuth" {
			w.Header().Set("WWW-Authenticate", basicChallenge(binding, chat))
		}
		if status == http.StatusUnauthorized && authentication == AuthAPIKey {
			w.Header().Set("WWW-Authenticate", `Bearer realm="api"`)
		}
		if status == http.StatusUnauthorized && chat && authentication == ChatAuthUser &&
			(r.Method == http.MethodGet || r.Method == http.MethodHead) {
			// A person opened the chat's page without being signed in, so
			// the answer is a page telling them how to be, not a problem
			// document their browser would show as text.
			handler.writeChatSignIn(w, r)
			return false
		}
		if status == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
		}
		message := err.Error()
		if status == http.StatusUnauthorized && handler.triggers.Lookup(binding.NodeType).MCP {
			// An MCP client is told its credential was refused, not which
			// scheme the endpoint checks: the owner who handed out the token
			// told its holder that, and nobody else needs it. A missing and a
			// wrong credential read the same.
			message = mcpAuthenticationFailed
		}
		problem(w, status, message)
		return false
	}
	return true
}

// resolveBinding finds the binding for one request, filling path parameters.
//
// A request may carry segments after the route — that is how n8n's
// `/webhook/<id>/user/:id` endpoints work — so an exact lookup is tried first
// and the route is then matched against the node's own path pattern.
func (handler *Handler) resolveBinding(ctx context.Context, method, path string) (repository.WebhookBinding, map[string]any, error) {
	binding, err := handler.bindings.Resolve(ctx, method, path)
	if err == nil {
		return binding, nil, nil
	}
	// Only a path nothing is bound on falls through to the pattern match. Any
	// other failure belongs to the route that was found, and trying a shorter
	// path would only hide it behind "no binding".
	if !errors.Is(err, repository.ErrNotFound) {
		return repository.WebhookBinding{}, nil, err
	}
	route, rest, found := strings.Cut(path, "/")
	if !found || strings.TrimSpace(rest) == "" {
		return repository.WebhookBinding{}, nil, errNoBinding
	}
	binding, err = handler.bindings.Resolve(ctx, method, route)
	if err != nil {
		return repository.WebhookBinding{}, nil, err
	}
	params, matched := matchPathParams(binding.Path, strings.Split(rest, "/"))
	if !matched {
		return repository.WebhookBinding{}, nil, errNoBinding
	}
	return binding, params, nil
}

// unroutable answers a request no binding was found for.
//
// An inactive, deleted, or never-activated workflow has no binding, and a
// wrong method has none either. Answering both the same way keeps the endpoint
// from confirming which workflows exist.
//
// A route that is there and could not be read is answered the same way, so the
// sender learns nothing more — but it is a fault, not a stranger guessing, and
// the operator is told: after a key rotation, a route whose registration kept
// a secret cannot open it, and would otherwise 404 with no trace. The route is
// logged, never the rest of the path.
//
// A database that does not answer is another matter: it says nothing about the
// route, and is the same for every route there is. 404 would tell a sender the
// address is gone, and many stop sending to one that is.
func (handler *Handler) unroutable(w http.ResponseWriter, r *http.Request, path string, err error) {
	handler.count("", metrics.WebhookRefused)
	// A sender that went away ends the lookup too, which is no fault.
	if !errors.Is(err, repository.ErrNotFound) && r.Context().Err() == nil {
		route, _, _ := strings.Cut(path, "/")
		handler.logger.Error("a webhook delivery could not be routed", "route", route, "error", err)
	}
	if errors.Is(err, repository.ErrUnavailable) {
		routingUnavailable(w, r)
		return
	}
	nothingHere(w, r)
}

// opensPage reports whether a person is looking at the answer: a browser
// opening the address, not a program calling it.
func opensPage(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && wantsPage(r)
}

// nothingHere answers an address no active workflow is bound to: a problem
// document for a caller, and a page for the person who followed a form's or a
// chat's link after its workflow was switched off.
func nothingHere(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Accept")
	if opensPage(r) {
		writeMessage(w, r, http.StatusNotFound, "Nothing here right now",
			"No active workflow answers this address. The link may be wrong, or the workflow behind it is switched off.", false)
		return
	}
	problem(w, http.StatusNotFound, "No active workflow is bound to this webhook.")
}

// routingUnavailable answers a request whose route could not be looked up. It
// asks for the request again, because nothing was accepted.
func routingUnavailable(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
	if opensPage(r) {
		writeMessage(w, r, http.StatusServiceUnavailable, "Not available just now", "This page could not be opened. Try again in a moment.", false)
		return
	}
	problem(w, http.StatusServiceUnavailable, "The request could not be routed. Try again.")
}

// errNoBinding is a path nothing answers on. It is a not-found like the
// repository's, which is what tells it apart from a route that failed.
var errNoBinding = fmt.Errorf("%w: no binding for this path", repository.ErrNotFound)

// matchPathParams maps trailing request segments onto a route pattern.
//
// n8n serves `/webhook/<id>/user/:id`, so a node's path pattern is part of the
// URL after its identifier. KilasFlow's route is one opaque segment replacing
// both, so the pattern's *trailing* segments are what a request after the route
// supplies: `/user/:id` takes one segment, `:id/orders` takes two and matches
// `orders` literally.
func matchPathParams(pattern string, rest []string) (map[string]any, bool) {
	if len(rest) == 0 {
		return nil, false
	}
	segments := strings.Split(strings.Trim(pattern, "/"), "/")
	if len(rest) > len(segments) {
		return nil, false
	}
	tail := segments[len(segments)-len(rest):]
	params := make(map[string]any, len(rest))
	for index, segment := range tail {
		value := rest[index]
		if value == "" {
			return nil, false
		}
		if name, variable := strings.CutPrefix(segment, ":"); variable && name != "" {
			params[name] = value
			continue
		}
		if segment != value {
			return nil, false
		}
	}
	return params, true
}

// servePreflight answers a CORS preflight for a bound route.
//
// The methods advertised are the ones actually bound on the route plus OPTIONS
// itself, so a browser learns that a GET-only endpoint will refuse its POST
// instead of discovering it as a 404 with no CORS headers — which is what a
// browser reports as an opaque CORS failure.
func (handler *Handler) servePreflight(w http.ResponseWriter, r *http.Request, path string) {
	route, _, _ := strings.Cut(path, "/")
	bindings, err := handler.bindings.ResolveRoute(r.Context(), route)
	if errors.Is(err, repository.ErrNotFound) {
		bindings, err = handler.listening(r.Context(), route)
	}
	if errors.Is(err, repository.ErrUnavailable) {
		routingUnavailable(w, r)
		return
	}
	if err != nil || len(bindings) == 0 || bindings[0].Endpoint != nil {
		problem(w, http.StatusNotFound, "No active workflow is bound to this webhook.")
		return
	}
	applyCORS(w, r, bindings[0])

	methods := make([]string, 0, len(bindings)+1)
	seen := make(map[string]bool, len(bindings)+1)
	for _, binding := range bindings {
		if seen[binding.Method] {
			continue
		}
		seen[binding.Method] = true
		methods = append(methods, binding.Method)
	}
	if !seen[http.MethodOptions] {
		methods = append(methods, http.MethodOptions)
	}
	w.Header().Set("Access-Control-Allow-Methods", strings.Join(methods, ", "))
	if requested := r.Header.Get("Access-Control-Request-Headers"); requested != "" {
		w.Header().Set("Access-Control-Allow-Headers", requested)
	}
	w.Header().Set("Access-Control-Max-Age", "300")
	w.WriteHeader(http.StatusNoContent)
}

// applyCORS answers a cross-origin caller.
//
// n8n sends these headers on every webhook answer and defaults its allow-list
// to `*`, echoing the caller's own origin. KilasFlow sent none at all, so a
// chat widget, a landing-page form or an SPA backend — the ordinary
// "n8n webhook as an API" shape — failed in the browser before it started.
func applyCORS(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return
	}
	allowed := allowedOrigins(binding)
	if len(allowed) == 0 || allowed["*"] || allowed[strings.ToLower(origin)] {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Add("Vary", "Origin")
	}
}

// allowedOrigins reads the trigger's own origin allow-list.
//
// An absent list is `*`, which is n8n's default. A list that does not name the
// caller's origin sets no header at all, which is what makes the browser refuse
// the response rather than the workflow silently accepting it.
func allowedOrigins(binding repository.WebhookBinding) map[string]bool {
	allowed := map[string]bool{}
	for _, entry := range originEntries(binding) {
		allowed[entry] = true
	}
	return allowed
}

// originEntries reads the trigger's allowedOrigins option, the one way every
// reader of it does — the CORS answer and a chat page's frame-ancestors: the
// entries split on commas, whitespace and line breaks, each trimmed, without
// a trailing slash (a browser's Origin has none, and an origin copied from
// the address bar often does), and in lower case. Empty entries are dropped.
// What an entry means is each reader's own: `*` stays `*`, and anything that
// is not exactly an origin is left for the reader to refuse.
func originEntries(binding repository.WebhookBinding) []string {
	options, _ := binding.Parameters["options"].(map[string]any)
	raw, _ := options["allowedOrigins"].(string)
	fields := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	entries := make([]string, 0, len(fields))
	for _, field := range fields {
		if entry := strings.ToLower(strings.TrimRight(strings.TrimSpace(field), "/")); entry != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

// addressAllowed applies the trigger's IP allow-list.
//
// An n8n endpoint restricted by `ipWhitelist` used to arrive here open, which
// silently published a protected endpoint to the internet. Both single
// addresses and CIDR ranges are accepted, which is what n8n's own field takes.
//
// The check uses the connection's own peer address and deliberately does not
// trust X-Forwarded-For: a header any caller can set is not a source of truth
// for an allow-list, and honouring it would let a caller name itself an allowed
// address. A deployment behind a reverse proxy therefore sees the proxy's
// address and should enforce the list there as well; that fails closed, which
// is the right direction for an access rule.
func addressAllowed(r *http.Request, binding repository.WebhookBinding) bool {
	options, _ := binding.Parameters["options"].(map[string]any)
	raw, _ := options["ipWhitelist"].(string)
	entries := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' })
	if len(entries) == 0 {
		return true
	}
	peer, err := netip.ParseAddr(peerAddress(r))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			if prefix.Contains(peer) {
				return true
			}
			continue
		}
		if address, err := netip.ParseAddr(entry); err == nil && address == peer {
			return true
		}
	}
	return false
}

// readableAccess says whether the settings that decide who may call are ones
// this server reads: text, or not set.
func readableAccess(binding repository.WebhookBinding) bool {
	options, _ := binding.Parameters["options"].(map[string]any)
	if expression.IsExpression(binding.Parameters["options"]) {
		return false
	}
	for _, value := range []any{binding.Parameters["authentication"], options["ipWhitelist"]} {
		if _, isText := value.(string); !isText && value != nil {
			return false
		}
	}
	return true
}

// peerAddress is the address the connection came from, without its port.
func peerAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

// ignoreBots reports whether a delivery looks like a crawler rather than a
// caller, which is what n8n's own option of that name skips.
func ignoreBots(r *http.Request, binding repository.WebhookBinding) bool {
	options, _ := binding.Parameters["options"].(map[string]any)
	enabled, _ := options["ignoreBots"].(bool)
	if !enabled {
		return false
	}
	agent := strings.ToLower(r.Header.Get("User-Agent"))
	if agent == "" {
		return false
	}
	for _, marker := range []string{"bot", "crawler", "spider", "preview", "facebookexternalhit", "slackbot", "telegrambot", "curl/"} {
		if strings.Contains(agent, marker) {
			return true
		}
	}
	return false
}

func responseMode(binding repository.WebhookBinding) mode {
	switch value, _ := binding.Parameters["responseMode"].(string); value {
	case "lastNode":
		return modeLastNode
	case "responseNode":
		return modeResponseNode
	case "streaming":
		// Only an API endpoint streams. n8n's Webhook names a mode the same
		// and its node refuses it, so a webhook binding that carries it
		// anyway (a document that skipped validation) waits for the run as
		// an API endpoint does by default.
		if binding.Endpoint != nil {
			return modeStreaming
		}
		return modeResponseNode
	case "":
		// An API endpoint answers from its graph unless told otherwise: an
		// endpoint that acknowledged before the run finished could not
		// return what it was asked for. A webhook keeps n8n's default.
		if binding.Endpoint != nil {
			return modeResponseNode
		}
		return modeImmediate
	default:
		return modeImmediate
	}
}

// responseStatus is the status a webhook answers with.
//
// The trigger's `options.responseCode` is what n8n's own option writes, and the
// top-level `responseCode` is where KilasFlow kept it before the options
// collection existed — both are read so a workflow saved either way keeps
// answering with the code it was configured for.
func responseStatus(binding repository.WebhookBinding) int {
	options, _ := binding.Parameters["options"].(map[string]any)
	for _, value := range []any{options["responseCode"], binding.Parameters["responseCode"]} {
		code, ok := value.(float64)
		if text, isText := value.(string); isText {
			// As an agent or a form writes a number.
			parsed, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
			code, ok = parsed, err == nil
		}
		if ok && code >= 100 && code <= 599 {
			return int(code)
		}
	}
	return http.StatusOK
}

// credentialTypesForAuth is the credential type each inbound mode verifies with.
//
// The type is read from the mode rather than from whichever entry the binding's
// `$credentials` map happens to yield first: the Webhook node offers three
// credential types and a document may carry more than one, so a first-entry
// lookup would resolve a different credential on each request — Go randomises
// map iteration — and refuse legitimate callers intermittently. The node
// package declares the same mapping for its activation validator; this package
// cannot import it without depending on node definitions.
var credentialTypesForAuth = map[string]string{
	"basicAuth":  "httpBasicAuth",
	"headerAuth": "httpHeaderAuth",
	"jwtAuth":    "jwtAuth",
	// Offered by the MCP Server Trigger alone, as n8n's is: an MCP client
	// sends a bearer token, and the Webhook node never offered this mode.
	"bearerAuth": "httpBearerAuth",
	AuthHMAC:     "hmacAuth",
}

// authenticate applies the binding's configured V1 auth mode.
func (handler *Handler) authenticate(r *http.Request, binding repository.WebhookBinding) (int, error) {
	authentication, _ := binding.Parameters["authentication"].(string)
	switch authentication {
	case "", "none":
		return 0, nil
	case AuthAPIKey:
		return handler.authenticateEndpointKey(r, binding)
	case ChatAuthUser:
		return handler.authenticateChatCaller(r, binding)
	case "basicAuth", "headerAuth", "jwtAuth", "bearerAuth", AuthHMAC:
	default:
		return http.StatusInternalServerError, errors.New("The webhook authentication mode is not supported.")
	}

	credentialType := credentialTypesForAuth[authentication]
	credentialID := credentialReference(binding, credentialType)
	if credentialID == "" || handler.credentials == nil {
		// A webhook configured to authenticate but unable to is closed, not
		// open: failing open would silently publish an unprotected endpoint.
		return http.StatusInternalServerError, errors.New("This webhook requires a credential that is not configured.")
	}
	record, fields, err := handler.credentials.Resolve(r.Context(), repository.TenantScope{ID: binding.TenantID}, credentialID)
	if err != nil {
		return http.StatusInternalServerError, errors.New("This webhook's credential could not be resolved.")
	}

	switch authentication {
	case "basicAuth":
		if record.Type != credentialType {
			return http.StatusInternalServerError, errors.New("This webhook is bound to a credential of the wrong type.")
		}
		user, password, ok := r.BasicAuth()
		if !ok || !equal(user, fields["user"]) || !equal(password, fields["password"]) {
			return http.StatusUnauthorized, errors.New("Basic authentication failed.")
		}
	case "headerAuth":
		if record.Type != credentialType {
			return http.StatusInternalServerError, errors.New("This webhook is bound to a credential of the wrong type.")
		}
		name := strings.TrimSpace(fields["name"])
		if name == "" || !equal(r.Header.Get(name), fields["value"]) {
			return http.StatusUnauthorized, errors.New("Header authentication failed.")
		}
		withVerifiedHeader(r, name)
	case "bearerAuth":
		if record.Type != credentialType {
			return http.StatusInternalServerError, errors.New("This webhook is bound to a credential of the wrong type.")
		}
		// A credential with no token would match a request with none, and
		// "Bearer " alone; it is a misconfiguration, so it is closed.
		token := fields["token"]
		if strings.TrimSpace(token) == "" {
			return http.StatusInternalServerError, errors.New("This webhook's bearer credential has no token.")
		}
		scheme, presented, found := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
		if !found || !strings.EqualFold(scheme, "Bearer") || !equal(strings.TrimSpace(presented), token) {
			return http.StatusUnauthorized, errors.New("Bearer authentication failed.")
		}
	case "jwtAuth":
		if record.Type != credentialType {
			return http.StatusInternalServerError, errors.New("This webhook is bound to a credential of the wrong type.")
		}
		claims, status, err := verifyJWT(r, fields)
		if err != nil {
			return status, err
		}
		withJWTClaims(r, claims)
	case AuthHMAC:
		if record.Type != credentialType {
			return http.StatusInternalServerError, errors.New("This webhook is bound to a credential of the wrong type.")
		}
		return handler.verifyHMACSignature(r, fields, time.Now())
	}
	return 0, nil
}

// credentialFields resolves the credential of one type the binding names.
//
// The type is checked rather than trusted: a binding whose reference points at
// a credential of another type is a misconfiguration, and using it anyway would
// hand a bot token to something expecting an API key.
func (handler *Handler) credentialFields(ctx context.Context, binding repository.WebhookBinding, credentialType string) (map[string]string, error) {
	if handler.credentials == nil {
		return nil, errors.New("credentials are not configured on this server")
	}
	references, _ := binding.Parameters["$credentials"].(map[string]any)
	id, _ := references[credentialType].(string)
	if strings.TrimSpace(id) == "" {
		return nil, fmt.Errorf("this trigger has no %s credential attached", credentialType)
	}
	record, fields, err := handler.credentials.Resolve(ctx, repository.TenantScope{ID: binding.TenantID}, id)
	if err != nil {
		return nil, fmt.Errorf("this trigger's %s credential could not be resolved", credentialType)
	}
	if record.Type != credentialType {
		return nil, fmt.Errorf("this trigger is bound to a %s credential, not %s", record.Type, credentialType)
	}
	return fields, nil
}

// credentialReference is the credential a binding attached for one type.
//
// Keyed by the type the auth mode names, never by "whichever entry comes
// first": see credentialTypesForAuth.
func credentialReference(binding repository.WebhookBinding, credentialType string) string {
	credentialsValue, ok := binding.Parameters["$credentials"].(map[string]any)
	if !ok {
		return ""
	}
	id, _ := credentialsValue[credentialType].(string)
	return strings.TrimSpace(id)
}

// verifiedHeaderKey carries the name of the header a header-auth trigger
// verified from admit to readDelivery, which withholds it.
type verifiedHeaderKey struct{}

func withVerifiedHeader(r *http.Request, name string) {
	*r = *r.WithContext(context.WithValue(r.Context(), verifiedHeaderKey{}, name))
}

func verifiedHeader(r *http.Request) string {
	name, _ := r.Context().Value(verifiedHeaderKey{}).(string)
	return name
}

// equal compares in constant time so a wrong secret cannot be discovered by
// timing how long the comparison took.
func equal(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// readDelivery captures everything the HTTP boundary knows about a request,
// including the exact bytes the client sent, the caller's headers verbatim, and
// the raw query.
//
// The caller's headers are stored with the run rather than redacted here: they
// are part of what the workflow executed on, so an imported n8n workflow's own
// `$json.headers['x-api-key']` check has to read the caller's value. What keeps
// them from reaching anyone else is the read boundary — every record served by
// the executions API or the live event feed goes through execution.Redact.
//
// Those bytes used to be discarded the moment the body was decoded, and the
// envelope was re-marshalled from the decoded form — so no signature could ever
// be verified. WAHA's X-Webhook-Hmac is a sha512 over the raw body, and a
// re-marshalled body does not hash to the same value, so HMAC verification was
// not merely unimplemented but impossible.
func (handler *Handler) readDelivery(r *http.Request, binding repository.WebhookBinding, params map[string]any) (Delivery, error) {
	contentType := r.Header.Get("Content-Type")
	raw, body, upload, err := handler.readBody(r, binding, contentType)
	if err != nil {
		return Delivery{}, err
	}

	// Header names are lower-cased, which is what n8n's item carries and what
	// an imported workflow's own `$json.headers['x-api-key']` check is written
	// against — Go's canonical case made every such check miss.
	headers := RequestHeaders(r)
	// The one exception to keeping the caller's headers verbatim: the header
	// this trigger's header auth just verified is the shared secret itself,
	// and its name is whatever the credential says — X-Hook-Pass as readily as
	// X-Api-Key — so the key-based redaction on the read surfaces cannot be
	// relied on to recognise it. It is withheld by that name before anything
	// is stored. The workflow loses nothing by it: the request only got this
	// far because the value matched.
	if name := verifiedHeader(r); name != "" {
		if _, present := headers[strings.ToLower(name)]; present {
			headers[strings.ToLower(name)] = execution.RedactedValue
		}
	}

	caller := redactEndpointKey(r, headers)

	query := RequestQuery(r)

	return Delivery{
		Request: r, RawBody: raw, ContentType: contentType, Binding: binding,
		Headers: headers, Query: query, Params: params, WebhookURL: requestURL(r),
		Body: body, Upload: upload,
		// A verified token's payload, when this trigger's mode put one on the
		// request context. Empty for every other mode.
		Claims: jwtClaims(r),
		// The endpoint key that was verified, without its secret.
		APIKey: caller,
		// A closure rather than the record: a delivery that never verifies
		// never decrypts anything.
		Credential: func(credentialType string) (map[string]string, error) {
			return handler.credentialFields(r.Context(), binding, credentialType)
		},
	}, nil
}

// readBody reads the request's body and decodes it for its trigger. raw is empty
// when the body was stored as it arrived, as an upload to a trigger that takes
// files is.
func (handler *Handler) readBody(r *http.Request, binding repository.WebhookBinding, contentType string) (raw []byte, body any, upload *chatfiles.Upload, err error) {
	kind := handler.triggers.Lookup(binding.NodeType)
	naming, uploading := kind.takesUpload(binding, contentType)
	if uploading {
		if body, upload, err = handler.readUpload(r, binding, naming, contentType); err != nil {
			return nil, nil, nil, err
		}
		fields := runmemory.Size(body)
		if err := weigh(r, handler.runner, binding.TenantID, bodyCopies*fields, fields); err != nil {
			handler.discardUpload(binding, upload)
			return nil, nil, nil, err
		}
		return nil, body, upload, nil
	}
	raw, more, err := readWhole(r, handler.limits.MaxBodyBytes)
	if refusal, refused := refusalOf(err); refused {
		return nil, nil, nil, refusal
	}
	if err != nil {
		return nil, nil, nil, errors.New("The request body could not be read.")
	}
	if more {
		return nil, nil, nil, fmt.Errorf("The request body exceeds the %d byte limit.", handler.limits.MaxBodyBytes)
	}
	if err := WeighBody(r, handler.runner, binding.TenantID, raw, contentType); err != nil {
		return nil, nil, nil, err
	}
	// A chat and an MCP server read the raw body themselves, each with its
	// own bounds (a chat's multipart reader counts its parts; the generic one
	// does not, and would parse a form the chat refuses anyway). Decoding it
	// here too would only spend the work the size cap above still bounds.
	if kind.Chat || kind.MCP {
		return raw, nil, nil, nil
	}
	if _, takesFiles := kind.takesFiles(binding); !takesFiles || naming.Fields != nil {
		return raw, decodeBody(raw, contentType), nil, nil
	}
	decoded, isText := decodeText(raw, contentType)
	if isText {
		return raw, decoded, nil, nil
	}
	// Whatever its type says, it is not text, so it is a file.
	body, upload, err = handler.storeBody(r, binding, naming, bytes.NewReader(raw), contentType)
	return raw, body, upload, err
}

// requestURL is the address the request arrived at, which n8n puts on the item
// as `webhookUrl`.
func requestURL(r *http.Request) string {
	return requestScheme(r) + "://" + r.Host + r.URL.Path
}

// requestScheme is the scheme the request arrived with, by the one rule the
// whole server uses (embed.RequestScheme): https on a TLS connection, else the
// first entry of a proxy's X-Forwarded-Proto.
func requestScheme(r *http.Request) string {
	return embed.RequestScheme(r.Header.Get("X-Forwarded-Proto"), r.TLS != nil)
}

// stateReader is the cheap half of a runner: one status read with no node runs
// and no payloads.
//
// Polling `Get` re-reads the whole execution — every node run, its input and its
// output — twenty times a second, which on a large execution is megabytes per
// poll for a single status field. A runner that implements this is polled
// through it and only read in full once the run is terminal.
type stateReader interface {
	ExecutionState(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Status, bool, error)
}

// awaitResponse answers the caller from the graph.
//
// A Respond to Webhook node answers the caller itself: the executor publishes
// the response as an engine event the moment it runs, and this writes it out
// and returns while the rest of the workflow keeps going. That is n8n's
// behaviour and the point of the node — a Slack or WhatsApp webhook has about
// three seconds to acknowledge, and a workflow that acknowledged and then did
// slow work used to time out, be retried, and duplicate its side effects.
//
// The durable record is still watched, because a run that fails before reaching
// any Respond node has to be answered too, and the broker is optional.
//
// A done request context means one of two things, and they are answered
// differently. The client went away: there is nobody to answer, so nothing is
// written. The server is shutting down: the caller is still connected and
// still owed an answer, so the wait carries on through shutdown.Hold, bounded
// by the response timeout as before and now also by the shutdown window. If the
// window closes first the caller gets 503 rather than nothing, because nothing
// is what net/http sends as an empty 200 — a delivery the sender would record
// as answered.
func (handler *Handler) awaitResponse(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, record execution.Record) {
	handler.awaitRun(w, r, binding, record, runWait{
		nodeAnswers: true,
		timeout:     handler.limits.ResponseTimeout,
		settle: func(w http.ResponseWriter, binding repository.WebhookBinding, record execution.Record) {
			handler.respondFromExecution(w, r, binding, record)
		},
		from: answerFrom{responses: true, last: true, first: true},
	})
}

// runWait is how one held request waits for its run: whether a Respond to
// Webhook node may answer it while the run goes on, how long it waits, and
// how a run that finished without such an answer is answered.
type runWait struct {
	// nodeAnswers lets a Respond node's published answer reply to the caller
	// the moment it arrives. Off for a caller whose answer is the run's own
	// result, which no Respond node writes.
	nodeAnswers bool
	timeout     time.Duration
	// settle answers from the finished run. It is called once, with the
	// whole record, on a live request.
	settle func(http.ResponseWriter, repository.WebhookBinding, execution.Record)
	// from is where in the finished run settle looks for the answer.
	from answerFrom
}

// awaitRun holds a request until its run answers or ends; see awaitResponse,
// which is the webhook's use of it, for what each outcome is owed.
func (handler *Handler) awaitRun(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, record execution.Record, wait runWait) {
	var subscription *events.Subscription
	if handler.events != nil && wait.nodeAnswers {
		// Subscribing replays the events already retained for this execution,
		// so a response published before this line is not missed.
		subscription = handler.events.Subscribe(binding.TenantID, record.ID, 0)
	}

	ctx := r.Context()
	held := false
	// answer is a Respond node's response that arrived in the same instant the
	// request context ended, kept until it is known whether anyone is still
	// there to receive it. Dropping it would leave a responseNode caller
	// waiting for the end of a run that already answered.
	var answer *nodeResponse
	deadline := time.Now().Add(wait.timeout)
	ticker := time.NewTicker(pollInterval)
	// waited ends the wait. It is called before the answer is written, because
	// an event stream is written for as long as its caller listens.
	waited := func() {
		ticker.Stop()
		if subscription != nil {
			subscription.Close()
		}
	}
	defer waited()
	tenant := repository.TenantScope{ID: binding.TenantID}
	defer Awaits(handler.runner, tenant, record.WorkflowID, record.ID, record.Status)()
	polls := pollBackoff{}
	// due is whether the stored status is to be read. It stays set until a
	// read succeeds: the event that announced the end of the run comes once.
	due := false
	for {
		if subscription != nil {
			select {
			case event, open := <-subscription.Events():
				if !open {
					// The broker released the stream; the record is the floor.
					subscription = nil
					continue
				}
				if runEnded(event) {
					// Published after the outcome was stored, so the record
					// is read now rather than at the next poll.
					due = true
					break
				}
				response, found := responseFromEvent(event)
				if !found {
					continue
				}
				response = handler.bound(r, response, binding, record.ID)
				if ctx.Err() == nil {
					waited()
					handler.answerNow(w, response)
					return
				}
				answer = &response
			case now := <-ticker.C:
				due = polls.due(now) || due
			case <-ctx.Done():
			}
		} else {
			select {
			case <-ticker.C:
				due = true
			case <-ctx.Done():
			}
		}

		// One check of the request context, then the hold decided on the
		// context as it was. It used to be read twice — once to decide on the
		// hold, once to decide on returning — and a signal landing between the
		// two returned without a hold and without a write: the empty 200 this
		// wait exists to prevent. A done context stays done, so nothing can
		// change between the check and Hold.
		if ctx.Err() != nil {
			if !held {
				if hold, release, ok := shutdown.Hold(ctx); ok {
					defer release()
					ctx, held = hold, true
				}
			}
			if ctx.Err() != nil {
				if shutdown.WindowClosed(ctx) {
					if answer != nil {
						handler.answerNow(w, *answer)
					} else {
						problem(w, http.StatusServiceUnavailable, shutdownDetail)
					}
				}
				// Anything else is the client gone, before the signal or
				// during the hold, and a response written now would reach
				// nobody.
				return
			}
		}
		if answer != nil {
			waited()
			handler.answerNow(w, *answer)
			return
		}

		var status execution.Status
		var err error
		if due {
			status, err = handler.executionStatus(ctx, tenant, record.ID)
		}
		if ctx.Err() != nil {
			// The read was cut short by the wait ending, not by the store: the
			// top of the loop decides what that owes, and a timeout answered
			// here could go to a client that has already left.
			continue
		}
		if due && err == nil && terminal(status) {
			finished, memory, err := handler.finishedRun(ctx, tenant, record.ID, wait.from)
			if err != nil {
				if ctx.Err() != nil {
					continue
				}
				waited()
				code, detail := answerUnread(status, record.ID, err)
				problem(w, code, detail)
				return
			}
			if held && finished.Status == execution.StatusCancelled {
				// On a SIGTERM the engine interrupts its in-flight run and
				// settles it as cancelled, so a run that ended cancelled while
				// its caller was held is, almost always, this shutdown and not
				// the workflow failing. The generic 500 would tell the sender
				// the workflow broke, which most senders retry — the second
				// run this 503 exists to avoid. A Respond node that answered
				// before the interruption did answer, and still wins.
				if response, found := findResponse(finished.NodeRuns); found && wait.nodeAnswers {
					answerHeld(w, memory, func(w http.ResponseWriter) {
						writeResponse(w, handler.bound(r, response, binding, record.ID))
					})
				} else {
					memory.Close()
					problem(w, http.StatusServiceUnavailable, shutdownCancelledDetail)
				}
				return
			}
			waited()
			answerHeld(w, memory, func(w http.ResponseWriter) { wait.settle(w, binding, finished) })
			return
		}
		due = due && err != nil
		if time.Now().After(deadline) {
			problem(w, http.StatusGatewayTimeout, "The workflow did not finish before the response timeout.")
			return
		}
	}
}

// pollInterval is how often a held request wakes to look at its run.
const pollInterval = 25 * time.Millisecond

// maxPollBackoff bounds how stale a held request can be when the run's events
// do not reach it: the longest a lost event delays an answer.
const maxPollBackoff = 250 * time.Millisecond

// pollBackoff spaces out the status reads of a request that also listens to
// its run's events. The events carry the answer and the end of the run, so the
// reads are only a floor under a lost event; one every pollInterval from each
// of a few dozen held requests was a third of the database's work.
type pollBackoff struct {
	next time.Time
	gap  time.Duration
}

// due reports whether a tick at now should read, and doubles the gap to the
// next read when it does, up to maxPollBackoff.
func (backoff *pollBackoff) due(now time.Time) bool {
	if now.Before(backoff.next) {
		return false
	}
	backoff.gap = min(max(2*backoff.gap, pollInterval), maxPollBackoff)
	backoff.next = now.Add(backoff.gap)
	return true
}

// runEnded reports the event a run publishes once its outcome is stored.
func runEnded(event events.Event) bool {
	switch event.Type {
	case events.ExecutionCompleted, events.ExecutionFailed, events.ExecutionCancelled:
		return true
	default:
		return false
	}
}

// shutdownDetail is the 503 a held caller gets when the server stops before the
// workflow answers.
//
// It sends no Retry-After, deliberately. The delivery was accepted and its
// execution queued, and that run may still finish — in this process before it
// exits, or in another one — so a header inviting an automatic retry invites a
// second run of the same delivery and every side effect it has. A sender that
// sets a delivery identifier is protected by the duplicate check, but most do
// not, and the server cannot tell which a caller is. Telling it to check the
// outcome first is the honest instruction.
const shutdownDetail = "The server is shutting down and the workflow did not answer before it had to stop waiting. " +
	"The delivery was accepted and its execution may still finish: check its outcome before sending it again."

// shutdownCancelledDetail is the 503 a held caller gets when the shutdown
// interrupted the run before it answered. No Retry-After, for the same reason
// as shutdownDetail: the nodes before the interruption have already run.
const shutdownCancelledDetail = "The server is shutting down and stopped the workflow before it answered. " +
	"The delivery was accepted and part of the workflow may already have run: check its execution before sending it again."

// executionStatus reads just the status, through the cheap reader when the
// runner offers one.
func (handler *Handler) executionStatus(ctx context.Context, tenant repository.TenantScope, executionID string) (execution.Status, error) {
	if reader, ok := handler.runner.(stateReader); ok {
		status, _, err := reader.ExecutionState(ctx, tenant, executionID)
		return status, err
	}
	record, err := handler.runner.Get(ctx, tenant, executionID)
	if err != nil {
		return "", err
	}
	return record.Status, nil
}

func terminal(status execution.Status) bool {
	switch status {
	case execution.StatusSucceeded, execution.StatusFailed, execution.StatusCancelled:
		return true
	default:
		return false
	}
}

// respondImmediate acknowledges a delivery without waiting for the run.
//
// The body is n8n's own `{"message":"Workflow was started"}`, and the status and
// headers come from the trigger's options. KilasFlow answered with
// `{executionId, status}` and ignored the configured code, body and headers, so
// a workflow that acknowledged with 201 and a custom body — or with no body at
// all — did neither.
func (handler *Handler) respondImmediate(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, kind TriggerKind) {
	options, _ := binding.Parameters["options"].(map[string]any)
	replaceHeaders(w.Header(), triggerHeaders(binding))
	status := responseStatus(binding)

	if noBody, _ := options["noResponseBody"].(bool); noBody {
		w.WriteHeader(status)
		return
	}
	// A person filled in a form in a browser, so the acknowledgement is a page:
	// n8n renders a thank-you page for the same reason, and a caller staring at
	// `{"message":"Workflow was started"}` cannot tell whether it was received.
	if kind.Page != nil {
		title, message := "Form submitted", ""
		if kind.Page.Message != nil {
			title, message = kind.Page.Message(deliveryOf(r, binding, kind))
		}
		writeMessage(w, r, status, title, message, kind.Page.Form(deliveryOf(r, binding, kind)).Attribution)
		return
	}
	if body, ok := options["responseData"].(string); ok && strings.TrimSpace(body) != "" {
		// A custom acknowledgement is text, and n8n sends it as text/html —
		// which is what its own HTTP layer does with a string body. It is the
		// tenant's markup on the instance's origin, so it renders only inside
		// the sandbox the writer forces over any header set above.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
		return
	}
	writeJSON(w, status, map[string]any{"message": "Workflow was started"})
}

// deliveryOf rebuilds the slice of a delivery the page readers need.
//
// The submission's own fields are not carried here: an acknowledgement page
// renders the title and message the trigger configured, which are binding
// parameters and nothing else.
func deliveryOf(r *http.Request, binding repository.WebhookBinding, _ TriggerKind) Delivery {
	return Delivery{Request: r, Binding: binding}
}

// writeReply answers with what a trigger's own handshake produced.
func writeReply(w http.ResponseWriter, reply Reply) {
	contentType := reply.ContentType
	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	status := reply.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(reply.Body)
}

// writePage answers with a rendered page.
func writePage(w http.ResponseWriter, status int, page []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// KilasFlow's own page, so the stricter policy: no script at all. Set
	// after any header the trigger configured, which it replaces.
	w.Header().Set("Content-Security-Policy", pagePolicy)
	// A form page is per-workflow and per-binding, so a shared cache holding
	// one tenant's form for another tenant's browser is not acceptable.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(page)
}

// respondFromExecution answers from a finished execution.
//
// The durable copy of a Respond node's answer is consulted first, and before
// the status is even looked at: a node that answered the caller did answer,
// whatever the rest of the graph did afterwards, and the boundary in another
// process only ever reaches this function — it never sees the node's event,
// because the cross-process relay carries identifiers rather than data. Reading
// the answer back off the node's own run is what makes a split api+worker
// deployment reply with the node's body instead of an empty 200 (BUG-cq4yk3).
func (handler *Handler) respondFromExecution(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, record execution.Record) {
	if handler.answerFromNode(w, r, binding, record) {
		return
	}
	if responseMode(binding) == modeResponseNode {
		// The graph was configured to answer from a node and finished without
		// reaching one. n8n answers 200 with an empty body; answering 500 said
		// the workflow had broken when it had run cleanly.
		w.WriteHeader(http.StatusOK)
		return
	}
	handler.respondFromLastNode(w, binding, record)
}

// answerFromNode answers with what a Respond to Webhook node recorded on the
// run, or with the generic failure when the run did not succeed, and reports
// whether it answered. A run that succeeded without a Respond node is left to
// the caller.
func (handler *Handler) answerFromNode(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, record execution.Record) bool {
	if response, found := findResponse(record.NodeRuns); found {
		writeResponse(w, handler.bound(r, response, binding, record.ID))
		return true
	}
	if record.Status != execution.StatusSucceeded {
		writeWorkflowError(w)
		return true
	}
	return false
}

// writeWorkflowError is the one failure a caller of a run is told.
//
// A generic body on purpose. The caller is whoever found the URL, and the
// specific failure used to be returned here — node names and the upstream's
// own error text — which told an unauthenticated caller what the workflow is
// made of. n8n answers the same way.
func writeWorkflowError(w http.ResponseWriter) {
	writeJSON(w, http.StatusInternalServerError, map[string]any{"message": workflowErrorMessage})
}

const workflowErrorMessage = "Error in workflow"

// findResponse returns the answer a Respond to Webhook node left on its run.
//
// It walks the node runs in execution order and takes the first answer, the
// same choice the live event path makes: with a Respond node on each arm of an
// IF a graph can legitimately produce two, and a defined answer beats a
// different one on each request. A node that answered nobody has no response
// at all, so it is passed over without a special case.
func findResponse(runs []execution.NodeRun) (nodeResponse, bool) {
	ordered := append([]execution.NodeRun(nil), runs...)
	sort.SliceStable(ordered, func(left, right int) bool {
		return ordered[left].Sequence < ordered[right].Sequence
	})
	for _, run := range ordered {
		if len(run.Response) == 0 {
			continue
		}
		if response, ok := parseResponse(run.Response); ok {
			return response, true
		}
	}
	return nodeResponse{}, false
}

// respondFromLastNode answers with the items of the last node that ran.
//
// n8n's lastNode returns the last node's data as the body. This used to write
// KilasFlow's own envelope instead — {executionId, status, data} keyed by node
// ID — so a workflow imported with responseMode "lastNode", which is a common
// shape, activated, ran, returned 200, and handed the caller the wrong body
// with nothing reporting it.
//
// "Last" is the highest sequence among the node runs that produced items, which
// is exactly what the engine recorded in execution order. A skipped node and a
// node that produced nothing are both passed over, so the answer is the last
// node the caller would call the last node. So is a sub-node, which configures
// another node (see configuresANode). The trigger is the answer only where
// nothing else ran: its data is the caller's own request.
//
// The trigger's response headers go with the answer. A Content-Type among them
// names what the JSON is (application/hal+json, say).
func (handler *Handler) respondFromLastNode(w http.ResponseWriter, binding repository.WebhookBinding, record execution.Record) {
	items := lastNodeItems(binding.NodeID, record)
	status := responseStatus(binding)
	switch shape, _ := binding.Parameters["responseData"].(string); shape {
	case "noData":
		// An empty 200, which is what n8n sends for "No Data" — not a 204: the
		// option is about the body, not about the status.
		replaceHeaders(w.Header(), triggerHeaders(binding))
		w.WriteHeader(status)
		return
	case "allEntries":
		// Always an array, including for one item, which is what n8n's own
		// description of this option promises.
		payload := make([]map[string]any, 0, len(items))
		for _, item := range items {
			payload = append(payload, itemJSON(item))
		}
		writeItems(w, binding, status, payload)
		return
	default:
		if len(items) == 0 {
			// n8n's own answer when the last node produced nothing: an error
			// naming the situation, never the trigger's own request data, which
			// is what used to be echoed back to the caller — headers added by a
			// proxy included.
			writeJSON(w, http.StatusInternalServerError, map[string]any{"message": "No item to return was found"})
			return
		}
		writeItems(w, binding, status, itemJSON(items[0]))
	}
}

func writeItems(w http.ResponseWriter, binding repository.WebhookBinding, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	replaceHeaders(w.Header(), triggerHeaders(binding))
	w.WriteHeader(status)
	_ = json.NewEncoder(timely{w}).Encode(body)
}

// lastNodeItems returns the items of the last node run that produced any.
func lastNodeItems(triggerNodeID string, record execution.Record) []workflow.Item {
	ordered := append([]execution.NodeRun(nil), record.NodeRuns...)
	sort.SliceStable(ordered, func(left, right int) bool {
		return ordered[left].Sequence > ordered[right].Sequence
	})
	ran := false
	for _, run := range ordered {
		if run.Status != execution.StatusSucceeded && run.Status != execution.StatusFailed {
			continue
		}
		items, _ := nodeRunItems(record, run)
		if run.Status == execution.StatusFailed {
			// The run went on because this node is set to continue. What it made of the
			// other items is its answer; with none, the step before it is the last.
			if items = withoutCauses(items); len(items) == 0 {
				continue
			}
		}
		if ran && run.NodeID == triggerNodeID {
			return nil
		}
		ran = true
		if len(items) > 0 && !configuresANode(items) {
			return items
		}
	}
	return nil
}

// withoutCauses are the items of a node that failed on some of them, or none when it failed
// on all. Of a failed one the caller is told that it did and no more, for the reason that
// writeWorkflowError gives.
func withoutCauses(items []workflow.Item) []workflow.Item {
	told, failed := make([]workflow.Item, len(items)), 0
	for index, item := range items {
		told[index] = item
		var generic any
		switch cause := item.JSON[engine.ErrorItemKey].(type) {
		case string:
			generic = workflowErrorMessage
		case map[string]any:
			if cause["node"] == nil || cause["message"] == nil {
				continue
			}
			generic = map[string]any{"message": workflowErrorMessage}
		default:
			continue
		}
		failed++
		told[index].JSON = maps.Clone(item.JSON)
		told[index].JSON[engine.ErrorItemKey] = generic
	}
	if failed == len(items) {
		return nil
	}
	return told
}

// configuresANode reports items that are the settings a sub-node (a chat model,
// embeddings, a memory, a tool) hands the node it is attached to: one $ai
// descriptor each and nothing else. A sub-node runs whether or not the node it
// serves does or succeeds, so it can be the last one that ran, and its settings,
// a provider's address and a credential's id among them, are no answer to a
// caller.
func configuresANode(items []workflow.Item) bool {
	for _, item := range items {
		if _, found := item.JSON["$ai"].(map[string]any); !found || len(item.JSON) != 1 {
			return false
		}
	}
	return len(items) > 0
}

// nodeRunItems returns the items one node run put out, over all its ports, and
// whether the record holds them.
//
// The run of a data table node keeps counts and row ids in place of the rows
// (datastore.ProjectTrace). The rows are still in the execution's own output
// when the node ended the workflow, which is where an answer needs them.
func nodeRunItems(record execution.Record, run execution.NodeRun) (items []workflow.Item, stored bool) {
	if len(run.Output) == 0 {
		return nil, true
	}
	var ports [][]workflow.Item
	if datastore.IsTraceSummary(run.Output) {
		var outputs map[string]json.RawMessage
		if err := json.Unmarshal(record.Output, &outputs); err != nil {
			return nil, false
		}
		if err := json.Unmarshal(outputs[run.NodeID], &ports); err != nil {
			return nil, false
		}
	} else if err := json.Unmarshal(run.Output, &ports); err != nil {
		return nil, false
	}
	for _, port := range ports {
		items = append(items, port...)
	}
	return items, true
}

func itemJSON(item workflow.Item) map[string]any {
	if item.JSON == nil {
		return map[string]any{}
	}
	return item.JSON
}

// nodeResponse is one answer produced by a Respond to Webhook node.
type nodeResponse struct {
	statusCode int
	headers    http.Header
	body       string
	// file is the stored file the answer sends in place of body, and open
	// reads its contents; withFile binds it to the run that wrote them.
	file *workflow.BinaryRef
	open func(id string) (io.ReadCloser, workflow.BinaryRef, error)
	// logger and executionID let a file answer report, server-side only,
	// what the caller is not told: a missing store, a failed read, or a
	// stream cut off after the headers went out.
	logger      *slog.Logger
	executionID string
	// channel is what the caller listens to when the answer is an event
	// stream, whose first event is body unless that is empty. listen has the
	// stream opened; bound ties it to the caller's request.
	channel string
	listen  func(w http.ResponseWriter, response nodeResponse)
}

// bound ties a response to the request it answers and to the run that made it.
// The headers set on the trigger go with it, except those the node names itself.
func (handler *Handler) bound(r *http.Request, response nodeResponse, binding repository.WebhookBinding, executionID string) nodeResponse {
	tenantID := binding.TenantID
	headers := triggerHeaders(binding)
	replaceHeaders(headers, response.headers)
	response.headers = headers
	if response.channel != "" {
		response.listen = func(w http.ResponseWriter, response nodeResponse) {
			handler.openEventStream(w, r, tenantID, executionID, response)
		}
	}
	return handler.withFile(response, tenantID, executionID)
}

// triggerHeaders are the response headers in a trigger's options.
func triggerHeaders(binding repository.WebhookBinding) http.Header {
	options, _ := binding.Parameters["options"].(map[string]any)
	headers := responseHeaderEntries(options["responseHeaders"])
	// They are for every answer, and how one is framed differs from the next: a
	// length that is wrong cuts it off.
	for _, name := range []string{"Content-Length", "Transfer-Encoding", "Trailer", "Connection"} {
		headers.Del(name)
	}
	return headers
}

// withFile binds a file response to the execution whose store holds it.
//
// The scope is the boundary's own tenant and execution, never one the
// response names, so a response can only ever read a file of the run it
// answers for.
func (handler *Handler) withFile(response nodeResponse, tenantID, executionID string) nodeResponse {
	if response.file == nil {
		return response
	}
	response.logger, response.executionID = handler.logger, executionID
	if handler.binaries == nil {
		return response
	}
	store, scope := handler.binaries, binary.Scope{TenantID: tenantID, ExecutionID: executionID}
	response.open = func(id string) (io.ReadCloser, workflow.BinaryRef, error) {
		return store.Get(scope, id)
	}
	return response
}

// responseFromEvent reads a published response, if this event is one.
func responseFromEvent(event events.Event) (nodeResponse, bool) {
	if string(event.Type) != engine.ResponseEventName {
		return nodeResponse{}, false
	}
	return parseResponse(event.Data)
}

// parseResponse decodes the response a Respond node published.
func parseResponse(payload json.RawMessage) (nodeResponse, bool) {
	value, err := plainjson.Unmarshal(payload)
	decoded, ok := value.(map[string]any)
	if err != nil || !ok && value != nil {
		return nodeResponse{}, false
	}
	response := nodeResponse{statusCode: http.StatusOK, headers: responseHeaderEntries(decoded["headers"])}
	if code, ok := decoded["statusCode"].(float64); ok && code >= 100 && code <= 599 {
		response.statusCode = int(code)
	}
	// A header sent several times stands here in full, and once under headers
	// for a server from before there was such a list.
	replaceHeaders(response.headers, headerMap(decoded[RepeatedHeadersKey]))
	response.body, _ = decoded["body"].(string)
	response.channel, _ = decoded["channel"].(string)
	if file, ok := decoded["binary"].(map[string]any); ok {
		if id, _ := file["id"].(string); id != "" {
			reference := workflow.BinaryRef{ID: id}
			reference.FileName, _ = file["fileName"].(string)
			reference.MediaType, _ = file["mediaType"].(string)
			response.file = &reference
		}
	}
	return response, true
}

func writeResponse(w http.ResponseWriter, response nodeResponse) {
	if response.channel != "" {
		if response.listen == nil {
			problem(w, http.StatusInternalServerError, streamMisplacedDetail)
			return
		}
		response.listen(w, response)
		return
	}
	if response.file != nil {
		writeFileResponse(w, response)
		return
	}
	replaceHeaders(w.Header(), response.headers)
	if w.Header().Get("Content-Type") == "" {
		if json.Valid([]byte(response.body)) {
			w.Header().Set("Content-Type", "application/json")
		} else {
			// n8n answers a text response as text/html, which is what its own
			// HTTP layer does with a string — and what makes an HTML result
			// page render rather than appear as source. It renders sandboxed:
			// the writer replaces any Content-Security-Policy copied above.
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
	}
	w.WriteHeader(response.statusCode)
	_, _ = timely{w}.WriteString(response.body)
}

// answerNow answers with what a Respond node published while its run goes on.
func (handler *Handler) answerNow(w http.ResponseWriter, response nodeResponse) {
	answerHeld(w, handler.holdAnswer(len(response.body)), func(w http.ResponseWriter) { writeResponse(w, response) })
}

// writeFileResponse streams a Respond node's file from the binary store.
//
// The file is opened before any of the node's headers are copied, so a file
// that cannot be read answers with a problem document rather than with the
// node's Content-Type over an error body. The node checked the file was there
// when it ran; what is left to fail here is a process without the store, or a
// store that lost the file since. The Content-Length is the store's, whatever
// the author set, because the body is exactly the stored bytes.
//
// The caller is an outsider, so nothing it is told names a setting, a path or
// a store error: those go to the server log with the execution id, and never
// the file's contents.
func writeFileResponse(w http.ResponseWriter, response nodeResponse) {
	logger := response.logger
	if logger == nil {
		logger = slog.Default()
	}
	var (
		contents io.ReadCloser
		stored   workflow.BinaryRef
		err      = binary.ErrNotConfigured
	)
	if response.open != nil {
		contents, stored, err = response.open(response.file.ID)
	}
	if errors.Is(err, binary.ErrNotConfigured) {
		// This process has no binary storage: in a split deployment the API
		// process needs the same shared root as the workers, and the operator
		// is the one who can fix that.
		logger.Error("a webhook answer with a file could not be sent: this process has no binary storage",
			"execution", response.executionID, "error", err)
		problem(w, http.StatusServiceUnavailable, fileUnavailableDetail)
		return
	}
	if err != nil {
		// Generic on purpose, like every other failure this caller sees.
		logger.Error("a webhook answer with a file could not be read from binary storage",
			"execution", response.executionID, "error", err)
		problem(w, http.StatusInternalServerError, "The file the workflow answered with could not be read.")
		return
	}
	defer contents.Close()
	replaceHeaders(w.Header(), response.headers)
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Content-Length", strconv.FormatInt(stored.Size, 10))
	if kept, ok := w.(*keptAnswer); ok && stored.Size > maxKeptAnswer {
		// It goes from the disk to the caller, and needs nothing of the run.
		kept.letGo()
	}
	w.WriteHeader(response.statusCode)
	if written, err := io.Copy(w, contents); err != nil {
		// The status and headers are gone, so the caller sees a short body;
		// the log is the only place the cut is recorded.
		logger.Warn("a webhook answer with a file was cut off while streaming",
			"execution", response.executionID, "written_bytes", written, "size_bytes", stored.Size, "error", err)
	}
}

// fileUnavailableDetail answers a caller whose file response this process
// cannot read. It names no setting: the log does that for the operator.
const fileUnavailableDetail = "The workflow answered with a file, but this server cannot send it right now."

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(timely{w}).Encode(body)
}

func problem(w http.ResponseWriter, status int, detail string) {
	problemWith(w, status, detail, nil)
}

// problemWith is problem with members of its own, such as a code for a program to
// tell it by.
func problemWith(w http.ResponseWriter, status int, detail string, members map[string]any) {
	if answer, held := w.(*keptAnswer); held {
		// The boundary's word and not the workflow's.
		answer.refusal = true
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	document := map[string]any{
		"title":  http.StatusText(status),
		"status": status,
		"detail": detail,
	}
	maps.Copy(document, members)
	_ = json.NewEncoder(w).Encode(document)
}

// Extract returns the routable webhook triggers in a document.
//
// It lives here rather than in the repository so node-type knowledge stays out
// of persistence, and is injected into the workflow store at composition.
// Extract reads a document's webhook triggers from the node catalogue.
//
// No node type name appears here or at composition. Any registered definition
// that declares a webhook produces a binding, which is what lets a generated
// pack ship a trigger that actually receives requests — before this, exactly
// one type could bind an inbound path and it was named in main().
func Extract(catalog Catalog, normalizePath func(string) string) repository.WebhookExtractor {
	return func(document workflow.Document) []repository.WebhookTrigger {
		triggers := make([]repository.WebhookTrigger, 0, 1)
		formPages := hasFormPages(catalog, document)
		for _, node := range document.Nodes {
			if node.Disabled {
				// A trigger its author switched off must not open an endpoint:
				// the runner refuses to start a disabled trigger, so binding it
				// would publish a URL that answers and then never runs anything.
				continue
			}
			definition, found := catalog.Resolve(node.Type, node.TypeVersion)
			if !found || definition.Webhook == nil {
				continue
			}
			declaration := definition.Webhook
			if declaration.BindWhen != nil && !declaration.BindWhen(node.Parameters) {
				// The node's own configuration keeps it off the internet: a
				// private Chat Trigger is tested from the canvas and has no
				// public address, so it publishes none.
				continue
			}

			// An API endpoint is served on its pattern under the tenant's
			// handle, so its label is the canonical pattern rather than a
			// normalised webhook path. A pattern that does not parse binds
			// nothing; the node's validator refuses it before activation, so
			// this only guards a document that skipped validation.
			var endpoint *repository.EndpointRoute
			if declaration.Endpoint != nil && declaration.Endpoint.Pattern != nil {
				pattern, err := declaration.Endpoint.Pattern(node.Parameters)
				if err != nil {
					continue
				}
				endpoint = &repository.EndpointRoute{Version: pattern.Version, Pattern: pattern.Display, Key: pattern.Key}
			}

			// The parameter *key* is named by the definition, so a trigger
			// whose path lives under `chatPath` binds just as one using `path`
			// does.
			path := declaration.StaticPath
			if declaration.PathParameter != "" {
				if configured, ok := node.Parameters[declaration.PathParameter].(string); ok {
					path = configured
				}
			}
			if endpoint != nil {
				path = endpoint.Pattern
			} else {
				path = normalizePath(path)
			}
			if path == "" {
				continue
			}

			methods := declaredMethods(node.Parameters, declaration)
			if len(methods) == 0 {
				methods = []string{http.MethodGet}
			}

			parameters := make(map[string]any, len(node.Parameters)+2)
			for key, value := range node.Parameters {
				parameters[key] = value
			}
			if formPages {
				// Carried under a reserved key, like the credentials below, so
				// the boundary knows the submission leads on to further pages
				// without re-reading the document on every request.
				parameters[formPagesParameter] = true
			}
			if endpoint != nil && workflow.EndpointStreams(node.Parameters) {
				// Resolved here, where the document is, and carried under a
				// reserved key like the two above: the stream filters on the
				// node ID each event carries, never on a name it would have to
				// look up per token.
				if names := workflow.EndpointStreamNodes(node.Parameters); len(names) > 0 {
					parameters[streamNodesParameter] = streamNodeIDs(document, names)
				}
			}
			if endpoint != nil && answersWithEventStream(catalog, document) {
				// For the endpoint's published description alone: the answer
				// itself says what it is.
				parameters[EventStreamParameter] = true
			}
			if declaration.StreamNodes != nil {
				// The trigger decides from the document which nodes may
				// stream to its caller (a chat: its agents), carried under
				// the same reserved key, so the filter followRun applies is
				// the one an endpoint's list gets. An empty list is kept as
				// one: it means none, not all.
				ids := append([]string{}, declaration.StreamNodes(document)...)
				parameters[streamNodesParameter] = ids
			}
			if memory, attached := attachedMemory(document, node.ID); attached {
				// The memory wired into the trigger, carried under a reserved
				// key like the two above: a chat that shows its earlier
				// messages reads them from that memory with no run, and the
				// boundary has no document to find it in.
				parameters[chatMemoryParameter] = memory
			}
			if len(node.Credentials) > 0 {
				// Carried under a reserved key so the HTTP boundary can
				// authenticate without re-reading the workflow document.
				references := make(map[string]any, len(node.Credentials))
				for typeID, id := range node.Credentials {
					references[typeID] = id
				}
				parameters["$credentials"] = references
			}
			// One binding per method: n8n v2.1 lets a single webhook node answer
			// several, and a node that named two used to bind only one of them —
			// every caller of the other got a 404.
			for _, method := range methods {
				triggers = append(triggers, repository.WebhookTrigger{
					NodeID: node.ID, NodeType: node.Type,
					Method: strings.ToUpper(method), Path: path, Parameters: parameters,
					Endpoint: endpoint,
				})
			}
		}
		return triggers
	}
}

// formPagesParameter is the reserved binding key that marks a workflow whose
// form goes on to further hosted pages.
const formPagesParameter = "$formPages"

// hasFormPages reports whether a document holds a node that serves a page of
// a hosted multi-page form. Read from the definitions, so no node type name
// appears here either.
func hasFormPages(catalog Catalog, document workflow.Document) bool {
	for _, node := range document.Nodes {
		if servesFormPage(catalog, node) {
			return true
		}
	}
	return false
}

// servesFormPage reports whether a node serves a page of a hosted multi-page
// form, or its ending.
func servesFormPage(catalog Catalog, node workflow.Node) bool {
	if node.Disabled {
		return false
	}
	definition, found := catalog.Resolve(node.Type, node.TypeVersion)
	return found && (definition.FormPage || (definition.FormPageWhen != nil && definition.FormPageWhen(node.Parameters)))
}

// continuesIntoFormPages reports whether a binding's workflow goes on to
// further form pages after its trigger's own.
func continuesIntoFormPages(binding repository.WebhookBinding) bool {
	marked, _ := binding.Parameters[formPagesParameter].(bool)
	return marked
}

// declaredMethods reads the HTTP methods a webhook node answers on.
//
// A missing method is GET, which is n8n's own default and therefore what its
// export omits — KilasFlow bound every such node as POST, so an imported GET
// webhook answered 404 to its own callers. `httpMethods` and an array-valued
// `httpMethod` are both read, because n8n v2.1 stores several methods in the
// same parameter the single-method form uses a string for.
//
// `multipleMethods` decides which of the two parameters is the live one, which
// is the order the node's own definition reads them in. Reading `httpMethod`
// first bound a node storing `httpMethod:"POST"` beside
// `multipleMethods:true, httpMethods:["GET","POST"]` to POST alone — the
// leftover single-method value, not the selection — so the GET half of a
// two-method endpoint answered 404 to every caller.
func declaredMethods(parameters map[string]any, declaration *node.WebhookDeclaration) []string {
	collect := func(value any) []string {
		switch typed := value.(type) {
		case string:
			if trimmed := strings.TrimSpace(typed); trimmed != "" {
				return []string{trimmed}
			}
		case []string:
			return typed
		case []any:
			methods := make([]string, 0, len(typed))
			for _, entry := range typed {
				if text, ok := entry.(string); ok && strings.TrimSpace(text) != "" {
					methods = append(methods, text)
				}
			}
			return methods
		}
		return nil
	}
	// An API endpoint answers exactly the one method its node names. Honouring
	// n8n's multipleMethods here would let a stray httpMethods list bind
	// OPTIONS or HEAD, which the endpoint router answers itself.
	if multiple, _ := parameters["multipleMethods"].(bool); multiple && declaration.Endpoint == nil {
		if methods := collect(parameters["httpMethods"]); len(methods) > 0 {
			return methods
		}
	}
	if declaration.MethodParameter != "" {
		if methods := collect(parameters[declaration.MethodParameter]); len(methods) > 0 {
			return methods
		}
	}
	if methods := collect(parameters["httpMethods"]); len(methods) > 0 {
		return methods
	}
	if declaration.Method != "" {
		if declaration.HandshakeMethod != "" && !strings.EqualFold(declaration.HandshakeMethod, declaration.Method) {
			return []string{declaration.Method, declaration.HandshakeMethod}
		}
		return []string{declaration.Method}
	}
	return nil
}

// Catalog is the slice of the node registry extraction needs. Declaring it here
// rather than taking *node.Registry keeps this package testable without one and
// says exactly what it reads.
type Catalog interface {
	// Resolve rather than Get, so a document carrying n8n's own typeVersion
	// finds the definition the compiler will run it against rather than
	// failing to bind because no exact match is registered.
	Resolve(nodeType string, version workflow.TypeVersion) (node.Definition, bool)
}

// deliveryIdentifier reads the sender's own identifier for this delivery.
//
// The header is named by the trigger, because every sender uses a different
// one — WAHA sends X-Webhook-Request-Id, Telegram and others their own. When
// the trigger names none, or the sender omits it, the request is never deduped:
// the only content-based alternative would be hashing the body, and two
// genuinely identical messages sent twice by a user are not a duplicate
// delivery.
func deliveryIdentifier(r *http.Request, binding repository.WebhookBinding) string {
	header, _ := binding.Parameters["deliveryIdHeader"].(string)
	header = strings.TrimSpace(header)
	if header == "" {
		return ""
	}
	return strings.TrimSpace(r.Header.Get(header))
}

// answerDuplicate replies to a repeated delivery without running the workflow
// again.
//
// When the original execution is known and finished, its outcome is mirrored,
// so a retrying sender sees the same answer it would have seen had its first
// attempt not timed out. When it is still running — or the winner had not yet
// recorded it — the honest answer is that the delivery was accepted, because it
// was.
func (handler *Handler) answerDuplicate(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, executionID string) {
	if executionID != "" && handler.runner != nil {
		if status, err := handler.executionStatus(r.Context(), repository.TenantScope{ID: binding.TenantID}, executionID); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"executionId": executionID,
				"status":      string(status),
				"duplicate":   true,
			})
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"executionId": executionID,
		"duplicate":   true,
	})
}

// QueueRunner exposes the queueing half of the handler.
//
// Telegram's polling mode has no HTTP request to arrive on and still has to
// queue an execution against a binding, so it needs the same seam the inbound
// boundary uses rather than a second path into the runtime.
func (handler *Handler) QueueRunner() Runner { return handler.runner }

// queueAdmitter bounds how many runs one tenant's deliveries may queue
// (execution.max_queued_per_tenant). The engine service implements it; a
// runner that does not is never refused.
type queueAdmitter interface {
	AdmitWebhook(ctx context.Context, tenantID string) error
}

// admitQueue answers 429 with Retry-After and reports false when the binding's
// tenant already has as many runs queued as the deployment allows. It runs
// before a delivery id is claimed, so a refused delivery leaves nothing to
// release and its retry is a first attempt. A count that fails admits the
// delivery: queueing it is what would surface a database fault, as before.
func (handler *Handler) admitQueue(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) bool {
	admitter, ok := handler.runner.(queueAdmitter)
	if !ok {
		return true
	}
	err := admitter.AdmitWebhook(r.Context(), binding.TenantID)
	if err == nil {
		return true
	}
	if !errors.Is(err, execution.ErrTenantQueueFull) {
		handler.logger.Warn("a tenant's queue could not be counted; the delivery is admitted",
			"route", binding.Route, "error", err)
		return true
	}
	// The bound doing its job under a flood: counted in the refused metric,
	// not logged once per delivery. The backlog drains at the workers' pace,
	// so a sender that waits this long usually finds room.
	handler.count(binding.TenantID, metrics.WebhookRefused)
	w.Header().Set("Retry-After", "30")
	problem(w, http.StatusTooManyRequests, "Too many runs are waiting for this workspace. Try again later.")
	return false
}

// monthAdmitter bounds how many runs one tenant has a month. The engine service
// implements it; a runner that does not is never refused.
type monthAdmitter interface {
	AdmitMonth(ctx context.Context, tenantID string) error
}

// MonthlyLimitCode is the code of a request refused because the workspace has
// used its runs for the month.
const MonthlyLimitCode = "monthly_execution_limit_reached"

// admitMonth answers 429 and reports false when the binding's tenant has used its
// runs for the month. It comes before every new run, and before anything is
// claimed for it. A reply to a run that waits is not asked: runs under way finish.
// Nor is a delivery that arrived before, which starts none: its sender gets the
// answer that a repeat gets.
//
// There is no Retry-After. The month can have weeks to go, and a sender that
// obeys the header would keep one request that long; without it, senders try
// again on their own terms, as they do when the limit was raised.
func (handler *Handler) admitMonth(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) bool {
	refused := handler.monthUsed(r, binding)
	if refused == nil || handler.arrivedBefore(r, binding) {
		return true
	}
	handler.refuseMonth(w, r, binding, refused)
	return false
}

func (handler *Handler) refuseMonth(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, refused *execution.MonthlyLimitError) {
	handler.count(binding.TenantID, metrics.WebhookRefused)
	if handler.triggers.Lookup(binding.NodeType).Page != nil && wantsPage(r) {
		// Whoever fills in a form has nothing to do with the plan of its owner.
		writeMessage(w, r, http.StatusTooManyRequests, "Form unavailable",
			"This form is not taking answers at the moment. Yours were not sent. Please try again later.", false)
		return
	}
	problemWith(w, http.StatusTooManyRequests, "This workspace has used its runs for this month.",
		map[string]any{"code": MonthlyLimitCode, "resetsAt": refused.ResetsAt})
}

// monthUsed is the limit that the binding's tenant has reached, or nil.
func (handler *Handler) monthUsed(r *http.Request, binding repository.WebhookBinding) *execution.MonthlyLimitError {
	admitter, ok := handler.runner.(monthAdmitter)
	if !ok {
		return nil
	}
	refused, _ := errors.AsType[*execution.MonthlyLimitError](admitter.AdmitMonth(r.Context(), binding.TenantID))
	return refused
}

// formClosed answers whoever opens a form of a workspace that has used its runs for
// the month, before they fill it in for nothing.
func (handler *Handler) formClosed(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) bool {
	if handler.monthUsed(r, binding) == nil {
		return false
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	writeMessage(w, r, http.StatusTooManyRequests, "Form unavailable",
		"This form is not taking answers at the moment. Please try again later.", false)
	return true
}

// claimReader is a store that tells whether a delivery has been claimed.
type claimReader interface {
	DeliveryClaimed(ctx context.Context, tenantID, route, deliveryID string) (bool, error)
}

var _ claimReader = (*repository.GORMWorkflowStore)(nil)

// arrivedBefore reports a delivery that was taken already.
func (handler *Handler) arrivedBefore(r *http.Request, binding repository.WebhookBinding) bool {
	return handler.claimed(r, binding, handler.nameDelivery(r, binding).id)
}

func (handler *Handler) claimed(r *http.Request, binding repository.WebhookBinding, deliveryID string) bool {
	reader, ok := handler.bindings.(claimReader)
	if !ok || deliveryID == "" {
		return false
	}
	claimed, err := reader.DeliveryClaimed(r.Context(), binding.TenantID, binding.Route, deliveryID)
	if err != nil {
		handler.logger.Warn("a delivery's claim could not be read", "route", binding.Route, "error", err)
	}
	return claimed
}

// admitNewRun is what a request asks that may start a run and nothing else. Who
// asks it does not go by a delivery's header, so one that arrived before is no
// repeat for it.
func (handler *Handler) admitNewRun(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) bool {
	return handler.admitMonth(w, r, withoutDeliveryHeader(binding)) && handler.admitQueue(w, r, binding)
}

// RequestHeaders is a request's headers as an item carries them: one value
// per name, the name lower-cased, plus `host`. Header names are lower-cased
// because that is what n8n's item carries and what an imported workflow's own
// `$json.headers['x-api-key']` check is written against — Go's canonical case
// made every such check miss.
//
// KilasFlow's own cookies are left out. A browser that is signed in to the
// dashboard sends its session to every address of the server, webhooks
// included, and whoever wrote the workflow could use it as their own.
func RequestHeaders(r *http.Request) map[string]any {
	headers := make(map[string]any, len(r.Header)+1)
	for key, values := range r.Header {
		if len(values) > 0 {
			headers[strings.ToLower(key)] = values[0]
		}
	}
	if sent, ok := headers["cookie"].(string); ok {
		cookies := slices.DeleteFunc(strings.Split(sent, ";"), auth.OwnsCookie)
		if kept := strings.TrimSpace(strings.Join(cookies, ";")); kept != "" {
			headers["cookie"] = kept
		} else {
			delete(headers, "cookie")
		}
	}
	if r.Host != "" {
		headers["host"] = r.Host
	}
	return headers
}

// RequestQuery is a request's query as an item carries it.
func RequestQuery(r *http.Request) map[string]any {
	// A repeated query key is a list, which is what n8n's parser
	// produces and what `$json.query.tag` expects.
	return formFields(safehttp.Query(r.URL.RawQuery))
}

// DecodeBody decodes a request body the way a Webhook trigger does: JSON to
// its value, a form to its fields, XML to an object, text to a string and
// anything else to its bytes. An empty body is nil.
func DecodeBody(raw []byte, contentType string) any {
	return decodeBody(raw, contentType)
}
