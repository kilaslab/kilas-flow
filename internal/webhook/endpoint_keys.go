package webhook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/execution"
	"github.com/kilaslab/kilas-flow/internal/metrics"
	"github.com/kilaslab/kilas-flow/internal/ratelimit"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// AuthAPIKey is the API Endpoint node's key authentication: the caller presents
// one of the tenant's endpoint keys (kfk1_…), and the key's own scope and rate
// limit apply. Plain webhooks do not offer it.
const AuthAPIKey = "apiKey"

// endpointKeyHeader is the header a key may be sent in, besides
// Authorization: Bearer.
const endpointKeyHeader = "X-API-Key"

// EndpointKeys verifies a presented endpoint key against one tenant's keys.
// repository.GORMEndpointKeyStore is the implementation.
type EndpointKeys interface {
	VerifyEndpointKey(ctx context.Context, tenant repository.TenantScope, token string) (repository.EndpointKey, error)
}

// WithEndpointKeys enables apiKey authentication on API endpoints and the two
// per-caller limits that come with it.
//
// shared, when set, holds the per-key buckets: a database-backed store, so
// every process of a deployment draws a key's allowance from one bucket. A key
// is one row and revoking it deletes the row, so the table stays bounded. Nil
// keeps each tenant's key buckets in this process, apart from the
// deployment's own tenant-wide buckets, so neither can crowd out the other.
func (handler *Handler) WithEndpointKeys(keys EndpointKeys, shared ratelimit.Store) *Handler {
	handler.endpointKeys = keys
	handler.sharedKeyLimits = shared
	return handler
}

// endpointKeyContext carries a verified key from admit to the rate limit and
// the item shape.
type endpointKeyContext struct{}

type verifiedEndpointKey struct {
	key repository.EndpointKey
	// header is the lower-cased header the key arrived in, which the delivery
	// withholds: it is the secret itself.
	header string
}

func withEndpointKey(r *http.Request, key repository.EndpointKey, header string) {
	*r = *r.WithContext(context.WithValue(r.Context(), endpointKeyContext{}, verifiedEndpointKey{key: key, header: header}))
	// The request log reads the trace, not r: r here may be serveBinding's
	// copy, which the request the log holds never sees.
	if trace, ok := r.Context().Value(endpointTraceContext{}).(*endpointTrace); ok {
		trace.keyPrefix = key.Prefix
	}
}

func endpointKeyFrom(r *http.Request) (verifiedEndpointKey, bool) {
	verified, ok := r.Context().Value(endpointKeyContext{}).(verifiedEndpointKey)
	return verified, ok
}

// presentedEndpointKey reads the key a caller sent: X-API-Key first, then a
// bearer token. It reports the header it came from.
func presentedEndpointKey(r *http.Request) (token, header string) {
	if value := strings.TrimSpace(r.Header.Get(endpointKeyHeader)); value != "" {
		return value, strings.ToLower(endpointKeyHeader)
	}
	scheme, credential, found := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	if found && strings.EqualFold(scheme, "Bearer") && strings.TrimSpace(credential) != "" {
		return strings.TrimSpace(credential), "authorization"
	}
	return "", ""
}

// authenticateEndpointKey is authenticate() for apiKey.
//
// Every refusal a caller can cause is a 401 or 403 that says what to send, and
// none says why a key was not accepted: unknown, another workspace's, revoked
// and mistyped read the same, so a caller cannot probe for which keys exist.
func (handler *Handler) authenticateEndpointKey(r *http.Request, binding repository.WebhookBinding) (int, error) {
	if binding.Endpoint == nil {
		return http.StatusInternalServerError, errors.New("API key authentication is only available on API endpoints.")
	}
	if handler.endpointKeys == nil {
		// Closed, not open, for the reason every other misconfigured mode is.
		return http.StatusInternalServerError, errors.New("This endpoint requires an API key, and endpoint keys are not available on this instance.")
	}
	token, header := presentedEndpointKey(r)
	if token == "" {
		return http.StatusUnauthorized, errors.New("This endpoint requires an API key. Send it in the X-API-Key header or as Authorization: Bearer <key>.")
	}
	key, err := handler.endpointKeys.VerifyEndpointKey(r.Context(), repository.TenantScope{ID: binding.TenantID}, token)
	if errors.Is(err, repository.ErrEndpointKeyRefused) {
		return http.StatusUnauthorized, errors.New("The API key was not accepted.")
	}
	if err != nil {
		handler.logger.Error("an endpoint key could not be checked", "tenant", binding.TenantID, "error", err)
		return http.StatusServiceUnavailable, errors.New("The API key could not be checked. Try again.")
	}
	if !key.Allows(binding.Method, binding.Endpoint.Key) {
		return http.StatusForbidden, errors.New("This API key may not call this endpoint.")
	}
	withEndpointKey(r, key, header)
	return 0, nil
}

// allowCaller applies the two limits that are about who is calling rather than
// which tenant: the key's own allowance across every endpoint it calls, and
// the endpoint's per-caller limit. It runs after admit, so the caller is
// known; the tenant-wide allowance has already been spent before either. Two
// per-caller limits run before the tenant's allowance instead: a chat
// message's (see allowChatCaller), and an open endpoint's (see openEndpoint),
// for which counted says that it already ran.
func (handler *Handler) allowCaller(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, counted bool) bool {
	if binding.Endpoint == nil {
		return true
	}
	verified, hasKey := endpointKeyFrom(r)
	if hasKey && verified.key.RateLimitPerMinute > 0 {
		limit := verified.key.RateLimitPerMinute
		allowed, retryAfter, err := handler.keyLimitStore(binding.TenantID).Spend(r.Context(), binding.TenantID, repository.EndpointKeyBucket(verified.key.Prefix),
			float64(limit), float64(limit)/time.Minute.Seconds(), time.Now())
		if !handler.answerLimit(w, binding, allowed, retryAfter, err,
			"This API key allows "+strconv.Itoa(limit)+" requests a minute; retry after the named delay.") {
			return false
		}
	}
	if counted {
		return true
	}
	caller := networkCaller(r)
	if hasKey {
		caller = "key:" + verified.key.Prefix
	}
	return handler.allowEndpointCaller(w, r, binding, handler.callerLimitStore(binding.TenantID), caller)
}

// networkCaller names a caller by its network, for a limit that has no key to
// count by.
func networkCaller(r *http.Request) string {
	return "ip:" + callerNetwork(peerAddress(r))
}

// openEndpoint reports whether binding is an API endpoint anyone may call. Its
// per-caller limit is spent before the tenant's allowance. An endpoint that
// checks a credential is counted only after the check: behind a proxy or one
// NAT every caller shares an address, so counting refused requests would let a
// stranger use up the share of the callers who can sign in.
func openEndpoint(binding repository.WebhookBinding) bool {
	if binding.Endpoint == nil {
		return false
	}
	authentication, _ := binding.Parameters["authentication"].(string)
	return authentication == "" || authentication == "none"
}

// allowEndpointCaller spends one call of caller's share, held in store, of an
// endpoint that sets a per-caller limit.
func (handler *Handler) allowEndpointCaller(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding, store ratelimit.Store, caller string) bool {
	limit := binding.EndpointRateLimit()
	if limit <= 0 {
		return true
	}
	// One bucket per (endpoint, caller), named by a digest so a long route or
	// an IPv6 address fits the bucket name and the name says nothing about
	// either.
	sum := sha256.Sum256([]byte(binding.WorkflowID + "\x00" + binding.NodeID + "\x00" + caller))
	allowed, retryAfter, err := store.Spend(r.Context(), binding.TenantID, "ep:"+hex.EncodeToString(sum[:12]),
		float64(limit), float64(limit)/time.Minute.Seconds(), time.Now())
	return handler.answerLimit(w, binding, allowed, retryAfter, err,
		"This endpoint allows "+strconv.Itoa(limit)+" requests a minute from each caller; retry after the named delay.")
}

// isChatMessage reports whether r posts a message (sendMessage or
// loadPreviousSession) to a chat trigger, the requests allowChatCaller counts.
func (handler *Handler) isChatMessage(r *http.Request, binding repository.WebhookBinding) bool {
	return binding.Endpoint == nil && r.Method == http.MethodPost && handler.triggers.Lookup(binding.NodeType).Chat
}

// allowChatCaller holds one network to its share of a public chat: a message
// or a history load spends from a bucket per (chat, caller network), so one
// anonymous client cannot spend the whole workspace's webhook allowance and
// lock every other visitor out. It runs before the tenant-wide allowance, so
// a message it refuses spends none of the workspace's tokens. The page itself
// is not counted: opening it sends no message, and it is still held to the
// workspace's limit. A caller is its network (see callerNetwork), signed in
// or not: a chat's callers are mostly people with no account here.
func (handler *Handler) allowChatCaller(w http.ResponseWriter, r *http.Request, binding repository.WebhookBinding) bool {
	limit := handler.limits.ChatCallerPerMinute
	if limit <= 0 {
		return true
	}
	sum := sha256.Sum256([]byte(binding.WorkflowID + "\x00" + binding.NodeID + "\x00ip:" + callerNetwork(peerAddress(r))))
	allowed, retryAfter, err := handler.strangerLimitStore(binding.TenantID).Spend(r.Context(), binding.TenantID, "chat:"+hex.EncodeToString(sum[:12]),
		float64(limit), float64(limit)/time.Minute.Seconds(), time.Now())
	return handler.answerLimit(w, binding, allowed, retryAfter, err,
		"This chat allows "+strconv.Itoa(limit)+" messages a minute from each network; retry after the named delay.")
}

// callerNetwork is the address a per-caller limit counts by. An IPv4 address
// counts alone. An IPv6 address counts by its /64: one subscriber is usually
// handed a whole /64, so counting each address apart would give one caller
// 2^64 allowances, and as many tracked buckets as it cares to fill. An IPv4
// address written as IPv6 (::ffff:a.b.c.d) counts as the IPv4 address it is.
// Anything that does not parse is counted as written.
func callerNetwork(peer string) string {
	address, err := netip.ParseAddr(peer)
	if err != nil {
		return peer
	}
	address = address.WithZone("").Unmap()
	if address.Is4() {
		return address.String()
	}
	return netip.PrefixFrom(address, 64).Masked().String()
}

// answerLimit writes the refusal for a limit that said no, in the shape the
// tenant-wide limit already answers with, and reports whether to go on.
func (handler *Handler) answerLimit(w http.ResponseWriter, binding repository.WebhookBinding, allowed bool, retryAfter time.Duration, err error, detail string) bool {
	if err != nil {
		// Fails closed, like the tenant-wide limiter.
		handler.logger.Error("an endpoint rate limit could not be read", "tenant", binding.TenantID, "error", err)
		problem(w, http.StatusInternalServerError, "The request could not be admitted.")
		return false
	}
	if allowed {
		return true
	}
	handler.count(binding.TenantID, metrics.WebhookRefused)
	seconds := int(math.Ceil(retryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"title":  http.StatusText(http.StatusTooManyRequests),
		"status": http.StatusTooManyRequests,
		"detail": detail,
		"code":   "rate_limited",
	})
	return false
}

func (handler *Handler) keyLimitStore(tenantID string) ratelimit.Store {
	if handler.sharedKeyLimits != nil {
		return handler.sharedKeyLimits
	}
	return handler.callerLimits.store("key", tenantID, keyBucketsPerTenant, false)
}

// callerLimitStore holds the callers counted after the endpoint checked their
// credential. It is always this process's own, and each tenant's apart: a
// bucket exists for every address or key that calls, an unbounded set the
// shared table is not meant for. A tenant's store tracks at most
// callerBucketsPerTenant callers and admits new ones untracked past that.
// Those callers passed a credential check and the tenant-wide allowance first.
func (handler *Handler) callerLimitStore(tenantID string) ratelimit.Store {
	return handler.callerLimits.store("caller", tenantID, callerBucketsPerTenant, true)
}

// strangerLimitStore holds the callers counted before anything else: whoever
// posts to a public chat or calls an open endpoint. It is bounded like
// callerLimitStore and kept apart from it, because anyone can fill it: a flood
// of addresses costs the tenant the per-caller limit of its public chats and
// open endpoints, and of nothing that checks a credential. No other tenant's
// callers are refused for it either.
func (handler *Handler) strangerLimitStore(tenantID string) ratelimit.Store {
	return handler.callerLimits.store("stranger", tenantID, callerBucketsPerTenant, true)
}

const (
	// keyBucketsPerTenant leaves room for every key a tenant may hold twice
	// over, for revoked keys whose idle buckets have not been pruned yet. A
	// key bucket is a security limit, so a full store refuses.
	keyBucketsPerTenant = 2 * repository.EndpointKeysPerTenantMax
	// callerBucketsPerTenant bounds one tenant's per-caller buckets.
	callerBucketsPerTenant = 2_000
)

// tenantLimitStores keeps one bounded in-memory store per tenant and purpose.
// The map grows with the tenants that use a per-caller limit, which the tenant
// table already bounds; each store prunes its own idle buckets.
type tenantLimitStores struct {
	mu     sync.Mutex
	stores map[string]*ratelimit.MemoryStore
}

func (set *tenantLimitStores) store(purpose, tenantID string, maxKeys int, openWhenFull bool) *ratelimit.MemoryStore {
	set.mu.Lock()
	defer set.mu.Unlock()
	name := purpose + "\x00" + tenantID
	if set.stores == nil {
		set.stores = map[string]*ratelimit.MemoryStore{}
	}
	held, ok := set.stores[name]
	if !ok {
		held = ratelimit.NewBoundedMemoryStore(maxKeys, openWhenFull)
		set.stores[name] = held
	}
	return held
}

// redactEndpointKey withholds every header an endpoint key can arrive in, the
// one the verified key came in and any other that carries a key too, so no key
// reaches a stored run, and returns what the workflow may know of the caller
// instead. It withholds a key whether or not one was verified: a host that
// sends its workspace key on every call sends it to endpoints that check no
// key, or another kind of credential, too, and the workflow behind such an
// endpoint must not see a key that opens the workspace's other endpoints.
func redactEndpointKey(r *http.Request, headers map[string]any) map[string]any {
	verified, ok := endpointKeyFrom(r)
	if ok {
		if _, present := headers[verified.header]; present {
			headers[verified.header] = execution.RedactedValue
		}
	}
	if strings.Contains(r.Header.Get(endpointKeyHeader), auth.EndpointKeyVersion+"_") {
		if _, present := headers[strings.ToLower(endpointKeyHeader)]; present {
			headers[strings.ToLower(endpointKeyHeader)] = execution.RedactedValue
		}
	}
	if strings.Contains(r.Header.Get("Authorization"), auth.EndpointKeyVersion+"_") {
		if _, present := headers["authorization"]; present {
			headers["authorization"] = execution.RedactedValue
		}
	}
	if !ok {
		return nil
	}
	return map[string]any{"id": verified.key.ID, "name": verified.key.Name, "prefix": verified.key.Prefix}
}
