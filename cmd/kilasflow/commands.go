package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/hostcommand"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/internal/signin"
	"github.com/kilaslab/kilas-flow/nodes"
)

// homeTenant is the server's own workspace: the one a fresh installation makes for
// whoever set it up. Every other tenant was made for somebody through the
// operator's API, which refuses an id that is taken.
func homeTenant(cfg config.Auth) string {
	// Without sign-in every caller works in the default one; see
	// handlers.NewSignInTenants.
	if cfg.Enabled == config.AuthOff || cfg.BootstrapTenant == "" {
		return repository.DefaultTenantID
	}
	return cfg.BootstrapTenant
}

// hostExempt is the workspace whose API host needs no DNS record: the server's
// own, or none. With sign-in on, that workspace may have more accounts than the
// operator's, and a server that was not told its own address can't refuse them
// that name.
func hostExempt(cfg config.Config) string {
	if cfg.Auth.Enabled != config.AuthOff && cfg.Server.PublicURL == "" {
		return ""
	}
	return homeTenant(cfg.Auth)
}

// unowned says why this server may not run commands by itself, or nothing: only
// one does that has asked everybody to sign in from its first day and has an
// owner. gate.On says yes for a new server without an owner and for one whose
// state cannot be read, which is right for closing a door and not for this one.
//
// What was made while nobody had to sign in may be anybody's: a workflow with a
// webhook, a waiting run, an API key. It outlives the owner's arrival, so there the
// operator has to say that commands may run. The state is read each time and not
// the gate's copy, which another process with other settings does not refresh.
//
// Who is asking is not its question: that is decided by the caller's workspace.
func unowned(ctx context.Context, gate *signin.Gate, store signin.Store) (string, error) {
	if gate == nil || store == nil {
		return "", errors.New("the server is still starting")
	}
	on, err := gate.Check(ctx)
	if err != nil {
		return "", err
	}
	if !on {
		return hostcommand.NoSignIn, nil
	}
	state, err := store.ReadInstallation(ctx)
	switch {
	case err != nil:
		return "", err
	case state.SignIn != repository.SignInRequired:
		return hostcommand.NoSignIn, nil
	case state.Used:
		return hostcommand.WasOpen, nil
	}
	return "", nil
}

// setupCommands is the server's side of the Execute Command node. unowned is the
// function above; commands.mode auto runs nothing while it gives a reason.
func setupCommands(cfg config.Config, unowned func(context.Context) (string, error), log *slog.Logger) *hostcommand.Runner {
	commands := cfg.Commands
	options := hostcommand.Options{
		Home: homeTenant(cfg.Auth), Off: !cfg.CommandsRun(), Unowned: unowned,
		FilesRoot: cfg.Files.Root, Root: commands.Root, Variables: commands.Variables,
		Timeout: commands.Timeout, MaxOutput: commands.MaxOutputBytes, MaxMemory: int64(commands.MaxMemoryMB) << 20,
		MaxProcesses: commands.MaxProcesses, MaxConcurrent: commands.MaxConcurrent, Log: log.With("component", "commands"),
	}
	if commands.Mode == config.CommandsOn {
		options.Unowned = nil
	}
	if !options.Off {
		// A command runs as this process's user, to whom the environment of every
		// process of that user is open in /proc, this one's encryption key included.
		codingagent.Undumpable()
	}
	return hostcommand.New(options)
}

// announceCommands says at the start what the node may do here.
func announceCommands(ctx context.Context, cfg config.Config, signIn *signin.Gate, runner *hostcommand.Runner, log *slog.Logger) {
	if !cfg.CommandsRun() {
		return
	}
	if asks, err := signIn.Check(ctx); cfg.Commands.Mode == config.CommandsOn && (err != nil || !asks) {
		log.Warn("the Execute Command node is on and nobody has to sign in: whoever reaches this server can run programs on it as the user it runs as",
			"key", "commands.mode")
	}
	if os.Geteuid() == 0 {
		log.Warn("this server runs as root, and so does every command of the Execute Command node; give KilasFlow a user of its own", "key", "commands.mode")
	}
	reason := runner.Unavailable(ctx)
	log.Info("the Execute Command node runs programs on this machine, for the server's own workspace and for tenants named in nodes.grant",
		"workspace", homeTenant(cfg.Auth), "available", reason == "", "reason", reason)
}

func commandAvailability(runner *hostcommand.Runner) func() map[string]string {
	return func() map[string]string {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if reason := runner.Unavailable(ctx); reason != "" {
			return map[string]string{nodes.ExecuteCommandNodeType: reason}
		}
		return nil
	}
}

// commandFolders removes a deleted tenant's folder for commands, also while they
// are switched off. With files.root commands work in the folder there instead.
func commandFolders(cfg config.Config) nodes.ReadWriteFileExecutor {
	return nodes.NewReadWriteFileExecutor(cfg.Commands.Root, cfg.Binary.MaxBytes)
}
