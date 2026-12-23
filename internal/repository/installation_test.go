package repository_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
)

// eachInstallationDatabase runs a test on a new SQLite database and on a new
// PostgreSQL one. The PostgreSQL one is a database of its own: what these tests
// write is about the whole server, and other packages share the configured one.
func eachInstallationDatabase(t *testing.T, test func(t *testing.T, open func() *repository.GORMAuthStore)) {
	eachInstallationDatabaseOpened(t, nil, test)
}

// eachInstallationDatabaseOpened also shows a test each connection it opens.
func eachInstallationDatabaseOpened(t *testing.T, opened func(*database.DB), test func(t *testing.T, open func() *repository.GORMAuthStore)) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	opener := func(t *testing.T, cfg config.Database) func() *repository.GORMAuthStore {
		return func() *repository.GORMAuthStore {
			db, err := database.Open(context.Background(), cfg, quiet)
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			t.Cleanup(func() { _ = db.Close() })
			if err := database.Migrate(db, quiet); err != nil {
				t.Fatalf("Migrate() error = %v", err)
			}
			if opened != nil {
				opened(db)
			}
			return repository.NewAuthStore(db.DB)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		test(t, opener(t, config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}))
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("KILASFLOW_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set KILASFLOW_TEST_POSTGRES_DSN to run against PostgreSQL")
		}
		admin, err := database.Open(context.Background(), config.Database{Driver: "postgres", DSN: dsn}, quiet)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		t.Cleanup(func() { _ = admin.Close() })
		name := fmt.Sprintf("kf_installation_%d", os.Getpid())
		admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatalf("CREATE DATABASE error = %v", err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
		own, err := url.Parse(dsn)
		if err != nil {
			t.Fatal(err)
		}
		own.Path = "/" + name
		test(t, opener(t, config.Database{Driver: "postgres", DSN: own.String()}))
	})
}

func ownerNamed(email string) repository.NewOwner {
	return repository.NewOwner{Tenant: repository.TenantScope{ID: repository.DefaultTenantID}, Email: email, PasswordHash: "hash"}
}

func accounts(t *testing.T, store *repository.GORMAuthStore) int64 {
	t.Helper()
	count, err := store.CountUsers(t.Context())
	if err != nil {
		t.Fatalf("CountUsers() error = %v", err)
	}
	return count
}

func signInState(t *testing.T, store *repository.GORMAuthStore) repository.Installation {
	t.Helper()
	state, err := store.ReadInstallation(t.Context())
	if err != nil {
		t.Fatalf("ReadInstallation() error = %v", err)
	}
	return state
}

// Many claims at once, through two servers' connections: one owner, and
// everybody else is told that there is one.
func TestAServerIsClaimedExactlyOnce(t *testing.T) {
	eachInstallationDatabase(t, func(t *testing.T, open func() *repository.GORMAuthStore) {
		stores := []*repository.GORMAuthStore{open(), open()}
		if _, err := stores[0].EnsureSetupCode(t.Context(), "CODE"); err != nil {
			t.Fatal(err)
		}
		const claims = 24
		results := make([]error, claims)
		start := make(chan struct{})
		var racers sync.WaitGroup
		for index := range claims {
			racers.Go(func() {
				<-start
				_, results[index] = stores[index%2].ClaimServer(context.Background(), ownerNamed(fmt.Sprintf("racer-%d@example.com", index)))
			})
		}
		close(start)
		racers.Wait()
		won := 0
		for index, err := range results {
			switch {
			case err == nil:
				won++
			case !errors.Is(err, repository.ErrOwnerExists):
				t.Errorf("claim %d: error = %v, want ErrOwnerExists", index, err)
			}
		}
		if count := accounts(t, stores[0]); won != 1 || count != 1 {
			t.Errorf("%d claims won and %d accounts exist, want one of each", won, count)
		}
		if state := signInState(t, stores[1]); state.SignIn != repository.SignInRequired || state.SetupCode != "" {
			t.Errorf("after the claim the state is %+v, want required and no code", state)
		}
		if code, err := stores[1].EnsureSetupCode(t.Context(), "ANOTHER"); code != "" || err != nil {
			t.Errorf("a server with an owner stored a new setup code: %q, %v", code, err)
		}
	})
}

// Two servers with the same bootstrap settings start together.
func TestTheFirstAccountIsCreatedOnce(t *testing.T) {
	eachInstallationDatabase(t, func(t *testing.T, open func() *repository.GORMAuthStore) {
		stores := []*repository.GORMAuthStore{open(), open()}
		var starters sync.WaitGroup
		results := make([]error, 8)
		for index := range results {
			starters.Go(func() {
				_, results[index] = stores[index%2].CreateFirstAccount(context.Background(), ownerNamed("ops@example.com"), true)
			})
		}
		starters.Wait()
		won := 0
		for index, err := range results {
			if err == nil {
				won++
			} else if !errors.Is(err, repository.ErrOwnerExists) {
				t.Errorf("starter %d: error = %v, want ErrOwnerExists", index, err)
			}
		}
		if won != 1 || accounts(t, stores[0]) != 1 {
			t.Errorf("%d starters created the account, want 1", won)
		}
	})
}

// A claim that fails halfway leaves the server claimable, not owned by nobody.
func TestAFailedClaimChangesNothing(t *testing.T) {
	runsWithoutSignIn := func(db *database.DB) {
		if err := db.Exec("UPDATE installations SET sign_in = 'open'").Error; err != nil {
			t.Fatal(err)
		}
	}
	eachInstallationDatabaseOpened(t, runsWithoutSignIn, func(t *testing.T, open func() *repository.GORMAuthStore) {
		store := open()
		tenant := repository.TenantScope{ID: repository.DefaultTenantID}
		existing, err := store.CreateUser(t.Context(), tenant, "taken@example.com", "", "hash")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.ClaimServer(t.Context(), ownerNamed("Taken@Example.com")); !errors.Is(err, repository.ErrAlreadyExists) {
			t.Errorf("ClaimServer() with a taken address: error = %v, want ErrAlreadyExists", err)
		}
		nobody := ownerNamed("new@example.com")
		nobody.Tenant.ID = "no-such-tenant"
		if _, err := store.ClaimServer(t.Context(), nobody); err == nil {
			t.Error("ClaimServer() for a tenant that does not exist succeeded")
		}
		if err := store.ClaimServerAs(t.Context(), tenant, "usr_nobody"); !errors.Is(err, repository.ErrNotFound) {
			t.Errorf("ClaimServerAs() for an unknown account: error = %v, want ErrNotFound", err)
		}
		if state := signInState(t, store); state.SignIn != repository.SignInOpen {
			t.Fatalf("after failed claims the state is %q, want open", state.SignIn)
		}
		if err := store.ClaimServerAs(t.Context(), tenant, existing.ID); err != nil {
			t.Errorf("ClaimServerAs() error = %v", err)
		}
		if err := store.ClaimServerAs(t.Context(), tenant, existing.ID); !errors.Is(err, repository.ErrOwnerExists) {
			t.Errorf("a second ClaimServerAs(): error = %v, want ErrOwnerExists", err)
		}
	})
}

// Replicas that start together print one code and sign with one key, and a
// restart keeps both.
func TestReplicasShareTheCodeAndTheKey(t *testing.T) {
	eachInstallationDatabase(t, func(t *testing.T, open func() *repository.GORMAuthStore) {
		stores := []*repository.GORMAuthStore{open(), open()}
		codes, keys := make([]string, 10), make([]string, 10)
		var replicas sync.WaitGroup
		for index := range codes {
			replicas.Go(func() {
				var err error
				if codes[index], err = stores[index%2].EnsureSetupCode(context.Background(), fmt.Sprint("CODE-", index)); err != nil {
					t.Errorf("EnsureSetupCode() error = %v", err)
				}
				if keys[index], err = stores[index%2].EnsureSessionKey(context.Background(), fmt.Sprint("KEY-", index)); err != nil {
					t.Errorf("EnsureSessionKey() error = %v", err)
				}
			})
		}
		replicas.Wait()
		for index := range codes {
			if codes[index] == "" || codes[index] != codes[0] || keys[index] == "" || keys[index] != keys[0] {
				t.Fatalf("replicas disagree: codes %v, keys %v", codes, keys)
			}
		}
	})
}

// An operator who gives a new server accounts through the API has taken it.
func TestAnAccountMadeByTheOperatorClosesTheSetup(t *testing.T) {
	eachInstallationDatabase(t, func(t *testing.T, open func() *repository.GORMAuthStore) {
		store := open()
		if state := signInState(t, store); state.InUse() || time.Since(state.CreatedAt).Abs() > time.Minute {
			t.Errorf("a new server is %+v, want one made just now that nobody used", state)
		}
		if err := store.MarkUsed(t.Context()); err != nil {
			t.Fatal(err)
		}
		if state := signInState(t, store); !state.InUse() || state.SignIn != repository.SignInSetup {
			t.Errorf("a used server without an owner is %+v", state)
		}
		if _, err := store.CreateUser(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, "bob@example.com", "", "hash"); err != nil {
			t.Fatal(err)
		}
		if state := signInState(t, store); state.SignIn != repository.SignInRequired || !state.Used {
			t.Errorf("a used server with an owner is %+v, want its use remembered", state)
		}
		if _, err := store.ClaimServer(t.Context(), ownerNamed("stranger@example.com")); !errors.Is(err, repository.ErrOwnerExists) {
			t.Errorf("ClaimServer() after the operator made an account: error = %v, want ErrOwnerExists", err)
		}
	})
}

// A database from before the installation was recorded does not say whether its
// server always asked for a sign-in. A new one's tenants are no older than it.
func TestAnUpgradedDatabaseIsToldFromANewOne(t *testing.T) {
	var opened *database.DB
	eachInstallationDatabaseOpened(t, func(db *database.DB) { opened = db }, func(t *testing.T, open func() *repository.GORMAuthStore) {
		store := open()
		older := func(want bool, when string) {
			t.Helper()
			if got, err := store.OlderThanSignIn(t.Context()); got != want || err != nil {
				t.Errorf("%s: %v, %v, want %v", when, got, err, want)
			}
		}
		older(false, "a new database")
		made := signInState(t, store).CreatedAt
		tenant := func(id string, at time.Time) {
			t.Helper()
			if err := opened.Exec("UPDATE tenants SET created_at = ? WHERE id = ?", at, id).Error; err != nil {
				t.Fatal(err)
			}
		}
		if _, err := store.EnsureTenant(t.Context(), repository.OperatorTenantID, "operator"); err != nil {
			t.Fatal(err)
		}
		tenant(repository.OperatorTenantID, made.Add(-time.Hour))
		older(false, "a new server whose clock is behind its database's")
		tenant(repository.DefaultTenantID, made.Add(-30*time.Second))
		older(false, "slow first migrations")
		tenant(repository.DefaultTenantID, made.Add(-time.Hour))
		older(true, "a database from an hour before")
		if err := opened.Exec("DELETE FROM tenants WHERE id = ?", repository.DefaultTenantID).Error; err != nil {
			t.Fatal(err)
		}
		older(false, "without the default tenant")
	})
}
