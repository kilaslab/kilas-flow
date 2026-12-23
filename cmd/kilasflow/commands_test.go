package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/hostcommand"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
)

// Commands run from the moment a server that asked nobody to sign in has an
// owner, and never on a state that cannot be read.
func TestCommandsFollowTheServersSignIn(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	var cfg config.Config
	cfg.Commands.Root, cfg.Commands.Mode, cfg.Auth.Enabled = t.TempDir(), config.CommandsAuto, config.AuthAuto
	asking := func(gate *signin.Gate) func(context.Context) (bool, error) {
		return func(ctx context.Context) (bool, error) { return ownedServer(ctx, gate) }
	}
	for name, gate := range map[string]*signin.Gate{
		"on a new server without an owner":    signin.New(config.AuthAuto, ownerStore(t, repository.SignInSetup)),
		"with sign-in on and no owner":        signin.New(config.AuthOn, ownerStore(t, repository.SignInSetup)),
		"where nobody has to sign in":         signin.New(config.AuthOff, ownerStore(t, repository.SignInRequired)),
		"where the state cannot be read":      signin.New(config.AuthAuto, noState{}),
		"before the server is ready to serve": nil,
	} {
		if reason := setupCommands(cfg, asking(gate), quiet).Refusal(t.Context()); reason == "" {
			t.Errorf("%s, commands run", name)
		}
	}
	if reason := setupCommands(cfg, asking(signin.New(config.AuthAuto, ownerStore(t, repository.SignInSetup))), quiet).Refusal(t.Context()); reason != hostcommand.NoSignIn {
		t.Errorf("on a new server without an owner: %q", reason)
	}
	store := ownerStore(t, repository.SignInOpen)
	commands := setupCommands(cfg, asking(signin.New(cfg.Auth.Enabled, store)), quiet)
	if reason := commands.Refusal(t.Context()); reason != hostcommand.NoSignIn {
		t.Fatalf("on an open server: %q", reason)
	}
	owner := repository.NewOwner{Tenant: repository.TenantScope{ID: repository.DefaultTenantID}, Email: "owner@example.com", PasswordHash: "hash"}
	if _, err := store.EnsureTenant(t.Context(), repository.DefaultTenantID, "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimServer(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); commands.Refusal(t.Context()) != ""; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("with an owner: %q", commands.Refusal(t.Context()))
		}
	}

	if reason := setupCommands(cfg, asking(signin.New(cfg.Auth.Enabled, noState{})), quiet).Refusal(t.Context()); !strings.Contains(reason, "could not be read") {
		t.Errorf("where the state cannot be read: %q", reason)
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
