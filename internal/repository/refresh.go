package repository

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// RefreshingCredentialStore refreshes Google and Microsoft OAuth access tokens on Resolve
// when they are close to expiry. List and Get never see plaintext and never
// refresh.
type RefreshingCredentialStore struct {
	CredentialRepository
	client               *http.Client
	tokenURL             string
	platformClientID     string
	platformClientSecret string
	locks                sync.Map
	// MicrosoftTokenURL replaces the Microsoft identity platform's token
	// endpoint in tests; nil in production.
	MicrosoftTokenURL func(tenant string) string
}

// NewRefreshingCredentialStore wraps an inner store. A nil inner is returned
// unchanged so composition can skip wrapping when credential storage is off.
// platformClientID and platformClientSecret are used when the credential
// itself has no Google Cloud client (the n8n Cloud / KilasFlow platform app).
func NewRefreshingCredentialStore(inner CredentialRepository, client *http.Client, tokenURL, platformClientID, platformClientSecret string) CredentialRepository {
	if inner == nil {
		return nil
	}
	return &RefreshingCredentialStore{
		CredentialRepository: inner, client: client, tokenURL: tokenURL,
		platformClientID: platformClientID, platformClientSecret: platformClientSecret,
	}
}

// Resolve decrypts the payload and, for Google OAuth types, refreshes the
// access token when it is within two minutes of expiry.
func (store *RefreshingCredentialStore) Resolve(ctx context.Context, tenant TenantScope, credentialID string) (credentials.Record, map[string]string, error) {
	record, fields, err := store.CredentialRepository.Resolve(ctx, tenant, credentialID)
	if err != nil {
		return credentials.Record{}, nil, err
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

func (store *RefreshingCredentialStore) lockFor(credentialID string) *sync.Mutex {
	actual, _ := store.locks.LoadOrStore(credentialID, &sync.Mutex{})
	return actual.(*sync.Mutex)
}
