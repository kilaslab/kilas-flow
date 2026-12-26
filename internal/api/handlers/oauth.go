package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/idempotency"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// OAuthCallbackPath is the public Google redirect URI. It is mounted on the
// mux, not under the API prefix, so a browser popup can finish Connect without
// an API key. Google blocks OAuth inside iframes; the editor opens this in
// window.open and the callback posts a message to the opener.
const OAuthCallbackPath = "/oauth/callback"

// oauthNonceCookiePrefix names the cookie that binds one Connect popup to the
// browser that started it. The rest of the name comes from the state, so two
// popups open in one browser each keep their own cookie instead of the second
// silently breaking the first.
const oauthNonceCookiePrefix = "kilasflow_oauth_"

// oauthStateOperation is the one-time-key purpose a used Connect state is
// recorded under.
const oauthStateOperation = "oauth-state"

// OAuthStateLedger records which Connect states have been used, so each one is
// good for a single callback.
//
// It has to be shared by every process that can serve the callback: behind a
// load balancer the replay can land on a different replica from the first
// callback, and a ledger in one process's memory would admit it there.
type OAuthStateLedger interface {
	// ConsumeOnce marks key used until until and reports whether this call was
	// the first to use it.
	ConsumeOnce(ctx context.Context, tenantID, key string, until time.Time) (bool, error)
}

// memoryOAuthLedger is the ledger used when the composition root supplies
// none: correct for one process, and only for one process. The server binary
// always supplies the database-backed one.
type memoryOAuthLedger struct {
	mu   sync.Mutex
	used map[string]time.Time
}

func (ledger *memoryOAuthLedger) ConsumeOnce(_ context.Context, tenantID, key string, until time.Time) (bool, error) {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	now := time.Now()
	if !until.After(now) {
		return false, nil
	}
	if ledger.used == nil {
		ledger.used = map[string]time.Time{}
	}
	for entry, expiry := range ledger.used {
		if !expiry.After(now) {
			delete(ledger.used, entry)
		}
	}
	entry := tenantID + "\x00" + key
	if _, seen := ledger.used[entry]; seen {
		return false, nil
	}
	ledger.used[entry] = until
	return true, nil
}

// requestAddress is where a request arrived, read the way the OAuth callback
// reads its own, so a redirect URL built from one equals the callback's.
//
// All three come from the request itself, not from header parameters. The
// server lifts the Host header out of the header map into the request, so a
// `header:"Host"` parameter was always empty and the redirect URL fell back
// to http://localhost, with no port, which no callback matched. And a
// parameter tag on an embedded struct is not read at all, so the proxy's
// scheme is read here beside the host.
type requestAddress struct {
	Proto string
	Host  string
	TLS   bool
}

// Resolve fills the address from the request.
func (address *requestAddress) Resolve(ctx huma.Context) []error {
	address.Proto = ctx.Header("X-Forwarded-Proto")
	address.Host = ctx.Host()
	address.TLS = ctx.TLS() != nil
	return nil
}

type oauthStartInput struct {
	ID      string `path:"id" minLength:"1" doc:"Credential identifier"`
	Origin  string `header:"Origin"`
	Referer string `header:"Referer"`
	requestAddress
}

type oauthStartOutput struct {
	// SetCookie carries the nonce that binds this Connect to the browser that
	// asked for it.
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      oauthStartResource
}

type oauthStartResource struct {
	AuthorizeURL string `json:"authorizeUrl" doc:"The provider's authorization URL: Google's, the Microsoft tenant's, Reddit's, Slack's, Supabase's, or the generic OAuth2 credential's own. Open it with window.open, never in an iframe."`
}

func (handler *Credentials) registerOAuth(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "start-credential-oauth", Method: http.MethodPost, Path: "/credentials/{id}/oauth/start",
		Summary: "Start OAuth Connect",
		Description: "Returns the authorization URL for this credential: Google's for a Google type, the tenant's Microsoft identity platform endpoint for a Microsoft type, Reddit's for the Reddit type, Slack's for the Slack OAuth2 type, Supabase's for the Supabase OAuth2 type, the credential's own Authorization URL for a generic OAuth2 credential (oAuth2Api) whose grant is authorization code or PKCE. " +
			"Open it in a popup (window.open), not an iframe: providers block OAuth inside frames. " +
			"The response also sets an HttpOnly cookie that binds the sign-in to this browser: the callback completes only in the browser that made this request, and only once. " +
			"The authorization request uses PKCE (S256), except Reddit's, which documents none, and Slack's, which offers PKCE only to apps declared public clients; both codes are useless without the client secret only the server holds.",
		Tags: []string{"Credentials"},
	}, handler.StartOAuth)
}

// StartOAuth mints a CSRF state and returns the Google authorize URL.
//
// The state is bound to the browser that asked: a fresh nonce is set as an
// HttpOnly, SameSite=Lax cookie on this response and its hash is signed into
// the state, and the callback accepts the state only alongside that cookie.
// Lax is the strictest mode that still works — the callback is a top-level
// GET navigation arriving from Google, which Lax sends the cookie on and
// Strict does not. The same nonce derives the PKCE verifier, so nothing needs
// storing between here and the callback.
func (handler *Credentials) StartOAuth(ctx context.Context, input *oauthStartInput) (*oauthStartOutput, error) {
	if handler.store == nil {
		return nil, huma.Error503ServiceUnavailable("credential storage unavailable")
	}
	if len(handler.oauthSigningKey) == 0 {
		return nil, huma.Error503ServiceUnavailable("oauth signing key is not configured")
	}
	tenant := handler.tenants.Resolve(ctx)
	// Read as stored: a refresh that fails — the usual reason to connect
	// again — must not stop the Connect that replaces it.
	record, fields, err := handler.store.Resolve(repository.WithoutTokenRenewal(ctx), tenant, input.ID)
	if err != nil {
		return nil, handler.problem(ctx, err)
	}
	if !credentials.UsesConnect(record.Type, fields) {
		if credentials.IsOAuth2(record.Type) {
			return nil, huma.Error422UnprocessableEntity("this OAuth2 credential uses the client credentials grant, which needs no Connect: the server fetches its token when a node uses it")
		}
		return nil, huma.Error422UnprocessableEntity("this credential type does not sign in through OAuth")
	}
	redirect := handler.oauthRedirectURL(input.Proto, input.Host, input.TLS)
	// The generic client is checked before anything is minted, so a
	// credential missing its client fails here rather than at the provider.
	if credentials.IsOAuth2(record.Type) {
		if _, err := credentials.OAuth2ClientFrom(fields); err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
	}
	clientID, scope := "", ""
	if credentials.IsConnectOAuth(record.Type) {
		clientID, _, err = handler.oauthClient(record.Type, fields)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		// The type's own default when none is saved, not a guess between
		// Gmail and Drive: a Sheets credential saved without a scope must not
		// ask for Drive. A Microsoft one always asks for offline_access.
		scope = credentials.ConnectScope(record.Type, fields)
		// A type with no default scope (the generic Google one) asks for
		// whatever its owner typed; with nothing typed, Google would refuse
		// the popup with an error the owner cannot act on. Supabase takes its
		// scopes from the OAuth app, so there is none to list.
		if strings.TrimSpace(scope) == "" && !credentials.IsSupabaseOAuth(record.Type) {
			return nil, huma.Error422UnprocessableEntity("this credential lists no scopes: enter the Google OAuth scopes it should ask for, save it, then press Connect")
		}
	}
	origin := strings.TrimSpace(input.Origin)
	if origin == "" {
		origin = originOf(input.Referer)
	}
	nonce, err := credentials.NewOAuthNonce()
	if err != nil {
		return nil, serverProblem(ctx, "could not start the sign-in", err)
	}
	nonceHash := credentials.OAuthNonceHash(nonce)
	state, err := credentials.SignOAuthState(handler.oauthSigningKey, credentials.OAuthState{
		TenantID: tenant.ID, CredentialID: record.ID, Origin: origin, NonceHash: nonceHash,
		Target: credentials.OAuthTarget(handler.oauthSigningKey, record, fields),
	})
	if err != nil {
		return nil, huma.Error503ServiceUnavailable(err.Error())
	}
	challenge := credentials.PKCEChallenge(credentials.PKCEVerifier(handler.oauthSigningKey, nonce))
	authorizeURL := ""
	if credentials.IsOAuth2(record.Type) {
		// The credential's own authorization URL, checked by the egress
		// policy before a browser is sent to it: only http and https, and
		// only a host the instance allowlist admits.
		authorizeURL, err = credentials.OAuth2AuthorizeURL(fields, redirect, state, challenge, handler.policy.CheckURL)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
	} else {
		authorizeURL = connectAuthorizeURL(record.Type, fields, clientID, redirect, scope, state, challenge)
	}
	// The callback has no principal, so who pressed Connect is recorded now,
	// under the nonce hash the state already carries, and the callback copies
	// it from here rather than from anything in the URL.
	handler.audit(ctx, tenant, record, repository.CredentialEventConnectStarted, nonceHash, requestActor(ctx))
	return &oauthStartOutput{
		SetCookie: oauthNonceCookie(redirect, nonceHash, nonce, int(credentials.OAuthStateTTL.Seconds())),
		Body:      oauthStartResource{AuthorizeURL: authorizeURL},
	}, nil
}

// oauthNonceCookie is the cookie for one Connect popup. It is scoped to the
// callback's own path, so no other request carries it; Secure whenever the
// callback is served over https, which is where the browser will send it back;
// and it lives no longer than the state. A maxAge below zero deletes it.
func oauthNonceCookie(redirect, nonceHash, value string, maxAge int) http.Cookie {
	cookie := http.Cookie{
		Name:     oauthNonceCookieName(nonceHash),
		Value:    value,
		Path:     OAuthCallbackPath,
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	if parsed, err := url.Parse(redirect); err == nil {
		if parsed.Path != "" {
			cookie.Path = parsed.Path
		}
		cookie.Secure = parsed.Scheme == "https"
	}
	return cookie
}

// oauthNonceCookieName is the cookie a state's nonce travels in. It is made
// from the nonce's hash, which the state already carries in the clear, so the
// name reveals nothing the URL does not.
func oauthNonceCookieName(nonceHash string) string {
	if len(nonceHash) > 16 {
		nonceHash = nonceHash[:16]
	}
	return oauthNonceCookiePrefix + nonceHash
}

// connectAuthorizeURL is the consent URL of a provider-fixed type: Reddit's
// for the Reddit type, Slack's for the Slack type, Supabase's for the Supabase
// type, the Microsoft tenant's for a Microsoft type, Google's otherwise.
func connectAuthorizeURL(typeID string, fields map[string]string, clientID, redirect, scope, state, challenge string) string {
	if credentials.IsRedditOAuth(typeID) {
		return credentials.RedditAuthorizeURL(clientID, redirect, scope, state)
	}
	if credentials.IsSlackOAuth(typeID) {
		return credentials.SlackAuthorizeURL(clientID, redirect, scope, credentials.SlackUserScope(fields), state)
	}
	if credentials.IsSupabaseOAuth(typeID) {
		return credentials.SupabaseAuthorizeURL(clientID, redirect, state, challenge)
	}
	if credentials.IsMicrosoftOAuth(typeID) {
		tenant, _ := credentials.MicrosoftTenant(fields)
		return credentials.MicrosoftAuthorizeURL(tenant, clientID, redirect, scope, state, challenge)
	}
	return credentials.GoogleAuthorizeURL(clientID, redirect, scope, state, challenge)
}

// oauthClient is the OAuth client a credential connects through. A Microsoft
// credential names its own app registration and a valid tenant, a Reddit one
// its own web app, a Slack one its own Slack app and a Supabase one its own
// OAuth app; there is no platform client for any of them.
func (handler *Credentials) oauthClient(typeID string, fields map[string]string) (clientID, clientSecret string, err error) {
	if credentials.IsRedditOAuth(typeID) {
		clientID = strings.TrimSpace(fields["clientId"])
		clientSecret = strings.TrimSpace(fields["clientSecret"])
		if clientID == "" || clientSecret == "" {
			return "", "", fmt.Errorf("set the client id and secret of your Reddit web app on this credential")
		}
		return clientID, clientSecret, nil
	}
	if credentials.IsSlackOAuth(typeID) {
		clientID = strings.TrimSpace(fields["clientId"])
		clientSecret = strings.TrimSpace(fields["clientSecret"])
		if clientID == "" || clientSecret == "" {
			return "", "", fmt.Errorf("set the client id and secret of your Slack app on this credential")
		}
		return clientID, clientSecret, nil
	}
	if credentials.IsSupabaseOAuth(typeID) {
		clientID = strings.TrimSpace(fields["clientId"])
		clientSecret = strings.TrimSpace(fields["clientSecret"])
		if clientID == "" || clientSecret == "" {
			return "", "", fmt.Errorf("set the client id and secret of your Supabase OAuth app on this credential")
		}
		return clientID, clientSecret, nil
	}
	if !credentials.IsMicrosoftOAuth(typeID) {
		return handler.googleClient(typeID, fields)
	}
	clientID = strings.TrimSpace(fields["clientId"])
	clientSecret = strings.TrimSpace(fields["clientSecret"])
	if clientID == "" || clientSecret == "" {
		return "", "", fmt.Errorf("set the client id and secret of your Microsoft Entra app registration on this credential")
	}
	if _, valid := credentials.MicrosoftTenant(fields); !valid {
		return "", "", fmt.Errorf("the tenant must be common, organizations, consumers, a directory ID or a domain name")
	}
	return clientID, clientSecret, nil
}

// tokenURL is where a credential type's code is exchanged.
func (handler *Credentials) tokenURL(typeID string, fields map[string]string) string {
	if credentials.IsRedditOAuth(typeID) {
		if handler.redditTokenURL != "" {
			return handler.redditTokenURL
		}
		return credentials.RedditTokenURL
	}
	if credentials.IsSlackOAuth(typeID) {
		if handler.slackTokenURL != "" {
			return handler.slackTokenURL
		}
		return credentials.SlackTokenURL
	}
	if credentials.IsSupabaseOAuth(typeID) {
		if handler.supabaseTokenURL != "" {
			return handler.supabaseTokenURL
		}
		return credentials.SupabaseTokenURL
	}
	if credentials.IsMicrosoftOAuth(typeID) {
		tenant, _ := credentials.MicrosoftTenant(fields)
		if handler.microsoftTokenURL != nil {
			return handler.microsoftTokenURL(tenant)
		}
		return credentials.MicrosoftTokenURL(tenant)
	}
	return handler.oauthTokenURL
}

// WithMicrosoftIdentityURL replaces Microsoft Graph's /me call that names the
// connected account, for tests.
func (handler *Credentials) WithMicrosoftIdentityURL(endpoint string) *Credentials {
	handler.microsoftIdentityURL = endpoint
	return handler
}

// WithRedditEndpoints replaces Reddit's token endpoint and the call that
// names the connected account, for tests. Empty keeps Reddit's own.
func (handler *Credentials) WithRedditEndpoints(tokenURL, identityURL string) *Credentials {
	handler.redditTokenURL = tokenURL
	handler.redditIdentityURL = identityURL
	return handler
}

// WithSlackEndpoints replaces Slack's oauth.v2.access and the auth.test call
// that names the connected workspace, for tests. Empty keeps Slack's own.
func (handler *Credentials) WithSlackEndpoints(tokenURL, identityURL string) *Credentials {
	handler.slackTokenURL = tokenURL
	handler.slackIdentityURL = identityURL
	return handler
}

// WithSupabaseEndpoints replaces Supabase's token endpoint and the list of
// projects that names the connected organization, for tests. Empty keeps
// Supabase's own.
func (handler *Credentials) WithSupabaseEndpoints(tokenURL, identityURL string) *Credentials {
	handler.supabaseTokenURL = tokenURL
	handler.supabaseIdentityURL = identityURL
	return handler
}

// WithMicrosoftTokenURL replaces the Microsoft identity platform's token
// endpoint, for tests.
func (handler *Credentials) WithMicrosoftTokenURL(endpoint func(tenant string) string) *Credentials {
	handler.microsoftTokenURL = endpoint
	return handler
}

func (handler *Credentials) googleClient(typeID string, fields map[string]string) (clientID, clientSecret string, err error) {
	clientID = strings.TrimSpace(fields["clientId"])
	clientSecret = strings.TrimSpace(fields["clientSecret"])
	if clientID == "" {
		clientID = strings.TrimSpace(handler.googleClientID)
	}
	if clientSecret == "" {
		clientSecret = strings.TrimSpace(handler.googleClientSecret)
	}
	if clientID == "" || clientSecret == "" {
		return "", "", fmt.Errorf("set a Google Cloud client id and secret on this credential, or configure the platform client (KILASFLOW_GOOGLE_CLIENT_ID)")
	}
	_ = typeID
	return clientID, clientSecret, nil
}

// oauthRedirectURL is built on the same answer to "where is this instance?"
// that the embed origin check uses, so the two cannot drift apart. It keeps
// the public URL's path: Google compares the redirect URI byte for byte.
func (handler *Credentials) oauthRedirectURL(proto, host string, tls bool) string {
	return embed.SelfURL(handler.oauthPublicURL, proto, host, tls) + OAuthCallbackPath
}

func originOf(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

// OAuthCallback finishes the Connect popup, Google's or a generic OAuth2
// credential's. It is a plain HTTP handler because the browser lands here
// without an API credential.
func (handler *Credentials) OAuthCallback() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		query := r.URL.Query()
		if refusal := strings.TrimSpace(query.Get("error")); refusal != "" {
			// The popup closes itself, so the dialog that opened it has to be
			// told. The provider hands back the state with its refusal; one
			// that does not read names nobody to tell.
			origin := ""
			if state, err := credentials.ParseOAuthState(handler.oauthSigningKey, query.Get("state")); err == nil {
				origin = state.Origin
			}
			if refusal == "access_denied" {
				refusal = "the sign-in was cancelled, or this account may not use the app (access_denied)"
			}
			writeOAuthResult(w, false, refusal, origin)
			return
		}
		if len(handler.oauthSigningKey) == 0 || handler.store == nil {
			writeOAuthResult(w, false, "oauth is not configured on this instance", "")
			return
		}
		state, err := credentials.ParseOAuthState(handler.oauthSigningKey, query.Get("state"))
		if err != nil {
			writeOAuthResult(w, false, err.Error(), "")
			return
		}
		redirect := handler.oauthRedirectURL(r.Header.Get("X-Forwarded-Proto"), r.Host, r.TLS != nil)

		// The state is only good in the browser that started it. A state
		// arriving without its nonce is somebody else's authorize URL, opened
		// by a person who never pressed Connect — exactly the link an attacker
		// sends to have the victim's Google account stored in the attacker's
		// credential.
		cookieName := oauthNonceCookieName(state.NonceHash)
		nonce := ""
		if cookie, err := r.Cookie(cookieName); err == nil {
			nonce = cookie.Value
		}
		if !state.MatchesNonce(nonce) {
			writeOAuthResult(w, false, "this sign-in was not started in this browser: press Connect again from the credential", state.Origin)
			return
		}
		expired := oauthNonceCookie(redirect, state.NonceHash, "", -1)
		http.SetCookie(w, &expired)

		// Single use, recorded where every replica can see it. Checked before
		// the code is exchanged, so a replayed callback URL never reaches
		// Google, let alone overwrites the credential.
		first, err := handler.oauthLedger().ConsumeOnce(r.Context(), state.TenantID,
			idempotency.OneTimeKey(oauthStateOperation, state.NonceHash), time.Unix(state.Expiry, 0))
		if err != nil {
			slog.ErrorContext(r.Context(), "recording a used OAuth sign-in state", slog.Any("error", err))
			writeOAuthResult(w, false, "could not record this sign-in: press Connect again", state.Origin)
			return
		}
		if !first {
			writeOAuthResult(w, false, "this sign-in was already used: press Connect again", state.Origin)
			return
		}

		code := strings.TrimSpace(query.Get("code"))
		if code == "" {
			writeOAuthResult(w, false, "the provider did not return an authorization code", state.Origin)
			return
		}
		tenant := repository.TenantScope{ID: state.TenantID}
		// Read as stored, as StartOAuth reads it: the tokens are about to be
		// replaced, so a failing refresh of the old ones must not stop it.
		record, fields, held, err := handler.store.ResolveHeld(r.Context(), tenant, state.CredentialID)
		if err != nil {
			writeOAuthResult(w, false, "credential not found", state.Origin)
			return
		}
		// Before the code goes anywhere: somebody may have pointed the
		// credential at another server or at more hosts while the person was
		// signing in, and they signed in for what it was.
		if state.Target != credentials.OAuthTarget(handler.oauthSigningKey, record, fields) {
			writeOAuthResult(w, false, errChangedDuringSignIn.Error(), state.Origin)
			return
		}
		if credentials.IsOAuth2(record.Type) {
			handler.finishOAuth2(w, r, tenant, record, fields, held, state, redirect, code, nonce)
			return
		}
		clientID, clientSecret, err := handler.oauthClient(record.Type, fields)
		if err != nil {
			writeOAuthResult(w, false, err.Error(), state.Origin)
			return
		}
		var token map[string]string
		if credentials.IsRedditOAuth(record.Type) {
			// Reddit authenticates the client with HTTP Basic and was sent
			// no PKCE challenge, so it is given no verifier.
			token, err = credentials.ExchangeRedditCode(r.Context(), handler.oauthHTTP, handler.tokenURL(record.Type, fields), clientID, clientSecret, redirect, code)
		} else if credentials.IsSlackOAuth(record.Type) {
			// Slack was sent no PKCE challenge, so it is given no verifier;
			// the client secret authenticates the exchange.
			token, err = credentials.ExchangeSlackCode(r.Context(), handler.oauthHTTP, handler.tokenURL(record.Type, fields), clientID, clientSecret, redirect, code)
		} else if credentials.IsSupabaseOAuth(record.Type) {
			verifier := credentials.PKCEVerifier(handler.oauthSigningKey, nonce)
			token, err = credentials.ExchangeSupabaseCode(r.Context(), handler.oauthHTTP, handler.tokenURL(record.Type, fields), clientID, clientSecret, redirect, code, verifier)
		} else {
			verifier := credentials.PKCEVerifier(handler.oauthSigningKey, nonce)
			token, err = credentials.ExchangeGoogleCode(handler.oauthHTTP, handler.tokenURL(record.Type, fields), clientID, clientSecret, redirect, code, verifier)
		}
		if err != nil {
			writeOAuthResult(w, false, err.Error(), state.Origin)
			return
		}
		// Who signed in, asked with the token just issued and under the scopes
		// the credential already has. It is a label and nothing depends on
		// it, so a failed call does not fail the connection; it is always
		// written, empty included, so a reconnect as another account never
		// keeps the previous one's address.
		identityURL := handler.oauthIdentityURL
		if credentials.IsMicrosoftOAuth(record.Type) {
			identityURL = handler.microsoftIdentityURL
		}
		if credentials.IsRedditOAuth(record.Type) {
			identityURL = handler.redditIdentityURL
		}
		if credentials.IsSlackOAuth(record.Type) {
			identityURL = handler.slackIdentityURL
		}
		if credentials.IsSupabaseOAuth(record.Type) {
			identityURL = handler.supabaseIdentityURL
		}
		account, err := credentials.FetchOAuthAccount(r.Context(), handler.oauthHTTP, record.Type, identityURL, token["access_token"])
		if err != nil {
			slog.WarnContext(r.Context(), "reading the connected account failed",
				slog.String("credential", record.ID), slog.String("error", err.Error()))
		}
		token[credentials.GoogleAccountField] = account
		if credentials.IsMicrosoftOAuth(record.Type) {
			// Microsoft's answer leaves offline_access out of the scope it
			// names, and a reconnect that asked for what was recorded would
			// then get no refresh token. What was asked for is recorded.
			token["scope"] = credentials.ConnectScope(record.Type, fields)
		}
		// A sign-in that issued no refresh token keeps the stored one only
		// when it is known to be the same account's (Google issues one only on
		// the first consent). Kept for another account, the next refresh
		// would silently switch the credential back to the old one.
		// Slack's exchange writes every token field, empty ones included, so
		// nothing of an earlier sign-in survives it and nothing is orphaned.
		// Supabase's account is an organization, which two people can share, so
		// it never says the stored token is the same sign-in's.
		orphaned := false
		if !credentials.IsSlackOAuth(record.Type) && strings.TrimSpace(token["refresh_token"]) == "" && strings.TrimSpace(fields["refresh_token"]) != "" &&
			(credentials.IsSupabaseOAuth(record.Type) || !credentials.SameOAuthAccount(fields[credentials.GoogleAccountField], account)) {
			token["refresh_token"] = ""
			orphaned = true
		}
		// Only what the provider returned is written: the store merges it over
		// the stored payload, so a client secret held as an ext:// reference
		// stays a reference instead of being sealed as the value it resolved to.
		if err := handler.storeSignIn(r.Context(), tenant, state.CredentialID, held, token); err != nil {
			writeOAuthResult(w, false, err.Error(), state.Origin)
			return
		}
		if orphaned {
			writeOAuthResult(w, false, "signed in, but no refresh token was issued for this account, so the credential cannot stay connected "+
				"and the previous account's sign-in was removed: grant offline access and press Connect again", state.Origin)
			return
		}
		handler.audit(r.Context(), tenant, record, repository.CredentialEventConnected, state.NonceHash,
			handler.connectStartedBy(r.Context(), tenant, state))
		handler.repaired(r.Context(), tenant)
		writeOAuthResult(w, true, "", state.Origin)
	})
}

// finishOAuth2 is the callback's second half for a generic OAuth2 credential:
// the code is exchanged at the credential's own token endpoint, under the
// egress policy's check and through the policy-bound client, and only what the
// endpoint answered is written over the stored payload.
//
// The credential is read again here rather than trusted from the start: a
// grant changed to client credentials since Connect was pressed has nobody to
// sign in, and its token endpoint may have moved. No account label is fetched,
// because a generic provider has no identity call this server knows.
func (handler *Credentials) finishOAuth2(w http.ResponseWriter, r *http.Request, tenant repository.TenantScope, record credentials.Record, fields map[string]string, held repository.HeldCredential, state credentials.OAuthState, redirect, code, nonce string) {
	if !credentials.UsesConnect(record.Type, fields) {
		writeOAuthResult(w, false, "this OAuth2 credential no longer signs in with Connect", state.Origin)
		return
	}
	client, err := credentials.OAuth2ClientFrom(fields)
	if err != nil {
		writeOAuthResult(w, false, err.Error(), state.Origin)
		return
	}
	verifier := credentials.PKCEVerifier(handler.oauthSigningKey, nonce)
	token, err := credentials.ExchangeOAuth2Code(r.Context(), handler.oauthHTTP, handler.policy.CheckURL, client, redirect, code, verifier)
	if err != nil {
		writeOAuthResult(w, false, err.Error(), state.Origin)
		return
	}
	// The rule the Google and Microsoft types follow: a sign-in that issued
	// no refresh token keeps the stored one only when it is known to be the
	// same account's. A generic provider has no identity call, so that is
	// never known, and the stored one is dropped; kept, the next refresh
	// could silently switch the credential back to whoever signed in before.
	// The connection still succeeds, since a provider need not issue refresh
	// tokens at all and the new access token works until it expires.
	if strings.TrimSpace(token["refresh_token"]) == "" && strings.TrimSpace(fields["refresh_token"]) != "" {
		token["refresh_token"] = ""
	}
	if err := handler.storeSignIn(r.Context(), tenant, state.CredentialID, held, token); err != nil {
		writeOAuthResult(w, false, err.Error(), state.Origin)
		return
	}
	handler.audit(r.Context(), tenant, record, repository.CredentialEventConnected, state.NonceHash,
		handler.connectStartedBy(r.Context(), tenant, state))
	handler.repaired(r.Context(), tenant)
	writeOAuthResult(w, true, "", state.Origin)
}

var errChangedDuringSignIn = errors.New("the credential was changed while you were signing in: press Connect again")

// storeSignIn stores what a finished sign-in was given. Its error is for the
// person who signed in, and says nothing about the server.
func (handler *Credentials) storeSignIn(ctx context.Context, tenant repository.TenantScope, credentialID string, held repository.HeldCredential, token map[string]string) error {
	_, err := handler.store.UpdateConnectedTokens(ctx, tenant, credentialID, held, token)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, repository.ErrCredentialReplaced):
		return errChangedDuringSignIn
	}
	slog.ErrorContext(ctx, "storing a finished sign-in failed", slog.String("credential", credentialID), slog.String("error", err.Error()))
	return errors.New("could not store the token")
}

// connectStartedBy is the actor who started the Connect a callback finishes:
// the connect-started event of this credential with the state's nonce hash.
// Nobody is the answer when that event is missing, which only happens when
// recording it failed.
func (handler *Credentials) connectStartedBy(ctx context.Context, tenant repository.TenantScope, state credentials.OAuthState) repository.Actor {
	started, found, err := handler.store.FindCredentialEvent(ctx, tenant, state.CredentialID,
		repository.CredentialEventConnectStarted, state.NonceHash)
	if err != nil {
		slog.ErrorContext(ctx, "reading who started a Google sign-in failed", slog.String("error", err.Error()))
		return repository.Actor{}
	}
	if !found {
		return repository.Actor{}
	}
	return started.Actor
}

func writeOAuthResult(w http.ResponseWriter, ok bool, detail, origin string) {
	payload, _ := json.Marshal(map[string]any{
		"source": "kilasflow-oauth",
		"ok":     ok,
		"error":  detail,
	})
	script := "window.close();"
	if origin != "" {
		script = `if (window.opener) { window.opener.postMessage(payload, ` + jsonString(origin) + `); }` + script
	}
	body := `<!DOCTYPE html><html><head><meta charset="utf-8"><title>KilasFlow</title></head><body>` +
		`<p>` + html.EscapeString(oauthResultText(ok, detail)) + `</p>` +
		`<script>` +
		`const payload = ` + string(payload) + `;` +
		script +
		`</script></body></html>`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

func oauthResultText(ok bool, detail string) string {
	if ok {
		return "Connected. You can close this window."
	}
	if strings.TrimSpace(detail) == "" {
		return "Authorization failed. You can close this window."
	}
	return "Authorization failed: " + detail
}

func jsonString(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(encoded)
}

// WithOAuthIdentityURL overrides the Google call that names the connected
// account. Empty, as in production, means the call each type declares.
func (handler *Credentials) WithOAuthIdentityURL(endpoint string) *Credentials {
	handler.oauthIdentityURL = endpoint
	return handler
}

// WithOAuthStateLedger sets where used Connect states are recorded. The server
// binary passes the database-backed one, because any replica may serve a
// callback; without one, states are remembered in this process only.
func (handler *Credentials) WithOAuthStateLedger(ledger OAuthStateLedger) *Credentials {
	handler.oauthStates = ledger
	return handler
}

func (handler *Credentials) oauthLedger() OAuthStateLedger {
	handler.oauthStatesOnce.Do(func() {
		if handler.oauthStates == nil {
			handler.oauthStates = &memoryOAuthLedger{}
		}
	})
	return handler.oauthStates
}
