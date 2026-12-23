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

// ownedServer reports whether everybody signs in to this server and it is
// somebody's. gate.On says yes for a new server without an owner and for one whose
// state cannot be read, which is right for closing a door and not for this one.
// Who is asking is not its question: that is decided by the caller's workspace.
func ownedServer(ctx context.Context, gate *signin.Gate) (bool, error) {
	if gate == nil {
		return false, errors.New("the server is still starting")
	}
	on, err := gate.Check(ctx)
	if err != nil || !on {
		return false, err
	}
	_, ownerless, err := gate.Claimable(ctx)
	return !ownerless && err == nil, err
}

// setupCommands is the server's side of the Execute Command node. owned is
// ownedServer; commands.mode auto runs nothing while it says no.
func setupCommands(cfg config.Config, owned func(context.Context) (bool, error), log *slog.Logger) *hostcommand.Runner {
	commands := cfg.Commands
	options := hostcommand.Options{
		Home: homeTenant(cfg.Auth), Off: !cfg.CommandsRun(), SignIn: owned,
		FilesRoot: cfg.Files.Root, Root: commands.Root, Variables: commands.Variables,
		Timeout: commands.Timeout, MaxOutput: commands.MaxOutputBytes, MaxMemory: int64(commands.MaxMemoryMB) << 20,
		MaxProcesses: commands.MaxProcesses, MaxConcurrent: commands.MaxConcurrent, Log: log.With("component", "commands"),
	}
	if commands.Mode == config.CommandsOn {
		options.SignIn = nil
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
