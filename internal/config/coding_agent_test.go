package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// agentConfig is filesRootConfig with the coding agents switched on beside it.
func agentConfig(t *testing.T) (Config, string) {
	t.Helper()
	cfg, data := filesRootConfig(t)
	cfg.CodingAgent.Mode = CodingAgentHost
	cfg.CodingAgent.WorkspaceRoot = filepath.Join(data, "agents", "workspaces")
	cfg.CodingAgent.StateRoot = filepath.Join(data, "agents", "state")
	cfg.CodingAgent.LoginRoot = filepath.Join(data, "agents", "login")
	return cfg, data
}

func TestCodingAgentsAreOffUntilSwitchedOn(t *testing.T) {
	cfg := Default()
	if cfg.CodingAgent.Mode != CodingAgentOff || cfg.CodingAgent.MaxPermission != "edit" || !cfg.CodingAgent.Confine || cfg.CodingAgent.Network || len(cfg.CodingAgent.Tenants) != 0 ||
		cfg.CodingAgent.SubscriptionTenant != "" || cfg.CodingAgent.SubscriptionMaxPermission != "edit" {
		t.Errorf("defaults = %+v", cfg.CodingAgent)
	}
	t.Setenv("KILASFLOW_CODINGAGENT_MODE", "runner")
	t.Setenv("KILASFLOW_CODINGAGENT_RUNNER_URL", "http://agents:8090")
	t.Setenv("KILASFLOW_CODINGAGENT_MAX_PERMISSION", "readOnly")
	loaded, err := Load(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.CodingAgent.Mode != CodingAgentRunner || loaded.CodingAgent.RunnerURL != "http://agents:8090" || loaded.CodingAgent.MaxPermission != "readOnly" {
		t.Errorf("loaded = %+v", loaded.CodingAgent)
	}
}

func TestCodingAgentSettingsThatCannotWorkRefuseTheBoot(t *testing.T) {
	t.Parallel()
	base, data := agentConfig(t)
	if err := base.Validate(); err != nil {
		t.Fatalf("the ordinary layout was refused: %v", err)
	}
	outside := filepath.Dir(data)
	base.Sidecar.NodePath = filepath.Join(outside, "bin", "node")
	base.Files.Root = filepath.Join(data, "files")
	for name, test := range map[string]struct {
		change func(*CodingAgent)
		says   string
	}{
		"an unknown mode":              {func(a *CodingAgent) { a.Mode = "docker" }, "codingagent.mode"},
		"a runner without an address":  {func(a *CodingAgent) { a.Mode = CodingAgentRunner }, "codingagent.runner_url"},
		"a runner by a socket":         {func(a *CodingAgent) { a.Mode, a.RunnerURL = CodingAgentRunner, "unix:///run/x" }, "codingagent.runner_url"},
		"an unknown permission":        {func(a *CodingAgent) { a.MaxPermission = "root" }, "codingagent.max_permission"},
		"no permission":                {func(a *CodingAgent) { a.MaxPermission = "" }, "codingagent.max_permission"},
		"everybody's subscription":     {func(a *CodingAgent) { a.SubscriptionTenant = "*" }, "codingagent.subscription_tenant"},
		"two tenants' subscription":    {func(a *CodingAgent) { a.SubscriptionTenant = "a,b" }, "codingagent.subscription_tenant"},
		"an unconfined subscription":   {func(a *CodingAgent) { a.SubscriptionTenant, a.Confine = "default", false }, "needs codingagent.confine"},
		"a subscription's permission":  {func(a *CodingAgent) { a.SubscriptionMaxPermission = "all" }, "codingagent.subscription_max_permission"},
		"sign-ins in the folders":      {func(a *CodingAgent) { a.LoginRoot = filepath.Join(a.WorkspaceRoot, "login") }, "overlaps codingagent"},
		"no time":                      {func(a *CodingAgent) { a.Timeout = 0 }, "codingagent.timeout"},
		"no turns":                     {func(a *CodingAgent) { a.MaxTurns = 0 }, "codingagent.max_turns"},
		"no budget":                    {func(a *CodingAgent) { a.MaxBudgetUSD = 0 }, "codingagent.max_budget_usd"},
		"no output":                    {func(a *CodingAgent) { a.MaxOutputBytes = 0 }, "codingagent.max_output_bytes"},
		"none at once":                 {func(a *CodingAgent) { a.MaxConcurrent = 0 }, "codingagent.max_concurrent"},
		"a tenant that is a path":      {func(a *CodingAgent) { a.Tenants = []string{"../acme"} }, "codingagent.tenants"},
		"a tenant that is a pattern":   {func(a *CodingAgent) { a.Tenants = []string{"acme*"} }, "codingagent.tenants"},
		"one folder for everyone":      {func(a *CodingAgent) { a.SharedWorkspace, a.Tenants = true, []string{"*"} }, "codingagent.shared_workspace"},
		"one folder for two":           {func(a *CodingAgent) { a.SharedWorkspace, a.Tenants = true, []string{"a", "b"} }, "codingagent.shared_workspace"},
		"the whole disk to read":       {func(a *CodingAgent) { a.ReadPaths = []string{"/"} }, "codingagent.read_paths"},
		"the other tenants' folders":   {func(a *CodingAgent) { a.ReadPaths = []string{filepath.Dir(data)} }, "codingagent.read_paths"},
		"a relative path to read":      {func(a *CodingAgent) { a.ReadPaths = []string{"tools"} }, "codingagent.read_paths"},
		"no workspace":                 {func(a *CodingAgent) { a.WorkspaceRoot = " " }, "codingagent.workspace_root"},
		"the state in the workspace":   {func(a *CodingAgent) { a.StateRoot = filepath.Join(a.WorkspaceRoot, "state") }, "overlaps"},
		"the workspace in the state":   {func(a *CodingAgent) { a.WorkspaceRoot = filepath.Join(a.StateRoot, "work") }, "overlaps"},
		"the workspace over all data":  {func(a *CodingAgent) { a.WorkspaceRoot = data }, "codingagent.workspace_root"},
		"the workspace in binary.root": {func(a *CodingAgent) { a.WorkspaceRoot = filepath.Join(data, "binary", "x") }, "binary.root"},
		"the workspace in files.root":  {func(a *CodingAgent) { a.WorkspaceRoot = filepath.Join(data, "files", "x") }, "files.root"},
		"the workspace over a program": {func(a *CodingAgent) { a.WorkspaceRoot = filepath.Join(outside, "bin") }, "sidecar.node_path"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := base
			test.change(&cfg.CodingAgent)
			if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), test.says) {
				t.Errorf("error = %v, want %q", err, test.says)
			}
			// The same leftovers refuse nothing while the node is off.
			if cfg.CodingAgent.Mode = CodingAgentOff; name != "an unknown mode" && cfg.Validate() != nil {
				t.Errorf("switched off: %v", cfg.Validate())
			}
		})
	}
	one := base
	one.CodingAgent.SharedWorkspace, one.CodingAgent.Tenants = true, []string{"acme"}
	if err := one.Validate(); err != nil {
		t.Errorf("one tenant's own folder was refused: %v", err)
	}
	// A laptop that is one person's own may use its subscription unconfined,
	// when its owner says so: a Mac has no landlock to confine with.
	laptop := base
	laptop.CodingAgent.SubscriptionTenant, laptop.CodingAgent.Confine, laptop.CodingAgent.SubscriptionUnconfined = "default", false, true
	if err := laptop.Validate(); err != nil {
		t.Errorf("an unconfined subscription its owner allowed was refused: %v", err)
	}
	// Still one tenant's alone.
	laptop.CodingAgent.SubscriptionTenant = "*"
	if err := laptop.Validate(); err == nil || !strings.Contains(err.Error(), "codingagent.subscription_tenant") {
		t.Errorf("everybody's unconfined subscription: error = %v, want it refused", err)
	}
}

func TestTheAgentsPrivatePathsAreTheServersOwnData(t *testing.T) {
	t.Parallel()
	cfg, data := agentConfig(t)
	cfg.Files.Root = filepath.Join(data, "files")
	paths := cfg.PrivatePaths("/etc/kilasflow/config.yaml")
	for _, want := range []string{"/etc/kilasflow/config.yaml", cfg.Files.Root, cfg.Binary.Root, cfg.SQL.SQLiteRoot, filepath.Join(data, "kilasflow.db")} {
		if !slices.Contains(paths, want) {
			t.Errorf("%s is not among %q", want, paths)
		}
	}
	if slices.Contains(paths, cfg.CodingAgent.WorkspaceRoot) {
		t.Errorf("the agents' own folder is among %q", paths)
	}
}

func TestTheRunnersTokenIsNotReadFromAFile(t *testing.T) {
	agent := Default().CodingAgent
	for value, valid := range map[string]bool{"": false, "short": false, strings.Repeat("x", 32): true, "  " + strings.Repeat("x", 31): false} {
		t.Setenv(agent.RunnerTokenEnv, value)
		if token, err := agent.RunnerToken(); (err == nil) != valid || (valid && token != value) {
			t.Errorf("%q: %q, %v", value, token, err)
		}
	}
	_ = os.Unsetenv(agent.RunnerTokenEnv)
}
