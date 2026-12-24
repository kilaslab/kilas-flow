package repository_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/embed"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// connectedApp stores a grant with its first tokens, whose names begin with
// name.
func connectedApp(t *testing.T, store *repository.GORMOAuthStore, tenant, user, version, name string, now time.Time) repository.OAuthGrant {
	t.Helper()
	ctx := context.Background()
	if err := store.SaveRequest(ctx, repository.OAuthRequest{
		IDHash: name + "-request", ClientID: "app", ClientName: "Claude", RedirectURI: "https://claude.example/cb",
		Scopes: []embed.Scope{embed.ScopeRead}, ExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatalf("SaveRequest() error = %v", err)
	}
	if err := store.AnswerRequest(ctx, name+"-request", &repository.OAuthGrant{
		TenantID: tenant, UserID: user, UserVersion: version, ClientID: "app", ClientName: "Claude",
		RedirectURI: "https://claude.example/cb", Scopes: []embed.Scope{embed.ScopeRead, embed.ScopeWrite},
		CodeHash: name + "-code", CodeExpiresAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatalf("AnswerRequest() error = %v", err)
	}
	grant, err := store.GrantByCode(ctx, name+"-code")
	if err != nil {
		t.Fatalf("GrantByCode() error = %v", err)
	}
	if err := store.UseCode(ctx, grant, pairOf(name+"-1", now)); err != nil {
		t.Fatalf("UseCode() error = %v", err)
	}
	return grant
}

func pairOf(name string, now time.Time) repository.OAuthPair {
	return repository.OAuthPair{
		AccessHash: name + "-access", RefreshHash: name + "-refresh",
		AccessExpires: now.Add(time.Hour), RefreshExpires: now.Add(60 * 24 * time.Hour),
	}
}

func TestAConnectedAppOnEveryDatabase(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant, other := repository.TenantScope{ID: "drv-oauth-a"}, repository.TenantScope{ID: "drv-oauth-b"}
		accounts := repository.NewAuthStore(db.DB)
		clock := time.Now().UTC()
		store := repository.NewOAuthStore(db.DB).WithClock(func() time.Time { return clock })
		cleanUp := func() {
			for _, id := range []string{tenant.ID, other.ID} {
				if _, err := repository.NewTenantPurger(db.DB).PurgeIdentity(ctx, repository.TenantScope{ID: id}); err != nil {
					t.Errorf("clean up: %v", err)
				}
			}
			db.Exec("DELETE FROM oauth_requests")
			db.Exec("DELETE FROM oauth_clients")
		}
		cleanUp()
		t.Cleanup(cleanUp)
		for _, id := range []string{tenant.ID, other.ID} {
			if _, err := accounts.EnsureTenant(ctx, id, id); err != nil {
				t.Fatal(err)
			}
		}
		user, err := accounts.CreateUser(ctx, tenant, "owner@drv-oauth.example", "Owner", "hash")
		if err != nil {
			t.Fatal(err)
		}
		version := auth.UserVersion("hash", false)
		grant := connectedApp(t, store, tenant.ID, user.ID, version, "a", clock)

		token, found, err := store.FindToken(ctx, "a-1-refresh")
		if err != nil || found.ID != grant.ID || token.Kind != repository.OAuthRefresh || token.Generation != 1 {
			t.Fatalf("FindToken() = %+v, %+v, %v", token, found, err)
		}
		if err := store.Stands(ctx, found); err != nil {
			t.Errorf("Stands() = %v", err)
		}
		if err := store.AnswerRequest(ctx, "a-request", nil); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("a second answer = %v", err)
		}
		store.Touch(ctx, found)
		listed, err := store.ListGrants(ctx, tenant)
		if err != nil || len(listed) != 1 || listed[0].Email != user.Email || listed[0].LastUsedAt == nil || len(listed[0].Scopes) != 2 {
			t.Errorf("ListGrants() = %+v, %v", listed, err)
		}
		if err := store.EndGrant(ctx, other, grant.ID); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("another tenant ended it: %v", err)
		}

		// Any number of refreshes with one token at one moment leave it
		// standing: they are an app that asks again.
		var failed atomic.Int32
		var waiting sync.WaitGroup
		for index := range 6 {
			waiting.Go(func() {
				if err := store.Refresh(ctx, found, token, pairOf(fmt.Sprintf("a-2-%d", index), clock), 30*time.Second); err != nil {
					failed.Add(1)
				}
			})
		}
		waiting.Wait()
		if failed.Load() != 0 {
			t.Errorf("%d of 6 refreshes at once failed", failed.Load())
		}
		clock = clock.Add(31 * time.Second)
		if err := store.Refresh(ctx, found, token, pairOf("a-3", clock), 30*time.Second); !errors.Is(err, repository.ErrOAuthReused) {
			t.Errorf("a refresh token used before = %v", err)
		}
		if _, ended, _ := store.FindToken(ctx, "a-1-refresh"); !errors.Is(store.Stands(ctx, ended), auth.ErrUnauthenticated) {
			t.Error("the grant stands after its refresh token was used twice")
		}
		if listed, _ := store.ListGrants(ctx, tenant); len(listed) != 0 {
			t.Errorf("an ended grant is listed: %+v", listed)
		}

		// A code that two bring at once is a code that got out.
		grant = connectedApp(t, store, tenant.ID, user.ID, version, "b", clock)
		if err := store.UseCode(ctx, grant, pairOf("b-2", clock)); !errors.Is(err, repository.ErrOAuthReused) {
			t.Errorf("a code used twice = %v", err)
		}

		// What has run out goes, and what has not stays.
		grant = connectedApp(t, store, tenant.ID, user.ID, version, "c", clock)
		stranger, err := store.CreateClient(ctx, repository.OAuthClient{Name: "x", RedirectURIs: []string{"https://x.example/"}})
		if err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(23 * time.Hour)
		if _, err := store.Prune(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := store.GetClient(ctx, stranger.ID); err != nil {
			t.Errorf("an app was forgotten within a day: %v", err)
		}
		if _, _, err := store.FindToken(ctx, "c-1-access"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("an access token that ran out = %v", err)
		}
		if _, _, err := store.FindToken(ctx, "c-1-refresh"); err != nil {
			t.Errorf("a refresh token that didn't = %v", err)
		}
		if _, err := store.GrantByCode(ctx, "b-code"); err != nil {
			t.Errorf("an ended grant is forgotten too early: %v", err)
		}
		clock = clock.Add(2 * time.Hour)
		if _, err := store.Prune(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := store.GetClient(ctx, stranger.ID); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("an app nobody let in is kept: %v", err)
		}
		if _, err := store.GrantByCode(ctx, "b-code"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("an ended grant is kept: %v", err)
		}
		if err := store.EndGrant(ctx, tenant, grant.ID); err != nil {
			t.Errorf("EndGrant() = %v", err)
		}
	})
}

// Registering is open to strangers, so a flood of them must neither fill the
// database nor keep the next app out.
func TestAFloodOfAppsMakesRoomForTheNext(t *testing.T) {
	db := openPrefixedSQLite(t, "kflow_")
	ctx := context.Background()
	store := repository.NewOAuthStore(db.DB)
	register := func() repository.OAuthClient {
		t.Helper()
		client, err := store.CreateClient(ctx, repository.OAuthClient{Name: "x", RedirectURIs: []string{"https://x.example/"}})
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	approved := register()
	if err := db.Exec("UPDATE kflow_oauth_clients SET approved_at = created_at").Error; err != nil {
		t.Fatal(err)
	}
	first := register()
	for range 1005 {
		register()
	}
	last := register()
	var held int64
	db.Table("kflow_oauth_clients").Count(&held)
	if held != 1001 {
		t.Errorf("%d apps are kept, want 1000 and the approved one", held)
	}
	if _, err := store.GetClient(ctx, first.ID); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("the oldest = %v", err)
	}
	for name, client := range map[string]repository.OAuthClient{"approved": approved, "last": last} {
		if _, err := store.GetClient(ctx, client.ID); err != nil {
			t.Errorf("the %s one = %v", name, err)
		}
	}
}
