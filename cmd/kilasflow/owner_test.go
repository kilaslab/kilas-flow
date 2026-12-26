package main

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/auth"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/database"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

// ownerStore opens a migrated database in a sign-in state.
func ownerStore(t *testing.T, state repository.SignInState) *repository.GORMAuthStore {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := database.Open(t.Context(), config.Database{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "kilasflow.db")}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, quiet); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE installations SET sign_in = ?", string(state)).Error; err != nil {
		t.Fatal(err)
	}
	return repository.NewAuthStore(db.DB)
}

func stateOf(t *testing.T, store *repository.GORMAuthStore) repository.SignInState {
	t.Helper()
	state, err := store.ReadInstallation(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return state.SignIn
}

// What a server is after its first boot, by its settings and by what it was.
func TestBootSettlesWhoSignsIn(t *testing.T) {
	const passwordVariable, operatorVariable = "OWNER_TEST_PASSWORD", "OWNER_TEST_OPERATOR_KEY"
	for _, c := range []struct {
		name      string
		mode      config.AuthMode
		was       repository.SignInState
		bootstrap bool
		operator  bool
		account   bool // one exists before the boot
		usedKey   bool // one has signed a request in before the boot
		want      repository.SignInState
		accounts  int64
	}{
		{name: "a new server waits for its owner", mode: config.AuthAuto, was: repository.SignInSetup, want: repository.SignInSetup},
		{name: "a new server with bootstrap settings has one", mode: config.AuthAuto, was: repository.SignInSetup, bootstrap: true, want: repository.SignInRequired, accounts: 1},
		{name: "an operator key alone is no owner", mode: config.AuthAuto, was: repository.SignInSetup, operator: true, want: repository.SignInSetup},
		{name: "a used server stays open", mode: config.AuthAuto, was: repository.SignInOpen, want: repository.SignInOpen},
		{name: "a used server whose keys sign requests in has asked for a sign-in", mode: config.AuthAuto, was: repository.SignInOpen, usedKey: true, want: repository.SignInRequired},
		{name: "a new server keeps its setup page although a key was used", mode: config.AuthAuto, was: repository.SignInSetup, usedKey: true, want: repository.SignInSetup},
		{name: "switched on keeps its setup page although a key was used", mode: config.AuthOn, was: repository.SignInOpen, usedKey: true, want: repository.SignInOpen},
		{name: "switched off stays open although a key was used", mode: config.AuthOff, was: repository.SignInOpen, usedKey: true, want: repository.SignInOpen},
		{name: "a used server stays open with an account", mode: config.AuthAuto, was: repository.SignInOpen, account: true, want: repository.SignInOpen, accounts: 1},
		{name: "a used server stays open with bootstrap settings", mode: config.AuthAuto, was: repository.SignInOpen, bootstrap: true, want: repository.SignInOpen, accounts: 1},
		{name: "a new server with an account is somebody's", mode: config.AuthAuto, was: repository.SignInSetup, account: true, want: repository.SignInRequired, accounts: 1},
		{name: "switched on, with bootstrap settings", mode: config.AuthOn, was: repository.SignInOpen, bootstrap: true, want: repository.SignInRequired, accounts: 1},
		{name: "switched on, with only an operator key", mode: config.AuthOn, was: repository.SignInOpen, operator: true, want: repository.SignInRequired},
		{name: "switched on, with nobody", mode: config.AuthOn, was: repository.SignInSetup, want: repository.SignInSetup},
		{name: "switched off stays as it was", mode: config.AuthOff, was: repository.SignInOpen, account: true, want: repository.SignInOpen, accounts: 1},
		{name: "bootstrap settings add no second owner", mode: config.AuthOn, was: repository.SignInRequired, bootstrap: true, account: true, want: repository.SignInRequired, accounts: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := ownerStore(t, c.was)
			if c.account {
				if _, err := store.CreateUser(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, "before@example.com", "", "hash"); err != nil {
					t.Fatal(err)
				}
			}
			key, err := auth.MintKey()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.EnsureAPIKey(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, "script", key.Token); err != nil {
				t.Fatal(err)
			}
			if c.usedKey {
				if _, err := store.AuthenticateAPIKey(t.Context(), key.Token); err != nil {
					t.Fatal(err)
				}
			}
			cfg := config.Default().Auth
			cfg.Enabled, cfg.BootstrapPasswordEnv, cfg.OperatorKeyEnv = c.mode, passwordVariable, operatorVariable
			if c.bootstrap {
				cfg.BootstrapEmail = "ops@example.com"
				t.Setenv(passwordVariable, "correct horse")
			}
			if c.operator {
				key, err := auth.MintKey()
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv(operatorVariable, key.Token)
			}
			before, err := store.ReadInstallation(t.Context())
			if err != nil || before.InUse() != (c.was == repository.SignInOpen) {
				t.Fatalf("before the boot the server is %+v (%v)", before, err)
			}
			// Twice: a restart changes nothing.
			for range 2 {
				if err := bootstrapIdentity(t.Context(), cfg, store, slog.New(slog.DiscardHandler)); err != nil {
					t.Fatalf("bootstrapIdentity() error = %v", err)
				}
				if got := stateOf(t, store); got != c.want {
					t.Errorf("the server is %q, want %q", got, c.want)
				}
				if got, err := store.CountUsers(t.Context()); got != c.accounts || err != nil {
					t.Errorf("the server has %d accounts (%v), want %d", got, err, c.accounts)
				}
			}
		})
	}
}

// The settings make no owner the setup page would refuse, and say so.
func TestBootstrapSettingsAreHeldToTheSetupPagesRules(t *testing.T) {
	const variable = "KILASFLOW_TEST_WEAK_PASSWORD"
	for _, c := range []struct{ name, email, password, says string }{
		{"a short password", "ops@example.com", "short", "at least 8 characters"},
		{"not an address", "ops", "correct horse", "not an email address"},
		{"two addresses", "ops@example.com,me@example.com", "correct horse", "not an email address"},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := ownerStore(t, repository.SignInSetup)
			cfg := config.Default().Auth
			cfg.BootstrapEmail, cfg.BootstrapPasswordEnv = c.email, variable
			t.Setenv(variable, c.password)
			var logged bytes.Buffer
			if err := bootstrapIdentity(t.Context(), cfg, store, slog.New(slog.NewTextHandler(&logged, nil))); err != nil {
				t.Fatalf("bootstrapIdentity() error = %v", err)
			}
			if got, err := store.CountUsers(t.Context()); got != 0 || err != nil {
				t.Errorf("the server has %d accounts (%v), want none", got, err)
			}
			if stateOf(t, store) != repository.SignInSetup {
				t.Error("the server no longer waits for its owner")
			}
			if !strings.Contains(logged.String(), c.says) || c.password != "" && strings.Contains(logged.String(), c.password) {
				t.Errorf("the log says %q, want %q and never the password", logged.String(), c.says)
			}
		})
	}
}

// A server that ran with sign-in switched off is not a new one when the setting
// goes: what was built on it waits for its owner behind the code.
func TestAServerWithSignInSwitchedOffIsInUse(t *testing.T) {
	store := ownerStore(t, repository.SignInSetup)
	for _, mode := range []config.AuthMode{config.AuthOff, config.AuthAuto} {
		cfg := config.Default().Auth
		cfg.Enabled = mode
		if err := bootstrapIdentity(t.Context(), cfg, store, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		state, err := store.ReadInstallation(t.Context())
		if err != nil || state.SignIn != repository.SignInSetup || !state.InUse() {
			t.Errorf("under auth.enabled=%s the server is %+v (%v), want one in use without an owner", mode, state, err)
		}
	}
}

func TestTheSessionKeyOutlivesARestart(t *testing.T) {
	store := ownerStore(t, repository.SignInSetup)
	cfg := config.Auth{SigningKeyEnv: "OWNER_TEST_SIGNING_KEY"}
	key := func(derived []byte) string {
		t.Helper()
		found, err := sessionSigningKey(t.Context(), cfg, derived, store, slog.New(slog.DiscardHandler))
		if err != nil || len(found) < 32 {
			t.Fatalf("sessionSigningKey() = %d bytes, %v", len(found), err)
		}
		return string(found)
	}
	derived := bytes.Repeat([]byte{7}, 32)
	if key(derived) != string(derived) {
		t.Error("a key derived from the master key is not used")
	}
	stored := key(nil)
	if stored == string(derived) {
		t.Error("the key derived from the master key was written to the database")
	}
	if stored != key(nil) {
		t.Error("the made-up key changes with every start")
	}
	t.Setenv("OWNER_TEST_SIGNING_KEY", strings.Repeat("ab", 32))
	if own := key(derived); own == stored || own == string(derived) {
		t.Error("the operator's own key does not win")
	}
	t.Setenv("OWNER_TEST_SIGNING_KEY", "too short")
	if _, err := sessionSigningKey(t.Context(), cfg, derived, store, slog.New(slog.DiscardHandler)); err == nil {
		t.Error("a signing key that cannot be used was passed over in silence")
	}
}

func TestTheLogSaysWhatAVisitorWillMeet(t *testing.T) {
	for _, c := range []struct {
		name     string
		state    repository.SignInState
		mode     config.AuthMode
		format   string
		link     bool
		contains string
		account  bool
	}{
		{"new", repository.SignInSetup, config.AuthAuto, "text", true, "no owner yet", false},
		{"new, for a log collector", repository.SignInSetup, config.AuthAuto, "json", true, "no owner yet", false},
		{"open", repository.SignInOpen, config.AuthAuto, "text", true, "asks nobody to sign in", false},
		{"switched on over an open one", repository.SignInOpen, config.AuthOn, "text", true, "no owner yet", false},
		{"owned", repository.SignInRequired, config.AuthAuto, "text", false, "because it has accounts", true},
		{"closed, with nobody to sign in", repository.SignInRequired, config.AuthAuto, "text", false, "-create-owner", false},
		{"owned, and the setting says so", repository.SignInRequired, config.AuthOn, "text", false, "", true},
		{"switched off", repository.SignInSetup, config.AuthOff, "text", false, "unauthenticated", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := ownerStore(t, c.state)
			cfg := config.Default()
			cfg.Log.Format, cfg.Auth.Enabled = c.format, c.mode
			if c.account {
				if _, err := store.CreateUser(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, "ayu@example.com", "", "hash"); err != nil {
					t.Fatal(err)
				}
			}
			gate := signin.New(c.mode, store)
			var printed, logged bytes.Buffer
			for range 2 {
				if err := announceSignIn(t.Context(), cfg, gate, store, &printed, slog.New(slog.NewTextHandler(&logged, nil))); err != nil {
					t.Fatal(err)
				}
			}
			everything := printed.String() + logged.String()
			if !strings.Contains(everything, c.contains) || (c.contains == "" && everything != "") {
				t.Errorf("said %q, want %q", everything, c.contains)
			}
			state, _ := store.ReadInstallation(t.Context())
			link := "http://localhost:8080/setup#" + state.SetupCode
			if !c.link {
				if state.SetupCode != "" {
					t.Error("a code was made that nobody can use")
				}
				return
			}
			// The same link after a restart, once per start.
			if state.SetupCode == "" || strings.Count(everything, link) != 2 {
				t.Errorf("said %q, want %s once per start", everything, link)
			}
			if separate := strings.Contains(printed.String(), link); separate != (c.format == "text") {
				t.Errorf("printed %q beside a %s log", printed.String(), c.format)
			}
		})
	}
}

// typed is a file that holds what somebody would type or pipe in.
func typed(t *testing.T, contents string) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func TestTheOwnerCanBeCreatedWithoutABrowser(t *testing.T) {
	for _, was := range []repository.SignInState{repository.SignInSetup, repository.SignInOpen} {
		t.Run(string(was), func(t *testing.T) {
			store := ownerStore(t, was)
			if was == repository.SignInOpen {
				if _, err := store.CreateUser(t.Context(), repository.TenantScope{ID: repository.DefaultTenantID}, "colleague@example.com", "", "hash"); err != nil {
					t.Fatal(err)
				}
			}
			cfg := config.Default().Auth
			for _, refused := range []struct{ email, password string }{
				{"not-an-address", "correct horse\n"}, {"ayu@example.com", "short\n"}, {"ayu@example.com", ""},
			} {
				if err := createOwnerAccount(t.Context(), cfg, store, refused.email, typed(t, refused.password), io.Discard); err == nil {
					t.Errorf("createOwnerAccount(%q, %q) succeeded", refused.email, refused.password)
				}
			}
			if stateOf(t, store) != was {
				t.Fatal("a refused command changed the server")
			}
			var said bytes.Buffer
			if err := createOwnerAccount(t.Context(), cfg, store, " Ayu@Example.com ", typed(t, "correct horse\r\nsecond line\n"), &said); err != nil {
				t.Fatalf("createOwnerAccount() error = %v", err)
			}
			if strings.Contains(said.String(), "correct horse") {
				t.Error("the password was printed")
			}
			owner, err := store.FindUserForLogin(t.Context(), "ayu@example.com")
			if err != nil || owner.TenantID != repository.DefaultTenantID || !auth.MatchPassword("correct horse", owner.PasswordHash) {
				t.Errorf("the owner is %+v (%v)", owner, err)
			}
			if stateOf(t, store) != repository.SignInRequired {
				t.Error("the server does not ask for a sign-in after it got an owner")
			}
			if err := createOwnerAccount(t.Context(), cfg, store, "budi@example.com", typed(t, "correct horse\n"), io.Discard); err == nil || !strings.Contains(err.Error(), "-reset-password") {
				t.Errorf("a second owner: error = %v, want one that names -reset-password", err)
			}
		})
	}
}

func TestALostPasswordCanBeReplaced(t *testing.T) {
	store := ownerStore(t, repository.SignInSetup)
	cfg := config.Default().Auth
	if err := createOwnerAccount(t.Context(), cfg, store, "ayu@example.com", typed(t, "correct horse\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := resetAccountPassword(t.Context(), store, "nobody@example.com", typed(t, "another horse\n"), io.Discard); err == nil {
		t.Error("an unknown address got a new password")
	}
	if err := resetAccountPassword(t.Context(), store, "AYU@example.com", typed(t, "another horse\n"), io.Discard); err != nil {
		t.Fatalf("resetAccountPassword() error = %v", err)
	}
	after, err := store.FindUserForLogin(t.Context(), "ayu@example.com")
	if err != nil || !auth.MatchPassword("another horse", after.PasswordHash) || auth.MatchPassword("correct horse", after.PasswordHash) {
		t.Errorf("the password was not replaced (%v)", err)
	}
}
