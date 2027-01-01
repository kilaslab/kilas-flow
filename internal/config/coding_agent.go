package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
)

// The values of codingagent.mode.
const (
	CodingAgentOff    = "off"
	CodingAgentHost   = "host"
	CodingAgentRunner = "runner"
)

// validateCodingAgent checks what the server's own mode needs. A section that is
// off is checked for its mode alone, so a leftover in it refuses no boot.
func (c Config) validateCodingAgent() error {
	switch c.CodingAgent.Mode {
	case CodingAgentOff:
		return nil
	case CodingAgentHost:
		return c.ValidateAgentHost()
	case CodingAgentRunner:
		if _, err := codingagent.CheckRunnerURL(c.CodingAgent.RunnerURL); err != nil {
			return fmt.Errorf("codingagent.runner_url %q: %w", c.CodingAgent.RunnerURL, err)
		}
		return c.CodingAgent.validateCeilings()
	}
	return fmt.Errorf("codingagent.mode %q is not one of off, host, runner", c.CodingAgent.Mode)
}

func (agent CodingAgent) validateCeilings() error {
	if !codingagent.Permission(agent.MaxPermission).Valid() {
		return fmt.Errorf("codingagent.max_permission %q is not one of readOnly, edit, commands, full", agent.MaxPermission)
	}
	for _, bound := range []struct {
		key      string
		positive bool
	}{
		{"timeout", agent.Timeout > 0},
		{"max_turns", agent.MaxTurns > 0},
		{"max_budget_usd", agent.MaxBudgetUSD > 0},
		{"max_output_bytes", agent.MaxOutputBytes > 0},
		{"max_concurrent", agent.MaxConcurrent > 0},
		{"session_retention", agent.SessionRetention > 0},
	} {
		if !bound.positive {
			return fmt.Errorf("codingagent.%s must be positive", bound.key)
		}
	}
	for _, tenant := range agent.Tenants {
		if strings.TrimSpace(tenant) == "" || (tenant != "*" && strings.ContainsAny(tenant, "/\\*")) {
			return fmt.Errorf("codingagent.tenants holds %q, which is no tenant ID", tenant)
		}
	}
	if tenant := agent.SubscriptionTenant; tenant != "" && (strings.TrimSpace(tenant) != tenant || strings.ContainsAny(tenant, "/\\*,")) {
		return fmt.Errorf("codingagent.subscription_tenant %q must be one tenant's ID: a subscription belongs to one person", tenant)
	}
	if !codingagent.Permission(agent.SubscriptionMaxPermission).Valid() {
		return fmt.Errorf("codingagent.subscription_max_permission %q is not one of readOnly, edit, commands, full", agent.SubscriptionMaxPermission)
	}
	return nil
}

func (agent CodingAgent) folders() []configuredPath {
	return []configuredPath{{"codingagent.workspace_root", agent.WorkspaceRoot}, {"codingagent.state_root", agent.StateRoot}, {"codingagent.login_root", agent.LoginRoot}}
}

// PrivatePaths are the server's own data and settings, which no agent on this
// machine may read. configPath is the file the configuration came from.
func (c Config) PrivatePaths(configPath string) []string {
	paths := []string{configPath, c.Files.Root}
	for _, folder := range c.dataFolders() {
		if !strings.HasPrefix(folder.key, "codingagent.") && folder.key != "packs.dir" {
			paths = append(paths, folder.value)
		}
	}
	if c.Database.Driver == "sqlite" {
		paths = append(paths, sqliteFile(c.Database.DSN))
	}
	return paths
}

// ValidateAgentHost checks what a machine that runs agents needs: this server's
// in mode host, or the one `kilasflow agent-runner` is on.
func (c Config) ValidateAgentHost() error {
	agent := c.CodingAgent
	if err := agent.validateCeilings(); err != nil {
		return err
	}
	if agent.SubscriptionTenant != "" && !agent.Confine && !agent.SubscriptionUnconfined {
		return errors.New("codingagent.subscription_tenant needs codingagent.confine: without it any agent on this machine could read the sign-ins " +
			"(on a laptop that is yours alone, codingagent.subscription_unconfined allows it)")
	}
	if agent.SharedWorkspace && (len(agent.Tenants) > 1 || (len(agent.Tenants) == 1 && agent.Tenants[0] == "*")) {
		return errors.New("codingagent.shared_workspace gives every tenant the same folders; name the one tenant in codingagent.tenants, or turn it off")
	}
	for _, path := range agent.ReadPaths {
		if !filepath.IsAbs(path) || filepath.Clean(path) == "/" {
			return fmt.Errorf("codingagent.read_paths holds %q; give absolute paths, and not the whole disk", path)
		}
		resolved, err := resolveDataPath(path)
		if err != nil {
			return fmt.Errorf("codingagent.read_paths %q: %w", path, err)
		}
		for _, own := range agent.folders() {
			if folder, err := resolveDataPath(own.value); err == nil && (resolved == folder || pathWithin(resolved, folder) || pathWithin(folder, resolved)) {
				return fmt.Errorf("codingagent.read_paths holds %q, which overlaps %s %q: every tenant's agent could read the others' folders", path, own.key, own.value)
			}
		}
	}
	for _, own := range agent.folders() {
		if strings.TrimSpace(own.value) == "" {
			return fmt.Errorf("%s must name a folder", own.key)
		}
		resolved, err := resolveDataPath(own.value)
		if err != nil {
			return fmt.Errorf("%s %q: %w", own.key, own.value, err)
		}
		others := append(append(c.dataFolders(), agent.folders()...), configuredPath{"files.root", c.Files.Root})
		if c.Database.Driver == "sqlite" {
			if database := sqliteFile(c.Database.DSN); database != "" {
				others = append(others, configuredPath{"the folder of database.dsn", filepath.Dir(database)})
			}
		}
		for _, other := range others {
			if other.key == own.key || strings.TrimSpace(other.value) == "" {
				continue
			}
			folder, err := resolveDataPath(other.value)
			if err != nil {
				return fmt.Errorf("%s %q: %w", other.key, other.value, err)
			}
			// Sitting inside the database's folder is the default and reaches
			// nothing in it; being it, or holding it, would.
			inside := pathWithin(resolved, folder) && other.key != "the folder of database.dsn"
			if resolved == folder || pathWithin(folder, resolved) || inside {
				return fmt.Errorf("%s %q overlaps %s %q; give the coding agents a folder of their own", own.key, own.value, other.key, other.value)
			}
		}
		for _, program := range []configuredPath{{"sidecar.node_path", c.Sidecar.NodePath}, {"code.go_binary", c.Code.GoBinary}} {
			if !strings.ContainsRune(filepath.ToSlash(program.value), '/') {
				continue
			}
			if folder, err := resolveDataPath(program.value); err != nil || pathWithin(folder, resolved) {
				return fmt.Errorf("%s %q contains %s %q, which an agent could replace", own.key, own.value, program.key, program.value)
			}
		}
	}
	return nil
}

// RunnerToken reads the secret a server and its runner share.
func (agent CodingAgent) RunnerToken() (string, error) {
	token := strings.TrimSpace(os.Getenv(agent.RunnerTokenEnv))
	if len(token) < codingagent.MinTokenLength {
		return "", fmt.Errorf("the coding agents' runner needs a shared secret of at least %d characters in %s (openssl rand -hex 32)", codingagent.MinTokenLength, agent.RunnerTokenEnv)
	}
	return token, nil
}
