package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/hostcommand"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

// Commands run from the moment a new server has its owner. They do not by
// themselves where nobody had to sign in once, and never on a state that cannot be
// read.
func TestCommandsFollowTheServersSignIn(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	var cfg config.Config
	cfg.Commands.Root, cfg.Commands.Mode, cfg.Auth.Enabled = t.TempDir(), config.CommandsAuto, config.AuthAuto
	commandsOf := func(mode config.AuthMode, store signin.Store) *hostcommand.Runner {
		gate := signin.New(mode, store)
		return setupCommands(cfg, func(ctx context.Context) (string, error) { return unowned(ctx, gate, store) }, quiet)
	}
	for name, c := range map[string]struct {
		commands *hostcommand.Runner
		want     string
	}{
		"on a new server without an owner": {commandsOf(config.AuthAuto, ownerStore(t, repository.SignInSetup)), hostcommand.NoSignIn},
		"with sign-in on and no owner":     {commandsOf(config.AuthOn, ownerStore(t, repository.SignInSetup)), hostcommand.NoSignIn},
		"where nobody has to sign in":      {commandsOf(config.AuthOff, ownerStore(t, repository.SignInRequired)), hostcommand.NoSignIn},
		"where the state cannot be read":   {commandsOf(config.AuthAuto, noState{}), hostcommand.SignInUnknown},
		"with sign-in on, unreadable":      {commandsOf(config.AuthOn, noState{}), hostcommand.SignInUnknown},
		"before the server is ready": {setupCommands(cfg, func(ctx context.Context) (string, error) {
			return unowned(ctx, nil, ownerStore(t, repository.SignInRequired))
		}, quiet), hostcommand.SignInUnknown},
	} {
		if reason := c.commands.Refusal(t.Context()); reason != c.want {
			t.Errorf("%s: %q, want %q", name, reason, c.want)
		}
	}

	owner := repository.NewOwner{Tenant: repository.TenantScope{ID: repository.DefaultTenantID}, Email: "owner@example.com", PasswordHash: "hash"}
	for state, want := range map[repository.SignInState]string{repository.SignInSetup: "", repository.SignInOpen: hostcommand.WasOpen} {
		store := ownerStore(t, state)
		commands := commandsOf(config.AuthAuto, store)
		if reason := commands.Refusal(t.Context()); reason != hostcommand.NoSignIn {
			t.Fatalf("on a server that is %s: %q", state, reason)
		}
		if _, err := store.EnsureTenant(t.Context(), repository.DefaultTenantID, "default"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ClaimServer(t.Context(), owner); err != nil {
			t.Fatal(err)
		}
		// The gate remembers an open server for up to a second.
		reason := commands.Refusal(t.Context())
		for deadline := time.Now().Add(10 * time.Second); reason != want && time.Now().Before(deadline); reason = commands.Refusal(t.Context()) {
			time.Sleep(50 * time.Millisecond)
		}
		if reason != want {
			t.Fatalf("with an owner, on a server that was %s: %q, want %q", state, reason, want)
		}
	}
}

// Another process on the same database, one that asks nobody to sign in, or a
// restart of this one, lets anybody in. A running worker finds out.
func TestCommandsStopWhereSignInWasSwitchedOff(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := ownerStore(t, repository.SignInRequired)
	auth := config.Default().Auth
	boot := func(mode config.AuthMode) {
		t.Helper()
		auth.Enabled = mode
		if err := bootstrapIdentity(t.Context(), auth, store, quiet); err != nil {
			t.Fatal(err)
		}
	}
	boot(config.AuthAuto)
	gate := signin.New(config.AuthAuto, store)
	if reason, err := unowned(t.Context(), gate, store); reason != "" || err != nil {
		t.Fatalf("on an owner's server: %q, %v", reason, err)
	}
	boot(config.AuthOff)
	for range 2 {
		if reason, err := unowned(t.Context(), gate, store); reason != hostcommand.WasOpen || err != nil {
			t.Errorf("after a process without a sign-in: %q, %v", reason, err)
		}
		boot(config.AuthAuto)
	}
}

// noState is the store of a database that does not answer.
type noState struct{}

func (noState) ReadInstallation(context.Context) (repository.Installation, error) {
	return repository.Installation{}, repository.ErrUnavailable
}

// Whose Execute Command is.
func TestTheServersOwnWorkspace(t *testing.T) {
	for _, c := range []struct {
		auth config.Auth
		want string
	}{
		{config.Auth{Enabled: config.AuthAuto}, "default"},
		{config.Auth{Enabled: config.AuthAuto, BootstrapTenant: "studio"}, "studio"},
		{config.Auth{Enabled: config.AuthOn, BootstrapTenant: "studio"}, "studio"},
		// Without a sign-in every caller works in the default one.
		{config.Auth{Enabled: config.AuthOff, BootstrapTenant: "studio"}, "default"},
	} {
		if got := homeTenant(c.auth); got != c.want {
			t.Errorf("%+v: %q, want %q", c.auth, got, c.want)
		}
	}
}
