package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/config"
	"github.com/kilaslab/kilas-flow/internal/repository"
	"github.com/kilaslab/kilas-flow/nodes"
)

// agentRunnerVerb starts this binary as the coding agents' runner: the machine
// or container that holds the agents, their folders and nothing of the server's.
const agentRunnerVerb = "agent-runner"

// localAgents runs agents on this machine, as the section says. configPath is
// where the configuration came from, which no agent may read.
func localAgents(cfg config.Config, configPath string, log *slog.Logger) (*codingagent.Local, error) {
	agent := cfg.CodingAgent
	// The variable is Claude Code's own name for what "claude setup-token"
	// prints. It is this process's alone from here on, and no sidecar's.
	claudeToken := strings.TrimSpace(os.Getenv(claudeTokenEnv))
	_ = os.Unsetenv(claudeTokenEnv)
	if agent.SubscriptionTenant == "" {
		claudeToken = ""
	}
	if err := cfg.ValidateAgentHost(); err != nil {
		return nil, err
	}
	tenants := agent.Tenants
	if len(tenants) == 0 {
		tenants = []string{repository.DefaultTenantID}
	}
	return codingagent.NewLocal(codingagent.Options{
		Programs: map[codingagent.Agent]string{
			codingagent.ClaudeCode: agent.ClaudePath,
			codingagent.OpenCode:   agent.OpenCodePath,
		},
		Tenants:         tenants,
		Workspaces:      agent.WorkspaceRoot,
		State:           agent.StateRoot,
		SharedWorkspace: agent.SharedWorkspace,
		Confine:         agent.Confine,
		ReadPaths:       agent.ReadPaths,
		Private:         cfg.PrivatePaths(configPath),
		Network:         agent.Network,
		MaxPermission:   codingagent.Permission(agent.MaxPermission),
		Limits: codingagent.Limits{
			MaxTurns: agent.MaxTurns, MaxBudgetUSD: agent.MaxBudgetUSD, Timeout: agent.Timeout,
		},
		MaxOutputBytes:   agent.MaxOutputBytes,
		MaxConcurrent:    agent.MaxConcurrent,
		SessionRetention: agent.SessionRetention,
		SignIn:           agentSignIn(agent, claudeToken),
		Policy:           outboundPolicy(cfg.Outbound),
		Log:              log.With("component", "coding-agent"),
	})
}

const claudeTokenEnv = "CLAUDE_CODE_OAUTH_TOKEN"

func agentSignIn(agent config.CodingAgent, claudeToken string) codingagent.SignIn {
	return codingagent.SignIn{
		Tenant: agent.SubscriptionTenant, MaxPermission: codingagent.Permission(agent.SubscriptionMaxPermission),
		Root: agent.LoginRoot, ClaudeToken: codingagent.Secret(claudeToken), Unconfined: agent.SubscriptionUnconfined,
	}
}

// peopleOf counts who can sign in to a workspace.
func peopleOf(users func(ctx context.Context, tenant repository.TenantScope) ([]repository.User, error)) func(ctx context.Context, tenant string) (int, error) {
	return func(ctx context.Context, tenant string) (int, error) {
		listed, err := users(ctx, repository.TenantScope{ID: tenant})
		count := 0
		for _, user := range listed {
			if user.DisabledAt == nil {
				count++
			}
		}
		return count, err
	}
}

// codingAgents is the server's side of the Coding Agent node: what runs it, what
// the catalogue says when it cannot, and what a deleted tenant's data goes with.
type codingAgents struct {
	// Runner is nil while the node is off.
	Runner codingagent.Runner
	report func() map[string]string
	close  func()
}

// codingAgentsOff is why the node cannot run, and the one that connects to nothing
// else.
func codingAgentsOff(reason string) map[string]string {
	return map[string]string{nodes.CodingAgentNodeType: reason, nodes.AgentSkillNodeType: reason}
}

// codingAgentCatalogue is what the node is held to when it is saved. While it is
// switched off there is nothing to hold it to, and the catalogue says that it is.
func codingAgentCatalogue(agent config.CodingAgent) []nodes.CatalogueOption {
	if agent.Mode != config.CodingAgentHost && agent.Mode != config.CodingAgentRunner {
		return nil
	}
	return []nodes.CatalogueOption{nodes.WithCodingAgentCeilings(codingagent.Ceilings{
		Permission: codingagent.Permission(agent.MaxPermission), Subscription: codingagent.Permission(agent.SubscriptionMaxPermission),
	})}
}

func setupCodingAgents(cfg config.Config, configPath string, role processRole, people func(context.Context, string) (int, error), log *slog.Logger) (*codingAgents, error) {
	off := func() map[string]string { return codingAgentsOff(nodes.CodingAgentOff) }
	switch cfg.CodingAgent.Mode {
	case config.CodingAgentHost:
		if !role.runsWorkers() {
			// This process starts no agent. It deletes a tenant's folders where
			// it shares them with the workers, which needs no confinement.
			cfg.CodingAgent.Confine = false
		}
		local, err := localAgents(cfg, configPath, log)
		if err != nil {
			return nil, err
		}
		if !role.runsWorkers() {
			return &codingAgents{Runner: local, close: local.Close}, nil
		}
		info, _ := local.Info(context.Background())
		level, message := slog.LevelInfo, "coding agents run on this machine, confined to their folders"
		if !cfg.CodingAgent.Confine {
			level, message = slog.LevelWarn, "coding agents run on this machine and are NOT confined: one that may run commands can do whatever this server's user can"
		}
		log.Log(context.Background(), level, message, "confinement", info.Confinement, "max_permission", cfg.CodingAgent.MaxPermission, "workspace_root", cfg.CodingAgent.WorkspaceRoot, "unavailable", unavailableAgents(info))
		logSignIns(cfg.CodingAgent, local, log)
		return &codingAgents{Runner: codingagent.NewOnePerson(local, people), report: agentAvailability(local), close: local.Close}, nil
	case config.CodingAgentRunner:
		token, err := cfg.CodingAgent.RunnerToken()
		if err != nil {
			return nil, err
		}
		if os.Getenv(claudeTokenEnv) != "" {
			// It is the runner's to hold.
			_ = os.Unsetenv(claudeTokenEnv)
			log.Warn("this server does not use " + claudeTokenEnv + "; set it for the runner alone")
		}
		client, err := codingagent.NewClient(cfg.CodingAgent.RunnerURL, token)
		if err != nil {
			return nil, fmt.Errorf("codingagent.runner_url: %w", err)
		}
		tenants := cfg.CodingAgent.Tenants
		if len(tenants) == 0 {
			tenants = []string{repository.DefaultTenantID}
		}
		limited := codingagent.NewLimited(client, tenants, codingagent.Permission(cfg.CodingAgent.MaxPermission), codingagent.Limits{
			MaxTurns: cfg.CodingAgent.MaxTurns, MaxBudgetUSD: cfg.CodingAgent.MaxBudgetUSD, Timeout: cfg.CodingAgent.Timeout,
		}, agentSignIn(cfg.CodingAgent, ""))
		log.Info("coding agents run on a runner", "runner_url", cfg.CodingAgent.RunnerURL, "max_permission", cfg.CodingAgent.MaxPermission)
		return &codingAgents{Runner: codingagent.NewOnePerson(limited, people), report: agentAvailability(limited), close: func() {}}, nil
	}
	return &codingAgents{report: off, close: func() {}}, nil
}

func logSignIns(agent config.CodingAgent, local *codingagent.Local, log *slog.Logger) {
	if agent.SubscriptionTenant != "" {
		log.Info("one tenant's coding agents may use this machine's own subscriptions",
			"tenant", agent.SubscriptionTenant, "signed_in", local.SignIns(), "max_permission", agent.SubscriptionMaxPermission, "login_root", agent.LoginRoot)
		if !agent.Confine {
			log.Warn("the subscriptions are used by agents that are NOT confined: a program an agent runs could read the sign-in; keep this to a machine that is yours alone",
				"tenant", agent.SubscriptionTenant)
		}
	}
}

func unavailableAgents(info codingagent.Info) []string {
	reasons := []string{}
	for _, agent := range codingagent.Agents() {
		if reason := info.Agents[agent]; reason != "" {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}

// agentAvailabilityTTL is how long the catalogue believes the last answer.
const agentAvailabilityTTL = 30 * time.Second

// agentAvailability reports the node as unavailable while no agent can run. The
// catalogue asks on every request, and the answer may be a call to another
// machine, so a stale answer is given at once and renewed beside it.
func agentAvailability(runner codingagent.Runner) func() map[string]string {
	var (
		mu     sync.Mutex
		reason string
		asked  time.Time
		asking bool
	)
	ask := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		info, err := runner.Info(ctx)
		answer := ""
		if err != nil {
			answer = "no coding agent can run: " + err.Error()
		} else if reasons := unavailableAgents(info); len(reasons) == len(codingagent.Agents()) {
			answer = "no coding agent can run: " + reasons[0] + "; " + reasons[1]
		}
		mu.Lock()
		defer mu.Unlock()
		reason, asked, asking = answer, time.Now(), false
	}
	return func() map[string]string {
		mu.Lock()
		defer mu.Unlock()
		if !asking && time.Since(asked) > agentAvailabilityTTL {
			asking = true
			go ask()
		}
		if reason == "" {
			return nil
		}
		return codingAgentsOff(reason)
	}
}

// runAgentRunner is `kilasflow agent-runner`: it reads the codingagent section
// and serves runs until it is told to stop.
func runAgentRunner(args []string) error {
	flags := flag.NewFlagSet(agentRunnerVerb, flag.ContinueOnError)
	configPath := flags.String("config", "config.yaml", "path to the configuration file")
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "usage: kilasflow %s [-config config.yaml]\n  Runs Claude Code and OpenCode for a KilasFlow server whose codingagent.mode is runner.\n", agentRunnerVerb)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q: %s takes flags only (see -h)", flags.Arg(0), agentRunnerVerb)
	}
	installBootLogger(os.Stdout)
	load := config.Load
	flags.Visit(func(*flag.Flag) { load = config.LoadExplicit })
	cfg, err := load(*configPath)
	if err != nil {
		return err
	}
	log := newLogger(cfg.Log)
	token, err := cfg.CodingAgent.RunnerToken()
	if err != nil {
		return err
	}
	// The variable is this process's alone from here on.
	_ = os.Unsetenv(cfg.CodingAgent.RunnerTokenEnv)
	local, err := localAgents(cfg, *configPath, log)
	if err != nil {
		return err
	}
	defer local.Close()
	service, err := codingagent.NewService(local, token)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", cfg.CodingAgent.RunnerListen)
	if err != nil {
		return fmt.Errorf("codingagent.runner_listen: %w", err)
	}
	info, _ := local.Info(ctx)
	log.Info("coding agent runner is listening", "address", listener.Addr().String(), "version", version, "confinement", info.Confinement,
		"max_permission", cfg.CodingAgent.MaxPermission, "tenants", cfg.CodingAgent.Tenants, "unavailable", unavailableAgents(info))
	logSignIns(cfg.CodingAgent, local, log)
	if !cfg.CodingAgent.Confine {
		log.Warn("coding agents are NOT confined: one that may run commands can read every folder here, other tenants' included")
	} else if slices.Contains(cfg.CodingAgent.Tenants, "*") {
		log.Info("every tenant's agents share this runner; the kernel keeps their folders apart")
	}
	server := &http.Server{Handler: service, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	// Closing the connections ends the runs on them, and Run returns once each
	// agent and everything it started is gone.
	_ = server.Close()
	service.Wait(15 * time.Second)
	return nil
}
