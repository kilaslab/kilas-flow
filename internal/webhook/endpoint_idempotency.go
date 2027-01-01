package webhook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/chatfiles"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/idempotency"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/paced"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/runmemory"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// A caller that got no answer from an API endpoint cannot know whether its
// request ran. With an Idempotency-Key it can send the request again: the
// workflow runs once, and every repeat gets what the first one was answered.
//
// The key is claimed for a run that does not exist yet, as a delivery is (see
// PendingDelivery), and the transaction that stores the run settles the claim.
// So one of any number of equal requests runs, on whichever server process, and
// a process that dies in between leaves a claim that expires within seconds and
// a request that never ran. That needs a run the queue stores before it starts,
// which is why such a request takes neither the fast nor the inline path.
//
// The answer is kept before the caller gets it, as it was written: the run's
// own record may not be kept at all. Where there is none, because the process
// died first, the caller left first or the answer is too large, it is read from
// the run, for as long as that is there.

const (
	idempotencyKeyHeader      = "Idempotency-Key"
	idempotentReplayedHeader  = "Idempotent-Replayed"
	defaultIdempotencyWindow  = 24 * time.Hour
	idempotencyKeyReusedCode  = "idempotency_key_reused"
	idempotencyInFlightCode   = "idempotency_key_in_flight"
	idempotencyRequiredCode   = "idempotency_key_required"
	idempotencyInvalidCode    = "idempotency_key_invalid"
	idempotencyAnswerGoneCode = "idempotency_answer_gone"
	idempotencyCookiesCode    = "idempotency_key_other_cookies"
	idempotencyStreamOverCode = "idempotency_stream_over"

	// maxKeptAnswer is the largest answer that is kept, its headers included.
	// It is what the management API keeps of one (idempotency.MaxOutcomeBytes).
	maxKeptAnswer = idempotency.MaxOutcomeBytes

	// idempotencyLease is how long a key is held for a run that is about to be
	// queued, which acceptTimeout bounds.
	idempotencyLease = 2 * acceptTimeout

	// idempotencyRetryAfter is when a caller may ask again for the answer of a
	// run that goes on. How long that takes nobody knows.
	idempotencyRetryAfter = 2 * time.Second
)

// EndpointAnswers keeps what API endpoints answered, by the key of the
// request. repository.GORMEndpointAnswerStore is the implementation.
type EndpointAnswers interface {
	Find(ctx context.Context, tenantID, key string) (repository.EndpointAnswer, error)
	Claim(ctx context.Context, tenantID, key, requestHash, cookiesHash, executionID string, lease time.Duration) (bool, error)
	Release(ctx context.Context, tenantID, key, executionID string) error
	Keep(ctx context.Context, tenantID, key, executionID string, status int, headers http.Header, body []byte, window time.Duration) (bool, error)
}

// WithEndpointAnswers has API endpoints honour an Idempotency-Key, and keep an
// answer for window (zero: a day). Without it a request that carries a key is
// refused: its sender takes a retry to be safe, and it would not be.
func (handler *Handler) WithEndpointAnswers(answers EndpointAnswers, window time.Duration) *Handler {
	if window <= 0 {
		window = defaultIdempotencyWindow
	}
	handler.endpointAnswers, handler.endpointAnswerWindow = answers, window
	return handler
}

// idempotentRequest is a request that may be sent again.
type idempotentRequest struct {
	// key is a digest over the endpoint, the caller and the key it sent, and
	// request one over what it asked for.
	key, request string
	// cookies is a digest over the cookies it came with, where the endpoint
	// does not know its callers. See idempotencyCaller.
	cookies string
}

// idempotentRequest reads the key of a request to an API endpoint. It answers
// nil where there is none to honour, and reports false when it refused the
// request. It reads the delivery as it came, before a schema converts any
// value, so that a schema changed since does not make a retry another request.
func (handler *Handler) idempotentRequest(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, delivery Delivery) (*idempotentRequest, bool) {
	if binding.Endpoint == nil {
		return nil, true
	}
	choice := workflow.EndpointIdempotency(binding.Method, binding.Parameters)
	if choice == workflow.EndpointIdempotencyIgnore {
		return nil, true
	}
	key := r.Header.Get(idempotencyKeyHeader)
	if key == "" {
		if choice != workflow.EndpointIdempotencyRequire {
			return nil, true
		}
		handler.count(binding.TenantID, metrics.WebhookRefused)
		codedProblem(w, http.StatusBadRequest, idempotencyRequiredCode,
			"This endpoint requires an Idempotency-Key header: a value of your own that names this request, sent again unchanged with every retry.")
		return nil, false
	}
	if idempotency.ValidKey(key) != nil {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		codedProblem(w, http.StatusUnprocessableEntity, idempotencyInvalidCode, "Idempotency-Key must be 1-255 printable ASCII characters.")
		return nil, false
	}
	route := binding.Endpoint.Key
	if binding.Staging {
		// The same key on staging is another request. Production's digest stays
		// what it was, or a retry across an upgrade would run twice.
		route = "staging\n" + route
	}
	named := digest(binding.TenantID, binding.Method, route, idempotencyCaller(r, binding), key)
	request := &idempotentRequest{key: named, request: digest(named, requestText(r, delivery))}
	if cookies := r.Header.Values("Cookie"); len(cookies) > 0 && unauthenticated(binding) {
		request.cookies = digest(named, strings.Join(cookies, "; "))
	}
	return request, true
}

// digest hashes fields so that none can pass for part of the one beside it.
func digest(fields ...string) string {
	sum := sha256.New()
	for _, field := range fields {
		_, _ = fmt.Fprintf(sum, "%d:%s", len(field), field)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// unauthenticated reports whether an endpoint lets everybody in, and leaves it
// to its workflow to look closer.
func unauthenticated(binding repository.WebhookBinding) bool {
	authentication, _ := binding.Parameters["authentication"].(string)
	return authentication == "" || authentication == "none"
}

// idempotencyCaller names who sent a request that passed the endpoint's check.
// Two callers who pick the same key must not get each other's answers.
//
// An endpoint key and a token's subject are one caller. A basic, header or
// HMAC credential is one too, whoever shares it.
//
// An open endpoint does not know its callers, and its workflow may: by a token
// or a cookie it checks itself. Another token is therefore another caller. A
// browser's cookies change between a request and its retry, so another cookie
// is not, or the retry would run: it is refused instead (see answerRepeat).
func idempotencyCaller(r *http.Request, binding repository.WebhookBinding) string {
	authentication, _ := binding.Parameters["authentication"].(string)
	switch authentication {
	case "", "none":
		return "open\n" + strings.Join(r.Header.Values("Authorization"), "\n")
	case AuthAPIKey:
		verified, _ := endpointKeyFrom(r)
		return "key\n" + verified.key.ID
	case "jwtAuth":
		return "jwt\n" + tokenSubject(jwtClaims(r))
	default:
		return authentication + "\n" + credentialReference(binding, credentialTypesForAuth[authentication])
	}
}

// tokenSubject is whom a verified token speaks for: its subject at its issuer.
// A token without a subject is told apart by all it claims, but for what a new
// token for the same caller has anew.
func tokenSubject(claims map[string]any) string {
	named := map[string]any{}
	if subject, found := claims["sub"]; found && subject != nil && subject != "" {
		named["sub"], named["iss"] = subject, claims["iss"]
	} else {
		for name, value := range claims {
			switch name {
			case "exp", "iat", "nbf", "jti":
			default:
				named[name] = value
			}
		}
	}
	text, _ := json.Marshal(named)
	return string(text)
}

// requestText is what a request asked for, in a form its retry has too: a
// client may write the same JSON or query in another order, and draws a new
// multipart boundary for every try.
func requestText(r *http.Request, delivery Delivery) string {
	params, _ := json.Marshal(delivery.Params)
	media := strings.ToLower(mediaType(delivery.ContentType))
	body := delivery.RawBody
	if delivery.Upload != nil {
		// The files were stored as they came, so there is no text to look at:
		// what the other fields say, and what is in each file.
		var files []string
		for _, file := range delivery.Upload.Files() {
			files = append(files, file.Property, file.Digest)
		}
		body, _ = json.Marshal([]any{delivery.Body, files})
	} else if media == "multipart/form-data" {
		if decoded, err := parseMultipart(delivery.RawBody, delivery.ContentType); err == nil {
			body, _ = json.Marshal(decoded)
		}
	} else if canonical, ok := canonicalJSON(delivery.RawBody); ok {
		body = canonical
	}
	return digest(r.Method, string(params), r.URL.Query().Encode(), media, string(body))
}

// canonicalJSON is a JSON text with its keys in order and its numbers as they
// were written.
func canonicalJSON(raw []byte) ([]byte, bool) {
	if !json.Valid(raw) || jsonDepth(raw) > maxBodyDepth {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return nil, false
	}
	canonical, err := json.Marshal(value)
	return canonical, err == nil
}

// serveIdempotent serves a request that carries a key: with the first answer,
// if there was one, or by running the workflow.
func (handler *Handler) serveIdempotent(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, kind TriggerKind, payload json.RawMessage, upload *chatfiles.Upload, request idempotentRequest) {
	if handler.refuseEnded(w, released, binding.TenantID) {
		return
	}
	runner := handler.claimedRunner(nil)
	if handler.endpointAnswers == nil || runner == nil {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		problem(w, http.StatusServiceUnavailable, "Idempotency-Key is not available on this server. Nothing was run.")
		return
	}
	record, accepted := handler.acceptIdempotent(w, r, released, binding, kind, payload, upload, request, runner)
	BodyOf(r).Done()
	if !accepted {
		return
	}
	if responseMode(binding) == modeStreaming {
		handler.streamResponse(w, r, binding, record, func(finished execution.Record) {
			// What is kept of a stream is its end: the pieces of text before it
			// are a preview of the same result.
			answer := newKeptAnswer(&headersOnly{header: http.Header{}})
			streamAgain(answer, binding, finished)
			handler.keepAnswer(r, binding, request, record.ID, answer)
		})
		return
	}
	answer := newKeptAnswer(w)
	defer answer.letGo()
	if responseMode(binding) == modeImmediate {
		handler.respondImmediate(answer, r, binding, kind)
	} else {
		handler.awaitResponse(answer, released, binding, record)
	}
	handler.keepAnswer(r, binding, request, record.ID, answer)
	answer.send()
}

// acceptIdempotent claims the key and queues the run. It reports false when it
// answered the caller itself: with an answer that is there already, or with why
// there is no run.
//
// upload's files, if the request brought any, are stored already under the ID
// its run will have.
func (handler *Handler) acceptIdempotent(w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, kind TriggerKind, payload json.RawMessage, upload *chatfiles.Upload, request idempotentRequest, runner claimedRunner) (execution.Record, bool) {
	// As in acceptRun: the claim and the queue go on when the caller leaves.
	accept, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancel()
	signed, replayGuarded := signedDeliveryFrom(r)
	signedWindow := max(handler.limits.DeliveryWindow, signed.window)
	executionID, withFiles := "", len(upload.Files()) > 0
	if withFiles {
		executionID = upload.ExecutionID()
	}
	for range claimAttempts {
		kept, err := handler.endpointAnswers.Find(accept, binding.TenantID, request.key)
		if err == nil {
			handler.answerRepeat(accept, w, r, released, binding, kind, request, kept, func(answered bool) bool {
				return !replayGuarded || handler.freshSignature(accept, w, r, binding, signed.id, kept.ExecutionID, signedWindow, answered)
			})
			return execution.Record{}, false
		}
		if !errors.Is(err, repository.ErrNotFound) {
			handler.idempotencyFailed(w, binding, "read", err)
			return execution.Record{}, false
		}
		// Before anything is claimed, and not asked of a repeat, which queues
		// nothing.
		if !handler.admitNewRun(w, r, binding) {
			return execution.Record{}, false
		}
		if executionID == "" {
			if executionID, err = workflow.NewID("exec"); err != nil {
				handler.idempotencyFailed(w, binding, "name the run of", err)
				return execution.Record{}, false
			}
		}
		claimed, err := handler.endpointAnswers.Claim(accept, binding.TenantID, request.key, request.request, request.cookies, executionID, idempotencyLease)
		if err != nil {
			handler.releaseKey(r, binding, request, executionID)
			handler.idempotencyFailed(w, binding, "claim", err)
			return execution.Record{}, false
		}
		if !claimed {
			// Another request had it first. What it holds now decides.
			continue
		}
		claim := repository.QueuedClaim{AnswerKey: request.key, AnswerWindow: handler.endpointAnswerWindow}
		if replayGuarded {
			// The key does not lift the guard: whoever caught a signed request
			// could send it on under a key of their own.
			owner, first, err := handler.bindings.ClaimDelivery(accept, binding.TenantID, binding.Route, signed.id, repository.PendingDelivery(executionID), signedWindow)
			if err != nil {
				handler.releaseKey(r, binding, request, executionID)
				handler.replayUnchecked(w, binding, err)
				return execution.Record{}, false
			}
			if ownerID, pending := repository.DeliveryExecution(owner); !first && (!pending || ownerID != executionID) {
				handler.releaseKey(r, binding, request, executionID)
				if !pending {
					handler.count(binding.TenantID, metrics.WebhookAccepted)
					handler.answerDuplicate(w, r, binding, ownerID)
					return execution.Record{}, false
				}
				if withFiles {
					// The files lie under this run's ID and no other. The first
					// claim is free again within minutes.
					handler.answerInFlight(w, binding)
					return execution.Record{}, false
				}
				// Signed before and never queued: under the ID it was given
				// then, only one of the two can be.
				executionID = ownerID
				continue
			}
			claim.Route, claim.DeliveryID, claim.Window = binding.Route, signed.id, signedWindow
		}
		var record execution.Record
		if withFiles {
			err = upload.Queue(accept, payload, func(ctx context.Context, executionID string, input json.RawMessage) (err error) {
				return handler.queuePublished(ctx, binding, func(binding repository.WebhookBinding) error {
					record, err = runner.QueueWebhookClaimed(ctx, executionID, claim, binding, input)
					return err
				})
			})
		} else {
			err = handler.queuePublished(accept, binding, func(binding repository.WebhookBinding) error {
				record, err = runner.QueueWebhookClaimed(accept, executionID, claim, binding, payload)
				return err
			})
		}
		if err != nil && handler.queuedAfterAll(r, binding, request, executionID) {
			record, err = execution.Record{ID: executionID, TenantID: binding.TenantID}, nil
		}
		if err == nil {
			noteEndpointExecution(r, record.ID)
			handler.count(binding.TenantID, metrics.WebhookAccepted)
			return record, true
		}
		// Nothing ran, so the key is as good as new.
		handler.releaseKey(r, binding, request, executionID)
		if errors.Is(err, repository.ErrClaimLost) {
			continue
		}
		if replayGuarded {
			// The same bytes at the same moment under another key: both were to
			// queue the run the signature is claimed for, and the other did.
			if stored, getErr := handler.storedRun(r, binding, executionID); getErr == nil {
				handler.count(binding.TenantID, metrics.WebhookAccepted)
				handler.answerDuplicate(w, r, binding, stored.ID)
				return execution.Record{}, false
			}
		}
		if errors.Is(err, repository.ErrNotFound) {
			err = fmt.Errorf("%w: %w", errRouteChanged, err)
		}
		handler.refuseUnqueued(w, binding, err)
		return execution.Record{}, false
	}
	handler.answerInFlight(w, binding)
	return execution.Record{}, false
}

// queuedAfterAll reports whether a run whose queueing failed is stored all the
// same, because only the answer to the write was lost.
func (handler *Handler) queuedAfterAll(r *http.Request, binding repository.WebhookBinding, request idempotentRequest, executionID string) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	kept, err := handler.endpointAnswers.Find(ctx, binding.TenantID, request.key)
	return err == nil && !kept.Pending && kept.ExecutionID == executionID
}

func (handler *Handler) releaseKey(r *http.Request, binding repository.WebhookBinding, request idempotentRequest, executionID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
	defer cancel()
	if err := handler.endpointAnswers.Release(ctx, binding.TenantID, request.key, executionID); err != nil {
		handler.logger.Warn("an idempotency key could not be released; it is free again within seconds",
			"workflow", binding.WorkflowID, "node", binding.NodeID, "error", err)
	}
}

// freshSignature keeps the replay guard on a repeat: a signature that was seen
// before gets the duplicate answer it always got, and never what the workflow
// told its caller. A sender that retries signs its retry anew.
//
// answered says that the repeat is about to get the answer. Where it is told to
// come back instead, its signature is claimed all the same, so that whoever
// caught it cannot have the workflow run by it under another key, and marked, so
// that its sender can come back with the bytes it has.
func (handler *Handler) freshSignature(ctx context.Context, w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, signature, executionID string, window time.Duration, answered bool) bool {
	claim, deferred := executionID, repository.DeferredDelivery(executionID)
	if !answered {
		claim = deferred
	}
	owner, first, err := handler.bindings.ClaimDelivery(ctx, binding.TenantID, binding.Route, signature, claim, window)
	if err == nil && !first && owner == deferred {
		if answered {
			err = handler.bindings.RecordDeliveryExecution(ctx, binding.TenantID, binding.Route, signature, executionID)
		}
		first = err == nil
	}
	if err != nil {
		handler.replayUnchecked(w, binding, err)
		return false
	}
	ownerID, pending := repository.DeliveryExecution(owner)
	if first || pending {
		return true
	}
	handler.count(binding.TenantID, metrics.WebhookAccepted)
	handler.answerDuplicate(w, r, binding, ownerID)
	return false
}

// answerRepeat answers a request whose key was used before. fresh is
// freshSignature for it, and is asked only where a run stands behind the key: a
// request that is refused for its key has not used its signature.
func (handler *Handler) answerRepeat(ctx context.Context, w http.ResponseWriter, r, released *http.Request, binding repository.WebhookBinding, kind TriggerKind, request idempotentRequest, kept repository.EndpointAnswer, fresh func(answered bool) bool) {
	if kept.RequestHash != request.request {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		codedProblem(w, http.StatusConflict, idempotencyKeyReusedCode,
			"This Idempotency-Key was already used for a different request. Send a new key for a new request.")
		return
	}
	if kept.CookiesHash != request.cookies {
		handler.count(binding.TenantID, metrics.WebhookRefused)
		codedProblem(w, http.StatusConflict, idempotencyCookiesCode,
			"This Idempotency-Key was already used for this request, with other cookies. Nothing was run again, and the answer is only given to a request with the same cookies.")
		return
	}
	if kept.Pending {
		handler.answerInFlight(w, binding)
		return
	}
	noteEndpointExecution(r, kept.ExecutionID)
	answer := newKeptAnswer(w)
	answer.replayed = true
	if kept.Status == 0 {
		write, held, err := handler.answerFromRun(ctx, r, released, binding, kind, kept.ExecutionID)
		defer held.Close()
		answer.held = held
		switch {
		case errors.Is(err, repository.ErrNotFound):
			if !fresh(false) {
				return
			}
			handler.count(binding.TenantID, metrics.WebhookRefused)
			codedProblem(w, http.StatusGone, idempotencyAnswerGoneCode,
				"This request was handled before, and its answer is no longer kept. Nothing was run again.")
			return
		case err != nil:
			handler.idempotencyFailed(w, binding, "read the answer of", err)
			return
		case write == nil:
			if fresh(false) {
				handler.answerInFlight(w, binding)
			}
			return
		}
		if !fresh(true) {
			return
		}
		write(answer)
		// The run is not needed any more, only what it answered.
		held.Keep(int64(answer.body.Cap()))
		handler.keepAnswer(r, binding, request, kept.ExecutionID, answer)
	} else {
		if !fresh(true) {
			return
		}
		for name, values := range kept.Headers {
			answer.Header()[name] = values
		}
		answer.WriteHeader(kept.Status)
		_, _ = answer.Write(kept.Body)
	}
	handler.count(binding.TenantID, metrics.WebhookAccepted)
	answer.send()
}

// answerFromRun returns what writes a run's answer to its caller, for a repeat of
// the request that started it. That is nil while the run has not answered, and
// the error ErrNotFound when it is not kept. held is the memory that the run is
// in, to be closed when the answer is sent, or will not be.
func (handler *Handler) answerFromRun(ctx context.Context, r, released *http.Request, binding repository.WebhookBinding, kind TriggerKind, executionID string) (write func(http.ResponseWriter), held *runmemory.Account, err error) {
	mode := responseMode(binding)
	if mode == modeImmediate {
		return func(w http.ResponseWriter) { handler.respondImmediate(w, r, binding, kind) }, nil, nil
	}
	tenant := repository.TenantScope{ID: binding.TenantID}
	status, err := handler.executionStatus(ctx, tenant, executionID)
	if err != nil {
		return nil, nil, err
	}
	if terminal(status) {
		from := answerFrom{responses: mode != modeStreaming, last: true}
		finished, held, err := handler.finishedRun(ctx, tenant, executionID, from)
		if err != nil {
			return nil, nil, err
		}
		if mode == modeStreaming {
			return func(w http.ResponseWriter) { streamAgain(w, binding, finished) }, held, nil
		}
		return func(w http.ResponseWriter) { handler.respondFromExecution(w, released, binding, finished) }, held, nil
	}
	// A Respond node answers while the run goes on, which may be for days.
	if runs, ok := handler.runner.(RunReader); ok && mode != modeStreaming {
		answered, err := runs.ChatMessagesAfter(ctx, tenant, executionID, 0)
		if err != nil {
			return nil, nil, err
		}
		if response, found := findResponse(answered); found {
			return func(w http.ResponseWriter) {
				writeResponse(w, handler.bound(released, response, binding, executionID))
			}, handler.holdAnswer(len(response.body)), nil
		}
	}
	return nil, nil, nil
}

// keepAnswer stores an answer for the retries of its request. One that could
// not be stored is read from the run then, so the caller still gets it now.
func (handler *Handler) keepAnswer(r *http.Request, binding repository.WebhookBinding, request idempotentRequest, executionID string, answer *keptAnswer) {
	status, headers, body, ok := answer.whole()
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), acceptTimeout)
	defer cancel()
	if _, err := handler.endpointAnswers.Keep(ctx, binding.TenantID, request.key, executionID, status, headers, body, handler.endpointAnswerWindow); err != nil {
		handler.logger.Warn("an endpoint's answer could not be kept for a retry",
			"workflow", binding.WorkflowID, "node", binding.NodeID, "execution", executionID, "error", err)
	}
}

func (handler *Handler) answerInFlight(w http.ResponseWriter, binding repository.WebhookBinding) {
	handler.count(binding.TenantID, metrics.WebhookRefused)
	w.Header().Set("Retry-After", strconv.Itoa(int(idempotencyRetryAfter/time.Second)))
	exposeHeader(w, "Retry-After")
	codedProblem(w, http.StatusConflict, idempotencyInFlightCode, "A request with this Idempotency-Key is still being processed. Retry shortly.")
}

// idempotencyFailed refuses a request whose key could not be looked after. Its
// sender takes a retry to be safe, so it is not run without.
func (handler *Handler) idempotencyFailed(w http.ResponseWriter, binding repository.WebhookBinding, doing string, err error) {
	handler.logger.Error("could not "+doing+" an idempotency key",
		"route", binding.Route, "workflow", binding.WorkflowID, "node", binding.NodeID, "error", err)
	handler.count(binding.TenantID, metrics.WebhookRefused)
	w.Header().Set("Retry-After", strconv.Itoa(int(idempotencyRetryAfter/time.Second)))
	exposeHeader(w, "Retry-After")
	problem(w, http.StatusServiceUnavailable, "The Idempotency-Key could not be checked. Try again with the same key.")
}

// exposeHeader lets a page on another origin read a header, where the endpoint
// answers one at all.
func exposeHeader(w http.ResponseWriter, name string) {
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		w.Header().Add("Access-Control-Expose-Headers", name)
	}
}

// codedProblem is problem with a code a client can branch on.
func codedProblem(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"title": http.StatusText(status), "status": status, "detail": detail, "code": code,
	})
}

// keptAnswer holds an answer back until it is stored, so that no caller has one
// its retry could not get. An answer that is too large to store is sent on as it
// is written.
type keptAnswer struct {
	to http.ResponseWriter
	// before is the header map as the boundary had filled it for this request:
	// its caller's origin, for one. A repeat has its own.
	before http.Header
	status int
	body   bytes.Buffer
	// passing is an answer too large to hold back.
	passing bool
	// refusal is an answer of the boundary's own (see problem), such as that
	// the workflow took too long. The run goes on, and its answer is still to
	// come.
	refusal  bool
	replayed bool
	// held is the memory that an answer read from a stored run is in. Such an
	// answer is held back however large it is, so the run can be let go before
	// a caller who may be slow has it all.
	held *runmemory.Account
}

func newKeptAnswer(to http.ResponseWriter) *keptAnswer {
	return &keptAnswer{to: to, before: to.Header().Clone()}
}

func (answer *keptAnswer) Header() http.Header { return answer.to.Header() }

func (answer *keptAnswer) WriteHeader(status int) {
	if status < http.StatusOK {
		// An informational status is followed by the real one.
		answer.to.WriteHeader(status)
		return
	}
	if answer.status == 0 {
		answer.status = status
	}
}

func (answer *keptAnswer) Write(body []byte) (int, error) {
	if answer.status == 0 {
		answer.status = http.StatusOK
	}
	if !answer.passing && answer.held == nil && answer.body.Len()+len(body) > maxKeptAnswer {
		answer.send()
		answer.passing = true
	}
	if answer.passing {
		return timely{answer.to}.Write(body)
	}
	return answer.body.Write(body)
}

// pass lets everything through from here on, to the writer it returns. What is
// written there is not kept.
func (answer *keptAnswer) pass() http.ResponseWriter {
	answer.passing = true
	answer.letGo()
	answer.markReplayed()
	return answer.to
}

// letGo gives back the memory of the run: what is still to be sent of it is in
// a file, or not in the run at all.
func (answer *keptAnswer) letGo() {
	answer.held.Close()
	answer.held = nil
}

// whole is the answer as it is to be stored, if there is one: the caller may
// have left before the workflow answered, and a file may have broken off after
// its length was announced.
func (answer *keptAnswer) whole() (int, http.Header, []byte, bool) {
	if answer.status == 0 || answer.passing || answer.refusal {
		return 0, nil, nil, false
	}
	size := answer.body.Len()
	if announced := answer.to.Header().Get("Content-Length"); announced != "" && announced != strconv.Itoa(size) {
		return 0, nil, nil, false
	}
	headers := http.Header{}
	for name, values := range answer.to.Header() {
		if slices.Equal(values, answer.before[name]) {
			continue
		}
		headers[name] = values
		for _, value := range values {
			size += len(name) + len(value)
		}
	}
	return answer.status, headers, answer.body.Bytes(), size <= maxKeptAnswer
}

// send lets the caller have what was held back.
func (answer *keptAnswer) send() {
	if answer.status == 0 || answer.passing {
		return
	}
	if answer.held != nil {
		answer.sendHeld(bytes.NewReader(answer.body.Bytes()), int64(answer.body.Len()))
		return
	}
	answer.markReplayed()
	answer.to.WriteHeader(answer.status)
	_, _ = timely{answer.to}.Write(answer.body.Bytes())
}

// sendHeld sends an answer whose memory is held, and reports whether that was
// all. With its length, a caller that is dropped does not take what it has for
// the whole answer.
func (answer *keptAnswer) sendHeld(body io.Reader, size int64) bool {
	answer.markReplayed()
	if size > 0 {
		answer.to.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	answer.to.WriteHeader(answer.status)
	return paced.Send(answer.to, body, size, answer.held)
}

func (answer *keptAnswer) markReplayed() {
	if answer.replayed {
		answer.to.Header().Set(idempotentReplayedHeader, "true")
		exposeHeader(answer.to, idempotentReplayedHeader)
	}
}

// headersOnly is a response nobody reads.
type headersOnly struct{ header http.Header }

func (w *headersOnly) Header() http.Header            { return w.header }
func (w *headersOnly) WriteHeader(int)                {}
func (w *headersOnly) Write(body []byte) (int, error) { return len(body), nil }
