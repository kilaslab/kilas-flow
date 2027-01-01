package middleware

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/shutdown"
)

// KeyAuthenticator resolves a presented API key to the row that owns it.
//
// Narrower than repository.AuthRepository on purpose: this is the only identity
// question the request path asks, so it is the only one a test double has to
// answer.
type KeyAuthenticator interface {
	AuthenticateAPIKey(ctx context.Context, token string) (repository.APIKey, error)
}

// UserLookup re-reads the account a browser session names.
//
// It is the second identity question the request path asks, and it exists only
// so a session can be revalidated: the session carries the address, and the
// answer carries the two stored facts that must invalidate it — the password
// hash and whether the account is disabled. repository.AuthRepository already
// satisfies it, so a deployment wires the same store as both fields.
//
// It is a field of its own rather than a reuse of Keys because the two are
// genuinely different questions with different costs, and a deployment that
// answers one without the other should have to say so.
type UserLookup interface {
	FindUserForLogin(ctx context.Context, email string) (repository.User, error)
}

// DefaultSessionRevalidationTTL is how long one account read is trusted.
//
// It is the revocation window: a password change or a disabled account takes
// effect within this long, because that is the longest a session can be served
// from a cached answer. Five seconds is short enough that an operator who
// disables an account sees it take effect while they are still watching, and
// long enough that a dashboard polling several endpoints does not turn each
// refresh into a query. Shortening it trades database reads for a faster
// revocation; nothing else changes.
const DefaultSessionRevalidationTTL = 5 * time.Second

// SignIn says whether the server asks for a sign-in now. signin.Gate is the one
// in production. The error is for "could not find out", and closes the gate.
type SignIn interface {
	Check(ctx context.Context) (bool, error)
}

// AuthOptions configures the authentication gate.
type AuthOptions struct {
	// SignIn turns the gate on and off, and is asked on every request: a server
	// that ran without a sign-in starts asking for one when its owner account
	// is created. An open gate admits everything and stores no principal. Nil
	// keeps the gate closed.
	SignIn SignIn
	// Keys resolves API keys. Nil refuses every key rather than admitting one.
	Keys KeyAuthenticator
	// Sessions verifies browser sessions and spends stream tickets. Nil refuses
	// both.
	Sessions *auth.Issuer
	// Users re-reads the account behind a browser session, so a session stops
	// working when its user is disabled or its password changes.
	//
	// Nil refuses every session. That is deliberate and it is a breaking
	// wiring change: a process that cannot look the account up cannot tell
	// whether the cookie it is holding belongs to somebody who has since been
	// disabled or had their password changed, and admitting the session anyway
	// is the hole this closes. Such an installation keeps authenticating API
	// keys and refuses every browser session, so it is wired in the same
	// change that introduces this field; the middleware logs the mistake once
	// rather than leaving an operator to guess why sign-in does not stick.
	Users UserLookup
	// SessionRevalidationTTL is how long one lookup is trusted. Zero uses
	// DefaultSessionRevalidationTTL.
	SessionRevalidationTTL time.Duration
	// Cookies says which session cookies a request may present.
	Cookies auth.SessionCookies
	// Names are what a server without a sign-in may be called by a browser. Nil
	// lets every name through.
	Names *Names
	// APIPrefix is the only prefix this gate covers.
	APIPrefix string
}

// publicOperations are the API paths served without a credential.
//
// Health and readiness are here because an orchestrator probes them before any
// account exists, and login because presenting the password is the whole point
// of it. Logout is public because clearing a cookie needs no proof of anything,
// and refusing it would strand a browser holding a session the server no longer
// recognises. The two setup operations are how a server without an account gets
// its first; the handler refuses them once there is an owner.
//
// The OpenAPI document and the docs page are not listed because they are served
// outside the API prefix and this gate never sees them.
var publicOperations = map[string]bool{
	"/health":      true,
	"/ready":       true,
	"/auth/login":  true,
	"/auth/logout": true,
	"/setup":       true,
	"/setup/owner": true,
}

// Authenticate refuses an API request that carries no identity.
//
// It is scoped to the API prefix rather than mounted over the whole router. The
// router is flat — the webhook prefix and the SPA's static assets hang off the
// same mux — so a gate that answered every path would demand a credential for
// an inbound webhook delivery, which by definition has none, and for the login
// page's own JavaScript.
//
// A browser session is revalidated against the account it names, so disabling
// an account or changing its password takes effect within AuthOptions's cache
// lifetime rather than at the token's expiry. That lookup is the one thing here
// that touches storage on the request path; without it a stateless token is a
// grant nothing can withdraw.
//
// What it still does not do: it neither rate-limits nor locks an account out
// after repeated failures — that belongs to the login handler, which is the
// only place that knows the address being tried — and it does not bind a
// session to a device, so a stolen cookie works from anywhere until it expires
// or its account changes.
func Authenticate(opts AuthOptions) func(http.Handler) http.Handler {
	prefix := opts.APIPrefix
	accounts := newSessionCache(opts.Users, opts.SessionRevalidationTTL)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if prefix == "" || !strings.HasPrefix(r.URL.Path, prefix) {
				next.ServeHTTP(w, r)
				return
			}
			operation := strings.TrimPrefix(r.URL.Path, prefix)
			if publicOperations[operation] {
				next.ServeHTTP(w, r)
				return
			}
			// The server's own endpoint for agents authenticates its caller and
			// calls the API in this process as them.
			if admitted, found := auth.AdmittedFrom(r.Context()); found {
				next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), admitted)))
				return
			}
			// An embed token is a credential in its own right, and a narrower
			// one. EmbedAuth downstream verifies it and confines the request to
			// its single workflow, so demanding an API key as well here would
			// only mean the request ended up with the wider authority of the
			// two.
			if embedToken(r) != "" {
				next.ServeHTTP(w, r)
				return
			}

			if sentByAnotherSite(w, r) {
				deny(w, http.StatusForbidden, "Another site sent this request, so it is refused. Send an API key, or use the dashboard.")
				return
			}

			required, err := opts.signInRequired(r.Context())
			if err == nil && !required {
				if opts.Names.refuse(r) {
					deny(w, http.StatusForbidden, "This server asks nobody to sign in, and it does not know itself by the name "+
						strconv.Quote(hostName(r.Host))+". Set server.public_url to the address you open it at, or open it by its IP address.")
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			var principal auth.Principal
			if err == nil {
				principal, err = opts.resolve(r, operation, accounts)
			}
			if errors.Is(err, repository.ErrUnavailable) {
				// The credential was not judged, so it is not refused: a 401
				// here would have a host drop a key that is fine, and a
				// browser sign its user out, over a database that is
				// restarting. Every credential gets this answer alike.
				// A caller that went away ends the lookup too, which is no
				// news about the database.
				if r.Context().Err() == nil {
					slog.ErrorContext(r.Context(), "a credential could not be checked", "error", err)
				}
				w.Header().Set("Retry-After", strconv.Itoa(int(shutdown.RetryAfter/time.Second)))
				deny(w, http.StatusServiceUnavailable, "The credential could not be checked. Try again.")
				return
			}
			if err != nil {
				// The refusal names nothing: no tenant, no workflow, no user,
				// and no hint about which of the several ways to authenticate
				// came closest.
				deny(w, http.StatusUnauthorized, "This request needs an API key or a signed-in session.")
				return
			}
			next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), principal)))
		})
	}
}

// sentByAnotherSite reports a change that a page of another site had the browser
// ask for, on nothing but what the browser adds by itself.
//
// The cookie's SameSite=Lax keeps other sites out, and not a page on a sibling
// host or on another port of this one: to a browser those are the same site. A
// server that asks for no sign-in has no cookie to keep anybody out with. A page
// needs no preflight for it either, since a body sent without a Content-Type is
// read as JSON.
//
// A key in the Authorization header is the sender's own, so it is no such
// request. Nor is one without a cookie from an origin that CORS lets through.
// A browser names the site only to HTTPS and localhost. Elsewhere the request
// itself gives it away; see plainFromAnotherSite.
func sentByAnotherSite(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	if r.Header.Get("Authorization") != "" {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return false
	case "":
		if !plainFromAnotherSite(r) {
			return false
		}
	}
	return r.Header.Get("Cookie") != "" || w.Header().Get("Access-Control-Allow-Origin") == ""
}

// DashboardHeader comes with every change the dashboard asks for. Another
// site's page cannot add it without a preflight, which this server refuses it.
const DashboardHeader = "X-KilasFlow-Dashboard"

// plainFromAnotherSite is sentByAnotherSite where the browser does not name the
// site: over plain HTTP, except on localhost.
//
// Only what a page may send elsewhere without asking first is suspect: a body of
// a form's types, one without a type, or none at all. A page of this server has
// this server's own name as its origin. Behind a proxy that puts another name in
// Host it does not look that way, and there the dashboard's header speaks for it.
func plainFromAnotherSite(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || r.Header.Get(DashboardHeader) != "" {
		return false
	}
	contentType := r.Header.Get("Content-Type")
	if contentType == "" && r.ContentLength != 0 {
		return true
	}
	kind, _, _ := strings.Cut(contentType, ";")
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "text/plain", "multipart/form-data", "application/x-www-form-urlencoded":
	default:
		return false
	}
	_, host, found := strings.Cut(origin, "://")
	return !found || !strings.EqualFold(host, r.Host)
}

func (opts AuthOptions) signInRequired(ctx context.Context) (bool, error) {
	if opts.SignIn == nil {
		return true, nil
	}
	return opts.SignIn.Check(ctx)
}

// resolve tries each credential the request could be carrying. Its error is a
// refusal, except repository.ErrUnavailable: then the credential could not be
// looked up at all.
func (opts AuthOptions) resolve(r *http.Request, operation string, accounts *sessionCache) (auth.Principal, error) {
	// The stream ticket is tried first for the one operation that accepts it,
	// because a browser opening an EventSource cannot send a header and a
	// cross-origin one will not send the cookie either. Spending the ticket
	// here rather than in the handler means a replay never reaches a handler.
	if executionID, isStream := streamOperation(operation); isStream && opts.Sessions != nil {
		if ticket := strings.TrimSpace(r.URL.Query().Get("ticket")); ticket != "" {
			redeemed, err := opts.Sessions.RedeemTicket(ticket, executionID)
			if err != nil {
				return auth.Principal{}, auth.ErrUnauthenticated
			}
			return auth.Principal{TenantID: redeemed.TenantID, Kind: auth.KindSession, Label: "stream ticket"}, nil
		}
	}

	// An API key is revalidated by definition: the store looks the row up on
	// every request and answers only for a key that is neither unknown nor
	// revoked, so revoking one takes effect on the next request rather than
	// when something expires. Nothing on this path mints, extends or widens a
	// session — a key stays a key, and the principal below carries no user.
	if token, found := bearerToken(r); found && auth.LooksLikeKey(token) {
		if opts.Keys == nil {
			return auth.Principal{}, auth.ErrUnauthenticated
		}
		return KeyPrincipal(r.Context(), opts.Keys, token)
	}

	return opts.sessionPrincipal(r, accounts)
}

// KeyPrincipal is the caller an API key stands for. Its error is a refusal,
// except repository.ErrUnavailable: then the key could not be looked up at all.
func KeyPrincipal(ctx context.Context, keys KeyAuthenticator, token string) (auth.Principal, error) {
	key, err := keys.AuthenticateAPIKey(ctx, token)
	if err != nil {
		return auth.Principal{}, err
	}
	if key.Expired(time.Now()) {
		// An expired key is refused the way a revoked one is: the store
		// answered for it, and this is the one place that knows the clock.
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	return auth.Principal{
		TenantID: key.TenantID, KeyID: key.ID, Kind: auth.KindAPIKey, Label: key.Label,
		Scopes: key.Scopes, WorkflowID: key.WorkflowID, ExpiresAt: key.ExpiresAt,
	}, nil
}

// sessionPrincipal revalidates the browser session a request carries, if it
// carries one.
//
// A browser can hold two: one from a sign-in over HTTPS and one from plain HTTP,
// and on localhost one left by another server on another port. The first that
// this server admits is the caller.
func (opts AuthOptions) sessionPrincipal(r *http.Request, accounts *sessionCache) (auth.Principal, error) {
	if opts.Sessions == nil {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	for _, token := range opts.Cookies.Presented(r) {
		principal, err := opts.revalidate(r.Context(), token, accounts)
		if err == nil || errors.Is(err, repository.ErrUnavailable) {
			return principal, err
		}
	}
	return auth.Principal{}, auth.ErrUnauthenticated
}

// revalidate checks one session token and the account behind it.
func (opts AuthOptions) revalidate(ctx context.Context, token string, accounts *sessionCache) (auth.Principal, error) {
	session, err := opts.Sessions.VerifySession(token)
	if err != nil {
		// Includes a token minted before sessions carried a user version:
		// it cannot be revalidated, so it is refused rather than trusted.
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	// A signature proves the token is ours, not that the account behind it
	// is still the one that signed in. Re-reading the account is what makes
	// a disable or a password change take effect on a stateless token, and
	// every disagreement between the two is a refusal: the address that
	// signed in must still resolve to the same account, in the same tenant,
	// with the same credential state.
	account, err := accounts.current(ctx, session)
	if err != nil {
		return auth.Principal{}, err
	}
	if account.disabled ||
		account.userID != session.UserID ||
		account.tenantID != session.TenantID ||
		account.version != session.UserVersion {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	return auth.Principal{
		TenantID: session.TenantID, UserID: session.UserID, UserVersion: session.UserVersion,
		Kind: auth.KindSession, Label: session.Email,
	}, nil
}

// SessionGate answers, for a request outside the API, whether it carries a
// signed-in dashboard session, by exactly the check Authenticate applies: the
// same cookie, the same signature, the same revalidation of the account
// behind it. A public chat that admits only KilasFlow users asks it, so a
// disabled account or a changed password closes the chat as promptly as it
// closes the API.
type SessionGate struct {
	opts     AuthOptions
	accounts *sessionCache
}

// NewSessionGate builds the gate from the authentication gate's own options.
// While the server asks for no sign-in the gate admits no session: whoever
// reaches it could have made one.
func NewSessionGate(opts AuthOptions) *SessionGate {
	return &SessionGate{opts: opts, accounts: newSessionCache(opts.Users, opts.SessionRevalidationTTL)}
}

// Principal is the signed-in user a request's session names, revalidated. Its
// error is a refusal, except repository.ErrUnavailable: then the account could
// not be looked up at all.
func (gate *SessionGate) Principal(r *http.Request) (auth.Principal, error) {
	if gate == nil {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	required, err := gate.opts.signInRequired(r.Context())
	if err != nil {
		return auth.Principal{}, err
	}
	if !required {
		return auth.Principal{}, auth.ErrUnauthenticated
	}
	return gate.opts.sessionPrincipal(r, gate.accounts)
}

// streamOperation reports whether a path is one execution's event stream, and
// which execution it names.
func streamOperation(operation string) (string, bool) {
	rest, found := strings.CutPrefix(operation, "/executions/")
	if !found {
		return "", false
	}
	executionID, action, found := strings.Cut(rest, "/")
	if !found || action != "events" || executionID == "" {
		return "", false
	}
	return executionID, true
}

func bearerToken(r *http.Request) (string, bool) {
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	after, found := strings.CutPrefix(authorization, "Bearer ")
	if !found {
		return "", false
	}
	return strings.TrimSpace(after), true
}
