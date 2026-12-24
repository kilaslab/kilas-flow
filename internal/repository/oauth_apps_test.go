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
	first := pairOf(name+"-1", now)
	first.FamilyHash = name + "-family"
	if err := store.UseCode(ctx, grant, first); err != nil {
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

		// An app that refreshes for months leaves a few rows and not thousands,
		// and one of its last few tokens is still known when it turns up again.
		grant = connectedApp(t, store, tenant.ID, user.ID, version, "d", clock)
		for turn := 1; turn <= 20; turn++ {
			clock = clock.Add(30 * time.Minute)
			token, _, err := store.FindToken(ctx, fmt.Sprintf("d-%d-refresh", turn))
			if err != nil {
				t.Fatal(err)
			}
			if err := store.Refresh(ctx, grant, token, pairOf(fmt.Sprintf("d-%d", turn+1), clock), 30*time.Second); err != nil {
				t.Fatal(err)
			}
		}
		var left int64
		db.Table("oauth_tokens").Where("grant_id = ?", grant.ID).Count(&left)
		// The newest pair, five used refresh tokens, and the access token of half
		// an hour ago.
		if left != 8 {
			t.Errorf("%d tokens are left after 20 refreshes, want 8", left)
		}
		used, _, err := store.FindToken(ctx, "d-16-refresh")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Refresh(ctx, grant, used, pairOf("d-x", clock), 30*time.Second); !errors.Is(err, repository.ErrOAuthReused) {
			t.Errorf("a refresh token used five times ago = %v", err)
		}

		// One used before those has no row any more, and is known by its family.
		grant = connectedApp(t, store, tenant.ID, user.ID, version, "f", clock)
		bystander := connectedApp(t, store, tenant.ID, user.ID, version, "g", clock)
		for turn := 1; turn <= 7; turn++ {
			clock = clock.Add(time.Minute)
			token, _, err := store.FindRefresh(ctx, fmt.Sprintf("f-%d-refresh", turn), "f-family")
			if err != nil || token.Generation != int64(turn) {
				t.Fatalf("FindRefresh() of turn %d = %+v, %v", turn, token, err)
			}
			if err := store.Refresh(ctx, grant, token, pairOf(fmt.Sprintf("f-%d", turn+1), clock), 30*time.Second); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := store.FindToken(ctx, "f-1-refresh"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("the first refresh token still has a row: %v", err)
		}
		if _, _, err := store.FindRefresh(ctx, "f-1-refresh", "nobody's-family"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("a refresh token of a family nobody has = %v", err)
		}
		newest, current, err := store.FindRefresh(ctx, "f-8-refresh", "f-family")
		if err != nil || store.Stands(ctx, current) != nil || current.Reused(newest, clock, 30*time.Second) {
			t.Errorf("the newest refresh token = %+v, %v", newest, err)
		}
		before, _, err := store.FindRefresh(ctx, "f-7-refresh", "f-family")
		if err != nil || current.Reused(before, clock.Add(29*time.Second), 30*time.Second) || !current.Reused(before, clock.Add(30*time.Second), 30*time.Second) {
			t.Errorf("the refresh token before the newest = %+v, %v", before, err)
		}
		first, found, err := store.FindRefresh(ctx, "f-1-refresh", "f-family")
		if err != nil || found.ID != grant.ID || !found.Reused(first, clock, 30*time.Second) {
			t.Fatalf("the first refresh token = %+v, %+v, %v", first, found, err)
		}
		if err := store.Refresh(ctx, found, first, pairOf("f-x", clock), 30*time.Second); !errors.Is(err, repository.ErrOAuthReused) {
			t.Errorf("a refresh token used seven times ago = %v", err)
		}
		if _, ended, _ := store.FindToken(ctx, "f-8-access"); !errors.Is(store.Stands(ctx, ended), auth.ErrUnauthenticated) || ended.Reused(first, clock, 30*time.Second) {
			t.Error("the grant stands after its first refresh token was used twice")
		}
		if _, other, err := store.FindToken(ctx, "g-1-access"); err != nil || other.ID != bystander.ID || store.Stands(ctx, other) != nil {
			t.Errorf("another grant of the account ended with it: %v", err)
		}

		// Disabling an account, or changing its password, ends what it allowed for
		// good, and neither lets an app in with what a session of before says.
		for name, change := range map[string]func() error{
			"disabled": func() error {
				if _, err := accounts.SetUserDisabled(ctx, tenant, user.ID, true); err != nil {
					return err
				}
				if err := allowOne(store, tenant.ID, user.ID, version, "late", clock); !errors.Is(err, auth.ErrUnauthenticated) {
					t.Errorf("a disabled account let an app in: %v", err)
				}
				_, err := accounts.SetUserDisabled(ctx, tenant, user.ID, false)
				return err
			},
			"password": func() error {
				if _, err := accounts.SetUserPassword(ctx, tenant, user.ID, "another"); err != nil {
					return err
				}
				if err := allowOne(store, tenant.ID, user.ID, version, "later", clock); !errors.Is(err, auth.ErrUnauthenticated) {
					t.Errorf("a session of the old password let an app in: %v", err)
				}
				_, err := accounts.SetUserPassword(ctx, tenant, user.ID, "hash")
				return err
			},
		} {
			connectedApp(t, store, tenant.ID, user.ID, version, name, clock)
			if err := change(); err != nil {
				t.Fatal(err)
			}
			if _, ended, err := store.FindToken(ctx, name+"-1-access"); err != nil || !errors.Is(store.Stands(ctx, ended), auth.ErrUnauthenticated) {
				t.Errorf("%s: the grant stands when the account is as it was again (%v)", name, err)
			}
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

// allowOne lets an app in, and returns what came of it.
func allowOne(store *repository.GORMOAuthStore, tenant, user, version, name string, now time.Time) error {
	ctx := context.Background()
	if err := store.SaveRequest(ctx, repository.OAuthRequest{
		IDHash: name + "-request", ClientID: name, Scopes: []embed.Scope{embed.ScopeRead}, ExpiresAt: now.Add(time.Minute),
	}); err != nil {
		return err
	}
	return store.AnswerRequest(ctx, name+"-request", &repository.OAuthGrant{
		TenantID: tenant, UserID: user, UserVersion: version, ClientID: name, Scopes: []embed.Scope{embed.ScopeRead},
		CodeHash: name + "-code", CodeExpiresAt: now.Add(time.Minute),
	})
}

// Registering is open to strangers, so a flood of them must neither fill the
// database nor keep the next app out. Nor must a workspace that lets in one app
// after another: those it disconnected give way.
func TestAFloodOfAppsMakesRoomForTheNext(t *testing.T) {
	db := openPrefixedSQLite(t, "kflow_")
	ctx := context.Background()
	clock := time.Now().UTC()
	store := repository.NewOAuthStore(db.DB).WithClock(func() time.Time { return clock })
	accounts := repository.NewAuthStore(db.DB)
	if _, err := accounts.EnsureTenant(ctx, "acme", "acme"); err != nil {
		t.Fatal(err)
	}
	user, err := accounts.CreateUser(ctx, repository.TenantScope{ID: "acme"}, "owner@acme.example", "Owner", "hash")
	if err != nil {
		t.Fatal(err)
	}
	register := func() repository.OAuthClient {
		t.Helper()
		clock = clock.Add(time.Millisecond)
		client, err := store.CreateClient(ctx, repository.OAuthClient{Name: "x", RedirectURIs: []string{"https://x.example/"}})
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	exists := func(client string) bool {
		t.Helper()
		_, err := store.GetClient(ctx, client)
		if err != nil && !errors.Is(err, repository.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	held := func(match string) (count int64) {
		t.Helper()
		if err := db.Table("kflow_oauth_clients").Where(match).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		return count
	}

	// The oldest approved one of all, and in use.
	connected := register()
	if err := allowOne(store, "acme", user.ID, auth.UserVersion("hash", false), connected.ID, clock); err != nil {
		t.Fatal(err)
	}
	grant, err := store.GrantByCode(ctx, connected.ID+"-code")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UseCode(ctx, grant, pairOf("c", clock)); err != nil {
		t.Fatal(err)
	}

	first := register()
	for range 1005 {
		register()
	}
	last := register()
	if waiting := held("approved_at IS NULL"); waiting != 1000 {
		t.Errorf("%d apps nobody let in are kept, want 1000", waiting)
	}
	if exists(first.ID) || !exists(last.ID) || !exists(connected.ID) {
		t.Errorf("kept: the first %t, the last %t, the connected one %t", exists(first.ID), exists(last.ID), exists(connected.ID))
	}

	// 10,005 that were let in once and are no longer connected.
	if err := db.Exec(`WITH RECURSIVE more(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM more WHERE n < 10005)
		INSERT INTO kflow_oauth_clients (id, name, redirect_uris, created_at, approved_at)
		SELECT 'idle-' || n, 'x', '[]', ?, datetime(?, '+' || n || ' seconds') FROM more`, clock, clock.Format("2006-01-02 15:04:05")).Error; err != nil {
		t.Fatal(err)
	}
	next := register()
	if approved := held("approved_at IS NOT NULL"); approved != 10_000 {
		t.Errorf("%d apps somebody let in are kept, want 10000", approved)
	}
	if !exists(next.ID) || !exists(connected.ID) || exists("idle-1") || !exists("idle-10005") {
		t.Errorf("kept: the next %t, the connected one %t, the oldest idle one %t, the newest %t",
			exists(next.ID), exists(connected.ID), exists("idle-1"), exists("idle-10005"))
	}
}

func TestAConnectedAppKeepsItsRegistration(t *testing.T) {
	eachDriver(t, func(t *testing.T, db *database.DB) {
		ctx := context.Background()
		tenant := repository.TenantScope{ID: "drv-oauth-c"}
		clock := time.Now().UTC()
		store := repository.NewOAuthStore(db.DB).WithClock(func() time.Time { return clock })
		accounts := repository.NewAuthStore(db.DB)
		t.Cleanup(func() {
			_, _ = repository.NewTenantPurger(db.DB).PurgeIdentity(ctx, tenant)
			db.Exec("DELETE FROM oauth_clients")
		})
		if _, err := accounts.EnsureTenant(ctx, tenant.ID, tenant.ID); err != nil {
			t.Fatal(err)
		}
		user, err := accounts.CreateUser(ctx, tenant, "owner@drv-oauth-c.example", "Owner", "hash")
		if err != nil {
			t.Fatal(err)
		}
		client, err := store.CreateClient(ctx, repository.OAuthClient{Name: "x", RedirectURIs: []string{"https://x.example/"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := allowOne(store, tenant.ID, user.ID, auth.UserVersion("hash", false), client.ID, clock); err != nil {
			t.Fatal(err)
		}
		grant, err := store.GrantByCode(ctx, client.ID+"-code")
		if err != nil {
			t.Fatal(err)
		}
		pair := pairOf("e", clock)
		pair.RefreshExpires = clock.Add(200 * 24 * time.Hour)
		if err := store.UseCode(ctx, grant, pair); err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct {
			after time.Duration
			kept  bool
		}{{190 * 24 * time.Hour, true}, {20 * 24 * time.Hour, false}} {
			clock = clock.Add(step.after)
			if _, err := store.Prune(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := store.GetClient(ctx, client.ID); (err == nil) != step.kept {
				t.Errorf("after another %s: %v, want kept %t", step.after, err, step.kept)
			}
		}
	})
}

// Whoever asks without end pushes out their own requests, and nobody else's.
func TestAFloodOfRequestsPushesOutItsOwn(t *testing.T) {
	const claude = "https://claude.example/client.json"
	for name, flood := range map[string]func(index int) (client, askedBy string){
		"one address with an app of its own":  func(int) (string, string) { return "app_flood", "address:203.0.113.9" },
		"one address in the name of Claude":   func(int) (string, string) { return claude, "address:203.0.113.9" },
		"one address with an app each time":   func(index int) (string, string) { return fmt.Sprintf("app_%d", index), "address:203.0.113.9" },
		"many addresses with one app":         func(index int) (string, string) { return "app_flood", fmt.Sprintf("address:%d", index) },
		"the proxy's address, with one app":   func(int) (string, string) { return "app_flood", "address:10.0.0.1" },
		"somebody signed in, behind the same": func(int) (string, string) { return claude, "account:usr_flood" },
	} {
		t.Run(name, func(t *testing.T) {
			eachDriver(t, func(t *testing.T, db *database.DB) {
				ctx := context.Background()
				db.Exec("DELETE FROM oauth_requests")
				t.Cleanup(func() { db.Exec("DELETE FROM oauth_requests") })
				clock := time.Now().UTC()
				store := repository.NewOAuthStore(db.DB).WithClock(func() time.Time { return clock })
				save := func(id, client, askedBy string) {
					t.Helper()
					clock = clock.Add(time.Millisecond)
					if err := store.SaveRequest(ctx, repository.OAuthRequest{
						IDHash: id, ClientID: client, AskedBy: askedBy, Scopes: []embed.Scope{embed.ScopeRead}, ExpiresAt: clock.Add(10 * time.Minute),
					}); err != nil {
						t.Fatal(err)
					}
				}
				others := []string{}
				for index := range 40 {
					id := fmt.Sprintf("other-%d", index)
					askedBy := "address:10.0.0.1"
					if index%2 == 0 {
						askedBy = fmt.Sprintf("address:198.51.100.%d", index)
					}
					save(id, claude, askedBy)
					others = append(others, id)
				}
				for index := range 1100 {
					client, askedBy := flood(index)
					save(fmt.Sprintf("flood-%d", index), client, askedBy)
				}
				for _, id := range others {
					if _, err := store.GetRequest(ctx, id); err != nil {
						t.Errorf("%s = %v", id, err)
					}
				}
				if _, err := store.GetRequest(ctx, "flood-1099"); err != nil {
					t.Errorf("the newest = %v", err)
				}
				var held int64
				db.Table("oauth_requests").Count(&held)
				if held != 1000 {
					t.Errorf("%d requests wait, want 1000", held)
				}
			})
		})
	}
}
