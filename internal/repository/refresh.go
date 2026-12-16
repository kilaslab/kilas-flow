package repository

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/safehttp"
)

// RefreshingCredentialStore refreshes OAuth access tokens on Resolve when they
// are close to expiry: a Google or Microsoft credential's, and a generic OAuth2
// credential's, whose client-credentials grant also fetches its first token
// here. List and Get never see plaintext and never refresh.
type RefreshingCredentialStore struct {
	CredentialRepository
	client               *http.Client
	tokenURL             string
	platformClientID     string
	platformClientSecret string
	// checkURL is the egress policy's pre-flight check, applied to a generic
	// OAuth2 credential's token endpoint before its secret is sent there. The
	// client's own dial guard applies either way.
	checkURL func(*url.URL) error
	// locks serialise renewals of one credential within this process. leases,
	// when set, does it across every process sharing the database: see
	// WithRenewalLease.
	locks  sync.Map
	leases RenewalLeases
	// leaseTTL and leasePoll are oAuth2RenewalLeaseTTL and
	// oAuth2RenewalLeasePoll; a test shortens them.
	leaseTTL  time.Duration
	leasePoll time.Duration
	// claimHook, when set by a test, runs between reading the row and
	// claiming the lease on its refresh token.
	claimHook func()
	// MicrosoftTokenURL replaces the Microsoft identity platform's token
	// endpoint in tests; nil in production.
	MicrosoftTokenURL func(tenant string) string
}

// RenewalLeases is the cross-process claim a refresh is made under: the
// durable one-time keys of the idempotency table, whose unique index decides
// between two replicas that claim one key together and whose expiry frees a
// claim whose holder died. IdempotencyRepository satisfies it.
type RenewalLeases interface {
	Claim(context.Context, IdempotencyClaim) (IdempotencyClaimResult, error)
	Release(ctx context.Context, tenant TenantScope, key, token string) error
}

const (
	// oAuth2RenewalLeaseTTL is how long a claim to spend one refresh token
	// holds before another process may take it over. It is well beyond the
	// longest a renewal can take — the token request's own 30-second timeout
	// and the write that stores its answer — so a takeover only ever follows a
	// holder that died, and it leaves a minute and a half for clock skew
	// between replicas, which compare the expiry against their own clocks.
	oAuth2RenewalLeaseTTL = 2 * time.Minute
	// oAuth2RenewalLeasePoll is how often a process that found the refresh
	// token claimed elsewhere reads the credential again for the new token.
	oAuth2RenewalLeasePoll = 200 * time.Millisecond
	// oAuth2RenewalOperation marks a lease row in the idempotency table.
	oAuth2RenewalOperation = "oauth2-refresh"
)

// RefreshOption configures a RefreshingCredentialStore.
type RefreshOption func(*RefreshingCredentialStore)

// WithTokenURLPolicy checks a generic OAuth2 credential's token endpoint
// against the egress policy before a token request is sent to it: the scheme
// and the instance's host allowlist, on top of the private-address rule the
// policy-bound client applies when it dials.
func WithTokenURLPolicy(policy safehttp.Policy) RefreshOption {
	return func(store *RefreshingCredentialStore) { store.checkURL = policy.CheckURL }
}

// WithRenewalLease makes a generic OAuth2 refresh spend its refresh token
// under a claim every process sharing the database sees, not only this
// process's lock.
//
// A provider that rotates refresh tokens retires the old one the moment it
// answers, and some (those with reuse detection) revoke the whole grant when
// the retired one is presented again. Two replicas whose runs found the same
// token expired would each send the same refresh token, and one of them —
// or both — would leave the credential holding a token nobody accepts. Under
// the lease one replica refreshes; the other waits for the row to change and
// uses the token the first stored. Without this option the guard is per
// process, which is exact for SQLite (one process owns the file) and not for
// replicas over PostgreSQL.
func WithRenewalLease(leases RenewalLeases) RefreshOption {
	return func(store *RefreshingCredentialStore) { store.leases = leases }
}

// NewRefreshingCredentialStore wraps an inner store. A nil inner is returned
// unchanged so composition can skip wrapping when credential storage is off.
// platformClientID and platformClientSecret are used when the credential
// itself has no Google Cloud client (the n8n Cloud / KilasFlow platform app).
func NewRefreshingCredentialStore(inner CredentialRepository, client *http.Client, tokenURL, platformClientID, platformClientSecret string, options ...RefreshOption) CredentialRepository {
	if inner == nil {
		return nil
	}
	store := &RefreshingCredentialStore{
		CredentialRepository: inner, client: client, tokenURL: tokenURL,
		platformClientID: platformClientID, platformClientSecret: platformClientSecret,
		leaseTTL: oAuth2RenewalLeaseTTL, leasePoll: oAuth2RenewalLeasePoll,
	}
	for _, option := range options {
		option(store)
	}
	return store
}

type tokenRenewalSkipKey struct{}

// WithoutTokenRenewal marks a Resolve that reads a credential as it is stored,
// without refreshing or fetching its OAuth token first.
//
// It is for Connect. Connecting again is what a person does when a refresh
// token has been revoked, has expired or was rotated away, and a Resolve that
// refreshed first would answer Connect with that very failure — the credential
// could then only be reconnected by editing it until its tokens were cleared.
// Connect replaces the tokens anyway, so there is nothing to renew for it.
func WithoutTokenRenewal(ctx context.Context) context.Context {
	return context.WithValue(ctx, tokenRenewalSkipKey{}, true)
}

func skipsTokenRenewal(ctx context.Context) bool {
	skip, _ := ctx.Value(tokenRenewalSkipKey{}).(bool)
	return skip
}

// Resolve decrypts the payload and, for Google and Microsoft OAuth types,
// refreshes the access token when it is within two minutes of expiry; a
// generic OAuth2 credential is renewed by renewOAuth2. A context marked with
// WithoutTokenRenewal reads the payload as stored.
func (store *RefreshingCredentialStore) Resolve(ctx context.Context, tenant TenantScope, credentialID string) (credentials.Record, map[string]string, error) {
	record, fields, err := store.CredentialRepository.Resolve(ctx, tenant, credentialID)
	if err != nil {
		return credentials.Record{}, nil, err
	}
	if skipsTokenRenewal(ctx) {
		return record, fields, nil
	}
	if credentials.IsOAuth2(record.Type) {
		if !credentials.OAuth2NeedsToken(fields, time.Now().UTC()) {
			return record, fields, nil
		}
		return store.renewOAuth2(ctx, tenant, credentialID)
	}
	if !credentials.IsConnectOAuth(record.Type) || !credentials.TokenNeedsRefresh(fields, time.Now().UTC()) {
		return record, fields, nil
	}

	lock := store.lockFor(credentialID)
	lock.Lock()
	defer lock.Unlock()

	record, fields, err = store.CredentialRepository.Resolve(ctx, tenant, credentialID)
	if err != nil {
		return credentials.Record{}, nil, err
	}
	if !credentials.TokenNeedsRefresh(fields, time.Now().UTC()) {
		return record, fields, nil
	}

	clientID := strings.TrimSpace(fields["clientId"])
	clientSecret := strings.TrimSpace(fields["clientSecret"])
	tokenURL := store.tokenURL
	provider := "google"
	if credentials.IsMicrosoftOAuth(record.Type) {
		// A Microsoft credential always names its own app: there is no
		// platform client for it, and its token endpoint is its tenant's.
		provider = "microsoft"
		tenant, valid := credentials.MicrosoftTenant(fields)
		if !valid {
			return credentials.Record{}, nil, fmt.Errorf("microsoft credential %q names a tenant that is not one: fix it and connect it again", record.Name)
		}
		tokenURL = store.microsoftTokenURL(tenant)
	} else {
		if clientID == "" {
			clientID = strings.TrimSpace(store.platformClientID)
		}
		if clientSecret == "" {
			clientSecret = strings.TrimSpace(store.platformClientSecret)
		}
	}
	refreshToken := strings.TrimSpace(fields["refresh_token"])
	if clientID == "" || clientSecret == "" || refreshToken == "" {
		return credentials.Record{}, nil, fmt.Errorf("%s credential %q cannot refresh: connect it again", provider, record.Name)
	}
	if store.client == nil {
		return credentials.Record{}, nil, fmt.Errorf("oauth http client is not configured")
	}
	token, err := credentials.RefreshGoogleToken(store.client, tokenURL, clientID, clientSecret, refreshToken)
	if err != nil {
		return credentials.Record{}, nil, fmt.Errorf("refresh %s token: %w", provider, err)
	}
	if credentials.IsMicrosoftOAuth(record.Type) {
		// Microsoft's answer leaves offline_access out of the scope it names;
		// stored, it would make the next Connect ask for no refresh token. The
		// scope Connect recorded, the one it asked for, stays.
		delete(token, "scope")
	}
	merged := credentials.MergeGoogleToken(fields, token)
	// Only what Google returned is written. Update merges it over the stored
	// payload, so a field that holds an ext:// reference keeps the reference;
	// writing back the resolved map would seal the manager's plaintext into
	// the row in its place.
	updated, err := store.CredentialRepository.Update(ctx, tenant, credentialID, credentials.Record{
		Name: record.Name, Type: record.Type, Fields: token, AllowedDomains: record.AllowedDomains,
	})
	if err != nil {
		return credentials.Record{}, nil, fmt.Errorf("store refreshed google token: %w", err)
	}
	return updated, merged, nil
}

// microsoftTokenURL is a tenant's token endpoint, or the stand-in a test set.
func (store *RefreshingCredentialStore) microsoftTokenURL(tenant string) string {
	if store.MicrosoftTokenURL != nil {
		return store.MicrosoftTokenURL(tenant)
	}
	return credentials.MicrosoftTokenURL(tenant)
}

// renewOAuth2 fetches a generic OAuth2 credential's token: a refresh for an
// authorization-code or PKCE credential, a new client-credentials token for
// the machine-to-machine grant. It holds the credential's lock and reads the
// row again under it, so concurrent runs in this process fetch one token
// between them; a refresh also takes the cross-process lease, when there is
// one, so concurrent runs on other replicas do too (WithRenewalLease).
//
// An error names the credential and what to do, never a token, the secret or
// the token endpoint's body: RequestOAuth2Token keeps all three out of its own.
func (store *RefreshingCredentialStore) renewOAuth2(ctx context.Context, tenant TenantScope, credentialID string) (credentials.Record, map[string]string, error) {
	lock := store.lockFor(credentialID)
	lock.Lock()
	defer lock.Unlock()

	// A holder keeps a lease at most leaseTTL, after which it can be taken
	// over, so waiting past that and two polls means something other than one
	// renewal is going on: the run is told rather than held.
	waitUntil := time.Now().Add(store.leaseTTL + 2*store.leasePoll)
	for {
		record, fields, err := store.CredentialRepository.Resolve(ctx, tenant, credentialID)
		if err != nil {
			return credentials.Record{}, nil, err
		}
		if !credentials.OAuth2NeedsToken(fields, time.Now().UTC()) {
			return record, fields, nil
		}
		if credentials.OAuth2Grant(fields) == credentials.OAuth2GrantClientCredentials {
			// No lease: a client-credentials token spends nothing, so two
			// replicas fetching one each cost a token request, never the grant.
			return store.fetchOAuth2Token(ctx, tenant, credentialID, record, fields)
		}
		refreshToken := strings.TrimSpace(fields["refresh_token"])
		if refreshToken == "" {
			// Nothing to spend, so nothing to lease: this answers that the
			// credential has to be connected again.
			return store.fetchOAuth2Token(ctx, tenant, credentialID, record, fields)
		}
		if store.claimHook != nil {
			store.claimHook()
		}
		release, held, err := store.claimRefresh(ctx, tenant, credentialID, refreshToken)
		if err != nil {
			return credentials.Record{}, nil, fmt.Errorf("oauth2 credential %q: could not claim the token refresh: %w", record.Name, err)
		}
		if !held {
			// Another process is spending this refresh token. Its answer is
			// written to the row, and the next read here finds it.
			if time.Now().After(waitUntil) {
				return credentials.Record{}, nil, fmt.Errorf("oauth2 credential %q: another server has been refreshing its token for too long; try again", record.Name)
			}
			timer := time.NewTimer(store.leasePoll)
			select {
			case <-ctx.Done():
				timer.Stop()
				return credentials.Record{}, nil, ctx.Err()
			case <-timer.C:
			}
			continue
		}
		record, fields, done, err := store.refreshHeld(ctx, tenant, credentialID, refreshToken)
		release()
		if err != nil || done {
			return record, fields, err
		}
		// The refresh token was spent between the read above and the claim;
		// the row now holds its successor, or a token that needs nothing.
	}
}

// refreshHeld refreshes under a held lease. The row is read again first,
// because the lease covers one refresh token and the caller read the row
// before claiming it: another process may have spent that token in between,
// stored its successor and given its lease up. The successor is not this
// lease's to spend — a third process may hold the successor's lease — so done
// is false and the caller starts over, under the successor's own lease. A
// token that needs nothing any more is simply returned.
func (store *RefreshingCredentialStore) refreshHeld(ctx context.Context, tenant TenantScope, credentialID, refreshToken string) (credentials.Record, map[string]string, bool, error) {
	record, fields, err := store.CredentialRepository.Resolve(ctx, tenant, credentialID)
	if err != nil {
		return credentials.Record{}, nil, true, err
	}
	if !credentials.OAuth2NeedsToken(fields, time.Now().UTC()) {
		return record, fields, true, nil
	}
	if strings.TrimSpace(fields["refresh_token"]) != refreshToken ||
		credentials.OAuth2Grant(fields) == credentials.OAuth2GrantClientCredentials {
		return credentials.Record{}, nil, false, nil
	}
	record, fields, err = store.fetchOAuth2Token(ctx, tenant, credentialID, record, fields)
	return record, fields, true, err
}

// fetchOAuth2Token makes the one token request fields call for and stores its
// answer.
func (store *RefreshingCredentialStore) fetchOAuth2Token(ctx context.Context, tenant TenantScope, credentialID string, record credentials.Record, fields map[string]string) (credentials.Record, map[string]string, error) {
	if store.client == nil {
		return credentials.Record{}, nil, fmt.Errorf("oauth http client is not configured")
	}
	client, err := credentials.OAuth2ClientFrom(fields)
	if err != nil {
		return credentials.Record{}, nil, fmt.Errorf("oauth2 credential %q: %w", record.Name, err)
	}
	// The token request and the write that stores its answer are not
	// cancelled with the run that asked for them. A provider that rotates
	// refresh tokens has retired the old one the moment it answers, so a run
	// stopped between that answer and the write would leave the credential
	// holding a refresh token nobody accepts any more. The request keeps its
	// own timeout (oAuth2TokenTimeout), so this cannot hang.
	renewCtx := context.WithoutCancel(ctx)
	var token map[string]string
	if credentials.OAuth2Grant(fields) == credentials.OAuth2GrantClientCredentials {
		token, err = credentials.ClientCredentialsToken(renewCtx, store.client, store.checkURL, client, fields["scope"])
	} else {
		refreshToken := strings.TrimSpace(fields["refresh_token"])
		if refreshToken == "" {
			return credentials.Record{}, nil, fmt.Errorf("oauth2 credential %q cannot refresh: connect it again", record.Name)
		}
		token, err = credentials.RefreshOAuth2Token(renewCtx, store.client, store.checkURL, client, refreshToken)
	}
	if err != nil {
		return credentials.Record{}, nil, fmt.Errorf("oauth2 credential %q: %w", record.Name, err)
	}
	merged := credentials.MergeGoogleToken(fields, token)
	if token["expiry"] == "" {
		merged["expiry"] = ""
	}
	// Only what the token endpoint returned is written, for the reason the
	// Google path gives: Update merges it over the stored payload, so a field
	// holding an ext:// reference keeps the reference.
	updated, err := store.CredentialRepository.Update(renewCtx, tenant, credentialID, credentials.Record{
		Name: record.Name, Type: record.Type, Fields: token, AllowedDomains: record.AllowedDomains,
	})
	if err != nil {
		return credentials.Record{}, nil, fmt.Errorf("store the refreshed oauth2 token: %w", err)
	}
	return updated, merged, nil
}

// claimRefresh takes the cross-process lease on spending one refresh token of
// one credential, and returns the function that gives it up. With no leases
// configured it holds at once, and the process lock is the only guard.
//
// The key is a hash of the credential and the refresh token, so it names the
// one thing that may be done only once — spending that token — and the row
// never holds the token itself. It is released once the answer is stored, or
// the refresh failed; a holder that dies leaves it to expire after leaseTTL.
func (store *RefreshingCredentialStore) claimRefresh(ctx context.Context, tenant TenantScope, credentialID, refreshToken string) (func(), bool, error) {
	if store.leases == nil {
		return func() {}, true, nil
	}
	key := oAuth2RenewalKey(credentialID, refreshToken)
	keyHash := sha256.Sum256([]byte(key))
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, false, err
	}
	token := hex.EncodeToString(nonce)
	claim, err := store.leases.Claim(ctx, IdempotencyClaim{
		Tenant: tenant, Key: key, Operation: oAuth2RenewalOperation,
		RequestHash: hex.EncodeToString(keyHash[:]), Token: token,
		Now: time.Now().UTC(), InFlightUntil: time.Now().UTC().Add(store.leaseTTL),
	})
	if err != nil {
		return nil, false, err
	}
	if !claim.Acquired {
		return nil, false, nil
	}
	release := func() {
		// Given up even when the run that asked has been cancelled: a lease
		// left to expire holds every other replica's runs for its whole TTL.
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		// An error is not handed back: the run has its token, and a lease
		// that could not be given up expires by itself.
		_ = store.leases.Release(releaseCtx, tenant, key, token)
	}
	return release, true, nil
}

// oAuth2RenewalKey is the lease key for spending one refresh token of one
// credential: a hash, so the idempotency table never holds the token.
func oAuth2RenewalKey(credentialID, refreshToken string) string {
	sum := sha256.Sum256([]byte(credentialID + "\x00" + refreshToken))
	return oAuth2RenewalOperation + " " + hex.EncodeToString(sum[:])
}

func (store *RefreshingCredentialStore) lockFor(credentialID string) *sync.Mutex {
	actual, _ := store.locks.LoadOrStore(credentialID, &sync.Mutex{})
	return actual.(*sync.Mutex)
}
