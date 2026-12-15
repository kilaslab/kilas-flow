package repository

import (
	"context"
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
	locks    sync.Map
	// MicrosoftTokenURL replaces the Microsoft identity platform's token
	// endpoint in tests; nil in production.
	MicrosoftTokenURL func(tenant string) string
}

// RefreshOption configures a RefreshingCredentialStore.
type RefreshOption func(*RefreshingCredentialStore)

// WithTokenURLPolicy checks a generic OAuth2 credential's token endpoint
// against the egress policy before a token request is sent to it: the scheme
// and the instance's host allowlist, on top of the private-address rule the
// policy-bound client applies when it dials.
func WithTokenURLPolicy(policy safehttp.Policy) RefreshOption {
	return func(store *RefreshingCredentialStore) { store.checkURL = policy.CheckURL }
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
// row again under it, so concurrent runs fetch one token between them.
//
// An error names the credential and what to do, never a token, the secret or
// the token endpoint's body: RequestOAuth2Token keeps all three out of its own.
func (store *RefreshingCredentialStore) renewOAuth2(ctx context.Context, tenant TenantScope, credentialID string) (credentials.Record, map[string]string, error) {
	lock := store.lockFor(credentialID)
	lock.Lock()
	defer lock.Unlock()

	record, fields, err := store.CredentialRepository.Resolve(ctx, tenant, credentialID)
	if err != nil {
		return credentials.Record{}, nil, err
	}
	if !credentials.OAuth2NeedsToken(fields, time.Now().UTC()) {
		return record, fields, nil
	}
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

func (store *RefreshingCredentialStore) lockFor(credentialID string) *sync.Mutex {
	actual, _ := store.locks.LoadOrStore(credentialID, &sync.Mutex{})
	return actual.(*sync.Mutex)
}
