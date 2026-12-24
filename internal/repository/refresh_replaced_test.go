package repository_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kilaslab/kilas-flow/internal/credentials"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// A person can finish Connect while a run's refresh is still waiting for the
// provider. The refresh used to write its answer over whatever the row held by
// then, so the sign-in that had just finished was gone, or was left half of
// one account and half of another.

// renewingProvider is a token endpoint that has during run before it answers,
// for each request, with a rotated pair.
type renewingProvider struct {
	server   *httptest.Server
	requests atomic.Int32
	clients  []string
}

func newRenewingProvider(t *testing.T, during func(request int)) *renewingProvider {
	t.Helper()
	provider := &renewingProvider{}
	provider.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := int(provider.requests.Add(1))
		_ = r.ParseForm()
		client, _, basic := r.BasicAuth()
		if !basic {
			client = r.Form.Get("client_id")
		}
		provider.clients = append(provider.clients, client)
		during(count)
		kind := "Bearer"
		switch refreshToken := r.Form.Get("refresh_token"); {
		case strings.HasPrefix(refreshToken, "xoxe-user"):
			kind = "user"
		case strings.HasPrefix(refreshToken, "xoxe-bot"):
			kind = "bot"
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"ok":true,"access_token":"renewed-access-%d","refresh_token":"renewed-refresh-%d","expires_in":3600,"token_type":%q}`, count, count, kind)
	}))
	t.Cleanup(provider.server.Close)
	return provider
}

func (provider *renewingProvider) store(inner repository.CredentialRepository, db *gorm.DB) repository.CredentialRepository {
	store := repository.NewRefreshingCredentialStore(inner, provider.server.Client(), provider.server.URL, "", "",
		repository.WithRenewalLease(repository.NewIdempotencyStore(db)))
	refreshing := store.(*repository.RefreshingCredentialStore)
	refreshing.MicrosoftTokenURL = func(string) string { return provider.server.URL }
	refreshing.RedditTokenURL = provider.server.URL
	refreshing.SlackTokenURL = provider.server.URL
	refreshing.SupabaseTokenURL = provider.server.URL
	return store
}

func inOneHour() string { return time.Now().UTC().Add(time.Hour).Format(time.RFC3339) }
func anHourAgo() string { return time.Now().UTC().Add(-time.Hour).Format(time.RFC3339) }

// refreshed is one kind of credential whose token is due, and the fields a
// finished Connect stores in it.
type refreshed struct {
	name      string
	record    credentials.Record
	connected map[string]string
}

func refreshedCredentials(tokenURL string) []refreshed {
	due := func(extra map[string]string) map[string]string {
		fields := map[string]string{
			"clientId": "app", "clientSecret": "app-secret",
			"access_token": "old-access", "refresh_token": "old-refresh", "expiry": anHourAgo(),
		}
		for key, value := range extra {
			fields[key] = value
		}
		return fields
	}
	connected := map[string]string{"access_token": "connected-access", "refresh_token": "connected-refresh", "expiry": inOneHour()}
	return []refreshed{
		{"google", credentials.Record{Type: credentials.GoogleDriveOAuthType, Fields: due(nil), AllowedDomains: credentials.GoogleDefaultDomains}, connected},
		{"microsoft", credentials.Record{Type: credentials.MicrosoftOutlookOAuthType, Fields: due(map[string]string{"tenantId": "organizations"}), AllowedDomains: credentials.MicrosoftDefaultDomains}, connected},
		{"reddit", credentials.Record{Type: credentials.RedditOAuthType, Fields: due(nil), AllowedDomains: credentials.RedditDefaultDomains}, connected},
		{"supabase", credentials.Record{Type: credentials.SupabaseOAuthType, Fields: due(nil), AllowedDomains: credentials.SupabaseDefaultDomains}, connected},
		{"slack", credentials.Record{Type: credentials.SlackOAuthType, Fields: due(map[string]string{"refresh_token": "xoxe-bot-old"}), AllowedDomains: []string{"slack.com"}}, connected},
		{"slack without rotation from now on", credentials.Record{Type: credentials.SlackOAuthType, Fields: due(map[string]string{"refresh_token": "xoxe-bot-old"}), AllowedDomains: []string{"slack.com"}},
			map[string]string{"access_token": "connected-access", "refresh_token": "", "expiry": ""}},
		{"oauth2", credentials.Record{Type: credentials.OAuth2Type, Fields: due(map[string]string{
			"authUrl": "https://id.example.test/authorize", "accessTokenUrl": tokenURL,
		}), AllowedDomains: []string{"api.example.com"}}, connected},
		{"oauth2 without a refresh token from now on", credentials.Record{Type: credentials.OAuth2Type, Fields: due(map[string]string{
			"authUrl": "https://id.example.test/authorize", "accessTokenUrl": tokenURL,
		}), AllowedDomains: []string{"api.example.com"}},
			map[string]string{"access_token": "connected-access", "refresh_token": "", "expiry": ""}},
	}
}

func TestAConnectFinishedDuringARefreshIsKept(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope) {
		var during func()
		provider := newRenewingProvider(t, func(int) { during() })
		for _, test := range refreshedCredentials(provider.server.URL) {
			t.Run(test.name, func(t *testing.T) {
				provider.requests.Store(0)
				test.record.Name = test.name
				created, err := inner.Create(t.Context(), tenant, test.record)
				if err != nil {
					t.Fatalf("Create() error = %v", err)
				}
				during = func() {
					// As the callback stores it.
					if _, err := inner.Update(t.Context(), tenant, created.ID, credentials.Record{
						Name: test.name, Type: test.record.Type, Fields: test.connected, AllowedDomains: test.record.AllowedDomains,
					}); err != nil {
						t.Errorf("Connect could not store its tokens: %v", err)
					}
				}
				_, used, err := provider.store(inner, db).Resolve(t.Context(), tenant, created.ID)
				if err != nil {
					t.Fatalf("Resolve() error = %v", err)
				}
				_, stored, err := inner.Resolve(t.Context(), tenant, created.ID)
				if err != nil {
					t.Fatalf("reading the row: %v", err)
				}
				for key, want := range test.connected {
					if stored[key] != want {
						t.Errorf("stored %s = %q, want %q from the sign-in that finished", key, stored[key], want)
					}
					if used[key] != want {
						t.Errorf("the run was given %s = %q, want %q from the sign-in that finished", key, used[key], want)
					}
				}
				if got := provider.requests.Load(); got != 1 {
					t.Errorf("token requests = %d, want 1", got)
				}
			})
		}
	})
}

// Slack gives a credential two sign-ins' worth of tokens. A Connect replaces
// both, and the refresh of either is dropped with it.
func TestAConnectFinishedDuringASlackUserTokenRefreshIsKept(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope) {
		created, err := inner.Create(t.Context(), tenant, credentials.Record{
			Name: "Slack", Type: credentials.SlackOAuthType, AllowedDomains: []string{"slack.com"},
			Fields: map[string]string{
				"clientId": "app", "clientSecret": "app-secret", "access_token": "xoxb-kept",
				"user_access_token": "xoxp-old", "user_refresh_token": "xoxe-user-old", "user_expiry": anHourAgo(),
			},
		})
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		provider := newRenewingProvider(t, func(int) {
			if _, err := inner.Update(t.Context(), tenant, created.ID, credentials.Record{Name: "Slack", Fields: map[string]string{
				"access_token": "xoxb-connected", "user_access_token": "xoxp-connected", "user_refresh_token": "xoxe-user-connected", "user_expiry": inOneHour(),
			}}); err != nil {
				t.Errorf("Connect could not store its tokens: %v", err)
			}
		})
		_, used, err := provider.store(inner, db).Resolve(t.Context(), tenant, created.ID)
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		_, stored, _ := inner.Resolve(t.Context(), tenant, created.ID)
		for _, fields := range []map[string]string{used, stored} {
			if fields["user_access_token"] != "xoxp-connected" || fields["user_refresh_token"] != "xoxe-user-connected" || fields["access_token"] != "xoxb-connected" {
				t.Fatalf("tokens = %q, want those of the sign-in that finished", fields)
			}
		}
	})
}

// Google issues a refresh token on the first consent only, so a Connect as the
// same account keeps the stored one. Microsoft does the same when it sends
// none, and has retired that token by answering the refresh: its successor
// still has to be stored, or the credential is left with a dead one.
func TestARefreshIsStoredWhenConnectKeptItsRefreshToken(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope) {
		created := seedOutlook(t, inner, tenant)
		provider := newRenewingProvider(t, func(int) {
			if _, err := inner.Update(t.Context(), tenant, created.ID, credentials.Record{Name: "Outlook", Fields: map[string]string{
				"access_token": "connected-access", "expiry": inOneHour(), "account": "person@example.com",
			}}); err != nil {
				t.Errorf("Connect could not store its tokens: %v", err)
			}
		})
		if _, _, err := provider.store(inner, db).Resolve(t.Context(), tenant, created.ID); err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		_, stored, err := inner.Resolve(t.Context(), tenant, created.ID)
		if err != nil || stored["refresh_token"] != "renewed-refresh-1" || stored["access_token"] != "renewed-access-1" || stored["account"] != "person@example.com" {
			t.Fatalf("stored = %q, %v; want the renewed pair beside the account Connect recorded", stored, err)
		}
	})
}

// A refresh writes tokens only: what somebody edited meanwhile stays.
func TestARefreshKeepsAnEditMadeMeanwhile(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope) {
		created := seedOutlook(t, inner, tenant)
		provider := newRenewingProvider(t, func(int) {
			if _, err := inner.Update(t.Context(), tenant, created.ID, credentials.Record{
				Name: "Sales mailbox", AllowedDomains: []string{"graph.microsoft.com"}, Fields: map[string]string{"clientSecret": "rotated-secret"},
			}); err != nil {
				t.Errorf("Update() error = %v", err)
			}
		})
		record, _, err := provider.store(inner, db).Resolve(t.Context(), tenant, created.ID)
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		if record.Name != "Sales mailbox" || !slices.Equal(record.AllowedDomains, []string{"graph.microsoft.com"}) {
			t.Fatalf("record = %q %v, want the edited name and scope", record.Name, record.AllowedDomains)
		}
		_, stored, err := inner.Resolve(t.Context(), tenant, created.ID)
		if err != nil || stored["refresh_token"] != "renewed-refresh-1" || stored["clientSecret"] != "rotated-secret" {
			t.Fatalf("stored = %q, %v; want the renewed token and the edited secret", stored, err)
		}
	})
}

// A client-credentials token has no refresh token to tell it by. One that was
// fetched for the client that was just replaced is not stored for the new one.
func TestAClientCredentialsTokenOfAReplacedClientIsNotStored(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope) {
		var id string
		provider := newRenewingProvider(t, func(request int) {
			if request > 1 {
				return
			}
			if _, err := inner.Update(t.Context(), tenant, id, credentials.Record{Name: "Machine", Fields: map[string]string{
				"clientId": "second", "clientSecret": "second-secret",
			}}); err != nil {
				t.Errorf("Update() error = %v", err)
			}
		})
		created, err := inner.Create(t.Context(), tenant, credentials.Record{
			Name: "Machine", Type: credentials.OAuth2Type, AllowedDomains: []string{"api.example.com"},
			Fields: map[string]string{
				"grantType": credentials.OAuth2GrantClientCredentials, "accessTokenUrl": provider.server.URL,
				"clientId": "first", "clientSecret": "first-secret",
			},
		})
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		id = created.ID
		_, used, err := provider.store(inner, db).Resolve(t.Context(), tenant, id)
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		if used["access_token"] != "renewed-access-2" || !slices.Equal(provider.clients, []string{"first", "second"}) {
			t.Fatalf("token = %q asked for by %v, want the second client's", used["access_token"], provider.clients)
		}
	})
}

// A credential that is connected again on every request ends the run with an
// error that says so. It is not asked about forever.
func TestARefreshGivesUpWhenTheCredentialKeepsBeingReplaced(t *testing.T) {
	t.Parallel()
	inner, db := leasedStore(t)
	tenant := repository.TenantScope{ID: "default"}
	created := seedOutlook(t, inner, tenant)
	provider := newRenewingProvider(t, func(request int) {
		if _, err := inner.Update(t.Context(), tenant, created.ID, credentials.Record{Name: "Outlook", Fields: map[string]string{
			"access_token": "short-lived", "refresh_token": fmt.Sprintf("connected-refresh-%d", request), "expiry": anHourAgo(),
		}}); err != nil {
			t.Errorf("Update() error = %v", err)
		}
	})
	_, _, err := provider.store(inner, db).Resolve(t.Context(), tenant, created.ID)
	if err == nil || !strings.Contains(err.Error(), "connected again or changed") {
		t.Fatalf("Resolve() error = %v, want one that says the credential was replaced", err)
	}
	if got := provider.requests.Load(); got != 4 {
		t.Fatalf("token requests = %d, want 4", got)
	}
}

// The other way round: an edit read the row, and a refresh stored its rotated
// token before the edit was written. The edit used to put the retired token
// back.
func TestAnEditKeepsATokenStoredWhileItWasMade(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope) {
		created := seedOutlook(t, inner, tenant)
		_, held, err := inner.Resolve(t.Context(), tenant, created.ID)
		if err != nil {
			t.Fatalf("Resolve() error = %v", err)
		}
		renewals := 0
		repository.SetCredentialUpdateHook(inner, func() {
			if renewals++; renewals > 1 {
				return
			}
			if _, stored, err := inner.UpdateRenewedTokens(t.Context(), tenant, created.ID, held, map[string]string{
				"access_token": "renewed-access", "refresh_token": "renewed-refresh", "expiry": inOneHour(),
			}); err != nil || !stored {
				t.Errorf("UpdateRenewedTokens() = %v, %v", stored, err)
			}
		})
		updated, err := inner.Update(t.Context(), tenant, created.ID, credentials.Record{Name: "Renamed"})
		if err != nil || updated.Name != "Renamed" {
			t.Fatalf("Update() = %q, %v", updated.Name, err)
		}
		_, stored, err := inner.Resolve(t.Context(), tenant, created.ID)
		if err != nil || stored["refresh_token"] != "renewed-refresh" || stored["access_token"] != "renewed-access" {
			t.Fatalf("stored = %q, %v; want the token stored meanwhile", stored, err)
		}
	})
}

// An update of a credential that is deleted before it is written used to
// insert the row again, secrets included.
func TestAnUpdateDoesNotBringBackADeletedCredential(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, inner repository.CredentialRepository, db *gorm.DB, tenant repository.TenantScope) {
		created := seedOutlook(t, inner, tenant)
		repository.SetCredentialUpdateHook(inner, func() {
			if err := inner.Delete(t.Context(), tenant, created.ID); err != nil {
				t.Errorf("Delete() error = %v", err)
			}
		})
		if _, err := inner.Update(t.Context(), tenant, created.ID, credentials.Record{Name: "Renamed"}); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("Update() error = %v, want not found", err)
		}
		if _, err := inner.Get(context.Background(), tenant, created.ID); !errors.Is(err, repository.ErrNotFound) {
			t.Fatalf("Get() error = %v, want the credential to stay deleted", err)
		}
	})
}
